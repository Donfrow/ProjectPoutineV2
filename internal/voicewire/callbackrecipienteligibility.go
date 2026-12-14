package voicewire

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

const (
	CallbackStationParkCheckpointPath = "/internal/voice/v1/callback-station/park-checkpoint"
	CallbackRecipientEligibilityPath  = "/internal/voice/v1/callback-recipient/eligibility"
	CallbackStationParkWitnessName    = "callback-station-park-witness.projectpoutine-v2.internal"
	CallbackRecipientEligibilityName  = "callback-recipient-eligibility.projectpoutine-v2.internal"
)

// CallbackStationParkCheckpoint attests the earlier Park and signed Answer
// commitment, checked live at ObservedAt under the original challenge.
type CallbackStationParkCheckpoint struct {
	Tenant        string    `json:"tenant"`
	Attempt       string    `json:"attempt"`
	Runtime       string    `json:"runtime"`
	SwitchCore    string    `json:"switchCore"`
	AdapterBoot   string    `json:"adapterBoot"`
	ObservationID string    `json:"observationId"`
	Challenge     string    `json:"challenge"`
	Leg           string    `json:"leg"`
	Sequence      int64     `json:"sequence"`
	RawAt         time.Time `json:"rawAt"`
	CommitAt      time.Time `json:"commitAt"`
	ObservedAt    time.Time `json:"observedAt"`
}

func (checkpoint CallbackStationParkCheckpoint) Valid() bool {
	scope := CallbackStationPairScope{
		Tenant: checkpoint.Tenant, Attempt: checkpoint.Attempt, Runtime: checkpoint.Runtime,
		SwitchCore: checkpoint.SwitchCore, AdapterBoot: checkpoint.AdapterBoot, ObservationID: checkpoint.ObservationID,
	}
	return scope.Valid() && IsUUID(checkpoint.Challenge) && IsUUID(checkpoint.Leg) && checkpoint.Leg != checkpoint.Attempt &&
		checkpoint.Sequence > 0 && validPrivateCallbackStationClock(checkpoint.RawAt) && validPrivateCallbackStationClock(checkpoint.CommitAt) &&
		validPrivateCallbackStationClock(checkpoint.ObservedAt) && !checkpoint.ObservedAt.Before(checkpoint.RawAt) &&
		!checkpoint.ObservedAt.Before(checkpoint.CommitAt)
}

type CallbackStationParkCheckpointResponse struct {
	Outcome    string     `json:"outcome"`
	Digest     string     `json:"digest"`
	RecordedAt *time.Time `json:"recordedAt"`
}

type CallbackRecipientEligibilityRequest struct {
	Tenant     string `json:"tenant"`
	Attempt    string `json:"attempt"`
	Runtime    string `json:"runtime"`
	Request    string `json:"request"`
	Recipient  string `json:"recipient"`
	ParkDigest string `json:"parkDigest"`
}

// CheckpointDigest validates the exact request identifiers and digest format.
func (request CallbackRecipientEligibilityRequest) CheckpointDigest() ([sha256.Size]byte, bool) {
	var digest [sha256.Size]byte
	if !IsUUID(request.Tenant) || !IsUUID(request.Attempt) || !IsUUID(request.Runtime) || !IsUUID(request.Request) ||
		!IsUUID(request.Recipient) || request.Recipient == request.Attempt || len(request.ParkDigest) != 2*len(digest) {
		return digest, false
	}
	n, err := hex.Decode(digest[:], []byte(request.ParkDigest))
	if err != nil || n != len(digest) || digest == ([sha256.Size]byte{}) || hex.EncodeToString(digest[:]) != request.ParkDigest {
		return [sha256.Size]byte{}, false
	}
	return digest, true
}

type CallbackRecipientEligibilityResponse struct {
	Outcome       string     `json:"outcome"`
	EligibilityID string     `json:"eligibilityId,omitempty"`
	ExpiresAt     *time.Time `json:"expiresAt,omitempty"`
}
