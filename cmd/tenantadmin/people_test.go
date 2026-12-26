package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func directoryFixture() Catalog {
	return Catalog{
		Users:     []User{{ID: "owner", Role: "admin"}, {ID: "editor", Role: "admin"}, {ID: "a", Role: "agent"}, {ID: "b", Role: "agent"}, {ID: "c", Role: "agent"}},
		Queues:    []Queue{{ID: "q1", Members: []string{"b", "a", "a", "gone", "editor"}}, {ID: "q2", Members: []string{"b", "a"}}},
		Resources: []Resource{{ID: "ext1", Kind: "extension"}, {ID: "ext2", Kind: "extension"}, {ID: "did", Kind: "did"}},
	}
}

func TestPeopleValidateTenantScope(t *testing.T) {
	c := directoryFixture()
	if err := validatePeople(c, People{}); err != nil {
		t.Fatal(err)
	}
	p := People{
		Extensions: []ExtensionLink{{"a", "ext1"}, {"b", "ext2"}},
		Skills:     []Skill{{"Technical", []string{"a", "b"}, []string{"q1"}}},
		Groups:     []PermissionGroup{{"Managers", []string{"editor"}, []string{"skills", "routing"}}},
	}
	if err := validateGroups(c, nil, p.Groups); err != nil {
		t.Fatal(err)
	}
	if err := validatePeople(c, p); err != nil {
		t.Fatal(err)
	}
	for label, invalid := range map[string]People{
		"external user":          {Extensions: []ExtensionLink{{"unknown", "ext1"}}},
		"external extension":     {Extensions: []ExtensionLink{{"a", "other"}}},
		"wrong type":             {Extensions: []ExtensionLink{{"a", "did"}}},
		"extension reuse":        {Extensions: []ExtensionLink{{"a", "ext1"}, {"b", "ext1"}}},
		"duplicate assignment":   {Extensions: []ExtensionLink{{"a", "ext1"}, {"a", "ext2"}}},
		"bad queue":              {Skills: []Skill{{"Support", nil, []string{"unknown"}}}},
		"duplicate agents":       {Skills: []Skill{{"Support", []string{"a", "a"}, nil}}},
		"agent role":             {Skills: []Skill{{"Support", []string{"owner"}, nil}}},
		"duplicate skill":        {Skills: []Skill{{Name: "Tech"}, {Name: "tech"}}},
		"long name":              {Skills: []Skill{{Name: strings.Repeat("É", 81)}}},
		"blank group":            {Groups: []PermissionGroup{{Name: " "}}},
		"duplicate group":        {Groups: []PermissionGroup{{Name: "A"}, {Name: "a"}}},
		"external member":        {Groups: []PermissionGroup{{Name: "Admins", Members: []string{"unknown"}}}},
		"nonadmin":               {Groups: []PermissionGroup{{Name: "Admins", Members: []string{"b"}}}},
		"delegated group access": {Groups: []PermissionGroup{{Name: "Admins", Permissions: []string{"groups"}}}},
	} {
		if validatePeople(c, invalid) == nil && (invalid.Groups == nil || validateGroups(c, nil, invalid.Groups) == nil) {
			t.Errorf("accepted %s", label)
		}
	}
}

func TestDeleteWithUnrelatedInactiveMembership(t *testing.T) {
	c := directoryFixture()
	before := []PermissionGroup{{"Keep", []string{"inactive"}, []string{"skills"}}, {"Delete", []string{"editor"}, []string{"people"}}}
	if err := validateGroups(c, before, before[:1]); err != nil {
		t.Fatal(err)
	}
	modified := before[0]
	modified.Permissions = []string{"routing"}
	if validateGroups(c, before, []PermissionGroup{modified}) == nil {
		t.Fatal("granted to inactive admin")
	}
}

func TestPeopleQueueEligibility(t *testing.T) {
	c := directoryFixture()
	p := People{Skills: []Skill{{"English", []string{"b", "a", "c"}, []string{"q1"}}, {"Hardware", []string{"a", "c"}, []string{"q1"}}}}
	if ids := eligible(c, p, "q1"); !slices.Equal(ids, []string{"a"}) {
		t.Fatal(ids)
	}
	if ids := eligible(c, p, "q2"); !slices.Equal(ids, []string{"a", "b"}) {
		t.Fatal(ids)
	}
	if ids := eligible(c, p, "external"); len(ids) > 0 {
		t.Fatal(ids)
	}
	p.Skills[1].Members = nil
	if ids := eligible(c, p, "q1"); len(ids) > 0 {
		t.Fatal(ids)
	}
}

func TestPeopleOwnershipAndSectionBoundaries(t *testing.T) {
	p := People{Groups: []PermissionGroup{{"Skills", []string{"editor"}, []string{"skills"}}, {"Other", []string{"editor"}, []string{"routing"}}}}
	cfg := Config{People: p}
	if grants := permissions(Config{Accounts: Config{}.accountGrants(directoryFixture(), "owner")}, "editor", "owner"); len(grants) != 3 || slices.Contains(grants, "groups") {
		t.Fatal(grants)
	}
	if grants := permissions(cfg, "owner", "owner"); !slices.Equal(grants, []string{"people", "skills", "routing", "groups", "accounts", "dialing"}) {
		t.Fatal(grants)
	}
	if grants := permissions(cfg, "editor", "owner"); !slices.Equal(grants, []string{"skills", "routing"}) {
		t.Fatal(grants)
	}
	if len(permissions(cfg, "editor", "")) != 0 || len(permissions(cfg, "unassigned", "owner")) != 0 {
		t.Fatal("unexpected permissions")
	}
	incoming := People{Skills: []Skill{{Name: "Change"}}, Extensions: []ExtensionLink{{"a", "ext1"}}}
	out, err := mergePeople(p, incoming, "skills")
	if err != nil || len(out.Extensions) != 0 || len(out.Skills) != 1 || !reflect.DeepEqual(out.Groups, p.Groups) {
		t.Fatal("unauthorized cross-section change")
	}
	if _, err = mergePeople(p, incoming, "unknown"); err == nil {
		t.Fatal("accepted unknown section")
	}
}
