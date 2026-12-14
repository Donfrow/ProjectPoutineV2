//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
)

func TestNativeCallbackStationBridgeQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_BRIDGE_QA") != "1" {
		t.Skip("requires the disposable joined protected bridge switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(t.Context(), qaCallbackTestLimit)
	defer cancel()
	for index, scenario := range []struct {
		name string
		ttl  time.Duration
		run  func(*protectedRecipientTrial)
	}{
		{"ordinary UUID bridge refused before join in both orders", 6 * time.Second, (*protectedRecipientTrial).denyOrdinaryBridge},
		{"admission-only join cannot upgrade to bridge", 6 * time.Second, (*protectedRecipientTrial).denyBridgeUpgrade},
		{"one exact guarded bridge with reciprocal PCMU and terminal evidence", 6 * time.Second, (*protectedRecipientTrial).bridgeExact},
		{"signed revoke while guarded bridge is staged", 6 * time.Second, (*protectedRecipientTrial).revokeStagedBridge},
		{"native Agent BYE while guarded bridge is staged", 6 * time.Second, (*protectedRecipientTrial).endStagedBridge},
		{"original cutoff expires with both bridged candidates live", 2200 * time.Millisecond, (*protectedRecipientTrial).expireStagedBridge},
	} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			trial := openProtectedRecipientTrial(t, ctx, password, scenario.ttl)
			scenario.run(trial)
			trial.closeStation()
			trial.assertDrained()
		}) {
			return
		}
	}
}

func (q *protectedRecipientTrial) denyOrdinaryBridge() {
	q.t.Helper()
	code, digest := qaStationCode(q.t)
	station := qaOpenTransferLeg(q.t, q.ctx, localsip.Station, code, 93)
	ordinary := q.await("second live ordinary station", func(e qaCallbackNative) bool {
		return e.parked("voice-switch", "7004", eslStationID) && e.core == q.request.Core && e.digest == digest
	})
	before := q.bridgeMetadata(q.request.Agent, ordinary.leg)
	q.rejectStockBridge(q.request.Agent, ordinary.leg)
	q.rejectStockBridge(ordinary.leg, q.request.Agent)
	if after := q.bridgeMetadata(q.request.Agent, ordinary.leg); before != after {
		q.t.Fatal("refused ordinary UUID bridge changed channel bridge metadata")
	}
	if q.api("uuid_exists "+q.request.Agent) != "true" || q.api("uuid_exists "+ordinary.leg) != "true" {
		q.t.Fatal("ordinary denial unexpectedly terminated one of the two live endpoints")
	}
	if err := station.sip.Terminate(q.ctx); err != nil {
		q.t.Fatalf("ordinary station did not complete its SIP BYE: %v", err)
	}
	station.cancel()
	q.await("ordinary station terminal", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_HANGUP_COMPLETE" && e.core == q.request.Core && e.leg == ordinary.leg
	})
	q.assertNoBridge()
}

func (q *protectedRecipientTrial) bridgeMetadata(first, second string) [6]string {
	q.t.Helper()
	var result [6]string
	for index, leg := range []string{first, second} {
		for variable, name := range []string{"bridge_uuid", "signal_bond", "last_bridge_to"} {
			result[index*3+variable] = q.api("uuid_getvar " + leg + " " + name)
			if eslUUID(result[index*3+variable]) {
				q.t.Fatalf("uncommitted channel carried %s peer metadata", name)
			}
		}
	}
	return result
}

func (q *protectedRecipientTrial) denyBridgeUpgrade() {
	q.t.Helper()
	q.join()
	q.assertAlternateJoinDenied("join-bridge")
	q.assertBridgeDenied()
	q.assertDialCount(0)
	q.assertNoBridge()
}

func (q *protectedRecipientTrial) assertAlternateJoinDenied(verb string) {
	q.t.Helper()
	command := signedStationJoin(q.station, verb, q.station.boot, q.permit, q.request.Recipient)
	if reply := q.api(command); reply != "-ERR station-used" {
		q.t.Fatalf("switch replaced an existing protected join with %s: %s", verb, reply)
	}
}

func (q *protectedRecipientTrial) readyBridgePair(parkCutoff time.Time) *qaTransferLeg {
	q.t.Helper()
	q.joinMode("join-bridge")
	q.assertAlternateJoinDenied("join")
	q.assertBridgeDenied()
	mediaCtx, stopMedia := context.WithCancel(q.ctx)
	q.agent = &qaTransferLeg{sip: q.dialog, rtp: q.agentRTP, peer: qaLoopback(q.agentMediaPort),
		seed: sha256.Sum256([]byte{61}), cancel: stopMedia}
	sent := make(chan struct{})
	go func() { defer close(sent); q.agent.send(mediaCtx) }()
	q.t.Cleanup(func() { stopMedia(); <-sent })
	var recipientMedia *qaTransferLeg
	q.admitRecipient(parkCutoff, func(invite qaCallbackSIPRequest) {
		recipientMedia = q.recipient.media(q.t, q.ctx, invite, 99)
	})
	q.rejectStockBridge(q.request.Agent, q.request.Recipient)
	q.rejectStockBridge(q.request.Recipient, q.request.Agent)
	q.verifyNoBridgeMetadata()
	q.assertNoBridge()
	return recipientMedia
}

