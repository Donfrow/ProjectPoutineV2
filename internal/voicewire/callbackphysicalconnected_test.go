package voicewire

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPhysicalConnectedAcknowledgmentBinding(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	request := CallbackPhysicalConnectedClaimRequest{Tenant: "10000000-0000-0000-0000-000000000001", Attempt: "20000000-0000-0000-0000-000000000002",
		Runtime: "30000000-0000-0000-0000-000000000003", Request: "40000000-0000-0000-0000-000000000004"}
	redacted := CallbackPhysicalConnectedClaimResponse{Outcome: "replayed"}
	if body, err := json.Marshal(redacted); err != nil || string(body) != `{"outcome":"replayed"}` || !redacted.ValidFor(request) {
		t.Fatal("expected only the canonical redacted confirmation on claim replay")
	}
	redacted.Tenant = request.Tenant
	if redacted.ValidFor(request) {
		t.Fatal("claim replay unexpectedly exposed metadata")
	}
	var seed [ed25519.SeedSize]byte
	seed[0] = 1
	private := ed25519.NewKeyFromSeed(seed[:])
	public := private.Public().(ed25519.PublicKey)
	confirmation := CallbackPhysicalConnectedConfirmation{Tenant: request.Tenant, Attempt: request.Attempt, Runtime: request.Runtime,
		Request: request.Request, LeaseID: "50000000-0000-0000-0000-000000000005", ScopeDigest: strings.Repeat("ab", 32), AcknowledgedAt: now}
	preimage, err := confirmation.signatureBody()
	want := `{"tenant":"10000000-0000-0000-0000-000000000001","attempt":"20000000-0000-0000-0000-000000000002","runtime":"30000000-0000-0000-0000-000000000003","request":"40000000-0000-0000-0000-000000000004","leaseId":"50000000-0000-0000-0000-000000000005","scopeDigest":"` + strings.Repeat("ab", 32) + `","acknowledgedAt":"2026-12-07T10:00:00Z"}`
	if err != nil || string(preimage) != "callback-physical-connected-confirm-v1\n"+want {
		t.Fatal("confirmation signature domain or field order changed")
	}
	if err := confirmation.Sign(private); err != nil || !confirmation.Verify(public) {
		t.Fatal("exact purpose-bound confirmation did not verify")
	}
	ack := CallbackPhysicalConnectedConfirmationAck{Outcome: "stored", Digest: confirmation.Digest(), RecordedAt: now.Add(time.Microsecond)}
	if !ack.Matches(confirmation) {
		t.Fatal("exact confirmation acknowledgment did not match submitted bytes")
	}
	changed := confirmation
	changed.AcknowledgedAt = changed.AcknowledgedAt.Add(time.Microsecond)
	if changed.Verify(public) || ack.Matches(changed) {
		t.Fatal("changed acknowledgment clock reused the old signature or receipt")
	}
	ack.RecordedAt = now.Add(-time.Microsecond)
	if ack.Matches(confirmation) {
		t.Fatal("acknowledgment was accepted before the claimed native response")
	}
}
