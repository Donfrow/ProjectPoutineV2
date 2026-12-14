//go:build linux && amd64 && callbackstationqa

package main

import (
	"bufio"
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
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/wirejson"
)

const receiptRecoveryDir = "/voice-runtime/receipt-observer"

type stationReceiptRecovery struct {
	fixture   *stationQAFixture
	scope     callbackreceipt.Scope
	child     *receiptObserverProcess
	database  *sql.DB
	server    *http.Server
	address   string
	committed chan callbackreceipt.Ack
	release   chan struct{}
	holdFirst atomic.Bool
}

type receiptObserverProcess struct {
	cmd      *exec.Cmd
	messages <-chan callbackstationqa.ReceiptObserverMessage
	waited   bool
}

func (fixture *stationQAFixture) startReceiptRecovery(ctx, setup context.Context, native callbackstationqa.BridgeScope, park callbackstationqa.NativeFact) (*stationReceiptRecovery, error) {
	scope := (callbackreceipt.Scope{
		Tenant: fixture.tenant, Binding: fixture.binding, Observation: fixture.scope.ObservationID,
		Runtime: fixture.scope.RuntimeID, AdapterBoot: fixture.scope.AdapterBoot, SwitchCore: fixture.scope.SwitchCore,
		Attempt: native.Attempt, Station: native.Station, Recipient: native.Recipient, TokenDigest: hex.EncodeToString(native.Digest[:]),
		Deadline: native.Deadline, ParkAt: park.At, ParkSequence: uint64(park.Sequence),
	}).Canonical()
	if !scope.Valid() {
		return nil, errors.New("observer recovery scope is invalid")
	}
	r := &stationReceiptRecovery{fixture: fixture, scope: scope, committed: make(chan callbackreceipt.Ack, 1), release: make(chan struct{})}
	if err := r.startReceiver(setup); err != nil {
		r.close()
		return nil, err
	}
	child, err := r.startChild(ctx, "capture")
	if err != nil {
		r.close()
		return nil, err
	}
	r.child = child
	if _, err := child.expect(setup, "ready", 0); err != nil {
		r.close()
		return nil, err
	}
	if err := r.checkSpool(setup, "probe", "blocked", 0); err != nil {
		r.close()
		return nil, err
	}
	fmt.Println("CALLBACK_RECEIPT_OBSERVER scope_registered writer_locked subscribed_before_dispatch competing_writer_blocked")
	return r, nil
}

func (r *stationReceiptRecovery) startReceiver(ctx context.Context) error {
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	password := os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD")
	if err != nil || config.User != "station_qa" || config.Host != "127.0.0.1" || config.Port != 5439 ||
		config.Database != "ppv2_offer_qa_browser_station" || !isPrivateReceiptPassword(password) || password == config.Password {
		return errors.New("observer recovery requires independent disposable database credentials")
	}
	const role = "v2_callback_receipt_runtime_qa"
	config.User, config.Password = role, password
	delete(config.RuntimeParams, "role")
	r.database = stdlib.OpenDB(*config)
	var login string
	if err := r.database.QueryRowContext(ctx, `SELECT session_user`).Scan(&login); err != nil || login != role {
		return errors.New("observer recovery database login was refused")
	}
	identity, roots, leaf, err := createReceiptObserverPKI()
	if err != nil {
		return fmt.Errorf("could not prepare disposable observer TLS: %w", err)
	}
	fingerprint := sha256.Sum256(leaf.Raw)
	if _, err := r.fixture.db.ExecContext(ctx, `INSERT INTO v2_voice.callback_receipt_pilot_registry
		(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,true,$4,$5 FROM pg_catalog.pg_roles WHERE rolname=$6`,
		fingerprint[:], r.scope.Tenant, r.scope.Attempt, leaf.NotBefore, leaf.NotAfter, role); err != nil {
		return errors.New("could not register the observer certificate for the exact attempt")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("could not bind the disposable receipt loopback receiver")
	}
	r.address = listener.Addr().String()
	r.holdFirst.Store(!r.fixture.joined.loseProof)
	next := callbackreceipt.NewHandler(r.database, callbackreceipt.ReceiverName)
	r.server = &http.Server{TLSConfig: callbackreceipt.ServerTLS(identity, roots), ReadHeaderTimeout: time.Second,
		ReadTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 3 * time.Second, MaxHeaderBytes: 4 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if !r.holdFirst.CompareAndSwap(true, false) {
				next.ServeHTTP(w, req)
				return
			}
			// PostgreSQL has already committed when the authenticated handler writes
			// its result to this private recorder. No headers or body go to the socket.
			response := httptest.NewRecorder()
			next.ServeHTTP(response, req)
			var ack callbackreceipt.Ack
			if response.Code != http.StatusOK || !wirejson.Decode(response.Body.Bytes(), &ack) || !ack.Valid() || ack.Outcome != "stored" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			r.committed <- ack
			select {
			case <-req.Context().Done():
			case <-r.release:
			}
			panic(http.ErrAbortHandler)
		}),
	}
	go func() { _ = r.server.ServeTLS(listener, "", "") }()
	return nil
}

