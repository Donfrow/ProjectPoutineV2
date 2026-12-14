//go:build linux && callbackstationqa

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func verifyTypedCallbackReceiptSpool(t *testing.T, boot, replacement string, oldBridge callbackSpoolReceipt) {
	t.Run("legacy bytes and typed facts retain independent terminal order", func(t *testing.T) {
		dir := t.TempDir()
		spool := openCallbackReceiptTestSpool(t, dir, boot)
		registerCallbackReceiptTestScope(t, spool, oldBridge.Scope)
		appendCallbackReceiptTestFact(t, spool, oldBridge)
		legacy := readRollbackFile(t, dir, testCallbackReceiptFile)
		closeCallbackReceiptTestSpool(t, spool)
		spool = openCallbackReceiptTestSpool(t, dir, boot)
		assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, legacy)
		if version, _ := typedCallbackReceiptJournal(t, legacy); version != 1 || bytes.Contains(legacy, []byte("timerUtcMicros")) {
			t.Fatal("legacy writer did not preserve its v1 journal encoding")
		}

		first, second := callbackReceiptTestScope(boot, 2), callbackReceiptTestScope(boot, 3)
		registerCallbackReceiptTestScope(t, spool, first)
		registerCallbackReceiptTestScope(t, spool, second)
		firstStation := callbackReceiptTestFact(first, "station_terminal", 30)
		firstTyped := typedCallbackReceiptTestFact(first, 20)
		firstStation.At = firstTyped.At.Add(-time.Microsecond)
		appendCallbackReceiptTestFact(t, spool, firstStation)
		if spool.state.Version != 1 {
			t.Fatal("registering another scope or pod terminal alone changed the legacy version")
		}
		appendCallbackReceiptTestFact(t, spool, firstTyped)
		secondStation := callbackReceiptTestFact(second, "station_terminal", 20)
		secondTyped := typedCallbackReceiptTestFact(second, 30)
		secondTyped.At = secondStation.At.Add(-time.Microsecond)
		appendCallbackReceiptTestFact(t, spool, secondTyped)
		appendCallbackReceiptTestFact(t, spool, secondStation)
		_, oldAttempts := typedCallbackReceiptJournal(t, legacy)
		version, mixedAttempts := typedCallbackReceiptJournal(t, readRollbackFile(t, dir, testCallbackReceiptFile))
		if version != 2 || len(mixedAttempts) != 3 || !bytes.Equal(oldAttempts[0], mixedAttempts[0]) {
			t.Fatal("typed upgrade lost legacy attempt bytes or did not publish v2")
		}
		closeCallbackReceiptTestSpool(t, spool)
		spool = openCallbackReceiptTestSpool(t, dir, replacement)
		assertCallbackReceiptPending(t, spool, oldBridge, firstTyped, firstStation, secondStation, secondTyped)
		assertCallbackReceiptAppendDenied(t, spool, firstTyped)
		changed := callbackReceiptTestAck(firstTyped, "replayed")
		changed.Digest = callbackReceiptTestAck(secondTyped, "replayed").Digest
		if err := spool.Acknowledge(changed); !errors.Is(err, errCallbackReceiptConflict) {
			t.Fatalf("replacement accepted a different hash for the historical typed receipt: %v", err)
		}
		ackCallbackReceiptTestFact(t, spool, firstTyped, "replayed")
		assertCallbackReceiptPending(t, spool, oldBridge, firstStation, secondStation, secondTyped)
	})

	t.Run("both kind orders and native ordinals deny contradictions", func(t *testing.T) {
		for _, previous := range []string{"bridge", "recipient_terminal"} {
			for _, typedFirst := range []bool{false, true} {
				for _, otherSequence := range []uint64{19, 20, 21} {
					name := previous + " then typed"
					if typedFirst {
						name = "typed then " + previous
					}
					t.Run(name, func(t *testing.T) {
						dir := t.TempDir()
						spool := openCallbackReceiptTestSpool(t, dir, boot)
						scope := callbackReceiptTestScope(boot, 1)
						registerCallbackReceiptTestScope(t, spool, scope)
						first := callbackReceiptTestFact(scope, previous, otherSequence)
						second := typedCallbackReceiptTestFact(scope, 20)
						version := 1
						if typedFirst {
							first, second = second, first
							version = 2
						}
						appendCallbackReceiptTestFact(t, spool, first)
						ackCallbackReceiptTestFact(t, spool, first, "stored")
						before := readRollbackFile(t, dir, testCallbackReceiptFile)
						if err := spool.Append(second); !errors.Is(err, errCallbackReceiptConflict) {
							t.Fatalf("contradictory facts used both slots with sequence offset %d: %v", otherSequence, err)
						}
						appendCallbackReceiptTestFact(t, spool, first)
						assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, before)
						if spool.state.Version != version {
							t.Fatal("dropped contradiction changed the stored format")
						}
						assertCallbackReceiptPending(t, spool)
					})
				}
			}
		}
	})

	t.Run("invalid published v1 or v2 fails before staging reconciliation", func(t *testing.T) {
		scope := callbackReceiptTestScope(boot, 1)
		typed := callbackReceiptRecord{Receipt: typedCallbackReceiptTestFact(scope, 30), Acknowledged: true}
		generic := callbackReceiptRecord{Receipt: callbackReceiptTestFact(scope, "recipient_terminal", 40)}
		bridge := callbackReceiptRecord{Receipt: callbackReceiptTestFact(scope, "bridge", 20)}
		for _, scenario := range []struct {
			name    string
			version int
			records []callbackReceiptRecord
		}{
			{"v1 containing typed", 1, []callbackReceiptRecord{typed}},
			{"v2 missing typed", 2, []callbackReceiptRecord{bridge}},
			{"v2 mixed bridge and typed", 2, []callbackReceiptRecord{bridge, typed}},
			{"v2 mixed generic and typed", 2, []callbackReceiptRecord{typed, generic}},
		} {
			t.Run(scenario.name, func(t *testing.T) {
				dir := t.TempDir()
				data, err := json.Marshal(callbackReceiptState{Version: scenario.version, Attempts: []callbackReceiptAttempt{
					{Scope: scope, Records: scenario.records},
				}})
				if err != nil {
					t.Fatal(err)
				}
				staged := []byte("preserve staging until the published state verifies\n")
				writeRollbackFile(t, dir, testCallbackReceiptFile, data)
				writeRollbackFile(t, dir, testCallbackReceiptStage, staged)
				opened, err := openCallbackReceiptSpool(dir, boot)
				assertCallbackReceiptOpenDenied(t, opened, err)
				if !errors.Is(err, errInvalidCallbackReceiptState) {
					t.Fatalf("invalid typed journal returned an unexpected error: %v", err)
				}
				assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, data)
				assertRollbackFileUnchanged(t, dir, testCallbackReceiptStage, staged)
			})
		}
	})

	for _, afterRename := range []bool{false, true} {
		name := "typed upgrade failure before rename preserves exact legacy journal"
		if afterRename {
			name = "typed upgrade failure after rename needs fresh directory durability"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			spool := openCallbackReceiptTestSpool(t, dir, boot)
			scope := callbackReceiptTestScope(boot, 1)
			registerCallbackReceiptTestScope(t, spool, scope)
			station := callbackReceiptTestFact(scope, "station_terminal", 20)
			typed := typedCallbackReceiptTestFact(scope, 30)
			appendCallbackReceiptTestFact(t, spool, station)
			before := readRollbackFile(t, dir, testCallbackReceiptFile)
			failure := errors.New("injected typed journal durability failure")
			injected := false
			spool.persistState = func(dir, name, staging string, state any) error {
				if err := stageCallbackReceiptTestFailure(dir, name, staging, state, afterRename); err != nil {
					return err
				}
				injected = true
				return failure
			}
			if err := spool.Append(typed); !injected || !errors.Is(err, errCallbackReceiptUnavailable) {
				t.Fatalf("first typed append did not hit the intended persistence fault: %v", err)
			}
			if pending, err := spool.Pending(); err == nil || len(pending) != 0 || spool.state.Version != 1 {
				t.Fatal("failed typed upgrade exposed an uncommitted in-memory version or replay")
			}
			pending := []callbackSpoolReceipt{station}
			if afterRename {
				version, _ := typedCallbackReceiptJournal(t, readRollbackFile(t, dir, testCallbackReceiptFile))
				if version != 2 {
					t.Fatal("atomic rename did not publish the type and version together")
				}
				pending = append(pending, typed)
			} else {
				assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, before)
				version, _ := typedCallbackReceiptJournal(t, readRollbackFile(t, dir, testCallbackReceiptStage))
				if version != 2 {
					t.Fatal("typed upgrade did not stage both type and version together")
				}
			}
			closeCallbackReceiptTestSpool(t, spool)
			opened, err := openCallbackReceiptSpoolWithSync(dir, replacement, func(string) error { return failure })
			assertCallbackReceiptOpenDenied(t, opened, err)
			if !errors.Is(err, failure) {
				t.Fatalf("reopen failed before testing actual directory durability: %v", err)
			}
			opened = openCallbackReceiptTestSpool(t, dir, replacement)
			assertCallbackReceiptPending(t, opened, pending...)
			assertCallbackReceiptFileMissing(t, dir, testCallbackReceiptStage)
		})
	}

	t.Run("partial and acknowledged typed evidence permanently holds its existing slot", func(t *testing.T) {
		dir := t.TempDir()
		spool := openCallbackReceiptTestSpool(t, dir, boot)
		scope := callbackReceiptTestScope(boot, 1)
		registerCallbackReceiptTestScope(t, spool, scope)
		typed := typedCallbackReceiptTestFact(scope, 20)
		appendCallbackReceiptTestFact(t, spool, typed)
		ackCallbackReceiptTestFact(t, spool, typed, "stored")
		for index := 2; index <= maxCallbackReceiptAttempts; index++ {
			registerCallbackReceiptTestScope(t, spool, callbackReceiptTestScope(boot, index))
		}
		extra := callbackReceiptTestScope(boot, maxCallbackReceiptAttempts+1)
		if err := spool.Register(extra); !errors.Is(err, errCallbackReceiptCapacity) {
			t.Fatalf("acknowledged partial typed proof did not consume its original slot: %v", err)
		}
		station := callbackReceiptTestFact(scope, "station_terminal", 30)
		appendCallbackReceiptTestFact(t, spool, station)
		ackCallbackReceiptTestFact(t, spool, station, "stored")
		if err := spool.Register(extra); !errors.Is(err, errCallbackReceiptCapacity) {
			t.Fatalf("acknowledged complete typed proof did not retain its original slot: %v", err)
		}
		changedTimer := typed
		changedTimer.TimerUTCMicros++
		assertCallbackReceiptAppendDenied(t, spool, changedTimer)
		assertCallbackReceiptAppendDenied(t, spool, callbackReceiptTestFact(scope, "recipient_terminal", 31))
		closeCallbackReceiptTestSpool(t, spool)
		opened := openCallbackReceiptTestSpool(t, dir, replacement)
		if opened.state.Version != 2 || len(opened.state.Attempts) != maxCallbackReceiptAttempts {
			t.Fatal("new boot lost retained typed evidence or registration capacity")
		}
		extra.SwitchCore = replacement
		if err := opened.Register(extra); !errors.Is(err, errCallbackReceiptCapacity) {
			t.Fatalf("new boot reused an acknowledged typed scope's slot: %v", err)
		}
		ackCallbackReceiptTestFact(t, opened, typed, "replayed")
		assertCallbackReceiptPending(t, opened)
	})
}

func typedCallbackReceiptTestFact(scope callbackReceiptScope, sequence uint64) callbackSpoolReceipt {
	receipt := callbackReceiptTestFact(scope, "recipient_terminal", sequence)
	receipt.Kind = "recipient_no_answer"
	receipt.TimerUTCMicros = scope.ParkAt.Add(time.Second).UnixMicro()
	return receipt
}

func typedCallbackReceiptJournal(t *testing.T, data []byte) (int, []json.RawMessage) {
	t.Helper()
	var journal struct {
		Version  int               `json:"version"`
		Attempts []json.RawMessage `json:"attempts"`
	}
	if err := json.Unmarshal(data, &journal); err != nil || journal.Attempts == nil {
		t.Fatalf("could not inspect exact typed journal encoding: %v", err)
	}
	return journal.Version, journal.Attempts
}
