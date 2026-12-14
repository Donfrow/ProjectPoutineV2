package workflow

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const fixtureQueue = "db33533c-90c6-4564-bf1d-252298f991b5"

func fixedEnqueueGraph() Graph {
	return Graph{Revision: "sample", Channel: "voice", Role: "standard", Nodes: []Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "queue"}},
		{ID: "queue", Kind: "enqueue", Config: json.RawMessage(`{"queueId":"` + fixtureQueue + `"}`)},
	}}
}

func TestFixedEnqueuePlansWithoutExecuting(t *testing.T) {
	graph := fixedEnqueueGraph()
	if issues := ValidateSynthetic(graph); len(issues) != 0 {
		t.Fatalf("Enqueue cannot publish: %+v", issues)
	}
	result := Preview(context.Background(), PreviewInput{Graph: graph})
	if result.Status != EnqueuePlanned || result.EnqueueQueueID != fixtureQueue || result.NodeID != "queue" ||
		!slices.Equal(result.Trace, []Visit{{NodeID: "start", Kind: "start", Exit: "next"}, {NodeID: "queue", Kind: "enqueue"}}) {
		t.Fatalf("unexpected Enqueue plan: %+v", result)
	}
	if targets := VoiceQueueTargets(graph); !slices.Equal(targets, []QueueTarget{{NodeID: "queue", QueueID: fixtureQueue, Kind: "enqueue"}}) {
		t.Fatalf("unexpected Enqueue references: %+v", targets)
	}
	graph.Channel = "digital"
	unsupported := Preview(context.Background(), PreviewInput{Graph: graph})
	if unsupported.Status != "runtime_required" || unsupported.EnqueueQueueID != "" || len(ValidateSynthetic(graph)) == 0 {
		t.Fatalf("digital Enqueue must remain unavailable: %+v", unsupported)
	}
}

func TestFixedEnqueueRejectsOtherConfigurations(t *testing.T) {
	for name, configuration := range map[string]string{
		"missing":         `{}`,
		"null":            `{"queueId":null}`,
		"not UUID":        `{"queueId":"Support"}`,
		"nil UUID":        `{"queueId":"00000000-0000-0000-0000-000000000000"}`,
		"alias":           `{"QueueId":"` + fixtureQueue + `"}`,
		"upper case":      `{"queueId":"DB33533C-90C6-4564-BF1D-252298F991B5"}`,
		"additional keys": `{"queueId":"` + fixtureQueue + `","queueVariable":"destination"}`,
		"duplicate":       `{"queueId":"` + fixtureQueue + `","queueId":"` + fixtureQueue + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			graph := fixedEnqueueGraph()
			graph.Nodes[1].Config = json.RawMessage(configuration)
			if issues := ValidateSynthetic(graph); len(issues) != 1 || issues[0].NodeID != "queue" {
				t.Fatalf("wrong validation result: %+v", issues)
			}
			result := Preview(context.Background(), PreviewInput{Graph: graph})
			if result.Status != "evaluation_error" || result.EnqueueQueueID != "" {
				t.Fatalf("invalid configuration produced an Enqueue outcome: %+v", result)
			}
		})
	}
	graph := fixedEnqueueGraph()
	graph.Nodes[1].BasicTreatment = []TreatmentStep{{ID: "message", Kind: "message"}}
	if issues := ValidateSynthetic(graph); len(issues) != 1 || issues[0].NodeID != "queue" {
		t.Fatalf("accepted unsupported treatment: %+v", issues)
	}
}

func TestVoiceScheduleUsesTrustedTimeDespiteVariableChange(t *testing.T) {
	graph := fixedEnqueueGraph()
	graph.Nodes[0].Exits["next"] = "change"
	graph.Nodes = append(graph.Nodes,
		Node{ID: "change", Kind: "setVariable", Exits: map[string]string{"next": "schedule"},
			Config: json.RawMessage(`{"variable":"instant","value":"2026-12-02T12:00:00Z"}`)},
		Node{ID: "schedule", Kind: "schedule", Exits: map[string]string{"open": "queue", "otherwise": "end"},
			Config: json.RawMessage(`{"mode":"weekly","zone":"UTC","checkAtVariable":"instant",
			                 "intervals":[{"day":3,"start":"09:00","end":"13:00"}]}`)},
		Node{ID: "end", Kind: "disconnect"})
	if issues := ValidateSynthetic(graph); len(issues) != 0 {
		t.Fatalf("invalid test graph: %+v", issues)
	}
	input := PreviewInput{Graph: graph}
	if result := Preview(context.Background(), input); result.Status != EnqueuePlanned {
		t.Fatalf("synthetic Schedule did not use its variable: %+v", result)
	}
	afterHours := time.Date(2026, 12, 2, 19, 0, 0, 0, time.UTC)
	input.VoiceReceivedAt = &afterHours
	if result := Preview(context.Background(), input); result.Status != "completed" || result.EnqueueQueueID != "" {
		t.Fatalf("voice Schedule followed the synthetic variable: %+v", result)
	}
	var decoded PreviewInput
	if wirejson.Decode([]byte(`{"voiceReceivedAt":"2026-12-02T12:00:00Z"}`), &decoded) {
		t.Fatal("the public preview input accepted a caller-supplied voice received time")
	}
}