func (q *protectedRecipientTrial) queueBridge(mode string) {
	q.t.Helper()
	if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " " + mode); reply != "+OK bridge-queued" {
		q.t.Fatalf("could not queue guarded protected bridge %s: %s", mode, reply)
	}
}

func (q *protectedRecipientTrial) releaseBridge() {
	q.t.Helper()
	if reply := q.api("poutine_callback_guard release " + q.request.Attempt); reply != "+OK bridge-released" {
		q.t.Fatalf("could not release guarded protected bridge: %s", reply)
	}
}

func (q *protectedRecipientTrial) assertBridgeReplayDenied() {
	q.t.Helper()
	if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " ready"); reply != "-ERR bridge-already-requested" {
		q.t.Fatalf("guarded protected bridge replay did not preserve its one-shot fence: %s", reply)
	}
}

func (q *protectedRecipientTrial) bridgeExact() {
	q.t.Helper()
	media := q.readyBridgePair(q.request.Deadline)
	q.verifyBridgeSilence(media)
	q.queueBridge("ready")
	q.awaitGuardStatus("bridge-committed")
	q.verifyCommittedBridge(media)
	event := q.await("protected pair's exact native bridge sequence", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_BRIDGE" && e.core == q.request.Core && e.first == q.request.Agent && e.second == q.request.Recipient
	})
	if event.sequence <= q.parkSequence {
		q.t.Fatal("bridge did not follow exact native recipient Park")
	}
	q.assertBridgeReplayDenied()
	q.closeStationDialog()
	bye := q.recipient.await(q.t, q.ctx, "BYE")
	q.recipient.reply(q.t, bye, 200)
	q.hangupRecipient()
	q.closeStation()
	q.assertDialCount(1)
	q.countExactBridgeCommit()
	for _, observed := range q.seen {
		if observed.kind != "CHANNEL_BRIDGE" || (observed.first != q.request.Agent && observed.second != q.request.Agent &&
			observed.first != q.request.Recipient && observed.second != q.request.Recipient) {
			continue
		}
		if observed != event {
			q.t.Fatal("a second or mismatched native bridge involved a protected leg")
		}
	}
	q.t.Log("both exact native terminals followed the one protected bridge")
}

func (q *protectedRecipientTrial) revokeStagedBridge() {
	q.t.Helper()
	media := q.readyBridgePair(q.request.Deadline)
	q.queueBridge("block")
	q.awaitGuardStatus("bridge-waiting")
	q.verifyBridgeSilence(media)
	q.revoke()
	if !time.Now().Before(q.request.Deadline) {
		q.t.Fatal("signed revoke did not complete before original bridge cutoff")
	}
	q.finishDeniedBridge(media, "bridge-denied-terminal")
}

func (q *protectedRecipientTrial) endStagedBridge() {
	q.t.Helper()
	media := q.readyBridgePair(q.request.Deadline)
	q.queueBridge("peer-block")
	q.awaitGuardStatus("bridge-peer-waiting")
	q.verifyBridgeSilence(media)
	q.closeStationDialog()
	q.station.requireTerminal(q.t, q.permit, q.status)
	if !time.Now().Before(q.request.Deadline) {
		q.t.Fatal("exact Agent BYE was not witnessed before original bridge cutoff")
	}
	q.finishDeniedBridge(media, "bridge-denied-terminal")
}

func (q *protectedRecipientTrial) expireStagedBridge() {
	q.t.Helper()
	// Keep signaling alive across the original authorization cutoff. Native
	// admission and bridge still inherit the exact earlier station deadline.
	media := q.readyBridgePair(time.Now().Add(8 * time.Second))
	q.queueBridge("block")
	q.awaitGuardStatus("bridge-waiting")
	q.verifyBridgeSilence(media)
	qaWait(q.t, q.ctx, time.Until(q.request.Deadline)+25*time.Millisecond)
	for _, leg := range []string{q.request.Agent, q.request.Recipient} {
		if q.api("uuid_exists "+leg) != "true" {
			q.t.Fatal("expiry control requires both exact legs live at barrier release")
		}
	}
	q.finishDeniedBridge(media, "bridge-denied-expired")
	// The native denial may already have started BYE before the client starts
	// cleanup. Both exact SIP directions still require independent terminal
	// evidence in closeStation.
	q.terminateStationDialog(true)
}

func (q *protectedRecipientTrial) finishDeniedBridge(media *qaTransferLeg, want string) {
	q.t.Helper()
	q.releaseBridge()
	q.awaitGuardStatus(want)
	q.assertBridgeReplayDenied()
	q.verifyBridgeSilence(media)
	q.verifyNoBridgeMetadata()
	q.assertNoBridge()
	q.endBridgeRecipient()
	q.hangupRecipient()
	q.assertDialCount(1)
}
