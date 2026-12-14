package main

import (
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

var serveCallbackStationBrowserQA func(*testing.T, *application, *sql.DB, string, string)

func TestCallbackReservationHTTPPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a migrated disposable V2 callback QA database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("could not parse the callback QA DSN")
	}
	owner := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = owner.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	var database string
	if err := owner.QueryRowContext(ctx, `SELECT current_database()`).Scan(&database); err != nil ||
		!regexp.MustCompile(`^ppv2_offer_qa_[a-z0-9_]+$`).MatchString(database) {
		t.Fatal("callback HTTP fixture requires a database named ppv2_offer_qa_...")
	}
	app := &application{host: "localhost:28443", origin: "https://localhost:28443", hashSlots: make(chan struct{}, 1)}
	for _, role := range []string{"v2_identity", "v2_routing"} {
		db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, `SET ROLE `+role)
			return err
		}))
		t.Cleanup(func() { _ = db.Close() })
		if role == "v2_identity" {
			app.identity = identity.New(db)
		} else {
			app.router = routing.New(db)
		}
	}
	fixture, err := owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Rollback()
	const password = "Local HTTP callback QA 3473"
	salt := []byte("callback-http-qa")
	hash, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	if err != nil {
		t.Fatal(err)
	}
	var tenant, binding string
	if err := fixture.QueryRowContext(ctx, `SELECT set_config('app.current_tenant',gen_random_uuid()::text,true),
		set_config('qa.callback_binding',gen_random_uuid()::text,true)`).Scan(&tenant, &binding); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.ExecContext(ctx, `SELECT set_config('qa.callback_hash',encode($1::bytea,'hex'),true),
		set_config('qa.callback_salt',encode($2::bytea,'hex'),true)`, hash, salt); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.ExecContext(ctx, `DO $qa$
	DECLARE tenant uuid:=current_setting('app.current_tenant')::uuid;
		binding uuid:=current_setting('qa.callback_binding')::uuid;
		agent uuid:=gen_random_uuid(); q uuid:=gen_random_uuid(); wf uuid:=gen_random_uuid();
		obs uuid:=gen_random_uuid(); native_call uuid:=gen_random_uuid(); src uuid:=gen_random_uuid(); task uuid:=gen_random_uuid();
		request uuid:=gen_random_uuid(); entered timestamptz:=clock_timestamp(); due timestamptz:=entered+interval '5 minutes';
		snapshot bytea:=convert_to('{"channel":"voice"}','UTF8'); digest text:=repeat('a',64);
	BEGIN
		IF EXISTS (SELECT FROM v2_voice.bindings WHERE enabled) THEN RAISE EXCEPTION 'expected an otherwise inactive QA database'; END IF;
		INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES (tenant,'hqa-'||tenant,'Callback HTTP QA',decode('00','hex'));
		INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash)
		VALUES (tenant,agent,'agent@example.invalid','Callback HTTP QA','agent',decode(current_setting('qa.callback_salt'),'hex'),decode(current_setting('qa.callback_hash'),'hex'));
		INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES (tenant,q,'Callback HTTP QA');
		INSERT INTO v2_routing.queue_members (tenant_id,queue_id,agent_id) VALUES (tenant,q,agent);
		INSERT INTO v2_routing.agent_state (tenant_id,agent_id,available) VALUES (tenant,agent,true);
		INSERT INTO v2_voice.bindings (tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
		VALUES (tenant,q,binding,true,true,true,true,true);
		INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active) VALUES (tenant,wf,'Callback HTTP QA','voice','standard',1,1);
		INSERT INTO v2_workflow.revisions (tenant_id,workflow_id,number,digest,snapshot,author_id) VALUES (tenant,wf,1,digest,snapshot,agent);
		INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id) VALUES (tenant,wf,1,0,agent);
		INSERT INTO v2_voice.workflow_bindings (tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
		VALUES (tenant,binding,q,wf,1,digest,snapshot,true,true);
		INSERT INTO v2_voice.observations (tenant_id,binding,queue_id,id,opened_at) VALUES (tenant,binding,q,obs,clock_timestamp());
		INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
		VALUES (tenant,binding,q,native_call,obs,'parked',due,gen_random_uuid(),gen_random_uuid());
		INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,voice_deadline,enqueued_at)
		VALUES (tenant,q,src,'voice:'||native_call,'Local voice call','callback_converted',due,entered);
		INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id,enqueued_at)
		VALUES (tenant,q,task,'callback:'||request,'Local queue callback','callback_waiting','callback',src,entered);
		UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',
			switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup' WHERE tenant_id=tenant AND id=native_call;
		INSERT INTO v2_voice.callback_requests (tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
		VALUES (tenant,request,native_call,binding,q,src,task,'local_fixture',clock_timestamp()-interval '1 second',clock_timestamp());
	END $qa$`); err != nil {
		t.Fatal("seed callback HTTP fixture:", err)
	}
	if err := fixture.Commit(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := owner.ExecContext(cleanup, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE tenant_id=$1 AND generation=$2 AND enabled`, tenant, binding); err != nil {
			t.Error("disable HTTP fixture binding:", err)
		}
	})

	if os.Getenv("V2_CALLBACK_STATION_BROWSER") == "1" {
		if serveCallbackStationBrowserQA == nil {
			t.Fatal("the protected station browser fixture requires the Linux callbackstationqa build")
		}
		serveCallbackStationBrowserQA(t, app, owner, tenant, binding)
		return
	}
	if os.Getenv("V2_CALLBACK_BROWSER_FIXTURE") == "1" {
		serveCallbackReservationBrowserFixture(t, app, "hqa-"+tenant, nil)
		return
	}

	handler := app.routes()
	request := func(method, path string, cookie *http.Cookie, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequestWithContext(ctx, method, app.origin+path, strings.NewReader(string(payload)))
		r.Header.Set("Origin", app.origin)
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		if response.Code != want {
			t.Fatalf("%s %s: status %d, want %d: %s", method, path, response.Code, want, response.Body.String())
		}
		return response
	}
	login := func() *http.Cookie {
		t.Helper()
		response := request("POST", "/api/login", nil, map[string]string{
			"tenant": "hqa-" + tenant, "email": "agent@example.invalid", "password": password,
		}, http.StatusOK)
		cookies := response.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != sessionCookie || cookies[0].Value == "" {
			t.Fatal("login did not issue a session cookie")
		}
		return cookies[0]
	}
	first, sibling := login(), login()
	if first.Value == sibling.Value {
		t.Fatal("logins shared one session token")
	}
	next := request("POST", "/api/agent/next", first, struct{}{}, http.StatusOK)
	var snapshot routing.AgentSnapshot
	if err := json.Unmarshal(next.Body.Bytes(), &snapshot); err != nil || snapshot.CallbackOffer == nil || snapshot.Work != nil ||
		snapshot.CallbackOffer.OfferExpiresAt == nil {
		t.Fatal("Next did not return the typed callback offer without generic work")
	}
	const callbackPath = "/api/agent/voice/callback/"
	reserve := map[string]any{"interactionId": snapshot.CallbackOffer.ID, "revision": snapshot.CallbackOffer.Revision,
		"requestId": "3241eb2a-4fa9-4a51-a559-3cc6de822356"}
	request("POST", callbackPath+"reserve", nil, reserve, http.StatusUnauthorized)
	saved := request("POST", callbackPath+"reserve", first, reserve, http.StatusOK)
	var receipt routing.CallbackReservation
	if err := json.Unmarshal(saved.Body.Bytes(), &receipt); err != nil || receipt.State != "reserved" ||
		receipt.AttemptID == "" || receipt.InteractionID != snapshot.CallbackOffer.ID ||
		!receipt.Deadline.Equal(*snapshot.CallbackOffer.OfferExpiresAt) {
		t.Fatal("reserve did not return the exact offer attempt and original deadline")
	}
	replay := request("POST", callbackPath+"reserve", first, reserve, http.StatusOK)
	if saved.Body.String() != replay.Body.String() {
		t.Fatal("exact reserve replay changed its HTTP receipt")
	}
	request("POST", callbackPath+"reserve", sibling, reserve, http.StatusNotFound)
	status := func(cookie *http.Cookie) *routing.CallbackReservation {
		t.Helper()
		response := request("GET", callbackPath+"reservation", cookie, nil, http.StatusOK)
		var body struct{ Reservation *routing.CallbackReservation }
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Reservation
	}
	if ownerStatus := status(first); ownerStatus == nil || *ownerStatus != receipt || status(sibling) != nil {
		t.Fatal("HTTP status did not isolate exact same-Agent sessions")
	}
	ordinaryView := request("GET", "/api/agent", sibling, nil, http.StatusOK)
	var siblingSnapshot routing.AgentSnapshot
	if err := json.Unmarshal(ordinaryView.Body.Bytes(), &siblingSnapshot); err != nil ||
		!siblingSnapshot.CallbackReserved || siblingSnapshot.Work != nil || siblingSnapshot.CallbackOffer != nil ||
		strings.Contains(ordinaryView.Body.String(), receipt.AttemptID) {
		t.Fatal("sibling Agent monitor did not show an occupied slot without exposing the attempt")
	}
	end := map[string]string{"attemptId": receipt.AttemptID}
	request("POST", callbackPath+"cancel", sibling, end, http.StatusNotFound)
	firstCancel := request("POST", callbackPath+"cancel", first, end, http.StatusOK)
	var cancelled routing.CallbackReservation
	if err := json.Unmarshal(firstCancel.Body.Bytes(), &cancelled); err != nil || cancelled.State != "cancelled" || cancelled.AttemptID != receipt.AttemptID {
		t.Fatal("cancellation did not terminate the exact attempt")
	}
	if again := request("POST", callbackPath+"cancel", first, end, http.StatusOK); again.Body.String() != firstCancel.Body.String() || status(first) != nil {
		t.Fatal("cancellation replay changed the receipt or retained an active reservation")
	}
	request("POST", "/api/logout", first, struct{}{}, http.StatusOK)
	request("GET", callbackPath+"reservation", first, nil, http.StatusUnauthorized)
}
