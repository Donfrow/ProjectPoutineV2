package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const terminalCustodyProofDirectory = "/station-custody-proof"
const terminalCustodyP8Filename = "custody-p8.json"
const terminalCustodyRecipientParkReportMount = "/station-recipient-park-proof"
const physicalBridgeNativeModeEnv = "V2_CALLBACK_PHYSICAL_BRIDGE_NATIVE_QA"
const physicalBridgeAuditDir = "/station-physical-bridge-audit/input"
const physicalPickupNativeRelayEnv = "V2_CALLBACK_PHYSICAL_PICKUP_NATIVE"

func readPhysicalBridgeAudit(dir int) (stationrelay.PhysicalBridgeAudit, error) {
	var audit stationrelay.PhysicalBridgeAudit
	if !readStationWitnessCanonical(dir, "bridge.json", &audit) {
		return audit, errors.New("physical bridge audit lacks its exact canonical committed grant")
	}
	return audit, nil
}

type terminalCustodyPhysicalPins struct {
	ObservationID string `json:"observationId"`
	Challenge     string `json:"challenge"`
}

type terminalCustodyAnchor struct {
	Attestation voicewire.CallbackCustodyAttestation `json:"attestation"`
	Digest      string                               `json:"digest"`
}

func (anchor terminalCustodyAnchor) valid(plan terminalCustodyPlan) bool {
	a := anchor.Attestation
	p, pErr := json.Marshal(plan)
	b, err := json.Marshal(a)
	return err == nil && pErr == nil && anchor.Digest == terminalCustodyDigest(b) &&
		a.Valid() && a.Tenant == plan.Tenant && a.Attempt == plan.Attempt && a.Runtime == plan.Runtime &&
		a.SwitchCore == plan.Core && a.AdapterBoot == plan.Generation && a.Recipient == plan.Recipient &&
		a.PlanDigest == terminalCustodyDigest(p) && a.BoundAt.Before(plan.Deadline)
}

func (anchor terminalCustodyAnchor) matchesStationTerminal(receipt stationrelay.TerminalCustodyReceipt) bool {
	return receipt.Kind == "station_terminal" && anchor.matchesTerminal(receipt)
}

func (anchor terminalCustodyAnchor) matchesTerminal(receipt stationrelay.TerminalCustodyReceipt) bool {
	a, p := anchor.Attestation, receipt.Park
	return receipt.Recipient == a.Recipient &&
		p.Tenant == a.Tenant && p.Attempt == a.Attempt && p.Runtime == a.Runtime &&
		p.Core == a.SwitchCore && p.Generation == a.AdapterBoot && p.Park.Leg == a.Station &&
		p.Park.Sequence == a.ParkSequence && p.Park.RawAt.Equal(a.ParkRawAt) && p.CommitAt.Equal(a.ParkCommitAt)
}

func loadTerminalCustodyPhysicalPins() (terminalCustodyPhysicalPins, error) {
	var pins terminalCustodyPhysicalPins
	dir, err := openStationWitnessDirectory(terminalCustodyPlanDirectory)
	if err != nil {
		return pins, err
	}
	defer unix.Close(dir)
	if !readStationWitnessCanonical(dir, "physical.json", &pins) || !voicewire.IsUUID(pins.ObservationID) || !voicewire.IsUUID(pins.Challenge) {
		return pins, errors.New("terminal custody physical pins are invalid")
	}
	return pins, nil
}

func waitTerminalCustodyP8(ctx context.Context, plan terminalCustodyPlan, pins terminalCustodyPhysicalPins) (voicewire.CallbackPhysicalCustodyInput, error) {
	var input voicewire.CallbackPhysicalCustodyInput
	dir, err := openStationWitnessDirectory(terminalCustodyPlanDirectory)
	if err != nil {
		return input, err
	}
	defer unix.Close(dir)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for terminalCustodyNameAbsent(dir, terminalCustodyP8Filename) {
		select {
		case <-ctx.Done():
			return input, ctx.Err()
		case <-tick.C:
		}
	}
	if !readStationWitnessCanonical(dir, terminalCustodyP8Filename, &input) || !input.Valid() || ctx.Err() != nil {
		return input, errors.New("terminal custody P8 input is invalid")
	}
	c := input.Checkpoint
	if c.Tenant != plan.Tenant || c.Attempt != plan.Attempt || c.Runtime != plan.Runtime || c.SwitchCore != plan.Core ||
		c.AdapterBoot != plan.Generation || c.ObservationID != pins.ObservationID || c.Challenge != pins.Challenge ||
		c.Leg == plan.Recipient || input.Eligibility.ExpiresAt.After(plan.Deadline) {
		return input, errors.New("terminal custody P8 input is outside the provisioned scope")
	}
	return input, nil
}

func terminalCustodyCheckpoint(input voicewire.CallbackPhysicalCustodyInput) stationrelay.ParkCheckpoint {
	c := input.Checkpoint
	return stationrelay.ParkCheckpoint{
		Tenant: c.Tenant, Attempt: c.Attempt, Runtime: c.Runtime, Core: c.SwitchCore, Generation: c.AdapterBoot,
		Park: stationrelay.Fact{Leg: c.Leg, Sequence: c.Sequence, RawAt: c.RawAt}, CommitAt: c.CommitAt,
	}
}

