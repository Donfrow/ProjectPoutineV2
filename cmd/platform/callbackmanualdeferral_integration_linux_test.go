//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/routing"
)

func TestCallbackManualDeferralPrivateHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_MANUAL_DEFERRAL_HTTP_QA") != "1" {
		t.Skip("requires the disposable manual callback deferral PostgreSQL fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	owner, config := stationServiceFixtureDB(t, ctx)
	manual := openManualCallLaterFixtureDB(t, ctx, config, callbackManualDeferralRole, "V2_CALLBACK_MANUAL_DEFERRAL_PASSWORD")
	fixture := seedBrowserIntentDatabase(t, ctx, owner)
	app, _ := browserLinkFixtureApplication(t, config)
	var readCommitted func(context.Context, callbackManualDeferralResponse) error
	prepared := make(chan struct{})
	type lostReply struct {
		response callbackManualDeferralResponse
		stage    string
		status   int
		err      error
	}
	lost := make(chan lostReply, 1)
	callLater := app.callbackManualDeferralHandler(manual)
	ordinary := app.routes()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != callbackManualDeferralPath {
			ordinary.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("X-Callback-Link-QA-Lose-Reply") != "1" {
			callLater.ServeHTTP(w, r)
			return
		}
		recorder := httptest.NewRecorder()
		callLater.ServeHTTP(recorder, r)
		if recorder.Code != http.StatusOK {
			lost <- lostReply{stage: "call_later_handler", status: recorder.Code, err: errors.New("positive owner action was not acknowledged")}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var response callbackManualDeferralResponse
		err := json.Unmarshal(recorder.Body.Bytes(), &response)
		if err != nil || response.Outcome != "stored" || response.AttemptCount != 1 {
			lost <- lostReply{stage: "call_later_ack", status: recorder.Code, err: errors.New("first owner acknowledgment was not an exact stored episode")}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		// The independent connection must see the complete commit before the
		// first real HTTP response is discarded on the TLS connection.
		select {
		case <-prepared:
			err = readCommitted(r.Context(), response)
		case <-r.Context().Done():
			err = r.Context().Err()
		}
		if err != nil {
			lost <- lostReply{stage: "independent_readback", status: recorder.Code, err: err}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		connection, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			err = connection.Close()
		}
		lost <- lostReply{response: response, stage: "tls_close", status: recorder.Code, err: err}
	}))
	t.Cleanup(api.Close)
	ownerCookie := browserLinkFixtureSignIn(t, ctx, api, app.host, fixture.Tenant)
	siblingCookie := browserLinkFixtureSignIn(t, ctx, api, app.host, fixture.Tenant)
	if ownerCookie.Value == siblingCookie.Value || !ownerCookie.Secure || !ownerCookie.HttpOnly {
		t.Fatal("ordinary Agent sign-in did not create two independent secure sessions")
	}
	post := func(path string, cookie *http.Cookie, input any, want int) []byte {
		t.Helper()
		reply, err := browserLinkFixturePost(ctx, api.Client(), api, app.host, path, cookie, input, false)
		return requireBrowserLinkFixtureReply(t, reply, err, want)
	}
	reservation := browserLinkFixtureReserve(t, post, ownerCookie)
	input := prepareManualCallLaterWrap(t, ctx, owner, config, fixture, reservation, ownerCookie)
	readCommitted = manualCallLaterReadback(t, ctx, owner, fixture.Tenant, input)
	close(prepared)

	post(callbackManualDeferralPath, siblingCookie, input, http.StatusNotFound)
	post(callbackManualDeferralPath, nil, input, http.StatusUnauthorized)
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	wrongOrigin, err := http.NewRequestWithContext(ctx, http.MethodPost, api.URL+callbackManualDeferralPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	wrongOrigin.Host = app.host
	wrongOrigin.Header.Set("Content-Type", "application/json")
	wrongOrigin.Header.Set("Origin", "https://wrong-origin.invalid")
	wrongOrigin.AddCookie(ownerCookie)
	denied, err := api.Client().Do(wrongOrigin)
	if err != nil {
		t.Fatal(err)
	}
	_ = denied.Body.Close()
	if denied.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong Origin gained Call Later authority: HTTP %d", denied.StatusCode)
	}
	t.Log("CALLBACK_MANUAL_DEFERRAL_HTTP original_wrap_and_owner_denials_verified")
	if reply, err := browserLinkFixturePost(ctx, api.Client(), api, app.host, callbackManualDeferralPath, ownerCookie, input, true); reply.code != 0 || len(reply.body) != 0 || !errors.Is(err, io.EOF) {
		select {
		case failed := <-lost:
			t.Fatalf("Call Later response loss failed at %s (handler HTTP %d, client HTTP %d): stage error %v, transport error %v",
				failed.stage, failed.status, reply.code, failed.err, err)
		default:
			t.Fatalf("Call Later response loss did not complete the fixture route: client HTTP %d, %v", reply.code, err)
		}
	}
	var committed lostReply
	select {
	case committed = <-lost:
		if committed.err != nil {
			t.Fatalf("Call Later response loss failed at %s (handler HTTP %d): %v", committed.stage, committed.status, committed.err)
		}
	case <-ctx.Done():
		t.Fatal("missing independent Call Later commit confirmation")
	}
	t.Log("CALLBACK_MANUAL_DEFERRAL_HTTP committed_readback_before_tls_close")
	post(callbackManualDeferralPath, siblingCookie, input, http.StatusNotFound)
	changed := input
	changed.RequestID = stationServiceFixtureUUID(t)
	post(callbackManualDeferralPath, ownerCookie, changed, http.StatusConflict)
	replay := post(callbackManualDeferralPath, ownerCookie, input, http.StatusOK)
	committed.response.Outcome = "replayed"
	canonical, err := json.Marshal(committed.response)
	if err != nil || !bytes.Equal(replay, append(canonical, '\n')) {
		t.Fatal("exact signed-in retry did not replay the original Call Later acknowledgment")
	}
	if err := readCommitted(ctx, committed.response); err != nil {
		t.Fatal(err)
	}
	t.Log("CALLBACK_MANUAL_DEFERRAL_HTTP owner_tls_loss_replayed_once_original_rank")
}

