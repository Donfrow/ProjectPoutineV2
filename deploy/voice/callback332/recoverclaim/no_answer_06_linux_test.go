package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"testing"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

// Never persist the original pair or admission scope in the test binary.
// The opt-in, network-free check consumes relay JSON and retirement JSON as two lines.
func TestRecovered10OriginalProof(t *testing.T) {
	if os.Getenv("CALLBACK_333_10_PROOF_STDIN") != "1" {
		t.Skip("requires original 10 proof on stdin")
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 6000))
	relay, wire, found := bytes.Cut(raw, []byte("\n"))
	var scope stationrelay.Scope
	var proof noAnswer06Proof
	if err != nil || !found || !pinnedHash(relay, "42727fcebd53ecbc9b60decd16a5adbe7eb2ae8b6160f66a3bb42bfd303ebcbf") ||
		!pinnedHash(wire, "c6b47aa09a5bfa355af8f5ae5cd4a825985e6cad4b46367a7abee533bb218e40") {
		t.Fatal("original relay or retirement frame digest changed")
	}
	if !readCanonicalNoAnswer06(relay, &scope, false) {
		t.Fatal("noncanonical relay")
	}
	if !readCanonicalNoAnswer06(wire, &proof, true) {
		t.Fatal("noncanonical wire")
	}
	if !matchesRetirementTrial("10", scope.Tenant, scope.Runtime) || !scope.Valid() {
		t.Fatal("invalid relay")
	}
	if !proof.matchesOriginalScope(scope) {
		t.Fatal("original relay and pair scope differ")
	}
	if !proof.Station.Valid() || !proof.Recipient.Valid() || !proof.Admission.VerifyPark(proof.AdmissionScope) ||
		proof.Station.Terminal.Sequence <= proof.Recipient.Terminal.Sequence ||
		proof.Station.Terminal.RawAt.UnixMicro() < proof.Recipient.TimerUTCMicros {
		t.Fatal("original pair terminal bounds or park admission did not verify")
	}
}

func TestNoAnswer06MatchesOriginalAttemptBoot(t *testing.T) {
	original := stationrelay.Scope{Tenant: "a98956e3-ae77-4dae-b490-ace2946ead01", Runtime: "d62fd12f-eaba-4136-bcfb-a235d316ca7a",
		Core: "411dc987-8424-43bc-84b9-b7ddcd250960", Attempt: "60568f4e-9924-4b67-a121-44dd201e7f57",
		Generation: "fe64ed54-c0ba-4bb0-9ef2-6767a202c865"}
	identity := voicewire.CallbackNoAnswerScope{Tenant: original.Tenant, Runtime: original.Runtime,
		Attempt: original.Attempt, SwitchCore: original.Core, AdapterBoot: original.Generation}
	proof := noAnswer06Proof{Station: voicewire.CallbackNoAnswerStation{CallbackNoAnswerScope: identity},
		Recipient: voicewire.CallbackNoAnswerRecipient{CallbackNoAnswerScope: identity},
		AdmissionScope: stationrelay.RecipientAdmissionScope{Runtime: original.Runtime, SwitchCore: original.Core,
			Attempt: original.Attempt, AdapterBoot: original.Generation}}
	if !proof.matchesOriginalScope(original) {
		t.Fatal("the exact original per-attempt adapter boot did not qualify")
	}
	wrong := proof
	wrong.Station.AdapterBoot = "7d2573b1-9d64-4fb8-8ba4-3ad8603a5417"
	if wrong.matchesOriginalScope(original) {
		t.Fatal("the enrollment generation was accepted for Station adapter boot")
	}
	wrong = proof
	wrong.Recipient.AdapterBoot = "7d2573b1-9d64-4fb8-8ba4-3ad8603a5417"
	if wrong.matchesOriginalScope(original) {
		t.Fatal("the enrollment generation was accepted for recipient adapter boot")
	}
	wrong = proof
	wrong.AdmissionScope.Attempt = original.Core
	if wrong.matchesOriginalScope(original) {
		t.Fatal("recipient admission from another attempt was accepted")
	}
}

func TestNoAnswer06LostNativeAcknowledgement(t *testing.T) {
	if os.Geteuid() != 65532 || os.Getegid() != 65532 {
		t.Skip("native journal requires the exact disposable switch identity")
	}
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	attempt := "60568f4e-9924-4b67-a121-44dd201e7f57"
	digest := sha256.Sum256([]byte("scope and receipt canonical bytes"))
	checks, mutations := 0, 0
	lost := errors.New("synthetic ACK interruption")
	verify := func(readOnly bool) error {
		if readOnly {
			checks++
			return nil
		}
		mutations++
		if mutations == 1 {
			return lost
		}
		return nil
	}
	if err := sealNativeNoAnswer06(directory, attempt, digest, verify); !errors.Is(err, lost) || checks != 1 || mutations != 1 {
		t.Fatalf("lost acknowledgement was not durably reserved: %v checks=%d mutations=%d", err, checks, mutations)
	}
	if err := sealNativeNoAnswer06(directory, attempt, sha256.Sum256([]byte("different evidence")), verify); err == nil || checks != 1 || mutations != 1 {
		t.Fatalf("changed input was accepted after lost acknowledgement: %v checks=%d mutations=%d", err, checks, mutations)
	}
	if err := sealNativeNoAnswer06(directory, attempt, digest, verify); err != nil || checks != 1 || mutations != 2 {
		t.Fatalf("identical input could not recover native ACK: %v checks=%d mutations=%d", err, checks, mutations)
	}
	if err := sealNativeNoAnswer06(directory, attempt, digest, verify); err != nil || checks != 2 || mutations != 2 {
		t.Fatalf("confirmed replay was not read-only: %v checks=%d mutations=%d", err, checks, mutations)
	}
}
