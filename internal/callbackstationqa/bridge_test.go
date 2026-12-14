//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestBridgeFactRequiresExactPairAndCommitBeforeOriginalCutoff(t *testing.T) {
	scope := BridgeScope{Generation: testGeneration, Attempt: testAttempt, Station: testChannel,
		Recipient: otherChannel, Deadline: time.UnixMicro(1500)}
	const parkSequence = 10
	stationCommit := time.UnixMicro(1200)
	event := nativeEvent{Name: "CHANNEL_BRIDGE", Channel: testChannel, First: testChannel, Second: otherChannel,
		Attempt: testAttempt, Generation: testGeneration, BridgeAttempt: testAttempt, BridgeCommitUTC: "1400", Sequence: "11", At: "1399"}
	fact, err := event.bridgeFact(scope, parkSequence, stationCommit)
	if err != nil || fact.Sequence != 11 || fact.At.UnixMicro() != 1400 {
		t.Fatal("exact native bridge did not preserve the commitment timestamp ahead of cached event time")
	}
	for _, change := range []func(*nativeEvent){
		func(e *nativeEvent) { e.First, e.Second = e.Second, e.First },
		func(e *nativeEvent) { e.Channel = otherChannel },
		func(e *nativeEvent) { e.Generation = testAttempt },
		func(e *nativeEvent) { e.BridgeAttempt = testGeneration },
		func(e *nativeEvent) { e.Sequence = "10" },
		func(e *nativeEvent) { e.BridgeCommitUTC, e.At = "1500", "1510" },
		func(e *nativeEvent) { e.BridgeCommitUTC = "1199" },
		func(e *nativeEvent) { e.BridgeCommitUTC = "invalid" },
	} {
		changed := event
		change(&changed)
		if _, err := changed.bridgeFact(scope, parkSequence, stationCommit); err == nil {
			t.Fatal("mismatched native bridge commitment was accepted")
		}
	}
}

func TestRecipientParkOrdersExactEventsByNativeSequence(t *testing.T) {
	reader, writer := net.Pipe()
	t.Cleanup(func() { _ = reader.Close() })
	t.Cleanup(func() { _ = writer.Close() })
	scope := BridgeScope{Attempt: testAttempt, Station: testChannel, Recipient: otherChannel, Deadline: time.Now().Add(time.Second)}
	n := Native{boot: testGeneration, watch: reader, reader: bufio.NewReader(reader),
		parked: parkedStation{parkSequence: 4, commit: time.UnixMicro(1200)},
		joined: joinedBridge{scope: scope, confirmed: true, admitted: true}}
	go func() {
		for _, event := range []struct{ name, sequence, at string }{
			{"CHANNEL_ANSWER", "5", "1201"},
			{"CHANNEL_PARK", "6", "1199"},
		} {
			body := fmt.Sprintf(`{"Event-Name":%q,"Event-Sequence":%q,"Event-Date-Timestamp":%q,"Core-UUID":%q,"Unique-ID":%q,"Call-Direction":"outbound","variable_poutine_voice_observer":%q,"variable_poutine_callback_attempt":%q}`,
				event.name, event.sequence, event.at, testGeneration, scope.Recipient, recipientMarker, scope.Attempt)
			_, _ = fmt.Fprintf(writer, "Content-Type: text/event-json\nContent-Length: %d\n\n%s", len(body), body)
		}
	}()
	if err := n.AwaitRecipientPark(context.Background(), scope); err != nil || n.joined.recipientParkSequence != 6 {
		t.Fatalf("exact recipient sequence rejected because of cached event time: %v", err)
	}
}

func TestRecipientWitnessUsesExactNativeOutboundMarkerAndSIPToken(t *testing.T) {
	scope := BridgeScope{Attempt: testAttempt, Station: testChannel, Recipient: otherChannel}
	event := nativeEvent{Channel: otherChannel, CallbackAttempt: testAttempt, RecipientMarker: recipientMarker, Direction: "outbound"}
	if !event.recipient(scope) || !validBranch("z9hG4bK-a.z+Y") {
		t.Fatal("exact native recipient or SIP branch was rejected")
	}
	for _, change := range []func(*nativeEvent){
		func(e *nativeEvent) { e.Channel = testChannel },
		func(e *nativeEvent) { e.Direction = "inbound" },
		func(e *nativeEvent) { e.RecipientMarker = "v2-station" },
		func(e *nativeEvent) { e.CallbackAttempt = testGeneration },
	} {
		changed := event
		change(&changed)
		if changed.recipient(scope) {
			t.Fatal("mismatched native recipient was accepted")
		}
	}
	for _, branch := range []string{"other-branch", "z9hG4bK space", "z9hG4bK\nnew command", "z9hG4bK;a"} {
		if validBranch(branch) {
			t.Fatal("invalid SIP branch was accepted")
		}
	}
}
