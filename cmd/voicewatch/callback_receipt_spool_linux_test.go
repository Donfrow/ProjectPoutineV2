//go:build linux && callbackstationqa

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	testCallbackReceiptFile  = "callback-receipts.json"
	testCallbackReceiptStage = ".callback-receipts.next"
)

func TestCallbackReceiptSpool(t *testing.T) {
	// Pin the receipt used by the original spool before the wire types moved.
	oldBridge := callbackReceiptTestFact(callbackReceiptTestScope(callbackReceiptTestUUID(1), 1), "bridge", 20)
	if got := oldBridge.Digest(); got != "3fa9b1d576caea46fac30fa3a0cafa6af50bbb078b51b5a8006ed5631e236bcb" {
		t.Fatalf("original callback receipt digest changed: %s", got)
	}

	boot, replacement := callbackReceiptTestUUID(1), callbackReceiptTestUUID(2)
	t.Run("typed no-answer journal upgrade", func(t *testing.T) {
		verifyTypedCallbackReceiptSpool(t, boot, replacement, oldBridge)
	})

	t.Run("exclusive writer verifies stale staging and leaves legacy journals alone", func(t *testing.T) {
		dir := t.TempDir()
		legacy := []byte("{\"version\":1,\"connection\":\"disconnected\",\"observations\":[]}\n")
		legacyStage := []byte("untouched legacy staging\n")
		writeRollbackFile(t, dir, journalName, legacy)
		writeRollbackFile(t, dir, journalStagingName, legacyStage)
		s := openCallbackReceiptTestSpool(t, dir, boot)
		scope := callbackReceiptTestScope(boot, 1)
		registerCallbackReceiptTestScope(t, s, scope)
		receipt := callbackReceiptTestFact(scope, "station_terminal", 30)
		appendCallbackReceiptTestFact(t, s, receipt)
		lastState := readRollbackFile(t, dir, testCallbackReceiptFile)
		writeRollbackFile(t, dir, testCallbackReceiptStage, lastState)

		another, err := openCallbackReceiptSpool(dir, replacement)
		assertCallbackReceiptOpenDenied(t, another, err)
		assertRollbackFileUnchanged(t, dir, testCallbackReceiptStage, lastState)
		assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, lastState)
		closeCallbackReceiptTestSpool(t, s)

		reopened := openCallbackReceiptTestSpool(t, dir, replacement)
		assertCallbackReceiptPending(t, reopened, receipt)
		assertCallbackReceiptFileMissing(t, dir, testCallbackReceiptStage)
		assertRollbackFileUnchanged(t, dir, journalName, legacy)
		assertRollbackFileUnchanged(t, dir, journalStagingName, legacyStage)
	})

	t.Run("replay survives restart while old boot cannot append", func(t *testing.T) {
		dir := t.TempDir()
		s := openCallbackReceiptTestSpool(t, dir, boot)
		scope := callbackReceiptTestScope(boot, 1)
		registerCallbackReceiptTestScope(t, s, scope)
		bridge := callbackReceiptTestFact(scope, "bridge", 20)
		station := callbackReceiptTestFact(scope, "station_terminal", 30)
		appendCallbackReceiptTestFact(t, s, station)
		appendCallbackReceiptTestFact(t, s, bridge)
		closeCallbackReceiptTestSpool(t, s)

		reopened := openCallbackReceiptTestSpool(t, dir, boot)
		registerCallbackReceiptTestScope(t, reopened, scope)
		appendCallbackReceiptTestFact(t, reopened, bridge)
		assertCallbackReceiptPending(t, reopened, bridge, station)
		closeCallbackReceiptTestSpool(t, reopened)

		afterBoot := openCallbackReceiptTestSpool(t, dir, replacement)
		if err := afterBoot.Register(scope); err == nil {
			t.Fatal("retired boot could register callback scope")
		}
		if err := afterBoot.Append(callbackReceiptTestFact(scope, "recipient_terminal", 40)); err == nil {
			t.Fatal("retired boot could append a new terminal receipt")
		}
		current := callbackReceiptTestScope(replacement, 2)
		current.ParkSequence = scope.ParkSequence
		registerCallbackReceiptTestScope(t, afterBoot, current)
		newBridge := callbackReceiptTestFact(current, "bridge", 20)
		appendCallbackReceiptTestFact(t, afterBoot, newBridge)
		assertCallbackReceiptPending(t, afterBoot, bridge, station, newBridge)
		ackCallbackReceiptTestFact(t, afterBoot, bridge, "replayed")
		assertCallbackReceiptPending(t, afterBoot, station, newBridge)
	})

	t.Run("terminal-first preserves semantic order and exact scope", func(t *testing.T) {
		s := openCallbackReceiptTestSpool(t, t.TempDir(), boot)
		scope := callbackReceiptTestScope(boot, 1)
		registerCallbackReceiptTestScope(t, s, scope)
		bridge := callbackReceiptTestFact(scope, "bridge", 20)
		station := callbackReceiptTestFact(scope, "station_terminal", 30)
		recipient := callbackReceiptTestFact(scope, "recipient_terminal", 40)
		station.At = bridge.At.Add(-time.Microsecond)
		appendCallbackReceiptTestFact(t, s, recipient)
		appendCallbackReceiptTestFact(t, s, station)

		lateSequence := bridge
		lateSequence.Sequence = station.Sequence + 1
		assertCallbackReceiptAppendDenied(t, s, lateSequence)
		appendCallbackReceiptTestFact(t, s, bridge)
		appendCallbackReceiptTestFact(t, s, bridge)
		changedDigest, changedBoot, changedEvent, wrongPeer := bridge, bridge, bridge, bridge
		changedDigest.Scope.TokenDigest = callbackReceiptTestScope(boot, 2).TokenDigest
		changedBoot.Scope.SwitchCore = replacement
		changedEvent.At = bridge.At.Add(time.Microsecond)
		wrongPeer.Peer = callbackReceiptTestUUID(4096)
		for _, candidate := range []callbackSpoolReceipt{changedDigest, changedBoot, changedEvent, wrongPeer} {
			assertCallbackReceiptAppendDenied(t, s, candidate)
		}
		changedScope := scope
		changedScope.Deadline = scope.Deadline.Add(time.Microsecond)
		if err := s.Register(changedScope); err == nil {
			t.Fatal("changed scope extended an existing attempt's original cutoff")
		}
		other := callbackReceiptTestScope(boot, 2)
		other.ParkSequence = scope.ParkSequence + 1
		registerCallbackReceiptTestScope(t, s, other)
		duplicateSequence := callbackReceiptTestFact(other, "bridge", 20)
		duplicateSequence.Sequence = bridge.Sequence
		assertCallbackReceiptAppendDenied(t, s, duplicateSequence)
		atDeadline := callbackReceiptTestFact(other, "bridge", 25)
		atDeadline.At = other.Deadline
		assertCallbackReceiptAppendDenied(t, s, atDeadline)
		earlyTerminal := callbackReceiptTestFact(other, "recipient_terminal", 35)
		earlyTerminal.Sequence = other.ParkSequence - 1
		assertCallbackReceiptAppendDenied(t, s, earlyTerminal)
		earlyTerminal.Sequence = math.MaxInt64 + 1
		assertCallbackReceiptAppendDenied(t, s, earlyTerminal)
		assertCallbackReceiptPending(t, s, bridge, station, recipient)
	})

	t.Run("only exact positive durable acknowledgments remove pending receipts", func(t *testing.T) {
		dir := t.TempDir()
		s := openCallbackReceiptTestSpool(t, dir, boot)
		scope := callbackReceiptTestScope(boot, 1)
		registerCallbackReceiptTestScope(t, s, scope)
		bridge := callbackReceiptTestFact(scope, "bridge", 20)
		appendCallbackReceiptTestFact(t, s, bridge)
		lastState := readRollbackFile(t, dir, testCallbackReceiptFile)
		exact := callbackReceiptTestAck(bridge, "stored")
		for _, change := range []func(*callbackReceiptAck){
			func(candidate *callbackReceiptAck) { candidate.Outcome = "conflict" },
			func(candidate *callbackReceiptAck) { candidate.Outcome = "rejected" },
			func(candidate *callbackReceiptAck) { candidate.Outcome = "" },
			func(candidate *callbackReceiptAck) { candidate.Digest = "" },
			func(candidate *callbackReceiptAck) { candidate.Digest = callbackReceiptTestScope(boot, 2).TokenDigest },
			func(candidate *callbackReceiptAck) { candidate.Boot = replacement },
			func(candidate *callbackReceiptAck) { candidate.Sequence++ },
		} {
			ack := exact
			change(&ack)
			if err := s.Acknowledge(ack); err == nil {
				t.Fatal("non-exact or negative acknowledgment was accepted")
			}
			assertCallbackReceiptPending(t, s, bridge)
			assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, lastState)
		}
		ackCallbackReceiptTestFact(t, s, bridge, "stored")
		ackCallbackReceiptTestFact(t, s, bridge, "replayed")
		assertCallbackReceiptPending(t, s)
		closeCallbackReceiptTestSpool(t, s)
		reopened := openCallbackReceiptTestSpool(t, dir, replacement)
		assertCallbackReceiptPending(t, reopened)
	})

	t.Run("pressure retains acknowledged incomplete attempts", func(t *testing.T) {
		dir := t.TempDir()
		s := openCallbackReceiptTestSpool(t, dir, boot)
		older := callbackReceiptTestScope(boot, 1)
		registerCallbackReceiptTestScope(t, s, older)
		acked := callbackReceiptTestFact(older, "bridge", 20)
		appendCallbackReceiptTestFact(t, s, acked)
		ackCallbackReceiptTestFact(t, s, acked, "stored")
		for index := 2; index <= maxCallbackReceiptAttempts; index++ {
			registerCallbackReceiptTestScope(t, s, callbackReceiptTestScope(boot, index))
		}
		extra := callbackReceiptTestScope(boot, maxCallbackReceiptAttempts+1)
		if err := s.Register(extra); err == nil {
			t.Fatal("full spool admitted an extra attempt by evicting an incomplete tombstone")
		}
		conflict := acked
		conflict.At = acked.At.Add(time.Microsecond)
		assertCallbackReceiptAppendDenied(t, s, conflict)

		completed := callbackReceiptTestScope(boot, 2)
		bridge := callbackReceiptTestFact(completed, "bridge", 21)
		first := callbackReceiptTestFact(completed, "station_terminal", 31)
		second := callbackReceiptTestFact(completed, "recipient_terminal", 41)
		for _, receipt := range []callbackSpoolReceipt{bridge, first, second} {
			appendCallbackReceiptTestFact(t, s, receipt)
		}
		ackCallbackReceiptTestFact(t, s, bridge, "stored")
		ackCallbackReceiptTestFact(t, s, first, "stored")
		if err := s.Register(extra); err == nil {
			t.Fatal("full spool discarded the unacknowledged recipient terminal")
		}
		assertCallbackReceiptPending(t, s, second)
		ackCallbackReceiptTestFact(t, s, second, "stored")
		if err := s.Register(extra); err == nil {
			t.Fatal("full spool evicted an acknowledged immutable attempt")
		}
		ackCallbackReceiptTestFact(t, s, second, "replayed")

		terminal := callbackReceiptTestFact(older, "station_terminal", 32)
		appendCallbackReceiptTestFact(t, s, terminal)
		assertCallbackReceiptPending(t, s, terminal)
		peer := callbackReceiptTestFact(older, "recipient_terminal", 42)
		appendCallbackReceiptTestFact(t, s, peer)
		pending := []callbackSpoolReceipt{terminal, peer}
		for index := 3; index <= maxCallbackReceiptAttempts; index++ {
			scope := callbackReceiptTestScope(boot, index)
			for _, receipt := range []callbackSpoolReceipt{
				callbackReceiptTestFact(scope, "bridge", 20),
				callbackReceiptTestFact(scope, "station_terminal", 30),
				callbackReceiptTestFact(scope, "recipient_terminal", 40),
			} {
				appendCallbackReceiptTestFact(t, s, receipt)
				pending = append(pending, receipt)
			}
		}
		closeCallbackReceiptTestSpool(t, s)
		reopened := openCallbackReceiptTestSpool(t, dir, boot)
		assertCallbackReceiptPending(t, reopened, pending...)
		if err := reopened.Register(extra); !errors.Is(err, errCallbackReceiptCapacity) {
			t.Fatalf("maximum persisted record set lost capacity fence after reopen: %v", err)
		}
	})

	t.Run("invalid state and unsafe staging fail closed", func(t *testing.T) {
		for name, data := range map[string][]byte{
			"truncated":         []byte("{\"version\":1,"),
			"duplicate version": []byte("{\"version\":1,\"version\":1}"),
			"unknown version":   []byte("{\"version\":399}"),
		} {
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				writeRollbackFile(t, dir, testCallbackReceiptFile, data)
				opened, err := openCallbackReceiptSpool(dir, boot)
				assertCallbackReceiptOpenDenied(t, opened, err)
				assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, data)
			})
		}
		t.Run("invalid persisted token", func(t *testing.T) {
			dir := t.TempDir()
			s := openCallbackReceiptTestSpool(t, dir, boot)
			scope := callbackReceiptTestScope(boot, 1)
			registerCallbackReceiptTestScope(t, s, scope)
			appendCallbackReceiptTestFact(t, s, callbackReceiptTestFact(scope, "bridge", 20))
			closeCallbackReceiptTestSpool(t, s)
			valid := readRollbackFile(t, dir, testCallbackReceiptFile)
			invalid := bytes.Replace(valid, []byte(scope.TokenDigest), []byte("invalid-token-digest"), 1)
			if bytes.Equal(valid, invalid) {
				t.Fatal("persisted fixture lacked expected token digest")
			}
			writeRollbackFile(t, dir, testCallbackReceiptFile, invalid)
			opened, err := openCallbackReceiptSpool(dir, boot)
			assertCallbackReceiptOpenDenied(t, opened, err)
			assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, invalid)
		})
		for _, mode := range []string{"non-private mode", "multiple hard links"} {
			t.Run(mode, func(t *testing.T) {
				dir := t.TempDir()
				s := openCallbackReceiptTestSpool(t, dir, boot)
				registerCallbackReceiptTestScope(t, s, callbackReceiptTestScope(boot, 1))
				closeCallbackReceiptTestSpool(t, s)
				data := readRollbackFile(t, dir, testCallbackReceiptFile)
				path := filepath.Join(dir, testCallbackReceiptFile)
				var err error
				if mode == "non-private mode" {
					err = os.Chmod(path, 0644)
				} else {
					err = os.Link(path, filepath.Join(dir, "untrusted-alias"))
				}
				if err != nil {
					t.Fatal(err)
				}
				opened, err := openCallbackReceiptSpool(dir, boot)
				assertCallbackReceiptOpenDenied(t, opened, err)
				assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, data)
			})
		}
		dir := t.TempDir()
		legacy := []byte("legacy bytes\n")
		writeRollbackFile(t, dir, journalName, legacy)
		link := filepath.Join(dir, testCallbackReceiptStage)
		if err := os.Symlink(journalName, link); err != nil {
			t.Fatal(err)
		}
		opened, err := openCallbackReceiptSpool(dir, boot)
		assertCallbackReceiptOpenDenied(t, opened, err)
		if target, err := os.Readlink(link); err != nil || target != journalName {
			t.Fatalf("failed open modified unsafe staging link: %q, %v", target, err)
		}
		assertRollbackFileUnchanged(t, dir, journalName, legacy)
	})

	for _, afterRename := range []bool{false, true} {
		name := "failed before rename poisons the writer"
		if afterRename {
			name = "failed after rename requires directory sync before replay"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := openCallbackReceiptTestSpool(t, dir, boot)
			scope := callbackReceiptTestScope(boot, 1)
			registerCallbackReceiptTestScope(t, s, scope)
			bridge := callbackReceiptTestFact(scope, "bridge", 20)
			station := callbackReceiptTestFact(scope, "station_terminal", 30)
			appendCallbackReceiptTestFact(t, s, bridge)
			priorState := readRollbackFile(t, dir, testCallbackReceiptFile)
			fail := errors.New("injected receipt persistence failure")
			injected := false
			s.persistState = func(dir, name, staging string, state any) error {
				if err := stageCallbackReceiptTestFailure(dir, name, staging, state, afterRename); err != nil {
					return err
				}
				injected = true
				return fail
			}
			if err := s.Append(station); !injected || !errors.Is(err, errCallbackReceiptUnavailable) {
				t.Fatalf("append did not encounter the injected persistence failure: %v", err)
			}
			if pending, err := s.Pending(); err == nil || len(pending) != 0 {
				t.Fatal("poisoned writer exposed receipts")
			}
			if err := s.Register(callbackReceiptTestScope(boot, 2)); err == nil {
				t.Fatal("poisoned writer registered another attempt")
			}
			assertCallbackReceiptAppendDenied(t, s, station)
			if err := s.Acknowledge(callbackReceiptTestAck(bridge, "stored")); err == nil {
				t.Fatal("poisoned writer acknowledged a previous receipt")
			}
			if afterRename {
				if bytes.Equal(readRollbackFile(t, dir, testCallbackReceiptFile), priorState) {
					t.Fatal("failure injection did not replace the durable state file")
				}
			} else {
				assertRollbackFileUnchanged(t, dir, testCallbackReceiptFile, priorState)
				_ = readRollbackFile(t, dir, testCallbackReceiptStage)
			}
			closeCallbackReceiptTestSpool(t, s)

			syncCalls := 0
			badOpen, err := openCallbackReceiptSpoolWithSync(dir, replacement, func(path string) error {
				if path != dir {
					t.Fatalf("reopening synced the wrong directory: %s", path)
				}
				syncCalls++
				return fail
			})
			assertCallbackReceiptOpenDenied(t, badOpen, err)
			if syncCalls != 1 || !errors.Is(err, fail) {
				t.Fatalf("reopen did not require directory durability before replay: syncs=%d, err=%v", syncCalls, err)
			}

			syncCalls = 0
			reopened, err := openCallbackReceiptSpoolWithSync(dir, replacement, func(path string) error {
				if path != dir {
					t.Fatalf("reopening synced the wrong directory: %s", path)
				}
				syncCalls++
				folder, err := os.Open(path)
				if err != nil {
					return err
				}
				defer folder.Close()
				return folder.Sync()
			})
			if err != nil || syncCalls == 0 {
				t.Fatalf("verified reopen did not sync the exact directory: syncs=%d, err=%v", syncCalls, err)
			}
			defer reopened.Close()
			if afterRename {
				assertCallbackReceiptPending(t, reopened, bridge, station)
			} else {
				assertCallbackReceiptPending(t, reopened, bridge)
			}
			assertCallbackReceiptFileMissing(t, dir, testCallbackReceiptStage)
		})
	}
}

