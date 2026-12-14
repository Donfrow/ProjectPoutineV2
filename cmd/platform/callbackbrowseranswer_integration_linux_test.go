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

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const browserAnswerFixturePoll = "/api/agent/voice/callback/browser/poll"

type browserAnswerFixtureFault struct {
	acquire  func(context.Context) error
	acquired chan error
	finished chan error
}

type browserAnswerFixtureTracer struct {
	next atomic.Pointer[browserAnswerFixtureFault]
}

type browserAnswerFixtureTraceKey struct{}

func (trace *browserAnswerFixtureTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if !strings.Contains(data.SQL, "v2_voice.pilot_activate_callback_browser_station_link(") {
		return ctx
	}
	for _, arg := range data.Args {
		if action, ok := arg.(string); ok && action == "authorize" {
			if fault := trace.next.Swap(nil); fault != nil {
				fault.acquired <- fault.acquire(ctx)
				return context.WithValue(ctx, browserAnswerFixtureTraceKey{}, fault)
			}
			break
		}
	}
	return ctx
}

func (*browserAnswerFixtureTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if fault, ok := ctx.Value(browserAnswerFixtureTraceKey{}).(*browserAnswerFixtureFault); ok {
		fault.finished <- data.Err
	}
}

func browserAnswerFixtureWaiter(t *testing.T, ctx context.Context, owner *sql.DB, blocker uint32) int32 {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		var pid int32
		err := owner.QueryRowContext(ctx, `SELECT pid FROM pg_stat_activity
			WHERE datname=current_database() AND usename=$1 AND wait_event_type='Lock' AND wait_event='advisory'
			  AND query LIKE '%v2_voice.pilot_activate_callback_browser_station_link(%'
			  AND $2=ANY(pg_blocking_pids(pid))`, callbackBrowserLinkRuntimeRole, int32(blocker)).Scan(&pid)
		if err == nil {
			return pid
		}
		if err != sql.ErrNoRows {
			t.Fatal("observe original answer authorization advisory wait:", err)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("original answer authorization never waited on the nominated PostgreSQL lock")
		}
	}
}

