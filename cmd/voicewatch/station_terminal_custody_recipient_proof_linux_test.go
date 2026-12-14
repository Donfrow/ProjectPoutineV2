package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

func TestStationTerminalCustodyRecipientParkJournal(t *testing.T) {
	for _, mode := range []string{"live", "pre-rename", "pre-ack"} {
		t.Run(mode, func(t *testing.T) {
			dir, plan, station, recipient := terminalCustodyFixture(t)
			anchor, grant, pins, proof := terminalCustodyRecipientProofFixture(t, plan, station.Park)
			journal := openTerminalCustodyFixture(t, dir, &plan)
			next := journal.state
			next.Version, next.Anchor = 4, &anchor
			next.GrantDigest = terminalCustodyDigest(custodyProofFixtureBody(t, grant))
			if err := journal.commit(next); err != nil {
				t.Fatal(err)
			}
			holdErr := errors.New("fault injection")
			var hooks terminalCustodyProofHooks
			switch mode {
			case "pre-rename":
				hooks.preRename = func() error {
					if state, err := loadTerminalCustodyState(int(journal.dir.Fd())); err != nil || state.Version != 4 {
						t.Fatalf("pre-rename hook observed a published V5 snapshot: %v", err)
					}
					if info, err := os.Stat(filepath.Join(dir, terminalCustodyStageFile)); err != nil || info.Size() == 0 {
						t.Fatalf("pre-rename hook lacked the staged snapshot: %v", err)
					}
					return holdErr
				}
			case "pre-ack":
				hooks.preACK = func() error {
					state, err := loadTerminalCustodyState(int(journal.dir.Fd()))
					if err != nil || state.Version != 5 || !state.matchesRecipientPins(pins) {
						t.Fatalf("pre-ACK hook lacked the complete published proof: %v", err)
					}
					return holdErr
				}
			}
			body := custodyProofFixtureBody(t, proof)
			mismatch := pins
			mismatch.ReceiptPublicKey = strings.Repeat("a", 64)
			if err := journal.storeRecipientPark(t.Context(), body, grant, mismatch, func([]byte) error {
				t.Fatal("untrusted pins emitted an ACK")
				return nil
			}, io.Discard, hooks); err == nil {
				t.Fatal("writer accepted a signed proof under unrelated verifier pins")
			}
			var out bytes.Buffer
			acknowledged := 0
			ack := func(frame []byte) error {
				acknowledged++
				visible, err := loadTerminalCustodyState(int(journal.dir.Fd()))
				if err != nil || visible.Version != 5 || visible.RecipientPark.Proof != proof ||
					!bytes.Equal(frame, terminalCustodyMessage("recipient-park-stored", terminalCustodyDigest(body))) {
					t.Fatalf("wrong proof acknowledgment or missing durable proof: %v", err)
				}
				return nil
			}
			err := journal.storeRecipientPark(t.Context(), body, grant, pins, ack, &out, hooks)
			if mode == "live" {
				if err != nil || acknowledged != 1 || !strings.Contains(out.String(), "STATION_RECIPIENT_PARK_PROOF_ACKED") {
					t.Fatalf("live recipient proof did not receive one confirmed acknowledgment: %v", err)
				}
				if err := journal.storeRecipientPark(t.Context(), body, grant, pins, ack, io.Discard, hooks); err == nil || acknowledged != 1 {
					t.Fatal("writer reissued the already committed proof")
				}
				for _, receipt := range []stationrelay.TerminalCustodyReceipt{recipient, station} {
					if _, err := journal.append(receipt, custodyProofFixtureBody(t, receipt)); err != nil {
						t.Fatal(err)
					}
				}
			} else if err == nil || acknowledged != 0 || strings.Contains(out.String(), "STATION_RECIPIENT_PARK_PROOF_ACKED") {
				t.Fatalf("fault-injected writer exposed an acknowledgment: %v", err)
			}
			journal.close()
			read := openTerminalCustodyFixture(t, dir, nil)
			defer read.close()
			if mode == "pre-rename" {
				if read.state.Version != 4 || read.state.RecipientPark != nil {
					t.Fatal("unpublished proof survived recovery")
				}
				return
			}
			if read.state.Version != 5 || read.state.RecipientPark.Proof != proof || !read.state.matchesRecipientPins(pins) ||
				(read.state.Station != nil) != (mode == "live") || (read.state.Recipient != nil) != (mode == "live") {
				t.Fatal("recovered V5 snapshot lost the exact proof or expected terminal slots")
			}
		})
	}
}

