package stationrelay

import (
	"context"
	"errors"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const noAnswerRecipientSubscription = "event json CHANNEL_PROGRESS CHANNEL_PROGRESS_MEDIA CHANNEL_ANSWER CHANNEL_BRIDGE CHANNEL_HANGUP_COMPLETE"

type PhysicalNoAnswerRecipientScope struct {
	voicewire.CallbackNoAnswerScope
	Station          string    `json:"station"`
	Recipient        string    `json:"recipient"`
	ReadinessNonce   string    `json:"readinessNonce"`
	OriginalDeadline time.Time `json:"originalDeadline"`
	ReadyUntil       time.Time `json:"readyUntil"`
	TokenDigest      string    `json:"tokenDigest"`
	ReadMAC          string    `json:"readMac"`
}

func (scope PhysicalNoAnswerRecipientScope) valid(now time.Time) bool {
	return scope.CallbackNoAnswerScope.Valid() && voicewire.IsUUID(scope.Station) && voicewire.IsUUID(scope.Recipient) &&
		scope.Station != scope.Recipient && scope.Station != scope.Attempt && scope.Recipient != scope.Attempt &&
		voicewire.IsUUID(scope.ReadinessNonce) && validHex(scope.TokenDigest) && validHex(scope.ReadMAC) &&
		validSocketTime(scope.OriginalDeadline) && validSocketTime(scope.ReadyUntil) &&
		scope.ReadyUntil.After(now) && !scope.ReadyUntil.After(scope.OriginalDeadline) && scope.OriginalDeadline.Sub(now) <= time.Minute
}

// CapturePhysicalNoAnswerStation reuses the independent native Station
// subscription and its signed Park and terminal confirmation.
func CapturePhysicalNoAnswerStation(ctx context.Context, scope Scope, password string, ready func()) (voicewire.CallbackNoAnswerStation, error) {
	pair, err := Capture(ctx, scope, password, ready)
	if err != nil {
		return voicewire.CallbackNoAnswerStation{}, err
	}
	receipt := voicewire.CallbackNoAnswerStation{
		CallbackNoAnswerScope: voicewire.CallbackNoAnswerScope{
			Tenant: pair.Tenant, Attempt: pair.Attempt, Runtime: pair.Runtime, SwitchCore: pair.Core, AdapterBoot: pair.Generation,
		},
		Park:       voicewire.CallbackNoAnswerEvent{Leg: pair.Park.Leg, Sequence: uint64(pair.Park.Sequence), RawAt: pair.Park.RawAt},
		Terminal:   voicewire.CallbackNoAnswerEvent{Leg: pair.Terminal.Leg, Sequence: uint64(pair.Terminal.Sequence), RawAt: pair.Terminal.RawAt},
		CommitAt:   pair.CommitAt,
		ObservedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	if !receipt.Valid() {
		return voicewire.CallbackNoAnswerStation{}, errors.New("physical no-answer Station receipt is invalid")
	}
	return receipt, nil
}
