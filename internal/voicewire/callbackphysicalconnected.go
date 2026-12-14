package voicewire

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const (
	CallbackPhysicalConnectedBrokerName    = "callback-physical-connected-broker.projectpoutine-v2.internal"
	CallbackPhysicalConnectedClaimPath     = "/internal/voice/v1/callback-recipient/physical-connected/claim"
	CallbackPhysicalConnectedConfirmPath   = "/internal/voice/v1/callback-recipient/physical-connected/confirm"
	callbackPhysicalConnectedConfirmDomain = "callback-physical-connected-confirm-v1\n"
)

var errPhysicalConnectedUnacknowledged = errors.New("physical callback connected media did not receive an exact durable acknowledgment")

type CallbackPhysicalConnectedClaimRequest struct {
	Tenant  string `json:"tenant"`
	Attempt string `json:"attempt"`
	Runtime string `json:"runtime"`
	Request string `json:"request"`
}

func (request CallbackPhysicalConnectedClaimRequest) Valid() bool {
	return validCallbackPhysicalEndIDs(request.Tenant, request.Attempt, request.Runtime, request.Request)
}

type CallbackPhysicalConnectedClaimResponse struct {
	Outcome          string     `json:"outcome"`
	Tenant           string     `json:"tenant,omitempty"`
	Attempt          string     `json:"attempt,omitempty"`
	Runtime          string     `json:"runtime,omitempty"`
	Request          string     `json:"request,omitempty"`
	SwitchCore       string     `json:"switchCore,omitempty"`
	AdapterBoot      string     `json:"adapterBoot,omitempty"`
	CapabilityDigest string     `json:"capabilityDigest,omitempty"`
	Station          string     `json:"station,omitempty"`
	Recipient        string     `json:"recipient,omitempty"`
	BridgeGrant      string     `json:"bridgeGrant,omitempty"`
	BridgeCommit     *time.Time `json:"bridgeCommit,omitempty"`
	LeaseID          string     `json:"leaseId,omitempty"`
	ScopeDigest      string     `json:"scopeDigest,omitempty"`
	SetupUntil       *time.Time `json:"setupUntil,omitempty"`
	ConnectedUntil   *time.Time `json:"connectedUntil,omitempty"`
}

func (response CallbackPhysicalConnectedClaimResponse) ValidFor(request CallbackPhysicalConnectedClaimRequest) bool {
	if !request.Valid() {
		return false
	}
	if response == (CallbackPhysicalConnectedClaimResponse{Outcome: "replayed"}) {
		return true
	}
	_, capability := callbackCustodyDigest(response.CapabilityDigest)
	_, scope := callbackCustodyDigest(response.ScopeDigest)
	return response.Outcome == "stored" && capability && scope &&
		response.Tenant == request.Tenant && response.Attempt == request.Attempt && response.Runtime == request.Runtime && response.Request == request.Request &&
		validCallbackPhysicalEndIDs(response.SwitchCore, response.AdapterBoot, response.Station, response.Recipient, response.BridgeGrant, response.LeaseID) &&
		response.Station != response.Recipient && response.Station != response.Attempt && response.Recipient != response.Attempt &&
		response.BridgeCommit != nil && validPrivateCallbackStationClock(*response.BridgeCommit) &&
		response.SetupUntil != nil && validPrivateCallbackStationClock(*response.SetupUntil) &&
		response.ConnectedUntil != nil && validPrivateCallbackStationClock(*response.ConnectedUntil) &&
		response.BridgeCommit.Before(*response.SetupUntil) && response.SetupUntil.Before(*response.ConnectedUntil)
}

type CallbackPhysicalConnectedConfirmation struct {
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Runtime        string    `json:"runtime"`
	Request        string    `json:"request"`
	LeaseID        string    `json:"leaseId"`
	ScopeDigest    string    `json:"scopeDigest"`
	AcknowledgedAt time.Time `json:"acknowledgedAt"`
	Signature      string    `json:"signature"`
}

