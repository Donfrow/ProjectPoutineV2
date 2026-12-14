//go:build callbackstationqa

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
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

type browserLinkFixtureResponse struct {
	code int
	body []byte
}

func browserLinkFixturePost(ctx context.Context, client *http.Client, server *httptest.Server,
	host, path string, cookie *http.Cookie, body any, drop bool) (browserLinkFixtureResponse, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return browserLinkFixtureResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+path, bytes.NewReader(payload))
	if err != nil {
		return browserLinkFixtureResponse{}, err
	}
	req.Host = host
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.Header.Set("Origin", "https://"+host)
		req.AddCookie(cookie)
	}
	if drop {
		req.Header.Set("X-Callback-Link-QA-Lose-Reply", "1")
	}
	reply, err := client.Do(req)
	if err != nil {
		return browserLinkFixtureResponse{}, err
	}
	defer reply.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(reply.Body, 24<<10))
	return browserLinkFixtureResponse{code: reply.StatusCode, body: raw}, err
}

type browserLinkFixturePKI struct {
	ca     *x509.CertPool
	issuer *x509.Certificate
	issue  func(string, x509.ExtKeyUsage) tls.Certificate
}

func newBrowserLinkFixturePKI(t *testing.T) browserLinkFixturePKI {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(5 * time.Minute)}
	raw, err := x509.CreateCertificate(rand.Reader, ca, ca, public, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	trust := x509.NewCertPool()
	trust.AddCert(ca)
	serial := int64(1)
	return browserLinkFixturePKI{ca: trust, issuer: ca, issue: func(name string, usage x509.ExtKeyUsage) tls.Certificate {
		t.Helper()
		serial++
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{name},
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter}
		raw, err := x509.CreateCertificate(rand.Reader, template, ca, public, key)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: private}
	}}
}

func (p browserLinkFixturePKI) client(t *testing.T, cert tls.Certificate) *http.Client {
	t.Helper()
	transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, ServerName: voicewire.ServerName, RootCAs: p.ca, Certificates: []tls.Certificate{cert},
	}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 3 * time.Second}
}

func startBrowserLinkFixturePrivate(t *testing.T, pki browserLinkFixturePKI, handler http.Handler,
	verify func(tls.ConnectionState) error, lost chan<- browserLinkFixtureResponse) *httptest.Server {
	t.Helper()
	tracing := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Callback-Link-QA-Lose-Reply") != "1" {
			handler.ServeHTTP(w, r)
			return
		}
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, r)
		lost <- browserLinkFixtureResponse{code: reply.Code, body: bytes.Clone(reply.Body.Bytes())}
		connection, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error("could not drop actual callback-browser private TLS response:", err)
			return
		}
		_ = connection.Close()
	})
	server := httptest.NewUnstartedServer(tracing)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs: pki.ca, Certificates: []tls.Certificate{pki.issue(voicewire.ServerName, x509.ExtKeyUsageServerAuth)},
		VerifyConnection: verify}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func browserLinkFixtureApplication(t *testing.T, config *pgx.ConnConfig) (*application, func()) {
	t.Helper()
	openRole := func(role string) *sql.DB {
		db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET ROLE "+role)
			return err
		}))
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		return db
	}
	work := openRole("v2_routing")
	users := openRole("v2_identity")
	closeRoles := func() { _ = users.Close(); _ = work.Close() }
	t.Cleanup(closeRoles)
	const host = "localhost:28443"
	return &application{host: host, origin: "https://" + host, hashSlots: make(chan struct{}, 1),
		router: routing.New(work), routingDB: work, voice: voice.New(work), identity: identity.New(users), callbackBrowserPendingEnabled: true}, closeRoles
}

