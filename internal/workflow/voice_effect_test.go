package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func localVoiceEffectGraph() Graph {
	graph := fixedEnqueueGraph()
	graph.Nodes[0].Exits["next"] = "prompt"
	graph.Nodes = append(graph.Nodes,
		Node{ID: "prompt", Kind: VoiceAudio, Config: json.RawMessage(`{}`), Exits: map[string]string{"next": "key"}},
		Node{ID: "key", Kind: VoiceMenu, Config: json.RawMessage(`{"digit":"1"}`),
			Exits: map[string]string{"digit:1": "queue", "noInput": "timeout", "error": "invalid"}},
		Node{ID: "timeout", Kind: "disconnect"},
		Node{ID: "invalid", Kind: "disconnect"},
	)
	return graph
}

func TestLocalVoiceEffectsYieldAndResumeExactPath(t *testing.T) {
	ctx := context.Background()
	graph := localVoiceEffectGraph()
	if issues := ValidateVoiceGraph(graph); len(issues) != 0 {
		t.Fatalf("voice graph refused: %+v", issues)
	}
	if issues := ValidateSynthetic(graph); len(issues) != 2 {
		t.Fatalf("synthetic publication did not refuse both effects: %+v", issues)
	}
	input := PreviewInput{Graph: graph}
	if result := Preview(ctx, input); result.Status != "runtime_required" || result.PendingVoiceEffect != nil {
		t.Fatalf("draft preview attempted live work: %+v", result)
	}

	input.VoiceEffects = true
	need := Preview(ctx, input)
	if need.Status != VoiceEffectPending || need.PendingVoiceEffect == nil ||
		*need.PendingVoiceEffect != (VoiceEffect{NodeID: "prompt", Kind: VoiceAudio, Timeout: 3 * time.Second}) {
		t.Fatalf("unexpected prompt intent: %+v", need)
	}
	input.ExpectedDigest = need.Digest
	input.VoiceOutcomes = map[string]VoiceOutcome{"prompt": VoicePlayed}
	need = Preview(ctx, input)
	if need.Status != VoiceEffectPending || need.PendingVoiceEffect == nil ||
		*need.PendingVoiceEffect != (VoiceEffect{NodeID: "key", Kind: VoiceMenu, Digit: "1", Timeout: 5 * time.Second}) {
		t.Fatalf("unexpected menu intent: %+v", need)
	}
	for outcome, terminal := range map[VoiceOutcome]string{VoiceChosen: "queue", VoiceInvalid: "invalid", VoiceNoInput: "timeout"} {
		input.VoiceOutcomes["key"] = outcome
		result := Preview(ctx, input)
		if result.NodeID != terminal || result.PendingVoiceEffect != nil || len(result.Trace) != 4 ||
			result.Trace[1].Exit != string(VoicePlayed) || result.Trace[2].Exit != string(outcome) ||
			(outcome == VoiceChosen && (result.Status != EnqueuePlanned || result.EnqueueQueueID != fixtureQueue)) ||
			(outcome != VoiceChosen && (result.Status != "completed" || result.EnqueueQueueID != "")) {
			t.Fatalf("wrong result for %q: %+v", outcome, result)
		}
	}
	encoded, err := json.Marshal(need)
	if err != nil || strings.Contains(string(encoded), "pendingVoiceEffect") || strings.Contains(string(encoded), "digit:1") {
		t.Fatalf("private effect details appeared in JSON: %s, %v", encoded, err)
	}
}

func TestLocalVoiceEffectsRefuseUnrelatedOutcomesAndUntypedSwitchOptions(t *testing.T) {
	ctx := context.Background()
	graph := localVoiceEffectGraph()
	for _, outcomes := range []map[string]VoiceOutcome{
		{"key": VoiceChosen},
		{"prompt": VoiceChosen},
		{"prompt": VoicePlayed, "other": VoiceInvalid},
		{"prompt": VoicePlayed, "key": "1"},
	} {
		result := Preview(ctx, PreviewInput{Graph: graph, VoiceEffects: true, VoiceOutcomes: outcomes})
		if result.Status != "invalid_input" || result.PendingVoiceEffect != nil || result.EnqueueQueueID != "" {
			t.Fatalf("accepted unrelated outcome %+v: %+v", outcomes, result)
		}
	}
	result := Preview(ctx, PreviewInput{Graph: graph, VoiceEffects: true, VoiceOutcomes: map[string]VoiceOutcome{"prompt": VoiceInvalid}})
	if result.Status != "invalid_input" || result.EnqueueQueueID != "" || result.PendingVoiceEffect != nil {
		t.Fatalf("non-played Audio continued: %+v", result)
	}
	graph.Nodes[2].Config = json.RawMessage(`{"path":"somewhere"}`)
	graph.Nodes[3].Config = json.RawMessage(`{"digit":"2"}`)
	if issues := ValidateVoiceGraph(graph); len(issues) != 2 || issues[0].Code != "unsupported_voice_config" ||
		issues[1].Code != "unsupported_voice_config" {
		t.Fatalf("unsupported media configuration accepted: %+v", issues)
	}
	graph = localVoiceEffectGraph()
	delete(graph.Nodes[3].Exits, "error")
	graph.Nodes[3].Exits["next"] = "invalid"
	if issues := ValidateVoiceGraph(graph); len(issues) != 1 || issues[0].Code != "unsupported_voice_exits" {
		t.Fatalf("unsupported Menu exits accepted: %+v", issues)
	}
	graph = localVoiceEffectGraph()
	graph.Nodes[2].Exits["error"] = "invalid"
	if issues := ValidateVoiceGraph(graph); len(issues) != 1 || issues[0].Code != "unsupported_voice_exits" {
		t.Fatalf("local Audio accepted an error exit: %+v", issues)
	}
}

func TestVoiceGraphLimitsEffectsPerPathAcrossJoiningBranches(t *testing.T) {
	graph := localVoiceEffectGraph()
	graph.Nodes = []Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "branch"}},
		{ID: "branch", Kind: "condition",
			Config: json.RawMessage(`{"branches":[{"exit":"branch:left","literal":true}]}`),
			Exits:  map[string]string{"branch:left": "left-0", "otherwise": "right-0"}},
		{ID: "menu", Kind: VoiceMenu, Config: json.RawMessage(`{"digit":"1"}`),
			Exits: map[string]string{"digit:1": "end", "noInput": "end", "error": "end"}},
		{ID: "end", Kind: "disconnect"},
	}
	for _, branch := range []string{"left", "right"} {
		for index := range MaxVoiceEffectsPerPath - 1 {
			next := fmt.Sprintf("%s-%d", branch, index+1)
			if index == MaxVoiceEffectsPerPath-2 {
				next = "menu"
			}
			graph.Nodes = append(graph.Nodes, Node{ID: fmt.Sprintf("%s-%d", branch, index), Kind: VoiceAudio,
				Config: json.RawMessage(`{}`), Exits: map[string]string{"next": next}})
		}
	}
	if issues := ValidateVoiceGraph(graph); len(issues) != 0 {
		t.Fatalf("valid separate branches exceeded a per-path limit: %+v", issues)
	}
	graph.Nodes[len(graph.Nodes)-1].Exits["next"] = "added"
	graph.Nodes = append(graph.Nodes, Node{ID: "added", Kind: VoiceAudio, Config: json.RawMessage(`{}`),
		Exits: map[string]string{"next": "menu"}})
	if issues := ValidateVoiceGraph(graph); len(issues) != 1 || issues[0].Code != "voice_effect_path_limit" {
		t.Fatalf("accepted a branch beyond the local effect limit: %+v", issues)
	}
}
