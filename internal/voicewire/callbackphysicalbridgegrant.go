package voicewire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const (
	CallbackPhysicalBridgeGrantName = "callback-physical-bridge-grant.projectpoutine-v2.internal"
	CallbackPhysicalBridgeGrantPath = "/internal/voice/v1/callback-recipient/physical-bridge-grant"
)

var errPhysicalBridgeGrantUnacknowledged = errors.New("physical callback bridge grant did not receive an exact acknowledgment")

type CallbackPhysicalBridgeGrantRequest struct {
	Tenant         string `json:"tenant"`
	Attempt        string `json:"attempt"`
	Runtime        string `json:"runtime"`
	Request        string `json:"request"`
	ProofDigest    string `json:"proofDigest"`
	AnchorDigest   string `json:"anchorDigest"`
	V4GrantDigest  string `json:"v4GrantDigest"`
	EnvelopeDigest string `json:"envelopeDigest"`
}

func (input CallbackPhysicalBridgeGrantRequest) Valid() bool {
	for _, digest := range []string{input.ProofDigest, input.AnchorDigest, input.V4GrantDigest, input.EnvelopeDigest} {
		if _, ok := callbackCustodyDigest(digest); !ok {
			return false
		}
	}
	return IsUUID(input.Tenant) && IsUUID(input.Attempt) && IsUUID(input.Runtime) && IsUUID(input.Request)
}

func NewCallbackPhysicalBridgeGrantRequest(request string, envelope CallbackPhysicalParkProofEnvelope) (CallbackPhysicalBridgeGrantRequest, bool) {
	if !envelope.Valid() || !IsUUID(request) {
		return CallbackPhysicalBridgeGrantRequest{}, false
	}
	canonical, err := json.Marshal(envelope)
	if err != nil {
		return CallbackPhysicalBridgeGrantRequest{}, false
	}
	anchor := envelope.Proof.StationPark
	digest := sha256.Sum256(canonical)
	return CallbackPhysicalBridgeGrantRequest{Tenant: anchor.Tenant, Attempt: anchor.Attempt, Runtime: anchor.Runtime, Request: request,
		ProofDigest: envelope.ProofDigest, AnchorDigest: envelope.AnchorDigest, V4GrantDigest: envelope.V4GrantDigest,
		EnvelopeDigest: hex.EncodeToString(digest[:])}, true
}

type CallbackPhysicalBridgeGrantResponse struct {
	Outcome          string     `json:"outcome"`
	GrantID          string     `json:"grantId,omitempty"`
	Tenant           string     `json:"tenant,omitempty"`
	Attempt          string     `json:"attempt,omitempty"`
	Runtime          string     `json:"runtime,omitempty"`
	Request          string     `json:"request,omitempty"`
	SwitchCore       string     `json:"switchCore,omitempty"`
	AdapterBoot      string     `json:"adapterBoot,omitempty"`
	Station          string     `json:"station,omitempty"`
	Recipient        string     `json:"recipient,omitempty"`
	ProofDigest      string     `json:"proofDigest,omitempty"`
	AnchorDigest     string     `json:"anchorDigest,omitempty"`
	V4GrantDigest    string     `json:"v4GrantDigest,omitempty"`
	EnvelopeDigest   string     `json:"envelopeDigest,omitempty"`
	OriginalDeadline *time.Time `json:"originalDeadline,omitempty"`
	ExecuteUntil     *time.Time `json:"executeUntil,omitempty"`
}

func (output CallbackPhysicalBridgeGrantResponse) Matches(input CallbackPhysicalBridgeGrantRequest) bool {
	return input.Valid() && output.Outcome == "stored" && IsUUID(output.GrantID) && output.Tenant == input.Tenant &&
		output.Attempt == input.Attempt && output.Runtime == input.Runtime && output.Request == input.Request &&
		output.ProofDigest == input.ProofDigest && output.AnchorDigest == input.AnchorDigest &&
		output.V4GrantDigest == input.V4GrantDigest && output.EnvelopeDigest == input.EnvelopeDigest &&
		IsUUID(output.SwitchCore) && IsUUID(output.AdapterBoot) && IsUUID(output.Station) && IsUUID(output.Recipient) &&
		output.Station != output.Recipient && output.Station != input.Attempt && output.Recipient != input.Attempt &&
		output.OriginalDeadline != nil && output.ExecuteUntil != nil && validPrivateCallbackStationClock(*output.OriginalDeadline) &&
		validPrivateCallbackStationClock(*output.ExecuteUntil) && !output.ExecuteUntil.After(*output.OriginalDeadline)
}

func RequestCallbackPhysicalBridgeGrant(ctx context.Context, client *http.Client, input CallbackPhysicalBridgeGrantRequest) (CallbackPhysicalBridgeGrantResponse, error) {
	var response CallbackPhysicalBridgeGrantResponse
	if !input.Valid() {
		return response, errPhysicalBridgeGrantUnacknowledged
	}
	_, err := postCallbackPrivateJSON(ctx, client, CallbackPhysicalBridgeGrantName, CallbackPhysicalBridgeGrantPath, input, &response, 1536)
	if err != nil || (response != (CallbackPhysicalBridgeGrantResponse{Outcome: "replayed"}) &&
		(!response.Matches(input) || !time.Now().Before(*response.ExecuteUntil))) {
		return CallbackPhysicalBridgeGrantResponse{}, errPhysicalBridgeGrantUnacknowledged
	}
	return response, nil
}