func isPrivateReceiptPassword(secret string) bool {
	if len(secret) != 64 {
		return false
	}
	_, err := hex.DecodeString(secret)
	return err == nil
}

func (r *stationReceiptRecovery) startChild(ctx context.Context, mode string) (*receiptObserverProcess, error) {
	request := callbackstationqa.ReceiptObserverRequest{Mode: mode, Scope: r.scope}
	if mode == "capture" || mode == "replay" {
		request.Address = r.address
	}
	data, err := json.Marshal(request)
	if err != nil || len(data)+1 > callbackstationqa.MaxReceiptObserverFrameBytes {
		return nil, errors.New("receipt observer request exceeds its frame limit")
	}
	cmd := exec.CommandContext(ctx, "/voice-runtime/station-recipient", "-test.run=^TestCallbackReceiptObserverChild$", "-test.timeout=29s")
	cmd.Env = []string{"V2_CALLBACK_RECEIPT_OBSERVER_CHILD=1"}
	cmd.Stdin = bytes.NewReader(append(data, '\n'))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, errors.New("receipt observer output could not be opened")
	}
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		return nil, errors.New("receipt observer process could not start")
	}
	messages := make(chan callbackstationqa.ReceiptObserverMessage, 9)
	go func() {
		defer close(messages)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 512), callbackstationqa.MaxReceiptObserverFrameBytes)
		for scanner.Scan() {
			var message callbackstationqa.ReceiptObserverMessage
			if !wirejson.Decode(scanner.Bytes(), &message) {
				if scanner.Text() != "PASS" {
					fmt.Fprintln(os.Stderr, "Receipt observer subprocess:", scanner.Text())
				}
				continue
			}
			select {
			case messages <- message:
			case <-ctx.Done():
				return
			}
		}
	}()
	return &receiptObserverProcess{cmd: cmd, messages: messages}, nil
}

func (p *receiptObserverProcess) expect(ctx context.Context, kind string, pending int) (callbackstationqa.ReceiptObserverMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	select {
	case message, ok := <-p.messages:
		if ok && message.Kind == kind && message.Pending == pending {
			return message, nil
		}
		if ok {
			return callbackstationqa.ReceiptObserverMessage{}, fmt.Errorf("unexpected observer phase while waiting for %s (received %s, pending %d)", kind, message.Kind, message.Pending)
		}
	case <-ctx.Done():
	}
	return callbackstationqa.ReceiptObserverMessage{}, fmt.Errorf("receipt observer did not report %s", kind)
}

func (p *receiptObserverProcess) wait() error {
	p.waited = true
	return p.cmd.Wait()
}

func (p *receiptObserverProcess) kill() error {
	if p.waited || p.cmd.Process.Kill() != nil {
		return errors.New("could not kill the exact disposable receipt observer")
	}
	var exit *exec.ExitError
	err := p.wait()
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() && status.Signal() == syscall.SIGKILL {
			return nil
		}
	}
	return errors.New("the exact receipt observer did not exit from SIGKILL")
}

func (p *receiptObserverProcess) close() {
	if !p.waited {
		_ = p.cmd.Process.Kill()
		_ = p.wait()
	}
}

func (r *stationReceiptRecovery) checkSpool(ctx context.Context, mode, phase string, pending int) error {
	p, err := r.startChild(ctx, mode)
	if err != nil {
		return err
	}
	defer p.close()
	if _, err := p.expect(ctx, phase, pending); err != nil {
		return err
	}
	if err := p.wait(); err != nil {
		return fmt.Errorf("receipt observer %s failed", mode)
	}
	return nil
}

