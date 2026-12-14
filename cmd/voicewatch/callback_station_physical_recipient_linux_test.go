//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const physicalRecipientSignerDirectory = "/station-physical-admission"

type physicalRecipientStage struct {
	Scope           voicewire.CallbackPhysicalTransferScope `json:"scope"`
	ReadinessDigest string                                  `json:"readinessDigest"`
}

type physicalRecipientTestWindow struct {
	Attempt      string    `json:"attempt"`
	Station      string    `json:"station"`
	Recipient    string    `json:"recipient"`
	ExecuteUntil time.Time `json:"executeUntil"`
}

type physicalRecipientTrial struct {
	*qaCallbackTrial
	mode, nonce string
	boundAt     time.Time
	stage       physicalRecipientStage
	park        qaCallbackNative
	parkProof   bool
	bridgeMode  string
	parkPins    terminalCustodyRecipientPins
	nativeScope stationrelay.Scope
}

func openPhysicalRecipientTrial(t *testing.T, watch *qaCallbackTrial, mode, nonce string) *physicalRecipientTrial {
	t.Helper()
	if mode == "" {
		return nil
	}
	if mode != "live" && mode != "loss" {
		t.Fatal("unknown physical recipient fixture mode")
	}
	parkProof := os.Getenv("V2_CALLBACK_PHYSICAL_RECIPIENT_PARK_QA") != ""
	bridgeMode := os.Getenv(physicalBridgeNativeModeEnv)
	if bridgeMode != "" && (!parkProof || mode != "live" ||
		(bridgeMode != "live" && bridgeMode != "hold" && bridgeMode != "loss" && bridgeMode != "revoke")) {
		t.Fatal("physical bridge observation requires the exact live recipient Park topology and case")
	}
	if parkProof {
		if mode != "live" {
			t.Fatal("physical Park proof requires an actual first recipient grant")
		}
		awaitRecipientProvenanceEndpoints(watch, time.Now().Add(5*time.Second))
	} else {
		watch.recipient = qaOpenCallbackRecipientWithReader(t, protectedRecipientPort, protectedRecipientSwitchPort, qaKernelTimestampReader)
	}
	r := &physicalRecipientTrial{qaCallbackTrial: watch, mode: mode, nonce: nonce, boundAt: time.Now(), parkProof: parkProof, bridgeMode: bridgeMode}
	fmt.Printf("STATION_PHYSICAL_RECIPIENT_LISTENING %s\n", nonce)
	return r
}

