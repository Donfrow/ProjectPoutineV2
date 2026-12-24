package voicewire

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const (
	CallbackNoAnswerApplyName = "callback-no-answer-apply.projectpoutine-v2.internal"
	CallbackNoAnswerApplyPath = "/internal/voice/v1/callback-physical-no-answer/apply"
)

type CallbackNoAnswerApply struct {
	Tenant          string `json:"tenant"`
	Attempt         string `json:"attempt"`
	Runtime         string `json:"runtime"`
	StationDigest   string `json:"stationDigest"`
	RecipientDigest string `json:"recipientDigest"`
}

func (input CallbackNoAnswerApply) Digests() (station, recipient [32]byte, valid bool) {
	station, stationValid := callbackCustodyDigest(input.StationDigest)
	recipient, recipientValid := callbackCustodyDigest(input.RecipientDigest)
	return station, recipient, stationValid && recipientValid && station != recipient &&
		IsUUID(input.Tenant) && IsUUID(input.Attempt) && IsUUID(input.Runtime)
}

type CallbackNoAnswerApplyReceipt struct {
	Outcome              string     `json:"outcome"`
	InteractionID        string     `json:"interactionId"`
	CustomerAttemptCount int64      `json:"customerAttemptCount"`
	State                string     `json:"state"`
	Revision             int64      `json:"revision"`
	DueAt                *time.Time `json:"dueAt,omitempty"`
	OccurredAt           time.Time  `json:"occurredAt"`
}

func (receipt CallbackNoAnswerApplyReceipt) Valid() bool {
	if (receipt.Outcome != "stored" && receipt.Outcome != "replayed") || !IsUUID(receipt.InteractionID) ||
		receipt.CustomerAttemptCount < 1 || receipt.Revision < 1 || !validPrivateCallbackStationClock(receipt.OccurredAt) {
		return false
	}
	switch receipt.State {
	case "callback_deferred":
		return receipt.DueAt != nil && validPrivateCallbackStationClock(*receipt.DueAt) && receipt.DueAt.After(receipt.OccurredAt)
	case "callback_exhausted":
		return receipt.DueAt == nil
	default:
		return false
	}
}

// SubmitCallbackNoAnswerApply presents the two independent immutable receipt
// digests through the exact private applier identity.
func SubmitCallbackNoAnswerApply(ctx context.Context, client *http.Client, input CallbackNoAnswerApply) (CallbackNoAnswerApplyReceipt, error) {
	unacknowledged := errors.New("physical no-answer application was not acknowledged")
	if _, _, valid := input.Digests(); !valid {
		return CallbackNoAnswerApplyReceipt{}, unacknowledged
	}
	var receipt CallbackNoAnswerApplyReceipt
	if _, err := postCallbackPrivateJSON(ctx, client, CallbackNoAnswerApplyName, CallbackNoAnswerApplyPath, input, &receipt, 512); err != nil || !receipt.Valid() {
		return CallbackNoAnswerApplyReceipt{}, unacknowledged
	}
	return receipt, nil
}