func (r *stationReceiptRecovery) awaitBridge(ctx context.Context) error {
	_, err := r.child.expect(ctx, "bridge_saved", 1)
	return err
}

func (r *stationReceiptRecovery) killBeforeTerminals(ctx context.Context) error {
	if err := r.assertInbox(ctx, nil); err != nil {
		return err
	}
	if err := r.child.kill(); err != nil {
		return err
	}
	return r.checkSpool(ctx, "inspect", "inspected", 1)
}

func (r *stationReceiptRecovery) fact(kind, leg, peer string, fact callbackstationqa.NativeFact) callbackreceipt.Receipt {
	return (callbackreceipt.Receipt{Scope: r.scope, Kind: kind, Leg: leg, Peer: peer, Sequence: uint64(fact.Sequence), At: fact.At}).Canonical()
}

func (r *stationReceiptRecovery) replayMissingTerminals(ctx context.Context, native callbackstationqa.BridgeScope, bridge callbackstationqa.NativeFact) error {
	if err := r.fixture.native.VerifyJoinedPairGone(ctx, native); err != nil {
		return err
	}
	if err := r.replay(ctx, native, []callbackreceipt.Receipt{r.fact("bridge", native.Station, native.Recipient, bridge)}, "stored"); err != nil {
		return err
	}
	fmt.Println("CALLBACK_RECEIPT_OBSERVER missing_terminals both_legs_gone bridge_stored zero_terminal_receipts")
	return nil
}

func (r *stationReceiptRecovery) replayWithTerminals(ctx context.Context, native callbackstationqa.BridgeScope, bridge, station, recipient callbackstationqa.NativeFact) error {
	expected := []callbackreceipt.Receipt{
		r.fact("bridge", native.Station, native.Recipient, bridge),
		r.fact("station_terminal", native.Station, "", station),
		r.fact("recipient_terminal", native.Recipient, "", recipient),
	}
	sort.Slice(expected, func(i, j int) bool { return expected[i].Sequence < expected[j].Sequence })
	if _, err := r.child.expect(ctx, "all_saved", len(expected)); err != nil {
		return err
	}
	select {
	case ack := <-r.committed:
		if !ack.Matches(expected[0]) || ack.Outcome != "stored" {
			return errors.New("withheld response did not match the exact committed bridge receipt")
		}
	case <-ctx.Done():
		return errors.New("first receipt never reached PostgreSQL commit")
	case <-time.After(3 * time.Second):
		return errors.New("first receipt commit was unavailable before observer replacement")
	}
	if err := r.assertInbox(ctx, expected[:1]); err != nil {
		return err
	}
	if err := r.child.kill(); err != nil {
		return err
	}
	if err := r.checkSpool(ctx, "inspect", "inspected", len(expected)); err != nil {
		return err
	}
	fmt.Println("CALLBACK_RECEIPT_OBSERVER all_three_durable one_committed_no_response sigkill no_local_ack")
	return r.replay(ctx, native, expected, "replayed", "stored", "stored")
}

