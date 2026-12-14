//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
)

const (
	terminalCustodyPhysicalPlan   = "/station-terminal-plan"
	terminalCustodyPhysicalArm    = "/voice-runtime/terminal-custody-arm"
	terminalCustodyPhysicalBound  = "/voice-runtime/terminal-custody-bound"
	terminalCustodyPhysicalFirst  = "/voice-runtime/terminal-custody-first"
	terminalCustodyPhysicalSecond = "/voice-runtime/terminal-custody-second"
)

func TestNativeCallbackStationTerminalCustody(t *testing.T) {
	mode := os.Getenv("V2_VOICE_CALLBACK_STATION_TERMINAL_CUSTODY_QA")
	if mode == "" {
		t.Skip("requires the isolated protected terminal custody lab")
	}
	if (mode != "both" && mode != "partial") || os.Geteuid() != stationRelayFixtureUID || os.Getegid() != stationRelayFixtureUID {
		t.Fatal("terminal custody requires the disposable switch identity and explicit mode")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 42*time.Second)
	t.Cleanup(cancel)
	nonce := qaCallbackUUID(t)
	var plan terminalCustodyPlan
	var issuedAt time.Time
	trial := openPreparedProtectedRecipientTrial(t, ctx, password, 0, func(station *stationQualification, generation, recipient string) stationPermitWitness {
		permit := newStationPermitWitness(t, generation)
		issuedAt = time.Now().UTC().Truncate(time.Microsecond)
		permit.cutoff = issuedAt.Add(12 * time.Second)
		plan = terminalCustodyPlan{Tenant: qaCallbackUUID(t), Attempt: permit.attempt, Runtime: station.runtime,
			Core: station.boot, Generation: permit.generation, Recipient: recipient, Deadline: permit.cutoff,
			CaptureUntil: permit.cutoff.Add(20 * time.Second)}
		status := station.controlCommand("status", station.boot, permit, "-")
		_, mac, ok := strings.Cut(status, " 0 - ")
		if !ok {
			t.Fatal("could not provision the exact read-only switch status token")
		}
		scope := stationrelay.Scope{Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, Core: plan.Core,
			Generation: plan.Generation, Digest: permit.digest, StatusMAC: mac, IssuedAt: issuedAt, Deadline: plan.Deadline}
		if err := publishStationRelayFixture(scope, password); err != nil {
			t.Fatal(err)
		}
		publishPhysicalTerminalCustody(t, "scope.json", plan)
		fmt.Printf("STATION_TERMINAL_PROVISIONED %s %s %s %s %d %d\n", nonce, plan.Attempt, plan.Core, plan.Recipient,
			plan.Deadline.UnixMicro(), plan.CaptureUntil.UnixMicro())
		setup, done := context.WithDeadline(ctx, plan.Deadline.Add(-2*time.Second))
		defer done()
		waitStationRelayFixtureBarrier(t, setup, terminalCustodyPhysicalArm, nonce, 10*time.Second)
		if station.api(t, "global_getvar core_uuid") != plan.Core || time.Until(plan.Deadline) <= 2*time.Second {
			t.Fatal("prepared station expired or lost its original switch before Arm")
		}
		return permit
	})

	park, commit := trial.agentPark, trial.status.commit.UTC()
	if park.sequence == 0 || park.sequence > math.MaxInt64 || park.at.Before(issuedAt) || !park.at.Before(plan.Deadline) ||
		commit.Before(issuedAt) || !commit.Before(plan.Deadline) || park.leg == plan.Recipient {
		t.Fatal("physical Park and signed Answer commitment did not match the original station scope")
	}
	checkpoint := stationrelay.ParkCheckpoint{Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime,
		Core: plan.Core, Generation: plan.Generation,
		Park: stationrelay.Fact{Leg: park.leg, Sequence: int64(park.sequence), RawAt: park.at.UTC()}, CommitAt: commit}
	publishPhysicalTerminalCustody(t, "park.json", checkpoint)
	fmt.Printf("STATION_TERMINAL_ANCHOR_PUBLISHED %s\n", nonce)
	setup, stopSetup := context.WithDeadline(ctx, plan.Deadline.Add(-time.Second))
	defer stopSetup()
	waitStationRelayFixtureBarrier(t, setup, terminalCustodyPhysicalBound, nonce, 5*time.Second)
	trial.join()
	trial.assertBridgeDenied()
	trial.admitRecipient(plan.CaptureUntil.Add(-time.Second), nil)
	trial.assertBridgeDenied()
	if trial.api("uuid_exists "+park.leg) != "true" || trial.api("uuid_exists "+plan.Recipient) != "true" {
		t.Fatal("both exact unbridged legs were not live after recipient admission")
	}
	fmt.Printf("STATION_TERMINAL_DUAL_PARKED %s %s %s %d %d %d\n", nonce, park.leg, plan.Recipient, park.sequence,
		park.at.UnixMicro(), commit.UnixMicro())

	completePhysicalTerminalCustody(t, ctx, trial, plan, nonce, issuedAt)
}