func (r *physicalRecipientTrial) prepare(station *stationQualification, permit stationPermitWitness, setup stationPairOwnerRecord) {
	r.t.Helper()
	dir, err := openStationPairFixtureDirectory()
	if err != nil {
		r.t.Fatal(err)
	}
	defer unix.Close(dir)
	const stageFile = "admission-stage.json"
	if err := awaitStationPairOwnerFile(r.ctx, dir, stageFile, &r.stage, 10*time.Second); err != nil {
		r.t.Fatal(err)
	}
	stage := r.stage
	proof, err := hex.DecodeString(stage.ReadinessDigest)
	if err != nil || len(proof) != 32 || hex.EncodeToString(proof) != stage.ReadinessDigest || !eslValidPassword(stage.ReadinessDigest) ||
		!stage.Scope.Valid() || stage.Scope.Tenant != setup.Tenant || stage.Scope.Attempt != setup.Attempt ||
		stage.Scope.Runtime != setup.Runtime || !stage.Scope.Deadline.Equal(permit.cutoff) {
		r.t.Fatal("native recipient staging did not match the exact browser reservation and nonsecret readiness digest")
	}
	scope := r.awaitOriginalScope(station, permit, setup)
	r.nativeScope = scope
	if r.parkProof {
		pinDir, err := openStationExecutorFixtureDir(terminalCustodyRecipientPinsDir, 0o2750)
		if err != nil {
			r.t.Fatal(err)
		}
		defer unix.Close(pinDir)
		public, err := readStationWitnessInput(pinDir, "public-key", 64)
		if err != nil || !observerPassword.Match(public) {
			r.t.Fatal("could not pin the original native recipient Park public key")
		}
		r.parkPins = terminalCustodyRecipientPins{Nonce: stage.Scope.ReadinessNonce, CapabilityDigest: scope.Digest, ReceiptPublicKey: string(public)}
		body, err := json.Marshal(r.parkPins)
		if err != nil {
			r.t.Fatal(err)
		}
		if err := stageStationExecutorFixtureFile(pinDir, terminalCustodyRecipientPinsDir, "pins.json", body, 0o440); err != nil {
			r.t.Fatal(err)
		}
	}
	material := stationrelay.PhysicalAdmissionProvision{CallbackPhysicalTransferScope: stage.Scope, SwitchCore: scope.Core, AdapterBoot: scope.Generation,
		StationTokenDigest: scope.Digest, ReadinessDigest: stage.ReadinessDigest, IssuedAt: scope.IssuedAt,
		PhysicalBridge: os.Getenv("V2_CALLBACK_PHYSICAL_BRIDGE_NATIVE_QA") != ""}
	if !material.Valid() {
		r.t.Fatal("the original native scope did not qualify the isolated physical B signer")
	}
	body, err := json.Marshal(material)
	if err != nil {
		r.t.Fatal(err)
	}
	signer, err := openStationExecutorFixtureDir(physicalRecipientSignerDirectory, 0o2750)
	if err != nil {
		r.t.Fatal(err)
	}
	defer unix.Close(signer)
	for _, file := range []struct {
		name string
		body []byte
	}{
		{"station-key", []byte(hex.EncodeToString(station.key))}, {"esl-password", []byte(station.password)}, {"scope.json", body},
	} {
		if err := stageStationExecutorFixtureFile(signer, physicalRecipientSignerDirectory, file.name, file.body, 0o440); err != nil {
			r.t.Fatal(err)
		}
	}
	if err := syncObservationDirectory(physicalRecipientSignerDirectory); err != nil {
		r.t.Fatal(err)
	}
	fmt.Printf("STATION_PHYSICAL_RECIPIENT_SIGNER_READY %s %s\n", r.nonce, stage.Scope.Attempt)
}

func (r *physicalRecipientTrial) awaitOriginalScope(station *stationQualification, permit stationPermitWitness,
	setup stationPairOwnerRecord) stationrelay.Scope {
	r.t.Helper()
	ctx, stop := context.WithDeadline(r.ctx, permit.cutoff)
	defer stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		_, err := os.Lstat(stationRelayFixtureInput + "/scope.json")
		if err == nil {
			scope, err := readStationExecutorRelayFixtureScope(station, permit, setup)
			if err != nil {
				r.t.Fatal(err)
			}
			return scope
		}
		if !errors.Is(err, os.ErrNotExist) {
			r.t.Fatal("inspect original native claim scope:", err)
		}
		select {
		case <-ctx.Done():
			r.t.Fatal("could not bind physical recipient signer to the original committed native claim")
			return stationrelay.Scope{}
		case <-tick.C:
		}
	}
}

