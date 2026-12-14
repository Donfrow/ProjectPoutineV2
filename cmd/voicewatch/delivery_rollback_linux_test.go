//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

// These are the deployed pre-armedAt shapes. In particular the strict reader
// must reject armedAt inside a dispatch, rather than treating it as raw JSON.
type rollbackLegacyDelivery struct {
	Version            int                              `json:"version"`
	Active             *voicewire.Event                 `json:"active,omitempty"`
	Pending            []voicewire.Event                `json:"pending"`
	LastOutcome        string                           `json:"lastOutcome,omitempty"`
	LastPressure       *time.Time                       `json:"lastPressure,omitempty"`
	Dispatches         []bridgeDispatch                 `json:"dispatches,omitempty"`
	EndDispatches      []endDispatch                    `json:"endDispatches,omitempty"`
	TransferDispatches []transferDispatch               `json:"transferDispatches,omitempty"`
	HoldDispatches     []holdDispatch                   `json:"holdDispatches,omitempty"`
	WorkflowDispatches []rollbackLegacyWorkflowDispatch `json:"workflowDispatches,omitempty"`
}

type rollbackLegacyWorkflowDispatch struct {
	Command      voicewire.WorkflowCommand `json:"command"`
	At           time.Time                 `json:"at"`
	Proven       bool                      `json:"proven,omitempty"`
	Armed        bool                      `json:"armed,omitempty"`
	CaptureStart *time.Time                `json:"captureStart,omitempty"`
	CaptureStop  *time.Time                `json:"captureStop,omitempty"`
	CallerEnded  *time.Time                `json:"callerEnded,omitempty"`
}

func rollbackDeliveryFixture(t *testing.T) deliveryState {
	t.Helper()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	armed, stopped := at.Add(time.Millisecond), at.Add(time.Second)
	nativeUntil := at.Add(20 * time.Second)
	pair := voicewire.BridgeCommand{
		Attempt: testLeg(3), Observation: testLeg(4), Core: testCore,
		Caller: testLeg(1), Station: testLeg(2), Deadline: at.Add(8 * time.Second), NativeDeadline: &nativeUntil,
	}
	menu := voicewire.WorkflowCommand{
		Operation: testLeg(5), Observation: pair.Observation, Core: pair.Core,
		Caller: pair.Caller, Kind: "menu", Deadline: pair.Deadline, TwoChoices: true,
	}
	release := menu
	release.Operation, release.PriorOperation, release.Kind, release.TwoChoices = testLeg(6), menu.Operation, voicewire.WorkflowCallbackRelease, false
	voicemail := menu
	voicemail.Operation, voicemail.Kind, voicemail.TwoChoices = testLeg(7), "voicemail", false
	state := deliveryState{
		Version:       1,
		Pending:       []voicewire.Event{},
		LastOutcome:   "retired",
		LastPressure:  &armed,
		Dispatches:    []bridgeDispatch{{Command: pair, At: at}},
		EndDispatches: []endDispatch{{Command: voicewire.EndCommand{BridgeCommand: pair, Request: testLeg(8)}, At: at}},
		TransferDispatches: []transferDispatch{{
			Command: voicewire.TransferCommand{BridgeCommand: pair, Request: testLeg(9)}, At: at,
			NativeUntil: nativeUntil, Park: &armed, StationEnd: &stopped, StationEndMarked: true, CallerEnded: true,
		}},
		HoldDispatches: []holdDispatch{{
			Command: voicewire.HoldCommand{BridgeCommand: pair, Request: testLeg(10), Held: true}, At: at, Proven: true,
		}},
		WorkflowDispatches: []workflowDispatch{
			{Command: menu, At: at, Armed: true, ArmedAt: &armed, Proven: true},
			{Command: release, At: at},
			{Command: voicemail, At: at, Proven: true, CaptureStart: &armed, CaptureStop: &stopped, CallerEnded: &stopped},
		},
	}
	if !state.valid() {
		t.Fatal("rollback fixture must be a valid drained delivery state")
	}
	return state
}

func rollbackDeliveryBytes(t *testing.T, state deliveryState) []byte {
	t.Helper()
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n')
}

