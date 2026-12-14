//go:build linux && amd64

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
)

func TestNativeStationTerminalClaimRetirement(t *testing.T) {
	testNativeTerminalRetirement(t, false)
}

func TestNativeStationPreparedCustodyClaimRetirement(t *testing.T) {
	testNativeTerminalRetirement(t, true)
}

func testNativeTerminalRetirement(t *testing.T, preparedCustody bool) {
	t.Helper()
	if os.Getenv("V2_CALLBACK_DISPOSABLE_TERMINAL_RETIRE") != "1" {
		t.Skip("requires dedicated deny-all protected SIP and terminal retirement rehearsal")
	}
	marker, err := os.ReadFile("/voice-runtime/fresh-claim-retire-fixture")
	if err != nil || string(marker) != "disposable-terminal-claim" || os.Geteuid() != 65532 || os.Getegid() != 65532 {
		t.Fatal("unrecognized private native terminal rehearsal")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	q := newStationQualification(t, ctx)
	generation := qaCallbackUUID(t)
	q.requireOK(t, q.control(t, "open", q.boot, stationPermitWitness{generation: generation}, "-"))
	issued := time.Now().UTC().Truncate(time.Microsecond)
	permit := q.arm(t, generation, 5*time.Second, "ready")
	q.provePositive(t, permit, false, false)
	terminal := q.awaitState(t, permit, "terminal", time.Second)
	lease := stationrelay.Scope{
		Tenant: qaCallbackUUID(t), Attempt: permit.attempt, Runtime: q.runtime, Core: q.boot, Generation: generation,
		Digest: permit.digest, IssuedAt: issued, Deadline: permit.cutoff.UTC(),
	}
	status := strings.Fields(q.controlCommand("status", q.boot, permit, "-"))
	lease.StatusMAC = status[len(status)-1]
	var key [32]byte
	copy(key[:], q.key)
	preparedRecipient := qaCallbackUUID(t)
	retire := func(commit time.Time) error {
		if preparedCustody {
			return stationrelay.RetireExpiredPreparedCustodyTerminal(ctx, lease, q.password, key, terminal.channel, preparedRecipient, commit)
		}
		return stationrelay.RetireExpiredTerminal(ctx, lease, q.password, key, terminal.channel, commit)
	}
	if err := retire(terminal.commit); err == nil {
		t.Fatal("terminal recovery accepted a live original cutoff")
	}
	qaWait(t, ctx, time.Until(permit.cutoff)+20*time.Millisecond)
	if preparedCustody {
		if err := stationrelay.CheckExpiredPreparedCustodyTerminal(ctx, lease, q.password, terminal.channel, preparedRecipient, terminal.commit); err != nil {
			t.Fatal("positive Park and exact absent prepared recipient did not qualify:", err)
		}
		t.Log("authenticated idle Station terminal and prepared recipient absence after real SIP Park")
	}
	if err := retire(terminal.commit.Add(time.Microsecond)); err == nil {
		t.Fatal("terminal recovery accepted a changed commitment")
	}
	for range 2 {
		if err := retire(terminal.commit); err != nil {
			t.Fatal("exact terminal retirement acknowledgement failed:", err)
		}
		if got := q.awaitState(t, permit, "terminal", time.Second); got != terminal {
			t.Fatal("native retirement changed the original terminal facts")
		}
	}
	if reply := q.control(t, "open", q.boot, stationPermitWitness{generation: generation}, "-"); reply != "-ERR station-retired" {
		t.Fatalf("disposable signed generation reopen was not refused: %q", reply)
	}
	fresh := newStationPermitWitness(t, generation)
	fresh.cutoff = time.Now().Add(time.Second).Truncate(time.Microsecond)
	if reply := q.control(t, "arm", q.boot, fresh, "ready"); reply != "-ERR station-retired" {
		t.Fatalf("disposable fresh permit in retired generation was not refused: %q", reply)
	}
	t.Log("real signed terminal preserved after two positive retirement acknowledgements; old generation reopen and new arm refused")
}