func (r *physicalRecipientTrial) qualify(station *stationQualification, permit stationPermitWitness, status stationGuardStatus) {
	r.t.Helper()
	scope := r.stage.Scope
	r.request = qaCallbackRequest{Attempt: scope.Attempt, Core: station.boot, Agent: status.channel, Recipient: scope.Recipient,
		Port: protectedRecipientPort, Deadline: permit.cutoff}
	window := r.awaitWindow()
	if r.parkProof {
		r.qualifySignedPark(window)
		if r.bridgeMode != "" {
			r.qualifyBridge(station, permit)
		}
		return
	}
	if r.mode == "loss" {
		r.recipient.observe(r.t, max(80*time.Millisecond, time.Until(window.ExecuteUntil)+60*time.Millisecond))
		if len(r.recipient.inviteArrivals) != 0 || r.sawNativeRecipient() || r.api("uuid_exists "+scope.Recipient) != "false" ||
			r.api("poutine_callback_guard status "+scope.Attempt) != "-ERR unknown-permit" {
			r.t.Fatal("lost physical transfer response still created a recipient permit, channel or wire INVITE")
		}
		if now := time.Now(); now.Before(window.ExecuteUntil) || !now.Before(permit.cutoff) ||
			station.awaitState(r.t, permit, "committed", 250*time.Millisecond) != status {
			r.t.Fatal("physical transfer loss did not leave the original exact A channel parked after the shorter recipient cutoff")
		}
		fmt.Printf("STATION_PHYSICAL_RECIPIENT_NO_DISPATCH %s %s\n", r.nonce, scope.Recipient)
		return
	}

	gate := qaNewRecipientPermit(scope.Attempt, scope.Recipient, r.boundAt, window.ExecuteUntil)
	gate.authorize = func(invite qaCallbackSIPRequest, arrival qaCallbackArrival) string {
		qaCheckReceiveClock(r.t, r.boundAt, arrival)
		if invite.wireHash == ([32]byte{}) || !arrival.at.Equal(invite.at) {
			r.t.Fatal("physical B guarded admission lacked its exact kernel arrival and wire digest")
		}
		if result := r.tryNativeAdmission(r.nativeAdmissionCommand(invite, arrival.at)); result != "+OK recipient-admitted" {
			return result
		}
		return "accepted"
	}
	r.recipient.permit = gate
	admit, stopAdmit := context.WithDeadline(r.ctx, gate.due)
	defer stopAdmit()
	invite := r.recipient.await(r.t, admit, "INVITE")
	if !gate.accepted || len(gate.decisions) != 1 || invite.callID != scope.Recipient || invite.attempt != scope.Attempt {
		r.t.Fatal("physical B did not receive exactly one authorized original transaction")
	}
	decision := gate.decisions[0]
	if decision.reason != "accepted" || decision.at.Before(invite.at) || !gate.beforeCutoff(decision.at) ||
		!gate.beforeCutoff(time.Now()) {
		r.t.Fatal("physical B could not answer within the exact earlier native admission window")
	}
	r.recipient.reply(r.t, invite, 200)
	ack, stopACK := context.WithDeadline(r.ctx, permit.cutoff)
	defer stopACK()
	r.recipient.await(r.t, ack, "ACK")
	answer := r.await("physical recipient answer", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_ANSWER" && r.nativeRecipient(event)
	})
	r.park = r.await("physical recipient Park", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_PARK" && r.nativeRecipient(event)
	})
	if answer.sequence <= r.agentPark.sequence || r.park.sequence <= answer.sequence ||
		answer.observedAt.Before(decision.at) || r.park.observedAt.Before(decision.at) || !r.park.observedAt.Before(permit.cutoff) ||
		r.api("poutine_callback_guard check-bridge "+scope.Attempt) != "-ERR bridge-denied" {
		r.t.Fatal("physical B Park did not follow exact guarded admission without bridge authority")
	}
	fmt.Printf("STATION_PHYSICAL_RECIPIENT_PARKED %s %s %d %d %d\n", r.nonce, scope.Recipient,
		invite.at.UnixMicro(), decision.at.UnixMicro(), r.park.sequence)
}

func (r *physicalRecipientTrial) awaitWindow() physicalRecipientTestWindow {
	r.t.Helper()
	dir, err := openStationWitnessDirectory(terminalCustodyPlanDirectory)
	if err != nil {
		r.t.Fatal(err)
	}
	defer unix.Close(dir)
	ctx, stop := context.WithDeadline(r.ctx, r.stage.Scope.Deadline)
	defer stop()
	const name = "admission-test.json"
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for terminalCustodyNameAbsent(dir, name) {
		select {
		case <-ctx.Done():
			r.t.Fatal("physical recipient lacks current committed transfer observation")
		case <-tick.C:
		}
	}
	var window physicalRecipientTestWindow
	if !readStationWitnessCanonical(dir, name, &window) || window.Attempt != r.request.Attempt || window.Station != r.request.Agent ||
		window.Recipient != r.request.Recipient || !stationPairExactUTC(window.ExecuteUntil) ||
		!window.ExecuteUntil.Before(r.request.Deadline) || !window.ExecuteUntil.After(r.boundAt) {
		r.t.Fatal("physical recipient did not find the original exact scoped transfer window")
	}
	return window
}

