package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"net/http"
	"net/http/httptest"
	"os"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"strings"
	"testing"
)

func TestExtendedLifecyclePostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	cfg, err := pgx.ParseConfig(dsn)
	if dsn == "" || err != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Skip("isolated lifecycle database only")
	}
	ctx := t.Context()
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.ExecContext(ctx, q, args...); check(e) }
	uuid := func() string {
		var v string
		check(db.QueryRowContext(ctx, "SELECT gen_random_uuid()").Scan(&v))
		return v
	}
	tenants := []string{uuid(), uuid()}
	for _, v := range tenants {
		exec("INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES($1,$2,'Lifecycle','x')", v, "life-"+v)
	}
	seed := func(tenant, role, secret string) (string, string) {
		who := uuid()
		exec("INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES($1,$2,$3,'Test',$4,'x','x')", tenant, who, who+"@life.invalid", role)
		token := tenant + "." + strings.Repeat(secret, 43)
		h := sha256.Sum256([]byte(token))
		exec("INSERT INTO v2_identity.sessions(tenant_id,token_hash,user_id,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')", tenant, h[:], who)
		return who, token
	}
	tenant := tenants[0]
	admin, adminToken := seed(tenant, "admin", "a")
	agent, agentToken := seed(tenant, "agent", "b")
	other, otherToken := seed(tenants[1], "agent", "c")
	operatorToken := strings.Repeat("d", 64)
	service := func(role, host string) *application {
		conn := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(c context.Context, p *pgx.Conn) error { _, e := p.Exec(c, "SET ROLE "+role); return e }))
		t.Cleanup(func() { conn.Close() })
		return &application{identity: identity.New(conn), host: host, origin: "https://" + host, system: role == "v2_operator", lifecycleEnabled: true}
	}
	op := service("v2_operator", "127.0.0.1:28444")
	op.token = operatorToken
	team := service("v2_identity", "localhost:28443")
	call := func(app *application, path, token, body string, status int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, app.origin+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", app.origin)
		if token == operatorToken {
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		app.routes().ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s expected %d got %d %s", path, status, w.Code, w.Body)
		}
		return w.Body.String()
	}
	path := "/api/system/tenants/" + tenant + "/lifecycle"
	remove := "/api/admin/workspaces/" + agent + "/remove"
	const body = `{"workspace":"agent"}`
	step := func(action string, expected, status, count int) {
		t.Helper()
		text := call(op, path, operatorToken, fmt.Sprintf(`{"action":"%s","expected":%d}`, action, expected), status)
		if status == 200 {
			var out identity.LifecycleResult
			check(json.Unmarshal([]byte(text), &out))
			if out.Revision != int64(expected+1) || out.Removed != count {
				t.Fatalf("bad page %s", text)
			}
		}
	}
	call(team, "/api/session", agentToken, "", 200)
	call(team, path, operatorToken, body, 404)
	call(op, path, adminToken, body, 401)
	call(op, remove, operatorToken, body, 404)
	call(team, remove, agentToken, body, 403)
	call(team, "/api/admin/workspaces/"+other+"/remove", adminToken, body, 409)
	call(team, remove, adminToken, `{"workspace":"quality"}`, 409)
	queue := uuid()
	exec("INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES($1,$2,'lifecycle')", tenant, queue)
	exec("INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,assigned_agent_id) VALUES($1,$2,'ref','Test','active',$3)", tenant, queue, agent)
	call(team, remove, adminToken, body, 409)
	step("suspend", 0, 409, 0)
	exec("UPDATE v2_routing.interactions SET state='completed' WHERE tenant_id=$1", tenant)
	call(team, remove, adminToken, body, 204)
	call(team, remove, adminToken, body, 409)
	call(team, "/api/session", agentToken, "", 401)
	call(team, "/api/session", otherToken, "", 200)
	if _, e := db.Exec("UPDATE v2_identity.users SET active=true WHERE tenant_id=$1 AND id=$2", tenant, agent); e == nil {
		t.Fatal("stale grant replay succeeded")
	}
	exec("INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) SELECT $1,$2,decode(md5(i::text),'hex'),now()+interval '1 hour' FROM generate_series(1,104) i", tenant, admin)
	step("suspend", 0, 409, 0)
	step("suspend", 1, 200, 0)
	routerDB := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE v2_routing")
		return err
	}))
	defer routerDB.Close()
	router := routing.New(routerDB)
	if _, err := router.Enqueue(ctx, tenant, queue, "delayed", "Delayed admission"); err == nil {
		t.Fatal("admission succeeded during suspension")
	}
	call(team, "/api/session", adminToken, "", 401)
	step("reactivate", 2, 409, 0)
	step("purge_sessions", 2, 200, 100)
	step("reactivate", 3, 409, 0)
	step("purge_sessions", 3, 200, 5)
	step("reactivate", 4, 200, 0)
	_, err = router.Enqueue(ctx, tenant, queue, "delayed", "Delayed admission")
	check(err)
	call(team, "/api/session", adminToken, "", 401)
	call(team, "/api/session", otherToken, "", 200)
	var count int
	check(db.QueryRow("SELECT count(*) FROM v2_identity.lifecycle_events WHERE tenant_id=$1", tenant).Scan(&count))
	if count != 5 {
		t.Fatal("audit mismatch")
	}
	// The trigger must not change the caller's scope before RLS WITH CHECK.
	tx, e := db.Begin()
	check(e)
	defer tx.Rollback()
	_, e = tx.Exec("SET LOCAL ROLE v2_identity")
	check(e)
	_, e = tx.Exec("SELECT set_config('app.current_tenant',$1,true)", tenant)
	check(e)
	_, e = tx.Exec("INSERT INTO v2_identity.users(tenant_id,email,display_name,role,salt,password_hash) VALUES($1,'foreign@life.invalid','Foreign','agent','x','x')", tenants[1])
	if e == nil {
		t.Fatal("cross-scope user inserted")
	}
}
