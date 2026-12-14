package stationrelay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestStationRelayPhysicalTransferGrantScope(t *testing.T) {
	fixture := newNativeFixture(t)
	_, attestation := custodyReportFixture(fixture)
	now := attestation.BoundAt.Add(100 * time.Millisecond)
	scope := voicewire.CallbackPhysicalTransferScope{Tenant: attestation.Tenant, Attempt: attestation.Attempt,
		Runtime: attestation.Runtime, Request: "44444444-4444-4444-8444-444444444444", Recipient: attestation.Recipient,
		ReadinessNonce: "55555555-5555-4555-8555-555555555555", PlanDigest: attestation.PlanDigest,
		Challenge: attestation.Challenge, Deadline: fixture.scope.Deadline}
	frame := PhysicalTransferReadiness{Attestation: attestation, ExpiresAt: attestation.BoundAt.Add(900 * time.Millisecond),
		Readiness: voicewire.CallbackPhysicalTransferReadiness{ReadinessNonce: scope.ReadinessNonce, ReadinessProof: strings.Repeat("6", 64)}}
	request := frame.Request(scope)
	_, proof, ok := request.Proofs()
	if !ok {
		t.Fatal("readiness did not create an exact physical transfer request")
	}
	digest := sha256.Sum256(proof[:])
	grant := voicewire.CallbackPhysicalTransferResponse{Outcome: "stored", Tenant: scope.Tenant, Attempt: scope.Attempt,
		Runtime: scope.Runtime, Request: scope.Request, EligibilityID: attestation.EligibilityID, SwitchCore: attestation.SwitchCore,
		AdapterBoot: attestation.AdapterBoot, Station: attestation.Station, Recipient: scope.Recipient, CustodyDigest: request.CustodyDigest,
		ReadinessNonce: scope.ReadinessNonce, ReadinessDigest: hex.EncodeToString(digest[:]), OriginalDeadline: &scope.Deadline, ExecuteUntil: &frame.ExpiresAt}
	if !frame.acceptsGrant(scope, grant, now) || frame.acceptsGrant(scope, grant, frame.ExpiresAt) {
		t.Fatal("readiness should qualify its exact first grant only before its cutoff")
	}
	if frame.acceptsGrant(scope, voicewire.CallbackPhysicalTransferResponse{Outcome: "replayed"}, now) {
		t.Fatal("redacted replay qualified as native recipient authority")
	}
	changed := grant
	changed.Recipient = "66666666-6666-4666-8666-666666666666"
	if frame.acceptsGrant(scope, changed, now) {
		t.Fatal("grant selected a different recipient")
	}
	changed = grant
	late := frame.ExpiresAt.Add(time.Microsecond)
	changed.ExecuteUntil = &late
	if frame.acceptsGrant(scope, changed, now) {
		t.Fatal("grant extended the existing custody cutoff")
	}
	old, errOld := encodePhysicalTransferScope(scope, false)
	current, errCurrent := encodePhysicalTransferScope(scope, true)
	if errOld != nil || errCurrent != nil || bytes.Equal(old, current) {
		t.Fatal("the existing one-way request negotiated the composed duplex exchange")
	}
}