func (r *physicalRecipientTrial) sawNativeRecipient() bool {
	r.assertNoBridge()
	for _, event := range r.seen {
		if event.leg == r.request.Recipient || (event.attempt == r.request.Attempt && event.marker == qaCallbackCallee) {
			return true
		}
	}
	return false
}

func (r *physicalRecipientTrial) qualifySignedPark(window physicalRecipientTestWindow) {
	r.t.Helper()
	answer := r.await("physical recipient Answer from original subscriber", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_ANSWER" && r.nativeRecipient(event)
	})
	r.park = r.await("physical recipient Park from original subscriber", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_PARK" && r.nativeRecipient(event)
	})
	receipt, err := readRecipientProvenanceReceipt()
	if err != nil {
		r.t.Fatal(err)
	}
	plan := recipientProvenancePlan{Nonce: r.parkPins.Nonce, SwitchCore: r.nativeScope.Core, Runtime: r.nativeScope.Runtime,
		AdapterBoot: r.nativeScope.Generation, Attempt: r.nativeScope.Attempt, CapabilityDigest: r.nativeScope.Digest,
		Station: window.Station, Recipient: window.Recipient, OriginalDeadline: r.nativeScope.Deadline,
		EffectiveDeadline: window.ExecuteUntil, ReceiptPublicKey: r.parkPins.ReceiptPublicKey}
	receipt.verify(r.t, plan, r.agentPark.at, true)
	if answer.sequence <= r.agentPark.sequence || r.park.sequence <= answer.sequence ||
		answer.observedAt.Before(time.UnixMicro(receipt.NativeCommitUs)) || r.park.observedAt.Before(answer.observedAt) ||
		!r.park.at.Before(window.ExecuteUntil) ||
		(r.bridgeMode == "" && r.api("poutine_callback_guard check-bridge "+r.request.Attempt) != "-ERR bridge-denied") {
		r.t.Fatal("physical signed recipient Answer and Park did not preserve the exact pair and earlier cutoff")
	}
	fmt.Printf("STATION_PHYSICAL_RECIPIENT_PARKED %s %s %d %d %d\n", r.nonce, r.request.Recipient,
		receipt.KernelRxNs/1000, receipt.NativeCommitUs, r.park.sequence)
}

