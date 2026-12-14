package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const (
	physicalPickupNativeTLSDir    = "/station-physical-pickup-native-tls/input"
	physicalPickupNativeBundleEnv = "V2_CALLBACK_PICKUP_NATIVE_PROOF_BUNDLE"
)

func submitStationPhysicalPickupNative(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != stationrelay.PhysicalPickupNativeReporterUID {
		return errors.New("native pickup reporter requires its isolated Unix identity")
	}
	mode := os.Getenv(physicalPickupNativeBundleEnv)
	var privateOutput physicalTransferRegistrationPipe
	if mode != "" {
		var err error
		privateOutput, err = openInstalledStationProofPipe(out, mode)
		if err != nil {
			return err
		}
		defer privateOutput.close()
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tlsDir, err := openStationWitnessDirectory(physicalPickupNativeTLSDir)
	if err != nil {
		return err
	}
	defer unix.Close(tlsDir)
	source, err := readStationWitnessInput(tlsDir, "source-id", 36)
	if err != nil || !voicewire.IsUUID(string(source)) {
		return errors.New("native pickup reporter requires its exact enrolled source id")
	}
	identity, roots, err := stationWitnessTLS(tlsDir, voicewire.CallbackPhysicalPickupNativeName)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackPhysicalPickupNativeName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	auditDir, err := openPhysicalBridgeGrantAudit(true)
	if err != nil {
		return err
	}
	defer unix.Close(auditDir)
	if mode == "" {
		if _, err := fmt.Fprintf(out, "STATION_PHYSICAL_PICKUP_NATIVE_REPORTER_READY %s\n", source); err != nil {
			return err
		}
	}
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for terminalCustodyNameAbsent(auditDir, physicalBridgeGrantAuditFile) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("native pickup reporter never received a committed bridge grant binding: %w", ctx.Err())
		case <-tick.C:
		}
	}
	grant, err := readPhysicalBridgeGrantAudit(auditDir)
	if err != nil {
		return err
	}
	binding := physicalBridgeNativeBinding(grant)
	observation, err := stationrelay.ReadPhysicalPickupNativeObservation(ctx, binding)
	if err != nil {
		return err
	}
	anchor := observation.Anchor
	if anchor.Tenant != grant.Tenant || anchor.Runtime != grant.Runtime || anchor.SwitchCore != grant.SwitchCore ||
		anchor.AdapterBoot != grant.AdapterBoot || anchor.Station != grant.Station || anchor.Recipient != grant.Recipient ||
		!anchor.CommitAt.Before(*grant.ExecuteUntil) {
		return errors.New("native pickup observation differs from the committed bridge grant")
	}
	proof := voicewire.CallbackPhysicalPickupEvidence{
		Tenant: anchor.Tenant, Attempt: anchor.Attempt, Runtime: anchor.Runtime, SwitchCore: anchor.SwitchCore, AdapterBoot: anchor.AdapterBoot,
		Station: anchor.Station, Recipient: anchor.Recipient, GrantID: anchor.GrantID, Nonce: anchor.Nonce, ProofDigest: anchor.ProofDigest,
		Kind: "native_bridge", SourceID: string(source), BridgeSequence: anchor.BridgeSequence, CommitAt: anchor.CommitAt,
		FirstSequence: anchor.BridgeSequence, LastSequence: anchor.BridgeSequence,
		FirstRawAt: observation.RawAt, LastRawAt: observation.RawAt, ObservedAt: observation.ObservedAt,
	}
	if !proof.Valid() {
		return errors.New("native pickup witness did not preserve its exact event sequence and separate clocks")
	}
	ctx, stopOriginal := context.WithDeadline(ctx, binding.OriginalDeadline)
	defer stopOriginal()
	ctx, stopAcquisition := context.WithDeadline(ctx, anchor.CommitAt.Add(2*time.Second))
	defer stopAcquisition()
	ack, err := voicewire.SubmitCallbackPhysicalPickupEvidence(ctx, client, proof)
	if err != nil {
		return fmt.Errorf("native pickup evidence submission failed: %w", err)
	}
	if ack.Outcome != "stored" {
		return errors.New("native pickup evidence did not receive its first exact durable acknowledgement")
	}
	if mode == "required" {
		cutoff := anchor.CommitAt.Add(2 * time.Second)
		if binding.OriginalDeadline.Before(cutoff) {
			cutoff = binding.OriginalDeadline
		}
		return writeStationNativePickupBundle(ctx, cutoff, privateOutput, voicewire.CallbackPhysicalPickupNativeProofBundle{
			Proof: proof, Ack: ack,
		})
	}
	_, err = fmt.Fprintf(out, "STATION_PHYSICAL_PICKUP_NATIVE_EVIDENCE_STORED %s %s %s\n", anchor.Attempt, anchor.GrantID, ack.Digest)
	return err
}

func writeStationNativePickupBundle(ctx context.Context, cutoff time.Time, pipe physicalTransferRegistrationPipe, proof voicewire.CallbackPhysicalPickupNativeProofBundle) error {
	refused := errors.New("native Pickup bundle did not publish the first committed proof inside its original window")
	if !proof.Valid() || !proof.Ack.RecordedAt.Before(cutoff) {
		return refused
	}
	body, err := json.Marshal(proof)
	if err != nil || !writeStationPrivatePipeFrame(ctx, cutoff, pipe, append(body, '\n')) {
		return refused
	}
	return nil
}
