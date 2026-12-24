package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/workflowauthor"
)

func TestCallbackNextBookingAdminHTTP(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "ppv2_offer_qa_next" {
		t.Skip("requires ppv2_offer_qa_next")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	role := func(name string) *sql.DB {
		db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, err := c.Exec(ctx, "SET ROLE "+name); return err }))
		t.Cleanup(func() { db.Close() })
		return db
	}
	app := &application{identity: identity.New(role("v2_identity")), workflows: workflowauthor.New(role("v2_workflow"))}
	app.runKey = make([]byte, 64)
	mux := http.NewServeMux()
	app.workflowRoutes(mux)
	app.router = routing.New(role("v2_routing"))
	app.callbackBookingRoutes(mux)
	var tenant, actor, queue string
	if err := owner.QueryRowContext(ctx, "SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid()").Scan(&tenant, &actor, &queue); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := owner.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,$2,'Booking',decode('00','hex'))`, tenant, "booking-"+tenant)
	exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES ($1,$2,'admin@booking.invalid','Booking admin','admin',decode('00','hex'),decode('00','hex'))`, tenant, actor)
	token := tenant + "." + strings.Repeat("b", 43)
	hash := sha256.Sum256([]byte(token))
	exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')`, tenant, actor, hash[:])
	exec(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Queue')`, tenant, queue)
	post := func(path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "https://localhost/api/admin/workflows"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s expected %d, got %d %s", path, want, w.Code, w.Body)
		}
		return w.Body.String()
	}
	graph := strings.ReplaceAll(`{"channel":"voice","role":"standard","nodes":[
 {"id":"start","kind":"start","exits":{"next":"set"}},
 {"id":"set","kind":"setVariable","config":{"variable":"book","value":"2099-01-01T01:00:00+01:00"},"exits":{"next":"menu"}},
 {"id":"menu","kind":"menu","config":{"digit":"1"},"exits":{"digit:1":"book","noInput":"wait","error":"wait"}},
 {"id":"book","kind":"callback","config":{"queueId":"QUEUE","callAtVariable":"book"},"exits":{"failure":"wait"}},
 {"id":"wait","kind":"enqueue","config":{"queueId":"QUEUE"}}]}`, "QUEUE", queue)
	got := post("/preview", `{"bookedCallbacks":true,"graph":`+graph+`}`, 200)
	if !strings.Contains(got, `"callbackBookedFor":"2099-01-01T00:00:00Z"`) {
		t.Fatal(got)
	}
	var draft workflowauthor.Detail
	if err := json.Unmarshal([]byte(post("", `{"name":"Booked","graph":`+graph+`}`, 201)), &draft); err != nil {
		t.Fatal(err)
	}
	path := "/" + draft.ID + "/publish-voice"
	post(path, `{"expectedHead":1,"expectedActive":0}`, 422)
	for range 2 {
		post(path, `{"expectedHead":1,"expectedActive":0,"bookedCallbacks":true}`, 200)
	}
	post(path, `{"expectedHead":1,"expectedActive":1,"bookedCallbacks":true}`, 409)
	t.Run("booking inspection and cancellation", func(t *testing.T) {
		id := func() string {
			var s string
			if err := owner.QueryRowContext(ctx, "SELECT gen_random_uuid()").Scan(&s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		binding, observation, other := id(), id(), id()
		exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES ($1,$2,'agent@booking.invalid','Booking agent','agent',decode('00','hex'),decode('00','hex'))`, tenant, other)
		agentToken := tenant + "." + strings.Repeat("a", 43)
		agentHash := sha256.Sum256([]byte(agentToken))
		exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')`, tenant, other, agentHash[:])
		exec(`INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers) VALUES($1,$2,$3,true,true,true,true)`, tenant, queue, binding)
		defer exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE generation=$1`, binding)
		exec(`INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
 SELECT tenant_id,$2,$3,workflow_id,number,digest,snapshot,true,true FROM v2_workflow.revisions WHERE tenant_id=$1 AND workflow_id=$4 AND number=1`, tenant, binding, queue, draft.ID)
		exec(`INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES ($1,$2,$3,$4,now()-interval '1 minute')`, tenant, binding, queue, observation)
		now := time.Now().UTC().Truncate(time.Microsecond)
		for _, when := range []time.Time{now.Add(-time.Second), now.Add(time.Hour)} {
			call, source, task, req := id(), id(), id(), id()
			exec(`INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
 VALUES($1,$2,$3,$4,$5,'parked',now()+interval '20 seconds',gen_random_uuid(),gen_random_uuid())`, tenant, binding, queue, call, observation)
			exec(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,voice_deadline,state)
 SELECT tenant_id,queue_id,$2,'voice:'||id::text,'Local voice call',deadline,'callback_converted' FROM v2_voice.calls WHERE id=$1`, call, source)
			exec(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id)
 VALUES($1,$2,$3,$4,'Local queue callback','callback_waiting','callback',$5)`, tenant, queue, task, "callback:"+req, source)
			exec(`INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at,booked_for)
 VALUES($1,$2,$3,$4,$5,$6,$7,'local_fixture',now()-interval '10 seconds',now()-interval '5 seconds',$8)`, tenant, req, call, binding, queue, source, task, when)
		}
		check := func(auth, path string, in any, want int) []byte {
			t.Helper()
			method := "GET"
			body := ""
			if in != nil {
				method = "POST"
				raw, _ := json.Marshal(in)
				body = string(raw)
			}
			r := httptest.NewRequest(method, "https://localhost/api/admin/callback-bookings"+path, strings.NewReader(body))
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: auth})
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("booking %s expected %d got %d: %s", path, want, w.Code, w.Body)
			}
			return w.Body.Bytes()
		}
		list := "?queueId=" + queue
		check(agentToken, list, nil, 403)
		check(token, "?queueId="+id(), nil, 404)
		check(token, list+"&queueId="+queue, nil, 422)
		var page routing.BookingPage
		if json.Unmarshal(check(token, list, nil, 200), &page) != nil || len(page.Items) != 2 || page.Items[0].State != "due" || page.Items[1].State != "scheduled" {
			t.Fatal("invalid booking list")
		}
		input := func(i int) cancelBookingInput {
			return cancelBookingInput{queue, page.Items[i].RequestID, page.Items[i].BookedFor}
		}
		check(agentToken, "/cancel", input(1), 403)
		stale := input(1)
		stale.BookedFor = stale.BookedFor.Add(time.Second)
		check(token, "/cancel", stale, 409)
		check(token, "/cancel", input(0), 409)
		for range 2 {
			check(token, "/cancel", input(1), 200)
		}
		check(token, "/cancel", stale, 409)
		n, err := routing.InTenant(ctx, role("v2_routing"), tenant, func(tx *sql.Tx) (int64, error) { return routing.AdmitDueBookings(ctx, tx, tenant) })
		if err != nil || n != 1 {
			t.Fatalf("expected one admission: %d %v", n, err)
		}
		check(token, "/cancel", input(0), 409)
		if json.Unmarshal(check(token, list, nil, 200), &page) != nil || len(page.Items) != 2 || page.Items[0].State != "admitted" || page.Items[1].State != "cancelled" {
			t.Fatal("wrong final states")
		}
	})
	t.Run("digital alert publication", func(t *testing.T) {
		alert := `{"channel":"digital","role":"callbackAlert","nodes":[
			{"id":"start","kind":"start","config":{"scheduleId":"da613f3a-9e0d-440e-9d77-08709e427560"},"exits":{"next":"mark"}},
			{"id":"mark","kind":"setVariable","config":{"variable":"alerted","value":true},"exits":{"next":"finish"}},
			{"id":"finish","kind":"disconnect"}]}`
		preview := post("/preview", `{"graph":`+alert+`}`, 200)
		if !strings.Contains(preview, `"status":"alert_validated"`) || strings.Contains(preview, `"trace"`) {
			t.Fatal(preview)
		}
		post("/preview", `{"graph":`+strings.Replace(alert, "da613f3a-9e0d-440e-9d77-08709e427560", "", 1)+`}`, 422)
		var item workflowauthor.Detail
		if err := json.Unmarshal([]byte(post("", `{"name":"Alert","graph":`+alert+`}`, 201)), &item); err != nil {
			t.Fatal(err)
		}
		publish := "/" + item.ID + "/publish"
		post(publish, `{"expectedHead":1,"expectedActive":0}`, 422)
		for range 2 {
			post(publish, `{"expectedHead":1,"expectedActive":0,"callbackAlert":true}`, 200)
		}
		post(publish, `{"expectedHead":1,"expectedActive":1,"callbackAlert":true}`, 409)
		post("/"+item.ID+"/runs", `{"requestId":"ad613f3a-9e0d-440e-9d77-08709e427560","expectedActive":1,"variables":{}}`, 422)
	})
}
