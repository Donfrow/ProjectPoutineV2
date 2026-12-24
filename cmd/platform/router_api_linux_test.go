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
	app := &application{identity: auth, router: routing.NewSessionRouter(role("v2_routing"), matcher), hashSlots: make(chan struct{}, 2)}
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
	body := fmt.Sprintf(`{"queueId":"%s","externalId":"one","subject":"test"}`, q.ID)
	other, err := identity.New(role("v2_operator")).CreateTenant(t.Context(), identity.TenantInput{
		Slug: "router-other", Name: "Other", DisplayName: "Admin", Email: "other@router.invalid", Password: password,
	}, []byte(password))
	check(err)
	foreign, err := app.router.CreateQueue(t.Context(), other.ID, "Other queue")
	check(err)
	call("admin/interactions", strings.Replace(body, q.ID, foreign.ID, 1), 404, nil)
	var first, replay routing.Interaction
	call("admin/interactions", body, 201, &first)
	call("admin/interactions", body, 201, &replay)
	if first.ID == "" || first.ID != replay.ID {
		t.Fatal("unstable intake identity")
	}
	call("admin/interactions", strings.Replace(body, "test", "conflict", 1), 409, nil)
	call("logout", "{}", 200, nil)
	login("agent")
	call("admin", "", 403, nil)
	call("admin/interactions", body, 403, nil)
	call("agent/availability", `{"available":true}`, 200, nil)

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
	call("agent/availability", `{"available":false}`, 200, nil)
	call("logout", "{}", 200, nil)
	call("agent", "", 401, nil)
}
