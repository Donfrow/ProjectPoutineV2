package voicewire

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"time"
)

type CallbackNoAnswerEvent struct {
	Leg      string    `json:"leg"`
	Sequence uint64    `json:"sequence"`
	RawAt    time.Time `json:"rawAt"`
}

func (event CallbackNoAnswerEvent) valid() bool {
	return IsUUID(event.Leg) && event.Sequence > 0 && event.Sequence <= 1<<63-1 && validPrivateCallbackStationClock(event.RawAt)
}

type CallbackNoAnswerStation struct {
	CallbackNoAnswerScope
	Park       CallbackNoAnswerEvent `json:"park"`
	Terminal   CallbackNoAnswerEvent `json:"terminal"`
	CommitAt   time.Time             `json:"commitAt"`
	ObservedAt time.Time             `json:"observedAt"`
}

func (receipt CallbackNoAnswerStation) Valid() bool {
	return receipt.CallbackNoAnswerScope.Valid() && receipt.Park.valid() && receipt.Terminal.valid() &&
		receipt.Park.Leg == receipt.Terminal.Leg && receipt.Park.Leg != receipt.Attempt &&
		receipt.Park.Sequence < receipt.Terminal.Sequence && !receipt.Park.RawAt.After(receipt.Terminal.RawAt) &&
		validPrivateCallbackStationClock(receipt.CommitAt) && !receipt.CommitAt.After(receipt.Terminal.RawAt) &&
		validPrivateCallbackStationClock(receipt.ObservedAt) && !receipt.ObservedAt.Before(receipt.Terminal.RawAt)
}

type CallbackNoAnswerRecipient struct {
	CallbackNoAnswerScope
	Station                  string                `json:"station"`
	Recipient                string                `json:"recipient"`
	ReadinessNonce           string                `json:"readinessNonce"`
	OriginalDeadline         time.Time             `json:"originalDeadline"`
	ReadyUntil               time.Time             `json:"readyUntil"`
	Progress                 CallbackNoAnswerEvent `json:"progress"`
	Terminal                 CallbackNoAnswerEvent `json:"terminal"`
	ObservedAt               time.Time             `json:"observedAt"`
	NativeProgressUTCMicros  int64                 `json:"nativeProgressUtcMicros"`
	NativeProgressMonoMicros int64                 `json:"nativeProgressMonoMicros"`
	TimerUTCMicros           int64                 `json:"timerUtcMicros"`
	TimerMonoMicros          int64                 `json:"timerMonoMicros"`
	Branch                   string                `json:"branch"`
	CSeq                     uint32                `json:"cseq"`
}

func (receipt CallbackNoAnswerRecipient) Valid() bool {
	if !receipt.CallbackNoAnswerScope.Valid() || !IsUUID(receipt.Station) || !IsUUID(receipt.Recipient) ||
		receipt.Station == receipt.Recipient || receipt.Station == receipt.Attempt || receipt.Recipient == receipt.Attempt ||
		!IsUUID(receipt.ReadinessNonce) || !receipt.Progress.valid() || !receipt.Terminal.valid() ||
		receipt.Progress.Leg != receipt.Recipient || receipt.Terminal.Leg != receipt.Recipient ||
		receipt.Progress.Sequence >= receipt.Terminal.Sequence || !validPrivateCallbackStationClock(receipt.OriginalDeadline) ||
		!validPrivateCallbackStationClock(receipt.ReadyUntil) || receipt.ReadyUntil.After(receipt.OriginalDeadline) ||
		!validPrivateCallbackStationClock(receipt.ObservedAt) || receipt.ObservedAt.Before(receipt.Terminal.RawAt) ||
		!callbackPhysicalParkBranch.MatchString(receipt.Branch) || receipt.CSeq == 0 {
		return false
	}
	progress := receipt.NativeProgressUTCMicros
	timer := receipt.TimerUTCMicros
	progressMono := receipt.NativeProgressMonoMicros
	timerMono := receipt.TimerMonoMicros
	if progress <= 0 || progressMono <= 0 || timer <= progress || timerMono <= progressMono ||
		progress >= receipt.ReadyUntil.UnixMicro()-2_350_000 || timer >= receipt.ReadyUntil.UnixMicro() ||
		// FreeSWITCH event time is cached. The native hook still checks the
		// fresh terminal publication against its original clock bounds.
		receipt.Terminal.RawAt.UnixMicro() < max(progress, timer-50_000) || !receipt.Terminal.RawAt.Before(receipt.ReadyUntil) ||
		receipt.Progress.RawAt.UnixMicro() > timer {
		return false
	}
	elapsed := timerMono - progressMono
	drift := timer - progress - elapsed
	return elapsed >= 2_000_000 && drift >= -2_000 && drift <= 2_000
}