func custodyProofFixtureBody(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func terminalCustodyRecipientProofFixture(t *testing.T, plan terminalCustodyPlan, park stationrelay.ParkCheckpoint) (
	terminalCustodyAnchor, voicewire.CallbackPhysicalTransferResponse, terminalCustodyRecipientPins, stationrelay.RecipientAdmissionParkProof) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	anchorBody := voicewire.CallbackCustodyAttestation{Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, SwitchCore: plan.Core,
		AdapterBoot: plan.Generation, Station: park.Park.Leg, Recipient: plan.Recipient, ParkSequence: park.Park.Sequence, ParkRawAt: park.Park.RawAt,
		ParkCommitAt: park.CommitAt, PlanDigest: terminalCustodyDigest(custodyProofFixtureBody(t, plan)), ParkDigest: strings.Repeat("a", 64),
		ObservationID: "98232441-f83c-4e36-aefd-b1f05e93dc71", EligibilityID: "a00346d8-b03e-4573-8fed-18b6f4530bd0",
		Challenge: "379e2cee-7892-4c74-af68-de6fc83633b0", BoundAt: now.Add(-50 * time.Millisecond)}
	anchor := terminalCustodyAnchor{Attestation: anchorBody, Digest: terminalCustodyDigest(custodyProofFixtureBody(t, anchorBody))}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pins := terminalCustodyRecipientPins{Nonce: "1448ff39-a53c-4a6e-abf4-7e2bbaced862", CapabilityDigest: strings.Repeat("b", 64),
		ReceiptPublicKey: hex.EncodeToString(pub)}
	effective := plan.Deadline.Add(-150 * time.Millisecond)
	grant := voicewire.CallbackPhysicalTransferResponse{Outcome: "stored", Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, SwitchCore: plan.Core,
		AdapterBoot: plan.Generation, Station: park.Park.Leg, Recipient: plan.Recipient, CustodyDigest: anchor.Digest, EligibilityID: anchorBody.EligibilityID,
		ReadinessNonce: pins.Nonce, OriginalDeadline: &plan.Deadline, ExecuteUntil: &effective}
	authority := pins.scope(grant)
	receipt := stationrelay.RecipientAdmissionReceipt{Branch: "z9hG4bKx", CSeq: 1, NativeSentUs: now.Add(-25 * time.Millisecond).UnixMicro(),
		KernelRxNs: now.Add(-24 * time.Millisecond).UnixNano(), NativeCommitUs: now.Add(-23 * time.Millisecond).UnixMicro(), WireDigest: strings.Repeat("c", 64)}
	signed := strings.Join([]string{"station-v2", "recipient-admission-park-receipt", authority.SwitchCore, authority.Runtime, authority.AdapterBoot,
		authority.Attempt, authority.CapabilityDigest, authority.Station, authority.Recipient, strconv.FormatInt(authority.OriginalDeadline.UnixMicro(), 10),
		strconv.FormatInt(authority.EffectiveDeadline.UnixMicro(), 10), receipt.Branch, "1", strconv.FormatInt(receipt.NativeSentUs, 10),
		strconv.FormatInt(receipt.KernelRxNs, 10), strconv.FormatInt(receipt.NativeCommitUs, 10), receipt.WireDigest}, " ")
	receipt.Signature = hex.EncodeToString(ed25519.Sign(key, []byte(signed)))
	return anchor, grant, pins, stationrelay.RecipientAdmissionParkProof{StationPark: park, AdmissionScope: authority, Admission: receipt,
		Answer:        stationrelay.Fact{Leg: plan.Recipient, Sequence: 21, RawAt: now.Add(-22 * time.Millisecond)},
		RecipientPark: stationrelay.Fact{Leg: plan.Recipient, Sequence: 22, RawAt: now.Add(-21 * time.Millisecond)}, ObservedAt: now.Add(-20 * time.Millisecond)}
}
