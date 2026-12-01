package history

import (
	"testing"
	"time"
)

func TestRoutingOutcomeRequiresAnAdmittedInteraction(t *testing.T) {
	event := Event{
		Version:       1,
		EventID:       "10000000-0000-4000-8000-000000000001",
		TenantID:      "10000000-0000-4000-8000-000000000002",
		InteractionID: "10000000-0000-4000-8000-000000000003",
		OccurredAt:    time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	}
	for _, kind := range []string{
		"interaction.abandoned", "interaction.voice_timed_out", "interaction.interrupted", "interaction.voice_end_unknown",
		"interaction.voice_connect_requested", "interaction.voice_bridged", "interaction.voice_connect_failed", "interaction.voice_wrap_unconfirmed",
		"interaction.voice_end_requested",
	} {
		t.Run(kind, func(t *testing.T) {
			event.Kind = kind
			for _, revision := range []int64{1, 2, 3} {
				event.Revision = revision
				if got, want := event.valid(), revision > 1; got != want {
					t.Errorf("revision %d: valid = %t, want %t", revision, got, want)
				}
			}
		})
	}
}
