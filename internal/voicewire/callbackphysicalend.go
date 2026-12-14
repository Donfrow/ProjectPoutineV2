package voicewire

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const (
	CallbackPhysicalEndWorkerName = "callback-physical-end-executor.projectpoutine-v2.internal"
	CallbackPhysicalEndClaimPath  = "/internal/voice/v1/callback-recipient/physical-end/claim"
)

var errPhysicalEndClaimUnacknowledged = errors.New("physical callback End did not receive an exact acknowledgment")

type CallbackPhysicalEndClaimRequest struct {
	Tenant  string `json:"tenant"`
	Attempt string `json:"attempt"`
	Runtime string `json:"runtime"`
	Request string `json:"request"`
}

func (input CallbackPhysicalEndClaimRequest) Valid() bool {
	return validCallbackPhysicalEndIDs(input.Tenant, input.Attempt, input.Runtime, input.Request)
}

type CallbackPhysicalEndScope struct {
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Runtime        string    `json:"runtime"`
	Request        string    `json:"request"`
	BridgeGrantID  string    `json:"bridgeGrantId"`
	SwitchCore     string    `json:"switchCore"`
	AdapterBoot    string    `json:"adapterBoot"`
	Station        string    `json:"station"`
	Recipient      string    `json:"recipient"`
	TokenDigest    string    `json:"tokenDigest"`
	BridgeSequence int64     `json:"bridgeSequence"`
	BridgeCommitAt time.Time `json:"bridgeCommitAt"`
	RequestedAt    time.Time `json:"requestedAt"`
	Deadline       time.Time `json:"deadline"`
}

func (scope CallbackPhysicalEndScope) ClaimRequest() CallbackPhysicalEndClaimRequest {
	return CallbackPhysicalEndClaimRequest{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Request: scope.Request}
}

func (scope CallbackPhysicalEndScope) Valid() bool {
	_, digest := callbackCustodyDigest(scope.TokenDigest)
	return digest && scope.ClaimRequest().Valid() &&
		validCallbackPhysicalEndIDs(scope.BridgeGrantID, scope.SwitchCore, scope.AdapterBoot, scope.Station, scope.Recipient) &&
		scope.Station != scope.Recipient && scope.Station != scope.Attempt && scope.Recipient != scope.Attempt &&
		scope.BridgeSequence > 0 && validPrivateCallbackStationClock(scope.BridgeCommitAt) &&
		validPrivateCallbackStationClock(scope.RequestedAt) && validPrivateCallbackStationClock(scope.Deadline) &&
		!scope.RequestedAt.Before(scope.BridgeCommitAt) && scope.Deadline.After(scope.RequestedAt) &&
		scope.Deadline.Sub(scope.RequestedAt) <= 15*time.Second
}

type CallbackPhysicalEndClaimResponse struct {
	Outcome        string     `json:"outcome"`
	Tenant         string     `json:"tenant,omitempty"`
	Attempt        string     `json:"attempt,omitempty"`
	Runtime        string     `json:"runtime,omitempty"`
	Request        string     `json:"request,omitempty"`
	BridgeGrantID  string     `json:"bridgeGrantId,omitempty"`
	SwitchCore     string     `json:"switchCore,omitempty"`
	AdapterBoot    string     `json:"adapterBoot,omitempty"`
	Station        string     `json:"station,omitempty"`
	Recipient      string     `json:"recipient,omitempty"`
	TokenDigest    string     `json:"tokenDigest,omitempty"`
	BridgeSequence int64      `json:"bridgeSequence,omitempty"`
	BridgeCommitAt *time.Time `json:"bridgeCommitAt,omitempty"`
	RequestedAt    *time.Time `json:"requestedAt,omitempty"`
	Deadline       *time.Time `json:"deadline,omitempty"`
}

func (response CallbackPhysicalEndClaimResponse) Scope() (CallbackPhysicalEndScope, bool) {
	if response.Outcome != "stored" || response.BridgeCommitAt == nil || response.RequestedAt == nil || response.Deadline == nil {
		return CallbackPhysicalEndScope{}, false
	}
	scope := CallbackPhysicalEndScope{Tenant: response.Tenant, Attempt: response.Attempt, Runtime: response.Runtime, Request: response.Request,
		BridgeGrantID: response.BridgeGrantID, SwitchCore: response.SwitchCore, AdapterBoot: response.AdapterBoot, Station: response.Station,
		Recipient: response.Recipient, TokenDigest: response.TokenDigest, BridgeSequence: response.BridgeSequence,
		BridgeCommitAt: *response.BridgeCommitAt, RequestedAt: *response.RequestedAt, Deadline: *response.Deadline}
	return scope, scope.Valid()
}

func (response CallbackPhysicalEndClaimResponse) Matches(input CallbackPhysicalEndClaimRequest) bool {
	scope, valid := response.Scope()
	return valid && scope.ClaimRequest() == input
}

func RequestCallbackPhysicalEndClaim(ctx context.Context, client *http.Client, input CallbackPhysicalEndClaimRequest) (CallbackPhysicalEndClaimResponse, error) {
	if !input.Valid() {
		return CallbackPhysicalEndClaimResponse{}, errPhysicalEndClaimUnacknowledged
	}
	var response CallbackPhysicalEndClaimResponse
	_, err := postCallbackPrivateJSON(ctx, client, CallbackPhysicalEndWorkerName, CallbackPhysicalEndClaimPath, input, &response, 1536)
	if err == nil && response == (CallbackPhysicalEndClaimResponse{Outcome: "replayed"}) {
		return response, nil
	}
	now := time.Now()
	if err != nil || !response.Matches(input) || now.Before(*response.RequestedAt) || !now.Before(*response.Deadline) {
		return CallbackPhysicalEndClaimResponse{}, errPhysicalEndClaimUnacknowledged
	}
	return response, nil
}

func validCallbackPhysicalEndIDs(values ...string) bool {
	const zeroUUID = "00000000-0000-0000-0000-000000000000"
	for _, value := range values {
		if !IsUUID(value) || value == zeroUUID {
			return false
		}
	}
	return true
}
