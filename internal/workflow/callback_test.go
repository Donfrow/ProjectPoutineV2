package workflow

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func callbackGraph() Graph {
	return Graph{Revision: "callback", Channel: "voice", Role: "standard", Nodes: []Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "prepare"}},
		{ID: "prepare", Kind: "setVariable", Config: json.RawMessage(`{"variable":"amount","value":9223372036854775807}`),
			Exits: map[string]string{"next": "confirm"}},
		{ID: "confirm", Kind: VoiceMenu, Config: json.RawMessage(`{"digit":"1"}`),
			Exits: map[string]string{"digit:1": "callback", "noInput": "fallback", "error": "fallback"}},
		{ID: "callback", Kind: VoiceCallback, Config: json.RawMessage(`{"queueId":"` + fixtureQueue + `"}`),
			Exits: map[string]string{"failure": "fallback"}},
		{ID: "fallback", Kind: "enqueue", Config: json.RawMessage(`{"queueId":"` + fixtureQueue + `"}`)},
	}}
}

func TestVoiceCallbackUsesExactMenuAndPrivateVariableSnapshot(t *testing.T) {
	graph := callbackGraph()
	if issues := ValidateVoiceGraph(graph); len(issues) != 0 || len(ValidateSynthetic(graph)) == 0 {
		t.Fatalf("callback did not require the live publisher: %+v", issues)
	}
	if targets := VoiceQueueTargets(graph); !slices.Equal(targets, []QueueTarget{
		{NodeID: "callback", QueueID: fixtureQueue, Kind: VoiceCallback},
		{NodeID: "fallback", QueueID: fixtureQueue, Kind: "enqueue"},
	}) {
		t.Fatalf("publication queue check missed callback or fallback: %+v", targets)
	}
	input := PreviewInput{Graph: graph, VoiceEffects: true,
		Variables:            map[string]json.RawMessage{"credential": json.RawMessage(`"synthetic-secret"`), "enabled": json.RawMessage(`true`)},
		VoiceSecureVariables: map[string]string{"credential": "scalar"},
	}
	ctx := context.Background()
	pending := Preview(ctx, input)
	if pending.Status != VoiceEffectPending || pending.PendingVoiceEffect == nil ||
		pending.PendingVoiceEffect.NodeID != "confirm" || pending.PendingVoiceEffect.CallbackQueueID != fixtureQueue {
		t.Fatalf("could not identify the exact confirmation menu before input: %+v", pending)
	}
	for _, outcome := range []VoiceOutcome{VoiceInvalid, VoiceNoInput} {
		input.VoiceOutcomes = map[string]VoiceOutcome{"confirm": outcome}
		if result := Preview(ctx, input); result.Status != EnqueuePlanned || result.CallbackQueueID != "" {
			t.Fatalf("non-confirming result %q reached callback: %+v", outcome, result)
		}
	}
	input.VoiceOutcomes = map[string]VoiceOutcome{"confirm": VoiceChosen}
	result := Preview(ctx, input)
	if result.Status != CallbackPlanned || result.CallbackQueueID != fixtureQueue || result.CallbackMenuNodeID != "confirm" ||
		result.Trace[3].Exit != "confirmed" {
		t.Fatalf("wrong callback confirmation result: %+v", result)
	}
	if vars := result.CallbackVariables; len(vars) != 3 || string(vars["amount"]) != "9223372036854775807" ||
		string(vars["enabled"]) != "true" || string(vars["credential"]) != `{"kind":"scalar","secure":true}` {
		t.Fatal("callback snapshot lost precision or retained a secure value")
	}
	projected, err := json.Marshal(result)
	if err != nil || strings.Contains(string(projected), "credential") || strings.Contains(string(projected), fixtureQueue) ||
		strings.Contains(string(projected), "9223372036854775807") {
		t.Fatal("callback snapshot or target leaked in the public preview result")
	}
	input.VoiceOutcomes["foreign"] = VoiceChosen
	if result := Preview(ctx, input); result.Status != "invalid_input" || result.CallbackQueueID != "" || result.CallbackVariables != nil {
		t.Fatal("mismatched native outcome produced a callback plan")
	}
	delete(input.VoiceOutcomes, "foreign")
	input.CallbackFailed = true
	result = Preview(ctx, input)
	if result.Status != EnqueuePlanned || result.EnqueueQueueID != fixtureQueue || result.Trace[3].Exit != "failure" ||
		result.CallbackQueueID != "" || result.CallbackVariables != nil {
		t.Fatalf("business denial did not follow the pinned failure exit: %+v", result)
	}
}

