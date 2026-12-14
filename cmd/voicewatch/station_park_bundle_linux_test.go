package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

func TestStationParkBundlePreservesExactCustodyInput(t *testing.T) {
	proof, cutoff := stationParkProofBundleFixture()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	pipe, err := openPhysicalTransferRegistrationPipe(write, unix.O_WRONLY)
	if err != nil {
		write.Close()
		t.Fatal(err)
	}
	ctx, stop := context.WithDeadline(context.Background(), cutoff)
	defer stop()
	err = writeStationParkProofBundle(ctx, cutoff, pipe, proof)
	pipe.close()
	write.Close()
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(read)
	if err != nil || !bytes.Contains(body, []byte(`"sequence":18014398509482107`)) {
		t.Fatalf("native sequence or frame changed: %v", err)
	}
	var actual voicewire.CallbackStationParkProofBundle
	if err := json.Unmarshal(body, &actual); err != nil || actual.Checkpoint != proof.Checkpoint || !actual.Valid() {
		t.Fatalf("canonical Park proof changed: %v", err)
	}
	input := voicewire.CallbackPhysicalCustodyInput{
		Checkpoint: actual.Checkpoint, ParkAck: actual.ParkAck,
		Eligibility: voicewire.CallbackRecipientEligibilityResponse{
			Outcome: "stored", EligibilityID: "a1234567-89ab-4cde-8f01-111111111111", ExpiresAt: &cutoff,
		},
	}
	if !input.Valid() {
		t.Fatal("verified bundle could not be joined to the independent eligibility receipt")
	}
}

func TestStationParkBundleWithholdsInvalidOrLateReceipt(t *testing.T) {
	for _, scenario := range []struct {
		name string
		edit func(*voicewire.CallbackStationParkProofBundle, *time.Time)
	}{
		{"outcome-only replay", func(proof *voicewire.CallbackStationParkProofBundle, _ *time.Time) {
			proof.ParkAck.Outcome = "replayed"
		}},
		{"lost response", func(proof *voicewire.CallbackStationParkProofBundle, _ *time.Time) {
			proof.ParkAck = voicewire.CallbackStationParkCheckpointResponse{}
		}},
		{"changed sequence", func(proof *voicewire.CallbackStationParkProofBundle, _ *time.Time) { proof.Checkpoint.Sequence++ }},
		{"expired window", func(_ *voicewire.CallbackStationParkProofBundle, cutoff *time.Time) {
			*cutoff = time.Now().Add(-time.Second)
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			proof, cutoff := stationParkProofBundleFixture()
			scenario.edit(&proof, &cutoff)
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			pipe, err := openPhysicalTransferRegistrationPipe(write, unix.O_WRONLY)
			if err != nil {
				write.Close()
				t.Fatal(err)
			}
			ctx, stop := context.WithDeadline(context.Background(), cutoff)
			defer stop()
			err = writeStationParkProofBundle(ctx, cutoff, pipe, proof)
			pipe.close()
			write.Close()
			if err == nil {
				t.Fatal("invalid or late proof was published")
			}
			if body, err := io.ReadAll(read); err != nil || len(body) != 0 {
				t.Fatalf("invalid proof escaped onto its private pipe: %v", err)
			}
		})
	}
}

func stationParkProofBundleFixture() (voicewire.CallbackStationParkProofBundle, time.Time) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	checkpoint := voicewire.CallbackStationParkCheckpoint{
		Tenant: "a1234567-89ab-4cde-8f01-111111111112", Attempt: "a1234567-89ab-4cde-8f01-111111111113",
		Runtime: "a1234567-89ab-4cde-8f01-111111111114", SwitchCore: "a1234567-89ab-4cde-8f01-111111111115",
		AdapterBoot: "a1234567-89ab-4cde-8f01-111111111116", ObservationID: "a1234567-89ab-4cde-8f01-111111111117",
		Challenge: "a1234567-89ab-4cde-8f01-111111111118", Leg: "a1234567-89ab-4cde-8f01-111111111119",
		Sequence: 1<<54 + 123, RawAt: now.Add(-2 * time.Millisecond), CommitAt: now.Add(-time.Millisecond), ObservedAt: now,
	}
	body, _ := json.Marshal(checkpoint)
	digest := sha256.Sum256(body)
	return voicewire.CallbackStationParkProofBundle{Checkpoint: checkpoint, ParkAck: voicewire.CallbackStationParkCheckpointResponse{
		Outcome: "stored", Digest: hex.EncodeToString(digest[:]), RecordedAt: &now,
	}}, now.Add(time.Second)
}

