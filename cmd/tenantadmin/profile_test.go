package main

import (
	"encoding/json"
	"testing"
)

func TestActiveOwner(t *testing.T) {
	for _, tc := range []struct {
		admins       []string
		stored, want string
	}{
		{nil, "", ""}, {[]string{"a"}, "", "a"}, {[]string{"b", "a"}, "", ""}, {[]string{"b", "a"}, "a", "a"}, {[]string{"b", "a"}, "inactive", ""},
	} {
		if activeOwner(tc.admins, tc.stored) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestProfileBoundaries(t *testing.T) {
	s := snapshot{Actor: "a", Owner: "a", CanRename: true, Catalog: Catalog{Users: []User{
		{ID: "a", Role: "admin"}, {ID: "b", Role: "admin"}, {ID: "u", Name: "Sam", ProfileRevision: "3", Role: "supervisor"},
	}}}
	for _, tc := range []struct {
		value string
		code  int
	}{
		{`{"ID":"u","Previous":"Sam","Name":" Alex "}`, 0},
		{`{"ID":"b","Name":"Admin"}`, 403},
		{`{"ID":"foreign","Name":"Alex"}`, 403},
		{`{"ID":"u","Previous":"Sam","Name":"Sam"}`, 400},
		{`{"ID":"u","Previous":"Old","Name":"Alex"}`, 409},
		{`{"ID":"u","Previous":"Sam","Name":"A\nB"}`, 400},
		{`{"ID":"u","Previous":"Sam","Name":"Alex","Role":"admin"}`, 400},
	} {
		in := change{Section: "profile", Revision: "3", Value: json.RawMessage(tc.value)}
		_, name, code := profileEdit(&s, in)
		if code != tc.code {
			t.Errorf("%s got %d", tc.value, code)
		}
		if code == 0 {
			if name != "Alex" {
				t.Fatal(name)
			}
			in.Revision = "2"
			if _, _, c := profileEdit(&s, in); c != 409 {
				t.Fatal("stale edit accepted")
			}
			s.Actor = "b"
			if _, _, c := profileEdit(&s, in); c != 403 {
				t.Fatal("non-owner allowed")
			}
			s.Actor = "a"
		}
	}
}