func callbackReceiptTestUUID(value int) string {
	return fmt.Sprintf("10000000-0000-4000-8000-%012x", value)
}

func callbackReceiptTestScope(boot string, index int) callbackReceiptScope {
	base := 100 + 16*index
	park := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	attempt := callbackReceiptTestUUID(base + 5)
	token := sha256.Sum256([]byte(attempt))
	return callbackReceiptScope{
		Tenant: callbackReceiptTestUUID(3), Binding: callbackReceiptTestUUID(base + 1), Observation: callbackReceiptTestUUID(base + 2),
		Runtime: callbackReceiptTestUUID(base + 3), AdapterBoot: callbackReceiptTestUUID(base + 4),
		SwitchCore: boot, Attempt: attempt, Station: callbackReceiptTestUUID(base + 6), Recipient: callbackReceiptTestUUID(base + 7),
		TokenDigest: hex.EncodeToString(token[:]), Deadline: park.Add(5 * time.Second), ParkAt: park, ParkSequence: 10000 + uint64(index)*100,
	}
}

func callbackReceiptTestFact(scope callbackReceiptScope, kind string, sequence uint64) callbackSpoolReceipt {
	receipt := callbackSpoolReceipt{
		Scope: scope, Kind: kind, Sequence: scope.ParkSequence + sequence, At: scope.ParkAt.Add(time.Duration(sequence) * time.Millisecond),
	}
	switch kind {
	case "bridge":
		receipt.Leg, receipt.Peer = scope.Station, scope.Recipient
	case "station_terminal":
		receipt.Leg = scope.Station
	case "recipient_terminal":
		receipt.Leg = scope.Recipient
	}
	return receipt
}

