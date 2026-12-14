//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/callbackreceipt"
)

func TestReceiptObserverEmitsBridgeBeforeTerminalsArrive(t *testing.T) {
	reader, writer := net.Pipe()
	t.Cleanup(func() { _ = reader.Close() })
	t.Cleanup(func() { _ = writer.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	scope := observerTestScope()
	observer := ReceiptObserver{watch: &Native{watch: reader, reader: bufio.NewReader(reader), boot: scope.SwitchCore}, scope: scope}
	recipient := nativeEvent{Boot: scope.SwitchCore, Channel: scope.Recipient, Direction: "outbound",
		RecipientMarker: recipientMarker, CallbackAttempt: scope.Attempt}
	park, answer, recipientTerminal := recipient, recipient, recipient
	park.Name, park.Sequence = "CHANNEL_PARK", "12"
	answer.Name, answer.Sequence = "CHANNEL_ANSWER", "11"
	recipientTerminal.Name, recipientTerminal.Sequence, recipientTerminal.At = "CHANNEL_HANGUP_COMPLETE", "14", "1099"
	stationTerminal := nativeEvent{Name: "CHANNEL_HANGUP_COMPLETE", Boot: scope.SwitchCore,
		Channel: scope.Station, Context: nativeContext, Attempt: scope.Attempt, Generation: scope.AdapterBoot,
		Sequence: "15", At: "1098"}
	bridge := nativeEvent{Name: "CHANNEL_BRIDGE", Boot: scope.SwitchCore, Channel: scope.Station, Attempt: scope.Attempt,
		Generation: scope.AdapterBoot, First: scope.Station, Second: scope.Recipient, BridgeAttempt: scope.Attempt,
		BridgeCommitUTC: "1100", Sequence: "13", At: "1099"}
	bridgeEmitted := make(chan struct{})
	writerDone := make(chan error, 1)
	go func() {
		for _, event := range []nativeEvent{park, answer, bridge} {
			if err := writeObserverTestEvent(writer, event); err != nil {
				writerDone <- err
				return
			}
		}
		select {
		case <-bridgeEmitted:
		case <-ctx.Done():
			writerDone <- ctx.Err()
			return
		}
		for _, event := range []nativeEvent{recipientTerminal, stationTerminal} {
			if err := writeObserverTestEvent(writer, event); err != nil {
				writerDone <- err
				return
			}
		}
		writerDone <- nil
	}()
	var facts []callbackreceipt.Receipt
	err := observer.Capture(ctx, func(receipt callbackreceipt.Receipt) error {
		facts = append(facts, receipt)
		if len(facts) == 1 && receipt.Kind == "bridge" {
			close(bridgeEmitted)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-writerDone; err != nil {
		t.Fatal(err)
	}
	if len(facts) != 3 || facts[0].Kind != "bridge" || facts[0].At.UnixMicro() != 1100 ||
		facts[1].Kind != "recipient_terminal" || facts[1].At.UnixMicro() != 1099 ||
		facts[2].Kind != "station_terminal" || facts[2].At.UnixMicro() != 1098 {
		t.Fatal("observer lost the exact bridge UTC or cached terminal evidence")
	}
}

func TestReceiptObserverRefusesChangedNativeEvidence(t *testing.T) {
	scope := observerTestScope()
	pair := BridgeScope{Generation: scope.AdapterBoot, Attempt: scope.Attempt, Station: scope.Station, Recipient: scope.Recipient,
		Deadline: scope.Deadline}
	station := nativeEvent{Name: "CHANNEL_HANGUP_COMPLETE", Boot: scope.SwitchCore, Channel: scope.Station,
		Context: nativeContext, Attempt: scope.Attempt, Generation: scope.AdapterBoot, Sequence: "15", At: "1110"}
	for _, change := range []func(*nativeEvent){
		func(e *nativeEvent) { e.Boot = scope.Runtime },
		func(e *nativeEvent) { e.Generation = scope.Runtime },
		func(e *nativeEvent) { e.Context = "voice-switch" },
		func(e *nativeEvent) { e.Sequence = "10" },
	} {
		evidence := receiptObservation{scope: scope, pair: pair}
		changed := station
		change(&changed)
		if err := evidence.observe(changed); err == nil {
			t.Fatal("observer admitted a mismatched exact terminal")
		}
	}
}

func observerTestScope() callbackreceipt.Scope {
	return callbackreceipt.Scope{Tenant: testGeneration, Binding: testGeneration, Observation: testGeneration,
		Runtime: otherChannel, AdapterBoot: testGeneration, SwitchCore: testGeneration, Attempt: testAttempt,
		Station: testChannel, Recipient: otherChannel, TokenDigest: strings.Repeat("a", 64), ParkSequence: 10,
		ParkAt: time.UnixMicro(1000), Deadline: time.UnixMicro(2000)}.Canonical()
}

func writeObserverTestEvent(writer net.Conn, event nativeEvent) error {
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(writer, "Content-Type: text/event-json\nContent-Length: %d\n\n%s", len(body), body)
	return err
}
