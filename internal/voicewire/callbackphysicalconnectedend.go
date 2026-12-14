package voicewire

import (
	"context"
	"net/http"
	"time"
)

const CallbackPhysicalConnectedEndClaimPath = "/internal/voice/v2/callback-recipient/physical-end/claim"

type CallbackPhysicalConnectedEndScope struct {
	Tenant               string    `json:"tenant"`
	Attempt              string    `json:"attempt"`
	Runtime              string    `json:"runtime"`
	Request              string    `json:"request"`
	BridgeGrantID        string    `json:"bridgeGrantId"`
	SwitchCore           string    `json:"switchCore"`
	AdapterBoot          string    `json:"adapterBoot"`
	Station              string    `json:"station"`
	Recipient            string    `json:"recipient"`
	TokenDigest          string    `json:"tokenDigest"`
	BridgeSequence       int64     `json:"bridgeSequence"`
	BridgeCommitAt       time.Time `json:"bridgeCommitAt"`
	RequestedAt          time.Time `json:"requestedAt"`
	Deadline             time.Time `json:"deadline"`
	ConnectedLeaseID     string    `json:"connectedLeaseId"`
	ConnectedScopeDigest string    `json:"connectedScopeDigest"`
	SetupUntil           time.Time `json:"setupUntil"`
	ConnectedUntil       time.Time `json:"connectedUntil"`
}

func (scope CallbackPhysicalConnectedEndScope) EndScope() CallbackPhysicalEndScope {
	return CallbackPhysicalEndScope{
		Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Request: scope.Request,
		BridgeGrantID: scope.BridgeGrantID, SwitchCore: scope.SwitchCore, AdapterBoot: scope.AdapterBoot,
		Station: scope.Station, Recipient: scope.Recipient, TokenDigest: scope.TokenDigest, BridgeSequence: scope.BridgeSequence,
		BridgeCommitAt: scope.BridgeCommitAt, RequestedAt: scope.RequestedAt, Deadline: scope.Deadline,
	}
}

func (scope CallbackPhysicalConnectedEndScope) ClaimRequest() CallbackPhysicalEndClaimRequest {
	return scope.EndScope().ClaimRequest()
}

func (scope CallbackPhysicalConnectedEndScope) Valid() bool {
	_, digest := callbackCustodyDigest(scope.ConnectedScopeDigest)
	return scope.EndScope().Valid() && digest && validCallbackPhysicalEndIDs(scope.ConnectedLeaseID) &&
		validPrivateCallbackStationClock(scope.SetupUntil) && validPrivateCallbackStationClock(scope.ConnectedUntil) &&
		scope.BridgeCommitAt.Before(scope.SetupUntil) && !scope.RequestedAt.Before(scope.SetupUntil) &&
		!scope.Deadline.After(scope.ConnectedUntil)
}

type CallbackPhysicalConnectedEndClaimResponse struct {
	Outcome              string     `json:"outcome"`
	Tenant               string     `json:"tenant,omitempty"`
	Attempt              string     `json:"attempt,omitempty"`
	Runtime              string     `json:"runtime,omitempty"`
	Request              string     `json:"request,omitempty"`
	BridgeGrantID        string     `json:"bridgeGrantId,omitempty"`
	SwitchCore           string     `json:"switchCore,omitempty"`
	AdapterBoot          string     `json:"adapterBoot,omitempty"`
	Station              string     `json:"station,omitempty"`
	Recipient            string     `json:"recipient,omitempty"`
	TokenDigest          string     `json:"tokenDigest,omitempty"`
	BridgeSequence       int64      `json:"bridgeSequence,omitempty"`
	BridgeCommitAt       *time.Time `json:"bridgeCommitAt,omitempty"`
	RequestedAt          *time.Time `json:"requestedAt,omitempty"`
	Deadline             *time.Time `json:"deadline,omitempty"`
	ConnectedLeaseID     string     `json:"connectedLeaseId,omitempty"`
	ConnectedScopeDigest string     `json:"connectedScopeDigest,omitempty"`
	SetupUntil           *time.Time `json:"setupUntil,omitempty"`
	ConnectedUntil       *time.Time `json:"connectedUntil,omitempty"`
}

func (response CallbackPhysicalConnectedEndClaimResponse) Scope() (CallbackPhysicalConnectedEndScope, bool) {
	if response.Outcome != "stored" || response.BridgeCommitAt == nil || response.RequestedAt == nil ||
		response.Deadline == nil || response.SetupUntil == nil || response.ConnectedUntil == nil {
		return CallbackPhysicalConnectedEndScope{}, false
	}
	scope := CallbackPhysicalConnectedEndScope{
		Tenant: response.Tenant, Attempt: response.Attempt, Runtime: response.Runtime, Request: response.Request,
		BridgeGrantID: response.BridgeGrantID, SwitchCore: response.SwitchCore, AdapterBoot: response.AdapterBoot,
		Station: response.Station, Recipient: response.Recipient, TokenDigest: response.TokenDigest,
		BridgeSequence: response.BridgeSequence, BridgeCommitAt: *response.BridgeCommitAt,
		RequestedAt: *response.RequestedAt, Deadline: *response.Deadline,
		ConnectedLeaseID: response.ConnectedLeaseID, ConnectedScopeDigest: response.ConnectedScopeDigest,
		SetupUntil: *response.SetupUntil, ConnectedUntil: *response.ConnectedUntil,
	}
	return scope, scope.Valid()
}

func (response CallbackPhysicalConnectedEndClaimResponse) Matches(input CallbackPhysicalEndClaimRequest) bool {
	scope, valid := response.Scope()
	return valid && scope.ClaimRequest() == input
}

func RequestCallbackPhysicalConnectedEndClaim(ctx context.Context, client *http.Client, input CallbackPhysicalEndClaimRequest) (CallbackPhysicalConnectedEndClaimResponse, error) {
	if !input.Valid() {
		return CallbackPhysicalConnectedEndClaimResponse{}, errPhysicalEndClaimUnacknowledged
	}
	var response CallbackPhysicalConnectedEndClaimResponse
	_, err := postCallbackPrivateJSON(ctx, client, CallbackPhysicalEndWorkerName, CallbackPhysicalConnectedEndClaimPath, input, &response, 2048)
	if err == nil && response == (CallbackPhysicalConnectedEndClaimResponse{Outcome: "replayed"}) {
		return response, nil
	}
	now := time.Now()
	if err != nil || !response.Matches(input) || now.Before(*response.RequestedAt) || !now.Before(*response.Deadline) {
		return CallbackPhysicalConnectedEndClaimResponse{}, errPhysicalEndClaimUnacknowledged
	}
	return response, nil
}