func callbackReceiptTestAck(receipt callbackSpoolReceipt, outcome string) callbackReceiptAck {
	return callbackReceiptAck{
		Boot: receipt.Scope.SwitchCore, Sequence: receipt.Sequence, Digest: receipt.Digest(), Outcome: outcome,
	}
}

func openCallbackReceiptTestSpool(t *testing.T, dir, boot string) *callbackReceiptSpool {
	t.Helper()
	opened, err := openCallbackReceiptSpool(dir, boot)
	if err != nil || opened == nil {
		t.Fatalf("could not open receipt spool: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	return opened
}

func closeCallbackReceiptTestSpool(t *testing.T, s *callbackReceiptSpool) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatalf("could not close receipt spool: %v", err)
	}
}

func assertCallbackReceiptOpenDenied(t *testing.T, s *callbackReceiptSpool, err error) {
	t.Helper()
	if s != nil {
		_ = s.Close()
		t.Fatal("invalid or unowned spool exposed a writer")
	}
	if err == nil {
		t.Fatal("invalid or unowned spool did not fail closed")
	}
}

func registerCallbackReceiptTestScope(t *testing.T, s *callbackReceiptSpool, scope callbackReceiptScope) {
	t.Helper()
	if err := s.Register(scope); err != nil {
		t.Fatalf("could not register exact callback scope: %v", err)
	}
}