func TestCallbackPreReadyAnswerAuthorizationHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_OWNER_LEASE_TEST") != "1" {
		t.Skip("requires dedicated disposable PostgreSQL and exact Browser facade")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	owner, config := ownerLeaseFixtureDB(t, ctx)
	trace := &browserAnswerFixtureTracer{}
	runtimeConfig := config.Copy()
	runtimeConfig.Tracer = trace
	for _, mode := range []string{"lock timeout", "request cancellation", "unrelated PostgreSQL cancellation", "authority refusal", "original expiry"} {
		t.Run(mode, func(t *testing.T) {
			state := seedBrowserIntentDatabase(t, ctx, owner)
			t.Cleanup(func() {
				stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
					WHERE (tenant_id,generation)=($1,$2)`, state.Tenant, state.Binding)
			})
			stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_browser_link_epochs (tenant_id,epoch,control_role_oid)
				SELECT $1,0,oid FROM pg_catalog.pg_roles WHERE rolname='v2_callback_browser_link_control'`, state.Tenant)
			native := seedBrowserLinkFixtureRuntime(t, ctx, owner, state)
			pki := newBrowserLinkFixturePKI(t)
			adapterLeaf := pki.issue(voicewire.CallbackBrowserLinkAdapterName, x509.ExtKeyUsageClientAuth)
			executorLeaf := pki.issue(callbackStationServiceExecutorName, x509.ExtKeyUsageClientAuth)
			witnessLeaf := pki.issue(callbackStationServiceWitnessName, x509.ExtKeyUsageClientAuth)
			adapter := pki.client(t, adapterLeaf)
			app, _ := browserLinkFixtureApplication(t, config)
			control := stationServiceFixtureLogin(t, ctx, owner, config, callbackBrowserLinkControlRole)
			runtime := stationServiceFixtureLogin(t, ctx, owner, runtimeConfig, callbackBrowserLinkRuntimeRole)
			service, err := newCallbackBrowserLinkService(ctx, control, runtime, state.Tenant)
			if err != nil {
				t.Fatal(err)
			}
			stationServiceFixtureExec(t, ctx, owner, "REVOKE EXECUTE ON FUNCTION "+browserLegacyProcedure+" FROM "+callbackBrowserLinkRuntimeRole)
			t.Cleanup(func() {
				stationServiceFixtureExec(t, ctx, owner, "GRANT EXECUTE ON FUNCTION "+browserLegacyProcedure+" TO "+callbackBrowserLinkRuntimeRole)
			})
			app.callbackBrowserLink = service
			app.callbackBrowserBinding = &callbackBrowserBinding{link: service, store: app.router}
			t.Cleanup(func() { _ = service.Close() })
			service.active, service.physicalPickup, service.connectedMedia = true, true, true
			service.activation = &callbackBrowserActivation{runtime: native.runtime,
				leaf: sha256.Sum256(adapterLeaf.Certificate[0]), clientCA: pki.issuer}
			var canceledPoll atomic.Pointer[chan struct{}]
			routes := app.routes()
			public := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer func() {
					if r.URL.Path == browserAnswerFixturePoll && r.Context().Err() != nil {
						if done := canceledPoll.Swap(nil); done != nil {
							close(*done)
						}
					}
				}()
				routes.ServeHTTP(w, r)
			}))
			t.Cleanup(public.Close)
			private := startBrowserLinkFixturePrivate(t, pki, app.privateVoiceHandler(http.NotFoundHandler()), app.verifyPrivateVoiceTLS, nil)
			cookie := browserLinkFixtureSignIn(t, ctx, public, app.host, state.Tenant)
			foreignCookie := browserLinkFixtureSignIn(t, ctx, public, app.host, state.Tenant)
			browser := func(reqCtx context.Context, path string, cookie *http.Cookie, body any) (browserLinkFixtureResponse, error) {
				return browserLinkFixturePost(reqCtx, public.Client(), public, app.host, path, cookie, body, false)
			}
			publicWant := func(path string, cookie *http.Cookie, body any, status int) []byte {
				t.Helper()
				reply, err := browser(ctx, path, cookie, body)
				return requireBrowserLinkFixtureReply(t, reply, err, status)
			}
			privateWant := func(path string, body any, status int) []byte {
				t.Helper()
				reply, err := browserLinkFixturePost(ctx, adapter, private, voicewire.ServerName, path, nil, body, false)
				return requireBrowserLinkFixtureReply(t, reply, err, status)
			}
			reservation := browserLinkFixtureReserve(t, publicWant, cookie)
			scope, station := seedBrowserLinkFixtureAttempt(t, ctx, owner, state, native, reservation, executorLeaf, adapterLeaf)
			seedOwnerLeaseFacadeScope(t, ctx, owner, scope, station, sha256.Sum256(executorLeaf.Certificate[0]),
				sha256.Sum256(witnessLeaf.Certificate[0]), service.epoch)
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
			var answered, unready bool
			if err := owner.QueryRowContext(ctx, `SELECT answer_at IS NOT NULL, ready_at IS NULL
				FROM v2_voice.callback_browser_station_links WHERE (tenant_id,attempt_id,runtime_id)=($1,$2,$3)`,
				scope.Tenant, scope.Attempt, scope.Runtime).Scan(&answered, &unready); err != nil || !answered || !unready {
				t.Fatal("private adapter did not persist Answer before Ready:", err)
			}
			publicWant(browserAnswerFixturePoll, foreignCookie, input, http.StatusNotFound)
			checkPoll := func(raw []byte, wantAnswer string) {
				t.Helper()
				var got callbackBrowserPollResponse
				if err := json.Unmarshal(raw, &got); err != nil || got.Answer != wantAnswer || got.ReadyUntil != nil ||
					got.AttemptID != input.AttemptID || got.RequestID != input.RequestID || !got.Deadline.Equal(reservation.Deadline) {
					t.Fatalf("signed Poll mutated the original scope or disclosed unexpected SDP: answer=%t, Ready=%t, deadline=%t, err=%v",
						got.Answer != "", got.ReadyUntil != nil, got.Deadline.Equal(reservation.Deadline), err)
				}
			}
			if mode == "original expiry" {
				select {
				case <-time.After(time.Until(reservation.Deadline.Add(15 * time.Millisecond))):
				case <-ctx.Done():
					t.Fatal("disposable run did not reach the original cutoff")
				}
				publicWant(browserAnswerFixturePoll, cookie, input, http.StatusNotFound)
				return
			}
			if mode == "authority refusal" {
				stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE tenant_id=$1`, scope.Tenant)
				checkPoll(publicWant(browserAnswerFixturePoll, cookie, input, http.StatusOK), "")
				stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=true WHERE tenant_id=$1`, scope.Tenant)
				publicWant(browserAnswerFixturePoll, cookie, input, http.StatusNotFound)
				return
			}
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
			fault := &browserAnswerFixtureFault{
				acquire: func(ctx context.Context) error {
					_, err := lock.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,963634))`, scope.Tenant)
					return err
				},
				acquired: make(chan error, 1), finished: make(chan error, 1),
			}
			trace.next.Store(fault)
			defer trace.next.CompareAndSwap(fault, nil)
			requestContext, cancelRequest := context.WithCancel(ctx)
			defer cancelRequest()
			pollDone := make(chan struct{})
			canceledPoll.Store(&pollDone)
			type pollResult struct {
				response browserLinkFixtureResponse
				err      error
			}
			result := make(chan pollResult, 1)
			go func() {
				reply, err := browser(requestContext, browserAnswerFixturePoll, cookie, input)
				result <- pollResult{reply, err}
			}()
			select {
			case err := <-fault.acquired:
				if err != nil {
					t.Fatal("acquire exact facade advisory lock:", err)
				}
			case got := <-result:
				t.Fatalf("signed Poll did not reach the exact original facade: HTTP %d %v", got.response.code, got.err)
			case <-time.After(2 * time.Second):
				t.Fatal("signed Poll did not start exact pre-Ready facade authorization")
			}
			pid := browserAnswerFixtureWaiter(t, ctx, owner, blocker.PgConn().PID())
			if mode == "request cancellation" {
				cancelRequest()
			}
			if mode == "unrelated PostgreSQL cancellation" {
				var canceled bool
				if err := owner.QueryRowContext(ctx, `SELECT pg_cancel_backend($1)`, pid).Scan(&canceled); err != nil || !canceled {
					t.Fatal("could not cancel the isolated facade backend:", err)
				}
			}
			var queryErr error
			select {
			case queryErr = <-fault.finished:
			case <-time.After(2 * time.Second):
				t.Fatal("exact PostgreSQL answer authorization did not settle")
			}
			if err := lock.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			first := <-result
			if mode == "request cancellation" {
				if !errors.Is(first.err, context.Canceled) || queryErr == nil {
					t.Fatal("real canceled HTTPS Poll did not interrupt PostgreSQL authorization")
				}
				select {
				case <-pollDone:
				case <-time.After(2 * time.Second):
					t.Fatal("server did not observe the original HTTPS request cancellation")
				}
			} else {
				wantCode := "55P03"
				if mode == "unrelated PostgreSQL cancellation" {
					wantCode = "57014"
				}
				var pgErr *pgconn.PgError
				if !errors.As(queryErr, &pgErr) || pgErr.Code != wantCode || requestContext.Err() != nil {
					t.Fatalf("expected real PostgreSQL %s with a live HTTPS caller, got %v", wantCode, queryErr)
				}
				checkPoll(requireBrowserLinkFixtureReply(t, first.response, first.err, http.StatusOK), "")
			}
			if mode == "unrelated PostgreSQL cancellation" {
				publicWant(browserAnswerFixturePoll, cookie, input, http.StatusNotFound)
				return
			}
			checkPoll(publicWant(browserAnswerFixturePoll, cookie, input, http.StatusOK), answerSDP)
			var ready voicewire.CallbackBrowserLinkReady
			if err := json.Unmarshal(privateWant(voicewire.CallbackBrowserLinkLease,
				voicewire.CallbackBrowserLinkLeaseRequest{CallbackBrowserLinkScope: scope, Lease: offer.Lease, Ready: true}, http.StatusOK),
				&ready); err != nil || !ready.Deadline.Equal(reservation.Deadline) || !ready.ReadyUntil.Before(ready.Deadline) {
				t.Fatal("private adapter Ready did not preserve the exact original cutoff:", err)
			}
		})
	}
}
