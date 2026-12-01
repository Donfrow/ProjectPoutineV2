package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCatalogCoverage(t *testing.T) {
	document := Catalog()
	names := []string{
		"Initiator (Start)", "Audio", "Music on Hold", "Menu", "Collect Digits",
		"Voicemail", "Reply Message", "Queue Info", "Queue Stats", "Web Request",
		"Data Table", "Schedule", "Callback", "Enqueue", "Transfer to Agent",
		"Sub-Workflow", "Disconnect", "Condition", "Set Variable", "Attributes",
		"List", "Log Entry", "Time Zone Difference", "Widget Notification",
	}
	byName := make(map[string]bool)
	byKind := make(map[string]bool)
	for _, node := range document.Nodes {
		if node.Kind == "" || byKind[node.Kind] || byName[node.Name] {
			t.Errorf("duplicate name or invalid kind in catalogue: %q %q", node.Name, node.Kind)
		}
		byName[node.Name] = true
		byKind[node.Kind] = true
	}
	if got := len(document.Nodes); got != len(names) {
		t.Errorf("standard catalogue contains %d nodes, want %d", got, len(names))
	}
	for _, name := range names {
		if !byName[name] {
			t.Errorf("missing standard catalogue name %q", name)
		}
	}
	byName = make(map[string]bool)
	byKind = make(map[string]bool)
	basicNames := []string{"Message", "Menu", "Music on hold", "Queue position", "Go to"}
	for _, step := range document.BasicTreatment {
		if step.Kind == "" || byKind[step.Kind] || byName[step.Name] {
			t.Errorf("duplicate basic treatment name or invalid kind: %q %q", step.Name, step.Kind)
		}
		byName[step.Name] = true
		byKind[step.Kind] = true
	}
	if got := len(document.BasicTreatment); got != len(basicNames) {
		t.Errorf("basic treatment catalogue contains %d entries, want %d", got, len(basicNames))
	}
	for _, name := range basicNames {
		if !byName[name] {
			t.Errorf("missing basic treatment name %q", name)
		}
	}
}

func TestCatalogContexts(t *testing.T) {
	type rule struct {
		name    string
		context string
		allowed bool
	}
	rules := []rule{
		{"Audio", "voice/standard", true},
		{"Audio", "digital/standard", false},
		{"Reply Message", "voice/standard", false},
		{"Reply Message", "digital/standard", true},
		{"Audio", "voice/inQueue", true},
		{"Condition", "digital/inQueue", true},
		{"Queue Info", "digital/callbackAlert", true},
		{"List", "digital/callbackAlert", false},
		{"Web Request", "digital/callbackAlert", false},
		{"Web Request", "digital/postInteraction", true},
		{"Widget Notification", "digital/postInteraction", false},
		{"Collect Digits", "voice/survey", true},
		{"Enqueue", "voice/survey", false},
		{"Web Request", "voice/survey", false},
		{"Web Request", "voice/button", false},
		{"Widget Notification", "digital/button", true},
		{"Reply Message", "digital/button", false},
	}
	contexts := make(map[string][]string)
	for _, node := range Catalog().Nodes {
		contexts[node.Name] = node.Contexts
	}
	for _, rule := range rules {
		t.Run(rule.name+"/"+rule.context, func(t *testing.T) {
			found := false
			for _, available := range contexts[rule.name] {
				if available == rule.context {
					found = true
					break
				}
			}
			if found != rule.allowed {
				t.Errorf("available = %t, want %t", found, rule.allowed)
			}
		})
	}
}

func qaDirectGraph() Graph {
	return Graph{
		Revision: "qa-1",
		Channel:  "digital",
		Role:     "standard",
		Nodes: []Node{
			{ID: "begin", Kind: "start", Exits: map[string]string{"next": "done"}},
			{ID: "done", Kind: "disconnect"},
		},
	}
}

func TestValidateAcceptedGraph(t *testing.T) {
	if issues := Validate(qaDirectGraph()); len(issues) != 0 {
		t.Fatalf("structurally valid graph rejected: %+v", issues)
	}
}