func appendCallbackReceiptTestFact(t *testing.T, s *callbackReceiptSpool, receipt callbackSpoolReceipt) {
	t.Helper()
	if err := s.Append(receipt); err != nil {
		t.Fatalf("could not stage exact %s receipt %d: %v", receipt.Kind, receipt.Sequence, err)
	}
}

func assertCallbackReceiptAppendDenied(t *testing.T, s *callbackReceiptSpool, receipt callbackSpoolReceipt) {
	t.Helper()
	if err := s.Append(receipt); err == nil {
		t.Fatalf("invalid or changed %s receipt %d was accepted", receipt.Kind, receipt.Sequence)
	}
}

func ackCallbackReceiptTestFact(t *testing.T, s *callbackReceiptSpool, receipt callbackSpoolReceipt, outcome string) {
	t.Helper()
	if err := s.Acknowledge(callbackReceiptTestAck(receipt, outcome)); err != nil {
		t.Fatalf("exact %s acknowledgment for receipt %d was denied: %v", outcome, receipt.Sequence, err)
	}
}

func assertCallbackReceiptPending(t *testing.T, s *callbackReceiptSpool, want ...callbackSpoolReceipt) {
	t.Helper()
	got, err := s.Pending()
	if err != nil || len(got) != len(want) {
		t.Fatalf("pending receipts: len=%d want=%d err=%v", len(got), len(want), err)
	}
	for index, receipt := range want {
		if got[index].Digest() != receipt.Digest() || got[index].Sequence != receipt.Sequence ||
			got[index].Scope.SwitchCore != receipt.Scope.SwitchCore {
			t.Fatalf("pending index %d got kind=%s, seq=%d, want kind=%s, seq=%d",
				index, got[index].Kind, got[index].Sequence, receipt.Kind, receipt.Sequence)
		}
	}
}

func assertCallbackReceiptFileMissing(t *testing.T, dir, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no staging file, got %v", err)
	}
}

func stageCallbackReceiptTestFailure(dir, name, staging string, state any, afterRename bool) error {
	path := filepath.Join(dir, staging)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(file).Encode(state)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if afterRename {
		return os.Rename(path, filepath.Join(dir, name))
	}
	return nil
}