func openManualCallLaterFixtureDB(t *testing.T, ctx context.Context, config *pgx.ConnConfig, role, passwordEnv string) *sql.DB {
	t.Helper()
	login := config.Copy()
	login.User, login.Password = role, os.Getenv(passwordEnv)
	delete(login.RuntimeParams, "role")
	if login.Password == "" || login.Password == config.Password {
		t.Fatal("manual Call Later requires a separately provisioned database login")
	}
	db := stdlib.OpenDB(*login)
	t.Cleanup(func() { _ = db.Close() })
	var exact bool
	if err := db.QueryRowContext(ctx, `SELECT session_user::text=$1 AND current_user::text=$1`, role).Scan(&exact); err != nil || !exact {
		t.Fatalf("could not authenticate the manual Call Later fixture role %s", role)
	}
	return db
}

func prepareManualCallLaterWrap(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig, fixture browserIntentFixtureState,
	reservation browserIntentFixturePending, cookie *http.Cookie) callbackManualDeferralRequest {
	t.Helper()
	const receiptRole = "v2_callback_receipt_runtime_qa"
	const pickupRole = "v2_callback_pickup_runtime_qa"
	const settleRole = "v2_callback_settle_runtime_qa"
	receiptDB := openManualCallLaterFixtureDB(t, ctx, config, receiptRole, "V2_CALLBACK_RECEIPT_INGRESS_PASSWORD")
	pickupDB := openManualCallLaterFixtureDB(t, ctx, config, pickupRole, "V2_CALLBACK_PICKUP_PROJECTION_PASSWORD")
	settleDB := openManualCallLaterFixtureDB(t, ctx, config, settleRole, "V2_CALLBACK_TERMINAL_SETTLEMENT_PASSWORD")
	native := seedBrowserLinkFixtureRuntime(t, ctx, owner, fixture)
	var observation, queue, agent string
	if err := owner.QueryRowContext(ctx, `SELECT v.observation_id,r.queue_id,r.agent_id FROM v2_voice.callback_reservations r
		JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.binding,v.queue_id)=(r.tenant_id,r.binding,r.queue_id)
		WHERE (r.tenant_id,r.attempt_id,v.runtime_id)=($1,$2,$3)`, fixture.Tenant, reservation.AttemptID, native.runtime).
		Scan(&observation, &queue, &agent); err != nil {
		t.Fatal(err)
	}
	scope := routing.CallbackJoinScope{Station: routing.CallbackStationScope{RuntimeID: native.runtime, SwitchCore: native.core,
		AdapterBoot: native.boot, ObservationID: observation}, TokenDigest: sha256.Sum256([]byte("manual deferral HTTP fixture " + reservation.AttemptID)),
		StationLeg: stationServiceFixtureUUID(t), RecipientLeg: stationServiceFixtureUUID(t)}
	store := routing.New(owner)
	fingerprint := sha256.Sum256([]byte(cookie.Value))
	claim, err := store.ClaimCallbackStation(ctx, fixture.Tenant, agent, reservation.AttemptID, fingerprint, scope.Station, scope.TokenDigest)
	if err != nil || !claim.Deadline.Equal(reservation.Deadline) {
		t.Fatalf("could not establish original signed-in reservation's exact fixture claim: %v", err)
	}
	clock := func() time.Time {
		t.Helper()
		var at time.Time
		if err := owner.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at.UTC()
	}
	park := routing.CallbackNativeFact{Sequence: 10, At: clock()}
	if _, err := store.BeginCallbackJoin(ctx, fixture.Tenant, agent, claim.AttemptID, fingerprint,
		routing.CallbackJoinProof{Scope: scope, Park: park}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthorizeCallbackBridge(ctx, fixture.Tenant, agent, claim.AttemptID, fingerprint, scope); err != nil {
		t.Fatal(err)
	}
	pki := newBrowserLinkFixturePKI(t)
	witness := pki.issue(callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	witnessFingerprint := sha256.Sum256(witness.Certificate[0])
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_receipt_pilot_registry
		(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
		VALUES($1::regrole::oid,$2,$3,$4,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute')`,
		receiptRole, witnessFingerprint[:], fixture.Tenant, claim.AttemptID)
	for _, grant := range []struct{ query, role string }{
		{`INSERT INTO v2_voice.callback_pickup_pilot_registry`, pickupRole},
		{`INSERT INTO v2_voice.callback_settle_pilot_registry`, settleRole},
		{`INSERT INTO v2_voice.callback_manual_deferral_pilot_registry`, callbackManualDeferralRole},
	} {
		stationServiceFixtureExec(t, ctx, owner, grant.query+` (role_oid,tenant_id,attempt_id,enabled,not_before,not_after)
			VALUES($1::regrole::oid,$2,$3,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '2 minutes')`,
			grant.role, fixture.Tenant, claim.AttemptID)
	}
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_manual_deferral_pilot_queue_policy
		(tenant_id,queue_id,effective_reason_ids) VALUES($1,$2,ARRAY[]::uuid[])`, fixture.Tenant, queue)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_no_answer_apply_pilot_policy
		(tenant_id,interaction_id,max_attempts,deferral_minutes) VALUES($1,$2,3,1)`, fixture.Tenant, reservation.InteractionID)
	server := httptest.NewUnstartedServer(callbackreceipt.NewHandler(receiptDB, callbackreceipt.ReceiverName))
	server.TLS = callbackreceipt.ServerTLS(pki.issue(callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth), pki.ca)
	server.StartTLS()
	t.Cleanup(server.Close)
	client, err := callbackreceipt.NewClient(server.Listener.Addr().String(), witness, pki.ca)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	receiptScope := callbackreceipt.Scope{Tenant: fixture.Tenant, Binding: fixture.Binding, Runtime: native.runtime, Observation: observation,
		AdapterBoot: native.boot, SwitchCore: native.core, Attempt: claim.AttemptID, Station: scope.StationLeg, Recipient: scope.RecipientLeg,
		TokenDigest: hex.EncodeToString(scope.TokenDigest[:]), Deadline: claim.Deadline, ParkAt: park.At, ParkSequence: uint64(park.Sequence)}
	send := func(kind string, seq uint64, leg, peer string) {
		t.Helper()
		ack, err := callbackreceipt.Send(ctx, client, callbackreceipt.Receipt{Scope: receiptScope, Kind: kind, Sequence: seq, At: clock(), Leg: leg, Peer: peer})
		if err != nil || ack.Outcome != "stored" {
			t.Fatalf("authenticated fixture %s receipt failed: %v", kind, err)
		}
	}
	send("bridge", 20, scope.StationLeg, scope.RecipientLeg)
	var outcome string
	if err := pickupDB.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.pilot_project_callback_pickup($1,$2)`, fixture.Tenant, claim.AttemptID).
		Scan(&outcome); err != nil || outcome != "stored" {
		t.Fatalf("fixture exact pickup did not materialize: %q, %v", outcome, err)
	}
	send("station_terminal", 30, scope.StationLeg, "")
	send("recipient_terminal", 40, scope.RecipientLeg, "")
	var revision int64
	if err := settleDB.QueryRowContext(ctx, `SELECT outcome,revision FROM v2_voice.pilot_project_callback_wrap_up($1,$2)`, fixture.Tenant, claim.AttemptID).
		Scan(&outcome, &revision); err != nil || outcome != "stored" || revision != reservation.Revision+2 {
		t.Fatalf("fixture authenticated terminal pair did not materialize Wrap: %q revision %d, %v", outcome, revision, err)
	}
	return callbackManualDeferralRequest{AttemptID: claim.AttemptID, InteractionID: reservation.InteractionID, WrapRevision: revision,
		RequestID: stationServiceFixtureUUID(t)}
}

func manualCallLaterReadback(t *testing.T, ctx context.Context, owner *sql.DB, tenant string,
	input callbackManualDeferralRequest) func(context.Context, callbackManualDeferralResponse) error {
	t.Helper()
	var before time.Time
	var queue, source string
	if err := owner.QueryRowContext(ctx, `SELECT enqueued_at,queue_id,callback_source_id FROM v2_routing.interactions
		WHERE (tenant_id,id,state,revision)=($1,$2,'callback_wrap_up',$3)`, tenant, input.InteractionID, input.WrapRevision).
		Scan(&before, &queue, &source); err != nil {
		t.Fatal("read exact original Wrap rank:", err)
	}
	return func(ctx context.Context, result callbackManualDeferralResponse) error {
		if result.Revision != input.WrapRevision+1 || result.DueAt.Sub(result.OccurredAt) != time.Minute {
			return errors.New("manual Call Later response changed its original revision or whole policy delay")
		}
		var exact bool
		err := owner.QueryRowContext(ctx, `SELECT i.state='callback_deferred' AND i.assigned_agent_id IS NULL
			AND i.enqueued_at=$5 AND i.queue_id=$6 AND i.callback_source_id=$7 AND r.state='manual_deferred' AND a.available AND a.idle_since=$8
			AND h.request_id=$4 AND h.original_enqueued_at=$5 AND h.queue_id=$6 AND h.source_task=$7 AND h.attempt_count=1
			AND h.applied_at=$8 AND h.due_at=$9 AND d.due_at=$9 AND d.revision=$10 AND d.original_enqueued_at=$5 AND d.queue_id=$6
			AND s.source_kind='manual'
			AND (SELECT count(*) FROM v2_voice.callback_manual_deferral_pilot_episodes x WHERE (x.tenant_id,x.interaction_id)=(i.tenant_id,i.id))=1
			AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind)=(i.tenant_id,i.id,'interaction.callback_deferred'))=1
			AND EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at,o.agent_id)
				=(i.tenant_id,i.id,i.revision,'interaction.callback_deferred',h.applied_at,r.agent_id))
			FROM v2_voice.callback_manual_deferral_pilot_episodes h JOIN v2_voice.callback_reservations r USING(tenant_id,attempt_id)
			JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.revision)=(h.tenant_id,h.interaction_id,h.revision)
			JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
			JOIN v2_voice.callback_deferral_pilot_outstanding d ON (d.tenant_id,d.interaction_id,d.attempt_id)=(h.tenant_id,h.interaction_id,h.attempt_id)
			JOIN v2_voice.callback_deferral_pilot_sources s ON (s.tenant_id,s.attempt_id)=(d.tenant_id,d.attempt_id)
			WHERE (h.tenant_id,h.interaction_id,h.attempt_id)=($1,$2,$3)`, tenant, input.InteractionID, input.AttemptID, input.RequestID,
			before, queue, source, result.OccurredAt, result.DueAt, result.Revision).Scan(&exact)
		if err != nil || !exact {
			return fmt.Errorf("independent Call Later readback did not confirm exact episode, event, capacity and due rank: exact %t, err %v", exact, err)
		}
		return nil
	}
}
