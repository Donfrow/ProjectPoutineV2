package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestDialGrammarParity(t *testing.T) {
	raw, err := os.ReadFile("testdata/dialpatterns.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Pattern, Expression string
		Allow, Deny         []string
	}
	if err = json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors {
		expr, ok := dialExpression(v.Pattern)
		if ok != (v.Expression != "") || expr != v.Expression {
			t.Errorf("%s compiled to %q", v.Pattern, expr)
		}
		for _, digits := range v.Allow {
			if !telecomAllowed(v.Pattern, digits) {
				t.Errorf("%s denied %q", v.Pattern, digits)
			}
		}
		for _, digits := range v.Deny {
			if telecomAllowed(v.Pattern, digits) {
				t.Errorf("%s allowed %q", v.Pattern, digits)
			}
		}
	}
	if !telecomAllowed(strings.Repeat("[2]", 32), strings.Repeat("2", 32)) {
		t.Fatal("32 positions")
	}
	if telecomAllowed("XXXX\n.*", "1234") {
		t.Fatal("invalid plan must fail closed")
	}
	var many []string
	for i := 0; i < 101; i++ {
		many = append(many, fmt.Sprint(i))
	}
	if _, ok := telecomPatterns(strings.Join(many, "\n")); ok {
		t.Fatal("101 rules accepted")
	}
}
func TestNANPPresets(t *testing.T) {
	plans := nanpPresets()
	for _, p := range plans {
		if !telecomAllowed(p.Patterns, p.Example) {
			t.Error(p.Name)
		}
		for _, bad := range []string{"911", "4161550123", "1165550123", "416-555-0123", "+441234567890", "+141655501234"} {
			if telecomAllowed(p.Patterns, bad) {
				t.Errorf("%s accepted %s", p.Name, bad)
			}
		}
	}
	for i, n := range []string{"4165550123", "14165550123", "+14165550123"} {
		if !telecomAllowed(plans[0].Patterns, n) {
			t.Fatal(n)
		}
		for j, p := range plans[1:4] {
			if telecomAllowed(p.Patterns, n) != (i == j) {
				t.Error(p.Name, n)
			}
		}
	}
	for _, code := range []string{"800", "833", "844", "855", "866", "877", "888", "822", "801", "899", "416"} {
		for _, prefix := range []string{"", "1", "+1"} {
			if telecomAllowed(plans[4].Patterns, prefix+code+"5550123") != strings.Contains("800 833 844 855 866 877 888", code) {
				t.Error(code)
			}
		}
	}
}
