package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const terminalCustodyRecipientPinsDir = "/station-recipient-park-pins/input"

type terminalCustodyRecipientPins struct {
	Nonce            string `json:"nonce"`
	CapabilityDigest string `json:"capabilityDigest"`
	ReceiptPublicKey string `json:"receiptPublicKey"`
}

type terminalCustodyRecipientParkRecord struct {
	Proof  stationrelay.RecipientAdmissionParkProof `json:"proof"`
	Digest string                                   `json:"digest"`
}

type terminalCustodyProofHooks struct {
	preRename func() error
	preACK    func() error
	v6PreACK  func(context.Context, int, stationrelay.PhysicalTerminalCustodyV6Receipt, string) error
}

func loadTerminalCustodyRecipientPins() (terminalCustodyRecipientPins, error) {
	var pins terminalCustodyRecipientPins
	dir, err := openStationWitnessDirectory(terminalCustodyRecipientPinsDir)
	if err != nil {
		return pins, err
	}
	defer unix.Close(dir)
	if !readStationWitnessCanonical(dir, "pins.json", &pins) || !voicewire.IsUUID(pins.Nonce) ||
		!validTerminalCustodyDigest(pins.CapabilityDigest) || !validTerminalCustodyDigest(pins.ReceiptPublicKey) {
		return pins, errors.New("terminal custody recipient proof verifier pins are invalid")
	}
	return pins, nil
}

func (pins terminalCustodyRecipientPins) scope(grant voicewire.CallbackPhysicalTransferResponse) stationrelay.RecipientAdmissionScope {
	if grant.OriginalDeadline == nil || grant.ExecuteUntil == nil || pins.Nonce != grant.ReadinessNonce {
		return stationrelay.RecipientAdmissionScope{}
	}
	return stationrelay.RecipientAdmissionScope{Nonce: pins.Nonce, SwitchCore: grant.SwitchCore, Runtime: grant.Runtime, AdapterBoot: grant.AdapterBoot,
		Attempt: grant.Attempt, CapabilityDigest: pins.CapabilityDigest, Station: grant.Station, Recipient: grant.Recipient,
		OriginalDeadline: *grant.OriginalDeadline, EffectiveDeadline: *grant.ExecuteUntil, ReceiptPublicKey: pins.ReceiptPublicKey}
}

func (anchor terminalCustodyAnchor) checkpoint() stationrelay.ParkCheckpoint {
	a := anchor.Attestation
	return stationrelay.ParkCheckpoint{Tenant: a.Tenant, Attempt: a.Attempt, Runtime: a.Runtime, Core: a.SwitchCore, Generation: a.AdapterBoot,
		Park: stationrelay.Fact{Leg: a.Station, Sequence: a.ParkSequence, RawAt: a.ParkRawAt}, CommitAt: a.ParkCommitAt}
}

func (state terminalCustodyState) validRecipientPark() bool {
	proof := state.RecipientPark.Proof
	pins := terminalCustodyRecipientPins{Nonce: proof.AdmissionScope.Nonce, CapabilityDigest: proof.AdmissionScope.CapabilityDigest,
		ReceiptPublicKey: proof.AdmissionScope.ReceiptPublicKey}
	body, err := json.Marshal(proof)
	if err != nil || state.RecipientPark.Digest != terminalCustodyDigest(body) || !state.matchesRecipientPins(pins) {
		return false
	}
	return (state.Station == nil || state.Station.Receipt.Terminal.Sequence > proof.RecipientPark.Sequence) &&
		(state.Recipient == nil || state.Recipient.Receipt.Terminal.Sequence > proof.RecipientPark.Sequence)
}

