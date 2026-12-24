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
		"interaction.voice_end_requested", "interaction.callback_converted",
		"interaction.callback_deferred", "interaction.callback_exhausted",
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

func TestCallbackQueuedRequiresInitialRevision(t *testing.T) {
	event := Event{
		Version:       1,
		EventID:       "10000000-0000-4000-8000-000000000001",
		TenantID:      "10000000-0000-4000-8000-000000000002",
		InteractionID: "10000000-0000-4000-8000-000000000003",
		OccurredAt:    time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		Kind:          "interaction.callback_queued",
		Revision:      1,
	}
	if !event.valid() {
		t.Fatal("new callback task history must accept its initial revision")
	}
	event.Revision = 2
	if event.valid() {
		t.Fatal("callback task history must reject another creation revision")
	}
}

func TestCallbackDeferralResolutionRequiresPriorDeferral(t *testing.T) {
	event := Event{
		Version: 1, EventID: "10000000-0000-4000-8000-000000000001",
		TenantID: "10000000-0000-4000-8000-000000000002", InteractionID: "10000000-0000-4000-8000-000000000003",
		OccurredAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	}
	for _, kind := range []string{"interaction.callback_resumed", "interaction.callback_deferred_cancelled", "interaction.callback_cancelled",
		"interaction.callback_platform_fault_deferred", "interaction.callback_platform_exhausted"} {
		event.Kind = kind
		for _, revision := range []int64{1, 2, 3, 4} {
			event.Revision = revision
			if event.valid() != (revision > 2) {
				t.Errorf("%s revision %d was classified incorrectly", kind, revision)
			}
		}
	}
}
