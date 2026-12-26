package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Only run inside a disposable Postgres container with an empty fixture DB.
func TestGroupRevisionHTTP(t *testing.T) {
	if os.Getenv("PP_TEST_GROUPS") != "1" {
		t.Skip("requires isolated Postgres fixture")
	}
	db, err := sql.Open("pgx", "host=/var/run/postgresql user=postgres dbname=group_fixture sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
CREATE SCHEMA v2_identity;
CREATE SCHEMA v2_tenantadmin;
CREATE SCHEMA v2_routing;
CREATE SCHEMA v2_workflow;
CREATE TABLE v2_identity.tenants(id uuid,slug text,name text,active boolean);
CREATE TABLE v2_identity.users(tenant_id uuid,id text,display_name text,email text,role text,active boolean);
CREATE TABLE v2_identity.sessions(tenant_id uuid,user_id text,token_hash bytea,expires_at timestamptz);
CREATE TABLE v2_identity.login_aliases(tenant_id uuid,user_id text,login_id text,is_current boolean);
CREATE TABLE v2_tenantadmin.profile_history(tenant_id uuid,staff_id text,revision bigint,actor text,at timestamptz,field text DEFAULT 'display');
CREATE TABLE v2_tenantadmin.setup(tenant_id uuid PRIMARY KEY,owner_id text,revision bigint,config jsonb);
CREATE TABLE v2_tenantadmin.audit(tenant_id uuid,revision bigint,actor text,section text,at timestamptz DEFAULT now(),PRIMARY KEY(tenant_id,revision));
CREATE TABLE v2_tenantadmin.resources(id text,kind text,name text,number text,domain text,revision bigint);
CREATE TABLE v2_routing.queues(tenant_id uuid,id text,name text);
CREATE TABLE v2_routing.queue_members(tenant_id uuid,queue_id text,agent_id text);
CREATE TABLE v2_workflow.workflows(tenant_id uuid,id text,name text,channel text,role text,active bigint);`)
	const tenant = "00000000-0000-4000-8000-000000000001"
	exec("INSERT INTO v2_identity.tenants VALUES ($1,'test','Test',true)", tenant)
	token := func(id string) string { return tenant + "." + strings.Repeat(id, 43) }
	for _, id := range []string{"a", "b"} {
		sum := sha256.Sum256([]byte(token(id)))
		exec("INSERT INTO v2_identity.users VALUES ($1,$2,'Admin','test@example.test','admin',true)", tenant, id)
		exec("INSERT INTO v2_identity.sessions VALUES ($1,$2,$3,now()+interval '1 hour')", tenant, id, sum[:])
	}
	exec(`INSERT INTO v2_tenantadmin.setup VALUES ($1,'a',7,'{"Routing":{"Zone":"UTC","extra":1}}')`, tenant)
	request := func(actor, rev, section, value string) *httptest.ResponseRecorder {
		data, _ := json.Marshal(change{Section: section, Revision: rev, Value: json.RawMessage(value)})
		r := httptest.NewRequest("POST", "https://localhost:28446/api/admin/setup", strings.NewReader(string(data)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://localhost:28446")
		r.AddCookie(&http.Cookie{Name: "__Host-poutinev2", Value: token(actor)})
		w := httptest.NewRecorder()
		service{db}.ServeHTTP(w, r)
		return w
	}
	post := func(actor, rev, section, value string, code int, edit, activation string) {
		t.Helper()
		w := request(actor, rev, section, value)
		if w.Code != code {
			t.Fatalf("got %d want %d: %s", w.Code, code, w.Body.String())
		}
		if code == 200 {
			var out snapshot
			if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Revision != edit || out.ActivationRevision != activation {
				t.Fatalf("unexpected revisions: %s", w.Body.String())
			}
		}
	}
	const all = `{"Groups":[{"Name":"All","Members":["b"],"Permissions":["people","skills","routing"]}]}`
	const limited = `{"Groups":[{"Name":"Editors","Members":["b"],"Permissions":["skills"]}]}`
	const empty = `{"Groups":[]}`
	const direct = `{"UserID":"b","Permissions":["routing"]}`
	const clear = `{"UserID":"b","Permissions":[]}`
	post("a", "7", "groups", `{"Groups":null}`, 400, "", "")
	post("b", "7", "groups", all, 403, "", "")
	post("a", "7", "groups", limited, 200, "8", "7")
	post("b", "8", "accounts", direct, 403, "", "")
	post("a", "8", "accounts", direct, 200, "9", "7")
	post("a", "8", "routing", `{"Zone":"UTC"}`, 409, "", "")
	var ok bool
	if err := db.QueryRow(`SELECT revision=7 AND config#>>'{Routing,extra}'='1'
 AND config#>>'{People,Groups,0,Name}'='Editors' AND (SELECT count(*) FROM v2_tenantadmin.audit)=2
 FROM v2_tenantadmin.setup`).Scan(&ok); err != nil || !ok {
		t.Fatalf("group persistence: %v", err)
	}
	post("a", "9", "groups", empty, 200, "10", "7")
	post("b", "10", "skills", `{"Skills":[]}`, 403, "", "")
	post("b", "10", "routing", `{"Zone":"UTC"}`, 200, "11", "11")
	post("a", "11", "accounts", clear, 200, "12", "11")
	post("a", "12", "routing", `{"Zone":"UTC"}`, 200, "13", "13")
	post("b", "13", "routing", `{"Zone":"UTC"}`, 403, "", "")
	if err := db.QueryRow(`SELECT config->'Accounts'='{}'::jsonb AND config#>'{People,Groups}'='[]'::jsonb
 AND (SELECT count(*) FROM v2_tenantadmin.audit WHERE section='accounts')=2 FROM v2_tenantadmin.setup`).Scan(&ok); err != nil || !ok {
		t.Fatalf("explicit empty policy: %v", err)
	}
	// Both forms read the same snapshot. Only one may win the edit revision.
	status := make(chan int, 2)
	go func() { status <- request("a", "13", "accounts", direct).Code }()
	go func() { status <- request("a", "13", "groups", all).Code }()
	first, second := <-status, <-status
	if !(first == 200 && second == 409 || first == 409 && second == 200) {
		t.Fatalf("concurrent writes: %d %d", first, second)
	}
	// DPL-2. Even a fully delegated setup administrator has no global
	// assignment rights. Deleting a group races a stale dial plan save.
	exec("INSERT INTO v2_identity.users VALUES ($1,'c','Agent','agent@example.test','agent',true)", tenant)
	const policy = `{"Plans":[{"Name":"Local","Patterns":["2XXX"],"Groups":["All"]}],"Memberships":[{"Name":"All","Members":["c"]}]}`
	post("a", "14", "groups", all, 200, "15", "13")
	post("b", "15", "dialing", policy, 403, "", "")
	post("a", "15", "dialing", policy, 200, "16", "13")
	go func() { status <- request("a", "16", "dialing", policy).Code }()
	go func() { status <- request("a", "16", "groups", empty).Code }()
	first, second = <-status, <-status
	if !(first == 200 && second == 409 || first == 409 && second == 200) {
		t.Fatalf("concurrent grant edits: %d %d", first, second)
	}
	post("a", "17", "groups", empty, 200, "18", "13")
	post("a", "18", "groups", all, 200, "19", "13")
	if err := db.QueryRow(`SELECT revision=13 AND config#>'{Dialing,Plans,0,Groups}'='[]'::jsonb
 AND config#>'{Dialing,Memberships}'='[]'::jsonb FROM v2_tenantadmin.setup`).Scan(&ok); err != nil || !ok {
		t.Fatalf("dial grants survived group removal: %v", err)
	}

	// A valid cookie at receipt might be revoked while waiting on an edit.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,963634))", tenant); err != nil {
		t.Fatal(err)
	}
	go func() { status <- request("a", "19", "dialing", policy).Code }()
	deadline := time.Now().Add(4 * time.Second)
	for {
		if err = db.QueryRow(`SELECT EXISTS (SELECT FROM pg_locks WHERE locktype='advisory' AND NOT granted
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()))`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("policy writer did not wait for the tenant lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	exec("DELETE FROM v2_identity.sessions WHERE user_id='a'")
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if code := <-status; code != 401 {
		t.Fatalf("revoked owner wrote policy: %d", code)
	}
}