func TestValidateRejectsInvalidGraphs(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Graph)
	}{
		{"missing start", func(g *Graph) { g.Nodes = g.Nodes[1:] }},
		{"second start", func(g *Graph) { g.Nodes[1].Kind = "start" }},
		{"duplicate IDs", func(g *Graph) { g.Nodes[1].ID = "begin" }},
		{"missing target", func(g *Graph) { g.Nodes[0].Exits["next"] = "absent" }},
		{"required next", func(g *Graph) { g.Nodes[0].Exits = nil }},
		{"unknown exit", func(g *Graph) { g.Nodes[0].Exits["branch:extra"] = "done" }},
		{"terminal with exit", func(g *Graph) { g.Nodes[1].Exits = map[string]string{"next": "begin"} }},
		{"unreachable node", func(g *Graph) { g.Nodes = append(g.Nodes, Node{ID: "orphan", Kind: "disconnect"}) }},
		{"unknown node kind", func(g *Graph) { g.Nodes[1].Kind = "connector" }},
		{"voice node in digital", func(g *Graph) {
			g.Nodes = append(g.Nodes, Node{ID: "audio", Kind: "audio", Exits: map[string]string{"next": "done"}})
			g.Nodes[0].Exits["next"] = "audio"
		}},
		{"invalid media and role", func(g *Graph) { g.Role = "survey" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			graph := qaDirectGraph()
			test.change(&graph)
			if issues := Validate(graph); len(issues) == 0 {
				t.Fatal("invalid graph was accepted")
			}
		})
	}
}

func TestValidateBasicTreatmentLoop(t *testing.T) {
	graph := qaDirectGraph()
	graph.Channel = "voice"
	graph.Nodes[1] = Node{ID: "done", Kind: "enqueue", BasicTreatment: []TreatmentStep{
		{ID: "message", Kind: "message"},
		{ID: "repeat", Kind: "goTo", Target: "message"},
	}}
	if issues := Validate(graph); len(issues) != 0 {
		t.Fatalf("valid basic treatment was rejected: %+v", issues)
	}
	graph.Channel = "digital"
	if issues := Validate(graph); len(issues) == 0 {
		t.Error("accepted voice-only basic treatment on a digital workflow")
	}
	graph.Channel = "voice"
	graph.Nodes[1].BasicTreatment[1].Target = "missing"
	if issues := Validate(graph); len(issues) == 0 {
		t.Error("accepted Go to without an existing earlier step")
	}
	graph.Nodes[1].BasicTreatment = graph.Nodes[1].BasicTreatment[:1]
	if issues := Validate(graph); len(issues) == 0 {
		t.Error("accepted basic treatment without a final Go to")
	}
}

func TestPreviewBoundsAdvancedTreatmentLoop(t *testing.T) {
	graph := qaDirectGraph()
	graph.Role = "inQueue"
	graph.LoopBackNodeID = "check"
	graph.Nodes[0].Exits["next"] = "check"
	graph.Nodes = append(graph.Nodes, Node{
		ID: "check", Kind: "condition", Exits: map[string]string{"branch:repeat": "check", "otherwise": "done"},
		Config: json.RawMessage(`{"branches":[{"exit":"branch:repeat","literal":true}]}`),
	})
	if issues := Validate(graph); len(issues) != 0 {
		t.Fatalf("explicit treatment loop was rejected: %+v", issues)
	}
	result := Preview(context.Background(), PreviewInput{Graph: graph})
	if result.Status != "step_limit" || len(result.Trace) < 2 || len(result.Trace) > 1024 {
		t.Fatalf("expected step limit with a bounded trace, got %q with %d visits", result.Status, len(result.Trace))
	}
	graph.LoopBackNodeID = ""
	if issues := Validate(graph); len(issues) == 0 {
		t.Error("accepted a treatment loop without declaring its target")
	}
}

func TestPreviewTypedBranchesAndRevision(t *testing.T) {
	graph := qaDirectGraph()
	graph.Nodes[0].Exits["next"] = "prepare"
	graph.Nodes = append(graph.Nodes,
		Node{ID: "prepare", Kind: "setVariable", Exits: map[string]string{"next": "check"},
			Config: json.RawMessage(`{"variable":"ready","value":true}`)},
		Node{ID: "check", Kind: "condition", Exits: map[string]string{"branch:yes": "done", "otherwise": "other"},
			Config: json.RawMessage(`{"branches":[{"exit":"branch:yes","variable":"ready"}]}`)},
		Node{ID: "other", Kind: "disconnect"},
	)
	result := Preview(context.Background(), PreviewInput{Graph: graph})
	if result.Status != "completed" || result.NodeID != "done" || len(result.Trace) != 4 ||
		result.Trace[2].Exit != "branch:yes" || result.Digest == "" {
		t.Fatalf("expected deterministic true branch: %+v", result)
	}
	again := Preview(context.Background(), PreviewInput{Graph: graph, ExpectedDigest: result.Digest})
	if again.Digest != result.Digest || again.Status != "completed" {
		t.Errorf("same graph/digest must be repeatable: %+v", again)
	}

	graph.Nodes[2].Config = json.RawMessage(`{"variable":"ready","value":false}`)
	stale := Preview(context.Background(), PreviewInput{Graph: graph, ExpectedDigest: result.Digest})
	if stale.Status != "revision_mismatch" || len(stale.Trace) != 0 {
		t.Errorf("changed graph must reject earlier digest before execution: %+v", stale)
	}
	changed := Preview(context.Background(), PreviewInput{Graph: graph})
	if changed.Status != "completed" || changed.NodeID != "other" ||
		len(changed.Trace) != 4 || changed.Trace[2].Exit != "otherwise" {
		t.Errorf("expected deterministic false/otherwise branch: %+v", changed)
	}
}

