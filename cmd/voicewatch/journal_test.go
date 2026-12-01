package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	testCore = "11111111-1111-1111-1111-111111111111"
	newCore  = "22222222-2222-2222-2222-222222222222"
)

func testLeg(index int) string {
	return fmt.Sprintf("00000000-0000-0000-0000-%012x", index)
}

func applyObservation(t *testing.T, state *journal, event observationEvent, now time.Time, wantChanged bool) {
	t.Helper()
	changed, err := state.observe(event, now)
	if err != nil || changed != wantChanged {
		t.Fatalf("observation %q changed=%v err=%v; want changed=%v", event.Kind, changed, err, wantChanged)
	}
}

func TestJournalPreservesTerminalEvidence(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	state := newJournal()
	state.listen(now)
	applyObservation(t, &state, observationEvent{Kind: "park", CoreID: testCore, LegID: testLeg(1), At: now}, now, true)
	applyObservation(t, &state, observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLeg(1), At: now.Add(-time.Second)}, now, false)
	applyObservation(t, &state, observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLeg(1), At: now.Add(time.Second)}, now, true)
	applyObservation(t, &state, observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLeg(1), At: now.Add(2 * time.Second)}, now, false)
	applyObservation(t, &state, observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLeg(2), At: now}, now, true)
	applyObservation(t, &state, observationEvent{Kind: "park", CoreID: testCore, LegID: testLeg(2), At: now.Add(time.Second)}, now, false)
	applyObservation(t, &state, observationEvent{Kind: "park", CoreID: testCore, LegID: testLeg(3), At: now}, now, true)
	applyObservation(t, &state, observationEvent{Kind: "heartbeat", CoreID: newCore, At: now.Add(2 * time.Second)}, now.Add(2*time.Second), true)
	applyObservation(t, &state, observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLeg(3), At: now.Add(3 * time.Second)}, now, false)
	if state.Observations[0].State != "closed" || !state.Observations[0].HangupAt.Equal(now.Add(time.Second)) || state.Observations[1].State != "unmatched" ||
		state.Observations[1].ParkedAt != nil || state.Observations[2].State != "interrupted" || state.Observations[2].HangupAt != nil {
		t.Fatalf("terminal evidence changed: %+v", state.Observations)
	}
	if !state.healthy(now.Add(time.Minute)) || state.healthy(now.Add(2*time.Minute)) {
		t.Fatal("observer readiness did not use the local heartbeat time")
	}
}

func TestJournalPersistsSaturationAndExistingRowsCanSettle(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	state := newJournal()
	state.listen(now)
	for i := range maxObservations {
		applyObservation(t, &state, observationEvent{Kind: "park", CoreID: testCore, LegID: testLeg(i), At: now}, now, true)
	}
	applyObservation(t, &state, observationEvent{Kind: "park", CoreID: testCore, LegID: testLeg(maxObservations), At: now}, now, false)
	applyObservation(t, &state, observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLeg(0), At: now.Add(time.Second)}, now, true)
	if !state.Saturated || state.healthy(now) || len(state.Observations) != maxObservations {
		t.Fatalf("saturation state not retained: count=%d saturated=%v", len(state.Observations), state.Saturated)
	}
	dir := t.TempDir()
	if err := state.persist(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := readJournal(dir)
	if err != nil || !loaded.Saturated || !loaded.disconnect() || loaded.Observations[0].State != "closed" || loaded.Observations[1].State != "interrupted" {
		t.Fatalf("journal did not retain evidence across restart: %v", err)
	}
	if err := loaded.persist(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, journalStagingName)); !os.IsNotExist(err) {
		t.Fatalf("staging file was not removed after atomic replace: %v", err)
	}
}

func TestJournalRejectsCorruptEvidenceRatherThanSilentlyResetting(t *testing.T) {
	dir := t.TempDir()
	const invalid = `{"version":1,"connection":"disconnected","saturated":false,"observations":[],"unknown":"header"}`
	if err := os.WriteFile(filepath.Join(dir, journalName), []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readJournal(dir); err != errInvalidJournal {
		t.Fatalf("corrupt journal should fail closed, got %v", err)
	}
}
