package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"testing"
)

func TestSyntheticCounterExactAndAtomic(t *testing.T) {
	cases := []struct {
		name, config string
		start, want  any
		failed       bool
	}{
		{"increment from zero", `{"variable":"count","operation":"increment","value":"9223372036854775807"}`, nil, int64(math.MaxInt64), false},
		{"decrement from zero", `{"variable":"count","operation":"decrement","value":"9"}`, nil, int64(-9), false},
		{"increment overflow", `{"variable":"count","operation":"increment","value":"1"}`, int64(math.MaxInt64), int64(math.MaxInt64), true},
		{"decrement overflow", `{"variable":"count","operation":"decrement","value":"1"}`, int64(math.MinInt64), int64(math.MinInt64), true},
		{"zero needs correct type", `{"variable":"count","operation":"increment","value":"0"}`, "1", "1", true},
		{"invalid numeric form", `{"variable":"count","operation":"increment","value":1}`, nil, nil, true},
		{"invalid explicit null operation", `{"variable":"count","operation":null,"value":1}`, nil, nil, true},
		{"invalid leading zero", `{"variable":"count","operation":"decrement","value":"01"}`, nil, nil, true},
		{"invalid extra sign", `{"variable":"count","operation":"decrement","value":"-1"}`, nil, nil, true},
		{"invalid out-of-range amount", `{"variable":"count","operation":"decrement","value":"9223372036854775808"}`, nil, nil, true},
		{"unchanged legacy literal", `{"variable":"count","value":"123"}`, int64(9), "123", false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			variables := make(map[string]any)
			if test.start != nil {
				variables["count"] = test.start
			}
			exit, problem, supported := step(Node{Kind: "setVariable", Config: json.RawMessage(test.config)}, variables, nil)
			value, exists := variables["count"]
			if !supported || (problem != "") != test.failed || (exit == "next") == test.failed || value != test.want || exists != (test.want != nil) {
				t.Fatalf("exit=%q problem=%q supported=%v value=%v present=%v", exit, problem, supported, value, exists)
			}
		})
	}
}

func TestSyntheticConditionWholeNumberComparisons(t *testing.T) {
	node := Node{Kind: "condition", Exits: map[string]string{"branch:match": "done", "otherwise": "other"}}
	for _, test := range []struct {
		expression, want string
		value            any
	}{
		{"count < -3", "branch:match", int64(-4)},
		{"count <= -3", "branch:match", int64(-3)},
		{"count > 0", "otherwise", int64(0)},
		{"count >= +2", "branch:match", int64(2)},
		{"count == -9223372036854775808", "branch:match", int64(math.MinInt64)},
		{"count != 9223372036854775807", "otherwise", int64(math.MaxInt64)},
		{"count > 0", "", true},
		{"count > 0", "", nil},
	} {
		node.Config = json.RawMessage(fmt.Sprintf(`{"branches":[{"exit":"branch:match","expression":%q}]}`, test.expression))
		value := make(map[string]any)
		if test.value != nil {
			value["count"] = test.value
		}
		exit, problem, supported := chooseBranch(node, value)
		if !supported || exit != test.want || (problem != "") != (test.want == "") {
			t.Errorf("%q, %v: exit=%q problem=%q supported=%v", test.expression, test.value, exit, problem, supported)
		}
	}
	for _, branch := range []string{
		`{"exit":"branch:match","expression":"count = 1"}`,
		`{"exit":"branch:match","expression":"count > 9223372036854775808"}`,
		`{"exit":"branch:match","expression":"system.internal >= 0"}`,
		`{"exit":"branch:match","expression":"count > 1 && ready"}`,
		`{"exit":"branch:match","expression":"1 < 2"}`,
		`{"exit":"branch:match","expression":"count > 1","literal":false}`,
		`{"exit":"branch:match","expression":"count > 1","literal":null}`,
		`{"exit":"branch:match","expression":"count > 1","variable":""}`,
	} {
		node.Config = json.RawMessage(`{"branches":[` + branch + `]}`)
		if syntheticNodeIssue(node, false) == nil {
			t.Errorf("publication accepted invalid branch %s", branch)
		}
	}
	node.Config = json.RawMessage(`{"branches":[{"exit":"branch:match","variable":"ready","literal":null}]}`)
	if exit, problem, supported := chooseBranch(node, map[string]any{"ready": true}); exit != "branch:match" || problem != "" || !supported {
		t.Fatalf("legacy boolean branch stopped treating null literal as absent: %q %q %v", exit, problem, supported)
	}
}

func TestSyntheticCounterOverflowUsesErrorExitWithoutChangingValue(t *testing.T) {
	graph := qaDirectGraph()
	graph.Nodes[0].Exits["next"] = "increment"
	graph.Nodes = append(graph.Nodes,
		Node{ID: "increment", Kind: "setVariable", Exits: map[string]string{"next": "wrong", "error": "check"},
			Config: json.RawMessage(`{"variable":"count","operation":"increment","value":"1"}`)},
		Node{ID: "check", Kind: "condition", Exits: map[string]string{"branch:unchanged": "done", "otherwise": "wrong"},
			Config: json.RawMessage(`{"branches":[{"exit":"branch:unchanged","expression":"count == 9223372036854775807"}]}`)},
		Node{ID: "wrong", Kind: "disconnect"},
	)
	if issues := ValidateSynthetic(graph); len(issues) != 0 {
		t.Fatalf("valid synthetic graph rejected: %v", issues)
	}
	result := Preview(context.Background(), PreviewInput{Graph: graph, Variables: map[string]json.RawMessage{
		"count": json.RawMessage(`9223372036854775807`),
	}})
	if result.Status != "completed" || result.NodeID != "done" || len(result.Issues) != 1 || len(result.Trace) != 4 ||
		result.Trace[1].Exit != "error" || result.Trace[2].Exit != "branch:unchanged" {
		t.Fatalf("overflow did not preserve value and follow the error edge: %+v", result)
	}
}
