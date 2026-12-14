//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/wirejson"
)

const ringingObserverControl = "/timer-observer-control"

type browserRingingReceiver struct {
	fixture       *stationQAFixture
	scope         callbackreceipt.Scope
	nonce         string
	token         callbackstationqa.NoAnswerReadToken
	lanes         [2]*browserReceiptLane // Typed recipient, then legacy station.
	expected      [2]callbackreceipt.Receipt
	expectedReady chan struct{}
	allowDelivery chan struct{}
	faultCanceled chan struct{}
	release       chan struct{}
	committedAt   time.Time
}

type browserReceiptLane struct {
	db        *sql.DB
	server    *http.Server
	client    *http.Client
	identity  tls.Certificate
	roots     *x509.CertPool
	leaf      [32]byte
	address   string
	accepted  atomic.Uint32
	completed chan struct{}
}

func (fixture *stationQAFixture) connectNoAnswerBrowser(
	ctx, setup context.Context, claim routing.CallbackStationClaim, native callbackstationqa.BridgeScope,
	park callbackstationqa.NativeFact, child *stationRecipientChild, message callbackstationqa.RecipientMessage,
) error {
	if apply := fixture.joined.ringingApply; apply != nil {
		if err := apply.prepare(setup, claim.AttemptID); err != nil {
			return err
		}
	}
	if err := fixture.native.JoinBridge(setup, native); err != nil {
		return err
	}
	receiver, err := fixture.prepareBrowserRingingReceiver(setup, native, park)
	if err != nil {
		return err
	}
	defer receiver.close()
	witness, err := callbackstationqa.OpenNoAnswerWitness(setup, native, park, receiver.token)
	if err != nil {
		return errors.New("independent browser ringing witness did not subscribe")
	}
	defer witness.Close()
	if err := receiver.publish(); err != nil {
		return err
	}
	if err := waitBrowserRingingSignal(setup, "/voice-runtime/timer-observer-dispatch", receiver.nonce); err != nil {
		return err
	}
	if time.Until(claim.Deadline) < 4*time.Second || !fixture.currentClaim(setup, claim) {
		return errors.New("original browser reservation lacks the no-answer timer margin")
	}
	dispatched := make(chan error, 1)
	go func() { dispatched <- fixture.native.DispatchRecipientNoAnswer(setup, native) }()
	invite, err := child.expect(setup, "invite", message)
	if err != nil {
		return err
	}
	if !fixture.currentClaim(setup, claim) {
		return errors.New("browser reservation changed before recipient admission")
	}
	if err := fixture.native.AdmitRecipient(setup, native, invite); err != nil {
		return err
	}
	invite.Kind = "admit"
	if err := child.send(invite); err != nil {
		return err
	}
	if _, err := child.expect(setup, "ringing", message); err != nil {
		return err
	}
	if err := witness.AwaitProgress(setup); err != nil {
		return errors.New("browser ringing state lacked independent native progress")
	}
	fixture.setState("ringing", "exact_recipient_ring_progress")
	if _, err := child.expect(setup, "cancelled", message); err != nil {
		return err
	}
	fixture.setState("no_answer_receipts_pending", "exact_recipient_sip_cancelled")
	select {
	case err := <-dispatched:
		if err != nil {
			return err
		}
	case <-setup.Done():
		return errors.New("browser no-answer originate diagnostic unavailable")
	}
	if err := child.wait(); err != nil {
		return errors.New("browser ringing recipient did not verify exact SIP cancellation")
	}
	b, err := witness.AwaitRecipient(ctx)
	if err != nil {
		return errors.New("browser recipient lacked typed native timer proof")
	}
	fixture.mu.Lock()
	ownerRead := fixture.joined.ringingReadAt
	fixture.mu.Unlock()
	if ownerRead.IsZero() || ownerRead.UnixMicro() >= b.TimerUTCMicros {
		return errors.New("signed-in owner did not observe ringing before the native timer")
	}
	fixture.stopStation(ctx, claim.AttemptID, native.Digest)
	a, err := witness.AwaitStation(ctx)
	if err != nil {
		return errors.New("browser Agent terminal lacked independent native proof")
	}
	return receiver.verifyDelivery(ctx, a, b)
}

