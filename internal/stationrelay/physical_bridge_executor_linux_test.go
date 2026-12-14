package stationrelay

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestPhysicalBridgeOneShotNativeCommand(t *testing.T) {
	scope, proof, grant, wall := physicalBridgeTestProof(t)
	creds := PhysicalBridgeCredentials{ESLPassword: strings.Repeat("1", 64), SigningKey: sha256.Sum256([]byte("test bridge key"))}
	admission, park := proof.Envelope.Proof.AdmissionScope, proof.Envelope.Proof.RecipientPark
	us := func(at time.Time) string { return strconv.FormatInt(at.UnixMicro(), 10) }
	body := strings.Join([]string{"bridge-window-physical", admission.SwitchCore, admission.Runtime, admission.AdapterBoot,
		admission.Attempt, admission.CapabilityDigest, admission.Station, admission.Recipient, scope.Request, grant.GrantID,
		admission.Nonce, proof.Envelope.ProofDigest, strconv.FormatInt(park.Sequence, 10), us(park.RawAt),
		us(admission.OriginalDeadline), us(admission.EffectiveDeadline), us(*grant.ExecuteUntil)}, " ")
	mac := hmac.New(sha256.New, creds.SigningKey[:])
	_, _ = mac.Write([]byte("station-v2 " + body))
	command := "api poutine_station_guard " + body + " " + hex.EncodeToString(mac.Sum(nil))
	for _, test := range []struct {
		name    string
		change  func(*PhysicalBridgeProof, *voicewire.CallbackPhysicalBridgeGrantResponse, *time.Time)
		reply   string
		spend   error
		dials   int64
		success bool
	}{
		{name: "one exact queued acknowledgment", reply: "+OK station-bridge-queued " + grant.GrantID, dials: 1, success: true},
		{name: "write with lost reply never retransmits", dials: 1},
		{name: "wrong acknowledgment grant ID", reply: "+OK station-bridge-queued " + scope.Request, dials: 1},
		{name: "durability failure has no native connection", spend: errors.New("disk")},
		{name: "replayed database grant has no action", change: func(_ *PhysicalBridgeProof, g *voicewire.CallbackPhysicalBridgeGrantResponse, _ *time.Time) {
			*g = voicewire.CallbackPhysicalBridgeGrantResponse{Outcome: "replayed"}
		}},
		{name: "replayed proof Ack has no action", change: func(p *PhysicalBridgeProof, _ *voicewire.CallbackPhysicalBridgeGrantResponse, _ *time.Time) {
			p.Ack.Outcome = "replayed"
		}},
		{name: "changed native boot has no action", change: func(_ *PhysicalBridgeProof, g *voicewire.CallbackPhysicalBridgeGrantResponse, _ *time.Time) {
			g.AdapterBoot = g.Runtime
		}},
		{name: "exact expired grant has no action", change: func(_ *PhysicalBridgeProof, g *voicewire.CallbackPhysicalBridgeGrantResponse, n *time.Time) {
			*n = *g.ExecuteUntil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			inProof, inGrant, now := proof, grant, wall
			if test.change != nil {
				test.change(&inProof, &inGrant, &now)
			}
			spends := 0
			native := newExecutorNativeTest(t, creds.ESLPassword, executorNativeTestStep{command: command, reply: test.reply,
				after: func() {
					if spends != 1 {
						t.Error("native request preceded its durable spend")
					}
				}})
			err := executePhysicalBridge(context.Background(), scope, inProof, inGrant, creds, func() error {
				spends++
				return test.spend
			}, native.dial, func() time.Time { return now })
			wantSpends := int(test.dials)
			if test.spend != nil {
				wantSpends = 1
			}
			if (err == nil) != test.success || native.dials.Load() != test.dials || spends != wantSpends {
				t.Fatalf("unexpected submission result: err=%v, dials=%d, spends=%d", err, native.dials.Load(), spends)
			}
		})
	}
}

func TestPhysicalBridgeConnectedSetupFence(t *testing.T) {
	scope, proof, grant, wall := physicalBridgeTestProof(t)
	setup := grant.ExecuteUntil.Add(time.Millisecond)
	scope.SetupUntil = &setup
	creds := PhysicalBridgeCredentials{ESLPassword: strings.Repeat("1", 64), SigningKey: sha256.Sum256([]byte("test bridge key"))}
	legacy := strings.Fields(signPhysicalBridgeWindow(creds.SigningKey, proof.Envelope, grant, time.Time{}))
	fields := append(legacy[:len(legacy)-1:len(legacy)-1], strconv.FormatInt(setup.UnixMicro(), 10))
	fields[1] = "bridge-window-physical-connected"
	mac := hmac.New(sha256.New, creds.SigningKey[:])
	_, _ = mac.Write([]byte("station-v2 " + strings.Join(fields[1:], " ")))
	spends := 0
	native := newExecutorNativeTest(t, creds.ESLPassword, executorNativeTestStep{
		command: "api " + strings.Join(fields, " ") + " " + hex.EncodeToString(mac.Sum(nil)),
		reply:   "+OK station-bridge-queued " + grant.GrantID,
	})
	spend := func() error { spends++; return nil }
	now := func() time.Time { return wall }
	if err := executePhysicalBridge(context.Background(), scope, proof, grant, creds, spend, native.dial, now); err != nil {
		t.Fatal(err)
	}
	setup = grant.ExecuteUntil.Add(-time.Microsecond)
	if err := executePhysicalBridge(context.Background(), scope, proof, grant, creds, spend, native.dial, now); err == nil ||
		spends != 1 || native.dials.Load() != 1 {
		t.Fatalf("a grant past the setup cutoff received authority: err=%v, spends=%d, dials=%d", err, spends, native.dials.Load())
	}
}

