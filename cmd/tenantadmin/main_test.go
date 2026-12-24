package main

import (
	"encoding/json"
	"slices"
	"testing"

	"projectpoutinev2/internal/wirejson"
)

func TestGroupOrder(t *testing.T) {
	c := directoryFixture()
	var cfg Config
	save := func(section, input string, allowed bool) {
		t.Helper()
		before, _ := json.Marshal(cfg)
		err := applyChange(c, &cfg, "owner", change{Section: section, Value: json.RawMessage(input)})
		after, _ := json.Marshal(cfg)
		if (err == nil) != allowed || (!allowed && string(before) != string(after)) {
			t.Fatalf("unexpected transition %s: %v", input, err)
		}
	}
	const partial = `{"Groups":[{"Name":"One","Members":["editor"],"Permissions":["skills"]}]}`
	check := func(id string, want ...string) {
		t.Helper()
		if got := permissions(cfg, id, "owner"); !slices.Equal(got, want) {
			t.Fatalf("%s has %v want %v", id, got, want)
		}
	}
	const none = `{"Groups":[]}`
	save("groups", partial, true)
	check("editor", "people", "skills", "routing")
	c.Users = append(c.Users, User{ID: "new", Role: "admin"})
	check("new")
	for _, input := range []string{`{}`, `{"Groups":null}`, `{"Groups":[],"Accounts":{}}`} {
		save("groups", input, false)
	}
	for _, input := range []string{
		`{"UserID":"editor"}`, `{"UserID":"editor","Permissions":null}`,
		`{"UserID":"owner","Permissions":[]}`, `{"UserID":"other","Permissions":["people"]}`,
		`{"UserID":"a","Permissions":["people"]}`, `{"UserID":"editor","Permissions":["accounts"]}`,
		`{"UserID":"editor","Permissions":["groups"]}`, `{"UserID":"editor","Permissions":["people","people"]}`,
	} {
		save("accounts", input, false)
	}
	save("accounts", `{"UserID":"editor","Permissions":["routing"]}`, true)
	check("editor", "skills", "routing")
	save("groups", none, true)
	check("editor", "routing")
	save("accounts", `{"UserID":"editor","Permissions":[]}`, true)
	check("editor")
	// A legacy group-only tenant never had direct access. A stale extension
	// in a different section must not prevent revocation.
	cfg = Config{People: People{Groups: []PermissionGroup{{"One", []string{"editor"}, []string{"skills"}}}, Extensions: []ExtensionLink{{"missing", "gone"}}}}
	save("groups", none, true)
	if cfg.Accounts == nil {
		t.Fatal("lost explicit empty policy")
	}
	check("editor")
}

func TestSetupPayloads(t *testing.T) {
	var cfg Config
	c := Catalog{Users: []User{{ID: "a", Role: "admin"}}, Resources: []Resource{{Kind: "extension", ID: "ext"}}}
	for _, input := range []string{
		`{"Revision":"0","Section":"people","Value":{"Extensions":[{"UserID":"a","ExtensionID":"ext"}],"Groups":null,"Skills":null}}`,
		`{"Revision":"1","Section":"groups","Value":{"Groups":[{"Name":"Editors","Members":["a"],"Permissions":["routing"]}]}}`,
		`{"Revision":"2","Section":"routing","Value":{"Zone":"America/Toronto","Weekly":[{"Day":2,"Start":"10:00","End":"17:00"}],"Holidays":[],"Routes":[]}}`,
	} {
		var in change
		if !wirejson.Decode([]byte(input), &in) {
			t.Fatal("invalid request schema")
		}
		if err := applyChange(c, &cfg, "a", in); err != nil {
			t.Fatal(err)
		}
	}
	if len(cfg.People.Extensions) != 1 || len(cfg.People.Groups) != 1 || len(cfg.Routing.Weekly) != 1 {
		t.Fatal("lost unrelated settings")
	}
	for _, input := range []string{
		`{"Revision":"2","Section":"routing","Value":{"Zone":"UTC","Zone":"America/Toronto"}}`,
		`{"Revision":"2","Section":"routing","TenantID":"another","Value":{}}`,
		`{"Revision":"2","section":"routing","Value":{}}`,
	} {
		var in change
		if wirejson.Decode([]byte(input), &in) {
			t.Fatal("accepted ambiguous or out-of-scope fields")
		}
	}
}