func (fixture *stationQAFixture) prepareBrowserRingingReceiver(ctx context.Context, native callbackstationqa.BridgeScope, park callbackstationqa.NativeFact) (*browserRingingReceiver, error) {
	nonce, err := stationJoinedUUID()
	if err != nil {
		return nil, err
	}
	token, err := fixture.native.SignNoAnswerRead(native)
	if err != nil {
		return nil, err
	}
	scope := (callbackreceipt.Scope{
		Tenant: fixture.tenant, Binding: fixture.binding, Observation: fixture.scope.ObservationID,
		Runtime: fixture.scope.RuntimeID, AdapterBoot: fixture.scope.AdapterBoot, SwitchCore: fixture.scope.SwitchCore,
		Attempt: native.Attempt, Station: native.Station, Recipient: native.Recipient, TokenDigest: hex.EncodeToString(native.Digest[:]),
		Deadline: native.Deadline, ParkAt: park.At, ParkSequence: uint64(park.Sequence),
	}).Canonical()
	if !scope.Valid() || scope.Runtime != token.Runtime || scope.SwitchCore != token.Boot {
		return nil, errors.New("browser ringing receipt scope did not bind the original native runtime")
	}
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	typedPassword := os.Getenv("V2_CALLBACK_TIMER_RECEIPT_INGRESS_PASSWORD")
	legacyPassword := os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD")
	if err != nil || config.User != "station_qa" || config.Host != "127.0.0.1" || config.Port != 5439 ||
		config.Database != "ppv2_offer_qa_browser_station" || !isPrivateReceiptPassword(typedPassword) ||
		!isPrivateReceiptPassword(legacyPassword) || typedPassword == legacyPassword ||
		typedPassword == config.Password || legacyPassword == config.Password {
		return nil, errors.New("browser ringing requires separate restricted receipt database credentials")
	}
	r := &browserRingingReceiver{
		fixture: fixture, scope: scope, nonce: nonce, token: token, expectedReady: make(chan struct{}),
		allowDelivery: make(chan struct{}), faultCanceled: make(chan struct{}), release: make(chan struct{}),
	}
	for index, lane := range []struct{ name, role, password string }{
		{"typed", "v2_callback_timer_receipt_runtime_qa", typedPassword},
		{"legacy", "v2_callback_receipt_runtime_qa", legacyPassword},
	} {
		login := config.Copy()
		login.User, login.Password = lane.role, lane.password
		delete(login.RuntimeParams, "role")
		if err := r.startLane(ctx, index, lane.name, login); err != nil {
			r.close()
			return nil, err
		}
	}
	return r, nil
}

func (r *browserRingingReceiver) startLane(ctx context.Context, index int, name string, login *pgx.ConnConfig) error {
	lane := &browserReceiptLane{db: stdlib.OpenDB(*login), completed: make(chan struct{})}
	r.lanes[index] = lane
	var account string
	if lane.db.QueryRowContext(ctx, `SELECT session_user`).Scan(&account) != nil || account != login.User {
		return errors.New("browser ringing receipt lane did not use its restricted database login")
	}
	server, client, roots, err := browserRingingPKI(name)
	if err != nil {
		return err
	}
	lane.leaf = sha256.Sum256(client.Leaf.Raw)
	lane.identity, lane.roots = client, roots
	if _, err := r.fixture.db.ExecContext(ctx, `INSERT INTO v2_voice.callback_receipt_pilot_registry
		(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,true,$4,$5 FROM pg_catalog.pg_roles WHERE rolname=$6`,
		lane.leaf[:], r.scope.Tenant, r.scope.Attempt, client.Leaf.NotBefore, client.Leaf.NotAfter, login.User); err != nil {
		return errors.New("could not register the browser ringing receipt lane for the exact attempt")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	lane.address = listener.Addr().String()
	lane.client, err = callbackreceipt.NewClient(lane.address, client, roots)
	if err != nil {
		_ = listener.Close()
		return err
	}
	next := callbackreceipt.NewHandler(lane.db, callbackreceipt.ReceiverName)
	lane.server = &http.Server{
		TLSConfig: callbackreceipt.ServerTLS(server, roots), ReadHeaderTimeout: time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 14 * time.Second, IdleTimeout: 3 * time.Second, MaxHeaderBytes: 4 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { r.receive(index, next, w, req) }),
	}
	go func() { _ = lane.server.ServeTLS(listener, "", "") }()
	return nil
}

