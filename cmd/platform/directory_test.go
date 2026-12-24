package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"net/http"
	"net/http/httptest"
	"os"
	"projectpoutinev2/internal/directory"
	"projectpoutinev2/internal/identity"
	"strings"
	"testing"
)

func TestExtendedDirectoryHTTP(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	cfg, e := pgx.ParseConfig(dsn)
	if dsn == "" || e != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Skip("isolated V2 only")
	}
	ctx := t.Context()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	owner := stdlib.OpenDB(*cfg)
	defer owner.Close()
	role := func(name string) stdlib.OptionOpenDB {
		return stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, e := c.Exec(ctx, "SET ROLE "+name); return e })
	}
	db := stdlib.OpenDB(*cfg, role("v2_directory"))
	defer db.Close()
	auth := stdlib.OpenDB(*cfg, role("v2_identity"))
	defer auth.Close()
	app := &application{directory: directory.New(db), identity: identity.New(auth), host: "localhost", origin: "https://localhost"}
	h := app.routes()
	seed := func(tenant, who string) (string, string, string) {
		if tenant == "" {
			check(owner.QueryRow("INSERT INTO v2_identity.tenants(slug,name,provision_digest) VALUES(gen_random_uuid()::text,'directory','x') RETURNING id").Scan(&tenant))
		}
		var user string
		check(owner.QueryRow("INSERT INTO v2_identity.users(tenant_id,role,email,display_name,salt,password_hash) VALUES($1,$2,gen_random_uuid()::text,'directory','x','x') RETURNING id", tenant, who).Scan(&user))
		token := tenant + "." + strings.Repeat("a", 43)
		if who == "agent" {
			token = tenant + "." + strings.Repeat("b", 43)
		}
		sum := sha256.Sum256([]byte(token))
		_, e := owner.Exec("INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')", tenant, user, sum[:])
		check(e)
		return tenant, user, token
	}
	tenant, _, admin := seed("", "admin")
	_, user, agent := seed(tenant, "agent")
	other, _, foreign := seed("", "admin")
	endpoint := "rows"
	call := func(token string, status int, q directory.Request) directory.Result {
		t.Helper()
		raw, e := json.Marshal(q)
		check(e)
		// Omit nil optional note so wire decoding treats it as absent.
		body := strings.ReplaceAll(string(raw), `"note":null,`, "")
		r := httptest.NewRequest("POST", app.origin+"/api/directory/"+endpoint, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", app.origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got %d want %d %s", endpoint, q.Action, w.Code, status, w.Body)
		}
		var v directory.Result
		if status == 200 {
			check(json.Unmarshal(w.Body.Bytes(), &v))
		}
		return v
	}
	q := directory.Request{Action: "createBook", Name: "Lookup"}
	call(agent, 404, q)
	table := call(admin, 200, q).ID
	grant := directory.Request{Action: "grant", Book: table, Person: user, Segment: "Gold", Edit: true}
	call(admin, 200, grant)
	secret := "restricted"
	row := directory.Request{Action: "save", Book: table, Phone: "+1 (23)-4", Segment: "Gold", Note: &secret, Units: 5, Active: true}
	v := call(admin, 200, row)
	row.Phone = "1234"
	call(admin, 409, row)
	found, e := app.directory.Lookup(ctx, tenant, table, "+1.234")
	check(e)
	if found.ID != v.ID || found.Note != nil || found.Units != 5 {
		t.Fatal("workflow lookup")
	}
	if _, e = app.directory.Lookup(ctx, other, table, "1234"); e != directory.Missing {
		t.Fatal("foreign workflow lookup")
	}
	hidden := row
	hidden.Segment = "gold"
	hidden.Phone = "456"
	unseen := call(admin, 200, hidden)
	list := directory.Request{Action: "list", Book: table}
	call(foreign, 404, list)
	view := call(agent, 200, list)
	if view.Total != 1 || view.Entries[0].Note != nil {
		t.Fatal("row mask")
	}
	list.Search = secret
	if call(agent, 200, list).Total != 0 {
		t.Fatal("hidden search")
	}
	row.ID = v.ID
	row.Revision = 1
	call(agent, 404, row)
	row.Note = nil
	row.Segment = "gold"
	call(agent, 404, row)
	row.Segment = "Gold"
	row.ID = unseen.ID
	call(agent, 404, row)
	row.ID = v.ID
	row.Units = 7
	call(agent, 200, row)
	call(agent, 404, row)
	if call(admin, 200, list).Total != 2 {
		t.Fatal("note lost")
	}
	grant.Action = "revoke"
	grant.Revision = 1
	call(admin, 200, grant)
	call(agent, 404, list)
	grant.Action = "grant"
	grant.Revision = 0
	call(admin, 409, grant)
	call(agent, 404, list)
	endpoint = "contacts"
	book := call(admin, 200, q).ID
	call(admin, 409, directory.Request{Action: "createBook", Name: "LOOKUP"})
	q = directory.Request{Action: "save", Scope: "directory", Book: book, Name: "100% Lab", Phone: "+123"}
	call(admin, 200, q)
	call(agent, 404, q)
	call(admin, 200, directory.Request{Action: "grant", Book: book, Person: user})
	call(agent, 404, q)
	list = directory.Request{Action: "list", Book: book, Scope: "directory", Search: "%"}
	if call(agent, 200, list).Total != 1 {
		t.Fatal("directory access")
	}
	list.Search = "_"
	if call(agent, 200, list).Total != 0 {
		t.Fatal("wildcard leak")
	}
	call(admin, 409, directory.Request{Action: "deleteBook", Book: book})
	q.Book = ""
	q.Scope = "personal"
	v = call(agent, 200, q)
	q.ID = v.ID
	q.Revision = 1
	q.Name = "Edited name"
	call(agent, 200, q)
	call(agent, 404, q)
	q.Scope = "shared"
	q.Action = "delete"
	q.ID = v.ID
	q.Revision = 2
	call(admin, 404, q)
	q.Scope = "personal"
	call(agent, 200, q)
}
