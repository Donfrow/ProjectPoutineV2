//go:build callbackstationqa

package routing

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/wirejson"
)

const callbackReceiptRuntimeLogin = "v2_callback_receipt_runtime_qa"

func TestCallbackReceiptIngressPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_RECEIPT_INGRESS") != "1" {
		t.Skip("requires the disposable authenticated callback receipt ingress")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	config := callbackReceiptRuntimeConfig(t, ctx)
	runtime := openCallbackReceiptRuntime(t, ctx, config)
	installCallbackReceiptSyncCheck(t, owner, ctx)
	f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, router, 0))
	f.begin(t)
	f.authorize(t)

	scope := callbackreceipt.Scope{
		Tenant: f.tenant, Binding: f.binding, Observation: f.scope.Station.ObservationID,
		Runtime: f.scope.Station.RuntimeID, AdapterBoot: f.scope.Station.AdapterBoot, SwitchCore: f.scope.Station.SwitchCore,
		Attempt: f.reservation.AttemptID, Station: f.scope.StationLeg, Recipient: f.scope.RecipientLeg,
		TokenDigest: hex.EncodeToString(f.scope.TokenDigest[:]), Deadline: f.reservation.Deadline,
		ParkAt: f.park.At, ParkSequence: uint64(f.park.Sequence),
	}
	bridge := callbackReceiptFixtureFact(t, f, scope, "bridge", 20, scope.Station, scope.Recipient)
	station := callbackReceiptFixtureFact(t, f, scope, "station_terminal", 30, scope.Station, "")
	recipient := callbackReceiptFixtureFact(t, f, scope, "recipient_terminal", 40, scope.Recipient, "")

	ca := newCallbackReceiptTestCA(t)
	foreignCA := newCallbackReceiptTestCA(t)
	serverLeaf := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	witness := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	wrongLeaf := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	wrongName := ca.leaf(t, "unrelated-observer.projectpoutine-v2.internal", x509.ExtKeyUsageClientAuth)
	wrongIssuer := foreignCA.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	fingerprint := sha256.Sum256(witness.Leaf.Raw)
	f.exec(t, `INSERT INTO v2_voice.callback_receipt_pilot_registry
		(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,true,$4,$5 FROM pg_catalog.pg_roles WHERE rolname=$6`,
		fingerprint[:], f.tenant, scope.Attempt, witness.Leaf.NotBefore, witness.Leaf.NotAfter, callbackReceiptRuntimeLogin)

	var dropResponse, dropped atomic.Bool
	handler := callbackreceipt.NewHandler(runtime, callbackreceipt.ReceiverName)
	srv := newCallbackReceiptTestServer(t, serverLeaf, ca.roots(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !dropResponse.CompareAndSwap(true, false) {
			handler.ServeHTTP(w, r)
			return
		}
		// The real handler commits before writing the positive status into this
		// recorder. Discard its response on the actual TLS socket.
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, r)
		if recorder.Code == http.StatusOK && recorder.Body.Len() != 0 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				dropped.Store(true)
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	client := newCallbackReceiptTestClient(t, srv, witness, ca.roots())
	body := callbackReceiptFixtureBody(t, bridge)
	assertCallbackReceiptSQLPermissions(t, ctx, runtime, router, fingerprint, body)

	noIdentity := newCallbackReceiptTestClient(t, srv, witness, ca.roots())
	noIdentity.Transport.(*http.Transport).TLSClientConfig.Certificates = nil
	for name, denied := range map[string]*http.Client{
		"missing client certificate": noIdentity,
		"untrusted issuer":           newCallbackReceiptTestClient(t, srv, wrongIssuer, ca.roots()),
	} {
		t.Run(name, func(t *testing.T) {
			if status, _, err := requestCallbackReceipt(ctx, denied, body, nil); status != 0 || err == nil {
				t.Fatal("unverified witness reached the receipt HTTP handler")
			}
		})
	}
	assertCallbackReceiptHTTPStatus(t, ctx, newCallbackReceiptTestClient(t, srv, wrongLeaf, ca.roots()), body,
		http.StatusForbidden, http.Header{"X-Forwarded-Client-Cert": {hex.EncodeToString(fingerprint[:])}})
	assertCallbackReceiptHTTPStatus(t, ctx, newCallbackReceiptTestClient(t, srv, wrongName, ca.roots()), body, http.StatusForbidden, nil)
	unknown, foreign, wrongBoot := bridge, bridge, bridge
	unknown.Scope.Attempt = f.sibling.request
	foreign.Scope.Tenant = f.sibling.request
	wrongBoot.Scope.SwitchCore = f.sibling.request
	for _, denied := range []callbackreceipt.Receipt{unknown, foreign, wrongBoot} {
		assertCallbackReceiptHTTPStatus(t, ctx, client, callbackReceiptFixtureBody(t, denied), http.StatusForbidden, nil)
	}
	assertCallbackReceiptHTTPStatus(t, ctx, client, append(bytes.Clone(body), ' '), http.StatusBadRequest, nil)
	assertCallbackReceiptInboxCount(t, f, 0)

	removeFault := installCallbackReceiptCommitFailure(t, f)
	assertCallbackReceiptHTTPStatus(t, ctx, client, callbackReceiptFixtureBody(t, station), http.StatusServiceUnavailable, nil)
	assertCallbackReceiptInboxCount(t, f, 0)
	removeFault()
	assertConcurrentExactCallbackReceipt(t, ctx, client, station)
	assertCallbackReceiptInboxCount(t, f, 1)
	f.assertCapacityHeld(t)

	impossible := bridge
	impossible.Sequence = station.Sequence + 1
	assertCallbackReceiptHTTPStatus(t, ctx, client, callbackReceiptFixtureBody(t, impossible), http.StatusConflict, nil)
	assertCallbackReceiptInboxCount(t, f, 1)

	variant := bridge
	variant.At = bridge.At.Add(time.Microsecond)
	bridge = assertConcurrentCallbackReceiptConflict(t, ctx, client, bridge, variant)
	body = callbackReceiptFixtureBody(t, bridge)
	changed, conflictingKind := bridge, bridge
	changed.At = bridge.At.Add(2 * time.Microsecond)
	conflictingKind.Sequence++
	for _, collision := range []callbackreceipt.Receipt{changed, conflictingKind} {
		assertCallbackReceiptHTTPStatus(t, ctx, client, callbackReceiptFixtureBody(t, collision), http.StatusConflict, nil)
	}
	assertCallbackReceiptInboxCount(t, f, 2)

	dropResponse.Store(true)
	if ack, err := callbackreceipt.Send(ctx, client, recipient); err == nil || ack != (callbackreceipt.Ack{}) || !dropped.Load() {
		t.Fatalf("lost committed TLS response unexpectedly acknowledged a receipt: %+v, %v", ack, err)
	}
	assertCallbackReceiptInboxCount(t, f, 3)
	client.CloseIdleConnections()
	srv.Close()
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}

	// Bring up a new receiver and a fresh database pool, using the same narrow
	// login. Only durable database state can return replayed here.
	restartedDB := openCallbackReceiptRuntime(t, ctx, config)
	restarted := newCallbackReceiptTestServer(t, serverLeaf, ca.roots(), callbackreceipt.NewHandler(restartedDB, callbackreceipt.ReceiverName))
	restartedClient := newCallbackReceiptTestClient(t, restarted, witness, ca.roots())
	for _, fact := range []callbackreceipt.Receipt{recipient, bridge, station} {
		assertCallbackReceiptSent(t, ctx, restartedClient, fact, "replayed")
	}
	assertCallbackReceiptInboxCount(t, f, 3)

	f.exec(t, `UPDATE v2_voice.callback_receipt_pilot_registry SET enabled=false
		WHERE leaf_fingerprint=$1 AND tenant_id=$2 AND attempt_id=$3`, fingerprint[:], f.tenant, scope.Attempt)
	var reused atomic.Bool
	reusedCtx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) },
	})
	assertCallbackReceiptHTTPStatus(t, reusedCtx, restartedClient, body, http.StatusForbidden, nil)
	if !reused.Load() {
		t.Fatal("registry revocation did not exercise an already-authenticated TLS connection")
	}
	assertCallbackReceiptInboxCount(t, f, 3)
	f.assertCapacityHeld(t)
	f.assertOutbox(t, 0, 0, 0)
	var stillHeld bool
	f.scan(t, `SELECT j.bridge_seq IS NULL AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL
		AND j.finalized_at IS NULL AND c.settled_at IS NULL
		FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		WHERE j.tenant_id=$1 AND j.attempt_id=$2`, []any{f.tenant, scope.Attempt}, &stillHeld)
	if !stillHeld {
		t.Fatal("inbox evidence mutated joined work or released native capacity")
	}
}

