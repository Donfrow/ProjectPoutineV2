package main

import (
	"encoding/json"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestStationTerminalCustodyParkAnchorJournal(t *testing.T) {
	dir, plan, station, _ := terminalCustodyFixture(t)
	planData, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	digest := terminalCustodyDigest(planData)
	observed := time.Now().UTC().Truncate(time.Microsecond).Add(-100 * time.Millisecond)
	expires := plan.Deadline
	in := voicewire.CallbackPhysicalCustodyInput{
		Checkpoint: voicewire.CallbackStationParkCheckpoint{
			Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, SwitchCore: plan.Core, AdapterBoot: plan.Generation,
			Leg: station.Park.Park.Leg, Sequence: station.Park.Park.Sequence, RawAt: station.Park.Park.RawAt,
			CommitAt: observed.Add(-time.Microsecond), ObservedAt: observed,
			ObservationID: "57238b52-d04d-42ca-8036-af9b4b559e4a", Challenge: "89f107f4-52d1-48ea-a357-92bfc8a8e44e",
		},
		ParkAck: voicewire.CallbackStationParkCheckpointResponse{Outcome: "stored", RecordedAt: &observed},
		Eligibility: voicewire.CallbackRecipientEligibilityResponse{
			Outcome: "stored", EligibilityID: "34f9c66c-e0f8-4f08-87e1-03862f40b996", ExpiresAt: &expires,
		},
	}
	checkpointData, err := json.Marshal(in.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	in.ParkAck.Digest = terminalCustodyDigest(checkpointData)
	expected := terminalCustodyAttestation(plan, digest, in, observed.Add(time.Microsecond))
	data, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	anchor, _, err := validateTerminalCustodyAnchorFrame(t.Context(), plan, digest, in, data)
	if err != nil || anchor.Attestation != expected {
		t.Fatalf("exact physical anchor rejected: %v", err)
	}
	if _, _, err := validateTerminalCustodyAnchorFrame(t.Context(), plan, digest, in, append(data, '\n')); err == nil {
		t.Fatal("noncanonical physical anchor accepted")
	}
	changed := expected
	changed.ParkSequence++
	changedData, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := validateTerminalCustodyAnchorFrame(t.Context(), plan, digest, in, changedData); err == nil {
		t.Fatal("changed Park sequence accepted")
	}

	journal := openTerminalCustodyFixture(t, dir, &plan)
	state := journal.state
	state.Version, state.Anchor = 2, &anchor
	if err := journal.commit(state); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.append(station, terminalCustodyTestBody(t, station)); err == nil {
		t.Fatal("physical Park-only custody accepted a terminal slot")
	}
	anchorOnly, err := loadTerminalCustodyState(int(journal.dir.Fd()))
	if err != nil || anchorOnly.Version != 2 || anchorOnly.Anchor == nil || *anchorOnly.Anchor != anchor ||
		anchorOnly.Station != nil || anchorOnly.Recipient != nil {
		t.Fatalf("published state did not contain only the durable Park anchor: %v", err)
	}
	if _, err := journal.appendAnchoredStationTerminal(station, terminalCustodyTestBody(t, station)); err == nil {
		t.Fatal("continuation accepted a terminal with a mismatched Park commitment")
	}
	station.Park = terminalCustodyCheckpoint(in)
	wrong := station
	wrong.Kind = "recipient_terminal"
	wrong.Terminal.Leg = plan.Recipient
	if _, err := journal.appendAnchoredStationTerminal(wrong, terminalCustodyTestBody(t, wrong)); err == nil {
		t.Fatal("continuation accepted a recipient terminal")
	}
	terminalBody := terminalCustodyTestBody(t, station)
	terminalDigest, err := journal.appendAnchoredStationTerminal(station, terminalBody)
	if err != nil || terminalDigest != terminalCustodyDigest(terminalBody) {
		t.Fatalf("continuation failed to store the exact station terminal: %v", err)
	}
	if _, err := journal.appendAnchoredStationTerminal(station, terminalBody); err == nil {
		t.Fatal("continuation accepted a duplicate terminal")
	}
	journal.close()
	read := openTerminalCustodyFixture(t, dir, nil)
	defer read.close()
	if read.state.Version != 3 || read.state.Anchor == nil || *read.state.Anchor != anchor ||
		read.state.Station == nil || read.state.Station.Receipt != station || read.state.Station.Digest != terminalDigest ||
		read.state.Recipient != nil {
		t.Fatal("inspection did not recover the unchanged anchor and one exact station terminal")
	}
}
