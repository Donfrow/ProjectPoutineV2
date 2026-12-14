package voicewire

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const (
	CallbackPhysicalEndDispatchPath   = "/internal/voice/v1/callback-recipient/physical-end/next"
	CallbackPhysicalEndPhaseClassic   = "classic"
	CallbackPhysicalEndPhaseConnected = "connected"
)

var errPhysicalEndDispatchUnacknowledged = errors.New("physical callback End lookup did not receive an exact acknowledgment")

type CallbackPhysicalEndDispatchRequest struct {
	Tenant  string `json:"tenant"`
	Runtime string `json:"runtime"`
	After   string `json:"after,omitempty"`
}

func (input CallbackPhysicalEndDispatchRequest) Valid() bool {
	return validCallbackPhysicalEndIDs(input.Tenant, input.Runtime) &&
		(input.After == "" || validCallbackPhysicalEndIDs(input.After))
}

// CallbackPhysicalEndDispatchWork identifies a pending claim. The lookup
// carries none of the fields needed to sign a native End command.
type CallbackPhysicalEndDispatchWork struct {
	Tenant   string    `json:"tenant"`
	Runtime  string    `json:"runtime"`
	Attempt  string    `json:"attempt"`
	Request  string    `json:"request"`
	Phase    string    `json:"phase"`
	Deadline time.Time `json:"deadline"`
}

func (work CallbackPhysicalEndDispatchWork) ClaimRequest() CallbackPhysicalEndClaimRequest {
	return CallbackPhysicalEndClaimRequest{Tenant: work.Tenant, Runtime: work.Runtime, Attempt: work.Attempt, Request: work.Request}
}

func (work CallbackPhysicalEndDispatchWork) Matches(input CallbackPhysicalEndDispatchRequest) bool {
	return input.Valid() && work.ClaimRequest().Valid() && work.Tenant == input.Tenant && work.Runtime == input.Runtime &&
		work.Attempt > input.After && validPrivateCallbackStationClock(work.Deadline) &&
		(work.Phase == CallbackPhysicalEndPhaseClassic || work.Phase == CallbackPhysicalEndPhaseConnected)
}

type CallbackPhysicalEndDispatchResponse struct {
	Work *CallbackPhysicalEndDispatchWork `json:"work,omitempty"`
}

func RequestCallbackPhysicalEndDispatch(ctx context.Context, client *http.Client, input CallbackPhysicalEndDispatchRequest) (CallbackPhysicalEndDispatchResponse, error) {
	var response CallbackPhysicalEndDispatchResponse
	if !input.Valid() {
		return response, errPhysicalEndDispatchUnacknowledged
	}
	_, err := postCallbackPrivateJSON(ctx, client, CallbackPhysicalEndWorkerName, CallbackPhysicalEndDispatchPath, input, &response, 512)
	if err != nil || (response.Work != nil && !response.Work.Matches(input)) {
		return CallbackPhysicalEndDispatchResponse{}, errPhysicalEndDispatchUnacknowledged
	}
	return response, nil
}