func TestStationNativePickupProofBundle(t *testing.T) {
	park, cutoff := stationParkProofBundleFixture()
	c := park.Checkpoint
	proof := voicewire.CallbackPhysicalPickupEvidence{
		Tenant: c.Tenant, Attempt: c.Attempt, Runtime: c.Runtime, SwitchCore: c.SwitchCore, AdapterBoot: c.AdapterBoot,
		Station: c.Leg, Recipient: "a1234567-89ab-4cde-8f01-111111111120", GrantID: "a1234567-89ab-4cde-8f01-111111111121",
		Nonce: "a1234567-89ab-4cde-8f01-111111111122", ProofDigest: park.ParkAck.Digest, Kind: "native_bridge",
		SourceID: "a1234567-89ab-4cde-8f01-111111111123", BridgeSequence: c.Sequence, CommitAt: c.CommitAt,
		FirstSequence: c.Sequence, LastSequence: c.Sequence, FirstRawAt: c.RawAt, LastRawAt: c.RawAt, ObservedAt: c.ObservedAt,
	}
	encoded, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(encoded)
	bundle := voicewire.CallbackPhysicalPickupNativeProofBundle{Proof: proof, Ack: voicewire.CallbackPhysicalPickupEvidenceAck{
		Outcome: "stored", Digest: hex.EncodeToString(digest[:]), RecordedAt: &c.ObservedAt,
	}}
	for _, scenario := range []struct {
		name string
		edit func(*voicewire.CallbackPhysicalPickupNativeProofBundle, *time.Time)
	}{
		{name: "original", edit: nil},
		{name: "replay", edit: func(b *voicewire.CallbackPhysicalPickupNativeProofBundle, _ *time.Time) { b.Ack.Outcome = "replayed" }},
		{name: "wrong digest", edit: func(b *voicewire.CallbackPhysicalPickupNativeProofBundle, _ *time.Time) { b.Ack.Digest = "" }},
		{name: "different actor kind", edit: func(b *voicewire.CallbackPhysicalPickupNativeProofBundle, _ *time.Time) {
			b.Proof.Kind = "recipient_media"
		}},
		{name: "expired", edit: func(_ *voicewire.CallbackPhysicalPickupNativeProofBundle, deadline *time.Time) {
			*deadline = time.Now().Add(-time.Second)
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			candidate, deadline := bundle, cutoff
			if scenario.edit != nil {
				scenario.edit(&candidate, &deadline)
			}
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			pipe, err := openPhysicalTransferRegistrationPipe(write, unix.O_WRONLY)
			if err != nil {
				write.Close()
				t.Fatal(err)
			}
			ctx, stop := context.WithDeadline(context.Background(), deadline)
			defer stop()
			publishErr := writeStationNativePickupBundle(ctx, deadline, pipe, candidate)
			pipe.close()
			write.Close()
			body, err := io.ReadAll(read)
			if err != nil {
				t.Fatal(err)
			}
			if scenario.edit != nil {
				if publishErr == nil || len(body) != 0 {
					t.Fatal("invalid Pickup proof escaped onto its private pipe")
				}
				return
			}
			var actual voicewire.CallbackPhysicalPickupNativeProofBundle
			if publishErr != nil || json.Unmarshal(body, &actual) != nil || !actual.Valid() || actual.Proof.Anchor() != proof.Anchor() ||
				!bytes.Contains(body, []byte(`"bridgeSequence":18014398509482107`)) {
				t.Fatalf("exact Pickup evidence changed on its private pipe: %v", publishErr)
			}
		})
	}
}
