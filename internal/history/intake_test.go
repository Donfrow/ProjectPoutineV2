package history

import (
	"testing"
	"time"
)

func TestIntakeObservationRevision(t *testing.T) {
	event := Event{
		Version: 1, EventID: "10000000-0000-4000-8000-000000000001",
		TenantID: "10000000-0000-4000-8000-000000000002", InteractionID: "10000000-0000-4000-8000-000000000003",
		OccurredAt: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	}
	for kind, want := range map[string]int64{"task.received": 0, "interaction.enqueued": 1} {
		event.Kind = kind
		for revision := int64(-1); revision <= 2; revision++ {
			event.Revision = revision
			if event.valid() != (revision == want) {
				t.Errorf("%s accepted the wrong revision range at %d", kind, revision)
			}
		}
	}
}