func completePhysicalTerminalCustody(t *testing.T, ctx context.Context, trial *protectedRecipientTrial,
	plan terminalCustodyPlan, nonce string, issuedAt time.Time) {
	t.Helper()
	capture, stopCapture := context.WithDeadline(ctx, plan.CaptureUntil.Add(-2*time.Second))
	defer stopCapture()
	waitStationRelayFixtureBarrier(t, capture, terminalCustodyPhysicalFirst, nonce, 9*time.Second)
	trial.closeStation()
	first := trial.await("independent exact first Agent terminal", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_HANGUP_COMPLETE" && event.core == plan.Core && event.leg == trial.request.Agent &&
			event.context == "voice-callback-station" && event.direction == "inbound" && event.cause == "NORMAL_CLEARING"
	})
	if first.sequence <= trial.parkSequence || first.at.Before(issuedAt) || first.at.After(time.Now()) ||
		trial.api("uuid_exists "+plan.Recipient) != "true" {
		t.Fatal("the genuine first Agent BYE did not leave the independently parked recipient available for the second termination")
	}
	fmt.Printf("STATION_TERMINAL_FIRST %s %s %d %d\n", nonce, first.leg, first.sequence, first.at.UnixMicro())
	waitStationRelayFixtureBarrier(t, capture, terminalCustodyPhysicalSecond, nonce, 12*time.Second)
	trial.killBridgeLeg(plan.Recipient)
	bye := trial.recipient.await(t, capture, "BYE")
	if bye.callID != plan.Recipient {
		t.Fatal("the second physical BYE addressed a different recipient")
	}
	trial.recipient.reply(t, bye, 200)
	second := trial.hangupRecipient()
	if second.sequence <= first.sequence || second.at.Before(issuedAt) || second.at.After(time.Now()) || second.cause != "NORMAL_CLEARING" {
		t.Fatal("the independent recipient terminal did not follow the original first terminal")
	}
	fmt.Printf("STATION_TERMINAL_SECOND %s %s %d %d\n", nonce, second.leg, second.sequence, second.at.UnixMicro())
	trial.assertDialCount(1)
	trial.assertDrained()
	trial.assertNoBridge()
	assertPhysicalTerminalCustodyEvents(t, trial)
	fmt.Printf("STATION_TERMINAL_DRAINED %s\n", nonce)
}

func publishPhysicalTerminalCustody(t *testing.T, name string, value any) {
	t.Helper()
	var boundary unix.Stat_t
	if err := unix.Lstat(terminalCustodyPhysicalPlan, &boundary); err != nil || boundary.Uid != stationRelayFixtureUID ||
		boundary.Gid != stationRelayFixtureUID || boundary.Mode&(unix.S_IFMT|0o7777) != unix.S_IFDIR|0o2750 {
		t.Fatal("terminal custody plan directory escaped the disposable fixture boundary")
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.CreateTemp(terminalCustodyPhysicalPlan, ".custody-plan-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := file.Chmod(0440); err != nil {
		t.Fatal(err)
	}
	if err := file.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, file.Name(), unix.AT_FDCWD,
		filepath.Join(terminalCustodyPhysicalPlan, name), unix.RENAME_NOREPLACE); err != nil {
		t.Fatal(err)
	}
	if err := syncObservationDirectory(terminalCustodyPhysicalPlan); err != nil {
		t.Fatal(err)
	}
}

func assertPhysicalTerminalCustodyEvents(t *testing.T, trial *protectedRecipientTrial) {
	t.Helper()
	terminalCounts := map[string]int{}
	for _, event := range trial.seen {
		if event.attempt == trial.request.Attempt && event.marker == qaCallbackCallee && !trial.nativeRecipient(event) {
			t.Fatal("the independent native observer found another recipient for the same attempt")
		}
		if event.kind == "CHANNEL_HANGUP_COMPLETE" && event.core == trial.request.Core &&
			(event.leg == trial.request.Agent || event.leg == trial.request.Recipient) {
			terminalCounts[event.leg]++
		}
	}
	if terminalCounts[trial.request.Agent] != 1 || terminalCounts[trial.request.Recipient] != 1 {
		t.Fatal("the independent native observer did not see exactly one terminal for each prepared leg")
	}
}
