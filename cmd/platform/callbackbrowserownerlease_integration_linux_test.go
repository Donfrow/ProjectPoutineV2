//go:build callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

type ownerLeaseFixtureQuery struct{}

type ownerLeaseFixtureTracer struct {
	queries, lockTimeouts atomic.Int32
}

func (trace *ownerLeaseFixtureTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "v2_voice.pilot_activate_callback_browser_station_link(") {
		for _, arg := range data.Args {
			if action, ok := arg.(string); ok && action == "owner-lease" {
				trace.queries.Add(1)
				return context.WithValue(ctx, ownerLeaseFixtureQuery{}, true)
			}
		}
	}
	return ctx
}

func (trace *ownerLeaseFixtureTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	var pgErr *pgconn.PgError
	if ctx.Value(ownerLeaseFixtureQuery{}) == true && errors.As(data.Err, &pgErr) && pgErr.Code == "55P03" {
		trace.lockTimeouts.Add(1)
	}
}

func ownerLeaseFixtureDB(t *testing.T, ctx context.Context) (*sql.DB, *pgx.ConnConfig) {
	t.Helper()
	expected := os.Getenv("V2_CALLBACK_OWNER_LEASE_DATABASE_SYSTEM")
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OWNER_LEASE_CLONE_DSN"))
	if err != nil || config.Host != "127.0.0.1" || config.Port != 5439 || config.User != "station_qa" ||
		config.Database != "poutine_v2" || expected == "" || expected == "7714077369538420775" {
		t.Fatal("owner lease integration requires the nominated disposable PostgreSQL")
	}
	owner := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = owner.Close() })
	var identity string
	if err := owner.QueryRowContext(ctx, `SELECT system_identifier::text FROM pg_control_system()
		WHERE current_database()='poutine_v2' AND session_user='station_qa' AND inet_server_addr()='127.0.0.1'`).
		Scan(&identity); err != nil || identity != expected {
		t.Fatal("owner lease integration cannot use a foreign or installed database")
	}
	return owner, config
}

