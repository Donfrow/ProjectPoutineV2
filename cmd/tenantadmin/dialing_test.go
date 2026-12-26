package main

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"projectpoutinev2/internal/dialplan"
)

func TestDPL2RetireGrants(t *testing.T) {
	cfg, c := Config{}, directoryFixture()
	save := func(section, raw string) {
		t.Helper()
		if err := applyChange(c, &cfg, "owner", change{Section: section, Value: json.RawMessage(raw)}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(id, digits string, want bool) {
		t.Helper()
		raw, _ := json.Marshal(cfg.Dialing)
		if got, err := dialplan.Allowed(raw, id, digits); err != nil || got != want {
			t.Fatal(id, digits, got, err)
		}
	}
	const groups = `{"Groups":[{"Name":"One","Members":["editor"],"Permissions":["skills"]},{"Name":"Two","Members":[],"Permissions":[]}]}`
	save("groups", groups)
	save("dialing", `{"Plans":[
		{"Name":"Local","Users":["a"],"Patterns":["2XXX","2XXX"],"Tags":["HQ"]},
		{"Name":"East","Groups":["One"],"Patterns":["3XXX"]},
		{"Name":"West","Groups":["Two"],"Patterns":["4XXX"]}],
		"Memberships":[{"Name":"One","Members":["a","b"]},{"Name":"Two","Members":["a"]}]}`)
	if len(cfg.Dialing.Plans[0].Patterns) != 1 || !slices.Equal(cfg.Dialing.Plans[0].Tags, []string{"HQ"}) {
		t.Fatal("normalization")
	}
	if len(permissions(cfg, "a", "owner")) > 0 || slices.Contains(permissions(cfg, "editor", "owner"), "dialing") {
		t.Fatal("agent or delegated admin gained global settings access")
	}
	check("a", "3001", true)
	check("b", "3001", true)
	check("editor", "3001", false)
	if err := cfg.changeDialing(c, []byte(`{"Plans":[],"Memberships":[]}`)); !errors.Is(err, errAssignedPlan) {
		t.Fatal("assigned plan deleted", err)
	}
	save("groups", `{"Groups":[{"Name":"Two","Members":[],"Permissions":[]}]}`)
	save("groups", groups)
	check("a", "2001", true)
	check("a", "4001", true)
	check("a", "3001", false)
	check("b", "3001", false)
	c.Users = slices.DeleteFunc(c.Users, func(u User) bool { return u.ID == "a" })
	cfg.pruneDialing(c)
	check("a", "2001", false)
	check("a", "4001", false)
	save("dialing", `{"Plans":[{"Name":"West","Groups":[],"Patterns":["4XXX"]}],"Memberships":[]}`)
	save("dialing", `{"Plans":[],"Memberships":[]}`)
}

func TestDPL2RejectUnverifiedAssignments(t *testing.T) {
	cfg := Config{People: People{Groups: []PermissionGroup{{Name: "One"}}}}
	c := directoryFixture()
	for _, raw := range []string{
		`{}`, `{"Plans":null,"Memberships":[]}`, `{"Plans":[],"Memberships":null}`,
		`{"Plans":[{"Name":"A","Patterns":["2"]},{"Name":"a","Patterns":["3"]}],"Memberships":[]}`,
		`{"Plans":[{"Name":"A","Patterns":["2"],"Groups":["Missing"]}],"Memberships":[]}`,
		`{"Plans":[{"Name":"A","Patterns":["2"],"Users":["other"]}],"Memberships":[]}`,
		`{"Plans":[{"Name":"A","Patterns":["2"],"Users":["a","a"]}],"Memberships":[]}`,
		`{"Plans":[{"Name":"A","Patterns":["2"],"Users":["editor"]}],"Memberships":[]}`,
		`{"Plans":[{"Name":"A","Patterns":["2"],"Tags":["x","X"]}],"Memberships":[]}`,
		`{"Plans":[],"Memberships":[{"Name":"One","Members":["outsider"]}]}`,
		`{"Plans":[],"Memberships":[{"Name":"Missing","Members":["a"]}]}`,
		`{"Plans":[],"Memberships":[{"Name":"One","Members":["editor"]}]}`,
		`{"Plans":[],"Memberships":[{"Name":"One"},{"Name":"One"}]}`,
		`{"Plans":[],"Memberships":[],"Accounts":{}}`,
	} {
		if err := cfg.changeDialing(c, []byte(raw)); err == nil {
			t.Fatal("accepted", raw)
		}
	}
	if editablePermissions([]string{"dialing"}) {
		t.Fatal("global dialing permission is delegable")
	}
}
