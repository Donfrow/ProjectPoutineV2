package workflow

import (
	"context"
	"testing"
)

func TestRehearsalPinsCalendarAndSeparatesReviewFromLivePlayback(t *testing.T) {
	g := localVoiceEffectGraph()
	g.Nodes[0].Exits["next"] = "check"
	node := scheduleTestNode("UTC", "[]")
	node.Exits = map[string]string{"open": "prompt", "closed": "timeout", "otherwise": "timeout"}
	g.Nodes = append(g.Nodes, node)
	digest, err := Digest(g)
	if err != nil || !Rehearsable(g) {
		t.Fatalf("invalid test graph %v %v", err, ValidateVoiceGraph(g))
	}
	run := func(open bool, ack map[string]VoiceOutcome) PreviewResult {
		return Rehearse(context.Background(), g, digest, open, ack)
	}
	if got := run(false, nil); got.Status != "completed" || got.Trace[1].Exit != "closed" {
		t.Fatal("closed schedule offered a prompt")
	}
	if got := run(true, nil); got.Status != VoiceEffectPending || got.NodeID != "prompt" {
		t.Fatal("missing review checkpoint")
	}
	if got := run(true, map[string]VoiceOutcome{"prompt": VoicePlayed}); got.Status != "invalid_input" {
		t.Fatal("simulated playback was accepted")
	}
	if got := run(true, map[string]VoiceOutcome{"prompt": VoiceReviewed, "key": VoiceChosen}); got.Status != EnqueuePlanned || got.EnqueueQueueID != fixtureQueue {
		t.Fatal("rehearsal did not reach queue plan")
	}
	if effect := (VoiceEffect{Kind: VoiceAudio}).exit(VoiceReviewed); effect != "" {
		t.Fatal("review cannot authorize live playback")
	}
	g.Nodes[0].Exits["next"] = "prompt"
	g.Nodes = g.Nodes[:len(g.Nodes)-1]
	if Rehearsable(g) {
		t.Fatal("missing schedule binding accepted")
	}
}
