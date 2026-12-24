package voicewire

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPlatformPreflightAcknowledgmentRejectsAuthorityAndNonCanonicalResults(t *testing.T) {
	observedAt := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	occurredAt, dueAt := observedAt.Add(time.Second), observedAt.Add(5*time.Minute+time.Second)
	result := CallbackPlatformFaultOutcome{Outcome: "stored", FaultCount: 1, State: "callback_deferred", Revision: 5,
		OccurredAt: &occurredAt, DueAt: &dueAt}
	marshal := func(value any) []byte {
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return append(body, '\n')
	}
	correct := marshal(result)
	if outcome, err := decodeCallbackPlatformPreflightAcknowledgment(correct, observedAt); err != nil || outcome.Outcome != "stored" {
		t.Fatal("exact committed result was refused")
	}
	result.Outcome = "replayed"
	if outcome, err := decodeCallbackPlatformPreflightAcknowledgment(marshal(result), observedAt); err != nil || outcome.Outcome != "replayed" {
		t.Fatal("exact replay result was refused")
	}
	result.State = "callback_reserved"
	for _, body := range [][]byte{
		correct[:len(correct)-1],
		marshal(result),
		marshal(CallbackStationClaimV2Response{Outcome: "stored", IssuedAt: &occurredAt, Deadline: &dueAt}),
	} {
		if _, err := decodeCallbackPlatformPreflightAcknowledgment(body, observedAt); err == nil {
			t.Fatal("invalid platform preflight result was accepted")
		}
	}
	if _, err := decodeCallbackPlatformPreflightAcknowledgment(correct, occurredAt.Add(time.Microsecond)); err == nil {
		t.Fatal("result predating observation was accepted")
	}
}