type CallbackNoAnswerReceipt struct {
	Outcome    string    `json:"outcome"`
	Digest     string    `json:"digest"`
	RecordedAt time.Time `json:"recordedAt"`
}

func (receipt CallbackNoAnswerReceipt) Matches(body []byte) bool {
	digest, valid := callbackCustodyDigest(receipt.Digest)
	return valid && digest == sha256.Sum256(body) && validPrivateCallbackStationClock(receipt.RecordedAt) &&
		(receipt.Outcome == "stored" || receipt.Outcome == "replayed")
}

func SubmitCallbackNoAnswerStation(ctx context.Context, client *http.Client, receipt CallbackNoAnswerStation) (CallbackNoAnswerReceipt, error) {
	if !receipt.Valid() {
		return CallbackNoAnswerReceipt{}, errors.New("invalid physical no-answer Station receipt")
	}
	return submitCallbackNoAnswer(ctx, client, CallbackNoAnswerStationName, CallbackNoAnswerStationPath, receipt, receipt.ObservedAt)
}

func SubmitCallbackNoAnswerRecipient(ctx context.Context, client *http.Client, receipt CallbackNoAnswerRecipient) (CallbackNoAnswerReceipt, error) {
	if !receipt.Valid() {
		return CallbackNoAnswerReceipt{}, errors.New("invalid physical no-answer recipient receipt")
	}
	return submitCallbackNoAnswer(ctx, client, CallbackNoAnswerRecipientName, CallbackNoAnswerRecipientPath, receipt, receipt.ObservedAt)
}

func submitCallbackNoAnswer(ctx context.Context, client *http.Client, purpose, path string, input any, observedAt time.Time) (CallbackNoAnswerReceipt, error) {
	var receipt CallbackNoAnswerReceipt
	body, err := postCallbackPrivateJSON(ctx, client, purpose, path, input, &receipt, 512)
	if err != nil || !receipt.Matches(body) || receipt.RecordedAt.Before(observedAt) {
		return CallbackNoAnswerReceipt{}, errors.New("physical no-answer receipt was not acknowledged")
	}
	return receipt, nil
}

const (
	CallbackNoAnswerStationName   = "callback-no-answer-station.projectpoutine-v2.internal"
	CallbackNoAnswerStationPath   = "/internal/voice/v1/callback-physical-no-answer/station"
	CallbackNoAnswerRecipientName = "callback-no-answer-recipient.projectpoutine-v2.internal"
	CallbackNoAnswerRecipientPath = "/internal/voice/v1/callback-physical-no-answer/recipient"
)

type CallbackNoAnswerScope struct {
	Tenant      string `json:"tenant"`
	Attempt     string `json:"attempt"`
	Runtime     string `json:"runtime"`
	SwitchCore  string `json:"switchCore"`
	AdapterBoot string `json:"adapterBoot"`
}

func (scope CallbackNoAnswerScope) Valid() bool {
	return IsUUID(scope.Tenant) && IsUUID(scope.Attempt) && IsUUID(scope.Runtime) &&
		IsUUID(scope.SwitchCore) && IsUUID(scope.AdapterBoot)
}
