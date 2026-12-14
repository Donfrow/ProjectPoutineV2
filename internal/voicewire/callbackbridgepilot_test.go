package voicewire

import (
	"strings"
	"testing"
	"time"
)

func TestCallbackBridgePilotProofKeepsNativeAndAdmissionClocks(t *testing.T) {
	arrived := time.Date(2026, time.December, 8, 19, 0, 0, 0, time.UTC)
	proof := CallbackBridgePilotProof{
		Tenant: "10000000-0000-4000-8000-000000000001", Attempt: "10000000-0000-4000-8000-000000000002",
		Runtime: "10000000-0000-4000-8000-000000000003", SwitchCore: "10000000-0000-4000-8000-000000000004",
		AdapterBoot: "10000000-0000-4000-8000-000000000005", Station: "10000000-0000-4000-8000-000000000006",
		Recipient: "10000000-0000-4000-8000-000000000007", Request: "10000000-0000-4000-8000-000000000008",
		CustodyDigest: strings.Repeat("a", 64), WireDigest: strings.Repeat("b", 64), Branch: "z9hG4bKexact-b", CSeq: 1,
		ReceivedAt: arrived, AdmittedAt: arrived.Add(time.Millisecond), AnswerSequence: 11, AnswerRawAt: arrived.Add(-time.Millisecond),
		ParkSequence: 12, ParkRawAt: arrived.Add(2 * time.Millisecond), ObservedAt: arrived.Add(3 * time.Millisecond),
	}
	if !proof.Valid() {
		t.Fatal("a cached raw Answer and an ordered actual admission should be accepted")
	}
	for _, test := range []struct {
		name   string
		mutate func(*CallbackBridgePilotProof)
	}{
		{"admission before receive", func(p *CallbackBridgePilotProof) { p.AdmittedAt = p.ReceivedAt.Add(-time.Microsecond) }},
		{"Park before Answer", func(p *CallbackBridgePilotProof) { p.ParkSequence = p.AnswerSequence - 1 }},
		{"observation before Park", func(p *CallbackBridgePilotProof) { p.ObservedAt = p.ParkRawAt.Add(-time.Microsecond) }},
		{"recipient is station", func(p *CallbackBridgePilotProof) { p.Recipient = p.Station }},
	} {
		t.Run(test.name, func(t *testing.T) {
			broken := proof
			test.mutate(&broken)
			if broken.Valid() {
				t.Fatal("invalid synthetic recipient evidence was accepted")
			}
		})
	}
}
