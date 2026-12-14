package stationrelay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestStationRelayPhysicalCustodyOneUseReport(t *testing.T) {
	fixture := newNativeFixture(t)
	path, uid, gid := stationRelayTestDir(t)
	scope, proof := custodyReportFixture(fixture)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	available, result := make(chan struct{}), make(chan error, 1)
	go func() {
		result <- serveCustodyReport(ctx, path, uid, gid, uid, scope, proof, func() { close(available) })
	}()
	select {
	case <-available:
	case err := <-result:
		t.Fatalf("custody report did not publish: %v", err)
	case <-ctx.Done():
		t.Fatal("custody report socket did not become available")
	}
	wrong := scope
	wrong.Challenge = scope.Attempt
	if got, err := readCustodyReport(ctx, path, uid, gid, wrong, false); err == nil || got != (voicewire.CallbackCustodyAttestation{}) {
		t.Fatal("a different provisioned challenge received the live report")
	}
	if got, err := readCustodyReport(ctx, path, uid, gid, scope, false); err != nil || got != proof {
		t.Fatalf("exact witness did not receive the original bound report: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	replay, stopReplay := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stopReplay()
	if got, err := readCustodyReport(replay, path, uid, gid, scope, false); err == nil || got != (voicewire.CallbackCustodyAttestation{}) {
		t.Fatal("a subsequent read recovered live report authority")
	}
}

func TestStationRelayPhysicalCustodyReportDurableAcknowledgment(t *testing.T) {
	for _, outcome := range []string{"stored", "replayed", "wrong digest", "clock before bound"} {
		t.Run(outcome, func(t *testing.T) {
			fixture := newNativeFixture(t)
			path, uid, gid := stationRelayTestDir(t)
			scope, proof := custodyReportFixture(fixture)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			ready, relay := make(chan struct{}), make(chan error, 1)
			go func() {
				relay <- serveScopedCustodyReport(ctx, path, uid, gid, uid, scope, proof, func() { close(ready) }, true)
			}()
			select {
			case <-ready:
			case err := <-relay:
				t.Fatalf("duplex listener was unavailable: %v", err)
			case <-ctx.Done():
				t.Fatal("duplex listener did not open")
			}
			if got, err := readCustodyReport(ctx, path, uid, gid, scope, false); err == nil || got != (voicewire.CallbackCustodyAttestation{}) {
				t.Fatal("one-way report command entered duplex mode")
			}
			attempts := 0
			got, ack, witnessErr := readScopedCustodyReport(ctx, path, uid, gid, scope, false,
				func(_ context.Context, got voicewire.CallbackCustodyAttestation) (voicewire.CallbackCustodyAttestationResponse, error) {
					attempts++
					if got != proof {
						t.Fatal("witness submitted a changed physical attestation")
					}
					select {
					case <-relay:
						t.Fatal("relay continued before a durable acknowledgement")
					default:
					}
					body, err := json.Marshal(got)
					if err != nil {
						return voicewire.CallbackCustodyAttestationResponse{}, err
					}
					sum := sha256.Sum256(body)
					recordedAt := time.Now().UTC().Truncate(time.Microsecond)
					ack := voicewire.CallbackCustodyAttestationResponse{Outcome: "stored", Digest: hex.EncodeToString(sum[:]), RecordedAt: &recordedAt}
					switch outcome {
					case "replayed":
						ack.Outcome = "replayed"
					case "wrong digest":
						ack.Digest = strings.Repeat("3", 64)
					case "clock before bound":
						recordedAt = proof.BoundAt.Add(-time.Microsecond)
					}
					return ack, nil
				})
			wantOK := outcome == "stored"
			relayErr := <-relay
			if (witnessErr == nil) != wantOK || (relayErr == nil) != wantOK || attempts != 1 {
				t.Fatalf("unexpected duplex outcome: attempted %d, relay %v witness %v", attempts, relayErr, witnessErr)
			}
			if wantOK && (got != proof || ack.Outcome != "stored") {
				t.Fatal("witness returned changed durable acknowledgement")
			}
		})
	}
}

func custodyReportFixture(fixture *nativeFixture) (CustodyReportScope, voicewire.CallbackCustodyAttestation) {
	scope := CustodyReportScope{Tenant: fixture.scope.Tenant, Attempt: fixture.scope.Attempt,
		Challenge: "11111111-1111-4111-8111-111111111111", PlanDigest: strings.Repeat("1", 64), Deadline: fixture.scope.Deadline}
	proof := voicewire.CallbackCustodyAttestation{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: fixture.scope.Runtime,
		SwitchCore: fixture.scope.Core, AdapterBoot: fixture.scope.Generation, ObservationID: "22222222-2222-4222-8222-222222222222",
		Station: testLeg, Recipient: testCustodyRecipient, ParkSequence: 43, ParkRawAt: fixture.parkAt, ParkCommitAt: fixture.commitAt,
		ParkDigest: strings.Repeat("2", 64), EligibilityID: "33333333-3333-4333-8333-333333333333",
		Challenge: scope.Challenge, PlanDigest: scope.PlanDigest, BoundAt: time.Now().UTC().Truncate(time.Microsecond)}
	return scope, proof
}