func terminalCustodyAttestation(plan terminalCustodyPlan, planDigest string, input voicewire.CallbackPhysicalCustodyInput, at time.Time) voicewire.CallbackCustodyAttestation {
	c := input.Checkpoint
	return voicewire.CallbackCustodyAttestation{
		Tenant: c.Tenant, Attempt: c.Attempt, Runtime: c.Runtime, SwitchCore: c.SwitchCore,
		AdapterBoot: c.AdapterBoot, ObservationID: c.ObservationID, Station: c.Leg, Recipient: plan.Recipient,
		ParkSequence: c.Sequence, ParkRawAt: c.RawAt, ParkCommitAt: c.CommitAt, ParkDigest: input.ParkAck.Digest,
		EligibilityID: input.Eligibility.EligibilityID, PlanDigest: planDigest, Challenge: c.Challenge, BoundAt: at,
	}
}

func terminalCustodyCutoff(plan terminalCustodyPlan, input voicewire.CallbackPhysicalCustodyInput, a voicewire.CallbackCustodyAttestation) time.Time {
	cutoff := a.BoundAt.Add(voicewire.CallbackCustodyAttestationTTL)
	if input.Eligibility.ExpiresAt.Before(cutoff) {
		cutoff = *input.Eligibility.ExpiresAt
	}
	if plan.Deadline.Before(cutoff) {
		cutoff = plan.Deadline
	}
	return cutoff
}

func terminalCustodyReportScope(plan terminalCustodyPlan, digest string, pins terminalCustodyPhysicalPins) stationrelay.CustodyReportScope {
	return stationrelay.CustodyReportScope{Tenant: plan.Tenant, Attempt: plan.Attempt, Challenge: pins.Challenge, PlanDigest: digest, Deadline: plan.Deadline}
}

func stationTerminalCustodyPark(ctx context.Context, out io.Writer) error {
	return captureStationTerminalCustodyPark(ctx, out, false, nil)
}

func stationTerminalCustodyContinue(ctx context.Context, out io.Writer) error {
	return captureStationTerminalCustodyPark(ctx, out, true, nil)
}

func stationTerminalCustodyRecipient(ctx context.Context, out io.Writer) error {
	return captureStationTerminalCustodyParkMode(ctx, out, true, true, nil)
}

func captureStationTerminalCustodyPark(ctx context.Context, out io.Writer, continuity bool, holdAfterSync func() error) error {
	return captureStationTerminalCustodyParkMode(ctx, out, continuity, false, holdAfterSync)
}

func captureStationTerminalCustodyParkMode(ctx context.Context, out io.Writer, continuity, recipient bool, holdAfterSync func() error) error {
	return captureStationTerminalCustodyProofMode(ctx, out, continuity, recipient, false, holdAfterSync, terminalCustodyProofHooks{})
}

func captureStationTerminalCustodyProofMode(ctx context.Context, out io.Writer, continuity, recipient, proofMode bool,
	holdAfterSync func() error, proofHooks terminalCustodyProofHooks) error {
	if os.Geteuid() != terminalCustodyUID {
		return errors.New("terminal custody writer requires its dedicated Unix identity")
	}
	v6 := os.Getenv(physicalTerminalCustodyV6Env) == "1"
	var v6Publisher *os.File
	var v6AuditDir int
	if v6 {
		if !continuity || !recipient || !proofMode {
			return errors.New("physical V6 custody requires the original recipient proof writer")
		}
		var err error
		v6AuditDir, err = openStationWitnessDirectory(physicalTerminalCustodyV6AuditDir)
		if err != nil {
			return err
		}
		defer unix.Close(v6AuditDir)
		v6Publisher, err = openPhysicalTerminalV6Publisher()
		if err != nil {
			return err
		}
		defer v6Publisher.Close()
	}
	plan, digest, err := loadTerminalCustodyPlan()
	if err != nil || !time.Now().Before(plan.Deadline) {
		return errors.New("terminal custody physical plan is unavailable")
	}
	pins, err := loadTerminalCustodyPhysicalPins()
	if err != nil {
		return err
	}
	journal, err := openTerminalCustodyJournal(terminalCustodyDirectory, &plan)
	if err != nil {
		return err
	}
	defer journal.close()
	capture, stopCapture := context.WithDeadline(ctx, plan.CaptureUntil)
	defer stopCapture()
	setup, stopSetup := context.WithDeadline(capture, plan.Deadline)
	defer stopSetup()
	hello, ready := terminalCustodyParkGreeting(continuity, recipient, proofMode)
	if v6 {
		hello, ready = "recipient-proof-v6-hello", "recipient-proof-v6-ready"
	}
	socket, err := stationrelay.ListenTerminalCustody(setup, terminalCustodyMessage(hello, digest), func() {
		fmt.Fprintf(out, "STATION_TERMINAL_WRITER_LISTENING %s\n", plan.Attempt)
	})
	if err != nil {
		return err
	}
	defer socket.Close()
	stop := context.AfterFunc(capture, func() { _ = socket.Close() })
	defer stop()
	if err := socket.Write(setup, terminalCustodyMessage(ready, digest)); err != nil {
		return err
	}
	body, err := socket.Read(plan.Deadline)
	if err != nil {
		return errors.New("terminal custody did not receive the bound anchor")
	}
	input, err := waitTerminalCustodyP8(setup, plan, pins)
	if err != nil {
		return err
	}
	anchor, cutoff, err := validateTerminalCustodyAnchorFrame(setup, plan, digest, input, body)
	if err != nil {
		return err
	}
	next := journal.state
	next.Version, next.Anchor = 2, &anchor
	if err := journal.commit(next); err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_TERMINAL_ANCHOR_SYNCED %s %s\n", plan.Attempt, anchor.Digest)
	if holdAfterSync != nil {
		return holdAfterSync()
	}
	fresh, cancelACK := context.WithDeadline(setup, cutoff)
	defer cancelACK()
	if !time.Now().Before(cutoff) {
		return errors.New("terminal custody durable anchor missed its ACK cutoff")
	}
	if err := socket.Write(fresh, terminalCustodyMessage("physical-stored", anchor.Digest)); err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_TERMINAL_ANCHOR_ACKED %s %s\n", plan.Attempt, anchor.Digest)
	frame, err := socket.Read(cutoff)
	if err != nil || !time.Now().Before(cutoff) || !bytes.Equal(frame, terminalCustodyMessage("physical-verified", anchor.Digest)) {
		return errors.New("terminal custody relay did not verify the live anchor ACK")
	}
	if err := socket.Write(fresh, terminalCustodyMessage("physical-report-ready", anchor.Digest)); err != nil || !continuity {
		return err
	}
	frame, err = socket.Read(cutoff)
	if err != nil || !time.Now().Before(cutoff) || !bytes.Equal(frame, terminalCustodyMessage("continuity-confirmed", anchor.Digest)) {
		return errors.New("terminal custody continuation did not confirm its live report")
	}
	if err := socket.Write(fresh, terminalCustodyMessage("continuity-ready", anchor.Digest)); err != nil {
		return err
	}
	slots := 1
	if recipient {
		grant, err := armRecipientCustodyJournal(fresh, socket, journal, cutoff, out)
		if err != nil {
			return err
		}
		if proofMode {
			pins, err := loadTerminalCustodyRecipientPins()
			if err != nil {
				return err
			}
			body, err := socket.ReadRecipientParkProof(plan.Deadline)
			if err != nil {
				return errors.New("terminal custody writer did not receive the pending recipient Park proof")
			}
			if err := journal.storeRecipientPark(setup, body, grant, pins, func(ack []byte) error {
				return socket.Write(setup, ack)
			}, out, proofHooks); err != nil {
				return err
			}
			if v6 {
				if err := receivePhysicalTerminalCustodyV6(capture, socket, journal, v6AuditDir, v6Publisher, pins, out, proofHooks.v6PreACK); err != nil {
					return err
				}
				<-capture.Done()
				return nil
			}
		}
		slots = 2
	}
	for range slots {
		if err := receiveAnchoredTerminal(capture, socket, journal, out); err != nil {
			return err
		}
	}
	<-capture.Done()
	return nil
}