func callbackReceiptRuntimeConfig(t *testing.T, ctx context.Context) *pgx.ConnConfig {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil {
		t.Fatal("could not read disposable callback receipt database settings")
	}
	password := os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD")
	if config.User != "station_qa" || password == "" || password == config.Password ||
		password == os.Getenv("V2_CALLBACK_STATION_AUTHORITY_PASSWORD") {
		t.Fatal("receipt ingestion requires credentials distinct from the maintenance and station claim roles")
	}
	admin := config.Copy()
	delete(admin.RuntimeParams, "role")
	admin.Password = password
	conn, err := pgx.ConnectConfig(ctx, admin)
	if err == nil {
		_ = conn.Close(ctx)
		t.Fatal("receipt-ingestion password authenticated as the disposable administrator")
	}
	var denied *pgconn.PgError
	if !errors.As(err, &denied) || denied.Code != "28P01" {
		t.Fatal("administrator did not reject the receipt-ingestion password")
	}
	config.User, config.Password = callbackReceiptRuntimeLogin, password
	delete(config.RuntimeParams, "role")
	if config.RuntimeParams == nil {
		config.RuntimeParams = make(map[string]string)
	}
	config.RuntimeParams["synchronous_commit"] = "off"
	return config
}

func openCallbackReceiptRuntime(t *testing.T, ctx context.Context, config *pgx.ConnConfig) *sql.DB {
	t.Helper()
	db := stdlib.OpenDB(*config.Copy())
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	var login, effective, database string
	if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&login, &effective, &database); err != nil || login != callbackReceiptRuntimeLogin || effective != login || database != config.Database {
		t.Fatal("did not authenticate as the exact disposable receipt-ingress login")
	}
	var setting string
	if err := db.QueryRowContext(ctx, `SHOW synchronous_commit`).Scan(&setting); err != nil || setting != "off" {
		t.Fatal("could not exercise an asynchronous connection default")
	}
	return db
}

