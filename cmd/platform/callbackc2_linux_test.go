//go:build linux && callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

func TestCallbackC2EnrollmentHTTPPostgres(t *testing.T) {
	name := os.Getenv("C2_DB")
	if name == "" {
		t.Skip("requires isolated C2 database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, config := stationServiceFixtureDB(t, ctx)
	if config.Host != "127.0.0.1" || config.Port != 5439 || config.User != "station_qa" || !regexp.MustCompile("^ppv2_enrollment_qa_[a-f0-9]{12}$").MatchString(name) {
		t.Fatal("invalid disposable enrollment target")
	}
	config = config.Copy()
	config.Database = name
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	executor := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationEnrollmentRole)
	state := seedBrowserIntentDatabase(t, ctx, owner)
	app, _ := browserLinkFixtureApplication(t, config)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_browser_link_epochs (tenant_id,epoch,control_role_oid)
	SELECT $1,0,oid FROM pg_catalog.pg_roles WHERE rolname='v2_callback_browser_link_control'`, state.Tenant)
	control := stationServiceFixtureLogin(t, ctx, owner, config, callbackBrowserLinkControlRole)
	runtime := stationServiceFixtureLogin(t, ctx, owner, config, callbackBrowserLinkRuntimeRole)
	link, err := newCallbackBrowserLinkService(ctx, control, runtime, state.Tenant)
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	app.callbackBrowserBinding = &callbackBrowserBinding{link: link, store: app.router.WithPromotedCallbackBrowserIntents()}
	api := httptest.NewTLSServer(app.routes())
	defer api.Close()
	first := browserLinkFixtureSignIn(t, ctx, api, app.host, state.Tenant)
	other := browserLinkFixtureSignIn(t, ctx, api, app.host, state.Tenant)
	public := func(path string, c *http.Cookie, b any, want int) []byte {
		t.Helper()
		r, e := browserLinkFixturePost(ctx, api.Client(), api, app.host, path, c, b, false)
		return requireBrowserLinkFixtureReply(t, r, e, want)
	}
	reservation := browserLinkFixtureReserve(t, public, first)
	cancelInput := map[string]string{"attemptId": reservation.AttemptID}
	public("/api/agent/voice/callback/cancel", other, cancelInput, http.StatusNotFound)
	pki := newBrowserLinkFixturePKI(t)
	leaf := pki.issue(callbackStationEnrollmentName, x509.ExtKeyUsageClientAuth)
	fp := sha256.Sum256(leaf.Certificate[0])
	fresh := func(name string) []byte {
		pin := sha256.Sum256(pki.issue(name, x509.ExtKeyUsageClientAuth).Certificate[0])
		return pin[:]
	}
	input := callbackStationEnrollmentRequest{Tenant: state.Tenant, Attempt: reservation.AttemptID, Request: stationServiceFixtureUUID(t), Generation: stationServiceFixtureUUID(t), Pod: stationServiceFixtureUUID(t), Core: stationServiceFixtureUUID(t), AdapterBoot: stationServiceFixtureUUID(t)}
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_enrollment_qa_authority
 (tenant_id,binding,queue_id,observation_id,station_generation,voice_pod,switch_core,adapter_boot,
 launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,not_before,not_after,enabled)
 SELECT tenant_id,binding,queue_id,id,$2,$3,$4,$5,$6,$7,$8,$9,clock_timestamp()-interval '1 minute',
 clock_timestamp()+interval '5 minutes',true FROM v2_voice.observations WHERE tenant_id=$1`,
		state.Tenant, input.Generation, input.Pod, input.Core, input.AdapterBoot, fp[:], fresh(voicewire.CallbackBrowserLinkAdapterName), fresh(callbackStationServiceExecutorName), fresh(callbackStationServiceWitnessName))
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_enrollment_qa_source_plans
	(tenant_id,station_generation,interaction_id,agent_id,reserve_request_id,prepare_request_id,runtime_id,native_request_id,adapter_grant_id,token_digest,not_before,not_after)
	SELECT tenant_id,$3,interaction_id,agent_id,request_id,$4,gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),
	sha256(uuid_send(gen_random_uuid())||uuid_send(gen_random_uuid())),clock_timestamp()-interval '1 minute',clock_timestamp()+interval '5 minutes'
	FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND attempt_id=$2`, state.Tenant, input.Attempt, input.Generation, input.Request)
	transport := &callbackStationEnrollmentTransport{db: executor, tenant: state.Tenant, generation: input.Generation, clientCA: pki.issuer, leaf: fp, allowPromotion: true}
	srv := startBrowserLinkFixturePrivate(t, pki, transport, transport.verifyConnection, nil)
	client := pki.client(t, leaf)
	enroll := func(path string, body callbackStationEnrollmentRequest, want string) {
		t.Helper()
		got, err := browserLinkFixturePost(ctx, client, srv, voicewire.ServerName, path, nil, body, false)
		if want == "" {
			requireBrowserLinkFixtureReply(t, got, err, http.StatusNotFound)
			return
		}
		raw := requireBrowserLinkFixtureReply(t, got, err, http.StatusOK)
		var reply struct{ Outcome string }
		if json.Unmarshal(raw, &reply) != nil || reply.Outcome != want {
			t.Fatalf("expected enrollment %s", want)
		}
	}
	prepare := func(body callbackStationEnrollmentRequest, want string) {
		t.Helper()
		enroll(callbackStationEnrollmentPath, body, want)
	}
	enroll(callbackStationEnrollmentPromotePath, input, "")
	wrong := input
	wrong.Core = stationServiceFixtureUUID(t)
	prepare(wrong, "")
	prepare(input, "stored")
	prepare(input, "replayed")
	wrong = input
	wrong.Request = stationServiceFixtureUUID(t)
	prepare(wrong, "")
	session := sha256.Sum256([]byte(first.Value))
	var exact int
	if err := owner.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts
 WHERE tenant_id=$1 AND attempt_id=$2 AND launcher_leaf=$3 AND session_hash=$4 AND station_generation=$5`,
		state.Tenant, input.Attempt, fp[:], session[:], input.Generation).Scan(&exact); err != nil || exact != 1 {
		t.Fatal("expected one receipt for the reserving session", err)
	}
	offer, _ := browserLinkFixtureSDP()
	start := browserIntentFixtureStart{AttemptID: reservation.AttemptID, InteractionID: reservation.InteractionID, Revision: reservation.Revision, RequestID: reservation.RequestID, SDP: offer}
	public(browserIntentStartPath, first, start, http.StatusNotFound)
	enroll(callbackStationEnrollmentPromotePath, wrong, "")
	enroll(callbackStationEnrollmentPromotePath, input, "promoted")
	enroll(callbackStationEnrollmentPromotePath, input, "replayed")
	public(browserIntentStartPath, other, start, http.StatusNotFound)
	var pending browserIntentFixturePending
	if err := json.Unmarshal(public(browserIntentStartPath, first, start, http.StatusOK), &pending); err != nil || pending.State != "pending" || pending.RequestID != start.RequestID || !pending.Deadline.Equal(reservation.Deadline) {
		t.Fatal("browser binding lost reservation scope")
	}
	digest := sha256.Sum256([]byte(offer))
	check := func(enabled bool) {
		t.Helper()
		if err := owner.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_browser_station_links l
	JOIN v2_voice.callback_enrollment_qa_promotions p USING(tenant_id,attempt_id,runtime_id)
	JOIN v2_voice.callback_enrollment_qa_receipts e USING(tenant_id,attempt_id,station_generation)
	WHERE l.tenant_id=$1 AND l.attempt_id=$2 AND l.offer_digest=$3 AND l.browser_request_id=$4 AND l.bound_epoch=$5 AND l.enabled=$6
	AND l.leaf_fingerprint=e.adapter_leaf AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL`,
			state.Tenant, input.Attempt, digest[:], start.RequestID, link.epoch, enabled).Scan(&exact); err != nil || exact != 1 {
			t.Fatal("expected one exact promoted browser link", err)
		}
	}
	check(true)
	stationServiceFixtureExec(t, ctx, owner, "UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE tenant_id=$1", state.Tenant)
	prepare(input, "")
	enroll(callbackStationEnrollmentPromotePath, input, "replayed")
	check(false)
	public(browserIntentStartPath, first, start, http.StatusNotFound)
	public("/api/agent/voice/callback/cancel", first, cancelInput, http.StatusOK)
}
