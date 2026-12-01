package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestESLProjectsOnlyStationDigestAndExactBridgePair(t *testing.T) {
	code := strings.Repeat("a", 32)
	park := strings.ReplaceAll(strings.ReplaceAll(testESLCallEvent("CHANNEL_PARK"), "7002", "7004"), eslObservationID, eslStationID)
	digest, _ := voicewire.StationDigest(code)
	event, err := decodeESLEvent([]byte(eslAdd(park, `"`+stationHeader+`":"`+code+`"`)))
	if err != nil || event.Kind != "station" || event.TokenDigest != digest || !event.Admission {
		t.Fatalf("station event: %+v, %v", event, err)
	}
	ambiguous := eslAdd(park, `"`+stationHeader+`":"`+code+`","`+stationHeader+`-1":"conflicting"`)
	event, err = decodeESLEvent([]byte(ambiguous))
	if err != nil || event.Kind != "" {
		t.Fatal("duplicate station capability entered routing")
	}
	bridge := eslAdd(testESLCallEvent("CHANNEL_BRIDGE"), `"Bridge-A-Unique-ID":"`+testLegID+`","Bridge-B-Unique-ID":"`+testCore+`"`)
	event, err = decodeESLEvent([]byte(bridge))
	if err != nil || event.Kind != "bridged" || event.LegID != testLegID || event.PeerID != testCore {
		t.Fatalf("bridge proof: %+v, %v", event, err)
	}
	unbridge := testESLCallEvent("CHANNEL_UNBRIDGE")
	event, err = decodeESLEvent([]byte(unbridge))
	if err != nil || event.Kind != "unbridged" || event.LegID != testLegID || event.PeerID != "" {
		t.Fatalf("single-leg unbridge: %+v, %v", event, err)
	}
}

func TestDispatchPersistsBeforeUnknownSwitchWriteAndProof(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Microsecond)
	spool, err := loadDeliverySpool(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.open(testCoreID, now); err != nil {
		t.Fatal(err)
	}
	digest, _ := voicewire.StationDigest(strings.Repeat("a", 32))
	for _, event := range []observationEvent{
		{Kind: "park", CoreID: testCore, LegID: testLeg(1), At: now},
		{Kind: "station", CoreID: testCore, LegID: testLeg(2), At: now, TokenDigest: digest},
	} {
		if err := spool.observe(event, now); err != nil {
			t.Fatal(err)
		}
	}
	command := voicewire.BridgeCommand{Attempt: newCore, Observation: spool.state.Active.Observation,
		Core: testCore, Caller: testLeg(1), Station: testLeg(2), Deadline: now.Add(5 * time.Second)}
	writes := 0
	write := func() error {
		writes++
		reopened, err := loadDeliverySpool(dir)
		if err != nil || len(reopened.state.Dispatches) != 1 || reopened.state.Dispatches[0].Command.Attempt != command.Attempt {
			t.Fatalf("switch write preceded durable intent: %v", err)
		}
		return errors.New("unknown switch write result")
	}
	for range 2 {
		if err := spool.dispatchBridge(command, now, write); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 1 {
		t.Fatalf("durable bridge write count = %d, want one", writes)
	}
	if err := spool.observe(observationEvent{Kind: "bridged", CoreID: testCore, LegID: testLeg(1),
		PeerID: testLeg(3), At: now.Add(time.Millisecond)}, now); err != nil {
		t.Fatal(err)
	}
	for _, event := range spool.state.Pending {
		if event.Kind == "bridged" {
			t.Fatal("different station leg satisfied a dispatch")
		}
	}
	proof := observationEvent{Kind: "bridged", CoreID: testCore, LegID: testLeg(1), PeerID: testLeg(2), At: now.Add(time.Millisecond)}
	if err := spool.observe(proof, now); err != nil {
		t.Fatal(err)
	}
	if event := spool.state.Pending[len(spool.state.Pending)-1]; event.Kind != "bridged" || event.Peer != proof.PeerID {
		t.Fatalf("did not persist exact switch bridge proof: %+v", event)
	}
	if claim, ok := spool.endClaim(now); !ok || claim.Core != command.Core || claim.Observation != command.Observation {
		t.Fatalf("verified connection did not permit an end claim: %+v", claim)
	}
	if err := spool.retire(now.Add(2 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, ok := spool.endClaim(now); ok {
		t.Fatal("retired observation still allowed an end claim")
	}
	if err := spool.dispatchBridge(command, now, write); err != nil || writes != 1 {
		t.Fatalf("retired generation issued a bridge: writes=%d err=%v", writes, err)
	}
}
