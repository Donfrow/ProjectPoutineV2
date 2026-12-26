//go:build callbackstationqa

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/workflow"
	"projectpoutinev2/internal/workflowauthor"
)

// VAR-1/3 and VKD-4. The same setup API, workflow store, login and
// restricted roles as the installed tenant. No live tenant is used.
func TestTenantVariablesHTTP(t *testing.T) {
	ctx := t.Context()
	op := identity.New(telephonyDB(t, "v2_operator"))
	identities := identity.New(telephonyDB(t, "v2_identity"))
	author := workflowauthor.New(telephonyDB(t, "v2_workflow"))
	client := stationSetupClient(t)
	secret := rand.Text()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	tenant, err := op.CreateTenant(ctx, identity.TenantInput{Slug: "variables-qa", Name: "Variables", Email: "owner@example.invalid", DisplayName: "Owner", Password: secret}, []byte(rand.Text()))
	check(err)
	who, token, err := identities.Login(ctx, tenant.Slug, "owner@example.invalid", secret)
	check(err)
	type object = map[string]any
	type state struct {
		Revision, ActivationRevision, Source string
		VariableKinds, SettingCatalog        []json.RawMessage
		Config                               struct {
			Variables []struct{ ID, Name, Kind string }
			Defaults  map[string]any
		}
		VariableUses map[string][]struct{ Step, Name string }
		Value        any
		Trace        []workflow.Visit
		Status       string
		Error        string
	}
	request := func(cookie, rev, section string, value object) (int, state, error) {
		method := "GET"
		var body bytes.Buffer
		if section != "" {
			method = "POST"
			if err := json.NewEncoder(&body).Encode(object{"Section": section, "Revision": rev, "Value": value}); err != nil {
				return 0, state{}, err
			}
		}
		r, err := http.NewRequestWithContext(ctx, method, "http://localhost:28446/api/admin/setup", &body)
		if err != nil {
			return 0, state{}, err
		}
		r.Header.Set("Origin", "https://localhost:28446")
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "__Host-poutinev2", Value: cookie})
		resp, err := client.Do(r)
		if err != nil {
			return 0, state{}, err
		}
		defer resp.Body.Close()
		var result state
		err = json.NewDecoder(resp.Body).Decode(&result)
		return resp.StatusCode, result, err
	}
	rev := "0"
	call := func(section string, value object, want int) state {
		t.Helper()
		code, result, err := request(token, rev, section, value)
		check(err)
		if code != want {
			t.Fatalf("%s: want %d got %d %s", section, want, code, result.Error)
		}
		if result.Revision != "" && code == 200 && section != "variablePreview" {
			rev = result.Revision
		}
		return result
	}
	start := call("", nil, 200)
	if len(start.VariableKinds) != 18 || len(start.SettingCatalog) != 14 {
		t.Fatalf("incomplete catalogues %d/%d", len(start.VariableKinds), len(start.SettingCatalog))
	}
	create := func(name, kind string, v any) object {
		def := object{"Name": name, "Kind": kind}
		if v != nil {
			def["Default"] = v
		}
		return object{"Action": "create", "Variable": def}
	}
	call("variables", create("system_default_time_zone", "string", "x"), 400)
	call("variables", create("when", "queue_ref", "not-a-queue"), 400)
	call("variables", create("tries", "int", true), 400)
	first := call("variables", create("tries", "int", 5), 200)
	if len(first.Config.Variables) != 1 || len(first.Config.Variables[0].ID) != 36 {
		t.Fatal("missing UUID")
	}
	id := first.Config.Variables[0].ID
	code, _, err := request(token, "0", "variables", create("extra", "bool", false))
	check(err)
	if code != 409 {
		t.Fatal("stale definition accepted")
	}
	graph := workflow.Graph{Channel: "digital", Role: "standard", Nodes: []workflow.Node{
		{ID: "begin", Kind: "start", Exits: map[string]string{"next": "gate"}},
		{ID: "gate", Kind: "condition", Config: json.RawMessage(`{"branches":[{"exit":"branch:high","expression":"tries > 3"}]}`), Exits: map[string]string{"branch:high": "yes", "otherwise": "no"}},
		{ID: "yes", Kind: "disconnect"}, {ID: "no", Kind: "disconnect"},
	}}
	saved, err := author.Create(ctx, tenant.ID, who.UserID, "Escalation", graph)
	check(err)
	current := call("", nil, 200)
	if uses := current.VariableUses["tries"]; len(uses) != 1 || uses[0].Step != "gate" {
		t.Fatal("missing real draft use")
	}
	for i, vars := range []object{{}, {"tries": 0}} {
		result := call("variablePreview", object{"WorkflowID": saved.ID, "Variables": vars}, 200)
		if result.Status != "completed" || len(result.Trace) != 3 || result.Trace[2].NodeID != []string{"yes", "no"}[i] {
			t.Fatalf("wrong preview %+v %s", result.Trace, result.Status)
		}
	}
	call("variablePreview", object{"WorkflowID": saved.ID, "Variables": object{"tries": false}}, 400)
	change := object{"Action": "update", "Variable": object{"ID": id, "Name": "tries", "Kind": "bool", "Default": false}}
	call("variables", change, 409)
	call("variables", object{"Action": "delete", "ID": id}, 409)
	graph.Nodes[1].Config = json.RawMessage(`{"branches":[{"exit":"branch:high","variable":"tries"}]}`)
	_, err = author.Save(ctx, tenant.ID, who.UserID, saved.ID, 1, graph)
	var invalid *workflowauthor.InvalidGraph
	if !errors.As(err, &invalid) {
		t.Fatalf("wrong type from Workflow save accepted: %v", err)
	}
	graph.Nodes[1].Config = json.RawMessage(`{"branches":[{"exit":"branch:high","literal":true}]}`)
	_, err = author.Save(ctx, tenant.ID, who.UserID, saved.ID, 1, graph)
	check(err)
	// Conflicting saves must serialize in either order.
	graph.Nodes[1].Config = json.RawMessage(`{"branches":[{"exit":"branch:high","expression":"tries > 3"}]}`)
	var wg sync.WaitGroup
	var writeErr, postErr error
	var postCode int
	wg.Go(func() { _, writeErr = author.Save(ctx, tenant.ID, who.UserID, saved.ID, 2, graph) })
	wg.Go(func() { postCode, _, postErr = request(token, rev, "variables", change) })
	wg.Wait()
	check(postErr)
	if !(writeErr == nil && postCode == 409 || errors.As(writeErr, &invalid) && postCode == 200) {
		t.Fatalf("bad edit race %d %v", postCode, writeErr)
	}
	call("", nil, 200)
	if writeErr == nil {
		graph.Nodes[1].Config = json.RawMessage(`{"branches":[{"exit":"branch:high","literal":true}]}`)
		_, err = author.Save(ctx, tenant.ID, who.UserID, saved.ID, 3, graph)
		check(err)
	}
	call("variables", object{"Action": "delete", "ID": id}, 200)
	call("defaults", object{"Key": "qcb_alert_position", "Value": 10001}, 400)
	call("defaults", object{"Key": "time_zone", "Value": "America/Toronto"}, 200)
	got := call("settingPreview", object{"Key": "time_zone"}, 200)
	if got.Source != "Tenant" || got.Value != "America/Toronto" {
		t.Fatalf("zone missing %v %s", got.Value, got.Source)
	}
	got = call("settingPreview", object{"Key": "time_zone", "Campaign": "UTC", "Workflow": "Asia/Tokyo"}, 200)
	if got.Source != "Workflow" || got.Value != "Asia/Tokyo" {
		t.Fatal("wrong override precedence")
	}
	call("defaults", object{"Key": "time_zone", "Reset": true}, 200)
	got = call("settingPreview", object{"Key": "time_zone"}, 200)
	if got.Source != "Built-in" || got.Value != "UTC" {
		t.Fatal("reset failed")
	}
	foreign, err := op.CreateTenant(ctx, identity.TenantInput{Slug: "variables-foreign", Name: "Elsewhere", Email: "owner@example.invalid", DisplayName: "Owner", Password: secret}, []byte(rand.Text()))
	check(err)
	_, other, err := identities.Login(ctx, foreign.Slug, "owner@example.invalid", secret)
	check(err)
	code, _, err = request(other, "0", "variablePreview", object{"WorkflowID": saved.ID, "Variables": object{}})
	check(err)
	if code == 200 {
		t.Fatal("foreign draft was readable")
	}
	root := telephonyDB(t, "postgres")
	tx, err := root.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,963634))", tenant.ID)
	check(err)
	var pid int
	check(tx.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	wg.Go(func() { postCode, _, postErr = request(token, "", "", nil) })
	for stop := time.Now().Add(3 * time.Second); ; {
		var blocked bool
		check(root.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", pid).Scan(&blocked))
		if blocked {
			break
		}
		if time.Now().After(stop) {
			t.Fatal("setup request did not wait for tenant fence")
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM v2_identity.sessions WHERE tenant_id=$1", tenant.ID)
	check(err)
	check(tx.Commit())
	wg.Wait()
	check(postErr)
	if postCode != 401 {
		t.Fatal("owner read survived revocation")
	}
	code, _, err = request(token, rev, "variables", create("after", "int", 0))
	check(err)
	if code != 401 {
		t.Fatal("logout did not fence edits")
	}
	n, err := strconv.Atoi(rev)
	check(err)
	if n < 4 {
		t.Fatal("missing edit fence")
	}
	for _, table := range []string{"v2_workflow.workflows", "v2_tenantadmin.setup"} {
		guard, err := root.BeginTx(ctx, nil)
		check(err)
		_, err = guard.ExecContext(ctx, "DROP POLICY variable_scope ON "+table)
		check(err)
		_, err = guard.ExecContext(ctx, "SELECT * FROM v2_workflow.variable_kinds_v1()")
		check(guard.Rollback())
		if err == nil {
			t.Fatal("accepted incomplete visibility")
		}
	}
	t.Log("O2 variable use, defaults, workflow race, preview, revision, logout and tenant isolation passed")
}
