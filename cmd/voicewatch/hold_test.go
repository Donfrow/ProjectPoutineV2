package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestNativeHoldProjectionRequiresProvenSourceAndMarker(t *testing.T) {
	station := strings.NewReplacer("7002", "7004", eslObservationID, eslStationID).Replace(testESLCallEvent("CHANNEL_HOLD"))
	marker := testLeg(6)
	valid := eslAdd(station, `"Event-Calling-Function":"switch_ivr_hold","`+holdMarkerHeader+`":"`+marker+`"`)
	event, err := decodeESLEvent([]byte(valid))
	if err != nil || !event.Admission || event.Kind != "held" || event.LegID != testLegID || event.HoldMarker != marker {
		t.Fatalf("missing direct native Hold proof: %+v %v", event, err)
	}
	for _, wrong := range []string{
		strings.Replace(valid, "switch_ivr_hold", "sofia_handle_sip_i_invite", 1),
		strings.Replace(valid, eslStationID, eslAdmissionID, 1),
		strings.Replace(valid, "7004", "7003", 1),
		eslAdd(valid, `"`+holdMarkerHeader+`":"`+marker+`"`),
	} {
		if event, err := decodeESLEvent([]byte(wrong)); err != nil || event.Kind != "" {
			t.Fatalf("wrong station context, cause or marker entered Hold delivery: %+v %v", event, err)
		}
	}
	resume := strings.NewReplacer("CHANNEL_HOLD", "CHANNEL_UNHOLD", "switch_ivr_hold", "switch_ivr_unhold").Replace(valid)
	if event, err := decodeESLEvent([]byte(resume)); err != nil || event.Kind != "resumed" || event.HoldMarker != marker {
		t.Fatalf("missing direct native Resume proof: %+v %v", event, err)
	}
}

func TestHoldOneShotAndEndRemainBoundToCurrentPair(t *testing.T) {
	spool, end, now := endFixture(t)
	if err := spool.acknowledge(voicewire.Receipt{ID: spool.state.Active.ID(), Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	holding := voicewire.HoldCommand{BridgeCommand: end.BridgeCommand, Request: testLeg(6), Held: true}
	resuming := voicewire.HoldCommand{BridgeCommand: end.BridgeCommand, Request: testLeg(7)}
	writes := 0
	dispatch := func(command voicewire.HoldCommand) {
		t.Helper()
		if err := spool.dispatchHold(command, now, func() error {
			writes++
			stored, err := loadDeliverySpool(spool.dir)
			if err != nil || stored.state.HoldDispatches[len(stored.state.HoldDispatches)-1].Command.Request != command.Request {
				t.Fatalf("native Hold write preceded the journal: %v", err)
			}
			return errors.New("unknown native write")
		}); err != nil {
			t.Fatal(err)
		}
	}
	dispatch(resuming)
	dispatch(holding)
	dispatch(holding)
	dispatch(resuming)
	if writes != 1 || !spool.eligibleEnd(end, now) {
		t.Fatalf("unknown Hold write retried or blocked valid End: writes=%d", writes)
	}
	proof := observationEvent{Kind: "held", CoreID: holding.Core, LegID: holding.Station, At: now.Add(-time.Millisecond), HoldMarker: holding.Request}
	wrong := proof
	wrong.HoldMarker = testLeg(8)
	for _, e := range []observationEvent{wrong, proof, proof} {
		if err := spool.observe(e, now); err != nil {
			t.Fatal(err)
		}
	}
	e, ok := spool.next()
	if !ok || e.Kind != "held" || e.Hold != holding.Request || e.Leg != holding.Caller ||
		e.Peer != holding.Station || !e.At.Equal(proof.At) || len(spool.state.Pending) != 1 {
		t.Fatalf("unknown Hold did not settle from one exact native event: %+v", e)
	}
	transfer := voicewire.TransferCommand{BridgeCommand: end.BridgeCommand, Request: end.Request}
	if !spool.eligibleEnd(end, now) || spool.eligibleTransfer(transfer, now) {
		t.Fatal("held pair should permit End but not Transfer")
	}
	if err := spool.acknowledge(voicewire.Receipt{ID: e.ID(), Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	dispatch(resuming)
	dispatch(resuming)
	if writes != 2 {
		t.Fatalf("expected one Resume after proof, total writes=%d", writes)
	}
	if err := spool.observe(observationEvent{Kind: "hangup", CoreID: holding.Core, LegID: holding.Caller,
		At: now.Add(time.Millisecond), EndReason: "caller_hangup"}, now); err != nil {
		t.Fatal(err)
	}
	if err := spool.observe(observationEvent{Kind: "resumed", CoreID: holding.Core, LegID: holding.Station,
		At: now.Add(2 * time.Millisecond), HoldMarker: resuming.Request}, now); err != nil {
		t.Fatal(err)
	}
	e, _ = spool.next()
	if e.Kind != "end" || len(spool.state.Pending) != 1 {
		t.Fatalf("obsolete Resume proof survived caller terminal: %+v", e)
	}
}