func TestVoiceCallbackGraphRejectsUnsafeBranches(t *testing.T) {
	for _, test := range []struct {
		name, code string
		change     func(*Graph)
	}{
		{"alternate confirmation", "callback_confirmation_required", func(g *Graph) {
			g.Nodes[2].Exits["noInput"] = "callback"
		}},
		{"two-choice confirmation", "callback_confirmation_required", func(g *Graph) {
			g.Nodes[2].Config = json.RawMessage(`{"digits":["1","2"]}`)
			g.Nodes[2].Exits["digit:2"] = "fallback"
		}},
		{"alternate no-input fallback", "callback_failure_enqueue_required", func(g *Graph) {
			g.Nodes[2].Exits["noInput"] = "stop"
			g.Nodes = append(g.Nodes, Node{ID: "stop", Kind: "disconnect"})
		}},
		{"cross-queue failure", "callback_failure_enqueue_required", func(g *Graph) {
			g.Nodes[4].Config = json.RawMessage(`{"queueId":"11111111-2222-3333-4444-555555555555"}`)
		}},
		{"missing failure", "callback_failure_enqueue_required", func(g *Graph) {
			g.Nodes[3].Exits = nil
		}},
		{"arbitrary destination", "unsupported_voice_config", func(g *Graph) {
			g.Nodes[3].Config = json.RawMessage(`{"queueId":"` + fixtureQueue + `","number":"12345"}`)
		}},
		{"mixed voicemail", "callback_voicemail_mixed", func(g *Graph) {
			g.Nodes[2].Exits["noInput"] = "cue"
			g.Nodes = append(g.Nodes, Node{ID: "cue", Kind: VoiceAudio, Config: json.RawMessage(`{}`), Exits: map[string]string{"next": "record"}},
				Node{ID: "record", Kind: VoiceVoicemail, Config: json.RawMessage(`{"queueId":"` + fixtureQueue + `"}`)})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			graph := callbackGraph()
			test.change(&graph)
			issues := ValidateVoiceGraph(graph)
			if len(issues) != 1 || issues[0].Code != test.code {
				t.Fatalf("expected %s, got %+v", test.code, issues)
			}
		})
	}
}

func TestMixedVoiceBranches(t *testing.T) {
	newGraph := func() Graph {
		g := callbackGraph()
		g.Nodes[0].Exits["next"] = "choose"
		g.Nodes = append(g.Nodes,
			Node{ID: "choose", Kind: VoiceMenu, Config: json.RawMessage(`{"digits":["1","2"]}`),
				Exits: map[string]string{"digit:1": "prepare", "digit:2": "cue", "noInput": "fallback", "error": "fallback"}},
			Node{ID: "cue", Kind: VoiceAudio, Config: json.RawMessage(`{}`), Exits: map[string]string{"next": "mail"}},
			Node{ID: "mail", Kind: VoiceVoicemail, Config: g.Nodes[4].Config})
		return g
	}
	g := newGraph()
	if !MixedVoice(g) || len(ValidateBookedVoiceGraph(g)) == 0 || len(ValidateSynthetic(g)) == 0 {
		t.Fatal("mixed voice must use standard voice publication")
	}
	input := PreviewInput{Graph: g, VoiceEffects: true, VoiceOutcomes: map[string]VoiceOutcome{"choose": VoiceChosen}}
	if p := Preview(t.Context(), input); p.Status != VoiceEffectPending || p.PendingVoiceEffect.NodeID != "confirm" ||
		p.PendingVoiceEffect.CallbackQueueID != fixtureQueue || p.CallbackQueueID != "" {
		t.Fatalf("confirmation required before conversion: %+v", p)
	}
	input.VoiceOutcomes["confirm"] = VoiceChosen
	input.CallbackFailed = true
	if p := Preview(t.Context(), input); p.Status != EnqueuePlanned || p.EnqueueQueueID != fixtureQueue {
		t.Fatalf("denied conversion must preserve queue position: %+v", p)
	}
	input.CallbackFailed = false
	input.VoiceOutcomes = map[string]VoiceOutcome{"choose": VoiceAlternative, "cue": VoicePlayed, "mail": VoiceRecorded}
	if p := Preview(t.Context(), input); p.Status != VoicemailPlanned || p.VoicemailQueueID != fixtureQueue {
		t.Fatalf("voicemail branch: %+v", p)
	}
	input.VoiceOutcomes["confirm"] = VoiceChosen
	if p := Preview(t.Context(), input); p.Status != "invalid_input" || p.CallbackQueueID != "" || p.VoicemailQueueID != "" {
		t.Fatalf("cross-branch confirmation: %+v", p)
	}
	for name, change := range map[string]func(Graph){
		"other mailbox queue": func(g Graph) {
			g.Nodes[7].Config = json.RawMessage(`{"queueId":"11111111-2222-3333-4444-555555555555"}`)
		},
		"ungreeted mailbox":  func(g Graph) { g.Nodes[5].Exits["digit:2"] = "mail" },
		"implicit voicemail": func(g Graph) { g.Nodes[5].Exits["noInput"] = "cue" },
		"booked callback": func(g Graph) {
			g.Nodes[3].Config = json.RawMessage(`{"queueId":"` + fixtureQueue + `","callAtVariable":"when"}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGraph()
			change(g)
			if len(ValidateVoiceGraph(g)) == 0 || len(ValidateBookedVoiceGraph(g)) == 0 {
				t.Fatal("accepted an unsafe mixed voice graph")
			}
		})
	}
}