func seedOwnerLeaseFacadeScope(t *testing.T, ctx context.Context, owner *sql.DB, scope voicewire.CallbackBrowserLinkScope,
	station stationServiceAttemptFixture, claimLeaf, witnessLeaf [32]byte, epoch int64,
) {
	t.Helper()
	armed := stationServiceFixtureClock(t, ctx, owner).Add(-time.Second)
	generation := stationServiceFixtureUUID(t)
	reportUntil := station.deadline.Add(20 * time.Second)
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_service_grants
		SET not_before=$4,not_after=$5 WHERE (tenant_id,attempt_id,runtime_id)=($1,$2,$3) AND purpose='claim'`,
		scope.Tenant, scope.Attempt, scope.Runtime, armed, station.deadline)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_station_service_grants
		(role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after)
		VALUES ('v2_callback_station_witness'::regrole::oid,$1,$2,$3,$4,'witness',true,$5,$6)`,
		witnessLeaf[:], scope.Tenant, scope.Attempt, scope.Runtime, armed, reportUntil)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_local_station_native_arms
		VALUES ($1,$2,$3,$4,'v2_callback_station_service_executor'::regrole::oid,
			'v2_callback_station_witness'::regrole::oid,$5,$6,$7,$8,$9)`,
		scope.Tenant, generation, scope.Attempt, scope.Runtime, claimLeaf[:], witnessLeaf[:], armed, station.deadline, reportUntil)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_local_station_native_escrows
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,false)`,
		scope.Tenant, generation, scope.Attempt, scope.Runtime, station.request, scope.Request, epoch, scope.Revision, station.deadline)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_enrollment_qa_authority VALUES ($1,$2,true,$3,$4)`,
		scope.Tenant, generation, armed, station.deadline)
}

func ownerLeaseUnderFixtureLock(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	tenant string, release bool, request func(context.Context) (browserLinkFixtureResponse, error),
) browserLinkFixtureResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	blocker, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close(context.Background())
	lock, err := blocker.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(context.Background())
	if _, err := lock.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,963634))", tenant); err != nil {
		t.Fatal(err)
	}
	type result struct {
		reply browserLinkFixtureResponse
		err   error
	}
	done := make(chan result, 1)
	go func() {
		reply, err := request(ctx)
		done <- result{reply, err}
	}()
	var first time.Time
	observed := make(map[time.Time]struct{})
	tick := time.NewTicker(7 * time.Millisecond)
	defer tick.Stop()
	for {
		var started time.Time
		err := owner.QueryRowContext(ctx, `SELECT query_start FROM pg_stat_activity
			WHERE datname=current_database() AND usename=$1 AND wait_event_type='Lock' AND wait_event='advisory'
			  AND query LIKE '%v2_voice.pilot_activate_callback_browser_station_link(%'
			  AND $2=ANY(pg_blocking_pids(pid))`, callbackBrowserLinkRuntimeRole, int32(blocker.PgConn().PID())).Scan(&started)
		if err == nil {
			observed[started] = struct{}{}
			if first.IsZero() {
				first = time.Now()
			}
		} else if err != sql.ErrNoRows {
			t.Fatal("observe real PostgreSQL owner lease lock:", err)
		}
		if release && len(observed) == 2 && time.Since(first) >= 285*time.Millisecond {
			if err := lock.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			release = false
		}
		select {
		case got := <-done:
			if got.err != nil || len(observed) == 0 {
				t.Fatalf("owner lease did not exercise the real PostgreSQL contention path: waits=%d err=%v", len(observed), got.err)
			}
			return got.reply
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("owner lease request did not settle its bounded PostgreSQL contention")
		}
	}
}

func TestCallbackOwnerLeaseLockRecoveryHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_OWNER_LEASE_TEST") != "1" {
		t.Skip("requires dedicated disposable PostgreSQL and exact Browser facade")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	owner, config := ownerLeaseFixtureDB(t, ctx)
	state := seedBrowserIntentFixture(t, ctx, owner)
	trace := &ownerLeaseFixtureTracer{}
	runtimeConfig := config.Copy()
	runtimeConfig.Tracer = trace
	control := stationServiceFixtureLogin(t, ctx, owner, config, callbackBrowserLinkControlRole)
	runtime := stationServiceFixtureLogin(t, ctx, owner, runtimeConfig, callbackBrowserLinkRuntimeRole)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_browser_link_epochs (tenant_id,epoch,control_role_oid)
		SELECT $1,0,oid FROM pg_catalog.pg_roles WHERE rolname='v2_callback_browser_link_control'`, state.Tenant)
	native := seedBrowserLinkFixtureRuntime(t, ctx, owner, state)
	pki := newBrowserLinkFixturePKI(t)
	adapterLeaf := pki.issue(voicewire.CallbackBrowserLinkAdapterName, x509.ExtKeyUsageClientAuth)
	executorLeaf := pki.issue(callbackStationServiceExecutorName, x509.ExtKeyUsageClientAuth)
	witnessLeaf := pki.issue(callbackStationServiceWitnessName, x509.ExtKeyUsageClientAuth)
	adapter := pki.client(t, adapterLeaf)
	app, _ := browserLinkFixtureApplication(t, config)
	var err error
	app.callbackBrowserLink, err = newCallbackBrowserLinkService(ctx, control, runtime, state.Tenant)
	if err != nil {
		t.Fatal(err)
	}
	service := app.callbackBrowserLink
	t.Cleanup(func() { _ = service.Close() })
	public := httptest.NewTLSServer(app.routes())
	t.Cleanup(public.Close)
	private := startBrowserLinkFixturePrivate(t, pki, app.privateVoiceHandler(http.NotFoundHandler()), app.verifyPrivateVoiceTLS, nil)
	cookie := browserLinkFixtureSignIn(t, ctx, public, app.host, state.Tenant)
	browser := func(reqCtx context.Context, path string, body any) (browserLinkFixtureResponse, error) {
		return browserLinkFixturePost(reqCtx, public.Client(), public, app.host, path, cookie, body, false)
	}
	privatePost := func(reqCtx context.Context, path string, body any) (browserLinkFixtureResponse, error) {
		return browserLinkFixturePost(reqCtx, adapter, private, voicewire.ServerName, path, nil, body, false)
	}
	publicWant := func(path string, _ *http.Cookie, body any, status int) []byte {
		reply, err := browser(ctx, path, body)
		return requireBrowserLinkFixtureReply(t, reply, err, status)
	}
	privateWant := func(path string, body any, status int) []byte {
		reply, err := privatePost(ctx, path, body)
		return requireBrowserLinkFixtureReply(t, reply, err, status)
	}
	reservation := browserLinkFixtureReserve(t, publicWant, cookie)
	scope, station := seedBrowserLinkFixtureAttempt(t, ctx, owner, state, native, reservation, executorLeaf, adapterLeaf)
	input := routing.CallbackBrowserRequest{AttemptID: reservation.AttemptID, InteractionID: reservation.InteractionID,
		Revision: reservation.Revision, RequestID: reservation.RequestID}
	offerSDP, answerSDP := browserLinkFixtureSDP()
	publicWant(browserIntentStartPath, cookie, browserIntentFixtureStart{AttemptID: input.AttemptID, InteractionID: input.InteractionID,
		Revision: input.Revision, RequestID: input.RequestID, SDP: offerSDP}, http.StatusOK)
	var offer voicewire.CallbackBrowserLinkOffer
	if err := json.Unmarshal(privateWant(voicewire.CallbackBrowserLinkCheckout, scope, http.StatusOK), &offer); err != nil {
		t.Fatal(err)
	}
	privateWant(voicewire.CallbackBrowserLinkAnswer, voicewire.CallbackBrowserLinkAnswerRequest{
		CallbackBrowserLinkScope: scope, Lease: offer.Lease, Answer: answerSDP,
	}, http.StatusNoContent)
	service.active, service.physicalPickup, service.connectedMedia = true, true, true
	leaf := sha256.Sum256(adapterLeaf.Certificate[0])
	seedOwnerLeaseFacadeScope(t, ctx, owner, scope, station, sha256.Sum256(executorLeaf.Certificate[0]),
		sha256.Sum256(witnessLeaf.Certificate[0]), service.epoch)
	service.activation = &callbackBrowserActivation{runtime: scope.Runtime, leaf: leaf, clientCA: pki.issuer}
	stationServiceFixtureExec(t, ctx, owner, "REVOKE EXECUTE ON FUNCTION "+browserLegacyProcedure+" FROM "+callbackBrowserLinkRuntimeRole)
	lease := voicewire.CallbackBrowserLinkLeaseRequest{CallbackBrowserLinkScope: scope, Lease: offer.Lease, Ready: true}
	var readiness voicewire.CallbackBrowserLinkReady
	if err := json.Unmarshal(privateWant(voicewire.CallbackBrowserLinkLease, lease, http.StatusOK), &readiness); err != nil {
		t.Fatal(err)
	}
	lease.Ready = false
	signedPoll := func(ctx context.Context) (browserLinkFixtureResponse, error) {
		return browser(ctx, "/api/agent/voice/callback/browser/poll", input)
	}
	adapterPoll := func(ctx context.Context) (browserLinkFixtureResponse, error) {
		return privatePost(ctx, voicewire.CallbackBrowserLinkOwnerLease, lease)
	}
	for _, check := range []struct {
		name    string
		request func(context.Context) (browserLinkFixtureResponse, error)
	}{
		{"signed Agent", signedPoll}, {"mTLS adapter", adapterPoll},
	} {
		trace.queries.Store(0)
		trace.lockTimeouts.Store(0)
		reply := ownerLeaseUnderFixtureLock(t, ctx, owner, config, state.Tenant, true, check.request)
		if reply.code != http.StatusOK || trace.queries.Load() != 2 || trace.lockTimeouts.Load() != 1 {
			t.Fatalf("%s owner lease did not recover exactly once: HTTP %d queries=%d lock-timeouts=%d",
				check.name, reply.code, trace.queries.Load(), trace.lockTimeouts.Load())
		}
		var got struct {
			voicewire.CallbackBrowserLinkReady
			Answer string `json:"answer"`
		}
		if err := json.Unmarshal(reply.body, &got); err != nil || !got.Deadline.Equal(readiness.Deadline) ||
			!got.ReadyUntil.Equal(readiness.ReadyUntil) || (check.name == "signed Agent" && got.Answer != answerSDP) {
			t.Fatalf("%s owner lease did not preserve the first signed answer and exact original Ready cutoff", check.name)
		}
		t.Logf("%s retried a real PostgreSQL advisory lock timeout exactly once", check.name)
	}
	trace.queries.Store(0)
	trace.lockTimeouts.Store(0)
	blocked := ownerLeaseUnderFixtureLock(t, ctx, owner, config, state.Tenant, false, signedPoll)
	if blocked.code != http.StatusServiceUnavailable || len(blocked.body) != 0 || trace.queries.Load() != 2 || trace.lockTimeouts.Load() != 2 {
		t.Fatalf("sustained owner lease lock did not fail closed after one retry: HTTP %d queries=%d lock-timeouts=%d",
			blocked.code, trace.queries.Load(), trace.lockTimeouts.Load())
	}
	t.Log("sustained lock exhausted one retry and returned a proof-free HTTP 503")

	time.Sleep(time.Until(readiness.ReadyUntil.Add(-130 * time.Millisecond)))
	trace.queries.Store(0)
	trace.lockTimeouts.Store(0)
	expired := ownerLeaseUnderFixtureLock(t, ctx, owner, config, state.Tenant, false, adapterPoll)
	if expired.code != http.StatusServiceUnavailable || len(expired.body) != 0 || trace.queries.Load() != 1 || trace.lockTimeouts.Load() != 1 {
		t.Fatalf("original Ready cutoff did not forbid an adapter lease retry: HTTP %d queries=%d lock-timeouts=%d",
			expired.code, trace.queries.Load(), trace.lockTimeouts.Load())
	}
	t.Log("original Ready cutoff blocked a new retry transaction")
}