func (r *stationReceiptRecovery) replay(ctx context.Context, native callbackstationqa.BridgeScope, expected []callbackreceipt.Receipt, outcomes ...string) error {
	if err := r.fixture.native.VerifyJoinedPairGone(ctx, native); err != nil {
		return err
	}
	replacement, err := r.startChild(ctx, "replay")
	if err != nil {
		return err
	}
	defer replacement.close()
	if replacement.cmd.Process.Pid == r.child.cmd.Process.Pid {
		return errors.New("receipt recovery failed to replace the process identity")
	}
	if _, err := replacement.expect(ctx, "ready", len(expected)); err != nil {
		return err
	}
	for i, receipt := range expected {
		message, err := replacement.expect(ctx, "ack", len(expected)-i-1)
		if err != nil {
			return err
		}
		if !message.Ack.Matches(receipt) || message.Ack.Outcome != outcomes[i] {
			return errors.New("replacement returned an unexpected receipt acknowledgement")
		}
	}
	if _, err := replacement.expect(ctx, "complete", 0); err != nil {
		return err
	}
	if err := replacement.wait(); err != nil {
		return errors.New("replay-only observer did not exit cleanly")
	}
	if err := r.checkSpool(ctx, "inspect", "inspected", 0); err != nil {
		return err
	}
	if err := r.assertInbox(ctx, expected); err != nil {
		return err
	}
	if err := r.fixture.native.VerifyJoinedPairGone(ctx, native); err != nil {
		return err
	}
	var held bool
	err = r.fixture.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		WHERE j.tenant_id=$1 AND j.attempt_id=$2 AND j.bridge_seq IS NOT NULL AND j.finalized_at IS NULL
		AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND r.state='connected'
		AND i.state='callback_active' AND i.assigned_agent_id=r.agent_id)`, r.scope.Tenant, r.scope.Attempt).Scan(&held)
	if err != nil || !held {
		return errors.New("authenticated replay changed callback settlement or occupied capacity")
	}
	fmt.Printf("CALLBACK_RECEIPT_OBSERVER replacement_pid_confirmed outcomes=%v pending=0 matched_inbox=%d connected_capacity_held\n", outcomes, len(expected))
	return nil
}

func (r *stationReceiptRecovery) assertInbox(ctx context.Context, want []callbackreceipt.Receipt) error {
	rows, err := r.fixture.db.QueryContext(ctx, `SELECT canonical_body,digest FROM v2_voice.callback_receipt_pilot_inbox
		WHERE tenant_id=$1 AND attempt_id=$2 ORDER BY sequence`, r.scope.Tenant, r.scope.Attempt)
	if err != nil {
		return errors.New("could not verify the exact committed inbox")
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var body, digest []byte
		if rows.Scan(&body, &digest) != nil || count >= len(want) {
			return errors.New("callback receipt inbox has an unexpected row")
		}
		expected, err := want[count].CanonicalBody()
		if err != nil || !bytes.Equal(body, expected) || hex.EncodeToString(digest) != want[count].Digest() {
			return errors.New("committed callback evidence differs from the independent native witness")
		}
		count++
	}
	if rows.Err() != nil || count != len(want) {
		return fmt.Errorf("exact callback receipt inbox has %d rows, expected %d", count, len(want))
	}
	return nil
}

func (r *stationReceiptRecovery) close() {
	if r.child != nil {
		r.child.close()
	}
	close(r.release)
	if r.server != nil {
		_ = r.server.Close()
	}
	if r.database != nil {
		_ = r.database.Close()
	}
}

func createReceiptObserverPKI() (identity tls.Certificate, roots *x509.CertPool, leaf *x509.Certificate, err error) {
	// This per-attempt fixture CA is never installed in a system trust store.
	if err = os.Mkdir(receiptRecoveryDir, 0700); err != nil {
		return
	}
	if err = os.Chmod(receiptRecoveryDir, 0700); err != nil {
		return
	}
	now := time.Now().UTC().Truncate(time.Second)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(2 * time.Minute)}
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, public, key)
	if err != nil {
		return
	}
	cert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return
	}
	roots = x509.NewCertPool()
	roots.AddCert(cert)
	makeLeaf := func(serial int64, name string, usage x509.ExtKeyUsage) (tls.Certificate, error) {
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return tls.Certificate{}, err
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{name},
			NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
		der, err := x509.CreateCertificate(rand.Reader, template, cert, public, key)
		if err != nil {
			return tls.Certificate{}, err
		}
		parsed, err := x509.ParseCertificate(der)
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private, Leaf: parsed}, err
	}
	identity, err = makeLeaf(2, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return
	}
	witness, err := makeLeaf(3, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	if err != nil {
		return
	}
	leaf = witness.Leaf
	private, err := x509.MarshalPKCS8PrivateKey(witness.PrivateKey)
	if err != nil {
		return
	}
	for _, file := range []struct {
		name, kind string
		der        []byte
	}{
		{"ca.pem", "CERTIFICATE", caDER}, {"client.pem", "CERTIFICATE", witness.Certificate[0]}, {"client-key.pem", "PRIVATE KEY", private},
	} {
		err = os.WriteFile(filepath.Join(receiptRecoveryDir, file.name), pem.EncodeToMemory(&pem.Block{Type: file.kind, Bytes: file.der}), 0600)
		if err != nil {
			return
		}
	}
	return
}