func installCallbackReceiptSyncCheck(t *testing.T, owner *sql.DB, ctx context.Context) {
	t.Helper()
	for _, query := range []string{
		`CREATE FUNCTION v2_voice.qa_check_callback_receipt_sync() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				IF current_setting('synchronous_commit') <> 'on' THEN
					RAISE EXCEPTION 'disposable callback receipt used asynchronous commit';
				END IF;
				RETURN NULL;
			END $$`,
		`CREATE CONSTRAINT TRIGGER qa_check_callback_receipt_sync AFTER INSERT ON v2_voice.callback_receipt_pilot_inbox
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION v2_voice.qa_check_callback_receipt_sync()`,
	} {
		if _, err := owner.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, query := range []string{
			`DROP TRIGGER qa_check_callback_receipt_sync ON v2_voice.callback_receipt_pilot_inbox`,
			`DROP FUNCTION v2_voice.qa_check_callback_receipt_sync()`,
		} {
			if _, err := owner.ExecContext(cleanup, query); err != nil {
				t.Error(err)
			}
		}
	})
}

func assertCallbackReceiptSQLPermissions(t *testing.T, ctx context.Context, runtime *sql.DB, router *Store, fingerprint [32]byte, body []byte) {
	t.Helper()
	for _, query := range []string{
		`SELECT * FROM v2_voice.callback_receipt_pilot_registry LIMIT 0`,
		`SELECT * FROM v2_voice.callback_receipt_pilot_inbox LIMIT 0`,
		`DELETE FROM v2_voice.callback_receipt_pilot_inbox WHERE false`,
		`UPDATE v2_voice.callback_receipt_pilot_registry SET enabled=true WHERE false`,
		`UPDATE v2_voice.callback_station_claims SET settled_at=clock_timestamp() WHERE false`,
		`SET ROLE v2_callback_receipt_executor`,
		`SET ROLE v2_routing`,
	} {
		_, err := runtime.ExecContext(ctx, query)
		assertCallbackReceiptSQLDenied(t, query, err)
	}
	_, err := router.db.ExecContext(ctx, `SELECT * FROM v2_voice.pilot_store_callback_receipt($1::bytea,$2::bytea)`, fingerprint[:], body)
	assertCallbackReceiptSQLDenied(t, "ordinary routing role receipt execute", err)
	for _, malformed := range [][]byte{
		append(bytes.Clone(body), ' '),
		append([]byte(`{"kind":"bridge",`), body[1:]...),
	} {
		var count int
		if err := runtime.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.pilot_store_callback_receipt($1::bytea,$2::bytea)`,
			fingerprint[:], malformed).Scan(&count); err != nil || count != 0 {
			t.Fatalf("direct ingress SQL accepted noncanonical bytes: rows=%d, err=%v", count, err)
		}
	}
}

func assertCallbackReceiptSQLDenied(t *testing.T, name string, err error) {
	t.Helper()
	var denied *pgconn.PgError
	if !errors.As(err, &denied) || denied.Code != "42501" {
		t.Fatalf("callback receipt SQL permission was not denied for %s: %v", name, err)
	}
}

func callbackReceiptFixtureFact(t *testing.T, f callbackJoinFixture, scope callbackreceipt.Scope, kind string, sequence int64, leg, peer string) callbackreceipt.Receipt {
	t.Helper()
	fact := f.fact(t, sequence)
	return (callbackreceipt.Receipt{Scope: scope, Kind: kind, Sequence: uint64(fact.Sequence), At: fact.At, Leg: leg, Peer: peer}).Canonical()
}

func callbackReceiptFixtureBody(t *testing.T, receipt callbackreceipt.Receipt) []byte {
	t.Helper()
	body, err := receipt.CanonicalBody()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func assertCallbackReceiptInboxCount(t *testing.T, f callbackJoinFixture, want int) {
	t.Helper()
	var count int
	f.scan(t, `SELECT count(*) FROM v2_voice.callback_receipt_pilot_inbox WHERE tenant_id=$1 AND attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID}, &count)
	if count != want {
		t.Fatalf("durable callback receipt inbox count = %d, want %d", count, want)
	}
}

