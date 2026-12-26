//go:build callbackstationqa

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

type stationTestRow struct {
	StationID, UserID, DisplayName, Email, ExtensionID, Extension, Realm, Registration string
	ObservedAt, RegistrationExpiresAt, LeaseGeneration, LeaseExpiresAt                 string
	CanRelease                                                                         bool
}

// OPC-6, PHN-1. Exercise signed-in consoles and the private switch listener
// together under the deployed roles. Never connect to a real phone or switch.
func TestStationControlHTTP(t *testing.T) {
	ctx := t.Context()
	db, op, work := telephonyDB(t, "postgres"), telephonyDB(t, "v2_operator"), telephonyDB(t, "v2_routing")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, err := db.ExecContext(ctx, q, args...); check(err) }
	id := func() string { return stationServiceFixtureUUID(t) }
	secret := rand.Text()
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
	check(err)
	tenant, err := identity.New(op).CreateTenant(ctx, identity.TenantInput{Slug: "phone-qa", Name: "Phones", Email: "owner@example.invalid", DisplayName: "Owner", Password: secret}, []byte(rand.Text()))
	check(err)
	tid := tenant.ID
	_, err = op.ExecContext(ctx, `INSERT INTO v2_identity.console_tenants(tenant_id,channels,quality) VALUES ($1,'["Voice"]',false)`, tid)
	check(err)
	sys := &application{system: true, host: "127.0.0.1:28444", origin: "https://127.0.0.1:28444", hashSlots: make(chan struct{}, 2), systemAccounts: systemAccounts{db: op}}
	team := &application{identity: identity.New(telephonyDB(t, "v2_identity")), router: routing.New(work), voice: voice.New(work),
		lifecycleEnabled: true, host: "localhost:28446", origin: "https://localhost:28446", hashSlots: make(chan struct{}, 2)}
	servers := map[*application]*httptest.Server{sys: httptest.NewTLSServer(sys.routes()), team: httptest.NewTLSServer(team.routes())}
	for _, s := range servers {
		defer s.Close()
	}
	setup := stationSetupClient(t)
	const configure = "/api/admin/setup"
	type obj = map[string]any
	type result struct {
		code    int
		data    []byte
		cookies []*http.Cookie
		err     error
	}
	request := func(client *http.Client, base, host, origin, path string, cookie *http.Cookie, body any) result {
		var buf bytes.Buffer
		method := "GET"
		if body != nil {
			method = "POST"
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				return result{err: err}
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, base+path, &buf)
		if err != nil {
			return result{err: err}
		}
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		if err != nil {
			return result{err: err}
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		return result{resp.StatusCode, data, resp.Cookies(), err}
	}
	send := func(app *application, cookie *http.Cookie, path string, body any) result {
		s := servers[app]
		client, base := s.Client(), s.URL
		if path == configure {
			client, base = setup, "http://"+app.host
		}
		return request(client, base, app.host, app.origin, path, cookie, body)
	}
	want := func(r result, status int, out any) {
		t.Helper()
		check(r.err)
		if r.code != status {
			var detail struct{ Error string }
			_ = json.Unmarshal(r.data, &detail)
			t.Fatalf("want %d, got %d (%s)", status, r.code, detail.Error)
		}
		if out != nil {
			check(json.Unmarshal(r.data, out))
		}
	}
	login := func(app *application, path string, body obj) *http.Cookie {
		t.Helper()
		r := send(app, nil, path, body)
		want(r, 200, nil)
		if len(r.cookies) == 0 {
			t.Fatal("missing sign-in cookie")
		}
		return r.cookies[0]
	}
	operator := func(role string) *http.Cookie {
		t.Helper()
		name := "phone-qa-" + role
		exec("INSERT INTO v2_identity.system_accounts(username,password_hash,must_change,access_role) VALUES ($1,$2,false,$3)", name, string(hash), role)
		return login(sys, "/api/system/login", obj{"username": name, "password": secret})
	}
	owner, tech, auditor, tenants := operator("owner"), operator("telephony"), operator("auditor"), operator("tenants")
	signIn := func(email string) *http.Cookie {
		return login(team, "/api/login", obj{"tenant": tenant.Slug, "email": email, "password": secret})
	}
	admin := signIn("owner@example.invalid")
	create := func(name string) identity.User {
		var u identity.User
		want(send(team, admin, "/api/admin/agents", obj{"email": name + "@example.invalid", "displayName": name, "password": secret}), 201, &u)
		return u
	}
	a, b := create("Alex"), create("Bea")
	agent := signIn("alex@example.invalid")
	// SEC-1. The email credential remains valid. Renaming an alias must
	// win against a sign-in that finished checking the old alias and is
	// waiting to issue a session. Both requests use their real services.
	{
		edit := func(subject, prior, wanted, revision string) obj {
			return obj{"Section": "login", "Revision": revision,
				"Value": obj{"ID": subject, "Previous": prior, "LoginID": wanted}}
		}
		sign := func(login string) result {
			return send(team, nil, "/api/login", obj{"tenant": tenant.Slug, "email": login, "password": secret})
		}
		setID := edit(a.ID, "", " BFewster ", "0")
		want(send(team, agent, configure, setID), 403, nil)
		want(send(team, admin, configure, edit(id(), "", "bfewster", "0")), 403, nil)
		want(send(team, admin, configure, edit(a.ID, "", "mail@example.invalid", "0")), 400, nil)
		want(send(team, admin, configure, setID), 200, nil)
		want(send(team, admin, configure, setID), 409, nil)
		var first, second identity.Session
		want(sign("BFEWSTER"), 200, &first)
		if first.UserID != a.ID {
			t.Fatal("wrong initial alias owner")
		}
		tx, err := db.BeginTx(ctx, nil)
		check(err)
		defer tx.Rollback()
		var pid int
		check(tx.QueryRowContext(ctx, "SELECT pg_backend_pid() FROM pg_advisory_xact_lock(hashtextextended($1,963634))", tid).Scan(&pid))
		waiting := func(n int) {
			deadline := time.Now().Add(4 * time.Second)
			for {
				var count int
				check(db.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks held JOIN pg_locks pending
 ON (held.locktype,held.database,held.classid,held.objid,held.objsubid)=
    (pending.locktype,pending.database,pending.classid,pending.objid,pending.objsubid)
 WHERE held.pid=$1 AND held.locktype='advisory' AND held.granted AND NOT pending.granted`, pid).Scan(&count))
				if count == n {
					return
				}
				if time.Now().After(deadline) {
					t.Fatal("expected blocked login or rename")
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		change, blocked := make(chan result, 1), make(chan result, 1)
		go func() { change <- send(team, admin, configure, edit(a.ID, "bfewster", "brfewster", "1")) }()
		waiting(1)
		go func() { blocked <- sign("bfewster") }()
		waiting(2)
		check(tx.Commit())
		var updated struct {
			Catalog struct {
				Users []struct{ ID, LoginID, ProfileRevision string }
			}
		}
		want(<-change, 200, &updated)
		want(<-blocked, 401, nil)
		found := false
		for _, u := range updated.Catalog.Users {
			if u.ID == a.ID {
				found = u.LoginID == "brfewster" && u.ProfileRevision == "2"
			}
		}
		if !found {
			t.Fatal("missing updated login in staff catalogue")
		}
		want(sign("bfewster"), 401, nil)
		want(sign("brfewster"), 200, &second)
		if first.UserID != second.UserID || first.Email != second.Email || second.UserID != a.ID {
			t.Fatal("account identity changed")
		}
		want(sign("alex@example.invalid"), 200, nil)
		want(send(team, admin, configure, edit(b.ID, "", "bfewster", "0")), 409, nil)
		want(send(team, admin, configure, edit(b.ID, "", "brfewster", "0")), 409, nil)
		var secure bool
		check(db.QueryRowContext(ctx, `SELECT
 (SELECT count(*)=2 AND count(*) FILTER(WHERE is_current)=1 FROM v2_identity.login_aliases WHERE tenant_id=$1 AND user_id=$2)
 AND (SELECT count(*)=2 FROM v2_tenantadmin.profile_history WHERE tenant_id=$1 AND staff_id=$2 AND field='login')
 AND NOT has_table_privilege('v2_tenant_admin','v2_identity.login_aliases','INSERT,UPDATE,DELETE')
 AND NOT has_function_privilege('v2_identity','v2_identity.set_staff_login(uuid,uuid,bytea,text,text,bigint)','EXECUTE')`, tid, a.ID).Scan(&secure))
		if !secure {
			t.Fatal("login audit, reservations or privileges")
		}
		t.Log("SEC-1 login ID assignment, concurrent rename, historical reservation and stable UUID passed")
	}
	telecom := "/api/console/telecom/" + tid
	save := func(kind, name string, s map[string]string) telecomItem {
		var item telecomItem
		want(send(sys, tech, telecom+"/save", telecomItem{Kind: kind, Name: name, Settings: s}), 200, &item)
		item.Kind = kind
		return item
	}
	const realm = "phones.example.invalid"
	domain := save("domain", "QA", map[string]string{"domain": realm})
	plan := save("plan", "Local", map[string]string{"patterns": "2XXX"})
	extension := func(number string) telecomItem {
		return save("extension", "Desk "+number, map[string]string{"extension": number, "plan": plan.ID, "domain": domain.ID, "credential": "secret:qa-desk"})
	}
	desk := extension("2200")
	extension("2201")
	provider := save("provider", "QA", map[string]string{"host": "switch.example.invalid", "port": "5061", "transport": "TLS", "credential": ""})
	trunk := save("trunk", "QA", map[string]string{"domain": domain.ID, "provider": provider.ID, "username": "", "credential": ""})
	did := save("did", "QA", map[string]string{"trunk": trunk.ID, "number": "+12025550139"})
	rev := "0"
	assign := func(who string) {
		t.Helper()
		var edited struct{ Revision string }
		value := obj{"Extensions": []obj{{"UserID": who, "ExtensionID": desk.ID}}}
		want(send(team, admin, configure, obj{"Section": "people", "Revision": rev, "Value": value}), 200, &edited)
		rev = edited.Revision
	}
	assign(a.ID)
	roster := "/api/console/tenants/" + tid + "/stations"
	for _, c := range []*http.Cookie{auditor, tenants} {
		want(send(sys, c, roster, nil), 403, nil)
	}
	type page struct {
		Items      []stationTestRow
		Next, AsOf string
	}
	list := func(query string) page {
		t.Helper()
		r := send(sys, owner, roster+query, nil)
		var p page
		want(r, 200, &p)
		for _, forbidden := range []string{"qa-desk", "credential", "holder", "token", "contact", agent.Value, secret, strings.Repeat("a", 64)} {
			if bytes.Contains(r.data, []byte(forbidden)) {
				t.Fatal("station list exposed private data")
			}
		}
		if p.AsOf == "" {
			t.Fatal("missing station list time")
		}
		return p
	}
	find := func(key string) stationTestRow {
		t.Helper()
		p := list("?q=" + url.QueryEscape(key))
		if len(p.Items) != 1 {
			t.Fatalf("expected one station for %s, got %d", key, len(p.Items))
		}
		return p.Items[0]
	}
	verify := func(user, state string) {
		t.Helper()
		x := find("2200")
		if x.UserID != user || x.Realm != realm || x.Registration != state || x.ExtensionID != desk.ID || x.Extension != "2200" {
			t.Fatalf("unexpected assignment or registration for 2200, got %s", x.Registration)
		}
		if state != "unknown" && (x.ObservedAt == "" || x.RegistrationExpiresAt == "") {
			t.Fatal("missing evidence times")
		}
	}
	if p := list(""); len(p.Items) != 3 || p.Next != "" {
		t.Fatal("inventory omitted an unassigned extension or agent without an extension")
	}
	if x := find("Alex"); x.DisplayName != "Alex" || x.StationID != a.StationID || x.Email != "alex@example.invalid" {
		t.Fatal("wrong station owner")
	}
	verify(a.ID, "unknown")
	want(send(sys, tech, roster, nil), 200, nil)
	want(send(sys, owner, roster+"?registration=invalid", nil), 400, nil)
	queue, err := team.router.CreateQueue(ctx, tid, "Phone QA")
	check(err)
	binding, obs := id(), id()
	exec(`INSERT INTO v2_voice.bindings(tenant_id,generation,queue_id,enabled,media_enabled) VALUES($1,$2,$3,true,true)`, tid, binding, queue.ID)
	disable := func() {
		exec("UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp(),drained=true WHERE generation=$1 AND enabled", binding)
	}
	defer disable()
	pki := newBrowserLinkFixturePKI(t)
	server := startBrowserLinkFixturePrivate(t, pki, team.voiceIngressHandler(), team.verifyPrivateVoiceTLS, nil)
	sw := pki.client(t, pki.issue(voicewire.SwitchName, x509.ExtKeyUsageClientAuth))
	browser := pki.client(t, pki.issue(voicewire.BrowserName, x509.ExtKeyUsageClientAuth))
	post := func(c *http.Client, path string, in any) result {
		return request(c, server.URL, voicewire.ServerName, "", path, nil, in)
	}
	want(post(sw, voicewire.Path, voicewire.Event{Version: voicewire.Version, Binding: binding, Observation: obs, Kind: "open", At: time.Now().UTC()}), 200, nil)
	snapshot := func(rows ...voicewire.Registration) voicewire.Registrations {
		if rows == nil {
			rows = []voicewire.Registration{}
		}
		return voicewire.Registrations{Binding: binding, Observation: obs, At: time.Now().UTC(), Rows: rows}
	}
	report := func(s voicewire.Registrations, status int) {
		t.Helper()
		want(post(sw, voicewire.RegistrationsPath, s), status, nil)
	}
	reg := voicewire.Registration{Number: "2200", Realm: realm, Expires: time.Now().Unix() + 180}
	want(post(browser, voicewire.RegistrationsPath, snapshot(reg)), 403, nil)
	invalid := snapshot(reg)
	invalid.Observation = id()
	report(invalid, 409)
	invalid = snapshot(reg)
	invalid.At = invalid.At.Add(-time.Minute)
	report(invalid, 409)
	foreign := reg
	foreign.Realm = "elsewhere.example.invalid"
	report(snapshot(reg, foreign), 409)
	verify(a.ID, "unknown")
	first := snapshot(reg)
	report(first, 204)
	report(first, 409)
	// A first report can describe a previous owner's phone, even when
	// this is the first assignment known to this tenant.
	verify(a.ID, "unknown")
	report(snapshot(reg), 204)
	verify(a.ID, "unknown")
	report(snapshot(), 204)
	verify(a.ID, "unregistered")
	report(snapshot(reg), 204)
	verify(a.ID, "registered")
	if x := find("2201"); x.Registration != "unregistered" || x.UserID != "" {
		t.Fatal("explicit absence for unassigned extension missing")
	}
	if len(list("?registration=registered").Items) != 1 {
		t.Fatal("registration filter")
	}
	assign(b.ID)
	verify(b.ID, "unknown")
	report(first, 409)
	report(snapshot(reg), 204)
	verify(b.ID, "unknown")
	report(snapshot(), 204)
	verify(b.ID, "unregistered")
	report(snapshot(reg), 204)
	verify(b.ID, "registered")
	assign(a.ID)
	report(snapshot(reg), 204)
	verify(a.ID, "unknown")
	report(snapshot(), 204)
	report(snapshot(reg), 204)
	verify(a.ID, "registered")

	const phone = "/api/agent/phone/lease"
	action := func(who *http.Cookie, tab, op, gen string) result {
		return send(team, who, phone, identity.PhoneRequest{TenantID: tid, UserID: a.ID, Action: op, Holder: tab, Generation: gen})
	}
	left, right := strings.Repeat("a", 64), strings.Repeat("b", 64)
	want(action(signIn("bea@example.invalid"), left, "acquire", ""), 401, nil)
	want(send(team, agent, phone, identity.PhoneRequest{TenantID: id(), UserID: a.ID, Action: "acquire", Holder: left}), 401, nil)
	want(action(agent, "bad", "acquire", ""), 400, nil)
	type attempt struct {
		holder string
		r      result
	}
	race := make(chan attempt, 2)
	for _, tab := range []string{left, right} {
		go func() { race <- attempt{tab, action(agent, tab, "acquire", "")} }()
	}
	won, lost := <-race, <-race
	if won.r.code != 200 {
		won, lost = lost, won
	}
	var lease identity.PhoneStatus
	want(won.r, 200, &lease)
	want(lost.r, 409, nil)
	old := lease.Generation
	if lease.State != "mine" || !uuidPattern.MatchString(old) || !lease.CanRelease || lease.ExpiresAt == nil {
		t.Fatal("no exclusive lease")
	}
	want(action(agent, lost.holder, "renew", old), 409, nil)
	want(action(agent, lost.holder, "status", ""), 200, &lease)
	if lease.State != "busy" || lease.Generation != old {
		t.Fatal("takeover not offered")
	}
	want(action(agent, lost.holder, "takeover", id()), 409, nil)
	want(action(agent, lost.holder, "takeover", old), 200, &lease)
	gen := lease.Generation
	if gen == old || lease.State != "mine" {
		t.Fatal("takeover retained old generation")
	}
	want(action(agent, won.holder, "renew", old), 409, nil)
	want(action(agent, lost.holder, "renew", gen), 200, nil)
	releasePath := roster + "/" + a.StationID + "/release"
	release := func(c *http.Cookie, g, reason string) result {
		return send(sys, c, releasePath, obj{"generation": g, "reason": reason})
	}
	want(release(owner, old, "stuck"), 409, nil)
	want(release(owner, gen, "other"), 400, nil)
	want(release(auditor, gen, "security"), 403, nil)
	other, err := identity.New(op).CreateTenant(ctx, identity.TenantInput{Slug: "phone-foreign", Name: "Elsewhere", Email: "owner@example.invalid", DisplayName: "Owner", Password: secret}, []byte(rand.Text()))
	check(err)
	var empty page
	want(send(sys, owner, strings.Replace(roster, tid, other.ID, 1), nil), 200, &empty)
	if len(empty.Items) != 0 {
		t.Fatal("foreign tenant inventory leak")
	}
	want(send(sys, owner, strings.Replace(releasePath, tid, other.ID, 1), obj{"generation": gen, "reason": "stuck"}), 409, nil)
	canRelease := func(ok bool) {
		t.Helper()
		if x := find(a.StationID); x.LeaseGeneration != gen || x.LeaseExpiresAt == "" || x.CanRelease != ok {
			t.Fatal("wrong operator recovery state")
		}
	}
	canRelease(true)
	blocked := func() {
		t.Helper()
		canRelease(false)
		want(release(owner, gen, "stuck"), 409, nil)
		want(action(agent, lost.holder, "release", gen), 409, nil)
		want(action(agent, won.holder, "takeover", gen), 409, nil)
		want(action(agent, lost.holder, "renew", gen), 200, nil)
	}
	exec(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,assigned_agent_id)
  VALUES($1,$2,'station-qa','Calls','active',$3)`, tid, queue.ID, a.ID)
	blocked()
	exec("UPDATE v2_routing.interactions SET state='completed' WHERE tenant_id=$1", tid)
	canRelease(true)
	exec(`INSERT INTO v2_identity.manual_calls(tenant_id,user_id,operation_id,station_id,lease_id,route_id,policy_revision,request_mac)
  VALUES($1,$2,gen_random_uuid(),$3,gen_random_uuid(),gen_random_uuid(),1,sha256('x'::bytea))`, tid, a.ID, a.StationID)
	blocked()
	exec("UPDATE v2_identity.manual_calls SET state='submitted',setup_leg=gen_random_uuid(),settled_at=clock_timestamp() WHERE tenant_id=$1", tid)
	blocked()
	exec("UPDATE v2_identity.manual_calls SET state='rejected',setup_leg=NULL,settled_at=clock_timestamp() WHERE tenant_id=$1", tid)
	canRelease(true)

	// Revoke access after HTTP authentication while the request is waiting
	// on the very same tenant lock used by routing, handoff and takeover.
	tx, err := db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	var pid int
	check(tx.QueryRowContext(ctx, "SELECT pg_backend_pid() FROM pg_advisory_xact_lock(hashtextextended($1,963634))", tid).Scan(&pid))
	done := make(chan result, 1)
	go func() { done <- release(tech, gen, "security") }()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for {
		var waiting bool
		check(db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting))
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("release did not serialize with routing")
		}
		time.Sleep(5 * time.Millisecond)
	}
	exec("UPDATE v2_identity.system_accounts SET enabled=false,revision=revision+1 WHERE username='phone-qa-telephony'")
	check(tx.Commit())
	want(<-done, 403, nil)
	canRelease(true)
	report(snapshot(reg), 204)
	want(release(owner, gen, "stuck"), 204, nil)
	want(release(owner, gen, "stuck"), 409, nil)
	want(action(agent, lost.holder, "renew", gen), 409, nil)
	verify(a.ID, "registered")
	if x := find(a.StationID); x.CanRelease || x.LeaseGeneration != "" {
		t.Fatal("released lease still present")
	}
	var count int
	var audited bool
	check(db.QueryRowContext(ctx, `SELECT count(*),bool_and(actor='phone-qa-owner' AND action='station.release.stuck' AND target=$2)
 FROM v2_identity.console_audit WHERE tenant_id=$1 AND action LIKE 'station.release.%'`, tid, a.StationID).Scan(&count, &audited))
	if count != 1 || !audited {
		t.Fatal("missing, duplicate or incorrect operator release audit")
	}
	want(action(agent, left, "acquire", ""), 200, &lease)
	exec("UPDATE v2_identity.phone_leases SET expires_at=clock_timestamp() WHERE tenant_id=$1", tid)
	want(action(agent, left, "renew", lease.Generation), 409, nil)
	want(action(agent, right, "acquire", ""), 200, &lease)
	want(action(agent, right, "release", lease.Generation), 200, nil)
	want(action(agent, left, "acquire", ""), 200, &lease)
	want(send(team, agent, "/api/logout", obj{}), 200, nil)
	if find(a.StationID).LeaseGeneration != "" {
		t.Fatal("logout retained phone control")
	}
	// Backdate a complete sample in this disposable database to simulate a
	// stopped observer. Both presence and absence must become unknown.
	exec("UPDATE v2_voice.observations SET opened_at=opened_at-interval '1 minute' WHERE tenant_id=$1", tid)
	exec("UPDATE v2_voice.registration_reports SET changed_at=changed_at-interval '1 minute',seen=seen-interval '16 seconds' WHERE tenant_id=$1", tid)
	verify(a.ID, "unknown")
	if find("2201").Registration != "unknown" {
		t.Fatal("stale absence")
	}
	report(snapshot(reg), 204)
	verify(a.ID, "registered")
	short := reg
	short.Expires = time.Now().Unix() + 2
	report(snapshot(short), 204)
	verify(a.ID, "registered")
	time.Sleep(time.Until(time.Unix(short.Expires, 0)) + 20*time.Millisecond)
	verify(a.ID, "unknown")
	if find("2201").Registration != "unregistered" {
		t.Fatal("one contact expiry invalidated explicit absence")
	}
	report(snapshot(reg), 204)
	disable()
	verify(a.ID, "unknown")
	report(snapshot(reg), 409)
	// Both halves of a number's calendar pin the destination revision.
	// Only the optional People link may be pruned by extension deletion.
	route := func(side string) {
		t.Helper()
		routes := []obj{}
		if side != "" {
			routes = append(routes, obj{"ResourceID": did.ID, "Revision": did.Revision, side: obj{"Kind": "extension", "ID": desk.ID, "Revision": desk.Revision}})
		}
		var edited struct{ Revision string }
		want(send(team, admin, configure, obj{"Section": "routing", "Revision": rev, "Value": obj{"Routes": routes, "Zone": "UTC"}}), 200, &edited)
		rev = edited.Revision
	}
	for _, side := range []string{"Open", "Closed"} {
		route(side)
		var catalog struct {
			Items []struct {
				ID           string
				RouteBlocked bool
			}
		}
		want(send(sys, owner, telecom, nil), 200, &catalog)
		var blockedIDs []string
		for _, item := range catalog.Items {
			if item.RouteBlocked {
				blockedIDs = append(blockedIDs, item.ID)
			}
		}
		if len(blockedIDs) != 2 || !slices.Contains(blockedIDs, did.ID) || !slices.Contains(blockedIDs, desk.ID) {
			t.Fatal("operator missing inbound route prerequisite")
		}
		want(send(sys, owner, telecom+"/delete", desk), 409, nil)
		want(send(sys, owner, telecom+"/delete", did), 409, nil)
		renumber := desk
		renumber.Name = "Renumber"
		renumber.Settings = map[string]string{"extension": "2299", "plan": plan.ID, "domain": domain.ID, "credential": "secret:qa-desk"}
		want(send(sys, owner, telecom+"/save", renumber), 409, nil)
		if _, err := op.ExecContext(ctx, "DELETE FROM v2_identity.console_telecom WHERE tenant_id=$1 AND id=$2", tid, desk.ID); err == nil {
			t.Fatal("direct delete invalidated routing")
		}
		if _, err := op.ExecContext(ctx, "UPDATE v2_identity.console_telecom SET revision=revision+1 WHERE tenant_id=$1 AND id=$2", tid, desk.ID); err == nil {
			t.Fatal("direct revision change invalidated routing")
		}
		verify(a.ID, "unknown")
	}
	route("")
	want(send(sys, owner, telecom+"/delete", desk), 200, nil)
	var config struct {
		Revision string
		Config   struct{ People struct{ Extensions []any } }
	}
	want(send(team, admin, configure, nil), 200, &config)
	if len(config.Config.People.Extensions) != 0 || config.Revision == rev || find(a.StationID).ExtensionID != "" {
		t.Fatal("deleting a desk did not clear the optional assignment")
	}
	exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 SELECT $1,gen_random_uuid(),'page'||n||'@example.invalid','Page '||n,'agent',sha256('a'::bytea),sha256('b'::bytea)
 FROM generate_series(1,51) n`, tid)
	p := list("?q=page")
	if len(p.Items) != 50 || p.Next == "" {
		t.Fatal("first page")
	}
	more := list("?q=page&after=" + p.Next)
	if len(more.Items) != 1 || more.Next != "" {
		t.Fatal("last page")
	}
	for _, prior := range p.Items {
		if prior.StationID == more.Items[0].StationID {
			t.Fatal("repeated station")
		}
	}
	want(send(sys, owner, roster+"?after="+p.Next, nil), 400, nil)
}
