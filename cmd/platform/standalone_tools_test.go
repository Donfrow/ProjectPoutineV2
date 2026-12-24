package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/interactiontools"
	"projectpoutinev2/internal/routing"
)

func TestStandaloneToolsPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	cfg, err := pgx.ParseConfig(dsn)
	if dsn == "" || err != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Skip("disposable database only")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db := stdlib.OpenDB(*cfg)
	defer func() { db.Close() }()
	login := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE v2_identity")
		return err
	}))
	defer func() { login.Close() }()
	work := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE v2_routing")
		return err
	}))
	defer func() { work.Close() }()
	router := routing.New(work)
	makeApp := func() *application {
		return &application{host: "localhost", origin: "https://localhost", identity: identity.New(login), router: router, routingDB: work}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		check(err)
	}
	tenant := func() string {
		var id string
		check(db.QueryRowContext(ctx, "SELECT gen_random_uuid()").Scan(&id))
		exec("INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES($1,$2,'Tools',decode('00','hex'))", id, "tools-"+id)
		return id
	}
	user := func(scope, role, seed string) (string, string) {
		var id string
		check(db.QueryRowContext(ctx, "SELECT gen_random_uuid()").Scan(&id))
		exec("INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES($1,$2,$3,'Local tools',$4,decode('00','hex'),decode('00','hex'))", scope, id, seed+"@tools.invalid", role)
		token := scope + "." + strings.Repeat(seed, 43)
		hash := sha256.Sum256([]byte(token))
		exec("INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')", scope, id, hash[:])
		return id, token
	}
	active := func(scope, agent string) routing.Interaction {
		q, err := router.CreateQueue(ctx, scope, "Tools")
		check(err)
		check(router.AddMember(ctx, scope, q.ID, agent))
		_, err = router.Enqueue(ctx, scope, q.ID, "local-tools", "Standalone")
		check(err)
		_, err = router.SetAvailable(ctx, scope, agent, true)
		check(err)
		offer, err := router.Next(ctx, scope, agent)
		check(err)
		if offer.Work == nil {
			t.Fatal("expected offer")
		}
		state, err := router.Transition(ctx, scope, agent, offer.Work.ID, "accept", offer.Work.Revision)
		check(err)
		if state.Work == nil || state.Work.State != "active" {
			t.Fatal("missing active assignment")
		}
		return *state.Work
	}
	enabled, disabled := tenant(), tenant()
	agent, token := user(enabled, "agent", "a")
	_, other := user(enabled, "agent", "b")
	adminID, admin := user(enabled, "admin", "c")
	foreignAgent, foreign := user(disabled, "agent", "d")
	item, foreignItem := active(enabled, agent), active(disabled, foreignAgent)
	root := t.TempDir()
	check(os.Chmod(root, 0700))
	file := filepath.Join(t.TempDir(), "connectors.json")
	config, err := json.Marshal(map[string]any{"version": 1, "bindings": []any{}, "agentToolsTenants": []string{enabled}})
	check(err)
	check(os.WriteFile(file, config, 0600))
	app := makeApp()
	defer func() { app.closeConnectors() }()

	type result struct {
		Field   interactiontools.Value
		Banners []interactiontools.Banner
	}
	call := func(cookie string, task routing.Interaction, action, value string, expected uint64, want ...int) result {
		t.Helper()
		q := map[string]any{"id": task.ID, "revision": task.Revision, "action": action, "expected": expected}
		if action == "save" {
			q["value"] = value
		}
		if action == "remind" {
			q["request"] = "302b2551-89d4-4619-9a9a-613248801078"
		}
		body, err := json.Marshal(q)
		check(err)
		r := httptest.NewRequest("POST", "https://localhost/api/agent/tools", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://localhost")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		}
		w := httptest.NewRecorder()
		app.routes().ServeHTTP(w, r)
		if !slices.Contains(want, w.Code) {
			t.Fatalf("%s got HTTP %d, expected %v", action, w.Code, want)
		}
		var out result
		if w.Code == 200 {
			if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatal("cacheable tool response")
			}
			check(json.Unmarshal(w.Body.Bytes(), &out))
			if out.Field.ID != "reference" {
				t.Fatal("unexpected field")
			}
		} else if strings.Contains(w.Body.String(), "ref-one") {
			t.Fatal("reference leaked on denial")
		}
		return out
	}
	call(token, item, "read", "", 0, 404)
	check(app.loadConnectors(file, root))
	second := makeApp()
	if second.loadConnectors(file, root) == nil {
		second.closeConnectors()
		t.Fatal("second tools writer admitted")
	}
	call("", item, "read", "", 0, 401)
	call(admin, item, "read", "", 0, 403)
	call(other, item, "read", "", 0, 409)
	call(foreign, foreignItem, "read", "", 0, 403, 404, 409)
	call(token, foreignItem, "read", "", 0, 409)
	stale := item
	stale.Revision--
	call(token, stale, "save", "old", 0, 409)
	for range 2 {
		out := call(token, item, "save", "ref-one", 0, 200)
		if !out.Field.Set || out.Field.Text != "ref-one" || out.Field.Sequence != 1 {
			t.Fatal("non-idempotent reference")
		}
	}
	call(token, item, "save", "changed", 0, 409)
	for _, alias := range []string{strings.ToUpper(item.ID), strings.ReplaceAll(item.ID, "-", "")} {
		v := item
		v.ID = alias
		out := call(token, v, "read", "", 0, 200, 400, 404, 409)
		if out.Field.ID != "" && (out.Field.Text != "ref-one" || out.Field.Sequence != 1) {
			t.Fatal("UUID alias opened shadow state")
		}
	}
	pressed := call(token, item, "remind", "", 0, 200)
	if len(pressed.Banners) != 1 || pressed.Banners[0].Message == "" {
		t.Fatal("missing reminder")
	}
	app.closeConnectors()
	old := token
	root = restoreStandaloneState(t, t.TempDir(), root, jointFixture{cfg: cfg, db: &db, login: &login, work: &work, file: file, sessions: []*string{&token, &other, &foreign, &admin}, denied: adminID})
	router = routing.New(work)
	app = makeApp()
	check(app.loadConnectors(file, root))
	if old != token {
		call(old, item, "read", "", 0, 401)
		call(admin, item, "read", "", 0, 401)
		call(token, item, "remind", "", 0, 409)
	}
	call(other, item, "read", "", 0, 409)
	call(foreign, item, "read", "", 0, 403, 404, 409)
	call(token, stale, "remind", "", 0, 409)
	call(token, item, "save", "changed", 0, 409)
	if saved := call(token, item, "save", "ref-one", 0, 200); saved.Field != pressed.Field {
		t.Fatal("replay changed the restored reference")
	}
	action := "remind"
	if old != token {
		action = "read"
	}
	replayed := call(token, item, action, "", 0, 200)
	if replayed.Field != pressed.Field || !slices.Equal(replayed.Banners, pressed.Banners) {
		t.Fatal("restart changed reference or extended reminder")
	}
	wrap, err := router.Transition(ctx, enabled, agent, item.ID, "wrap", item.Revision)
	check(err)
	call(token, item, "clear", "", 1, 409)
	cleared := call(token, *wrap.Work, "clear", "", 1, 200)
	if cleared.Field.Set || !cleared.Field.Cleared || cleared.Field.Sequence != 2 {
		t.Fatal("wrap-up clear failed")
	}
	check(app.identity.Logout(ctx, token))
	call(token, *wrap.Work, "read", "", 0, 401)
}

type jointFixture struct {
	cfg             *pgx.ConnConfig
	db, login, work **sql.DB
	file, denied    string
	sessions        []*string
}
