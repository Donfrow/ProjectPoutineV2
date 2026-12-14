//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNativeCallbackStationWindowedBridge(t *testing.T) {
	if os.Getenv("V2_CALLBACK_STATION_WINDOWED_BRIDGE_QA") != "1" {
		t.Skip("requires the disposable protected switch and dedicated bridge signer")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	keyText, err := os.ReadFile("/voice-runtime/station-bridge-key")
	if err != nil || !observerPassword.Match(keyText) {
		t.Fatal("missing exact disposable bridge signing key")
	}
	key, err := hex.DecodeString(string(keyText))
	if err != nil || len(key) != sha256.Size {
		t.Fatal("invalid disposable bridge signing key")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	defer cancel()
	for index, scenario := range []struct {
		name string
		mode string
		run  func(*protectedRecipientTrial, []byte)
	}{
		{"exact bridge after recipient admission cutoff with reciprocal PCMU", "ready-windowed-bridge", qualifyWindowedBridge},
		{"ordinary windowed permit cannot accept scoped bridge", "ready-windowed", rejectUnoptedWindowedBridge},
		{"queued bridge crosses its own cutoff with both legs live", "ready-windowed-bridge-hold", expireQueuedWindowedBridge},
		{"existing revoke wins before scoped bridge", "ready-windowed-bridge", revokeBeforeWindowedBridge},
		{"native Agent BYE wins before scoped bridge", "ready-windowed-bridge", stationByeBeforeWindowedBridge},
		{"native recipient BYE wins before scoped bridge", "ready-windowed-bridge", recipientByeBeforeWindowedBridge},
	} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			trialCtx, stop := context.WithTimeout(ctx, 12*time.Second)
			t.Cleanup(stop)
			trial := openModeProtectedRecipientTrial(t, trialCtx, password, 8*time.Second, scenario.mode, nil)
			if hmac.Equal(trial.station.key, key) {
				t.Fatal("bridge fixture reused its station signing key")
			}
			scenario.run(trial, key)
			trial.closeStation()
			trial.assertDrained()
		}) {
			return
		}
	}
}

type nativeWindowedBridgeGrant struct {
	station, recipient    string
	request, grant, proof string
	executeUntil          time.Time
}

func newNativeWindowedBridgeGrant(q *protectedRecipientTrial, cutoff time.Time) nativeWindowedBridgeGrant {
	request := qaCallbackUUID(q.t)
	proof := sha256.Sum256([]byte(request))
	return nativeWindowedBridgeGrant{station: q.request.Agent, recipient: q.request.Recipient,
		request: request, grant: qaCallbackUUID(q.t), proof: hex.EncodeToString(proof[:]), executeUntil: cutoff}
}

func (grant nativeWindowedBridgeGrant) command(q *protectedRecipientTrial, key []byte) string {
	arguments := strings.Join([]string{"bridge-window", q.station.boot, q.station.runtime, q.permit.generation,
		q.permit.attempt, q.permit.digest, grant.station, grant.recipient, grant.request, grant.grant, grant.proof,
		strconv.FormatInt(q.permit.cutoff.UnixMicro(), 10), strconv.FormatInt(grant.executeUntil.UnixMicro(), 10)}, " ")
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("station-v2 " + arguments))
	return "poutine_station_guard " + arguments + " " + hex.EncodeToString(mac.Sum(nil))
}

func readyWindowedBridgePair(q *protectedRecipientTrial, admissionCutoff time.Time) *qaTransferLeg {
	q.t.Helper()
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, q.station.boot, q.permit, admissionCutoff,
		q.request.Recipient), "+OK station-ok")
	mediaCtx, stop := context.WithCancel(q.ctx)
	q.agent = &qaTransferLeg{sip: q.dialog, rtp: q.agentRTP, peer: qaLoopback(q.agentMediaPort),
		seed: sha256.Sum256([]byte{61}), cancel: stop}
	sent := make(chan struct{})
	go func() { defer close(sent); q.agent.send(mediaCtx) }()
	q.t.Cleanup(func() { stop(); <-sent })
	var recipientMedia *qaTransferLeg
	q.admitRecipient(time.Now().Add(8*time.Second), func(invite qaCallbackSIPRequest) {
		recipientMedia = q.recipient.media(q.t, q.ctx, invite, 99)
	})
	decision := q.recipient.permit.decisions[0]
	if !decision.arrival.at.Before(admissionCutoff) || !decision.at.Before(admissionCutoff) {
		q.t.Fatal("recipient bypassed the earlier kernel admission window")
	}
	q.rejectStockBridge(q.request.Agent, q.request.Recipient)
	q.rejectStockBridge(q.request.Recipient, q.request.Agent)
	q.assertBridgeDenied()
	q.verifyNoBridgeMetadata()
	q.verifyBridgeSilence(recipientMedia)
	q.assertNoBridge()
	return recipientMedia
}

func requireWindowedBridgeReply(q *protectedRecipientTrial, command, want string) {
	q.t.Helper()
	if reply := q.api(command); reply != want {
		q.t.Fatalf("scoped native bridge returned %q, want %q", reply, want)
	}
}