func installCallbackReceiptCommitFailure(t *testing.T, f callbackJoinFixture) func() {
	t.Helper()
	f.exec(t, `CREATE FUNCTION v2_voice.qa_fail_callback_receipt_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'disposable receipt commit fault'; END $$`)
	f.exec(t, `CREATE CONSTRAINT TRIGGER qa_fail_callback_receipt_commit AFTER INSERT ON v2_voice.callback_receipt_pilot_inbox
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION v2_voice.qa_fail_callback_receipt_commit()`)
	cleanup := func() {
		t.Helper()
		f.exec(t, `DROP TRIGGER IF EXISTS qa_fail_callback_receipt_commit ON v2_voice.callback_receipt_pilot_inbox`)
		f.exec(t, `DROP FUNCTION IF EXISTS v2_voice.qa_fail_callback_receipt_commit()`)
	}
	t.Cleanup(cleanup)
	return cleanup
}

func assertCallbackReceiptSent(t *testing.T, ctx context.Context, client *http.Client, fact callbackreceipt.Receipt, want string) {
	t.Helper()
	ack, err := callbackreceipt.Send(ctx, client, fact)
	if err != nil || ack != (callbackreceipt.Ack{Boot: fact.Scope.SwitchCore, Sequence: fact.Sequence, Digest: fact.Digest(), Outcome: want}) {
		t.Fatalf("exact callback receipt did not return %s: %+v, %v", want, ack, err)
	}
}

type callbackReceiptRaceResult struct {
	index int
	code  int
	body  []byte
	err   error
}

func raceCallbackReceiptPosts(t *testing.T, ctx context.Context, client *http.Client, facts [2]callbackreceipt.Receipt) [2]callbackReceiptRaceResult {
	t.Helper()
	start := make(chan struct{})
	replies := make(chan callbackReceiptRaceResult, len(facts))
	for index, fact := range facts {
		body := callbackReceiptFixtureBody(t, fact)
		go func() {
			<-start
			code, response, err := requestCallbackReceipt(ctx, client, body, nil)
			replies <- callbackReceiptRaceResult{index: index, code: code, body: response, err: err}
		}()
	}
	close(start)
	var result [2]callbackReceiptRaceResult
	for range result {
		select {
		case reply := <-replies:
			result[reply.index] = reply
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	return result
}

func assertConcurrentExactCallbackReceipt(t *testing.T, ctx context.Context, client *http.Client, fact callbackreceipt.Receipt) {
	t.Helper()
	replies := raceCallbackReceiptPosts(t, ctx, client, [2]callbackreceipt.Receipt{fact, fact})
	outcomes := map[string]int{}
	for _, reply := range replies {
		var ack callbackreceipt.Ack
		if reply.err != nil || reply.code != http.StatusOK || !wirejson.Decode(reply.body, &ack) || !ack.Matches(fact) {
			t.Fatalf("exact concurrent receipt returned unexpected HTTP status or acknowledgment: status=%d err=%v", reply.code, reply.err)
		}
		outcomes[ack.Outcome]++
	}
	if outcomes["stored"] != 1 || outcomes["replayed"] != 1 {
		t.Fatalf("exact concurrent receipts did not linearize as one storage and one replay: %v", outcomes)
	}
}

func assertConcurrentCallbackReceiptConflict(t *testing.T, ctx context.Context, client *http.Client, left, right callbackreceipt.Receipt) callbackreceipt.Receipt {
	t.Helper()
	facts := [2]callbackreceipt.Receipt{left, right}
	replies := raceCallbackReceiptPosts(t, ctx, client, facts)
	var stored, conflicts int
	var winner callbackreceipt.Receipt
	for _, reply := range replies {
		if reply.err == nil && reply.code == http.StatusConflict && len(reply.body) == 0 {
			conflicts++
			continue
		}
		var ack callbackreceipt.Ack
		if reply.err != nil || reply.code != http.StatusOK || !wirejson.Decode(reply.body, &ack) ||
			!ack.Matches(facts[reply.index]) || ack.Outcome != "stored" {
			t.Fatalf("changed concurrent receipt returned unexpected HTTP status or acknowledgment: status=%d err=%v", reply.code, reply.err)
		}
		stored++
		winner = facts[reply.index]
	}
	if stored != 1 || conflicts != 1 {
		t.Fatalf("changed concurrent receipt outcomes: stored=%d conflicts=%d, want one each", stored, conflicts)
	}
	return winner
}

func requestCallbackReceipt(ctx context.Context, client *http.Client, body []byte, headers http.Header) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+callbackreceipt.ReceiverName+callbackreceipt.Path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 513))
	return resp.StatusCode, data, err
}

