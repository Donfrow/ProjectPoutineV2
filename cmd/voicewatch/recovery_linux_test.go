//go:build linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func stageObservation(t *testing.T, dir, name string, state any) {
	t.Helper()
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	writeRollbackFile(t, dir, name, append(raw, '\n'))
}

// Simulate process death after the writer finished the checkpoint bytes and
// before either rename. Recovery never recreates live command authority.
func TestObserverReconcilesStagedTerminalEvidence(t *testing.T) {
	dir := t.TempDir()
	lock, err := acquireObservationWriter(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	state := newJournal()
	state.listen(now)
	for _, id := range []string{testLeg(1), testLeg(2)} {
		applyObservation(t, &state, observationEvent{Kind: "park", CoreID: testCore, LegID: id, At: now}, now, true)
	}
	if err := state.persist(dir); err != nil {
		t.Fatal(err)
	}
	ended := now.Add(time.Second)
	applyObservation(t, &state, observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLeg(1), At: ended}, ended, true)
	stageObservation(t, dir, journalStagingName, state)

	s, err := loadDeliverySpool(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.open(testCoreID, now); err != nil {
		t.Fatal(err)
	}
	if err = s.observe(observationEvent{Kind: "park", CoreID: testCore, LegID: testLeg(3), At: now}, now); err != nil {
		t.Fatal(err)
	}
	terminal := *s.state.Active
	terminal.Kind, terminal.Core, terminal.Leg, terminal.At, terminal.Reason = "end", testCore, testLeg(3), ended, "caller_hangup"
	next := s.state
	next.Pending = append(next.Pending, terminal)
	stageObservation(t, dir, deliveryStagingName, next)
	for range 2 {
		j, reopened, err := recoverObserver(dir, ended)
		if err != nil {
			t.Fatal(err)
		}
		if j.healthy(ended) || j.Observations[0].State != "closed" || !j.Observations[0].HangupAt.Equal(ended) || j.Observations[1].State != "interrupted" {
			t.Fatal("observation history or coverage lost")
		}
		fence, ok := reopened.next()
		if !ok || fence.Kind != "retire" || reopened.state.Active != nil || len(reopened.state.Pending) != 4 || reopened.state.Pending[2] != terminal {
			t.Fatal("missing retirement, duplicate or lost terminal event")
		}
		for _, file := range []string{journalStagingName, deliveryStagingName} {
			if _, err := os.Stat(filepath.Join(dir, file)); !os.IsNotExist(err) {
				t.Fatalf("unexpected stage %s: %v", file, err)
			}
		}
	}
}

func TestObserverPreservesUnverifiableStaging(t *testing.T) {
	for _, issue := range []string{"partial", "symlink", "changed observation", "lost receipt", "changed dispatch", "foreign observation"} {
		t.Run(issue, func(t *testing.T) {
			dir := t.TempDir()
			lock, err := acquireObservationWriter(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			now := time.Now().UTC().Truncate(time.Microsecond)
			j := newJournal()
			j.listen(now)
			applyObservation(t, &j, observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLegID, At: now}, now, true)
			if err = j.persist(dir); err != nil {
				t.Fatal(err)
			}
			fixture := rollbackDeliveryFixture(t)
			open := voicewire.Event{Version: 1, Kind: "open", Binding: testCoreID, Observation: newCore, At: now}
			fixture.Active = &open
			fixture.Pending = []voicewire.Event{open}
			if err = persistState(dir, deliveryName, deliveryStagingName, fixture); err != nil {
				t.Fatal(err)
			}
			if issue == "changed observation" {
				j.Observations[0].LegID = testLeg(6)
			}
			stageObservation(t, dir, journalStagingName, j)
			switch issue {
			case "partial":
				writeRollbackFile(t, dir, deliveryStagingName, []byte("{"))
			case "symlink":
				if err = os.Symlink(deliveryName, filepath.Join(dir, deliveryStagingName)); err != nil {
					t.Fatal(err)
				}
			default:
				if issue == "lost receipt" {
					fixture.Pending = []voicewire.Event{}
				}
				if issue == "changed dispatch" {
					fixture.Dispatches = nil
				}
				if issue == "foreign observation" {
					extra := open
					extra.Kind, extra.Observation = "retire", testLeg(66)
					fixture.Pending = append(fixture.Pending, extra)
					fixture.Active = nil
				}
				stageObservation(t, dir, deliveryStagingName, fixture)
			}
			original := map[string][]byte{}
			for _, f := range []string{journalName, deliveryName, journalStagingName, deliveryStagingName} {
				original[f] = readRollbackFile(t, dir, f)
			}
			if _, _, err := recoverObserver(dir, now); err == nil {
				t.Fatal("accepted unsafe checkpoint")
			}
			for f, b := range original {
				assertRollbackFileUnchanged(t, dir, f, b)
			}
		})
	}
}
