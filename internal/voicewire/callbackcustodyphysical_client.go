package voicewire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"
)

// SubmitPhysicalCallbackCustodyAttestation submits the one live, bound
// observation over the dedicated local mTLS connection.
func SubmitPhysicalCallbackCustodyAttestation(ctx context.Context, client *http.Client, attestation CallbackCustodyAttestation) (CallbackCustodyAttestationResponse, error) {
	var response CallbackCustodyAttestationResponse
	cutoff := attestation.BoundAt.Add(CallbackCustodyAttestationTTL)
	if !attestation.Valid() || !time.Now().Before(cutoff) {
		return response, errCallbackEligibilityUnacknowledged
	}
	ctx, cancel := context.WithDeadline(ctx, cutoff)
	defer cancel()
	body, err := postCallbackEligibility(ctx, client, CallbackPhysicalCustodyWitnessName, CallbackCustodyAttestationPath, attestation, &response)
	if err != nil {
		return CallbackCustodyAttestationResponse{}, err
	}
	digest := sha256.Sum256(body)
	if (response.Outcome != "stored" && response.Outcome != "replayed") || response.Digest != hex.EncodeToString(digest[:]) ||
		response.RecordedAt == nil || !validPrivateCallbackStationClock(*response.RecordedAt) ||
		response.RecordedAt.Before(attestation.BoundAt) || !response.RecordedAt.Before(cutoff) {
		return CallbackCustodyAttestationResponse{}, errCallbackEligibilityUnacknowledged
	}
	return response, nil
}