func (state terminalCustodyState) matchesRecipientPins(pins terminalCustodyRecipientPins) bool {
	if state.Anchor == nil || state.RecipientPark == nil {
		return false
	}
	proof := state.RecipientPark.Proof
	// Inspection checks immutable evidence and public pins. It never reads
	// or reconstructs an executable grant or its original readiness secret.
	a := state.Anchor.Attestation
	grant := voicewire.CallbackPhysicalTransferResponse{Outcome: "stored", Tenant: a.Tenant, Attempt: a.Attempt, Runtime: a.Runtime,
		SwitchCore: a.SwitchCore, AdapterBoot: a.AdapterBoot, Station: a.Station, Recipient: a.Recipient, ReadinessNonce: proof.AdmissionScope.Nonce,
		OriginalDeadline: &state.Scope.Deadline, ExecuteUntil: &proof.AdmissionScope.EffectiveDeadline}
	return proof.Verify(state.Anchor.checkpoint(), grant, pins.scope(grant))
}

func stationTerminalCustodyRecipientProof(ctx context.Context, out io.Writer) error {
	return captureStationTerminalCustodyProofMode(ctx, out, true, true, true, nil, terminalCustodyProofHooks{})
}

func (journal *terminalCustodyJournal) storeRecipientPark(ctx context.Context, body []byte, grant voicewire.CallbackPhysicalTransferResponse,
	pins terminalCustodyRecipientPins, acknowledge func([]byte) error, out io.Writer, hooks terminalCustodyProofHooks) error {
	next := journal.state
	var proof stationrelay.RecipientAdmissionParkProof
	grantBody, grantErr := json.Marshal(grant)
	if ctx.Err() != nil || next.Version != 4 || next.Anchor == nil || next.Station != nil || next.Recipient != nil ||
		grantErr != nil || terminalCustodyDigest(grantBody) != next.GrantDigest ||
		!wirejson.Decode(body, &proof) || !proof.Verify(next.Anchor.checkpoint(), grant, pins.scope(grant)) ||
		proof.ObservedAt.After(time.Now()) {
		return errors.New("terminal custody writer refused a conflicting, late or unpinned recipient Park proof")
	}
	canonical, err := json.Marshal(proof)
	if err != nil || !bytes.Equal(body, canonical) {
		return errors.New("terminal custody writer received noncanonical recipient Park proof")
	}
	digest := terminalCustodyDigest(body)
	next.Version, next.RecipientPark = 5, &terminalCustodyRecipientParkRecord{Proof: proof, Digest: digest}
	persist := journal.persist
	if hooks.preRename != nil {
		persist = func(dir, name, staging string, state any) error {
			return persistStateBeforeRename(dir, name, staging, state, func() error {
				fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_BEFORE_RENAME %s %s\n", next.Scope.Attempt, digest)
				return hooks.preRename()
			})
		}
	}
	if err := journal.commitWith(next, persist); err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_SYNCED %s %s\n", next.Scope.Attempt, digest)
	if hooks.preACK != nil {
		if err := hooks.preACK(); err != nil {
			return err
		}
	}
	if ctx.Err() != nil || !time.Now().Before(next.Scope.Deadline) {
		return errors.New("terminal custody recipient Park proof missed its original ACK deadline")
	}
	if err := acknowledge(terminalCustodyMessage("recipient-park-stored", digest)); err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_ACKED %s %s\n", next.Scope.Attempt, digest)
	return nil
}

func sendTerminalCustodyRecipientPark(ctx context.Context, socket *stationrelay.TerminalCustodySocket, acks <-chan []byte,
	plan terminalCustodyPlan, proof stationrelay.RecipientAdmissionParkProof, out io.Writer) error {
	body, err := json.Marshal(proof)
	if err != nil {
		return errors.New("terminal custody relay could not encode its exact recipient Park proof")
	}
	ctx, stop := context.WithDeadline(ctx, plan.Deadline)
	defer stop()
	if err := socket.WriteRecipientParkProof(ctx, body); err != nil {
		return err
	}
	digest := terminalCustodyDigest(body)
	select {
	case ack := <-acks:
		if ctx.Err() == nil && bytes.Equal(ack, terminalCustodyMessage("recipient-park-stored", digest)) {
			fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_RELAY_ACKED %s %s\n", plan.Attempt, digest)
			return nil
		}
	case <-ctx.Done():
	}
	return errors.New("terminal custody relay did not receive the exact durable recipient Park proof acknowledgment")
}
