package voicewire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// CallbackStationParkProofBundle carries the original canonical native observation
// and the matching first committed receipt to the private attempt controller.
type CallbackStationParkProofBundle struct {
	Checkpoint CallbackStationParkCheckpoint         `json:"checkpoint"`
	ParkAck    CallbackStationParkCheckpointResponse `json:"parkAck"`
}

func (proof CallbackStationParkProofBundle) Valid() bool {
	checkpoint, ack := proof.Checkpoint, proof.ParkAck
	if !checkpoint.Valid() || ack.Outcome != "stored" || ack.RecordedAt == nil ||
		!validPrivateCallbackStationClock(*ack.RecordedAt) || ack.RecordedAt.Before(checkpoint.ObservedAt) ||
		!ack.RecordedAt.Before(checkpoint.ObservedAt.Add(callbackParkObservationLifetime)) {
		return false
	}
	body, err := json.Marshal(checkpoint)
	digest := sha256.Sum256(body)
	return err == nil && ack.Digest == hex.EncodeToString(digest[:])
}

// CallbackPhysicalCustodyInput carries the two original, committed P8 results
// to an already-subscribed relay without replacing the native Park clocks.
type CallbackPhysicalCustodyInput struct {
	Checkpoint  CallbackStationParkCheckpoint         `json:"checkpoint"`
	ParkAck     CallbackStationParkCheckpointResponse `json:"parkAck"`
	Eligibility CallbackRecipientEligibilityResponse  `json:"eligibility"`
}

func (input CallbackPhysicalCustodyInput) Valid() bool {
	checkpoint, ack, eligibility := input.Checkpoint, input.ParkAck, input.Eligibility
	if !(CallbackStationParkProofBundle{Checkpoint: checkpoint, ParkAck: ack}).Valid() ||
		eligibility.Outcome != "stored" || !IsUUID(eligibility.EligibilityID) || eligibility.ExpiresAt == nil ||
		!validPrivateCallbackStationClock(*eligibility.ExpiresAt) || !ack.RecordedAt.Before(*eligibility.ExpiresAt) ||
		eligibility.ExpiresAt.After(checkpoint.ObservedAt.Add(2*time.Second)) {
		return false
	}
	return true
}

const (
	CallbackCustodyAttestationPath     = "/internal/voice/v1/callback-station/custody-attestation"
	CallbackCustodyTransferPath        = "/internal/voice/v1/callback-recipient/transfer"
	CallbackCustodyWitnessName         = "callback-terminal-custody.projectpoutine-v2.internal"
	CallbackCustodyTransferName        = "callback-recipient-transfer.projectpoutine-v2.internal"
	CallbackPhysicalCustodyWitnessName = "callback-physical-terminal-custody.projectpoutine-v2.internal"
	CallbackCustodyAttestationTTL      = time.Second
)

// CallbackCustodyAttestation binds a durable observer to the exact live Park
// observation and prepared recipient. Field order is part of the signed body.
type CallbackCustodyAttestation struct {
	Tenant        string    `json:"tenant"`
	Attempt       string    `json:"attempt"`
	Runtime       string    `json:"runtime"`
	SwitchCore    string    `json:"switchCore"`
	AdapterBoot   string    `json:"adapterBoot"`
	ObservationID string    `json:"observationId"`
	Station       string    `json:"station"`
	Recipient     string    `json:"recipient"`
	ParkSequence  int64     `json:"parkSequence"`
	ParkRawAt     time.Time `json:"parkRawAt"`
	ParkCommitAt  time.Time `json:"parkCommitAt"`
	ParkDigest    string    `json:"parkDigest"`
	EligibilityID string    `json:"eligibilityId"`
	PlanDigest    string    `json:"planDigest"`
	Challenge     string    `json:"challenge"`
	BoundAt       time.Time `json:"boundAt"`
}

func (input CallbackCustodyAttestation) Valid() bool {
	scope := CallbackStationPairScope{
		Tenant: input.Tenant, Attempt: input.Attempt, Runtime: input.Runtime,
		SwitchCore: input.SwitchCore, AdapterBoot: input.AdapterBoot, ObservationID: input.ObservationID,
	}
	_, parkDigestOK := callbackCustodyDigest(input.ParkDigest)
	_, planDigestOK := callbackCustodyDigest(input.PlanDigest)
	return scope.Valid() && IsUUID(input.Station) && IsUUID(input.Recipient) && input.Station != input.Recipient &&
		input.Station != input.Attempt && input.Recipient != input.Attempt && input.ParkSequence > 0 &&
		IsUUID(input.EligibilityID) && IsUUID(input.Challenge) && parkDigestOK && planDigestOK &&
		validPrivateCallbackStationClock(input.ParkRawAt) && validPrivateCallbackStationClock(input.ParkCommitAt) &&
		validPrivateCallbackStationClock(input.BoundAt) && !input.BoundAt.Before(input.ParkRawAt) && !input.BoundAt.Before(input.ParkCommitAt)
}

type CallbackCustodyAttestationResponse struct {
	Outcome    string     `json:"outcome"`
	Digest     string     `json:"digest"`
	RecordedAt *time.Time `json:"recordedAt"`
}

type CallbackCustodyTransferRequest struct {
	Tenant        string `json:"tenant"`
	Attempt       string `json:"attempt"`
	Runtime       string `json:"runtime"`
	Request       string `json:"request"`
	EligibilityID string `json:"eligibilityId"`
	CustodyDigest string `json:"custodyDigest"`
}

func (input CallbackCustodyTransferRequest) Digest() ([sha256.Size]byte, bool) {
	if !IsUUID(input.Tenant) || !IsUUID(input.Attempt) || !IsUUID(input.Runtime) ||
		!IsUUID(input.Request) || !IsUUID(input.EligibilityID) {
		return [sha256.Size]byte{}, false
	}
	return callbackCustodyDigest(input.CustodyDigest)
}

type CallbackCustodyTransferResponse struct {
	Outcome string `json:"outcome"`
}

func callbackCustodyDigest(value string) ([sha256.Size]byte, bool) {
	var digest [sha256.Size]byte
	if len(value) != 2*len(digest) {
		return digest, false
	}
	n, err := hex.Decode(digest[:], []byte(value))
	if err != nil || n != len(digest) || digest == ([sha256.Size]byte{}) || hex.EncodeToString(digest[:]) != value {
		return [sha256.Size]byte{}, false
	}
	return digest, true
}