func browserLinkFixtureSignIn(t *testing.T, ctx context.Context, api *httptest.Server, host, tenant string) *http.Cookie {
	t.Helper()
	payload, err := json.Marshal(map[string]string{
		"tenant": "hqa-" + tenant, "email": "agent@example.invalid", "password": "Local HTTP callback QA 3473",
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api.URL+"/api/login", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://"+host)
	reply, err := api.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusOK {
		t.Fatalf("could not sign in using the ordinary Agent route: status %d", reply.StatusCode)
	}
	for _, cookie := range reply.Cookies() {
		if cookie.Name == sessionCookie && cookie.Value != "" {
			return cookie
		}
	}
	t.Fatal("normal Agent login did not issue a session")
	return nil
}

func browserLinkFixtureSDP() (string, string) {
	offer := "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 0\r\na=rtpmap:0 PCMU/8000\r\na=rtcp-mux\r\na=fingerprint:sha-256 A0" +
		strings.Repeat(":A0", 31) + "\r\n"
	return offer, offer + "a=candidate:1 1 tcp 100 127.0.0.1 28572 typ host tcptype passive\r\n"
}

func browserLinkFixtureReserve(t *testing.T, post func(string, *http.Cookie, any, int) []byte,
	cookie *http.Cookie) browserIntentFixturePending {
	t.Helper()
	post("/api/agent/availability", cookie, map[string]bool{"available": true}, http.StatusOK)
	var snapshot routing.AgentSnapshot
	raw := post("/api/agent/next", cookie, struct{}{}, http.StatusOK)
	if err := json.Unmarshal(raw, &snapshot); err != nil || snapshot.CallbackOffer == nil || snapshot.Work != nil {
		t.Fatal("normal Agent Next did not return the exact synthetic callback")
	}
	offer := snapshot.CallbackOffer
	raw = post("/api/agent/voice/callback/reserve", cookie, map[string]any{
		"interactionId": offer.ID, "revision": offer.Revision, "requestId": stationServiceFixtureUUID(t),
	}, http.StatusOK)
	var reservation routing.CallbackReservation
	if err := json.Unmarshal(raw, &reservation); err != nil || reservation.State != "reserved" ||
		reservation.InteractionID != offer.ID || offer.OfferExpiresAt == nil || !reservation.Deadline.Equal(*offer.OfferExpiresAt) {
		t.Fatal("normal Agent Reserve did not preserve the original offered callback")
	}
	return browserIntentFixturePending{AttemptID: reservation.AttemptID, InteractionID: offer.ID,
		Revision: offer.Revision + 1, Deadline: reservation.Deadline, RequestID: stationServiceFixtureUUID(t)}
}

type browserLinkFixtureRuntime struct {
	runtime, boot, core string
}

func seedBrowserLinkFixtureRuntime(t *testing.T, ctx context.Context, db *sql.DB,
	state browserIntentFixtureState) browserLinkFixtureRuntime {
	t.Helper()
	scope := browserLinkFixtureRuntime{stationServiceFixtureUUID(t), stationServiceFixtureUUID(t), stationServiceFixtureUUID(t)}
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_station_runtimes
		(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
		SELECT tenant_id,$3,binding,queue_id,$4,$5,id FROM v2_voice.observations
		WHERE tenant_id=$1 AND binding=$2 AND retired_at IS NULL`,
		state.Tenant, state.Binding, scope.runtime, scope.boot, scope.core)
	return scope
}

func seedBrowserLinkFixtureAttempt(t *testing.T, ctx context.Context, db *sql.DB, state browserIntentFixtureState,
	native browserLinkFixtureRuntime, reservation browserIntentFixturePending, executor, adapter tls.Certificate,
	verifiedToken ...[32]byte) (voicewire.CallbackBrowserLinkScope, stationServiceAttemptFixture) {
	t.Helper()
	scope := voicewire.CallbackBrowserLinkScope{Tenant: state.Tenant, Runtime: native.runtime, AdapterBoot: native.boot,
		Attempt: reservation.AttemptID, Request: reservation.RequestID, Revision: reservation.Revision, Grant: stationServiceFixtureUUID(t)}
	station := stationServiceAttemptFixture{tenant: state.Tenant, attempt: scope.Attempt, runtime: scope.Runtime,
		request: stationServiceFixtureUUID(t), task: reservation.InteractionID, deadline: reservation.Deadline}
	if err := db.QueryRowContext(ctx, `SELECT agent_id FROM v2_voice.callback_reservations
		WHERE tenant_id=$1 AND attempt_id=$2`, state.Tenant, scope.Attempt).Scan(&station.agent); err != nil {
		t.Fatal(err)
	}
	token := sha256.Sum256([]byte("disposable browser link station token " + scope.Attempt))
	if len(verifiedToken) == 1 {
		token = verifiedToken[0]
	}
	fingerprint := sha256.Sum256(adapter.Certificate[0])
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_station_service_intents
		(tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled,evidence_version,claim_mode)
		VALUES ($1,$2,$3,$4,$5,true,2,'browser')`, state.Tenant, scope.Attempt, scope.Runtime, station.request, token[:])
	grantStationServiceFixture(t, ctx, db, station, callbackStationServiceExecutor, "claim", executor)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_browser_station_links
		(tenant_id,attempt_id,runtime_id,adapter_grant_id,adapter_boot,leaf_fingerprint,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute')`,
		state.Tenant, scope.Attempt, scope.Runtime, scope.Grant, scope.AdapterBoot, fingerprint[:])
	return scope, station
}

func requireBrowserLinkFixtureReply(t *testing.T, got browserLinkFixtureResponse, err error, want int) []byte {
	t.Helper()
	if err != nil || got.code != want {
		t.Fatalf("callback browser link HTTP status %d, want %d: %v", got.code, want, err)
	}
	return got.body
}

func browserLinkFixtureWrongOrigin(t *testing.T, ctx context.Context, api *httptest.Server, host string, cookie *http.Cookie,
	input routing.CallbackBrowserRequest) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api.URL+"/api/agent/voice/callback/browser/poll", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	req.Header.Set("Origin", "https://wrong-origin.invalid")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	reply, err := api.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusForbidden {
		t.Fatalf("ordinary owner Poll accepted a foreign Origin: HTTP %d", reply.StatusCode)
	}
}

func exactBrowserLinkedStationClaimFixture(t *testing.T, ctx context.Context, db *sql.DB,
	station stationServiceAttemptFixture, raw []byte, readyUntil time.Time) {
	t.Helper()
	var response struct {
		stationClaimV2FixtureResponse
		BrowserReadyUntil *time.Time `json:"browserReadyUntil"`
	}
	if err := json.Unmarshal(raw, &response); err != nil || response.BrowserReadyUntil == nil ||
		*response.BrowserReadyUntil != readyUntil.UTC() || !response.IssuedAt.Before(*response.BrowserReadyUntil) ||
		response.BrowserReadyUntil.After(response.Deadline) {
		t.Fatal("fresh linked claim did not return the exact committed browser readiness cutoff")
	}
	canonical, err := json.Marshal(response)
	if err != nil || !bytes.Equal(append(canonical, '\n'), raw) {
		t.Fatal("fresh linked claim did not use the canonical readiness response")
	}
	ordinary, err := json.Marshal(response.stationClaimV2FixtureResponse)
	if err != nil {
		t.Fatal(err)
	}
	exactStationClaimV2Fixture(t, ctx, db, station, append(ordinary, '\n'))
}

type browserLinkFixtureCommit struct{}

// The real authorizer and the executor SQL take the same transaction lock.
// Hold it immediately after the first authorizer commit on the isolated driver.
type browserLinkFixtureLockTracer struct {
	afterCommit chan func()
}

func (trace *browserLinkFixtureLockTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.EqualFold(data.SQL, "commit") {
		return context.WithValue(ctx, browserLinkFixtureCommit{}, true)
	}
	return ctx
}

func (trace *browserLinkFixtureLockTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if data.Err != nil || ctx.Value(browserLinkFixtureCommit{}) != true {
		return
	}
	select {
	case hold := <-trace.afterCommit:
		hold()
	default:
	}
}

func claimBrowserLinkDuringFixtureLock(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	trace *browserLinkFixtureLockTracer, executor *http.Client, endpoint *httptest.Server,
	station stationServiceAttemptFixture, keepBlocked bool,
) browserLinkFixtureResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	blocker, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal("connect disposable Station claim lock holder:", err)
	}
	defer blocker.Close(context.Background())
	lock, err := blocker.Begin(ctx)
	if err != nil {
		t.Fatal("begin disposable Station claim lock holder:", err)
	}
	defer lock.Rollback(context.Background())
	held := make(chan error, 1)
	trace.afterCommit <- func() {
		_, err := lock.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,963634))", station.tenant)
		held <- err
	}
	defer func() {
		select {
		case <-trace.afterCommit:
		default:
		}
	}()
	type result struct {
		reply browserLinkFixtureResponse
		err   error
	}
	finished := make(chan result, 1)
	go func() {
		reply, err := browserLinkFixturePost(ctx, executor, endpoint, voicewire.ServerName,
			callbackStationServiceClaimV2Path, nil, station.claim(), false)
		finished <- result{reply, err}
	}()
	select {
	case err := <-held:
		if err != nil {
			t.Fatal("hold original advisory lock after actual browser authorization:", err)
		}
	case done := <-finished:
		t.Fatalf("original claim returned HTTP %d before the fixture lock was held: %v", done.reply.code, done.err)
	case <-ctx.Done():
		t.Fatal("the actual browser authorization did not commit before the lock challenge")
	}
	observations := make(map[string]time.Time)
	var firstWait time.Time
	tick := time.NewTicker(8 * time.Millisecond)
	defer tick.Stop()
	holder := int32(blocker.PgConn().PID())
	for {
		var role string
		var started time.Time
		err := owner.QueryRowContext(ctx, `SELECT usename,query_start FROM pg_stat_activity
			WHERE datname=current_database() AND usename IN ($1,$2) AND wait_event_type='Lock' AND wait_event='advisory'
			  AND $3=ANY(pg_blocking_pids(pid))`, callbackStationServiceExecutor, callbackBrowserLinkRuntimeRole, holder).
			Scan(&role, &started)
		if err == nil {
			if previous, seen := observations[role]; seen && !previous.Equal(started) {
				t.Fatal("Station claim started an additional lock attempt under the same authority")
			}
			observations[role] = started
			if role == callbackStationServiceExecutor && firstWait.IsZero() {
				firstWait = time.Now()
			}
		} else if err != sql.ErrNoRows {
			t.Fatal("observe exact PostgreSQL Station claim lock waiter:", err)
		}
		if !keepBlocked && len(observations) == 2 && time.Since(firstWait) >= 300*time.Millisecond {
			if err := lock.Rollback(ctx); err != nil {
				t.Fatal("release the exact fixture lock during the second Station claim transaction:", err)
			}
			select {
			case done := <-finished:
				if done.err != nil {
					t.Fatal("recover original mTLS Station claim after lock release:", done.err)
				}
				return done.reply
			case <-ctx.Done():
				t.Fatal("original mTLS Station claim did not recover after one lock timeout")
			}
		}
		select {
		case done := <-finished:
			if !keepBlocked || done.err != nil || len(observations) != 2 {
				t.Fatalf("sustained Station lock did not observe the original claim and its fresh authorizer: blocked=%t transactions=%d err=%v",
					keepBlocked, len(observations), done.err)
			}
			return done.reply
		case <-ctx.Done():
			t.Fatal("timed out observing the exact Station claim lock transactions")
		case <-tick.C:
		}
	}
}

func TestCallbackBrowserLinkPrivateHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_BROWSER_LINK_TEST") != "1" {
		t.Skip("requires the isolated private callback browser link database")
	}
	ctx, stop := context.WithTimeout(context.Background(), 60*time.Second)
	defer stop()
	owner, config := stationServiceFixtureDB(t, ctx)
	state := seedBrowserIntentFixture(t, ctx, owner)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := owner.ExecContext(cleanup, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE tenant_id=$1 AND generation=$2 AND enabled`, state.Tenant, state.Binding); err != nil {
			t.Error("disable the disposable private browser link binding:", err)
		}
	})
	control := stationServiceFixtureLogin(t, ctx, owner, config, "v2_callback_browser_link_control")
	trace := &browserLinkFixtureLockTracer{afterCommit: make(chan func(), 1)}
	runtimeConfig := config.Copy()
	runtimeConfig.Tracer = trace
	runtime := stationServiceFixtureLogin(t, ctx, owner, runtimeConfig, "v2_callback_browser_link_runtime")
	claimDB := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationServiceExecutor)
	evidenceDB := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationServiceWitness)
	for _, pool := range []*sql.DB{owner, control, runtime, claimDB, evidenceDB} {
		pool.SetMaxOpenConns(1)
		pool.SetMaxIdleConns(1)
	}
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_browser_link_epochs (tenant_id,epoch,control_role_oid)
		SELECT $1,0,oid FROM pg_catalog.pg_roles WHERE rolname='v2_callback_browser_link_control'`, state.Tenant)
	native := seedBrowserLinkFixtureRuntime(t, ctx, owner, state)

	var unauthorizedEpoch int64
	err := runtime.QueryRowContext(ctx, `SELECT v2_voice.advance_callback_browser_link_epoch($1)`, state.Tenant).Scan(&unauthorizedEpoch)
	var authError *pgconn.PgError
	if !errors.As(err, &authError) || authError.Code != "42501" {
		t.Fatalf("isolated adapter database role could alter the Platform epoch: %v", err)
	}
	err = runtime.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_browser_station_links`).Scan(&unauthorizedEpoch)
	if !errors.As(err, &authError) || authError.Code != "42501" {
		t.Fatalf("isolated adapter database role obtained direct link table access: %v", err)
	}

	pki := newBrowserLinkFixturePKI(t)
	adapterLeaf := pki.issue(voicewire.CallbackBrowserLinkAdapterName, x509.ExtKeyUsageClientAuth)
	otherLeaf := pki.issue(voicewire.CallbackBrowserLinkAdapterName, x509.ExtKeyUsageClientAuth)
	executorLeaf := pki.issue(callbackStationServiceExecutorName, x509.ExtKeyUsageClientAuth)
	adapter, wrongLeaf, executor := pki.client(t, adapterLeaf), pki.client(t, otherLeaf), pki.client(t, executorLeaf)
	lost := make(chan browserLinkFixtureResponse, 1)
	type receiver struct {
		app     *application
		public  *httptest.Server
		private *httptest.Server
		close   func()
	}
	openReceiver := func() receiver {
		t.Helper()
		app, closeRoles := browserLinkFixtureApplication(t, config)
		var err error
		app.callbackBrowserLink, err = newCallbackBrowserLinkService(ctx, control, runtime, state.Tenant)
		if err != nil {
			t.Fatal("open actual callback-browser link role and epoch:", err)
		}
		t.Cleanup(func() { _ = app.callbackBrowserLink.Close() })
		app.callbackStation, err = newCallbackStationService(ctx, claimDB, evidenceDB)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.callbackStation.attachCallbackBrowserLink(ctx, app.callbackBrowserLink); err != nil {
			t.Fatal(err)
		}
		api := httptest.NewTLSServer(app.routes())
		t.Cleanup(api.Close)
		private := startBrowserLinkFixturePrivate(t, pki, app.privateVoiceHandler(http.NotFoundHandler()), app.verifyPrivateVoiceTLS, lost)
		return receiver{app, api, private, func() {
			api.Close()
			private.Close()
			closeRoles()
		}}
	}
	active := openReceiver()
	ownerSession := browserLinkFixtureSignIn(t, ctx, active.public, active.app.host, state.Tenant)
	siblingSession := browserLinkFixtureSignIn(t, ctx, active.public, active.app.host, state.Tenant)
	if ownerSession.Value == siblingSession.Value {
		t.Fatal("the two same-Agent sessions did not get independent cookies")
	}
	public := func(path string, cookie *http.Cookie, body any, want int) []byte {
		t.Helper()
		got, err := browserLinkFixturePost(ctx, active.public.Client(), active.public, active.app.host, path, cookie, body, false)
		if err != nil || got.code != want {
			t.Fatalf("normal callback browser endpoint %s returned HTTP %d, want %d: %v", path, got.code, want, err)
		}
		return requireBrowserLinkFixtureReply(t, got, err, want)
	}
	private := func(r receiver, client *http.Client, path string, body any, want int) []byte {
		t.Helper()
		got, err := browserLinkFixturePost(ctx, client, r.private, voicewire.ServerName, path, nil, body, false)
		return requireBrowserLinkFixtureReply(t, got, err, want)
	}
	offerSDP, answerSDP := browserLinkFixtureSDP()
	prepare := func() (browserIntentFixturePending, routing.CallbackBrowserRequest, voicewire.CallbackBrowserLinkScope, stationServiceAttemptFixture) {
		t.Helper()
		reservation := browserLinkFixtureReserve(t, public, ownerSession)
		scope, station := seedBrowserLinkFixtureAttempt(t, ctx, owner, state, native, reservation, executorLeaf, adapterLeaf)
		input := routing.CallbackBrowserRequest{AttemptID: reservation.AttemptID, InteractionID: reservation.InteractionID,
			Revision: reservation.Revision, RequestID: reservation.RequestID}
		start := browserIntentFixtureStart{AttemptID: input.AttemptID, InteractionID: input.InteractionID,
			Revision: input.Revision, RequestID: input.RequestID, SDP: offerSDP}
		var pending browserIntentFixturePending
		raw := public(browserIntentStartPath, ownerSession, start, http.StatusOK)
		if err := json.Unmarshal(raw, &pending); err != nil || pending.AttemptID != input.AttemptID || pending.RequestID != input.RequestID ||
			pending.InteractionID != input.InteractionID || pending.Revision != input.Revision || !pending.Deadline.Equal(reservation.Deadline) ||
			pending.State != "pending" || bytes.Contains(raw, []byte("sdp")) {
			t.Fatal("ordinary browser Start did not return a secret-free exact pending receipt")
		}
		return reservation, input, scope, station
	}
	requireNoStationClaim := func(f stationServiceAttemptFixture) {
		t.Helper()
		private(active, executor, callbackStationServiceClaimPath, f.claim(), http.StatusForbidden)
		private(active, executor, callbackStationServiceClaimV2Path, f.claim(), http.StatusForbidden)
		assertStationServiceFixtureCapacity(t, ctx, owner, f, false)
	}
	cancelReservation := func(input routing.CallbackBrowserRequest) {
		t.Helper()
		raw := public("/api/agent/voice/callback/cancel", ownerSession, map[string]string{"attemptId": input.AttemptID}, http.StatusOK)
		var reservation routing.CallbackReservation
		if err := json.Unmarshal(raw, &reservation); err != nil || reservation.State != "cancelled" {
			t.Fatal("pre-claim Agent Cancel did not release its original reservation")
		}
		public("/api/agent/voice/callback/browser/poll", ownerSession, input, http.StatusNotFound)
	}
	readOffer := func(raw []byte, deadline time.Time) voicewire.CallbackBrowserLinkOffer {
		t.Helper()
		var offer voicewire.CallbackBrowserLinkOffer
		if err := json.Unmarshal(raw, &offer); err != nil || offer.Offer != offerSDP ||
			!offer.Deadline.Equal(deadline) || len(offer.Lease) != 64 {
			t.Fatal("private adapter did not receive one exact offer and original cutoff")
		}
		return offer
	}

	first, input, scope, station := prepare()
	requireNoStationClaim(station)
	dropped, err := browserLinkFixturePost(ctx, adapter, active.private, voicewire.ServerName,
		voicewire.CallbackBrowserLinkCheckout, nil, scope, true)
	if err == nil || dropped.code != 0 || len(dropped.body) != 0 {
		t.Fatal("lost actual checkout reply exposed an offer before its delivery failure")
	}
	var lostOffer voicewire.CallbackBrowserLinkOffer
	select {
	case reply := <-lost:
		if reply.code != http.StatusOK {
			t.Fatalf("origination of the lost private checkout returned %d", reply.code)
		}
		lostOffer = readOffer(reply.body, first.Deadline)
	case <-ctx.Done():
		t.Fatal("the actual dropped checkout never reached the private handler")
	}
	replacementClient := pki.client(t, adapterLeaf)
	private(active, replacementClient, voicewire.CallbackBrowserLinkCheckout, scope, http.StatusNotFound)
	requireNoStationClaim(station)
	cancelReservation(input)
	private(active, adapter, voicewire.CallbackBrowserLinkCheckout, scope, http.StatusNotFound)
	private(active, adapter, voicewire.CallbackBrowserLinkAnswer, voicewire.CallbackBrowserLinkAnswerRequest{
		CallbackBrowserLinkScope: scope, Lease: lostOffer.Lease, Answer: answerSDP,
	}, http.StatusNotFound)

	// Start a fresh fixture receiver for the next scenario. Allocation of a
	// different callback in the same process is outside this proof.
	active.close()
	active = openReceiver()
	old, oldInput, oldScope, oldStation := prepare()
	checkedOut := readOffer(private(active, adapter, voicewire.CallbackBrowserLinkCheckout, oldScope, http.StatusOK), old.Deadline)
	requireNoStationClaim(oldStation)
	oldReceiver := active
	active = openReceiver()
	var epoch int64
	if err := owner.QueryRowContext(ctx, `SELECT epoch FROM v2_voice.callback_browser_link_epochs WHERE tenant_id=$1`,
		state.Tenant).Scan(&epoch); err != nil || epoch != 3 {
		t.Fatalf("replacement Platform did not advance the disposable epoch exactly once: %v", err)
	}
	oldAnswer := voicewire.CallbackBrowserLinkAnswerRequest{CallbackBrowserLinkScope: oldScope, Lease: checkedOut.Lease, Answer: answerSDP}
	private(oldReceiver, adapter, voicewire.CallbackBrowserLinkAnswer, oldAnswer, http.StatusNotFound)
	private(active, adapter, voicewire.CallbackBrowserLinkCheckout, oldScope, http.StatusNotFound)
	public("/api/agent/voice/callback/browser/poll", ownerSession, oldInput, http.StatusOK)
	requireNoStationClaim(oldStation)
	cancelReservation(oldInput)
	oldReceiver.close()

	claimFingerprint := sha256.Sum256(executorLeaf.Certificate[0])
	const directClaim = `SELECT outcome FROM v2_voice.claim_callback_station_service_v2($1,$2,$3,$4,$5,$6,$7)`
	checkDirectDenied := func(f stationServiceAttemptFixture, currentEpoch int64, proof [32]byte) {
		t.Helper()
		var outcome string
		err := claimDB.QueryRowContext(ctx, directClaim, claimFingerprint[:], f.tenant, f.attempt, f.runtime, f.request,
			currentEpoch, proof[:]).Scan(&outcome)
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("direct executor SQL bypassed exact browser readiness: %v", err)
		}
	}
	expiring, expiringInput, expiringScope, expiringStation := prepare()
	expiringOffer := readOffer(private(active, adapter, voicewire.CallbackBrowserLinkCheckout, expiringScope, http.StatusOK), expiring.Deadline)
	private(active, adapter, voicewire.CallbackBrowserLinkAnswer, voicewire.CallbackBrowserLinkAnswerRequest{
		CallbackBrowserLinkScope: expiringScope, Lease: expiringOffer.Lease, Answer: answerSDP,
	}, http.StatusNoContent)
	expiringLease := voicewire.CallbackBrowserLinkLeaseRequest{CallbackBrowserLinkScope: expiringScope, Lease: expiringOffer.Lease, Ready: true}
	var expiringReady voicewire.CallbackBrowserLinkReady
	if err := json.Unmarshal(private(active, adapter, voicewire.CallbackBrowserLinkLease, expiringLease, http.StatusOK), &expiringReady); err != nil ||
		!expiringReady.Deadline.Equal(expiring.Deadline) || !expiringReady.ReadyUntil.Before(expiringReady.Deadline) {
		t.Fatal("adapter readiness expiry fixture did not produce a shorter current lease")
	}
	expiringEpoch, expiringProof, proofExpiry, ok := active.app.callbackBrowserLink.claimProof(ctx, expiringStation.claim())
	if !ok || expiringEpoch != epoch || expiringProof == ([32]byte{}) || !proofExpiry.Equal(expiringReady.ReadyUntil) {
		t.Fatal("could not independently retain the pre-expiry in-process readiness proof for the direct SQL check")
	}
	wrongProof := expiringProof
	wrongProof[0] ^= 1
	checkDirectDenied(expiringStation, expiringEpoch, wrongProof)
	stationServiceFixtureExec(t, ctx, owner, `SELECT pg_sleep(greatest(0,extract(epoch FROM $1::timestamptz-clock_timestamp()))+0.02)`, expiringReady.ReadyUntil)
	passedReady := stationServiceFixtureClock(t, ctx, owner)
	if !passedReady.After(expiringReady.ReadyUntil) || !passedReady.Before(expiring.Deadline) {
		t.Fatal("did not observe the elapsed adapter readiness inside the original reservation")
	}
	requireNoStationClaim(expiringStation)
	checkDirectDenied(expiringStation, expiringEpoch, expiringProof)
	expiringLease.Ready = false
	private(active, adapter, voicewire.CallbackBrowserLinkLease, expiringLease, http.StatusNotFound)
	cancelReservation(expiringInput)
	active.close()
	active = openReceiver()
	epoch++

	locked, lockedInput, lockedScope, lockedStation := prepare()
	lockedOffer := readOffer(private(active, adapter, voicewire.CallbackBrowserLinkCheckout, lockedScope, http.StatusOK), locked.Deadline)
	private(active, adapter, voicewire.CallbackBrowserLinkAnswer, voicewire.CallbackBrowserLinkAnswerRequest{
		CallbackBrowserLinkScope: lockedScope, Lease: lockedOffer.Lease, Answer: answerSDP,
	}, http.StatusNoContent)
	private(active, adapter, voicewire.CallbackBrowserLinkLease, voicewire.CallbackBrowserLinkLeaseRequest{
		CallbackBrowserLinkScope: lockedScope, Lease: lockedOffer.Lease, Ready: true,
	}, http.StatusOK)
	blocked := claimBrowserLinkDuringFixtureLock(t, ctx, owner, config, trace, executor, active.private, lockedStation, true)
	if blocked.code != http.StatusServiceUnavailable || len(blocked.body) != 0 {
		t.Fatalf("sustained advisory lock should return a secret-free HTTP 503, got HTTP %d", blocked.code)
	}
	assertStationServiceFixtureCapacity(t, ctx, owner, lockedStation, false)
	cancelReservation(lockedInput)

	current, currentInput, currentScope, currentStation := prepare()
	requireNoStationClaim(currentStation)
	private(active, executor, voicewire.CallbackBrowserLinkCheckout, currentScope, http.StatusForbidden)
	private(active, wrongLeaf, voicewire.CallbackBrowserLinkCheckout, currentScope, http.StatusNotFound)
	changedScope := currentScope
	changedScope.Grant = stationServiceFixtureUUID(t)
	private(active, adapter, voicewire.CallbackBrowserLinkCheckout, changedScope, http.StatusNotFound)
	public("/api/agent/voice/callback/browser/poll", siblingSession, currentInput, http.StatusNotFound)
	browserLinkFixtureWrongOrigin(t, ctx, active.public, active.app.host, ownerSession, currentInput)
	offer := readOffer(private(active, adapter, voicewire.CallbackBrowserLinkCheckout, currentScope, http.StatusOK), current.Deadline)
	private(active, adapter, voicewire.CallbackBrowserLinkCheckout, currentScope, http.StatusNotFound)
	requireNoStationClaim(currentStation)

	answer := voicewire.CallbackBrowserLinkAnswerRequest{CallbackBrowserLinkScope: currentScope, Lease: offer.Lease, Answer: answerSDP}
	badAnswer := answer
	badAnswer.Lease = strings.Repeat("ce", sha256.Size)
	private(active, adapter, voicewire.CallbackBrowserLinkAnswer, badAnswer, http.StatusNotFound)
	dropped, err = browserLinkFixturePost(ctx, adapter, active.private, voicewire.ServerName,
		voicewire.CallbackBrowserLinkAnswer, nil, answer, true)
	if err == nil || dropped.code != 0 || len(dropped.body) != 0 {
		t.Fatal("lost actual adapter answer reply disclosed an acknowledgement")
	}
	select {
	case reply := <-lost:
		if reply.code != http.StatusNoContent || len(reply.body) != 0 {
			t.Fatalf("lost adapter answer did not finish with an empty success: HTTP %d", reply.code)
		}
	case <-ctx.Done():
		t.Fatal("the actual dropped answer reply never reached the private handler")
	}
	private(active, adapter, voicewire.CallbackBrowserLinkAnswer, answer, http.StatusNoContent)
	badAnswer = answer
	badAnswer.Answer = strings.Replace(answerSDP, "A0:A0", "B0:A0", 1)
	private(active, adapter, voicewire.CallbackBrowserLinkAnswer, badAnswer, http.StatusNotFound)
	raw := public("/api/agent/voice/callback/browser/poll", ownerSession, currentInput, http.StatusOK)
	var answered struct {
		browserIntentFixturePending
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(raw, &answered); err != nil || answered.Answer != answerSDP || answered.AttemptID != current.AttemptID ||
		answered.RequestID != current.RequestID || !answered.Deadline.Equal(current.Deadline) {
		t.Fatal("normal owner Poll did not return the exact process-local validated answer")
	}
	requireNoStationClaim(currentStation)
	ready := voicewire.CallbackBrowserLinkLeaseRequest{CallbackBrowserLinkScope: currentScope, Lease: offer.Lease, Ready: true}
	readOnly := ready
	readOnly.Ready = false
	private(active, adapter, voicewire.CallbackBrowserLinkLease, readOnly, http.StatusNotFound)
	raw = private(active, adapter, voicewire.CallbackBrowserLinkLease, ready, http.StatusOK)
	var readiness voicewire.CallbackBrowserLinkReady
	if err := json.Unmarshal(raw, &readiness); err != nil || !readiness.Deadline.Equal(current.Deadline) ||
		readiness.ReadyUntil.After(current.Deadline) || !readiness.ReadyUntil.After(time.Now()) {
		t.Fatal("adapter readiness did not preserve the exact bounded original cutoff")
	}
	if read := private(active, adapter, voicewire.CallbackBrowserLinkLease, readOnly, http.StatusOK); !bytes.Equal(read, raw) {
		t.Fatal("read-only adapter lease did not return the exact existing readiness receipt")
	}
	leaseBytes, err := hex.DecodeString(offer.Lease)
	if err != nil || len(leaseBytes) != sha256.Size {
		t.Fatal("checkout returned an invalid exact lease")
	}
	offerHash, answerHash, leaseHash := sha256.Sum256([]byte(offerSDP)), sha256.Sum256([]byte(answerSDP)), sha256.Sum256(leaseBytes)
	var exactLedger bool
	err = owner.QueryRowContext(ctx, `SELECT browser_request_id=$3 AND browser_revision=$4
		AND offer_digest=$5 AND lease_digest=$6 AND answer_digest=$7 AND ready_until=$8
		AND bound_epoch=$9 AND checkout_at<=answer_at AND answer_at<=ready_at AND octet_length(claim_proof_digest)=32
		FROM v2_voice.callback_browser_station_links WHERE tenant_id=$1 AND attempt_id=$2`,
		state.Tenant, current.AttemptID, current.RequestID, current.Revision, offerHash[:], leaseHash[:], answerHash[:],
		readiness.ReadyUntil, epoch).Scan(&exactLedger)
	if err != nil || !exactLedger {
		t.Fatal("link did not retain only the exact offer, answer, lease and readiness commitments:", err)
	}
	private(active, executor, callbackStationServiceClaimPath, currentStation.claim(), http.StatusForbidden)
	recovered := claimBrowserLinkDuringFixtureLock(t, ctx, owner, config, trace, executor, active.private, currentStation, false)
	raw = requireBrowserLinkFixtureReply(t, recovered, nil, http.StatusOK)
	exactBrowserLinkedStationClaimFixture(t, ctx, owner, currentStation, raw, readiness.ReadyUntil)
	assertStationServiceFixtureCapacity(t, ctx, owner, currentStation, true)
	t.Log("Station claim with one advisory lock timeout recovered in the original mTLS request; sustained lock left no claim")
	for _, path := range []string{callbackStationServiceClaimPath, callbackStationServiceClaimV2Path} {
		reply, err := browserLinkFixturePost(ctx, executor, active.private, voicewire.ServerName, path, nil, currentStation.claim(), false)
		requireStationClaimV2Replay(t, reply.code, reply.body, err)
	}
	raw = public("/api/agent/voice/callback/cancel", ownerSession, map[string]string{"attemptId": current.AttemptID}, http.StatusOK)
	var stopped routing.CallbackReservation
	if err := json.Unmarshal(raw, &stopped); err != nil || stopped.State != "reserved" || stopped.AttemptID != current.AttemptID {
		t.Fatal("postclaim Cancel did not preserve capacity awaiting native settlement")
	}
	var reason string
	if err := owner.QueryRowContext(ctx, `SELECT stop_reason FROM v2_voice.callback_station_claims WHERE tenant_id=$1 AND attempt_id=$2`,
		state.Tenant, current.AttemptID).Scan(&reason); err != nil || reason != "cancelled" {
		t.Fatal("postclaim browser Cancel did not commit the original exact stop")
	}
	private(active, adapter, voicewire.CallbackBrowserLinkLease, readOnly, http.StatusNotFound)
	for _, path := range []string{callbackStationServiceClaimPath, callbackStationServiceClaimV2Path} {
		reply, err := browserLinkFixturePost(ctx, executor, active.private, voicewire.ServerName, path, nil, currentStation.claim(), false)
		requireStationClaimV2Replay(t, reply.code, reply.body, err)
	}
	assertStationServiceFixtureCapacity(t, ctx, owner, currentStation, true)
	if err := owner.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_joined_attempts WHERE tenant_id=$1`,
		state.Tenant).Scan(&unauthorizedEpoch); err != nil || unauthorizedEpoch != 0 {
		t.Fatal("private signaling crossed into recipient join")
	}
	t.Log("private callback browser mTLS checkout, answer, process epoch, and claim readiness verified with PostgreSQL")
}
