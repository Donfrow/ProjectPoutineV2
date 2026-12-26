//go:build callbackstationqa

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/workflow"
	"projectpoutinev2/internal/workflowauthor"
)

// EXP-1..5, VKD-4, INV-3. Use the same disposable PostgreSQL installation
// as TestTenantVariablesHTTP, including real Tenant Admin and Workflow roles.
func TestDigitalFormulasHTTP(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	op := identity.New(telephonyDB(t, "v2_operator"))
	auth := identity.New(telephonyDB(t, "v2_identity"))
	setup := stationSetupClient(t)
	secret := rand.Text()
	newOwner := func(slug string) (string, string) {
		tenant, err := op.CreateTenant(ctx, identity.TenantInput{Slug: slug, Name: slug, DisplayName: "Owner", Email: "owner@example.invalid", Password: secret}, []byte(rand.Text()))
		check(err)
		_, cookie, err := auth.Login(ctx, slug, "owner@example.invalid", secret)
		check(err)
		return tenant.ID, cookie
	}
	tenant, owner := newOwner("formula-qa")
	_, foreign := newOwner("formula-other")
	const host = "localhost:28446"
	const settings = "/api/admin/setup"
	const flows = "/api/admin/workflows"
	type obj = map[string]any
	type response struct {
		Revision, Result, TypeProblem string
		Config                        struct{ Variables []struct{ ID, Name string } }
	}
	// Keep the run key stable while replacing the author service.
	key := make([]byte, 32)
	rand.Read(key)
	start := func() *httptest.Server {
		app := application{identity: auth, workflows: workflowauthor.New(telephonyDB(t, "v2_workflow")), host: host, origin: "https://" + host, runKey: key}
		server := httptest.NewTLSServer(app.routes())
		t.Cleanup(server.Close)
		return server
	}
	platform := start()
	post := func(cookie, path string, body obj) (int, []byte, error) {
		client, base := platform.Client(), platform.URL
		if path == settings {
			client, base = setup, "http://"+host
		}
		payload, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", base+path, bytes.NewReader(payload))
		if err != nil {
			return 0, nil, err
		}
		req.Host = host
		req.Header.Set("Origin", "https://"+host)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		var raw json.RawMessage
		err = json.NewDecoder(resp.Body).Decode(&raw)
		return resp.StatusCode, raw, err
	}
	send := func(cookie, path string, body obj, want int) []byte {
		t.Helper()
		code, raw, err := post(cookie, path, body)
		check(err)
		if code != want {
			t.Fatalf("%s status %d, want %d: %.300s", path, code, want, raw)
		}
		return raw
	}
	var rev = "0"
	edits := func(section string, v obj) obj { return obj{"Section": section, "Revision": rev, "Value": v} }
	model := func(section string, v obj, want int) response {
		t.Helper()
		var out response
		check(json.Unmarshal(send(owner, settings, edits(section, v), want), &out))
		if out.Revision != "" {
			rev = out.Revision
		}
		return out
	}
	create := func(name, kind string) obj {
		return obj{"Action": "create", "Variable": obj{"Name": name, "Kind": kind}}
	}
	first := model("variables", create("count", "int"), 200)
	countID := first.Config.Variables[0].ID
	trial := obj{"operation": "condition", "value": "count * 2 > 5", "variables": obj{"count": 3}}
	if got := model("expressionPreview", trial, 200); got.Result != "true" || got.Revision != "" {
		t.Fatal("expected effect-free trial")
	}
	wrong := obj{"operation": "condition", "value": "count == true"}
	if got := model("expressionPreview", wrong, 200); got.TypeProblem != "type" {
		t.Fatal("ignored declared type")
	}
	send(owner, settings, obj{"Section": "expressionPreview", "Revision": "0", "Value": trial}, 409)
	var isolated response
	check(json.Unmarshal(send(foreign, settings, obj{"Section": "expressionPreview", "Revision": "0", "Value": wrong}, 200), &isolated))
	if isolated.TypeProblem != "" || isolated.Result != "false" {
		t.Fatal("foreign trial inherited declarations")
	}
	// Provision a second, non-owner admin only in the isolated fixture.
	fixture := telephonyDB(t, "postgres")
	_, err := fixture.ExecContext(ctx, `INSERT INTO v2_identity.users(tenant_id,email,display_name,role,salt,password_hash)
 SELECT tenant_id,'other@example.invalid','Other','admin',salt,password_hash FROM v2_identity.users WHERE tenant_id=$1 AND email='owner@example.invalid'`, tenant)
	check(err)
	_, delegate, err := auth.Login(ctx, "formula-qa", "other@example.invalid", secret)
	check(err)
	send(delegate, settings, edits("expressionPreview", trial), 403)

	graph := workflow.Graph{Channel: "digital", Role: "standard", Nodes: []workflow.Node{
		{ID: "begin", Kind: "start", Exits: map[string]string{"next": "raise"}},
		{ID: "raise", Kind: "setVariable", Config: json.RawMessage(`{"operation":"expression","variable":"total","resultKind":"int","value":"count * 2"}`), Exits: map[string]string{"next": "test"}},
		{ID: "test", Kind: "condition", Config: json.RawMessage(`{"branches":[{"exit":"branch:match","formula":"total == 6 && isSet(tag)"}]}`), Exits: map[string]string{"branch:match": "yes", "otherwise": "no"}},
		{ID: "yes", Kind: "disconnect"}, {ID: "no", Kind: "disconnect"},
	}}
	vars := obj{"count": 3, "tag": "private-sample"}
	verify := func(data []byte) {
		t.Helper()
		var got struct {
			Status string
			Trace  []workflow.Visit
		}
		check(json.Unmarshal(data, &got))
		if got.Status != "completed" || len(got.Trace) != 4 || got.Trace[3].NodeID != "yes" || strings.Contains(string(data), "private-sample") {
			t.Fatal("unexpected decision or sample leak")
		}
	}
	verify(send(owner, flows+"/preview", obj{"graph": graph, "variables": vars}, 200))
	graph.Channel = "voice"
	send(owner, flows, obj{"name": "Unsupported", "graph": graph}, 422)
	graph.Channel = "digital"
	var draft workflowauthor.Detail
	check(json.Unmarshal(send(owner, flows, obj{"name": "Escalation", "graph": graph}, 201), &draft))
	base := flows + "/" + draft.ID
	publish := obj{"expectedActive": 0, "expectedHead": 1}
	send(foreign, base+"/publish", publish, 404)
	send(owner, base+"/publish", publish, 200)
	run := obj{"requestId": "c9186817-b7c9-45d0-a065-f0f61bc8351b", "expectedActive": 1, "variables": vars}
	firstRun := send(owner, base+"/runs", run, 201)
	verify(firstRun)
	// With no error exit, overflow must never look like a successful run.
	var failed workflowauthor.RunRecord
	check(json.Unmarshal(send(owner, base+"/runs", obj{"requestId": "c9186817-b7c9-45d0-a065-f0f61bc8351e", "expectedActive": 1,
		"variables": obj{"count": int64(1 << 62)}}, 201), &failed))
	if failed.Status != "evaluation_error" || len(failed.Trace) != 2 || failed.Trace[1].NodeID != "raise" {
		t.Fatal("unhandled assignment failure was lost", failed)
	}
	// The new declaration is valid for isSet, but prevents a text sample.
	model("variables", create("tag", "bool"), 200)
	platform.Close()
	platform = start()
	if replay := send(owner, base+"/runs", run, 201); !bytes.Equal(firstRun, replay) {
		t.Fatal("run replay changed")
	}
	run["variables"] = obj{"count": 3, "tag": true}
	send(owner, base+"/runs", run, 409)
	run["requestId"] = "c9186817-b7c9-45d0-a065-f0f61bc8351c"
	verify(send(owner, base+"/runs", run, 201))
	run["variables"] = vars
	run["requestId"] = "c9186817-b7c9-45d0-a065-f0f61bc8351d"
	send(owner, base+"/runs", run, 422)

	// Head no longer uses count. Active must still prevent breaking edits.
	simple := workflow.Graph{Channel: "digital", Role: "standard", Nodes: []workflow.Node{
		{ID: "begin", Kind: "start", Exits: map[string]string{"next": "done"}}, {ID: "done", Kind: "disconnect"},
	}}
	send(owner, base+"/save", obj{"expectedHead": 1, "graph": simple}, 200)
	del := obj{"Action": "delete", "ID": countID}
	model("variables", del, 409)
	model("variables", obj{"Action": "update", "Variable": obj{"Name": "count", "ID": countID, "Kind": "bool"}}, 409)
	send(owner, base+"/publish", obj{"expectedHead": 2, "expectedActive": 1}, 200)
	model("variables", del, 200)
	// Race an untyped operand becoming boolean with a numeric formula save.
	var wg sync.WaitGroup
	var a, b int
	var ea, eb error
	wg.Go(func() { a, _, ea = post(owner, base+"/save", obj{"expectedHead": 2, "graph": graph}) })
	wg.Go(func() { b, _, eb = post(owner, settings, edits("variables", create("count", "bool"))) })
	wg.Wait()
	check(ea)
	check(eb)
	if !(a == 200 && b == 409 || a == 422 && b == 200) {
		t.Fatalf("conflicting saves %d %d", a, b)
	}
}
