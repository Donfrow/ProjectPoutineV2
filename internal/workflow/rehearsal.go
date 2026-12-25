package workflow

import "context"

// VoiceReviewed records an explicit human review in a rehearsal. The native
// VoiceEffect.exit deliberately refuses this as proof of live playback.
const VoiceReviewed VoiceOutcome = "reviewed"

// A single cue and schedule make the selected resource bindings unambiguous.
// Rehearsal accepts no secure inputs, external effects or callback requests.
func Rehearsable(graph Graph) bool {
	if len(ValidateVoiceGraph(graph)) != 0 {
		return false
	}
	schedules, audio := 0, 0
	for _, n := range graph.Nodes {
		switch n.Kind {
		case "start", "disconnect", VoiceMenu, "enqueue":
		case "schedule":
			schedules++
		case VoiceAudio:
			audio++
		default:
			return false
		}
	}
	return schedules == 1 && audio == 1
}

// Rehearse interprets the immutable publication with the decision captured at
// admission. A redelivery reuses saved outcomes without issuing any effects.
func Rehearse(ctx context.Context, graph Graph, digest string, open bool, outcomes map[string]VoiceOutcome) PreviewResult {
	if !Rehearsable(graph) {
		return PreviewResult{Status: "invalid_graph"}
	}
	return Preview(ctx, PreviewInput{Graph: graph, ExpectedDigest: digest, VoiceEffects: true,
		VoiceOutcomes: outcomes, rehearsalOpen: &open})
}
