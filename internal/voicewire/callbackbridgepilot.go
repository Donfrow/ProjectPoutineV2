package voicewire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"time"
)

const (
	CallbackBridgePilotProofName = "callback-bridge-pilot-proof.projectpoutine-v2.internal"
	CallbackBridgePilotGrantName = "callback-bridge-pilot-grant.projectpoutine-v2.internal"
	CallbackBridgePilotProofPath = "/internal/voice/v1/callback-bridge-pilot/proof"
	CallbackBridgePilotGrantPath = "/internal/voice/v1/callback-bridge-pilot/grant"
)

var callbackBridgePilotBranch = regexp.MustCompile(`^z9hG4bK[A-Za-z0-9._-]{1,121}$`)
var errCallbackBridgePilotUnacknowledged = errors.New("callback bridge pilot did not receive an exact durable acknowledgment")

type CallbackBridgePilotProof struct {
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Runtime        string    `json:"runtime"`
	SwitchCore     string    `json:"switchCore"`
	AdapterBoot    string    `json:"adapterBoot"`
	Station        string    `json:"station"`
	Recipient      string    `json:"recipient"`
	CustodyDigest  string    `json:"custodyDigest"`
	Request        string    `json:"request"`
	Branch         string    `json:"branch"`
	CSeq           int32     `json:"cseq"`
	WireDigest     string    `json:"wireDigest"`
	ReceivedAt     time.Time `json:"receivedAt"`
	AdmittedAt     time.Time `json:"admittedAt"`
	AnswerSequence int64     `json:"answerSequence"`
	AnswerRawAt    time.Time `json:"answerRawAt"`
	ParkSequence   int64     `json:"parkSequence"`
	ParkRawAt      time.Time `json:"parkRawAt"`
	ObservedAt     time.Time `json:"observedAt"`
}

func (proof CallbackBridgePilotProof) Valid() bool {
	_, custody := callbackCustodyDigest(proof.CustodyDigest)
	_, wire := callbackCustodyDigest(proof.WireDigest)
	return IsUUID(proof.Tenant) && IsUUID(proof.Attempt) && IsUUID(proof.Runtime) && IsUUID(proof.Request) &&
		IsUUID(proof.SwitchCore) && IsUUID(proof.AdapterBoot) && IsUUID(proof.Station) && IsUUID(proof.Recipient) &&
		proof.Station != proof.Recipient && proof.Station != proof.Attempt && proof.Recipient != proof.Attempt &&
		custody && wire && callbackBridgePilotBranch.MatchString(proof.Branch) && proof.CSeq > 0 &&
		proof.AnswerSequence > 0 && proof.ParkSequence > proof.AnswerSequence &&
		validPrivateCallbackStationClock(proof.ReceivedAt) && validPrivateCallbackStationClock(proof.AdmittedAt) &&
		validPrivateCallbackStationClock(proof.AnswerRawAt) && validPrivateCallbackStationClock(proof.ParkRawAt) &&
		validPrivateCallbackStationClock(proof.ObservedAt) && !proof.AdmittedAt.Before(proof.ReceivedAt) &&
		!proof.ParkRawAt.Before(proof.AnswerRawAt) && !proof.ObservedAt.Before(proof.AdmittedAt) && !proof.ObservedAt.Before(proof.ParkRawAt)
}

type CallbackBridgePilotProofResponse struct {
	Outcome    string     `json:"outcome"`
	Digest     string     `json:"digest"`
	RecordedAt *time.Time `json:"recordedAt"`
}

type CallbackBridgePilotGrantRequest struct {
	Tenant      string `json:"tenant"`
	Attempt     string `json:"attempt"`
	Runtime     string `json:"runtime"`
	Request     string `json:"request"`
	ProofDigest string `json:"proofDigest"`
}

func (input CallbackBridgePilotGrantRequest) Digest() ([sha256.Size]byte, bool) {
	digest, valid := callbackCustodyDigest(input.ProofDigest)
	return digest, valid && IsUUID(input.Tenant) && IsUUID(input.Attempt) && IsUUID(input.Runtime) && IsUUID(input.Request)
}

type CallbackBridgePilotGrantResponse struct {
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
	OriginalDeadline *time.Time `json:"originalDeadline,omitempty"`
	ExecuteUntil     *time.Time `json:"executeUntil,omitempty"`
}

func (output CallbackBridgePilotGrantResponse) Matches(input CallbackBridgePilotGrantRequest) bool {
	_, valid := input.Digest()
	return valid && output.Outcome == "stored" && IsUUID(output.GrantID) && output.Tenant == input.Tenant &&
		output.Attempt == input.Attempt && output.Runtime == input.Runtime && output.Request == input.Request &&
		output.ProofDigest == input.ProofDigest && IsUUID(output.SwitchCore) && IsUUID(output.AdapterBoot) &&
		IsUUID(output.Station) && IsUUID(output.Recipient) && output.Station != output.Recipient &&
		output.Station != input.Attempt && output.Recipient != input.Attempt && output.OriginalDeadline != nil && output.ExecuteUntil != nil &&
		validPrivateCallbackStationClock(*output.OriginalDeadline) && validPrivateCallbackStationClock(*output.ExecuteUntil) &&
		!output.ExecuteUntil.After(*output.OriginalDeadline)
}

func SubmitCallbackBridgePilotProof(ctx context.Context, client *http.Client, proof CallbackBridgePilotProof) (CallbackBridgePilotProofResponse, error) {
	var response CallbackBridgePilotProofResponse
	if !proof.Valid() {
		return response, errCallbackBridgePilotUnacknowledged
	}
	body, err := postCallbackEligibility(ctx, client, CallbackBridgePilotProofName, CallbackBridgePilotProofPath, proof, &response)
	digest := sha256.Sum256(body)
	if err != nil || (response.Outcome != "stored" && response.Outcome != "replayed") ||
		response.Digest != hex.EncodeToString(digest[:]) || response.RecordedAt == nil ||
		!validPrivateCallbackStationClock(*response.RecordedAt) || response.RecordedAt.Before(proof.ObservedAt) {
		return CallbackBridgePilotProofResponse{}, errCallbackBridgePilotUnacknowledged
	}
	return response, nil
}

func RequestCallbackBridgePilotGrant(ctx context.Context, client *http.Client, input CallbackBridgePilotGrantRequest) (CallbackBridgePilotGrantResponse, error) {
	var response CallbackBridgePilotGrantResponse
	if _, valid := input.Digest(); !valid {
		return response, errCallbackBridgePilotUnacknowledged
	}
	_, err := postCallbackPrivateJSON(ctx, client, CallbackBridgePilotGrantName, CallbackBridgePilotGrantPath, input, &response, 1024)
	if err != nil || (response != (CallbackBridgePilotGrantResponse{Outcome: "replayed"}) &&
		(!response.Matches(input) || !time.Now().Before(*response.ExecuteUntil))) {
		return CallbackBridgePilotGrantResponse{}, errCallbackBridgePilotUnacknowledged
	}
	return response, nil
}