func terminalCustodyParkGreeting(continuity, recipient, proofMode bool) (hello, ready string) {
	if proofMode {
		return "recipient-proof-hello", "recipient-proof-ready"
	}
	if recipient {
		return "recipient-hello", "recipient-boot-ready"
	}
	if continuity {
		return "continuity-hello", "continuity-boot-ready"
	}
	return "physical-hello", "physical-ready"
}

func armRecipientCustodyJournal(ctx context.Context, socket *stationrelay.TerminalCustodySocket, journal *terminalCustodyJournal, cutoff time.Time, out io.Writer) (voicewire.CallbackPhysicalTransferResponse, error) {
	body, err := socket.Read(cutoff)
	var grant voicewire.CallbackPhysicalTransferResponse
	if err != nil || !wirejson.Decode(body, &grant) || journal.state.Version != 2 || ctx.Err() != nil {
		return voicewire.CallbackPhysicalTransferResponse{}, errors.New("terminal custody writer did not receive the exact grant")
	}
	canonical, err := json.Marshal(grant)
	anchor := journal.state.Anchor
	a := anchor.Attestation
	if err != nil || !bytes.Equal(body, canonical) || grant.Outcome != "stored" || grant.CustodyDigest != anchor.Digest ||
		grant.Tenant != a.Tenant || grant.Attempt != a.Attempt || grant.Runtime != a.Runtime || grant.SwitchCore != a.SwitchCore ||
		grant.AdapterBoot != a.AdapterBoot || grant.Station != a.Station || grant.Recipient != a.Recipient || grant.EligibilityID != a.EligibilityID ||
		!voicewire.IsUUID(grant.Request) || !voicewire.IsUUID(grant.ReadinessNonce) || !validTerminalCustodyDigest(grant.ReadinessDigest) ||
		grant.OriginalDeadline == nil || !grant.OriginalDeadline.Equal(journal.state.Scope.Deadline) || grant.ExecuteUntil == nil ||
		!terminalCustodyClock(*grant.ExecuteUntil) || grant.ExecuteUntil.After(cutoff) || !grant.ExecuteUntil.After(time.Now()) {
		return voicewire.CallbackPhysicalTransferResponse{}, errors.New("terminal custody writer grant differs from its durable Park anchor")
	}
	next := journal.state
	next.Version, next.GrantDigest = 4, terminalCustodyDigest(body)
	if err := journal.commit(next); err != nil {
		return voicewire.CallbackPhysicalTransferResponse{}, err
	}
	ctx, cancel := context.WithDeadline(ctx, *grant.ExecuteUntil)
	defer cancel()
	if err := socket.Write(ctx, terminalCustodyMessage("recipient-grant-stored", next.GrantDigest)); err != nil {
		return voicewire.CallbackPhysicalTransferResponse{}, err
	}
	fmt.Fprintf(out, "STATION_TERMINAL_RECIPIENT_GRANT_SYNCED %s %s\n", journal.state.Scope.Attempt, next.GrantDigest)
	return grant, nil
}