func (r *browserRingingReceiver) receive(index int, next http.Handler, w http.ResponseWriter, req *http.Request) {
	lane := r.lanes[index]
	if req.TLS == nil || len(req.TLS.PeerCertificates) != 1 || sha256.Sum256(req.TLS.PeerCertificates[0].Raw) != lane.leaf {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	select {
	case <-r.expectedReady:
	case <-req.Context().Done():
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, callbackreceipt.MaxBodyBytes))
	want, canonicalErr := r.expected[index].CanonicalBody()
	if err != nil || canonicalErr != nil || !bytes.Equal(body, want) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	select {
	case <-r.allowDelivery:
	case <-req.Context().Done():
		return
	}
	if index == 1 && r.lanes[0].accepted.Load() != 2 {
		w.WriteHeader(http.StatusConflict)
		return
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	first := httptest.NewRecorder()
	next.ServeHTTP(first, req)
	var ack callbackreceipt.Ack
	if first.Code != http.StatusOK || !wirejson.Decode(first.Body.Bytes(), &ack) || !ack.Matches(r.expected[index]) {
		if first.Code == http.StatusOK {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			w.WriteHeader(first.Code)
		}
		return
	}
	accepted := lane.accepted.Add(1)
	switch {
	case index == 0 && accepted == 1 && ack.Outcome == "stored":
		// Use the separate owner connection after the handler committed. The
		// recorder never passed any response bytes to this request's socket.
		at, err := r.verifyInbox(req.Context(), 1)
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		r.committedAt = at
		fmt.Printf("TIMER_BROWSER_B_COMMITTED %s %s %d %s\n", r.nonce, ack.Boot, ack.Sequence, ack.Digest)
		select {
		case <-req.Context().Done():
			close(r.faultCanceled)
		case <-r.release:
		}
		panic(http.ErrAbortHandler)
	case index == 0 && accepted == 2 && ack.Outcome == "replayed":
		select {
		case <-r.faultCanceled:
		case <-req.Context().Done():
			panic(http.ErrAbortHandler)
		}
	case index == 1 && accepted == 1 && ack.Outcome == "stored" && r.lanes[0].accepted.Load() == 2:
	default:
		panic(http.ErrAbortHandler)
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(first.Body.Bytes()); err != nil {
		panic(http.ErrAbortHandler)
	}
	close(lane.completed)
}

func (r *browserRingingReceiver) publish() error {
	delivery := struct {
		Typed  string `json:"typed"`
		Legacy string `json:"legacy"`
	}{r.lanes[0].address, r.lanes[1].address}
	if err := publishBrowserRingingJSON("delivery.json", delivery); err != nil {
		return err
	}
	return publishBrowserRingingJSON("request.json", struct {
		Nonce string                              `json:"nonce"`
		Scope callbackreceipt.Scope               `json:"scope"`
		Token callbackstationqa.NoAnswerReadToken `json:"token"`
	}{r.nonce, r.scope, r.token})
}

func (r *browserRingingReceiver) verifyDelivery(ctx context.Context, a callbackstationqa.NativeFact, b callbackstationqa.NoAnswerFact) error {
	r.expected = [2]callbackreceipt.Receipt{
		{Scope: r.scope, Kind: "recipient_no_answer", Leg: r.scope.Recipient, Sequence: uint64(b.Terminal.Sequence), At: b.Terminal.At, TimerUTCMicros: b.TimerUTCMicros},
		{Scope: r.scope, Kind: "station_terminal", Leg: r.scope.Station, Sequence: uint64(a.Sequence), At: a.At},
	}
	if !r.expected[0].Valid() || !r.expected[1].Valid() || r.expected[0].Sequence == r.expected[1].Sequence {
		return errors.New("independent browser terminal receipts were invalid")
	}
	close(r.expectedReady)
	verify, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	if err := r.verifyCrossedLanes(verify); err != nil {
		return err
	}
	close(r.allowDelivery)
	for _, lane := range r.lanes {
		select {
		case <-lane.completed:
		case <-verify.Done():
			return errors.New("browser observer recovery did not complete both authenticated receipt lanes")
		}
	}
	if err := waitBrowserRingingSignal(verify, "/voice-runtime/timer-observer-replayed", r.nonce); err != nil {
		return err
	}
	at, err := r.verifyInbox(verify, 2)
	if err != nil || !at.Equal(r.committedAt) || r.lanes[0].accepted.Load() != 2 || r.lanes[1].accepted.Load() != 1 {
		return errors.New("authenticated browser recovery did not preserve exactly the original typed receipt")
	}
	if err := r.fixture.assertNoAnswerReservationHeld(verify); err != nil {
		return err
	}
	fmt.Println("TIMER_BROWSER_RECEIPTS owner_ringing_before_timer crossed_lanes_denied")
	fmt.Println("TIMER_BROWSER_RECEIPTS exact_native_pair typed_replayed legacy_stored original_commit_time_preserved")
	if apply := r.fixture.joined.ringingApply; apply != nil {
		return apply.apply(ctx, r.scope, r.expected)
	}
	r.fixture.setState("no_answer_receipts_held", "exact_no_answer_receipts_capacity_still_held")
	return nil
}

func (r *browserRingingReceiver) verifyCrossedLanes(ctx context.Context) error {
	for i, lane := range r.lanes {
		if ack, err := callbackreceipt.Send(ctx, lane.client, r.expected[1-i]); err == nil || ack.Valid() {
			return errors.New("browser receipt lane accepted the other role's receipt")
		}
		crossed, err := callbackreceipt.NewClient(lane.address, r.lanes[1-i].identity, lane.roots)
		if err != nil {
			return err
		}
		if ack, err := callbackreceipt.Send(ctx, crossed, r.expected[i]); err == nil || ack.Valid() {
			crossed.CloseIdleConnections()
			return errors.New("browser receipt lane accepted the other role's certificate")
		}
		crossed.CloseIdleConnections()
	}
	_, err := r.verifyInbox(ctx, 0)
	return err
}

func (r *browserRingingReceiver) verifyInbox(ctx context.Context, want int) (time.Time, error) {
	rows, err := r.fixture.db.QueryContext(ctx, `SELECT kind,canonical_body,digest,stored_at
		FROM v2_voice.callback_receipt_pilot_inbox WHERE tenant_id=$1 AND attempt_id=$2 ORDER BY kind`, r.scope.Tenant, r.scope.Attempt)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	var typed time.Time
	count := 0
	for rows.Next() {
		var kind string
		var body, digest []byte
		var at time.Time
		if count >= want || rows.Scan(&kind, &body, &digest, &at) != nil {
			return time.Time{}, errors.New("unexpected browser ringing receipt row")
		}
		expected, err := r.expected[count].CanonicalBody()
		if err != nil || kind != r.expected[count].Kind || !bytes.Equal(body, expected) || hex.EncodeToString(digest) != r.expected[count].Digest() || at.IsZero() {
			return time.Time{}, errors.New("committed browser ringing receipt differed from native proof")
		}
		if count == 0 {
			typed = at
		}
		count++
	}
	if rows.Err() != nil || count != want {
		return time.Time{}, errors.New("browser ringing inbox had an unexpected receipt count")
	}
	return typed, nil
}

func (r *browserRingingReceiver) close() {
	close(r.release)
	for _, lane := range r.lanes {
		if lane != nil {
			if lane.client != nil {
				lane.client.CloseIdleConnections()
			}
			if lane.server != nil {
				_ = lane.server.Close()
			}
			_ = lane.db.Close()
		}
	}
}

func (fixture *stationQAFixture) assertNoAnswerReservationHeld(ctx context.Context) error {
	var held bool
	err := fixture.db.QueryRowContext(ctx, `SELECT r.state='reserved' AND i.state='callback_reserved'
		AND i.assigned_agent_id=r.agent_id AND i.revision=r.offer_revision+1 AND c.settled_at IS NULL
		AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.final_outcome IS NULL
		AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL
		AND NOT EXISTS (SELECT FROM v2_routing.outbox e WHERE e.tenant_id=i.tenant_id AND e.interaction_id=i.id
		  AND e.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed'))
		FROM v2_voice.callback_reservations r
		JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND r.agent_id=$3 AND r.session_hash=$4 AND c.runtime_id=$5`,
		fixture.tenant, fixture.attempt, fixture.agent, fixture.session[:], fixture.scope.RuntimeID).Scan(&held)
	if err != nil || !held {
		return routing.ErrConflict
	}
	return nil
}

func publishBrowserRingingJSON(name string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil || len(body) > 4096 {
		return errors.New("browser ringing control payload invalid")
	}
	return publishBrowserRingingFile(name, body)
}

func publishBrowserRingingFile(name string, body []byte) error {
	file, err := os.CreateTemp(ringingObserverControl, ".ringing-")
	if err != nil {
		return errors.New("could not stage browser observer control file")
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(body); err != nil {
		return err
	}
	if err := file.Chown(-1, 65532); err != nil {
		return err
	}
	if err := file.Chmod(0640); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return unix.Renameat2(unix.AT_FDCWD, file.Name(), unix.AT_FDCWD,
		filepath.Join(ringingObserverControl, name), unix.RENAME_NOREPLACE)
}

func waitBrowserRingingSignal(ctx context.Context, path, nonce string) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err == nil {
			info, statErr := file.Stat()
			body, readErr := io.ReadAll(io.LimitReader(file, 38))
			closeErr := file.Close()
			if statErr != nil || !info.Mode().IsRegular() || readErr != nil || closeErr != nil || string(body) != nonce+"\n" {
				return errors.New("browser ringing barrier did not match its exact nonce")
			}
			return os.Remove(path)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return errors.New("browser ringing observer barrier unavailable")
		}
	}
}

func browserRingingPKI(name string) (tls.Certificate, tls.Certificate, *x509.CertPool, error) {
	server, client, roots, caDER, err := issueBrowserRingingPKI()
	if err != nil {
		return tls.Certificate{}, tls.Certificate{}, nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(client.PrivateKey)
	if err != nil {
		return tls.Certificate{}, tls.Certificate{}, nil, err
	}
	for _, file := range []struct {
		name, kind string
		der        []byte
	}{
		{"ca.pem", "CERTIFICATE", caDER},
		{"client.pem", "CERTIFICATE", client.Certificate[0]},
		{"client-key.pem", "PRIVATE KEY", private},
	} {
		if err := publishBrowserRingingFile(strings.Join([]string{name, file.name}, "-"),
			pem.EncodeToMemory(&pem.Block{Type: file.kind, Bytes: file.der})); err != nil {
			return tls.Certificate{}, tls.Certificate{}, nil, err
		}
	}
	return server, client, roots, nil
}

func issueBrowserRingingPKI() (tls.Certificate, tls.Certificate, *x509.CertPool, []byte, error) {
	now := time.Now().UTC().Truncate(time.Second)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(2 * time.Minute)}
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, tls.Certificate{}, nil, nil, err
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, public, key)
	if err != nil {
		return tls.Certificate{}, tls.Certificate{}, nil, nil, err
	}
	cert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return tls.Certificate{}, tls.Certificate{}, nil, nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	leaf := func(serial int64, dns string, usage x509.ExtKeyUsage) (tls.Certificate, error) {
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return tls.Certificate{}, err
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{dns},
			NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
		der, err := x509.CreateCertificate(rand.Reader, template, cert, public, key)
		if err != nil {
			return tls.Certificate{}, err
		}
		parsed, err := x509.ParseCertificate(der)
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private, Leaf: parsed}, err
	}
	server, err := leaf(2, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return tls.Certificate{}, tls.Certificate{}, nil, nil, err
	}
	client, err := leaf(3, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	if err != nil {
		return tls.Certificate{}, tls.Certificate{}, nil, nil, err
	}
	return server, client, roots, caDER, nil
}
