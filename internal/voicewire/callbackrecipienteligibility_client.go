package voicewire

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const callbackParkObservationLifetime = 2 * time.Second

var errCallbackEligibilityUnacknowledged = errors.New("callback Park or eligibility did not receive an exact durable acknowledgment")

// SubmitCallbackStationParkCheckpoint submits one authenticated Park observation.
func SubmitCallbackStationParkCheckpoint(ctx context.Context, client *http.Client, checkpoint CallbackStationParkCheckpoint) (CallbackStationParkCheckpointResponse, error) {
	var response CallbackStationParkCheckpointResponse
	if !checkpoint.Valid() {
		return response, errCallbackEligibilityUnacknowledged
	}
	body, err := postCallbackEligibility(ctx, client, CallbackStationParkWitnessName, CallbackStationParkCheckpointPath, checkpoint, &response)
	if err != nil {
		return CallbackStationParkCheckpointResponse{}, err
	}
	digest := sha256.Sum256(body)
	if (response.Outcome != "stored" && response.Outcome != "replayed") || response.Digest != hex.EncodeToString(digest[:]) ||
		response.RecordedAt == nil || !validPrivateCallbackStationClock(*response.RecordedAt) ||
		response.RecordedAt.Before(checkpoint.ObservedAt) || !response.RecordedAt.Before(checkpoint.ObservedAt.Add(callbackParkObservationLifetime)) {
		return CallbackStationParkCheckpointResponse{}, errCallbackEligibilityUnacknowledged
	}
	return response, nil
}

// RequestCallbackRecipientEligibility submits one scoped request. Exact
// replay carries no eligibility authority.
func RequestCallbackRecipientEligibility(ctx context.Context, client *http.Client, request CallbackRecipientEligibilityRequest) (CallbackRecipientEligibilityResponse, error) {
	var response CallbackRecipientEligibilityResponse
	if _, ok := request.CheckpointDigest(); !ok {
		return response, errCallbackEligibilityUnacknowledged
	}
	if _, err := postCallbackEligibility(ctx, client, CallbackRecipientEligibilityName, CallbackRecipientEligibilityPath, request, &response); err != nil {
		return CallbackRecipientEligibilityResponse{}, err
	}
	if response == (CallbackRecipientEligibilityResponse{Outcome: "replayed"}) {
		return response, nil
	}
	now := time.Now()
	if response.Outcome != "stored" || !IsUUID(response.EligibilityID) || response.ExpiresAt == nil ||
		!validPrivateCallbackStationClock(*response.ExpiresAt) || !now.Before(*response.ExpiresAt) ||
		response.ExpiresAt.After(now.Add(callbackParkObservationLifetime)) {
		return CallbackRecipientEligibilityResponse{}, errCallbackEligibilityUnacknowledged
	}
	return response, nil
}

// CallbackStationLeafHasPurpose requires an unambiguous dedicated DNS SAN.
func CallbackStationLeafHasPurpose(leaf *x509.Certificate, purpose string) bool {
	return leaf != nil && len(leaf.DNSNames) == 1 && leaf.DNSNames[0] == purpose &&
		len(leaf.IPAddresses) == 0 && len(leaf.EmailAddresses) == 0 && len(leaf.URIs) == 0
}

func postCallbackEligibility(ctx context.Context, client *http.Client, purpose, path string, input, output any) ([]byte, error) {
	return postCallbackPrivateJSON(ctx, client, purpose, path, input, output, 512)
}

func postCallbackPrivateJSON(ctx context.Context, client *http.Client, purpose, path string, input, output any, limit int) ([]byte, error) {
	if client == nil {
		return nil, errCallbackEligibilityUnacknowledged
	}
	transport, ok := client.Transport.(*callbackStationPrivateTransport)
	if !ok || transport == nil || !CallbackStationLeafHasPurpose(transport.leaf, purpose) {
		return nil, errCallbackEligibilityUnacknowledged
	}
	body, err := json.Marshal(input)
	if err != nil {
		return nil, errCallbackEligibilityUnacknowledged
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+ServerName+path, bytes.NewReader(body))
	if err != nil {
		return nil, errCallbackEligibilityUnacknowledged
	}
	request.GetBody = nil
	request.Header.Set("Content-Type", "application/json")
	response, err := newCallbackStationHTTPClient(transport).Do(request)
	if err != nil {
		return nil, errCallbackEligibilityUnacknowledged
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !verifiedStationClaimTLS(response.TLS) ||
		len(response.Header.Values("Content-Type")) != 1 || response.Header.Get("Content-Type") != "application/json" ||
		response.Header.Get("Content-Encoding") != "" {
		return nil, errCallbackEligibilityUnacknowledged
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil || ctx.Err() != nil || len(data) > limit || !wirejson.Decode(data, output) {
		return nil, errCallbackEligibilityUnacknowledged
	}
	canonical, err := json.Marshal(output)
	if err != nil || !bytes.Equal(data, append(canonical, '\n')) {
		return nil, errCallbackEligibilityUnacknowledged
	}
	return body, nil
}
