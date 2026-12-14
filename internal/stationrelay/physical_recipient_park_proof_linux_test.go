package stationrelay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestPhysicalRecipientParkProofPreservesV5Bytes(t *testing.T) {
	_, grant, _, _ := physicalAdmissionTestPlan()
	at := time.Now().UTC().Truncate(time.Microsecond)
	seed := sha256.Sum256([]byte("explicit Park proof wire verifier fixture"))
	privateKey := ed25519.NewKeyFromSeed(seed[:])
	publicKey := hex.EncodeToString(privateKey.Public().(ed25519.PublicKey))
	recScope := RecipientAdmissionScope{Nonce: grant.ReadinessNonce, SwitchCore: grant.SwitchCore, Runtime: grant.Runtime,
		AdapterBoot: grant.AdapterBoot, Attempt: grant.Attempt, CapabilityDigest: strings.Repeat("a", 64), Station: grant.Station,
		Recipient: grant.Recipient, OriginalDeadline: *grant.OriginalDeadline, EffectiveDeadline: *grant.ExecuteUntil, ReceiptPublicKey: publicKey}
	receipt := RecipientAdmissionReceipt{Branch: "z9hG4bK-compact", CSeq: 19, NativeSentUs: at.Add(-1200 * time.Microsecond).UnixMicro(),
		KernelRxNs: at.Add(-733*time.Microsecond + 283*time.Nanosecond).UnixNano(), NativeCommitUs: at.Add(-100 * time.Microsecond).UnixMicro(),
		WireDigest: strings.Repeat("c", 64)}
	signed := append(recScope.nativeFields(), receipt.Branch, strconv.FormatUint(uint64(receipt.CSeq), 10),
		strconv.FormatInt(receipt.NativeSentUs, 10), strconv.FormatInt(receipt.KernelRxNs, 10), strconv.FormatInt(receipt.NativeCommitUs, 10), receipt.WireDigest)
	receipt.Signature = hex.EncodeToString(ed25519.Sign(privateKey, []byte("station-v2 "+recipientParkDomain+" "+strings.Join(signed, " "))))
	proof := RecipientAdmissionParkProof{
		StationPark: ParkCheckpoint{Tenant: grant.Tenant, Attempt: grant.Attempt, Runtime: grant.Runtime, Core: grant.SwitchCore,
			Generation: grant.AdapterBoot, Park: Fact{Leg: grant.Station, Sequence: 22, RawAt: at.Add(-time.Second)}, CommitAt: at.Add(-2 * time.Second)},
		AdmissionScope: recScope, Admission: receipt, Answer: Fact{Leg: grant.Recipient, Sequence: 31, RawAt: at.Add(-2 * time.Millisecond)},
		RecipientPark: Fact{Leg: grant.Recipient, Sequence: 32, RawAt: at.Add(-1300 * time.Microsecond)}, ObservedAt: at,
	}
	native, err := json.Marshal(proof)
	if err != nil || !proof.Verify(proof.StationPark, grant, recScope) {
		t.Fatalf("fixture is not an exact native Park proof: %v", err)
	}
	envelope, err := NewPhysicalRecipientParkProofEnvelope(proof, strings.Repeat("d", 64), strings.Repeat("e", 64))
	if err != nil || !envelope.VerifyPublicKey(publicKey) {
		t.Fatalf("native proof failed portable encode/verify: %v", err)
	}
	inner, err := json.Marshal(envelope.Proof)
	digest := sha256.Sum256(native)
	if err != nil || !bytes.Equal(inner, native) || envelope.ProofDigest != hex.EncodeToString(digest[:]) {
		t.Fatal("portable proof changed the original V5 bytes or digest")
	}
	scope := voicewire.CallbackPhysicalParkProofScope{Tenant: grant.Tenant, Attempt: recScope.Attempt, Runtime: recScope.Runtime,
		SwitchCore: recScope.SwitchCore, AdapterBoot: recScope.AdapterBoot, Recipient: recScope.Recipient,
		CapabilityDigest: recScope.CapabilityDigest, Nonce: recScope.Nonce, OriginalDeadline: recScope.OriginalDeadline,
		ReceiptPublicKey: publicKey}
	if !scope.Matches(envelope) {
		t.Fatal("exact reporter provision did not match the envelope")
	}
	scope.ReceiptPublicKey = strings.Repeat("f", 64)
	if scope.Matches(envelope) || envelope.VerifyPublicKey(scope.ReceiptPublicKey) {
		t.Fatal("a different provisioned public key authenticated the supplied envelope")
	}
	envelope.Proof.Admission.KernelRxNs++
	if envelope.Valid() {
		t.Fatal("changed nested proof did not invalidate the V5 digest")
	}
}