func (confirmation CallbackPhysicalConnectedConfirmation) signatureBody() ([]byte, error) {
	if !validCallbackPhysicalEndIDs(confirmation.Tenant, confirmation.Attempt, confirmation.Runtime, confirmation.Request, confirmation.LeaseID) ||
		!validPrivateCallbackStationClock(confirmation.AcknowledgedAt) {
		return nil, errPhysicalConnectedUnacknowledged
	}
	if _, ok := callbackCustodyDigest(confirmation.ScopeDigest); !ok {
		return nil, errPhysicalConnectedUnacknowledged
	}
	// The signature uses the exact wire fields before signature, in wire order.
	value := struct {
		Tenant         string    `json:"tenant"`
		Attempt        string    `json:"attempt"`
		Runtime        string    `json:"runtime"`
		Request        string    `json:"request"`
		LeaseID        string    `json:"leaseId"`
		ScopeDigest    string    `json:"scopeDigest"`
		AcknowledgedAt time.Time `json:"acknowledgedAt"`
	}{confirmation.Tenant, confirmation.Attempt, confirmation.Runtime, confirmation.Request,
		confirmation.LeaseID, confirmation.ScopeDigest, confirmation.AcknowledgedAt}
	body, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return append([]byte(callbackPhysicalConnectedConfirmDomain), body...), nil
}

func (confirmation CallbackPhysicalConnectedConfirmation) Valid() bool {
	if _, err := confirmation.signatureBody(); err != nil {
		return false
	}
	signature, err := hex.DecodeString(confirmation.Signature)
	return err == nil && len(signature) == ed25519.SignatureSize && hex.EncodeToString(signature) == confirmation.Signature
}

func (confirmation *CallbackPhysicalConnectedConfirmation) Sign(private ed25519.PrivateKey) error {
	body, err := confirmation.signatureBody()
	if err != nil || len(private) != ed25519.PrivateKeySize || confirmation.Signature != "" {
		return errPhysicalConnectedUnacknowledged
	}
	confirmation.Signature = hex.EncodeToString(ed25519.Sign(private, body))
	return nil
}

func (confirmation CallbackPhysicalConnectedConfirmation) Verify(public ed25519.PublicKey) bool {
	if !confirmation.Valid() || len(public) != ed25519.PublicKeySize {
		return false
	}
	body, _ := confirmation.signatureBody()
	signature, _ := hex.DecodeString(confirmation.Signature)
	return ed25519.Verify(public, body, signature)
}

func (confirmation CallbackPhysicalConnectedConfirmation) Digest() string {
	if !confirmation.Valid() {
		return ""
	}
	body, _ := json.Marshal(confirmation)
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

type CallbackPhysicalConnectedConfirmationAck struct {
	Outcome    string    `json:"outcome"`
	Digest     string    `json:"digest"`
	RecordedAt time.Time `json:"recordedAt"`
}

func (ack CallbackPhysicalConnectedConfirmationAck) Matches(confirmation CallbackPhysicalConnectedConfirmation) bool {
	digest := confirmation.Digest()
	return (ack.Outcome == "stored" || ack.Outcome == "replayed") && digest != "" && ack.Digest == digest &&
		validPrivateCallbackStationClock(ack.RecordedAt) && !ack.RecordedAt.Before(confirmation.AcknowledgedAt)
}

func RequestCallbackPhysicalConnectedClaim(ctx context.Context, client *http.Client, input CallbackPhysicalConnectedClaimRequest) (CallbackPhysicalConnectedClaimResponse, error) {
	var response CallbackPhysicalConnectedClaimResponse
	if !input.Valid() {
		return response, errPhysicalConnectedUnacknowledged
	}
	_, err := postCallbackPrivateJSON(ctx, client, CallbackPhysicalConnectedBrokerName, CallbackPhysicalConnectedClaimPath, input, &response, 2048)
	if err != nil || !response.ValidFor(input) {
		return CallbackPhysicalConnectedClaimResponse{}, errPhysicalConnectedUnacknowledged
	}
	if response.Outcome == "stored" {
		now := time.Now()
		if now.Before(*response.BridgeCommit) || !now.Before(*response.SetupUntil) {
			return CallbackPhysicalConnectedClaimResponse{}, errPhysicalConnectedUnacknowledged
		}
	}
	return response, nil
}

func SubmitCallbackPhysicalConnectedConfirmation(ctx context.Context, client *http.Client, input CallbackPhysicalConnectedConfirmation) (CallbackPhysicalConnectedConfirmationAck, error) {
	var ack CallbackPhysicalConnectedConfirmationAck
	if !input.Valid() {
		return ack, errPhysicalConnectedUnacknowledged
	}
	_, err := postCallbackPrivateJSON(ctx, client, CallbackPhysicalConnectedBrokerName, CallbackPhysicalConnectedConfirmPath, input, &ack, 1024)
	if err != nil || !ack.Matches(input) {
		return CallbackPhysicalConnectedConfirmationAck{}, errPhysicalConnectedUnacknowledged
	}
	return ack, nil
}