func receiveAnchoredTerminal(ctx context.Context, socket *stationrelay.TerminalCustodySocket, journal *terminalCustodyJournal, out io.Writer) error {
	body, err := socket.Read(journal.state.Scope.CaptureUntil)
	var receipt stationrelay.TerminalCustodyReceipt
	if err != nil || ctx.Err() != nil || !wirejson.Decode(body, &receipt) || receipt.Terminal.RawAt.After(time.Now()) {
		return errors.New("terminal custody continuation ended without the exact station terminal")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(body, canonical) {
		return errors.New("terminal custody continuation receipt is noncanonical")
	}
	var digest string
	if journal.state.Version == 4 || journal.state.Version == 5 {
		digest, err = journal.append(receipt, body)
	} else {
		digest, err = journal.appendAnchoredStationTerminal(receipt, body)
	}
	if err != nil {
		return err
	}
	if err := socket.Write(ctx, terminalCustodyMessage("continuity-stored", digest)); err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_TERMINAL_SAVED %s %s %d %s\n", journal.state.Scope.Attempt, receipt.Kind, receipt.Terminal.Sequence, digest)
	return nil
}

func sendAnchoredStationTerminal(ctx context.Context, socket *stationrelay.TerminalCustodySocket, acks <-chan []byte, plan terminalCustodyPlan, anchor terminalCustodyAnchor, receipt stationrelay.TerminalCustodyReceipt) error {
	if !plan.accepts(receipt) || !anchor.matchesStationTerminal(receipt) {
		return errors.New("terminal custody continuation received conflicting native terminal")
	}
	return sendCustodyTerminal(ctx, socket, acks, receipt)
}

func sendCustodyTerminal(ctx context.Context, socket *stationrelay.TerminalCustodySocket, acks <-chan []byte, receipt stationrelay.TerminalCustodyReceipt) error {
	body, err := json.Marshal(receipt)
	if err != nil {
		return errors.New("terminal custody continuation could not encode the exact terminal")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := socket.Write(ctx, body); err != nil {
		return err
	}
	select {
	case frame := <-acks:
		if ctx.Err() == nil && bytes.Equal(frame, terminalCustodyMessage("continuity-stored", terminalCustodyDigest(body))) {
			return nil
		}
	case <-ctx.Done():
	}
	return errors.New("terminal custody continuation lacks the exact durable station terminal ACK")
}

func validateTerminalCustodyAnchorFrame(ctx context.Context, plan terminalCustodyPlan, digest string, input voicewire.CallbackPhysicalCustodyInput, body []byte) (terminalCustodyAnchor, time.Time, error) {
	var actual voicewire.CallbackCustodyAttestation
	if !input.Valid() || !wirejson.Decode(body, &actual) {
		return terminalCustodyAnchor{}, time.Time{}, errors.New("terminal custody anchor is invalid")
	}
	expected := terminalCustodyAttestation(plan, digest, input, actual.BoundAt)
	canonical, err := json.Marshal(expected)
	now := time.Now()
	if err != nil || !expected.Valid() || !bytes.Equal(body, canonical) ||
		actual.BoundAt.Before(*input.ParkAck.RecordedAt) || actual.BoundAt.After(now) {
		return terminalCustodyAnchor{}, time.Time{}, errors.New("terminal custody anchor does not match the exact prepared observation")
	}
	cutoff := terminalCustodyCutoff(plan, input, actual)
	if ctx.Err() != nil || !now.Before(cutoff) {
		return terminalCustodyAnchor{}, time.Time{}, errors.New("terminal custody anchor arrived after its cutoff")
	}
	return terminalCustodyAnchor{Attestation: actual, Digest: terminalCustodyDigest(body)}, cutoff, nil
}

func relayStationTerminalCustodyPark(ctx context.Context, scope stationrelay.Scope, password string, out io.Writer) error {
	return relayStationTerminalCustodyParkMode(ctx, scope, password, out, false, nil)
}

func relayStationTerminalCustodyContinue(ctx context.Context, scope stationrelay.Scope, password string, out io.Writer) error {
	return relayStationTerminalCustodyParkMode(ctx, scope, password, out, true, nil)
}

func relayStationTerminalCustodyRecipient(ctx context.Context, scope stationrelay.Scope, password string, out io.Writer) error {
	return relayStationTerminalCustodyRecipientMode(ctx, scope, password, out, false)
}

func relayStationTerminalCustodyRecipientProof(ctx context.Context, scope stationrelay.Scope, password string, out io.Writer) error {
	return relayStationTerminalCustodyRecipientMode(ctx, scope, password, out, true)
}

func relayStationTerminalCustodyRecipientMode(ctx context.Context, scope stationrelay.Scope, password string, out io.Writer, proofMode bool) error {
	dir, err := openStationWitnessDirectory("/station-custody-transfer-secret")
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var provision physicalCustodyTransferProvision
	if !readStationCanonicalScope(dir, &provision.scope) || !readStationWitnessCanonical(dir, "ready.json", &provision.ready) {
		return errors.New("invalid recipient custody relay transfer provision")
	}
	return captureRelayStationTerminalCustody(ctx, scope, password, out, true, true, proofMode, &provision)
}

func relayStationTerminalCustodyParkMode(ctx context.Context, scope stationrelay.Scope, password string, out io.Writer, continuity bool,
	transfer *physicalCustodyTransferProvision) error {
	return captureRelayStationTerminalCustody(ctx, scope, password, out, continuity, false, false, transfer)
}

func captureRelayStationTerminalCustody(ctx context.Context, scope stationrelay.Scope, password string, out io.Writer, continuity, recipient, proofMode bool,
	transfer *physicalCustodyTransferProvision) error {
	bridgeMode := os.Getenv(physicalBridgeNativeModeEnv)
	pickupNative := os.Getenv(physicalPickupNativeRelayEnv) == "1"
	if pickupNative && bridgeMode == "" {
		bridgeMode = "live"
	}
	if pickupNative && bridgeMode != "live" {
		return errors.New("native pickup requires the original live bridge witness")
	}
	v6 := os.Getenv(physicalTerminalCustodyV6Env) == "1"
	if v6 && bridgeMode != "live" {
		return errors.New("physical V6 relay requires the original live bridge witness")
	}
	var bridgeAuditDir int
	if bridgeMode != "" {
		if !proofMode || !recipient || (bridgeMode != "live" && bridgeMode != "hold" && bridgeMode != "loss" && bridgeMode != "revoke") {
			return errors.New("physical bridge mode requires the scoped recipient proof witness")
		}
		var err error
		if pickupNative {
			bridgeAuditDir, err = openPhysicalBridgeGrantAudit(true)
		} else {
			bridgeAuditDir, err = openStationWitnessDirectory(physicalBridgeAuditDir)
		}
		if err != nil {
			return err
		}
		defer unix.Close(bridgeAuditDir)
	}
	plan, digest, err := loadTerminalCustodyPlan()
	if err != nil || !plan.matches(scope) || !time.Now().Before(plan.Deadline) {
		return errors.New("terminal custody physical plan does not match the native scope")
	}
	pins, err := loadTerminalCustodyPhysicalPins()
	if err != nil {
		return err
	}
	if transfer != nil && !transfer.matches(plan, digest, pins) {
		return errors.New("physical custody transfer does not match the original relay plan")
	}
	capture, stopCapture := context.WithDeadline(ctx, plan.CaptureUntil)
	defer stopCapture()
	setup, stopSetup := context.WithDeadline(capture, plan.Deadline)
	defer stopSetup()
	socket, err := stationrelay.DialTerminalCustody(setup)
	if err != nil {
		return err
	}
	defer socket.Close()
	stop := context.AfterFunc(capture, func() { _ = socket.Close() })
	defer stop()
	hello, ready := terminalCustodyParkGreeting(continuity, recipient, proofMode)
	if v6 {
		hello, ready = "recipient-proof-v6-hello", "recipient-proof-v6-ready"
	}
	if err := exchangeTerminalCustodyFrame(setup, socket, digest, hello, ready); err != nil {
		return err
	}

	var input voicewire.CallbackPhysicalCustodyInput
	var attestation voicewire.CallbackCustodyAttestation
	var anchorDigest string
	acks := make(chan []byte, 1)
	onReady := func() {
		fmt.Fprintf(out, "STATION_TERMINAL_RELAY_READY %s\n", plan.Attempt)
	}
	anchor := func(ctx context.Context) (stationrelay.ParkCheckpoint, error) {
		var err error
		input, err = waitTerminalCustodyP8(ctx, plan, pins)
		if err != nil {
			return stationrelay.ParkCheckpoint{}, err
		}
		return terminalCustodyCheckpoint(input), nil
	}
	bind := func(ctx context.Context, park stationrelay.ParkCheckpoint, at time.Time) error {
		attestation = terminalCustodyAttestation(plan, digest, input, at)
		if park != terminalCustodyCheckpoint(input) || !attestation.Valid() {
			return errors.New("terminal custody could not bind the exact P8 observation")
		}
		cutoff := terminalCustodyCutoff(plan, input, attestation)
		ctx, cancel := context.WithDeadline(ctx, cutoff)
		defer cancel()
		body, err := json.Marshal(attestation)
		if err != nil || !time.Now().Before(cutoff) {
			return errors.New("terminal custody native anchor has expired")
		}
		anchorDigest = terminalCustodyDigest(body)
		if err := socket.Write(ctx, body); err != nil {
			return err
		}
		frame, err := socket.Read(cutoff)
		if err != nil || !time.Now().Before(cutoff) || !bytes.Equal(frame, terminalCustodyMessage("physical-stored", anchorDigest)) {
			return errors.New("terminal custody writer did not acknowledge the exact durable anchor")
		}
		return nil
	}
	report := func(ctx context.Context) error {
		cutoff := terminalCustodyCutoff(plan, input, attestation)
		ctx, cancel := context.WithDeadline(ctx, cutoff)
		defer cancel()
		if err := exchangeTerminalCustodyFrame(ctx, socket, anchorDigest, "physical-verified", "physical-report-ready"); err != nil {
			return err
		}
		available := func() {
			fmt.Fprintf(out, "STATION_TERMINAL_REPORT_AVAILABLE %s\n", plan.Attempt)
		}
		reportScope := terminalCustodyReportScope(plan, digest, pins)
		if !continuity {
			return stationrelay.ServeCustodyReport(ctx, reportScope, attestation, available)
		}
		if err := stationrelay.ServeCustodyReportForTerminal(ctx, reportScope, attestation, available); err != nil {
			return err
		}
		if err := exchangeTerminalCustodyFrame(ctx, socket, anchorDigest, "continuity-confirmed", "continuity-ready"); err != nil {
			return err
		}
		go watchTerminalCustodyWriter(capture, stopCapture, socket, plan.CaptureUntil, acks)
		return nil
	}
	if !continuity {
		return stationrelay.CaptureTerminalCustodyPark(setup, scope, password, plan.Recipient, onReady, anchor, bind, report)
	}
	if recipient {
		var grant voicewire.CallbackPhysicalTransferResponse
		var grantDigest string
		prepareGrant := func(ctx context.Context) error {
			fmt.Fprintf(out, "STATION_TERMINAL_CONTINUATION_READY %s %s\n", plan.Attempt, anchorDigest)
			frame := stationrelay.PhysicalTransferReadiness{Attestation: attestation, Readiness: transfer.ready,
				ExpiresAt: terminalCustodyCutoff(plan, input, attestation)}
			var err error
			grant, err = stationrelay.ServePhysicalTransferReadinessForGrant(ctx, transfer.scope, frame)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "STATION_TERMINAL_TRANSFER_READY %s %s\n", plan.Attempt, anchorDigest)
			body, err := json.Marshal(grant)
			if err != nil {
				return errors.New("terminal custody could not encode the exact grant")
			}
			grantDigest = terminalCustodyDigest(body)
			ctx, cancel := context.WithDeadline(ctx, *grant.ExecuteUntil)
			defer cancel()
			if err := socket.Write(ctx, body); err != nil {
				return err
			}
			select {
			case ack := <-acks:
				if ctx.Err() == nil && bytes.Equal(ack, terminalCustodyMessage("recipient-grant-stored", grantDigest)) {
					return nil
				}
			case <-ctx.Done():
			}
			return errors.New("terminal custody writer did not confirm the durable recipient grant")
		}
		observing := func(ctx context.Context) {
			if ctx.Err() != nil || !grant.ExecuteUntil.After(time.Now()) {
				stopCapture()
				return
			}
			if proofMode {
				pins, err := loadTerminalCustodyRecipientPins()
				if err != nil || pins.CapabilityDigest != scope.Digest || pins.Nonce != grant.ReadinessNonce ||
					publishPhysicalRecipientParkScope(ctx, pins.scope(grant)) != nil {
					stopCapture()
					return
				}
			}
			fmt.Fprintf(out, "STATION_TERMINAL_RECIPIENT_READY %s %s\n", plan.Attempt, grantDigest)
			if err := stationrelay.ServePhysicalRecipientGrant(ctx, transfer.scope, grant); err != nil {
				stopCapture()
			}
		}
		emitTerminal := func(ctx context.Context, receipt stationrelay.TerminalCustodyReceipt) error {
			anchor := terminalCustodyAnchor{Attestation: attestation, Digest: anchorDigest}
			if !plan.accepts(receipt) || !anchor.matchesTerminal(receipt) {
				return errors.New("terminal custody recipient mode received a conflicting native terminal")
			}
			return sendCustodyTerminal(ctx, socket, acks, receipt)
		}
		if proofMode {
			reportScope, reportScopeErr := optionalTerminalCustodyRecipientParkReport()
			loadProof := func(ctx context.Context) (stationrelay.RecipientAdmissionScope, voicewire.CallbackPhysicalTransferResponse, stationrelay.RecipientAdmissionReceipt, error) {
				pins, err := loadTerminalCustodyRecipientPins()
				if err != nil || pins.CapabilityDigest != scope.Digest || pins.Nonce != grant.ReadinessNonce {
					return stationrelay.RecipientAdmissionScope{}, voicewire.CallbackPhysicalTransferResponse{},
						stationrelay.RecipientAdmissionReceipt{}, errors.New("terminal custody relay recipient proof pins did not match the original scope")
				}
				expected := pins.scope(grant)
				signed, err := stationrelay.ReadRecipientParkAdmissionEvidence(ctx, expected)
				return expected, grant, signed, err
			}
			var pickupParkProof voicewire.CallbackPhysicalParkProofEnvelope
			emitProof := func(ctx context.Context, proof stationrelay.RecipientAdmissionParkProof) error {
				if err := sendTerminalCustodyRecipientPark(ctx, socket, acks, plan, proof, out); err != nil {
					return err
				}
				if pickupNative {
					var err error
					pickupParkProof, err = stationrelay.NewPhysicalRecipientParkProofEnvelope(proof, anchorDigest, grantDigest)
					return err
				}
				return nil
			}
			var reportProof func(context.Context, stationrelay.RecipientAdmissionParkProof)
			if reportScope != nil || reportScopeErr != nil {
				reportProof = func(ctx context.Context, proof stationrelay.RecipientAdmissionParkProof) {
					if reportScopeErr != nil {
						fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_SOURCE_UNAVAILABLE %s\n", plan.Attempt)
						return
					}
					envelope, err := stationrelay.NewPhysicalRecipientParkProofEnvelope(proof, anchorDigest, grantDigest)
					if err != nil || !reportScope.Matches(envelope) || stationrelay.ServePhysicalRecipientParkProof(ctx, *reportScope, envelope) != nil {
						fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_SOURCE_UNAVAILABLE %s\n", plan.Attempt)
						return
					}
					fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_SOURCE_SENT %s %s\n", plan.Attempt, envelope.ProofDigest)
				}
			}
			if bridgeMode == "live" {
				var committedBridge voicewire.CallbackPhysicalBridgeGrantResponse
				readAudit := func(_ context.Context) (stationrelay.PhysicalBridgeAudit, error) {
					if !pickupNative {
						return readPhysicalBridgeAudit(bridgeAuditDir)
					}
					grant, err := readPhysicalBridgeGrantAudit(bridgeAuditDir)
					request, valid := voicewire.NewCallbackPhysicalBridgeGrantRequest(grant.Request, pickupParkProof)
					park := pickupParkProof.Proof
					if err != nil || !valid || !grant.Matches(request) || !grant.OriginalDeadline.Equal(scope.Deadline) ||
						grant.SwitchCore != scope.Core || grant.AdapterBoot != scope.Generation || grant.Station != park.StationPark.Park.Leg ||
						grant.Recipient != park.RecipientPark.Leg {
						return stationrelay.PhysicalBridgeAudit{}, errors.New("committed bridge grant did not match the acknowledged Park")
					}
					committedBridge = grant
					return stationrelay.PhysicalBridgeAudit{Attempt: grant.Attempt, Station: grant.Station, Recipient: grant.Recipient,
						GrantID: grant.GrantID, ExecuteUntil: *grant.ExecuteUntil}, nil
				}
				confirmed := func(audit stationrelay.PhysicalBridgeAudit, bridge stationrelay.Fact) {
					fmt.Fprintf(out, "STATION_PHYSICAL_BRIDGE_RELAY_VERIFIED %s %s %d %d\n", plan.Attempt, audit.GrantID,
						bridge.Sequence, bridge.RawAt.UnixMicro())
				}
				var deliverPickup func(context.Context, stationrelay.PhysicalTerminalCustodyV6BridgeFact) error
				if pickupNative {
					deliverPickup = func(ctx context.Context, bridge stationrelay.PhysicalTerminalCustodyV6BridgeFact) error {
						park := pickupParkProof.Proof
						if committedBridge.GrantID != bridge.GrantID ||
							bridge.SwitchCore != scope.Core || bridge.Station != park.StationPark.Park.Leg ||
							bridge.Recipient != park.RecipientPark.Leg || bridge.Sequence <= park.RecipientPark.Sequence ||
							bridge.RawAt.Before(scope.IssuedAt) {
							return errors.New("native pickup grant does not match the acknowledged Park and verified bridge")
						}
						binding := physicalBridgeNativeBinding(committedBridge)
						observation := stationrelay.PhysicalPickupNativeObservation{
							Anchor: voicewire.CallbackPhysicalPickupAnchor{
								Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, SwitchCore: scope.Core,
								AdapterBoot: scope.Generation, Station: bridge.Station, Recipient: bridge.Recipient,
								GrantID: bridge.GrantID, Nonce: park.AdmissionScope.Nonce, ProofDigest: binding.ProofDigest,
								BridgeSequence: bridge.Sequence, CommitAt: bridge.CommitAt,
							}, RawAt: bridge.RawAt, ObservedAt: bridge.ObservedAt,
						}
						return stationrelay.ServePhysicalPickupNativeObservation(ctx, binding, observation)
					}
				}
				if v6 {
					var v6AnchorDigest string
					bindV6 := func(ctx context.Context, fact stationrelay.PhysicalTerminalCustodyV6BridgeFact) error {
						var err error
						v6AnchorDigest, err = sendPhysicalTerminalCustodyV6Bridge(ctx, socket, acks, fact, plan.Deadline)
						return err
					}
					emitV6 := func(ctx context.Context, receipt stationrelay.TerminalCustodyReceipt, observedAt time.Time) error {
						anchor := terminalCustodyAnchor{Attestation: attestation, Digest: anchorDigest}
						if !plan.accepts(receipt) || !anchor.matchesTerminal(receipt) {
							return errors.New("physical V6 terminal did not match the original relay scope")
						}
						return sendPhysicalTerminalCustodyV6Terminal(ctx, socket, acks, receipt, observedAt, v6AnchorDigest)
					}
					return stationrelay.CaptureTerminalCustodyParkThenPhysicalBridgeV6(capture, scope, password, plan.Recipient, plan.CaptureUntil,
						onReady, anchor, bind, report, prepareGrant, observing, loadProof, emitProof, reportProof,
						readAudit, confirmed, deliverPickup, bindV6, emitV6)
				}
				return stationrelay.CaptureTerminalCustodyParkThenPhysicalBridge(capture, scope, password, plan.Recipient, plan.CaptureUntil,
					onReady, anchor, bind, report, prepareGrant, observing, loadProof, emitProof, reportProof, emitTerminal,
					readAudit, confirmed, deliverPickup)
			}
			return stationrelay.CaptureTerminalCustodyParkThenRecipientWithProofReport(capture, scope, password, plan.Recipient, plan.CaptureUntil,
				onReady, anchor, bind, report, prepareGrant, observing, loadProof, emitProof, reportProof, emitTerminal)
		}
		return stationrelay.CaptureTerminalCustodyParkThenRecipient(capture, scope, password, plan.Recipient, plan.CaptureUntil,
			onReady, anchor, bind, report, prepareGrant, observing, emitTerminal)
	}
	return stationrelay.CaptureTerminalCustodyParkThenStation(capture, scope, password, plan.Recipient, plan.CaptureUntil, onReady, anchor, bind, report, func(ctx context.Context) {
		fmt.Fprintf(out, "STATION_TERMINAL_CONTINUATION_READY %s %s\n", plan.Attempt, anchorDigest)
		if transfer != nil {
			frame := stationrelay.PhysicalTransferReadiness{Attestation: attestation, Readiness: transfer.ready,
				ExpiresAt: terminalCustodyCutoff(plan, input, attestation)}
			if err := stationrelay.ServePhysicalTransferReadiness(ctx, transfer.scope, frame); err != nil {
				stopCapture()
				return
			}
			fmt.Fprintf(out, "STATION_TERMINAL_TRANSFER_READY %s %s\n", plan.Attempt, anchorDigest)
		}
	}, func(ctx context.Context, receipt stationrelay.TerminalCustodyReceipt) error {
		anchor := terminalCustodyAnchor{Attestation: attestation, Digest: anchorDigest}
		return sendAnchoredStationTerminal(ctx, socket, acks, plan, anchor, receipt)
	})
}

func optionalTerminalCustodyRecipientParkReport() (*voicewire.CallbackPhysicalParkProofScope, error) {
	var info unix.Stat_t
	err := unix.Lstat(terminalCustodyRecipientParkReportMount, &info)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	mode := info.Mode & 07777
	if err != nil || info.Mode&unix.S_IFMT != unix.S_IFDIR ||
		(info.Uid != 0 && info.Uid != stationWitnessInputOwner) || info.Gid != stationWitnessInputGroup ||
		(mode != 0750 && mode != 02750) {
		return nil, errors.New("physical recipient Park proof source mount is outside its private boundary")
	}
	dir, err := openStationWitnessDirectory(recipientParkProofPlanDir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	var scope voicewire.CallbackPhysicalParkProofScope
	if !readStationCanonicalScope(dir, &scope) || !scope.Valid() {
		return nil, errors.New("physical recipient Park proof source scope is invalid")
	}
	return &scope, nil
}

func exchangeTerminalCustodyFrame(ctx context.Context, socket *stationrelay.TerminalCustodySocket, digest, request, response string) error {
	if err := socket.Write(ctx, terminalCustodyMessage(request, digest)); err != nil {
		return err
	}
	cutoff, _ := ctx.Deadline()
	frame, err := socket.Read(cutoff)
	if err != nil || ctx.Err() != nil || !time.Now().Before(cutoff) || !bytes.Equal(frame, terminalCustodyMessage(response, digest)) {
		return errors.New("terminal custody writer handshake is unconfirmed")
	}
	return nil
}

func submitStationTerminalCustodyAttestation(ctx context.Context, out io.Writer) error {
	return submitStationTerminalCustodyParkMode(ctx, out, false)
}

func submitStationTerminalCustodyContinuation(ctx context.Context, out io.Writer) error {
	return submitStationTerminalCustodyParkMode(ctx, out, true)
}

func submitStationTerminalCustodyParkMode(ctx context.Context, out io.Writer, continuity bool) error {
	if os.Geteuid() != 65536 {
		return errors.New("physical custody witness requires its dedicated Unix identity")
	}
	plan, digest, err := loadTerminalCustodyPlan()
	if err != nil || !time.Now().Before(plan.Deadline) {
		return errors.New("terminal custody witness plan is unavailable")
	}
	pins, err := loadTerminalCustodyPhysicalPins()
	if err != nil {
		return err
	}
	dir, err := openStationWitnessDirectory(terminalCustodyProofDirectory)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	identity, roots, err := stationWitnessTLS(dir, voicewire.CallbackPhysicalCustodyWitnessName)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackPhysicalCustodyWitnessName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithDeadline(ctx, plan.Deadline)
	defer cancel()
	reportScope := terminalCustodyReportScope(plan, digest, pins)
	submit := func(ctx context.Context, attestation voicewire.CallbackCustodyAttestation) (voicewire.CallbackCustodyAttestationResponse, error) {
		return submitTerminalCustodyParkReport(ctx, plan, digest, pins, client, attestation)
	}
	var receipt voicewire.CallbackCustodyAttestationResponse
	if continuity {
		receipt, err = stationrelay.ReadCustodyReportForTerminal(ctx, reportScope, submit)
	} else {
		attestation, readErr := stationrelay.ReadCustodyReport(ctx, reportScope)
		if readErr != nil {
			return readErr
		}
		receipt, err = submit(ctx, attestation)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(receipt)
}

func submitTerminalCustodyParkReport(ctx context.Context, plan terminalCustodyPlan, digest string, pins terminalCustodyPhysicalPins, client *http.Client, attestation voicewire.CallbackCustodyAttestation) (voicewire.CallbackCustodyAttestationResponse, error) {
	var empty voicewire.CallbackCustodyAttestationResponse
	input, err := waitTerminalCustodyP8(ctx, plan, pins)
	if err != nil {
		return empty, err
	}
	body, err := json.Marshal(attestation)
	if err != nil {
		return empty, errors.New("terminal custody report is invalid")
	}
	_, cutoff, err := validateTerminalCustodyAnchorFrame(ctx, plan, digest, input, body)
	if err != nil {
		return empty, err
	}
	ctx, cancelSubmit := context.WithDeadline(ctx, cutoff)
	defer cancelSubmit()
	return voicewire.SubmitPhysicalCallbackCustodyAttestation(ctx, client, attestation)
}
