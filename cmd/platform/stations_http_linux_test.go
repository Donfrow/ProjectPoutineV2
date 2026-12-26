//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

// Only the disposable --telephony fixture provides this binary, socket and database.
func stationSetupClient(t *testing.T) *http.Client {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "setup.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f, err := ln.File()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command("/tmp/tenantadmin", "-test.run=^TestStationSetupServer$", "-test.timeout=30s")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{"V2_VOICE_TEST_DSN=" + os.Getenv("V2_VOICE_TEST_DSN"), "V2_SETUP_FD=3"}
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pipe.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

// DPL-1..4. Configure a tenant using the normal signed-in routes, then
// attempt direct requests with the same agent session before and after
// revocation. Every service connects under its own non-superuser role.
func TestStationPolicyHTTP(t *testing.T) {
	operator := telephonyDB(t, "v2_operator")
	setup := stationSetupClient(t)
	secret := rand.Text()
	tenant, err := identity.New(operator).CreateTenant(t.Context(), identity.TenantInput{
		Slug: "station-policy", Name: "Stations", DisplayName: "Owner", Email: "owner@example.invalid", Password: secret,
	}, []byte(rand.Text()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = operator.Exec("INSERT INTO v2_identity.console_tenants(tenant_id,channels,quality,limits) VALUES ($1,'[\"Voice\"]',false,'{\"capacity.station\":2}')", tenant.ID); err != nil {
		t.Fatal(err)
	}
	const host = "localhost:28446"
	const origin = "https://" + host
	app := application{identity: identity.New(telephonyDB(t, "v2_identity")), router: routing.New(telephonyDB(t, "v2_routing")), lifecycleEnabled: true, host: host, origin: origin, hashSlots: make(chan struct{}, 2)}
	platform := httptest.NewTLSServer(app.routes())
	defer platform.Close()
	type obj = map[string]any
	const configure = "/api/admin/setup"
	call := func(cookie *http.Cookie, path string, body any, status int, out any) *http.Cookie {
		t.Helper()
		client, base := platform.Client(), platform.URL
		if path == configure {
			client, base = setup, "http://"+host
		}
		var buf bytes.Buffer
		method := "GET"
		if body != nil {
			method = "POST"
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req, err := http.NewRequestWithContext(t.Context(), method, base+path, &buf)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			var detail struct{ Error string }
			json.NewDecoder(resp.Body).Decode(&detail)
			t.Fatalf("%s %s got %d, want %d (%s)", method, path, resp.StatusCode, status, detail.Error)
		}
		if out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range resp.Cookies() {
			if c.Name == sessionCookie && c.Secure && c.HttpOnly {
				return c
			}
		}
		return nil
	}
	login := func(email string) *http.Cookie {
		t.Helper()
		c := call(nil, "/api/login", obj{"tenant": tenant.Slug, "email": email, "password": secret}, 200, nil)
		if c == nil {
			t.Fatal("no signed-in session")
		}
		return c
	}
	owner := login("owner@example.invalid")
	type agent struct{ ID, StationID string }
	create := func(email string, status int) agent {
		t.Helper()
		var a agent
		call(owner, "/api/admin/agents", obj{"email": email, "displayName": "Agent", "password": secret}, status, &a)
		if status == 201 && (a.ID == "" || a.StationID == "" || a.ID == a.StationID) {
			t.Fatal("agent station missing")
		}
		return a
	}
	a := create("first@example.invalid", 201)
	b := create("second@example.invalid", 201)
	create("next@example.invalid", 409)
	if a.StationID == b.StationID {
		t.Fatal("station reused")
	}
	first, second := login("first@example.invalid"), login("second@example.invalid")
	check := func(cookie *http.Cookie, digits, user string, want bool) {
		t.Helper()
		body := obj{"digits": digits}
		path := "/api/agent/dial/check"
		if user != "" {
			body["userId"] = user
			path = "/api/admin/dial/check"
		}
		var result struct{ Allowed *bool }
		call(cookie, path, body, 200, &result)
		if result.Allowed == nil || *result.Allowed != want {
			t.Fatal("wrong dial decision")
		}
	}
	check(first, "2010", "", false)
	type snapshot struct {
		Revision, ActivationRevision string
		Config                       struct {
			People struct {
				Extensions []struct{ UserID string }
				Skills     []struct{ Members, Queues []string }
			}
		}
	}
	edit := func(revision, section string, value any, status int) snapshot {
		t.Helper()
		var s snapshot
		call(owner, configure, obj{"Section": section, "Revision": revision, "Value": value}, status, &s)
		return s
	}
	groups := obj{"Groups": []obj{{"Name": "Sales", "Members": []string{}, "Permissions": []string{}}}}
	db := telephonyDB(t, "postgres")
	queue, err := app.router.CreateQueue(t.Context(), tenant.ID, "Sales")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.router.AddMember(t.Context(), tenant.ID, queue.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	extension := stationServiceFixtureUUID(t)
	if _, err := operator.Exec(`INSERT INTO v2_identity.console_telecom(tenant_id,id,kind,name,settings)
	 VALUES($1,$2,'extension','Desk','{"extension":"2200"}')`, tenant.ID, extension); err != nil {
		t.Fatal(err)
	}
	assign := func(user string) obj { return obj{"Extensions": []obj{{"UserID": user, "ExtensionID": extension}}} }
	linked := edit("0", "people", assign(a.ID), 200)
	skilled := edit(linked.Revision, "skills", obj{"Skills": []obj{{"Name": "Calls", "Members": []string{a.ID, b.ID}, "Queues": []string{queue.ID}}}}, 200)
	start := edit(skilled.Revision, "groups", groups, 200)
	policy := obj{"Plans": []obj{{"Name": "Local", "Tags": []string{"Desk"}, "Patterns": []string{"2XXX", "2XXX"}, "Users": []string{a.ID}, "Groups": []string{"Sales"}}},
		"Memberships": []obj{{"Name": "Sales", "Members": []string{b.ID}}}}
	active := edit(start.Revision, "dialing", policy, 200)
	if active.ActivationRevision != start.ActivationRevision || active.Revision == start.Revision {
		t.Fatal("changed routing generation or missed policy edit")
	}
	empty := obj{"Plans": []obj{}, "Memberships": []obj{}}
	edit(start.Revision, "dialing", empty, 409)
	edit(active.Revision, "dialing", empty, 409)
	check(first, "2010", "", true)
	check(second, "2010", "", true)
	check(owner, "2010", b.ID, true)
	check(first, "+12010", "", false)
	call(first, configure, nil, 403, nil)
	call(first, "/api/agent/dial/check", obj{"userId": b.ID, "digits": "2010"}, 400, nil)
	manual := obj{"operationId": stationServiceFixtureUUID(t), "countryCode": "1", "digits": "2010"}
	call(second, "/api/agent/dial/manual", manual, 503, nil)
	revoked := edit(active.Revision, "groups", obj{"Groups": []obj{}}, 200)
	restored := edit(revoked.Revision, "groups", groups, 200)
	check(first, "2010", "", true)
	check(second, "2010", "", false)
	call(second, "/api/agent/dial/manual", manual, 403, nil)
	// A second admin can sign in, but has no account deletion permission.
	if _, err := db.Exec(`INSERT INTO v2_identity.users(tenant_id,email,display_name,role,salt,password_hash)
	 SELECT tenant_id,'delegate@example.invalid','Delegate','admin',salt,password_hash FROM v2_identity.users
	 WHERE tenant_id=$1 AND email='owner@example.invalid'`, tenant.ID); err != nil {
		t.Fatal(err)
	}
	delegate := login("delegate@example.invalid")
	var dir identity.AgentDirectory
	call(delegate, "/api/admin?agentIds="+a.ID, nil, 200, &dir)
	if dir.LifecycleEnabled || len(dir.Agents) != 1 || dir.Agents[0].Removable {
		t.Fatal("delegated removal offered")
	}
	retire := "/api/admin/workspaces/" + a.ID + "/remove"
	call(delegate, retire, obj{"workspace": "agent"}, 409, nil)
	call(owner, retire, obj{"workspace": "agent"}, 204, nil)
	call(first, "/api/agent/dial/check", obj{"digits": "2010"}, 401, nil)
	var after snapshot
	call(owner, configure, nil, 200, &after)
	if after.Revision == restored.Revision || after.ActivationRevision != start.ActivationRevision {
		t.Fatal("grant cleanup not atomic with retirement")
	}
	people := after.Config.People
	if len(people.Extensions) != 0 || len(people.Skills) != 1 || len(people.Skills[0].Members) != 1 ||
		people.Skills[0].Members[0] != b.ID || len(people.Skills[0].Queues) != 1 || people.Skills[0].Queues[0] != queue.ID {
		t.Fatal("retirement damaged skill requirements or left stale assignments")
	}
	var members int
	if err := db.QueryRow("SELECT count(*) FROM v2_routing.queue_members WHERE tenant_id=$1 AND agent_id=$2", tenant.ID, a.ID).Scan(&members); err != nil || members != 0 {
		t.Fatal("retired queue membership", err)
	}
	unassigned := edit(after.Revision, "dialing", empty, 200)
	edit(unassigned.Revision, "people", assign(b.ID), 200)
	next := create("next@example.invalid", 201)
	if next.StationID == a.StationID {
		t.Fatal("reassigned the old station")
	}
	check(login("next@example.invalid"), "2010", "", false)
	t.Log("verified station quota, direct and group grants, check-only policy, revocation, retirement and replacement")
}
