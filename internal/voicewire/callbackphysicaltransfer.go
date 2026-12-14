package voicewire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"
)

const (
	CallbackPhysicalCustodyTransferName = "callback-physical-recipient-transfer.projectpoutine-v2.internal"
	CallbackPhysicalCustodyTransferPath = "/internal/voice/v1/callback-recipient/physical-transfer"
)

type CallbackPhysicalTransferScope struct {
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Runtime        string    `json:"runtime"`
	Request        string    `json:"request"`
	Recipient      string    `json:"recipient"`
	ReadinessNonce string    `json:"readinessNonce"`
	PlanDigest     string    `json:"planDigest"`
	Challenge      string    `json:"challenge"`
	Deadline       time.Time `json:"deadline"`
}

func (scope CallbackPhysicalTransferScope) Valid() bool {
	_, digested := callbackCustodyDigest(scope.PlanDigest)
	return IsUUID(scope.Tenant) && IsUUID(scope.Attempt) && IsUUID(scope.Runtime) && IsUUID(scope.Request) &&
		IsUUID(scope.Recipient) && scope.Recipient != scope.Attempt && IsUUID(scope.ReadinessNonce) &&
		IsUUID(scope.Challenge) && digested && validPrivateCallbackStationClock(scope.Deadline)
}

type CallbackPhysicalTransferReadiness struct {
	ReadinessNonce string `json:"readinessNonce"`
	ReadinessProof string `json:"readinessProof"`
}

func (ready CallbackPhysicalTransferReadiness) Valid() bool {
	_, valid := callbackCustodyDigest(ready.ReadinessProof)
	return IsUUID(ready.ReadinessNonce) && valid
}

type CallbackPhysicalTransferRequest struct {
	Tenant         string `json:"tenant"`
	Attempt        string `json:"attempt"`
	Runtime        string `json:"runtime"`
	Request        string `json:"request"`
	EligibilityID  string `json:"eligibilityId"`
	CustodyDigest  string `json:"custodyDigest"`
	ReadinessNonce string `json:"readinessNonce"`
	ReadinessProof string `json:"readinessProof"`
}

func (input CallbackPhysicalTransferRequest) Proofs() (digest, proof [sha256.Size]byte, valid bool) {
	if !IsUUID(input.Tenant) || !IsUUID(input.Attempt) || !IsUUID(input.Runtime) || !IsUUID(input.Request) ||
		!IsUUID(input.EligibilityID) || !IsUUID(input.ReadinessNonce) {
		return digest, proof, false
	}
	digest, exactDigest := callbackCustodyDigest(input.CustodyDigest)
	proof, exactProof := callbackCustodyDigest(input.ReadinessProof)
	return digest, proof, exactDigest && exactProof
}

type CallbackPhysicalTransferResponse struct {
	Outcome          string     `json:"outcome"`
	Tenant           string     `json:"tenant,omitempty"`
	Attempt          string     `json:"attempt,omitempty"`
	Runtime          string     `json:"runtime,omitempty"`
	Request          string     `json:"request,omitempty"`
	EligibilityID    string     `json:"eligibilityId,omitempty"`
	SwitchCore       string     `json:"switchCore,omitempty"`
	AdapterBoot      string     `json:"adapterBoot,omitempty"`
	Station          string     `json:"station,omitempty"`
	Recipient        string     `json:"recipient,omitempty"`
	CustodyDigest    string     `json:"custodyDigest,omitempty"`
	ReadinessNonce   string     `json:"readinessNonce,omitempty"`
	ReadinessDigest  string     `json:"readinessDigest,omitempty"`
	OriginalDeadline *time.Time `json:"originalDeadline,omitempty"`
	ExecuteUntil     *time.Time `json:"executeUntil,omitempty"`
}

func (output CallbackPhysicalTransferResponse) Matches(input CallbackPhysicalTransferRequest) bool {
	_, proof, valid := input.Proofs()
	proofDigest := sha256.Sum256(proof[:])
	return valid && output.Outcome == "stored" && output.Tenant == input.Tenant && output.Attempt == input.Attempt &&
		output.Runtime == input.Runtime && output.Request == input.Request && output.EligibilityID == input.EligibilityID &&
		output.CustodyDigest == input.CustodyDigest && output.ReadinessNonce == input.ReadinessNonce &&
		output.ReadinessDigest == hex.EncodeToString(proofDigest[:]) && IsUUID(output.SwitchCore) && IsUUID(output.AdapterBoot) &&
		IsUUID(output.Station) && IsUUID(output.Recipient) && output.Station != output.Recipient &&
		output.Station != input.Attempt && output.Recipient != input.Attempt && output.OriginalDeadline != nil && output.ExecuteUntil != nil &&
		validPrivateCallbackStationClock(*output.OriginalDeadline) && validPrivateCallbackStationClock(*output.ExecuteUntil) &&
		!output.ExecuteUntil.After(*output.OriginalDeadline)
}

func RequestPhysicalCallbackCustodyTransfer(ctx context.Context, client *http.Client, input CallbackPhysicalTransferRequest) (CallbackPhysicalTransferResponse, error) {
	var response CallbackPhysicalTransferResponse
	if _, _, valid := input.Proofs(); !valid {
		return response, errCallbackEligibilityUnacknowledged
	}
	_, err := postCallbackPrivateJSON(ctx, client, CallbackPhysicalCustodyTransferName, CallbackPhysicalCustodyTransferPath, input, &response, 1024)
	if err != nil || (response != (CallbackPhysicalTransferResponse{Outcome: "replayed"}) &&
		(!response.Matches(input) || !time.Now().Before(*response.ExecuteUntil))) {
		return CallbackPhysicalTransferResponse{}, errCallbackEligibilityUnacknowledged
	}
	return response, nil
}
