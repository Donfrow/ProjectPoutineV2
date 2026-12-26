package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/quality"
	"projectpoutinev2/internal/voice"
)

func TestExtendedQualityHTTP(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	cfg, err := pgx.ParseConfig(dsn)
	if dsn == "" || err != nil || cfg.Database != "ppv2_offer_qa_next" || cfg.Host != "/var/run/postgresql" {
		t.Skip("isolated V2 only")
	}
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	role := func(name string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, e := c.Exec(ctx, "SET ROLE "+name); return e }))
		t.Cleanup(func() { db.Close() })
		return db
	}
	owner := role("postgres")
	exec := func(q string, args ...any) { t.Helper(); _, err := owner.Exec(q, args...); check(err) }
	id := func(q string, args ...any) string {
		t.Helper()
		var v string
		check(owner.QueryRow(q, args...).Scan(&v))
		return v
	}
	tenant := func() string {
		key := id("INSERT INTO v2_identity.tenants(slug,name,provision_digest) VALUES(gen_random_uuid()::text,'quality','x') RETURNING id")
		exec("INSERT INTO v2_identity.console_tenants(tenant_id,quality) VALUES ($1,true)", key)
		return key
	}
	org := tenant()
	seed := func(tenant, role, letter string) (string, string) {
		user := id("INSERT INTO v2_identity.users(tenant_id,role,email,display_name,salt,password_hash) VALUES($1,$2,gen_random_uuid()::text,'quality','x','x') RETURNING id", tenant, role)
		token := tenant + "." + strings.Repeat(letter, 43)
		hash := sha256.Sum256([]byte(token))
		exec("INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')", tenant, user, hash[:])
		return user, token
	}
	agentID, agent := seed(org, "agent", "a")
	otherAgentID, unassigned := seed(org, "agent", "b")
	primaryID, primary := seed(org, "quality", "c")
	secondID, second := seed(org, "quality", "d")
	_, third := seed(org, "quality", "e")
	_, other := seed(tenant(), "quality", "f")
	queue := id("INSERT INTO v2_routing.queues(tenant_id,name) VALUES ($1,'test') RETURNING id", org)
	exec("INSERT INTO v2_chat.invites(tenant_id,digest,queue_id,expires_at) VALUES($1,sha256('invite'),$2,now()+interval '1 hour')", org, queue)
	thread := id("INSERT INTO v2_chat.threads(tenant_id,queue_id,invite_digest,proof_digest,expires_at) VALUES($1,$2,sha256('invite'),sha256('proof'),now()+interval '1 hour') RETURNING id", org, queue)
	exec("INSERT INTO v2_chat.messages(tenant_id,thread_id,id,ordinal,author,body) VALUES ($1,$2,'message',1,'visitor','TEST TRANSCRIPT')", org, thread)
	work := id("INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,assigned_agent_id) VALUES (set_config('app.current_tenant',$1,true)::uuid,$2,$3,'Web chat','completed',$4) RETURNING id", org, queue, "chat:"+thread, agentID)
	exec("UPDATE v2_chat.threads SET interaction_id=$1 WHERE tenant_id=$2 AND id=$3", work, org, thread)
	exec("INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id) VALUES($1,$2,1,'interaction.completed',$3)", org, work, agentID)
	const origin = "https://localhost"
	auth := identity.New(role("v2_identity"))
	newApp := func() *application {
		return &application{identity: auth, quality: quality.New(role("v2_quality")), lifecycleEnabled: true, origin: origin, host: "localhost"}
	}
	app := newApp()
	app.voice = voice.New(role("v2_routing"))
	handler := app.routes()
	request := func(token, path, body string) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	call := func(token, path, body string, want int) string {
		t.Helper()
		w := request(token, path, body)
		if w.Code != want {
			t.Fatalf("%s status %d want %d %s", path, w.Code, want, w.Body.String())
		}
		if want == 200 && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable feedback")
		}
		return w.Body.String()
	}
	const cards = "/api/quality/scorecards"
	const mine = "/api/agent/quality"
	evidence := "/api/quality/evidence/" + work
	grade := evidence + "/evaluate"
	feedback := evidence + "/feedback"
	own := mine + "/" + work
	var card quality.Card
	check(json.Unmarshal([]byte(call(primary, cards, `{"name":"Review","questions":[{"id":"tone","weight":3,"text":"Polite?"},{"id":"close","weight":1,"text":"Closed?"}]}`, 201)), &card))
	evaluate := fmt.Sprintf(`{"scorecardId":"%s","version":1,"answers":{"tone":true,"close":false}}`, card.ID)
	active := func(user string, enabled bool) {
		t.Helper()
		exec("UPDATE v2_identity.users SET active=$3 WHERE tenant_id=$1 AND id=$2", org, user, enabled)
	}
	active(agentID, false)
	if !strings.Contains(call(primary, evidence, "", 200), "reviewUnavailable") {
		t.Fatal("inactive agent can be graded")
	}
	call(primary, grade, evaluate, 409)
	active(agentID, true)
	call(primary, grade, evaluate, 200)
	call(primary, grade, evaluate, 200)
	call(second, grade, evaluate, 409)
	call(primary, cards+"/"+card.ID+"/versions", `{"expectedHead":1,"questions":[{"id":"other","weight":2,"text":"Other?"}]}`, 201)
	call(other, evidence, "", 404)
	call(other, feedback, "", 404)
	call(agent, feedback, "", 403)
	call(agent, own, "", 404)
	call(primary, own, "", 403)
	if strings.Contains(call(agent, mine, "", 200), work) {
		t.Fatal("unshared case")
	}
	visible := call(second, evidence, "", 200)
	if !strings.Contains(visible, "TEST TRANSCRIPT") || !strings.Contains(visible, "calibrationRequired") || strings.Contains(visible, "evaluation") {
		t.Fatal(visible)
	}
	blind := call(second, feedback, "", 200)
	if strings.Contains(blind, "answers") || strings.Contains(blind, "primary") || !strings.Contains(blind, "Polite?") {
		t.Fatal(blind)
	}
	calibrate := `{"action":"calibrate","expectedRevision":1,"answers":{"tone":false,"close":true}}`
	call(primary, feedback, calibrate, 409)
	call(second, feedback, `{"action":"calibrate","expectedRevision":1,"answers":{"other":true}}`, 422)
	call(primary, feedback, `{"action":"share","expectedRevision":1}`, 409)
	compare := call(second, feedback, calibrate, 200)
	if !strings.Contains(compare, `"primary":75`) || !strings.Contains(compare, `"independent":25`) || !strings.Contains(compare, `"differences":["tone","close"]`) {
		t.Fatal(compare)
	}
	call(second, feedback, calibrate, 200)
	call(third, feedback, calibrate, 409)
	if strings.Contains(call(third, feedback, "", 200), "primary") {
		t.Fatal("third reviewer saw comparison")
	}
	const share = `{"action":"share","expectedRevision":2}`
	call(second, feedback, share, 409)
	active(agentID, false)
	if !strings.Contains(call(primary, feedback, "", 200), `"actions":[]`) {
		t.Fatal("inactive agent can receive a shared evaluation")
	}
	call(primary, feedback, share, 409)
	active(agentID, true)
	call(primary, feedback, share, 200)
	if !strings.Contains(call(agent, mine, "", 200), work) || strings.Contains(call(unassigned, mine, "", 200), work) {
		t.Fatal("agent list filter")
	}
	call(unassigned, own, "", 404)
	private := call(agent, own, "", 200)
	for _, v := range []string{primaryID, secondID, "TEST TRANSCRIPT", "calibration"} {
		if strings.Contains(private, v) {
			t.Fatal(private)
		}
	}
	call(agent, own, `{"action":"acknowledge","expectedRevision":3}`, 409)
	call(agent, own, `{"action":"dispute","expectedRevision":3,"note":"  "}`, 422)
	active(primaryID, false)
	if !strings.Contains(call(agent, own, "", 200), `"actions":[]`) {
		t.Fatal("inactive primary reviewer can receive disputes")
	}
	call(agent, own, `{"action":"dispute","expectedRevision":3,"note":"Invalid"}`, 409)
	active(primaryID, true)
	for _, mismatch := range []string{"agent", "thread"} {
		if mismatch == "agent" {
			exec("UPDATE v2_routing.outbox SET agent_id=$3 WHERE tenant_id=$1 AND interaction_id=$2", org, work, otherAgentID)
		} else {
			exec("UPDATE v2_routing.interactions SET external_id='chat:'||gen_random_uuid()::text WHERE tenant_id=$1 AND id=$2", org, work)
		}
		if strings.Contains(call(primary, "/api/quality", "", 200), work) || strings.Contains(call(agent, mine, "", 200), work) {
			t.Fatal("mismatched", mismatch)
		}
		call(agent, own, `{"action":"dispute","expectedRevision":3,"note":"Invalid"}`, 404)
		call(primary, evidence, "", 404)
		if mismatch == "agent" {
			exec("UPDATE v2_routing.outbox SET agent_id=$3 WHERE tenant_id=$1 AND interaction_id=$2", org, work, agentID)
		} else {
			exec("UPDATE v2_routing.interactions SET external_id=$3 WHERE tenant_id=$1 AND id=$2", org, work, "chat:"+thread)
		}
	}
	races := make(chan int, 2)
	for _, note := range []string{"one", "two"} {
		go func() {
			races <- request(agent, own, fmt.Sprintf(`{"action":"dispute","expectedRevision":3,"note":%q}`, note)).Code
		}()
	}
	first, next := <-races, <-races
	if first+next != 609 || first != 200 && next != 200 {
		t.Fatal(first, next)
	}
	_, admin := seed(org, "admin", "g")
	remove := func(user, role string, status int) string {
		t.Helper()
		return call(admin, "/api/admin/workspaces/"+user+"/remove", fmt.Sprintf(`{"workspace":%q}`, role), status)
	}
	if !strings.Contains(remove(primaryID, "quality", 409), "Disputes still open (1)") {
		t.Fatal("missing open dispute count")
	}
	remove(agentID, "agent", 409)
	if !strings.Contains(call(primary, "/api/quality", "", 200), "openDispute") || strings.Contains(call(second, "/api/quality", "", 200), "openDispute") {
		t.Fatal("open dispute must appear only for its primary reviewer")
	}
	spare, _ := seed(org, "quality", "h")
	// REC-4, INV-3. Both playback permissions survive account removal as
	// revocable references. Only an Admin may inspect or change either one.
	const archive = "/api/admin/voicemail/quality-queues"
	const calls = "/api/admin/recording-grants"
	change := func(path string, allow bool) string {
		if path == calls {
			return fmt.Sprintf(`{"Reviewer":%q,"Queue":%q,"Allow":%t}`, spare, queue, allow)
		}
		return fmt.Sprintf(`{"reviewerId":%q,"queueId":%q,"allow":%t}`, spare, queue, allow)
	}
	call(primary, archive, "", 403)
	for _, path := range []string{archive, calls} {
		call(agent, path, change(path, true), 403)
		call(admin, path, change(path, true), 204)
	}
	if strings.Count(call(admin, archive, "", 200), spare) != 2 {
		t.Fatal("playback grant summary")
	}
	remove(spare, "quality", 204)
	call(admin, archive, change(archive, true), 404)
	call(admin, calls, change(calls, true), 403)
	// Place the two inactive grants on opposite sides of a page boundary.
	// The cursor includes the media type, preserving both references.
	exec(`WITH reviewers AS (
		INSERT INTO v2_identity.users(tenant_id,id,role,email,display_name,salt,password_hash)
		SELECT $1,('00000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,'quality',
			'page-'||i,'Reviewer','x','x' FROM generate_series(1,45) i RETURNING id
	), queues AS (
		INSERT INTO v2_routing.queues(tenant_id,name) SELECT $1,'Playback '||i FROM generate_series(1,45) i RETURNING id
	) INSERT INTO v2_voice.voicemail_quality_queues SELECT $1,r.id,q.id FROM reviewers r CROSS JOIN queues q LIMIT 1999`, org)
	var firstPage, secondPage voice.PlaybackGrants
	check(json.Unmarshal([]byte(call(admin, archive, "", 200)), &firstPage))
	if len(firstPage.Voicemail) != 2000 || len(firstPage.Recording) != 0 || firstPage.NextCursor != spare+"."+queue+".0" {
		t.Fatal("incorrect playback grant boundary")
	}
	continuation := archive + "?cursor=" + firstPage.NextCursor
	check(json.Unmarshal([]byte(call(admin, continuation, "", 200)), &secondPage))
	if len(secondPage.Voicemail) != 0 || len(secondPage.Recording) != 1 || secondPage.Recording[0].ReviewerID != spare || secondPage.NextCursor != "" {
		t.Fatal("missing playback grant beyond first page")
	}
	for _, bad := range []string{"?cursor=", "?cursor=x", "?unknown=1", "?cursor=" + firstPage.NextCursor + "&cursor=x", "?cursor=" + spare + "." + queue + ".2"} {
		call(admin, archive+bad, "", 422)
	}
	call(primary, continuation, "", 403)
	for _, path := range []string{archive, calls} {
		call(admin, path, change(path, false), 204)
	}
	if strings.Contains(call(admin, archive, "", 200), spare) || strings.Contains(call(admin, continuation, "", 200), spare) {
		t.Fatal("stale playback grants")
	}
	call(primary, feedback, `{"action":"coach","expectedRevision":4,"note":"Wait"}`, 409)
	call(agent, own, `{"action":"uphold","expectedRevision":4,"note":"No"}`, 409)
	if _, err := owner.Exec("UPDATE v2_identity.users SET active=false WHERE tenant_id=$1 AND id=$2", org, agentID); err == nil || !strings.Contains(err.Error(), "P7146") {
		t.Fatal("agent removed during dispute", err)
	}
	call(primary, feedback, `{"action":"uphold","expectedRevision":4,"note":"Reason"}`, 200)
	active(agentID, false)
	call(primary, feedback, `{"action":"coach","expectedRevision":5,"note":"Check closure"}`, 409)
	active(agentID, true)
	// Pause the coach after it has locked its authorized session. A racing
	// account removal must observe the newly assigned follow-up.
	waiting := func(count int) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			var n int
			check(owner.QueryRow("SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND NOT granted").Scan(&n))
			if n >= count {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("lifecycle fence not taken", count)
			}
			time.Sleep(time.Millisecond * 10)
		}
	}
	gate, err := owner.Begin()
	check(err)
	defer gate.Rollback()
	_, err = gate.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,7146))", org+":"+work)
	check(err)
	coachResult, removeResult := make(chan int, 1), make(chan int, 1)
	go func() {
		coachResult <- request(primary, feedback, `{"action":"coach","expectedRevision":5,"note":"Check closure"}`).Code
	}()
	waiting(1)
	go func() {
		removeResult <- request(admin, "/api/admin/workspaces/"+agentID+"/remove", `{"workspace":"agent"}`).Code
	}()
	waiting(2)
	check(gate.Commit())
	if coaching, removal := <-coachResult, <-removeResult; coaching != 200 || removal != 409 {
		t.Fatal("coach/removal race", coaching, removal)
	}
	app = newApp()
	handler = app.routes()
	ack := `{"action":"acknowledge","expectedRevision":6}`
	if !strings.Contains(call(agent, own, ack, 200), "Check closure") {
		t.Fatal("lost coaching on restart")
	}
	call(agent, own, ack, 200)
	exec("UPDATE v2_identity.console_tenants SET quality=false WHERE tenant_id=$1", org)
	if !strings.Contains(remove(agentID, "agent", 409), "Coaching follow-ups still open (1)") {
		t.Fatal("hidden dependency while feature disabled")
	}
	remove(primaryID, "quality", 409)
	exec("UPDATE v2_identity.console_tenants SET quality=true WHERE tenant_id=$1", org)
	call(agent, own, `{"action":"finish","expectedRevision":7,"note":"Done"}`, 200)
	if id("SELECT count(*)::text FROM v2_quality.feedback WHERE tenant_id=$1", org) != "7" {
		t.Fatal("duplicate transition")
	}
	exec("UPDATE v2_identity.console_tenants SET quality=false WHERE tenant_id=$1", org)
	call(agent, mine, "", 404)
	call(primary, evidence, "", 404)
	call(primary, grade, evaluate, 404)
	call(agent, own, ack, 404)
	exec("UPDATE v2_identity.console_tenants SET quality=true WHERE tenant_id=$1", org)
	exec("UPDATE v2_routing.interactions SET revision=revision+1 WHERE tenant_id=$1 AND id=$2", org, work)
	call(primary, feedback, share, 404)
	call(agent, own, "", 404)
	if strings.Contains(call(agent, mine, "", 200), work) {
		t.Fatal("revoked evidence")
	}
	exec("UPDATE v2_routing.interactions SET revision=revision-1 WHERE tenant_id=$1 AND id=$2", org, work)
	// Revoke while a request that already passed HTTP authorization is waiting
	// behind the shared lifecycle fence. The transaction must refuse the replay.
	tx, err := owner.Begin()
	check(err)
	defer tx.Rollback()
	_, err = tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,963634))", org)
	check(err)
	result := make(chan error, 1)
	actor := quality.Actor{TenantID: org, Role: "agent", UserID: agentID, Fingerprint: sha256.Sum256([]byte(agent))}
	go func() {
		_, err := app.quality.Feedback(t.Context(), actor, work, &quality.FeedbackCommand{Action: "acknowledge", ExpectedRevision: 6})
		result <- err
	}()
	waiting(1)
	check(auth.Logout(t.Context(), agent))
	check(tx.Commit())
	if err := <-result; !errors.Is(err, quality.ErrNotFound) {
		t.Fatal("session replay", err)
	}
	call(agent, own, ack, 401)
	remove(primaryID, "quality", 204)
	remove(agentID, "agent", 204)
}