func (r *physicalRecipientTrial) qualifyBridge(station *stationQualification, permit stationPermitWitness) {
	r.t.Helper()
	dir, err := openStationWitnessDirectory(physicalBridgeAuditDir)
	if err != nil {
		r.t.Fatal(err)
	}
	defer unix.Close(dir)
	var audit stationrelay.PhysicalBridgeAudit
	for {
		audit, err = readPhysicalBridgeAudit(dir)
		if err == nil {
			break
		}
		if !terminalCustodyNameAbsent(dir, "bridge.json") || !time.Now().Before(permit.cutoff) {
			r.t.Fatal("await the original physical bridge grant audit:", err)
		}
		qaWait(r.t, r.ctx, 5*time.Millisecond)
	}
	if !audit.Matches(r.request.Attempt, r.request.Agent, r.request.Recipient, permit.cutoff) {
		r.t.Fatal("physical bridge audit did not match the exact parked pair")
	}
	if r.bridgeMode == "live" {
		event := r.await("one native bridge for the original physical pair", func(event qaCallbackNative) bool {
			return event.kind == "CHANNEL_BRIDGE" && event.core == r.request.Core &&
				(event.leg == r.request.Agent || event.leg == r.request.Recipient ||
					event.first == r.request.Agent || event.second == r.request.Recipient)
		})
		micros, err := strconv.ParseInt(event.bridgeCommitMicros, 10, 64)
		commit := time.UnixMicro(micros)
		if err != nil || event.leg != audit.Station || event.first != audit.Station || event.second != audit.Recipient || event.bridgeCommit != audit.Attempt ||
			event.bridgeGrant != audit.GrantID || event.sequence <= r.park.sequence ||
			commit.Before(r.park.at) || !commit.Before(audit.ExecuteUntil) || commit.After(event.observedAt) {
			r.t.Fatal("independent physical bridge event did not match the exact grant, pair or original cutoff")
		}
		r.awaitGuardStatus("bridge-committed")
		fmt.Printf("STATION_PHYSICAL_BRIDGE_NATIVE_VERIFIED %s %s %s %d %d\n", r.nonce, audit.Attempt, audit.GrantID, event.sequence, micros)
		return
	}
	switch r.bridgeMode {
	case "loss":
		qaWait(r.t, r.ctx, time.Until(audit.ExecuteUntil)+15*time.Millisecond)
		if got := r.api("poutine_callback_guard status " + audit.Attempt); got != "+OK sent" {
			r.t.Fatalf("lost first physical bridge grant changed original admission status: %q", got)
		}
	case "hold", "revoke":
		r.awaitGuardStatus("bridge-window-waiting")
		if r.api("uuid_exists "+audit.Station) != "true" || r.api("uuid_exists "+audit.Recipient) != "true" ||
			!time.Now().Before(audit.ExecuteUntil) {
			r.t.Fatal("queued bridge denial was not isolated to the original live pair and its short window")
		}
		if r.bridgeMode == "revoke" {
			station.requireOK(r.t, station.control(r.t, "revoke", station.boot, permit, "-"))
			r.awaitGuardStatus("bridge-denied-terminal")
		} else {
			r.awaitGuardStatus("bridge-denied-expired")
		}
	}
	r.assertNoBridge()
	fmt.Printf("STATION_PHYSICAL_BRIDGE_NATIVE_DENIED %s %s %s %s\n", r.nonce, audit.Attempt, audit.GrantID, r.bridgeMode)
}

func (r *physicalRecipientTrial) terminate() {
	r.t.Helper()
	if r.mode == "loss" {
		r.recipient.observe(r.t, 80*time.Millisecond)
		if len(r.recipient.inviteArrivals) != 0 || r.sawNativeRecipient() {
			r.t.Fatal("the denied recipient later emitted a native event or received an INVITE")
		}
		return
	}
	if r.bridgeMode == "live" {
		// The existing executor ends original A. The bridge must then end
		// original B, which the independent observer checks separately.
		return
	}
	if r.bridgeMode == "" {
		r.killBridgeLeg(r.request.Recipient)
	} else if r.api("uuid_exists "+r.request.Recipient) == "true" &&
		r.api("uuid_kill "+r.request.Recipient+" NORMAL_CLEARING") != "+OK" && r.api("uuid_exists "+r.request.Recipient) != "false" {
		r.t.Fatal("could not terminate the exact original B leg")
	}
	if !r.parkProof {
		bye := r.recipient.await(r.t, r.ctx, "BYE")
		if bye.callID != r.request.Recipient {
			r.t.Fatal("physical teardown BYE did not match B's original guarded dialog")
		}
		r.recipient.reply(r.t, bye, 200)
	}
	terminal := r.hangupRecipient()
	if terminal.sequence <= r.park.sequence || terminal.cause == "" ||
		(r.bridgeMode == "" && terminal.cause != "NORMAL_CLEARING") {
		r.t.Fatal("physical recipient did not produce the later exact normal native terminal")
	}
	if !r.parkProof {
		r.assertDialCount(1)
	}
	r.assertNoBridge()
	fmt.Printf("STATION_PHYSICAL_RECIPIENT_TERMINAL %s %s %d %d\n", r.nonce, r.request.Recipient,
		terminal.sequence, terminal.at.UnixMicro())
}
