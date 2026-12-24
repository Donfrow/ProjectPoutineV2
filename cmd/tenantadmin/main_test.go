package main

import (
	"encoding/json"
	"projectpoutinev2/internal/wirejson"
	"testing"
)

func TestGroupOrder(t *testing.T) {
	c := directoryFixture()
	var cfg Config
	save := func(input string, allowed bool) {
		t.Helper()
		before, _ := json.Marshal(cfg)
		err := applyChange(c, &cfg, "owner", change{Section: "groups", Value: json.RawMessage(input)})
		after, _ := json.Marshal(cfg)
		if (err == nil) != allowed || (!allowed && string(before) != string(after)) {
			t.Fatalf("unexpected transition %s: %v", input, err)
		}
	}
	const partial = `{"Groups":[{"Name":"One","Members":["editor"],"Permissions":["skills"]}]}`
	const full = `{"Groups":[{"Name":"One","Members":["editor"],"Permissions":["skills"]},{"Name":"Two","Members":["editor"],"Permissions":["routing","people"]}]}`
	save(partial, false)
	c.Users = append(c.Users, User{ID: "new", Role: "admin"})
	save(full, false)
	c = directoryFixture()
	save(full, true)
	save(partial, true)
	for _, input := range []string{`{}`, `{"Groups":null}`, `{"Groups":[]}`} {
		save(input, false)
	}
	save(`{"Groups":[{"Name":"Owner only"}]}`, true)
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
