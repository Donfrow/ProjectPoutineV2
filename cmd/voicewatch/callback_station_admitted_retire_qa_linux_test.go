//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
)

func TestNativeAdmittedStationClaimRetirement(t *testing.T) {
	testNativeAdmittedStationClaimRetirement(t, false, false)
}

func TestNativeBridgedFixtureClaimRetirement(t *testing.T) {
	testNativeAdmittedStationClaimRetirement(t, true, false)
}

func TestNativeReciprocalFixtureClaimRetirement(t *testing.T) {
	testNativeAdmittedStationClaimRetirement(t, true, true)
}

func testNativeAdmittedStationClaimRetirement(t *testing.T, bridged, reciprocal bool) {
	if os.Getenv("V2_CALLBACK_DISPOSABLE_TERMINAL_RETIRE") != "1" {
		t.Skip("requires a dedicated deny-all expired admission fixture")
	}
	marker, err := os.ReadFile("/voice-runtime/fresh-claim-retire-fixture")
	if err != nil || string(marker) != "disposable-terminal-claim" || os.Geteuid() != 65532 || os.Getegid() != 65532 {
		t.Fatal("unrecognized isolated retirement fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	t.Cleanup(cancel)
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	issued := time.Now().UTC().Truncate(time.Microsecond)
	q := openModeProtectedRecipientTrial(t, ctx, password, 8*time.Second, "ready-windowed-receipt-park-bridge", nil)
	effective := stationAdmissionWindowCutoff(q, 900*time.Millisecond).UTC()
	p := q.permit
	lease := qaCallbackUUID(t)
	fields := []string{"join-admission-window-physical", q.station.boot, q.station.runtime, p.generation, p.attempt, p.digest,
		strconv.FormatInt(p.cutoff.UnixMicro(), 10), strconv.FormatInt(effective.UnixMicro(), 10), q.request.Recipient, lease}
	signature := hmac.New(sha256.New, q.station.key)
	_, _ = signature.Write([]byte("station-v2 " + strings.Join(fields, " ")))
	requireStationAdmissionWindowReply(q, "poutine_station_guard "+strings.Join(fields, " ")+" "+hex.EncodeToString(signature.Sum(nil)), "+OK station-ok")
	originate := q.originate()
	invite := q.recipient.await(t, q.ctx, "INVITE")
	admissionKey := readFixtureNativeHex(t, "/voice-runtime/station-recipient-admission-key")
	seed := readFixtureNativeHex(t, "/voice-runtime/station-recipient-receipt-signing-seed")
	signer := ed25519.NewKeyFromSeed(seed)
	plan := recipientProvenancePlan{Nonce: qaCallbackUUID(t), SwitchCore: q.station.boot, Runtime: q.station.runtime,
		AdapterBoot: p.generation, Attempt: p.attempt, CapabilityDigest: p.digest, Station: q.request.Agent, Recipient: q.request.Recipient,
		OriginalDeadline: p.cutoff.UTC(), EffectiveDeadline: effective, ReceiptPublicKey: hex.EncodeToString(signer.Public().(ed25519.PublicKey))}
	requireStationAdmissionWindowReply(q, plan.command(admissionKey, "recipient-admit-receipt", invite.branch,
		strconv.FormatUint(invite.seq, 10), strconv.FormatInt(invite.at.UnixNano(), 10), hex.EncodeToString(invite.wireHash[:])), "+OK recipient-admitted")
	conn, reader, err := qaESL(q.ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "api "+plan.command(admissionKey, "recipient-admission-status")+"\n\n"); err != nil {
		t.Fatal(err)
	}
	reply, err := readESLFrame(reader)
	if err != nil || reply.contentType != "api/response" || len(reply.body) > 512 {
		t.Fatal("could not read actual native recipient admission:", err)
	}
	proof := strings.Fields(string(reply.body))
	if len(proof) != 9 || proof[0] != "+OK" || proof[1] != "recipient-admission-park-receipt" {
		t.Fatal("real native Park admission did not return its signed receipt")
	}
	cseq, cseqErr := strconv.ParseUint(proof[3], 10, 32)
	sent, sentErr := strconv.ParseInt(proof[4], 10, 64)
	rx, rxErr := strconv.ParseInt(proof[5], 10, 64)
	committed, commitErr := strconv.ParseInt(proof[6], 10, 64)
	receipt := stationrelay.RecipientAdmissionReceipt{Branch: proof[2], CSeq: uint32(cseq), NativeSentUs: sent,
		KernelRxNs: rx, NativeCommitUs: committed, WireDigest: proof[7], Signature: proof[8]}
	if cseqErr != nil || sentErr != nil || rxErr != nil || commitErr != nil || !receipt.VerifyPark(stationrelay.RecipientAdmissionScope(plan)) {
		t.Fatal("real native Ed25519 admitted recipient did not verify")
	}
	if bridged {
		completeFixtureNativeBridge(t, q, invite, lease, effective, originate, reciprocal)
	} else {
		q.awaitGuardStatus("denied-expired")
		q.assertOriginate(originate, "-ERR ")
	}
	q.closeStation()
	q.assertDrained()
	terminal := q.station.awaitState(t, p, "terminal", time.Second)
	scope := stationrelay.Scope{Tenant: qaCallbackUUID(t), Attempt: p.attempt, Runtime: q.station.runtime, Core: q.station.boot,
		Generation: p.generation, Digest: p.digest, IssuedAt: issued, Deadline: p.cutoff.UTC()}
	status := strings.Fields(q.station.controlCommand("status", q.station.boot, p, "-"))
	scope.StatusMAC = status[len(status)-1]
	var stationKey [32]byte
	copy(stationKey[:], q.station.key)
	qaWait(t, ctx, time.Until(p.cutoff)+20*time.Millisecond)
	check := stationrelay.CheckExpiredAdmittedTerminal
	retire := stationrelay.RetireExpiredAdmittedTerminal
	if bridged {
		check = stationrelay.CheckExpiredBridgedFixtureTerminal
		retire = stationrelay.RetireExpiredBridgedFixtureTerminal
	}
	if err := check(ctx, scope, password, terminal.channel, q.request.Recipient, terminal.commit); err != nil {
		t.Fatal("exact admitted native readback did not qualify:", err)
	}
	for range 2 {
		if err := retire(ctx, scope, password, stationKey,
			terminal.channel, q.request.Recipient, terminal.commit); err != nil {
			t.Fatal("exact admitted native retirement acknowledgement failed:", err)
		}
	}
	if reply := q.station.control(t, "open", q.station.boot, stationPermitWitness{generation: p.generation}, "-"); reply != "-ERR station-retired" {
		t.Fatal("disposable retired generation unexpectedly reopened")
	}
	fresh := newStationPermitWitness(t, p.generation)
	fresh.cutoff = time.Now().Add(time.Second).Truncate(time.Microsecond)
	if reply := q.station.control(t, "arm", q.station.boot, fresh, "ready"); reply != "-ERR station-retired" {
		t.Fatal("disposable admitted generation unexpectedly armed again")
	}
	if bridged {
		q.countExactBridgeCommit()
		t.Log("real signed admission and one physical Bridge retained through exact A/B closure and two positive retire acknowledgements; generation cannot reopen or arm")
		return
	}
	q.assertNoBridge()
	t.Log("real native admitted Ed25519 proof, pre-Bridge expiry, exact terminal and absent recipients, two positive retire acknowledgements, reopen and arm denied")
}

func completeFixtureNativeBridge(t *testing.T, q *protectedRecipientTrial, invite qaCallbackSIPRequest,
	lease string, admissionCutoff time.Time, originate <-chan protectedRecipientOriginate, reciprocal bool) {
	t.Helper()
	mediaCtx, stopMedia := context.WithCancel(q.ctx)
	agent := &qaTransferLeg{sip: q.dialog, rtp: q.agentRTP, peer: qaLoopback(q.agentMediaPort),
		seed: sha256.Sum256([]byte{61}), cancel: stopMedia}
	done := make(chan struct{})
	go func() { defer close(done); agent.send(mediaCtx) }()
	t.Cleanup(func() { stopMedia(); <-done })
	recipient := q.recipient.media(t, q.ctx, invite, 99)
	q.recipient.reply(t, invite, 200)
	q.recipient.await(t, q.ctx, "ACK")
	park := q.await("exact native recipient Park before Bridge", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_PARK" && q.nativeRecipient(event)
	})
	q.assertOriginate(originate, "+OK "+q.request.Recipient)
	grant := qaCallbackUUID(t)
	proof := sha256.Sum256([]byte(grant))
	until := stationAdmissionWindowCutoff(q, 1800*time.Millisecond)
	fields := []string{"bridge-window-physical", q.station.boot, q.station.runtime, q.permit.generation,
		q.permit.attempt, q.permit.digest, q.request.Agent, q.request.Recipient, qaCallbackUUID(t), grant, lease,
		hex.EncodeToString(proof[:]), strconv.FormatUint(park.sequence, 10), strconv.FormatInt(park.at.UnixMicro(), 10),
		strconv.FormatInt(q.permit.cutoff.UnixMicro(), 10), strconv.FormatInt(admissionCutoff.UnixMicro(), 10),
		strconv.FormatInt(until.UnixMicro(), 10)}
	line := strings.Join(fields, " ")
	mac := hmac.New(sha256.New, readFixtureNativeHex(t, "/voice-runtime/station-bridge-key"))
	_, _ = mac.Write([]byte("station-v2 " + line))
	requireWindowedBridgeReply(q, "poutine_station_guard "+line+" "+hex.EncodeToString(mac.Sum(nil)), "+OK station-bridge-queued "+grant)
	q.awaitGuardStatus("bridge-committed")
	if reciprocal {
		q.agent = agent
		q.verifyCommittedBridge(recipient)
	} else {
		q.await("one actual native Bridge", func(event qaCallbackNative) bool {
			return event.kind == "CHANNEL_BRIDGE" && event.core == q.request.Core && event.first == q.request.Agent && event.second == q.request.Recipient
		})
	}
	q.closeStationDialog()
	q.recipient.reply(t, q.recipient.await(t, q.ctx, "BYE"), 200)
	q.hangupRecipient()
}

func readFixtureNativeHex(t *testing.T, path string) []byte {
	t.Helper()
	key, err := os.ReadFile(path)
	if err != nil || !observerPassword.Match(key) {
		t.Fatal("isolated native qualification key missing")
	}
	raw, err := hex.DecodeString(string(key))
	if err != nil || len(raw) != 32 {
		t.Fatal("isolated native qualification key was invalid")
	}
	return raw
}
