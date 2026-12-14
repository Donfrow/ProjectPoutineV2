//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
)

func TestNativeTransferredStationClaimRetirement(t *testing.T) {
	if os.Getenv("V2_CALLBACK_DISPOSABLE_TERMINAL_RETIRE") != "1" {
		t.Skip("requires the dedicated deny-all protected SIP retirement rehearsal")
	}
	marker, err := os.ReadFile("/voice-runtime/fresh-claim-retire-fixture")
	if err != nil || string(marker) != "disposable-terminal-claim" || os.Geteuid() != 65532 || os.Getegid() != 65532 {
		t.Fatal("unrecognized native retirement rehearsal")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	issued := time.Now().UTC().Truncate(time.Microsecond)
	trial := openProtectedRecipientTrial(t, ctx, password, 5*time.Second)
	trial.join()
	trial.assertBridgeDenied()
	q, permit := trial.station, trial.permit
	lease := stationrelay.Scope{
		Tenant: qaCallbackUUID(t), Attempt: permit.attempt, Runtime: q.runtime, Core: q.boot, Generation: permit.generation,
		Digest: permit.digest, IssuedAt: issued, Deadline: permit.cutoff.UTC(),
	}
	status := strings.Fields(q.controlCommand("status", q.boot, permit, "-"))
	lease.StatusMAC = status[len(status)-1]
	var key [32]byte
	copy(key[:], q.key)
	if err := stationrelay.RetireExpiredTransferredTerminal(ctx, lease, password, key, trial.request.Agent,
		trial.request.Recipient, trial.status.commit); err == nil {
		t.Fatal("transferred retirement accepted the live original permit")
	}
	trial.closeStation()
	trial.assertDrained()
	terminal := q.awaitState(t, permit, "terminal", time.Second)
	qaWait(t, ctx, time.Until(permit.cutoff)+20*time.Millisecond)
	if err := stationrelay.CheckExpiredTransferredTerminal(ctx, lease, password, terminal.channel, trial.request.Recipient, terminal.commit); err != nil {
		t.Fatal("exact terminal and recipient absence check failed:", err)
	}
	for range 2 {
		if err := stationrelay.RetireExpiredTransferredTerminal(ctx, lease, password, key, terminal.channel,
			trial.request.Recipient, terminal.commit); err != nil {
			t.Fatal("exact transferred retirement acknowledgement failed:", err)
		}
		if got := q.awaitState(t, permit, "terminal", time.Second); got != terminal {
			t.Fatal("native retirement changed the original signed terminal")
		}
	}
	if reply := q.control(t, "open", q.boot, stationPermitWitness{generation: permit.generation}, "-"); reply != "-ERR station-retired" {
		t.Fatalf("disposable signed generation reopen was not refused: %q", reply)
	}
	fresh := newStationPermitWitness(t, permit.generation)
	fresh.cutoff = time.Now().Add(time.Second).Truncate(time.Microsecond)
	if reply := q.control(t, "arm", q.boot, fresh, "ready"); reply != "-ERR station-retired" {
		t.Fatalf("disposable fresh permit in the retired generation was not refused: %q", reply)
	}
	trial.assertNoBridge()
	t.Log("native joined admission-only permit, both channels absent, signed terminal preserved after two retire acknowledgements, reopen and arm denied")
}
