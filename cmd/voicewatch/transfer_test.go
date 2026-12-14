package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestESLTransferParkRequiresPrivateContextAndMarker(t *testing.T) {
	native := strings.NewReplacer("voice-switch", eslTransferContext, "7002", eslTransferDestination,
		eslObservationID, eslTransferID).Replace(testESLCallEvent("CHANNEL_PARK"))
	e, err := decodeESLEvent([]byte(native))
	if err != nil || e.Kind != "repark" || !e.Admission {
		t.Fatalf("private caller park was not observed: %+v %v", e, err)
	}
	for _, wrong := range []string{
		strings.Replace(native, eslTransferContext, "voice-switch", 1),
		strings.Replace(native, eslTransferID, eslAdmissionID, 1),
		strings.Replace(native, "inbound", "outbound", 1),
	} {
		if e, err := decodeESLEvent([]byte(wrong)); err != nil || e.Kind != "" {
			t.Fatalf("unscoped transfer park entered delivery: %+v %v", e, err)
		}
	}
}

func TestTransferDispatchAndReleaseAllowOneSecondBridge(t *testing.T) {
	for _, stationFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "station first", false: "park first"}[stationFirst], func(t *testing.T) {
			spool, source, now := endFixture(t)
			spool.state.Dispatches = []bridgeDispatch{{Command: source.BridgeCommand, At: now.Add(-time.Millisecond)}}
			if err := spool.acknowledge(voicewire.Receipt{ID: spool.state.Active.ID(), Outcome: "accepted"}); err != nil {
				t.Fatal(err)
			}
			command := voicewire.TransferCommand{BridgeCommand: source.BridgeCommand, Request: source.Request}
			writes := 0
			write := func() error {
				writes++
				other, err := loadDeliverySpool(spool.dir)
				if err != nil || len(other.state.TransferDispatches) != 1 ||
					other.state.TransferDispatches[0].Command.Request != command.Request {
					t.Fatalf("transfer write lacked matching persisted intent: %v", err)
				}
				return errors.New("unknown switch write result")
			}
			for range 2 {
				if err := spool.dispatchTransfer(command, now, write); err != nil {
					t.Fatal(err)
				}
			}
			if writes != 1 || spool.eligibleEnd(source, now) {
				t.Fatalf("transfer permitted another write or concurrent End, writes=%d", writes)
			}
			park := observationEvent{Kind: "repark", CoreID: command.Core, LegID: command.Caller, At: now.Add(time.Millisecond)}
			station := observationEvent{Kind: "station_end", CoreID: command.Core, LegID: command.Station,
				At: now.Add(-2 * time.Millisecond), TransferMarker: command.Request}
			quiet := func(observation observationEvent) {
				t.Helper()
				if err := spool.observe(observation, now); err != nil {
					t.Fatal(err)
				}
			}
			prewrite := park
			prewrite.At = now.Add(-time.Millisecond)
			quiet(prewrite)
			wrong := station
			wrong.LegID = testLeg(7)
			quiet(wrong)
			wrong = station
			wrong.TransferMarker = testLeg(8)
			quiet(wrong)
			first, second := park, station
			if stationFirst {
				first, second = second, first
			}
			quiet(first)
			if e, _ := spool.next(); e.Kind == "transfer_released" {
				t.Fatal("one native fact proved release")
			}
			if spool.parked[command.Caller].transfer != "" {
				t.Fatal("destination park exposed before two native facts")
			}
			quiet(second)
			quiet(second)
			e, _ := spool.next()
			if e.Kind != "transfer_released" || e.Transfer != command.Request || e.Leg != command.Caller ||
				e.Peer != command.Station || !e.At.Equal(park.At) || spool.parked[command.Caller].transfer != "" {
				t.Fatalf("unexpected combined release or early activation: %+v", e)
			}
			if err := spool.acknowledge(voicewire.Receipt{ID: e.ID(), Outcome: "accepted"}); err != nil {
				t.Fatal(err)
			}
			quiet(observationEvent{Kind: "unbridged", CoreID: command.Core, LegID: command.Caller, PeerID: command.Station, At: now})
			target := source.BridgeCommand
			target.Attempt, target.Station, target.Transfer = testLeg(6), testLeg(3), command.Request
			target.Deadline = now.Add(4 * time.Second)
			nativeUntil := spool.state.TransferDispatches[0].NativeUntil
			target.NativeDeadline = &nativeUntil
			digest, _ := voicewire.StationDigest(strings.Repeat("a", 32))
			quiet(observationEvent{Kind: "station", CoreID: command.Core, LegID: target.Station, At: now, TokenDigest: digest})
			targetWrites := 0
			for range 2 {
				if err := spool.dispatchBridge(target, now, func() error { targetWrites++; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			if targetWrites != 1 {
				t.Fatalf("target bridge writes=%d, want one", targetWrites)
			}
			quiet(observationEvent{Kind: "bridged", CoreID: command.Core, LegID: command.Caller, PeerID: target.Station, At: now.Add(4 * time.Millisecond)})
			quiet(observationEvent{Kind: "unbridged", CoreID: command.Core, LegID: command.Caller, At: now})
			e, _ = spool.next()
			if e.Kind != "transfer_bridged" || e.Transfer != command.Request || e.Peer != target.Station ||
				!spool.eligibleEnd(voicewire.EndCommand{BridgeCommand: target, Request: testLeg(8)}, now) {
				t.Fatalf("destination proof did not establish the exact replacement pair: %+v", e)
			}
		})
	}
}

func TestCallerEndWinsQueuedTransferReleaseAndPreventsStaging(t *testing.T) {
	spool, source, now := endFixture(t)
	if err := spool.acknowledge(voicewire.Receipt{ID: spool.state.Active.ID(), Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	command := voicewire.TransferCommand{BridgeCommand: source.BridgeCommand, Request: source.Request}
	if err := spool.dispatchTransfer(command, now, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, event := range []observationEvent{
		{Kind: "repark", CoreID: command.Core, LegID: command.Caller, At: now.Add(time.Millisecond)},
		{Kind: "station_end", CoreID: command.Core, LegID: command.Station, At: now.Add(2 * time.Millisecond), TransferMarker: command.Request},
		{Kind: "hangup", CoreID: command.Core, LegID: command.Caller, At: now.Add(3 * time.Millisecond), EndReason: "caller_hangup"},
	} {
		if err := spool.observe(event, now); err != nil {
			t.Fatal(err)
		}
	}
	first, _ := spool.next()
	if first.Kind != "end" {
		t.Fatalf("caller End did not outrank release: %+v", first)
	}
	if err := spool.acknowledge(voicewire.Receipt{ID: first.ID(), Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	release, _ := spool.next()
	if release.Kind != "transfer_released" {
		t.Fatalf("expected retained release fact: %+v", release)
	}
	if err := spool.acknowledge(voicewire.Receipt{ID: release.ID(), Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	if spool.parked[command.Caller].transfer != "" {
		t.Fatal("an already-ended caller was staged for the destination")
	}
}
