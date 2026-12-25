package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/routing"
)

// TestRouterJSON exercises the Postman journey over TLS with actual session
// cookies. The disposable fixture supplies the sibling Router executable.
func TestRouterJSON(t *testing.T) {
	password := os.Getenv("V2_TASKROUTER_QA")
	if len(password) != 64 || os.Getenv("POSTGRES_DB") != "ppv2_taskrouter_qa" {
		t.Skip("requires deploy/local/Test-TaskRouter.cjs")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := pgx.ParseConfig("host=/var/run/postgresql dbname=ppv2_taskrouter_qa user=postgres sslmode=disable")
	check(err)
	role := func(name string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET ROLE "+name)
			return err
		}))
		t.Cleanup(func() { db.Close() })
		return db
	}
	tenant, err := identity.New(role("v2_operator")).CreateTenant(t.Context(), identity.TenantInput{
		Slug: "router-json", Name: "Router JSON", DisplayName: "Admin", Email: "admin@router.invalid", Password: password,
	}, []byte(password))
	check(err)
	auth := identity.New(role("v2_identity"))
	agent, err := auth.CreateAgent(t.Context(), tenant.ID, identity.AccountInput{
		DisplayName: "Agent", Email: "agent@router.invalid", Password: password,
	})
	check(err)
	matcher := redismatch.New("127.0.0.1:6379", password)
	defer matcher.Close()
	routingDB := role("v2_routing")
	app := &application{identity: auth, routingDB: routingDB, router: routing.NewSessionRouter(routingDB, matcher), hashSlots: make(chan struct{}, 2)}
	server := httptest.NewUnstartedServer(app.routes())
	app.host = server.Listener.Addr().String()
	app.origin = "https://" + app.host
	server.StartTLS()
	defer server.Close()
	client := server.Client()
	client.Jar, err = cookiejar.New(nil)
	check(err)
	client.Timeout = 5 * time.Second
	call := func(path, body string, status int, result any) {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r, err := http.NewRequestWithContext(t.Context(), method, app.origin+"/api/"+path, strings.NewReader(body))
		check(err)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", app.origin)
		resp, err := client.Do(r)
		check(err)
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s expected %d got %d", path, status, resp.StatusCode)
		}
		if result != nil {
			check(json.NewDecoder(resp.Body).Decode(result))
		}
	}
	login := func(who string) {
		call("login", fmt.Sprintf(`{"tenant":"router-json","email":"%s@router.invalid","password":"%s"}`, who, password), 200, nil)
	}
	call("admin", "", 401, nil)
	login("admin")
	var q routing.Queue
	call("admin/queues", `{"name":"test"}`, 201, &q)
	call("admin/members", fmt.Sprintf(`{"queueId":"%s","agentId":"%s"}`, q.ID, agent.ID), 200, nil)
	supervisor, err := auth.CreateStaff(t.Context(), tenant.ID, identity.AccountInput{
		DisplayName: "Supervisor", Email: "supervisor@router.invalid", Password: password,
	}, "supervisor")
	check(err)
	ops := operations.New(role("v2_ops_scope"), role("v2_ops_supervisor"), nil)
	_, err = ops.ReplaceScopes(t.Context(), tenant.ID, supervisor.ID, []string{q.ID})
	check(err)
	assertPresence := func(available bool) {
		t.Helper()
		board, err := ops.Supervisor(t.Context(), tenant.ID, supervisor.ID)
		check(err)
		if len(board.Agents) != 1 || board.Agents[0].Available != available {
			t.Fatalf("wrong supervisor availability, expected %v", available)
		}
	}
	assertClear := func(clear bool) {
		t.Helper()
		var got bool
		check(role("v2_operator").QueryRow("SELECT v2_identity.console_work_clear($1)", tenant.ID).Scan(&got))
		if got != clear {
			t.Fatalf("wrong suspension prerequisite, expected %v", clear)
		}
	}
	assertClear(true)
	body := fmt.Sprintf(`{"queueId":"%s","externalId":"one","subject":"test"}`, q.ID)
	other, err := identity.New(role("v2_operator")).CreateTenant(t.Context(), identity.TenantInput{
		Slug: "router-other", Name: "Other", DisplayName: "Admin", Email: "other@router.invalid", Password: password,
	}, []byte(password))
	check(err)
	foreign, err := app.router.CreateQueue(t.Context(), other.ID, "Other queue")
	check(err)
	call("admin/interactions", strings.Replace(body, q.ID, foreign.ID, 1), 404, nil)
	var first, replay routing.IntakeReceipt
	// A downstream transaction failure cannot turn an accepted receipt into
	// a lost task. Drop the request handler and recover via fresh relay loops.
	owner := role("postgres")
	_, err = owner.Exec("REVOKE INSERT ON v2_routing.outbox FROM v2_routing")
	check(err)
	call("admin/interactions", body, 202, &first)
	_, err = owner.Exec("GRANT INSERT(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_routing")
	check(err)
	if first.State != "received" || first.EventID == "" {
		t.Fatal("missing durable acknowledgement")
	}
	assertClear(false)
	var backlog routing.AdminSnapshot
	call("admin", "", 200, &backlog)
	if backlog.WaitingIntake != 1 || backlog.OldestIntakeID != first.ID || len(backlog.Interactions) != 0 {
		t.Fatal("admin cannot distinguish pending intake from routed work")
	}
	var verifyHistory func()
	if os.Getenv("V2_HISTORY_QA") == "true" {
		verifyHistory = testReceiptHistory(t, password, role, call, tenant.ID, first, func() routing.IntakeReceipt {
			call("logout", "{}", 200, nil)
			call("login", fmt.Sprintf(`{"tenant":"router-other","email":"other@router.invalid","password":"%s"}`, password), 200, nil)
			var history struct{ Events []any }
			call("admin/history", "", 200, &history)
			if len(history.Events) != 0 {
				t.Fatal("another tenant could read the receipt")
			}
			var second routing.IntakeReceipt
			call("admin/interactions", strings.Replace(body, q.ID, foreign.ID, 1), 201, &second)
			call("logout", "{}", 200, nil)
			login("admin")
			return second
		})
	}
	_, err = owner.Exec("UPDATE v2_routing.intake_outbox SET dispatch_after=clock_timestamp() WHERE tenant_id=$1 AND id=$2", tenant.ID, first.ID)
	check(err)
	relayCtx, stopRelay := context.WithCancel(t.Context())
	defer stopRelay()
	drained := make(chan struct{})
	replacement := routing.NewSessionRouter(role("v2_routing"), matcher)
	go func() { defer close(drained); replacement.RelayIntake(relayCtx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var recovered routing.IntakeReceipt
		call("admin/intake/"+first.ID, "", 200, &recovered)
		if recovered.State == "pending" && recovered.EventID == first.EventID {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replacement failed to deliver received task")
		}
		time.Sleep(50 * time.Millisecond)
	}
	stopRelay()
	<-drained
	if verifyHistory != nil {
		verifyHistory()
	}
	call("admin/interactions", body, 201, &replay)
	if first.ID == "" || first.ID != replay.ID || first.EventID == "" || first.EventID != replay.EventID {
		t.Fatal("unstable intake identity")
	}
	assertClear(false)
	receiptPath := "admin/intake/" + first.ID
	var status routing.IntakeReceipt
	call(receiptPath, "", 200, &status)
	if status.EventID != first.EventID || status.State != "pending" {
		t.Fatal("incorrect intake status")
	}
	call("agent/presence", "{}", 403, nil)
	call("admin/intake/"+foreign.ID, "", 404, nil)
	call("admin/interactions", strings.Replace(body, "test", "conflict", 1), 409, nil)
	call("logout", "{}", 200, nil)
	login("agent")
	call("admin", "", 403, nil)
	call("admin/history", "", 403, nil)
	call(receiptPath, "", 403, nil)
	call("admin/interactions", body, 403, nil)
	var available routing.AgentSnapshot
	call("agent/availability", `{"available":true}`, 200, &available)
	if !available.Available || available.Presence == nil || available.Presence.Generation == "" {
		t.Fatal("missing presence lease")
	}
	assertPresence(true)
	renew := fmt.Sprintf(`{"generation":"%s"}`, available.Presence.Generation)
	var lease routing.Presence
	call("agent/presence", renew, 200, &lease)
	if lease.Generation != available.Presence.Generation || !lease.ExpiresAt.After(available.Presence.ExpiresAt) {
		t.Fatal("presence renewal failed")
	}
	call("agent/presence", `{"generation":"bad"}`, 422, nil)
	call("agent/presence", `{"tenantId":"spoofed"}`, 400, nil)
	// A different authenticated session cannot extend or release the lease.
	original := client.Jar
	client.Jar, err = cookiejar.New(nil)
	check(err)
	login("agent")
	call("agent/presence", renew, 409, nil)
	var concurrent routing.AgentSnapshot
	call("agent", "", 200, &concurrent)
	if concurrent.Available || concurrent.Presence != nil || !concurrent.PresenceInUse {
		t.Fatal("second session exposed live lease")
	}
	call("agent/availability", `{"available":false}`, 409, nil)
	call("logout", "{}", 200, nil)
	client.Jar = original
	call("agent/presence", renew, 200, nil)

	// Launch after both hints have been missed. No Next call can aid recovery.
	daemon := exec.CommandContext(t.Context(), "/tmp/taskrouter")
	daemon.Env = []string{"ROUTING_DB=postgres://v2_routing:" + password + "@127.0.0.1:5432/ppv2_taskrouter_qa?sslmode=disable",
		"MATCH_REDIS_ADDR=127.0.0.1:6379", "MATCH_REDIS_PASSWORD=" + password, "ROUTER_HEALTH_ADDR=127.0.0.1:0"}
	check(daemon.Start())
	defer func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }()
	var snap routing.AgentSnapshot
	until := time.Now().Add(8 * time.Second)
	for snap.Work == nil && time.Now().Before(until) {
		time.Sleep(100 * time.Millisecond)
		call("agent", "", 200, &snap)
	}
	if snap.Work == nil || snap.Work.ID != first.ID || snap.Work.State != "offered" {
		t.Fatal("missing automatic offer")
	}
	action := func(rev int64) string { return fmt.Sprintf(`{"id":"%s","revision":%d}`, first.ID, rev) }
	old := action(snap.Work.Revision)
	call("agent/decline", old, 200, &snap)
	if snap.Available || snap.Work != nil {
		t.Fatal("decline left work or capacity")
	}
	call("agent/availability", `{"available":true}`, 200, nil)
	call("agent/presence", renew, 409, nil)
	call("agent/next", "{}", 200, &snap)
	if snap.Work == nil || snap.Work.ID != first.ID || snap.Work.State != "offered" {
		t.Fatal("missing new offer")
	}
	call("agent/accept", old, 409, nil)
	for _, step := range []struct{ action, state string }{{"accept", "active"}, {"wrap", "wrap_up"}, {"complete", ""}} {
		call("agent/"+step.action, action(snap.Work.Revision), 200, &snap)
		if step.state == "" {
			if snap.Work != nil {
				t.Fatal("completed task still assigned")
			}
		} else if snap.Work == nil || snap.Work.State != step.state {
			t.Fatalf("bad %s result", step.action)
		}
	}
	assertClear(true)
	client.Jar, err = cookiejar.New(nil)
	check(err)
	login("agent")
	call("agent/next", "{}", 200, &concurrent)
	if concurrent.Available || concurrent.Presence != nil {
		t.Fatal("Next exposed another session's availability")
	}
	call("logout", "{}", 200, nil)
	client.Jar = original
	call("agent/availability", `{"available":false}`, 200, nil)
	assertPresence(false)
	call("agent/availability", `{"available":true}`, 200, &available)
	call("logout", "{}", 200, nil)
	assertPresence(false)
	call("agent/presence", renew, 401, nil)
	call("agent", "", 401, nil)
}
