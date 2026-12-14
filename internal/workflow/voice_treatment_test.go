package workflow

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestLocalMusicOnHoldRequiresElapsedProof(t *testing.T) {
	graph := fixedEnqueueGraph()
	graph.Nodes[0].Exits["next"] = "music"
	graph.Nodes = append(graph.Nodes, Node{ID: "music", Kind: VoiceMusicOnHold,
		Config: json.RawMessage(`{"seconds":2}`), Exits: map[string]string{"next": "queue"}})
	input := PreviewInput{Graph: graph, VoiceEffects: true}
	pending := Preview(context.Background(), input)
	if pending.Status != VoiceEffectPending || pending.PendingVoiceEffect == nil ||
		*pending.PendingVoiceEffect != (VoiceEffect{NodeID: "music", Kind: VoiceMusicOnHold, Delay: 2 * time.Second, Timeout: 4 * time.Second}) {
		t.Fatalf("wrong Music on Hold plan: %+v", pending)
	}
	input.VoiceOutcomes = map[string]VoiceOutcome{"music": VoicePlayed}
	if result := Preview(context.Background(), input); result.Status != "invalid_input" || result.EnqueueQueueID != "" {
		t.Fatalf("ordinary playback did not prove elapsed music: %+v", result)
	}
	input.VoiceOutcomes["music"] = VoiceElapsed
	result := Preview(context.Background(), input)
	if result.Status != EnqueuePlanned || result.Trace[1].Exit != "elapsed" || result.EnqueueQueueID != fixtureQueue {
		t.Fatalf("elapsed Music on Hold did not continue: %+v", result)
	}
	input.VoiceEffects = false
	if result := Preview(context.Background(), input); result.Status != "runtime_required" || len(ValidateSynthetic(graph)) == 0 {
		t.Fatalf("synthetic graph executed Music on Hold: %+v", result)
	}
	for _, config := range []string{`{"seconds":1}`, `{"seconds":2.0}`, `{"seconds":2,"prompt":"custom"}`} {
		graph.Nodes[2].Config = json.RawMessage(config)
		if issues := ValidateVoiceGraph(graph); len(issues) != 1 || issues[0].Code != "unsupported_voice_config" {
			t.Fatalf("Music on Hold accepted %s: %+v", config, issues)
		}
	}
}

func TestLocalMenuSecondChoiceIsSemanticAndExplicit(t *testing.T) {
	graph := localVoiceEffectGraph()
	input := PreviewInput{Graph: graph, VoiceEffects: true, VoiceOutcomes: map[string]VoiceOutcome{"prompt": VoicePlayed, "key": VoiceAlternative}}
	if result := Preview(context.Background(), input); result.Status != "invalid_input" {
		t.Fatalf("legacy menu accepted an alternative outcome: %+v", result)
	}
	graph.Nodes[3].Config = json.RawMessage(`{"digits":["1","2"]}`)
	graph.Nodes[3].Exits["digit:2"] = "alternative"
	graph.Nodes = append(graph.Nodes, Node{ID: "alternative", Kind: "disconnect"})
	input.Graph = graph
	result := Preview(context.Background(), input)
	if result.Status != "completed" || result.NodeID != "alternative" || result.Trace[2].Exit != "alternative" {
		t.Fatalf("alternative did not select its own branch: %+v", result)
	}
	delete(input.VoiceOutcomes, "key")
	pending := Preview(context.Background(), input)
	if pending.Status != VoiceEffectPending || pending.PendingVoiceEffect == nil ||
		!pending.PendingVoiceEffect.TwoChoices || pending.PendingVoiceEffect.Digit != "1" {
		t.Fatalf("unexpected two-choice native plan: %+v", pending)
	}
	for _, config := range []string{`{"digits":["2","1"]}`, `{"digits":["1","2","3"]}`, `{"digit":"1","digits":null}`, `{"digits":[1,2]}`} {
		graph.Nodes[3].Config = json.RawMessage(config)
		if issues := ValidateVoiceGraph(graph); len(issues) != 1 || issues[0].Code != "unsupported_voice_config" {
			t.Fatalf("Menu accepted %s: %+v", config, issues)
		}
	}
}

func TestLocalVoicemailRequiresVerifiedCueAndProducesOnlyAPlan(t *testing.T) {
	graph := Graph{Revision: "recording", Channel: "voice", Role: "standard", Nodes: []Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "cue"}},
		{ID: "cue", Kind: VoiceAudio, Config: json.RawMessage(`{}`), Exits: map[string]string{"next": "record"}},
		{ID: "record", Kind: VoiceVoicemail, Config: json.RawMessage(`{"queueId":"` + fixtureQueue + `"}`)},
	}}
	if issues := ValidateVoiceGraph(graph); len(issues) != 0 || len(ValidateSynthetic(graph)) == 0 {
		t.Fatalf("Voicemail did not require the native publisher: %+v", issues)
	}
	targets := VoiceQueueTargets(graph)
	if !slices.Equal(targets, []QueueTarget{{NodeID: "record", QueueID: fixtureQueue, Kind: VoiceVoicemail}}) {
		t.Fatalf("Voicemail queue missing from publication checks: %+v", targets)
	}
	ctx := context.Background()
	input := PreviewInput{Graph: graph, VoiceEffects: true}
	if result := Preview(ctx, input); result.PendingVoiceEffect == nil || result.PendingVoiceEffect.Kind != VoiceAudio {
		t.Fatalf("recording preceded its cue: %+v", result)
	}
	input.VoiceOutcomes = map[string]VoiceOutcome{"cue": VoicePlayed}
	pending := Preview(ctx, input)
	if pending.Status != VoiceEffectPending || pending.PendingVoiceEffect == nil ||
		*pending.PendingVoiceEffect != (VoiceEffect{NodeID: "record", Kind: VoiceVoicemail, QueueID: fixtureQueue,
			Capture: 3 * time.Second, Timeout: 6 * time.Second}) {
		t.Fatalf("unexpected voicemail effect: %+v", pending)
	}
	input.VoiceOutcomes["record"] = VoiceRecorded
	result := Preview(ctx, input)
	if result.Status != VoicemailPlanned || result.VoicemailQueueID != fixtureQueue || result.PendingVoiceEffect != nil ||
		result.EnqueueQueueID != "" || result.Trace[2].Exit != "recorded" {
		t.Fatalf("voicemail returned the wrong terminal result: %+v", result)
	}
	delete(input.VoiceOutcomes, "cue")
	if result := Preview(ctx, input); result.Status != "invalid_input" || result.VoicemailQueueID != "" {
		t.Fatalf("unsolicited recording outcome bypassed its cue: %+v", result)
	}
	graph.Nodes[0].Exits["next"] = "branch"
	graph.Nodes = append(graph.Nodes, Node{ID: "branch", Kind: "condition",
		Config: json.RawMessage(`{"branches":[{"exit":"branch:cue","literal":true}]}`),
		Exits:  map[string]string{"branch:cue": "cue", "otherwise": "record"}})
	if issues := ValidateVoiceGraph(graph); len(issues) != 1 || issues[0].Code != "voicemail_audio_required" {
		t.Fatalf("voicemail accepted a parallel path bypassing audio: %+v", issues)
	}
}
