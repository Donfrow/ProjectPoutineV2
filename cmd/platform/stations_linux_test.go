//go:build callbackstationqa

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

// OPC-6 / PHN-1. Exercise the normal sign-in, console, directory and
// removal handlers as their deployed roles, alongside direct write races.
func TestAgentStationsPostgres(t *testing.T) {
	ctx := t.Context()
	db, op, auth := telephonyDB(t, "postgres"), telephonyDB(t, "v2_operator"), telephonyDB(t, "v2_identity")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, err := db.ExecContext(ctx, q, args...); check(err) }
	id := func() string { return stationServiceFixtureUUID(t) }
	password := id()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	check(err)
	username := "station-" + id()
	exec("INSERT INTO v2_identity.system_accounts(username,password_hash,must_change,access_role) VALUES($1,$2,false,'tenants')", username, string(hash))
	system := &application{system: true, host: "127.0.0.1:28444", origin: "https://127.0.0.1:28444", hashSlots: make(chan struct{}, 2),
		systemAccounts: systemAccounts{db: op}}
	team := &application{identity: identity.New(auth), router: routing.New(telephonyDB(t, "v2_routing")), lifecycleEnabled: true,
		host: "localhost:28443", origin: "https://localhost:28443", hashSlots: make(chan struct{}, 2)}
	tenant, err := identity.New(op).CreateTenant(ctx, identity.TenantInput{Slug: "s-" + id(), Name: "Stations", DisplayName: "Owner",
		Email: "owner@example.invalid", Password: password}, []byte(id()))
	check(err)
	tid := tenant.ID
	call := func(app *application, cookie *http.Cookie, path, body string) *httptest.ResponseRecorder {
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, app.origin+path, strings.NewReader(body))
		r.Header.Set("Origin", app.origin)
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		app.routes().ServeHTTP(w, r)
		return w
	}
	want := func(w *httptest.ResponseRecorder, code int) *httptest.ResponseRecorder {
		t.Helper()
		if w.Code != code {
			t.Fatalf("expected %d, got %d (%s)", code, w.Code, w.Body)
		}
		return w
	}
	operator := want(call(system, nil, "/api/system/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)), 200).Result().Cookies()[0]
	admin := want(call(team, nil, "/api/login", fmt.Sprintf(`{"tenant":%q,"email":"owner@example.invalid","password":%q}`, tenant.Slug, password)), 200).Result().Cookies()[0]
	console := func() consoleTenant {
		t.Helper()
		var out struct{ Tenants []consoleTenant }
		check(json.Unmarshal(want(call(system, operator, "/api/console/tenants", ""), 200).Body.Bytes(), &out))
		for _, item := range out.Tenants {
			if item.ID == tid {
				return item
			}
		}
		t.Fatal("tenant missing from console")
		return consoleTenant{}
	}
	limit := func(item consoleTenant, n int) *httptest.ResponseRecorder {
		return call(system, operator, "/api/console/tenants/"+tid, fmt.Sprintf(
			`{"action":"save","revision":"%d","lifecycle":"%d","name":"Stations","quality":true,"channels":["Voice"],"limits":{"capacity.station":%d}}`, item.Revision, item.Lifecycle, n))
	}
	directory := func() identity.AgentDirectory {
		t.Helper()
		var out identity.AgentDirectory
		check(json.Unmarshal(want(call(team, admin, "/api/admin", ""), 200).Body.Bytes(), &out))
		return out
	}
	create := func(name string) *httptest.ResponseRecorder {
		return call(team, admin, "/api/admin/agents", fmt.Sprintf(`{"displayName":%q,"email":%q,"password":%q}`, name, name+"@example.invalid", password))
	}
	if s := directory(); s.StationCount != 0 || s.StationLimit != 10000 || !s.LifecycleEnabled {
		t.Fatal("unexpected initial capacity")
	}
	want(limit(console(), 0), 200)
	want(create("none"), 409)
	want(limit(console(), 1), 200)
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, name := range []string{"one", "two"} {
		go func() { results <- create(name) }()
	}
	a, b := <-results, <-results
	if b.Code == 201 {
		a, b = b, a
	}
	want(b, 409)
	var agent identity.User
	check(json.Unmarshal(want(a, 201).Body.Bytes(), &agent))
	if !uuidPattern.MatchString(agent.StationID) || agent.StationID == agent.ID {
		t.Fatal("missing distinct station")
	}
	if s := directory(); s.StationCount != 1 || len(s.Agents) != 1 || s.Agents[0].StationID != agent.StationID || !s.Agents[0].Removable {
		t.Fatal("missing reserved station")
	}
	// Replays from a client that lost the response at capacity cannot double-charge.
	want(create(agent.DisplayName), 409)
	item := console()
	if item.StationCount != 1 || item.Limits["capacity.station"] != 1 {
		t.Fatal("operator usage mismatch")
	}
	want(limit(item, 0), 409)
	if console().Revision != item.Revision {
		t.Fatal("rejected save advanced revision")
	}
	if _, err = op.ExecContext(ctx, `UPDATE v2_identity.console_tenants SET limits='{"capacity.station":0}' WHERE tenant_id=$1`, tid); !identity.StationUnavailable(err) {
		t.Fatalf("direct capacity reduction was not fenced (%v)", err)
	}
	if _, err = auth.ExecContext(ctx, "DELETE FROM v2_identity.agent_stations"); err == nil {
		t.Fatal("runtime role can drop stations")
	}
	tx, err := auth.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, id())
	check(err)
	var count int
	check(tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_identity.agent_stations WHERE tenant_id=$1", tid).Scan(&count))
	if count != 0 {
		t.Fatal("foreign stations visible")
	}
	check(tx.Rollback())

	remove := func() *httptest.ResponseRecorder {
		return call(team, admin, "/api/admin/workspaces/"+agent.ID+"/remove", `{"workspace":"agent"}`)
	}
	q, target, binding := id(), id(), id()
	exec("INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES($1,$2,'Origin'),($1,$3,'Destination')", tid, q, target)
	exec("INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES($1,$2,$3)", tid, q, agent.ID)
	exec(`INSERT INTO v2_voice.bindings(tenant_id,generation,queue_id,enabled,media_enabled,transfer_agent_id,transfer_queue_id)
		VALUES($1,$2,$3,true,true,$4,$5)`, tid, binding, q, agent.ID, target)
	if directory().Agents[0].Removable {
		t.Fatal("enabled transfer grant offered for deletion")
	}
	want(remove(), 409)
	exec("UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE generation=$1", binding)
	want(remove(), 409)
	exec("UPDATE v2_voice.bindings SET drained=true WHERE generation=$1", binding)
	exec(`INSERT INTO v2_identity.manual_calls(tenant_id,user_id,operation_id,station_id,lease_id,route_id,policy_revision,request_mac)
		VALUES($1,$2,gen_random_uuid(),$3,gen_random_uuid(),gen_random_uuid(),1,sha256('x'::bytea))`, tid, agent.ID, agent.StationID)
	if directory().Agents[0].Removable {
		t.Fatal("pending dial not shown as blocking retirement")
	}
	want(remove(), 409)
	exec(`UPDATE v2_identity.manual_calls SET state='submitted',setup_leg=gen_random_uuid(),settled_at=clock_timestamp() WHERE tenant_id=$1`, tid)
	if directory().Agents[0].Removable {
		t.Fatal("unreconciled setup leg permitted retirement")
	}
	want(remove(), 409)
	if _, err = db.ExecContext(ctx, "DELETE FROM v2_identity.agent_stations WHERE tenant_id=$1 AND id=$2", tid, agent.StationID); err == nil {
		t.Fatal("direct station removal bypassed submitted call")
	}
	exec(`UPDATE v2_identity.manual_calls SET state='rejected',setup_leg=NULL,settled_at=clock_timestamp() WHERE tenant_id=$1`, tid)
	want(remove(), 204)
	want(remove(), 409)
	if s := directory(); s.StationCount != 0 || len(s.Agents) != 0 {
		t.Fatal("retirement left a station")
	}
	if _, err = db.ExecContext(ctx, `UPDATE v2_identity.users SET active=true WHERE tenant_id=$1 AND id=$2`, tid, agent.ID); err == nil {
		t.Fatal("retired user replay")
	}

	// Hold the same lock as both writers so the winner is free to vary.
	tx, err = db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,963634))`, tid)
	check(err)
	current := console()
	const insert = `INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
		VALUES($1,$2,'direct@example.invalid','Direct','agent','x','x')`
	direct := id()
	changed := make(chan error, 1)
	go func() { _, e := db.ExecContext(ctx, insert, tid, direct); changed <- e }()
	go func() { results <- limit(current, 0) }()
	check(tx.Commit())
	err = <-changed
	w := <-results
	if err == nil {
		want(w, 409)
		exec("DELETE FROM v2_identity.users WHERE tenant_id=$1 AND id=$2", tid, direct)
	} else {
		if !identity.StationUnavailable(err) {
			t.Fatal(err)
		}
		want(w, 200)
		want(limit(console(), 1), 200)
	}
	exec(insert, tid, direct)
	exec("UPDATE v2_identity.users SET active=false WHERE tenant_id=$1 AND id=$2", tid, direct)
	want(limit(console(), 0), 200)
	activate := "UPDATE v2_identity.users SET active=true WHERE tenant_id=$1 AND id=$2"
	if _, err = db.ExecContext(ctx, activate, tid, direct); !identity.StationUnavailable(err) {
		t.Fatal("disabled capacity ignored on reactivation")
	}
	want(limit(console(), 1), 200)
	exec(activate, tid, direct)
	exec("DELETE FROM v2_identity.users WHERE tenant_id=$1 AND id=$2", tid, direct)
	if console().StationCount != 0 {
		t.Fatal("physical delete leaked capacity")
	}
	// Block the admission, revoke the session, then free the seat. Poll for
	// this exact blocker to avoid relying on password hashing or sleep times.
	tx, err = db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	var pid int
	check(tx.QueryRowContext(ctx, "SELECT pg_backend_pid() FROM pg_advisory_xact_lock(hashtextextended($1,963634))", tid).Scan(&pid))
	go func() { results <- create("revoked") }()
	for until := time.Now().Add(4 * time.Second); ; {
		var waiting bool
		check(db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting))
		if waiting {
			break
		}
		if time.Now().After(until) {
			t.Fatal("creation never reached the station lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	check(team.identity.Logout(ctx, admin.Value))
	check(tx.Commit())
	want(<-results, 401)
	if console().StationCount != 0 {
		t.Fatal("revoked session consumed a station")
	}
	exec("UPDATE v2_identity.tenants SET active=false WHERE id=$1", tid)
	if _, err = db.ExecContext(ctx, insert, tid, direct); !identity.StationUnavailable(err) {
		t.Fatal("suspended tenant accepted a station")
	}
}