func physicalBridgeTestProof(t *testing.T) (PhysicalBridgeScope, PhysicalBridgeProof, voicewire.CallbackPhysicalBridgeGrantResponse, time.Time) {
	t.Helper()
	_, v4, _, _ := physicalAdmissionTestPlan()
	at := time.Now().UTC().Truncate(time.Microsecond)
	original, admissionUntil, executeUntil := at.Add(2*time.Second), at.Add(-time.Millisecond), at.Add(800*time.Millisecond)
	seed := sha256.Sum256([]byte("test physical bridge Ed25519 provenance"))
	privateKey := ed25519.NewKeyFromSeed(seed[:])
	key := hex.EncodeToString(privateKey.Public().(ed25519.PublicKey))
	admissionScope := RecipientAdmissionScope{Nonce: v4.ReadinessNonce, SwitchCore: v4.SwitchCore, Runtime: v4.Runtime,
		AdapterBoot: v4.AdapterBoot, Attempt: v4.Attempt, CapabilityDigest: strings.Repeat("a", 64), Station: v4.Station,
		Recipient: v4.Recipient, OriginalDeadline: original, EffectiveDeadline: admissionUntil, ReceiptPublicKey: key}
	receipt := RecipientAdmissionReceipt{Branch: "z9hG4bK-native-physical", CSeq: 19, NativeSentUs: at.Add(-9 * time.Millisecond).UnixMicro(),
		KernelRxNs: at.Add(-8*time.Millisecond + 283*time.Nanosecond).UnixNano(), NativeCommitUs: at.Add(-7 * time.Millisecond).UnixMicro(),
		WireDigest: strings.Repeat("c", 64)}
	preimage := append(admissionScope.nativeFields(), receipt.Branch, strconv.FormatUint(uint64(receipt.CSeq), 10),
		strconv.FormatInt(receipt.NativeSentUs, 10), strconv.FormatInt(receipt.KernelRxNs, 10), strconv.FormatInt(receipt.NativeCommitUs, 10), receipt.WireDigest)
	receipt.Signature = hex.EncodeToString(ed25519.Sign(privateKey, []byte("station-v2 "+recipientParkDomain+" "+strings.Join(preimage, " "))))
	proof := RecipientAdmissionParkProof{
		StationPark: ParkCheckpoint{Tenant: v4.Tenant, Attempt: v4.Attempt, Runtime: v4.Runtime, Core: v4.SwitchCore,
			Generation: v4.AdapterBoot, Park: Fact{Leg: v4.Station, Sequence: 22, RawAt: at.Add(-time.Second)}, CommitAt: at.Add(-2 * time.Second)},
		AdmissionScope: admissionScope, Admission: receipt, Answer: Fact{Leg: v4.Recipient, Sequence: 31, RawAt: at.Add(-6 * time.Millisecond)},
		RecipientPark: Fact{Leg: v4.Recipient, Sequence: 32, RawAt: at.Add(-5 * time.Millisecond)}, ObservedAt: at,
	}
	envelope, err := NewPhysicalRecipientParkProofEnvelope(proof, strings.Repeat("d", 64), strings.Repeat("e", 64))
	if err != nil {
		t.Fatal(err)
	}
	scope := PhysicalBridgeScope{Proof: voicewire.CallbackPhysicalParkProofScope{Tenant: v4.Tenant, Attempt: v4.Attempt, Runtime: v4.Runtime,
		SwitchCore: v4.SwitchCore, AdapterBoot: v4.AdapterBoot, Recipient: v4.Recipient, CapabilityDigest: admissionScope.CapabilityDigest,
		Nonce: v4.ReadinessNonce, ReceiptPublicKey: key, OriginalDeadline: original}, Request: "8cdb8283-a76d-4a17-9971-d23ac092df67"}
	request, ok := voicewire.NewCallbackPhysicalBridgeGrantRequest(scope.Request, envelope)
	if !ok {
		t.Fatal("invalid bridge proof fixture")
	}
	report := PhysicalBridgeProof{Envelope: envelope, Ack: voicewire.CallbackPhysicalParkProofResponse{Outcome: "stored", Digest: envelope.ProofDigest, RecordedAt: &at}}
	grant := voicewire.CallbackPhysicalBridgeGrantResponse{Outcome: "stored", GrantID: "c35bc794-53e1-410e-a42f-89af3fdd2ef3",
		Tenant: scope.Proof.Tenant, Attempt: scope.Proof.Attempt, Runtime: scope.Proof.Runtime, Request: scope.Request,
		SwitchCore: scope.Proof.SwitchCore, AdapterBoot: scope.Proof.AdapterBoot, Station: v4.Station, Recipient: v4.Recipient,
		ProofDigest: request.ProofDigest, AnchorDigest: request.AnchorDigest, V4GrantDigest: request.V4GrantDigest,
		EnvelopeDigest: request.EnvelopeDigest, OriginalDeadline: &original, ExecuteUntil: &executeUntil}
	return scope, report, grant, at
}
