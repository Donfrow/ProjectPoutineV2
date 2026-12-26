package dialplan

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func TestDPL1ExactASCII(t *testing.T) {
	for _, ok := range []string{"0", "+101", strings.Repeat("3", 32), "+" + strings.Repeat("0", 31)} {
		if !ValidDigits(ok) {
			t.Errorf("valid digits rejected %q", ok)
		}
	}
	for _, bad := range []string{"", "+", "++1", "1+", "X", "０", "☎", "1 2", "012\n", "*", "#", "sip:1", "1;2", "+" + strings.Repeat("2", 32)} {
		if ValidDigits(bad) {
			t.Errorf("accepted invalid digits %q", bad)
		}
	}
	p := Policy{Plans: []Plan{{Name: "A", Patterns: []string{"0", "0"}}}}
	for n := 1; n < 100; n++ {
		p.Plans[0].Patterns = append(p.Plans[0].Patterns, strconv.Itoa(n))
	}
	if err := p.Normalize(); err != nil || len(p.Plans[0].Patterns) != 100 {
		t.Fatal("bound applies to unique patterns", err)
	}
	p.Plans[0].Patterns = append(p.Plans[0].Patterns, "X")
	if err := p.Normalize(); err == nil {
		t.Fatal("accepted more than 100 unique patterns")
	}
	for _, bad := range []string{"", "+", "+X+", "X ", "x", "N", "Z", "[2-9]", "^1", ".", "1-2", "０", "+" + strings.Repeat("X", 32)} {
		p.Plans[0].Patterns = []string{bad}
		if err := p.Normalize(); err == nil {
			t.Errorf("accepted invalid pattern %q", bad)
		}
	}
}

func TestDPL3EffectivePolicy(t *testing.T) {
	p := Policy{
		Plans: []Plan{
			{Name: "Direct", Patterns: []string{"200", "+11X"}, Users: []string{"a"}},
			{Name: "Shared", Patterns: []string{"30X"}, Groups: []string{"one"}},
			{Name: "Another", Patterns: []string{"XXXX"}, Groups: []string{"two"}},
			{Name: "Unassigned", Patterns: []string{"9"}},
		},
		Memberships: []Membership{{"one", []string{"a", "b"}}, {"two", []string{"a"}}},
	}
	b, _ := json.Marshal(p)
	for _, tc := range []struct {
		user, digits string
		want         bool
	}{
		{"a", "200", true}, {"a", "+110", true}, {"a", "301", true}, {"a", "0023", true},
		{"a", "9", false}, {"a", "20", false}, {"a", "+201", false}, {"a", "30100", false},
		{"b", "302", true}, {"b", "200", false}, {"b", "1234", false}, {"b", "3020", false},
		{"c", "302", false}, {"c", "9", false},
	} {
		if got, err := Allowed(b, tc.user, tc.digits); err != nil || got != tc.want {
			t.Errorf("%+v got %v %v", tc, got, err)
		}
	}
	for _, raw := range []string{"", "null", "{}"} {
		if got, err := Allowed([]byte(raw), "a", "200"); err != nil || got {
			t.Fatal("missing policy should deny", err)
		}
	}
	for _, raw := range []string{`{"Plans":[],"Plans":[]}`, `{"plans":[]}`, `{"Plans":[{"Name":"p","Users":["a"],"Patterns":["200","*"]}]}`} {
		if got, err := Allowed([]byte(raw), "a", "200"); err == nil || got {
			t.Fatal("invalid policy must fail closed")
		}
	}
}
