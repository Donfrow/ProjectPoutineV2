package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestWeeklyScheduleWallTime(t *testing.T) {
	for _, test := range []struct{ name, zone, intervals, instant, want string }{
		{"inclusive start", "UTC", `[{"day":1,"start":"09:00","end":"10:00"}]`, "2025-01-06T09:00:00Z", "open"},
		{"fraction before close", "UTC", `[{"day":1,"start":"09:00","end":"10:00"}]`, "2025-01-06T09:59:59.999999999Z", "open"},
		{"exclusive end", "UTC", `[{"day":1,"start":"09:00","end":"10:00"}]`, "2025-01-06T10:00:00Z", "closed"},
		{"sunday overnight tail", "UTC", `[{"day":7,"start":"23:00","end":"02:00"}]`, "2025-01-06T01:59:00Z", "open"},
		{"overnight exclusive end", "UTC", `[{"day":7,"start":"23:00","end":"02:00"}]`, "2025-01-06T02:00:00Z", "closed"},
		{"equal endpoints tail", "UTC", `[{"day":1,"start":"09:00","end":"09:00"}]`, "2025-01-07T08:59:59Z", "open"},
		{"equal endpoints exact end", "UTC", `[{"day":1,"start":"09:00","end":"09:00"}]`, "2025-01-07T09:00:00Z", "closed"},
		{"whole day equal", "UTC", `[{"day":1,"start":"00:00","end":"00:00"}]`, "2025-01-06T23:59:00Z", "open"},
		{"24:00 end", "UTC", `[{"day":1,"start":"00:00","end":"24:00"}]`, "2025-01-06T23:59:00Z", "open"},
		{"overlap union", "UTC", `[{"day":7,"start":"23:00","end":"02:00"},{"day":1,"start":"01:00","end":"03:00"}]`, "2025-01-06T02:30:00Z", "open"},
		{"empty always closed", "UTC", `[]`, "2025-01-06T09:00:00Z", "closed"},
		{"configured zone changes day", "America/New_York", `[{"day":7,"start":"23:00","end":"24:00"}]`, "2025-01-06T04:55:00Z", "open"},
		{"spring time skips interval", "America/New_York", `[{"day":7,"start":"02:00","end":"03:00"}]`, "2025-03-09T02:20:00-05:00", "closed"},
		{"fall repeated first", "America/New_York", `[{"day":7,"start":"01:00","end":"02:00"}]`, "2025-11-02T01:30:00-04:00", "open"},
		{"fall repeated second", "America/New_York", `[{"day":7,"start":"01:00","end":"02:00"}]`, "2025-11-02T01:30:00-05:00", "open"},
	} {
		t.Run(test.name, func(t *testing.T) {
			node := scheduleTestNode(test.zone, test.intervals)
			exit, problem, supported := chooseScheduleExit(node, map[string]any{"instant": test.instant}, nil)
			if !supported || problem != "" || exit != test.want {
				t.Fatalf("expected %q, got %q, %q, supported=%v", test.want, exit, problem, supported)
			}
		})
	}
}

func scheduleTestNode(zone, intervals string) Node {
	return Node{ID: "check", Kind: "schedule", Exits: map[string]string{"open": "done", "closed": "done", "otherwise": "done"},
		Config: json.RawMessage(`{"mode":"weekly","zone":"` + zone + `","checkAtVariable":"instant","intervals":` + intervals + `}`)}
}

func TestWeeklyScheduleValidationAndErrorRoutes(t *testing.T) {
	for _, test := range []Node{
		scheduleTestNode("Local", `[]`),
		scheduleTestNode("../UTC", `[]`),
		scheduleTestNode("Fake/Zone", `[]`),
		scheduleTestNode("UTC", `null`),
		scheduleTestNode("UTC", `[{"day":1,"start":"24:00","end":"01:00"}]`),
		scheduleTestNode("UTC", `[{"day":8,"start":"00:00","end":"24:00"}]`),
		scheduleTestNode("UTC", `[{"day":1,"start":"9:00","end":"24:00"}]`),
		scheduleTestNode("UTC", `[`+strings.Repeat(`{"day":1,"start":"00:00","end":"24:00"},`, maxScheduleIntervals)+`{"day":1,"start":"00:00","end":"24:00"}]`),
		{Kind: "schedule", Config: json.RawMessage(`{"mode":"weekly","zone":"UTC","checkAtVariable":"instant"}`)},
		{Kind: "schedule", Config: json.RawMessage(`{"mode":"weekly","zone":"UTC","checkAtVariable":"system.time","intervals":[]}`)},
	} {
		if _, problem, supported := parseWeeklySchedule(test); !supported || problem == "" || syntheticNodeIssue(test, false) == nil {
			t.Fatalf("invalid weekly setting accepted: %s", test.Config)
		}
	}
	graph := qaDirectGraph()
	graph.Nodes[0].Exits["next"] = "check"
	node := scheduleTestNode("UTC", `[]`)
	node.Exits["evaluationError"], node.Exits["error"] = "done", "done"
	graph.Nodes = append(graph.Nodes, node)
	if issues := ValidateSynthetic(graph); len(issues) > 0 {
		t.Fatalf("valid published Schedule rejected: %+v", issues)
	}
	for _, input := range []string{"", `false`, `"2025-01-06T09:00:00"`, `"2025-02-30T09:00:00Z"`, `"2025-01-06T09:00:00+24:01"`, `"2025-01-06T09:00:00-00:00"`} {
		variables := make(map[string]json.RawMessage)
		if input != "" {
			variables["instant"] = json.RawMessage(input)
		}
		result := Preview(context.Background(), PreviewInput{Graph: graph, Variables: variables})
		if result.Status != "completed" || len(result.Trace) != 3 || result.Trace[1].Exit != "evaluationError" || len(result.Issues) != 1 {
			t.Errorf("%s did not follow evaluationError: %+v", input, result)
		}
	}
	delete(node.Exits, "evaluationError")
	if result := Preview(context.Background(), PreviewInput{Graph: graph}); result.Status != "completed" || result.Trace[1].Exit != "error" {
		t.Fatalf("expected error backup: %+v", result)
	}
	delete(node.Exits, "error")
	if result := Preview(context.Background(), PreviewInput{Graph: graph}); result.Status != "evaluation_error" {
		t.Fatalf("invalid instant should stop at evaluation_error: %+v", result)
	}
	delete(node.Exits, "closed")
	if result := Preview(context.Background(), PreviewInput{Graph: graph, Variables: map[string]json.RawMessage{"instant": json.RawMessage(`"2025-01-06T09:00:00Z"`)}}); result.Status != "completed" || result.Trace[1].Exit != "otherwise" {
		t.Fatalf("closed branch should fall back to otherwise: %+v", result)
	}
	node.Exits["holiday"] = "done"
	if issues := ValidateSynthetic(graph); len(issues) != 1 || issues[0].Field != "exits" {
		t.Fatalf("holiday edge should be rejected by synthetic publication: %+v", issues)
	}
	graph.Nodes[len(graph.Nodes)-1].Config = json.RawMessage(`{"scheduleRef":"fixture"}`)
	if result := Preview(context.Background(), PreviewInput{Graph: graph}); result.Status != "runtime_required" {
		t.Fatalf("legacy Schedule should stay runtime-required: %+v", result)
	}
}
