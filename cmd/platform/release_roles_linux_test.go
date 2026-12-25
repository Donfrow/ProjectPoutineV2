//go:build linux

package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"projectpoutinev2/internal/chat"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/quality"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/sms"
	"strings"
	"testing"
)

// TestReleaseBridge carries intercepted browser requests over docker exec
// stdin. The candidate has no listener, mounts, external network or workers.
func TestReleaseBridge(t *testing.T) {
	if os.Getenv("V2_RELEASE_ROLES") != "isolated" {
		t.Skip("disposable role fixture")
	}
	cfg, err := pgx.ParseConfig("host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	role := func(name string) *sql.DB {
		d := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, err := c.Exec(ctx, "SET ROLE "+name); return err }))
		t.Cleanup(func() { d.Close() })
		return d
	}
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	operator := role("v2_operator")
	sys := &application{system: true, token: strings.Repeat("e", 64), host: "127.0.0.1:28444", origin: "https://127.0.0.1:28444", hashSlots: make(chan struct{}, 2), identity: identity.New(operator), lifecycleEnabled: true}
	sys.systemAccounts.db = operator
	rdb := role("v2_routing")
	tenant := &application{host: "localhost:28443", origin: "https://localhost:28443", hashSlots: make(chan struct{}, 2), identity: identity.New(role("v2_identity")), router: routing.New(rdb), routingDB: rdb, quality: quality.New(role("v2_quality")), operations: operations.New(role("v2_ops_scope"), role("v2_ops_supervisor"), role("v2_ops_reporting")), lifecycleEnabled: true}
	tenant.chats = chat.New(role("v2_chat"))
	tenant.sms = sms.New(role("v2_sms"))
	ctx := t.Context()
	fixture := role("postgres")
	_, err = fixture.ExecContext(ctx, identity.SystemAccountsSQL)
	check(err)
	hash, err := bcrypt.GenerateFromPassword([]byte("Isolated-system-351"), bcrypt.DefaultCost)
	check(err)
	_, err = fixture.ExecContext(ctx, `INSERT INTO v2_identity.system_accounts(username,password_hash,must_change) VALUES ('release351',$1,false)`, string(hash))
	check(err)
	const pass = "Isolated-role-351"
	org, err := sys.identity.CreateTenant(ctx, identity.TenantInput{Slug: "release351", Name: "V2 Release", Email: "admin@release.invalid", DisplayName: "Admin", Password: pass}, []byte(sys.token))
	check(err)
	_, err = fixture.ExecContext(ctx, "INSERT INTO v2_identity.console_tenants(tenant_id,quality) VALUES ($1,true)", org.ID)
	check(err)
	for _, name := range []string{"agent", "supervisor", "reporting", "quality"} {
		input := identity.AccountInput{Email: name + "@release.invalid", DisplayName: name, Password: pass}
		if name == "agent" {
			agent, e := tenant.identity.CreateAgent(ctx, org.ID, input)
			check(e)
			_, err = role("postgres").ExecContext(ctx, `WITH q AS (INSERT INTO v2_routing.queues(tenant_id,name) VALUES ($1,'Local tools') RETURNING id)
			INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,assigned_agent_id)
			SELECT $1,id,'agent351','Order enquiry','active',$2 FROM q`, org.ID, agent.ID)
			check(err)
			state := t.TempDir()
			config := filepath.Join(state, "connectors.json")
			check(os.WriteFile(config, []byte(fmt.Sprintf(`{"version":1,"bindings":[],"agentToolsTenants":[%q]}`, org.ID)), 0600))
			check(tenant.loadConnectors(config, state))
			defer tenant.closeConnectors()
		} else {
			_, err = tenant.identity.CreateStaff(ctx, org.ID, input, name)
		}
		check(err)
	}
	apps := map[string]http.Handler{sys.origin: sys.routes(), tenant.origin: tenant.routes()}
	// Distinct origins and capability boundaries, even with valid credentials.
	for _, v := range []struct{ origin, path string }{{tenant.origin, "/api/tenants"}, {sys.origin, "/api/session"}} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", v.origin+v.path, nil)
		req.Header.Set("Authorization", "Bearer "+sys.token)
		apps[v.origin].ServeHTTP(w, req)
		if w.Code != 404 {
			t.Fatal("role boundary", w.Code)
		}
	}
	fmt.Println("READY")
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		var q struct {
			Origin, Path, Method, Body string
			Headers                    map[string]string
		}
		check(json.Unmarshal(scanner.Bytes(), &q))
		if q.Method == "DONE" {
			return
		}
		h := apps[q.Origin]
		if h == nil || !strings.HasPrefix(q.Path, "/") {
			t.Fatal("unexpected target")
		}
		r := httptest.NewRequest(q.Method, q.Origin+q.Path, strings.NewReader(q.Body))
		for k, v := range q.Headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		check(json.NewEncoder(os.Stdout).Encode(struct {
			Code    int
			Headers http.Header
			Body    []byte
		}{w.Code, w.Header(), w.Body.Bytes()}))
	}
	t.Fatal("role fixture disconnected")
}