func assertCallbackReceiptHTTPStatus(t *testing.T, ctx context.Context, client *http.Client, body []byte, want int, headers http.Header) {
	t.Helper()
	got, response, err := requestCallbackReceipt(ctx, client, body, headers)
	if err != nil || got != want || len(response) != 0 {
		t.Fatalf("nonacknowledgment status=%d body bytes=%d want=%d, err=%v", got, len(response), want, err)
	}
}

func newCallbackReceiptTestServer(t *testing.T, identity tls.Certificate, roots *x509.CertPool, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ReadHeaderTimeout = 1500 * time.Millisecond
	srv.Config.ReadTimeout = 3 * time.Second
	srv.Config.WriteTimeout = 4 * time.Second
	srv.Config.IdleTimeout = 10 * time.Second
	srv.Config.MaxHeaderBytes = 4 << 10
	srv.TLS = callbackreceipt.ServerTLS(identity, roots)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func newCallbackReceiptTestClient(t *testing.T, srv *httptest.Server, certificate tls.Certificate, roots *x509.CertPool) *http.Client {
	t.Helper()
	client, err := callbackreceipt.NewClient(srv.Listener.Addr().String(), certificate, roots)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

type callbackReceiptTestCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newCallbackReceiptTestCA(t *testing.T) callbackReceiptTestCA {
	t.Helper()
	stamp := time.Now().UTC().Truncate(time.Second)
	key := callbackReceiptTestKey(t)
	root := &x509.Certificate{SerialNumber: callbackReceiptTestSerial(t), NotBefore: stamp.Add(-time.Minute),
		NotAfter: stamp.Add(15 * time.Minute), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	certificate := createCallbackReceiptTestCertificate(t, root, root, &key.PublicKey, key)
	return callbackReceiptTestCA{cert: certificate, key: key}
}

func (c callbackReceiptTestCA) roots() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(c.cert)
	return pool
}

func (c callbackReceiptTestCA) leaf(t *testing.T, name string, usage x509.ExtKeyUsage) tls.Certificate {
	t.Helper()
	key := callbackReceiptTestKey(t)
	leaf := &x509.Certificate{SerialNumber: callbackReceiptTestSerial(t), DNSNames: []string{name},
		NotBefore: c.cert.NotBefore, NotAfter: c.cert.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
	certificate := createCallbackReceiptTestCertificate(t, leaf, c.cert, &key.PublicKey, c.key)
	return tls.Certificate{Certificate: [][]byte{certificate.Raw}, PrivateKey: key, Leaf: certificate}
}

func callbackReceiptTestKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func callbackReceiptTestSerial(t *testing.T) *big.Int {
	t.Helper()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		t.Fatal(err)
	}
	return serial.Add(serial, big.NewInt(1))
}

func createCallbackReceiptTestCertificate(t *testing.T, template, issuer *x509.Certificate,
	publicKey *ecdsa.PublicKey, issuerKey *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	data, err := x509.CreateCertificate(rand.Reader, template, issuer, publicKey, issuerKey)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(data)
	if err != nil {
		t.Fatal(err)
	}
	return certificate
}