func qualifyWindowedBridge(q *protectedRecipientTrial, key []byte) {
	requireWindowedBridgeReply(q, signedStationJoin(q.station, "join-bridge", q.station.boot, q.permit, q.request.Recipient), "-ERR station-identity")
	admissionCutoff := stationAdmissionWindowCutoff(q, 1700*time.Millisecond)
	media := readyWindowedBridgePair(q, admissionCutoff)
	qaWait(q.t, q.ctx, time.Until(admissionCutoff)+25*time.Millisecond)
	requireStationWindowStillCommitted(q, admissionCutoff)
	grant := newNativeWindowedBridgeGrant(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	command := grant.command(q, key)
	requireWindowedBridgeReply(q, grant.command(q, q.station.key), "-ERR station-auth")
	requireWindowedBridgeReply(q, strings.Replace(command, grant.proof, strings.Repeat("f", 64), 1), "-ERR station-auth")
	wrongPair := grant
	wrongPair.recipient = qaCallbackUUID(q.t)
	requireWindowedBridgeReply(q, wrongPair.command(q, key), "-ERR station-bridge-unavailable")
	expired := grant
	expired.executeUntil = time.Now().Add(-25 * time.Millisecond)
	requireWindowedBridgeReply(q, expired.command(q, key), "-ERR station-bridge-unavailable")
	q.assertBridgeDenied()
	q.verifyBridgeSilence(media)
	requireWindowedBridgeReply(q, command, "+OK station-bridge-queued "+grant.grant)
	q.awaitGuardStatus("bridge-committed")
	requireWindowedBridgeReply(q, command, "-ERR station-bridge-used")
	otherGrant := grant
	otherGrant.grant = qaCallbackUUID(q.t)
	requireWindowedBridgeReply(q, otherGrant.command(q, key), "-ERR station-bridge-used")
	q.verifyCommittedBridge(media)
	event := q.await("one exact native bridge following admitted recipient Park", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_BRIDGE" && event.core == q.request.Core && event.first == q.request.Agent && event.second == q.request.Recipient
	})
	commit, err := strconv.ParseInt(event.bridgeCommitMicros, 10, 64)
	if err != nil || event.sequence <= q.parkSequence || commit <= admissionCutoff.UnixMicro() || commit >= grant.executeUntil.UnixMicro() {
		q.t.Fatal("native bridge commitment missed its distinct earlier admission and bridge cutoffs")
	}
	q.closeStationDialog()
	q.recipient.reply(q.t, q.recipient.await(q.t, q.ctx, "BYE"), 200)
	q.hangupRecipient()
	q.closeStation()
	q.assertDialCount(1)
	q.countExactBridgeCommit()
}

func rejectUnoptedWindowedBridge(q *protectedRecipientTrial, key []byte) {
	media := readyWindowedBridgePair(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	grant := newNativeWindowedBridgeGrant(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	requireWindowedBridgeReply(q, grant.command(q, key), "-ERR station-bridge-unavailable")
	finishUnbridgedWindowedPair(q, media)
}

func expireQueuedWindowedBridge(q *protectedRecipientTrial, key []byte) {
	media := readyWindowedBridgePair(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	grant := newNativeWindowedBridgeGrant(q, stationAdmissionWindowCutoff(q, 1200*time.Millisecond))
	command := grant.command(q, key)
	requireWindowedBridgeReply(q, command, "+OK station-bridge-queued "+grant.grant)
	q.awaitGuardStatus("bridge-window-waiting")
	for _, leg := range []string{q.request.Agent, q.request.Recipient} {
		if q.api("uuid_exists "+leg) != "true" {
			q.t.Fatal("short bridge deadline did not start with both protected legs live")
		}
	}
	if reply := q.api("poutine_callback_guard release " + q.request.Attempt); !strings.HasPrefix(reply, "-ERR ") {
		q.t.Fatal("stock release took authority over the scoped hold")
	}
	q.verifyBridgeSilence(media)
	q.awaitGuardStatus("bridge-denied-expired")
	if time.Now().Before(grant.executeUntil) || !time.Now().Before(q.permit.cutoff) {
		q.t.Fatal("queued bridge did not expire inside the original station window")
	}
	finishUnbridgedWindowedPair(q, media)
	q.terminateStationDialog(true)
}

func revokeBeforeWindowedBridge(q *protectedRecipientTrial, key []byte) {
	media := readyWindowedBridgePair(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	grant := newNativeWindowedBridgeGrant(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	q.revoke()
	requireWindowedBridgeReply(q, grant.command(q, key), "-ERR station-bridge-unavailable")
	finishUnbridgedWindowedPair(q, media)
}

func stationByeBeforeWindowedBridge(q *protectedRecipientTrial, key []byte) {
	media := readyWindowedBridgePair(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	grant := newNativeWindowedBridgeGrant(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	q.closeStationDialog()
	q.station.requireTerminal(q.t, q.permit, q.status)
	requireWindowedBridgeReply(q, grant.command(q, key), "-ERR station-bridge-unavailable")
	finishUnbridgedWindowedPair(q, media)
}

func recipientByeBeforeWindowedBridge(q *protectedRecipientTrial, key []byte) {
	media := readyWindowedBridgePair(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	grant := newNativeWindowedBridgeGrant(q, stationAdmissionWindowCutoff(q, 1800*time.Millisecond))
	q.endBridgeRecipient()
	q.hangupRecipient()
	requireWindowedBridgeReply(q, grant.command(q, key), "-ERR station-bridge-unavailable")
	q.verifyBridgeSilence(media)
	q.assertNoBridge()
	q.assertDialCount(1)
}

func finishUnbridgedWindowedPair(q *protectedRecipientTrial, media *qaTransferLeg) {
	q.t.Helper()
	q.verifyBridgeSilence(media)
	q.verifyNoBridgeMetadata()
	q.assertNoBridge()
	q.endBridgeRecipient()
	q.hangupRecipient()
	q.assertDialCount(1)
}