func writeRollbackFile(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func readRollbackFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertRollbackFileUnchanged(t *testing.T, dir, name string, before []byte) {
	t.Helper()
	if !bytes.Equal(readRollbackFile(t, dir, name), before) {
		t.Errorf("%s bytes changed", name)
	}
}

func TestPrepareJournalRollbackRefusesBusyOrInvalidDelivery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*deliveryState)
		alter  func([]byte) []byte
		staged bool
		locked bool
	}{
		{name: "exclusive observer writer", locked: true},
		{name: "active observation", change: func(s *deliveryState) {
			s.Active = &voicewire.Event{Version: voicewire.Version, Kind: "open", Binding: testLeg(11), Observation: testLeg(12), At: *s.LastPressure}
		}},
		{name: "pending delivery", change: func(s *deliveryState) {
			s.Pending = []voicewire.Event{{Version: voicewire.Version, Kind: "retire", Binding: testLeg(11), Observation: testLeg(12), At: *s.LastPressure}}
		}},
		{name: "malformed JSON", alter: func(data []byte) []byte { return data[:len(data)-2] }},
		{name: "unknown dispatch field", alter: func(data []byte) []byte {
			return bytes.Replace(data, []byte(`"armedAt":`), []byte(`"extra":true,"armedAt":`), 1)
		}},
		{name: "duplicate dispatch field", alter: func(data []byte) []byte {
			return bytes.Replace(data, []byte(`"armed": true,`), []byte(`"armed":true,"armed":true,`), 1)
		}},
		{name: "invalid armed timestamp", change: func(s *deliveryState) {
			before := s.WorkflowDispatches[0].At.Add(-time.Millisecond)
			s.WorkflowDispatches[0].ArmedAt = &before
		}},
		{name: "delivery staging file", staged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			state := rollbackDeliveryFixture(t)
			if tc.change != nil {
				tc.change(&state)
			}
			before := rollbackDeliveryBytes(t, state)
			if tc.alter != nil {
				before = tc.alter(before)
			}
			writeRollbackFile(t, dir, deliveryName, before)
			observation := []byte("{\"version\":1,\"connection\":\"disconnected\",\"saturated\":false,\"observations\":[]}\n")
			writeRollbackFile(t, dir, journalName, observation)
			stage := []byte("unfinished delivery")
			if tc.staged {
				writeRollbackFile(t, dir, deliveryStagingName, stage)
			}
			if tc.locked {
				writer, err := acquireObservationWriter(dir)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = writer.Close() })
				if !hasObservationWriter(dir) {
					t.Fatal("test does not hold the observer writer lock")
				}
			}
			if err := prepareJournalRollback(dir); err == nil {
				t.Fatal("unsafe rollback preparation succeeded")
			}
			assertRollbackFileUnchanged(t, dir, deliveryName, before)
			assertRollbackFileUnchanged(t, dir, journalName, observation)
			if tc.staged {
				assertRollbackFileUnchanged(t, dir, deliveryStagingName, stage)
			}
		})
	}
}

func TestPrepareJournalRollbackProducesStrictLegacyDelivery(t *testing.T) {
	dir := t.TempDir()
	state := rollbackDeliveryFixture(t)
	before := rollbackDeliveryBytes(t, state)
	var legacy rollbackLegacyDelivery
	if wirejson.Decode(before, &legacy) {
		t.Fatal("legacy reader must reject the nested timestamp before preparation")
	}
	writeRollbackFile(t, dir, deliveryName, before)
	observation := []byte("{\"version\":1,\"connection\":\"disconnected\",\"saturated\":false,\"observations\":[]}\n")
	observationStage := []byte("unrelated observation staging bytes")
	unrelated := []byte("unrelated data")
	writeRollbackFile(t, dir, journalName, observation)
	writeRollbackFile(t, dir, journalStagingName, observationStage)
	writeRollbackFile(t, dir, "unrelated", unrelated)
	if err := prepareJournalRollback(dir); err != nil {
		t.Fatal(err)
	}
	after := readRollbackFile(t, dir, deliveryName)
	if !wirejson.Decode(after, &legacy) {
		t.Fatal("legacy strict reader rejected the prepared complete delivery state")
	}
	strictProbe := bytes.Replace(after, []byte(`"armed"`), []byte(`"unexpected":true,"armed"`), 1)
	if bytes.Equal(strictProbe, after) || wirejson.Decode(strictProbe, &legacy) {
		t.Fatal("legacy reader did not reject an unknown field nested in the dispatch")
	}
	var current deliveryState
	if !wirejson.Decode(after, &current) || !current.valid() {
		t.Fatal("current reader rejected the prepared delivery state")
	}
	state.WorkflowDispatches[0].ArmedAt = nil
	if !reflect.DeepEqual(current, state) {
		t.Fatalf("rollback preparation changed facts beyond armedAt: got %+v, want %+v", current, state)
	}
	if err := prepareJournalRollback(dir); err != nil {
		t.Fatal(err)
	}
	assertRollbackFileUnchanged(t, dir, deliveryName, after)
	assertRollbackFileUnchanged(t, dir, journalName, observation)
	assertRollbackFileUnchanged(t, dir, journalStagingName, observationStage)
	assertRollbackFileUnchanged(t, dir, "unrelated", unrelated)
	if _, err := os.Lstat(filepath.Join(dir, deliveryStagingName)); !os.IsNotExist(err) {
		t.Fatalf("delivery staging should be absent after success: %v", err)
	}
}