func TestPreviewHaltsAtRuntimeEffects(t *testing.T) {
	graph := qaDirectGraph()
	graph.Channel = "voice"
	graph.Nodes[0].Exits["next"] = "audio"
	graph.Nodes = append(graph.Nodes, Node{ID: "audio", Kind: "audio", Exits: map[string]string{"next": "done"}})
	result := Preview(context.Background(), PreviewInput{Graph: graph})
	if result.Status != "runtime_required" || result.NodeID != "audio" {
		t.Fatalf("effect must stop preview at audio: %+v", result)
	}
	for _, step := range result.Trace {
		if step.NodeID == "done" {
			t.Fatalf("preview continued past the external effect: %+v", result.Trace)
		}
	}
}

func TestPreviewRejectsInvalidGraphAndCancellation(t *testing.T) {
	graph := qaDirectGraph()
	graph.Nodes[0].Exits["next"] = "missing"
	invalid := Preview(context.Background(), PreviewInput{Graph: graph})
	if invalid.Status != "invalid_graph" || len(invalid.Trace) != 0 || len(invalid.Issues) == 0 {
		t.Errorf("invalid graph must halt before any trace: %+v", invalid)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	canceled := Preview(ctx, PreviewInput{Graph: qaDirectGraph()})
	if canceled.Status != "canceled" || len(canceled.Trace) != 0 {
		t.Errorf("canceled request must halt before any trace: %+v", canceled)
	}
}

func TestPreviewRejectsNonBooleanConditionAndDoesNotEchoValue(t *testing.T) {
	graph := qaDirectGraph()
	graph.Nodes[0].Exits["next"] = "check"
	graph.Nodes = append(graph.Nodes, Node{
		ID: "check", Kind: "condition", Exits: map[string]string{"branch:yes": "done", "otherwise": "done"},
		Config: json.RawMessage(`{"branches":[{"exit":"branch:yes","variable":"ready"}]}`),
	})
	const sensitiveMarker = "qa-sensitive-fixture-43a88"
	result := Preview(context.Background(), PreviewInput{
		Graph: graph,
		Variables: map[string]json.RawMessage{
			"ready": json.RawMessage(fmt.Sprintf("%q", sensitiveMarker)),
		},
	})
	if result.Status != "evaluation_error" {
		t.Errorf("expected explicit condition type failure: %+v", result)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), sensitiveMarker) {
		t.Fatal("preview included a supplied value in diagnostic output")
	}
}

func TestPreviewDoesNotWriteReservedVariable(t *testing.T) {
	graph := qaDirectGraph()
	graph.Nodes[0].Exits["next"] = "write"
	graph.Nodes = append(graph.Nodes,
		Node{ID: "write", Kind: "setVariable", Exits: map[string]string{"next": "done"},
			Config: json.RawMessage(`{"variable":"system.caller_ani","value":"000"}`)},
	)
	result := Preview(context.Background(), PreviewInput{Graph: graph})
	if result.Status != "completed" || result.NodeID != "done" || len(result.Issues) != 1 ||
		result.Issues[0].Code != "evaluation_error" || result.Issues[0].NodeID != "write" ||
		len(result.Trace) != 3 || result.Trace[1].Exit != "next" {
		t.Errorf("expected a denied system write followed by the documented standard exit: %+v", result)
	}

	graph.Nodes[2].Exits["error"] = "rejected"
	graph.Nodes = append(graph.Nodes, Node{ID: "rejected", Kind: "disconnect"})
	result = Preview(context.Background(), PreviewInput{Graph: graph})
	if result.Status != "completed" || result.NodeID != "rejected" || len(result.Issues) != 1 ||
		result.Issues[0].Code != "evaluation_error" || len(result.Trace) != 3 || result.Trace[1].Exit != "error" {
		t.Errorf("expected a denied system write to take the connected error exit: %+v", result)
	}
}
