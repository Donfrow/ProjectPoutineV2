package expr

import (
	"strings"
	"testing"
)

func TestEXP1ClockIsNeverImplicit(t *testing.T) {
	for _, src := range []string{
		"true || now() > 0", "false && has([now()], 1)",
		"get({string(now()): 1}, key)", "records[now()]",
	} {
		e, err := Parse(src)
		if err != nil || !e.UsesClock() {
			t.Fatalf("missed clock in %s", src)
		}
		if _, err := e.Eval(nil); err == nil {
			t.Fatalf("accepted implicit clock in %s", src)
		}
	}
}

func TestEXP1SyntaxDiagnosticsOmitSource(t *testing.T) {
	for _, src := range []string{`value "PRIVATE"`, `1PRIVATE`, `value PRIVATE`, `PRIVATE(value)`} {
		if _, err := Parse(src); err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("missing or unsafe syntax error: %v", err)
		}
	}
}

func TestEXP3StructuredValuesAndBudget(t *testing.T) {
	for _, src := range []string{
		`{"x":1,"\u0078":2}`,
		strings.Repeat("[", maxJSONDepth+1) + strings.Repeat("]", maxJSONDepth+1),
		"[" + strings.Repeat("0,", maxListResult) + "0]",
	} {
		if _, err := FromJSON(src); err == nil {
			t.Fatal("accepted duplicate keys or an oversized JSON structure")
		}
	}
	if _, err := mustEval(t, `{"key": 1, lower("KEY"): 2}`, nil); err == nil {
		t.Fatal("accepted duplicate object keys")
	}
	variables := map[string]any{"text": strings.Repeat(",", 4095)}
	const measure = `length(split(text, ","))`
	want := int64(4096)
	if got, err := mustEval(t, measure, variables); err != nil || got != want {
		t.Fatalf("single split: %v, %v", got, err)
	}
	if _, err := mustEval(t, strings.Repeat(measure+" + ", 4)+measure, variables); err == nil {
		t.Fatal("collection work escaped the evaluation budget")
	}
	if _, err := fnSplit([]any{strings.Repeat(",", maxListResult), ","}); err == nil {
		t.Fatal("oversized split")
	}
	value := strings.Repeat("📬", MaxSourceLength-2)
	if _, err := Parse(`"` + value + `"`); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(`"` + value + `x"`); err == nil {
		t.Fatal("oversized Unicode source")
	}
}

func TestEXP4FractionalThreshold(t *testing.T) {
	for _, src := range []string{`number("1e-480")`, `json("1e-480")`} {
		got, err := mustEval(t, src+` > 0 && `+src+` < number("1e-479")`, nil)
		if err != nil || got != true {
			t.Fatalf("lost a significant digit in %s: %v, %v", src, got, err)
		}
	}
}

func TestEXP5ExplicitZoneAndCivilTime(t *testing.T) {
	for _, zone := range []string{"", "Local", "nowhere", "../UTC", "/etc/localtime", "America//Toronto"} {
		if ValidZone(zone) {
			t.Fatalf("accepted zone %q", zone)
		}
	}
	for _, zone := range []string{"UTC", "America/Toronto", "Australia/Lord_Howe"} {
		if !ValidZone(zone) {
			t.Fatalf("missing zone %q", zone)
		}
	}
	for src, want := range map[string]any{
		`time("2026-03-08T02:30", "America/Toronto")`:                              nil,
		`time("2026-03-08T02:30:00+24:00")`:                                        nil,
		`time("2026-03-08T02:30:00-00:60")`:                                        nil,
		`formatTime(time("2026-11-01T01:30", "America/Toronto"), "UTC")`:           "2026-11-01T05:30:00Z",
		`formatTime(time("2026-11-01T01:30-05:00", "America/Toronto"), "UTC")`:     "2026-11-01T06:30:00Z",
		`formatTime(time("2026-03-08T01:30-05:00") + hours(1), "America/Toronto")`: "2026-03-08T03:30:00-04:00",
	} {
		if got, err := mustEval(t, src, nil); err != nil || got != want {
			t.Errorf("%s: %v, %v", src, got, err)
		}
	}
}
