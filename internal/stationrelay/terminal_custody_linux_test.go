package stationrelay

import (
	"context"
	"errors"
	"testing"
	"time"
)

const testCustodyRecipient = "ffffffff-ffff-4fff-8fff-ffffffffffff"

func TestStationRelayTerminalCustody(t *testing.T) {
	for _, scenario := range []struct {
		name     string
		modify   func(*nativeFixture, []any, ParkCheckpoint) ([]any, ParkCheckpoint)
		want     []string
		accepted bool
		failEmit bool
		calls    int
	}{
		{name: "recipient then station", want: []string{custodyRecipientKind, custodyStationKind}, accepted: true, calls: 3},
		{name: "station then recipient", want: []string{custodyStationKind, custodyRecipientKind}, accepted: true, calls: 3,
			modify: func(_ *nativeFixture, events []any, anchor ParkCheckpoint) ([]any, ParkCheckpoint) {
				events[5], events[6] = events[6], events[5]
				return events, anchor
			}},
		{name: "first receipt plus EOF", want: []string{custodyRecipientKind}, calls: 3,
			modify: func(_ *nativeFixture, events []any, anchor ParkCheckpoint) ([]any, ParkCheckpoint) {
				return events[:6], anchor
			}},
		{name: "journal rejects first receipt", failEmit: true, calls: 3},
		{name: "independent raw Park mismatch", calls: 2,
			modify: func(_ *nativeFixture, events []any, anchor ParkCheckpoint) ([]any, ParkCheckpoint) {
				anchor.Park.RawAt = anchor.CommitAt
				return events, anchor
			}},
		{name: "terminal before bind", calls: 3,
			modify: func(f *nativeFixture, events []any, anchor ParkCheckpoint) ([]any, ParkCheckpoint) {
				f.parkStatus = f.terminalStatus
				return events, anchor
			}},
		{name: "wrong recipient identity", calls: 3,
			modify: func(f *nativeFixture, events []any, anchor ParkCheckpoint) ([]any, ParkCheckpoint) {
				events[3].(nativeEvent)["Unique-ID"] = f.scope.Generation
				return events, anchor
			}},
		{name: "anchor boot mismatch", calls: 2,
			modify: func(f *nativeFixture, events []any, anchor ParkCheckpoint) ([]any, ParkCheckpoint) {
				anchor.Core = f.scope.Tenant
				return events, anchor
			}},
		{name: "bridge touches B before terminal", calls: 3,
			modify: func(f *nativeFixture, events []any, anchor ParkCheckpoint) ([]any, ParkCheckpoint) {
				events[5] = nativeEvent{"Event-Name": "CHANNEL_BRIDGE", "Core-UUID": f.scope.Core,
					"Bridge-B-Unique-ID": testCustodyRecipient, "Unique-ID": f.scope.Generation}
				return events, anchor
			}},
		{name: "bridge after first persisted receipt", want: []string{custodyRecipientKind}, calls: 3,
			modify: func(f *nativeFixture, events []any, anchor ParkCheckpoint) ([]any, ParkCheckpoint) {
				events[6] = nativeEvent{"Event-Name": "CHANNEL_BRIDGE", "Core-UUID": f.scope.Core,
					"Other-Leg-Unique-ID": testLeg, "Unique-ID": f.scope.Generation}
				return events, anchor
			}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			fixture := newNativeFixture(t)
			scope := fixture.scope
			checkpoint := ParkCheckpoint{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime,
				Core: scope.Core, Generation: scope.Generation, Park: Fact{Leg: testLeg, Sequence: 43, RawAt: fixture.parkAt}, CommitAt: fixture.commitAt}
			recipientEvent := func(kind, sequence string) nativeEvent {
				return nativeEvent{"Event-Name": kind, "Core-UUID": scope.Core, "Unique-ID": testCustodyRecipient,
					"Event-Sequence": sequence, "Event-Date-Timestamp": micros(fixture.terminalAt), "Answer-State": "answered",
					"Call-Direction": "outbound", "variable_poutine_callback_attempt": scope.Attempt,
					"variable_poutine_voice_observer": custodyRecipientMark}
			}
			terminal := recipientEvent("CHANNEL_HANGUP_COMPLETE", "46")
			terminal["Hangup-Cause"] = "NORMAL_CLEARING"
			events := append(fixture.events[:3:3], recipientEvent("CHANNEL_ANSWER", "44"), recipientEvent("CHANNEL_PARK", "45"), terminal, fixture.events[3])
			if scenario.modify != nil {
				events, checkpoint = scenario.modify(fixture, events, checkpoint)
			}
			fixture.events = events
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			var received []TerminalCustodyReceipt
			bound := false
			err := captureTerminalCustody(ctx, scope, fixture.password, testCustodyRecipient, func() {
				fixture.assertConnections(t, 2)
				close(fixture.dispatch)
			}, func(context.Context) (ParkCheckpoint, error) {
				return checkpoint, nil
			}, func() {
				fixture.assertConnections(t, 3)
				bound = true
			}, func(_ context.Context, receipt TerminalCustodyReceipt) error {
				if !bound {
					t.Fatal("custody emitted a terminal before the post-bind signal")
				}
				if scenario.failEmit {
					return errors.New("fixture lost its durable acknowledgment")
				}
				received = append(received, receipt)
				return nil
			}, fixture.dial)
			if (err == nil) != scenario.accepted || len(received) != len(scenario.want) {
				t.Fatalf("unexpected custody outcome with %d receipt(s): %v", len(received), err)
			}
			for index, receipt := range received {
				leg, sequence := testLeg, int64(47)
				if scenario.want[index] == custodyRecipientKind {
					leg, sequence = testCustodyRecipient, 46
				}
				if receipt.Kind != scenario.want[index] || receipt.Park != checkpoint || receipt.Recipient != testCustodyRecipient ||
					receipt.Terminal != (Fact{Leg: leg, Sequence: sequence, RawAt: fixture.terminalAt}) {
					t.Fatal("custody altered the exact Park or terminal facts")
				}
			}
			fixture.assertConnections(t, scenario.calls)
		})
	}
}
