//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	cancelUnbridgedVerb       = "cancel-unbridged"
	cancelUnbridgedStatusVerb = "cancel-unbridged-status"
	cancelUnbridgedPending    = "-ERR station-cancel-unconfirmed"
)

// DispatchRecipientCancel reserves the existing one-shot originate authority
// with enough ringing runway for an exact signed-in Cancel. The originating
// command's diagnostic carries no native cancellation proof.
func (n *Native) DispatchRecipientCancel(ctx context.Context, scope BridgeScope) error {
	if time.Until(scope.Deadline) < 7*time.Second {
		return errors.New("protected Cancel dispatch lacks its original ringing margin")
	}
	return n.dispatchRecipient(ctx, scope, 6, 8, "")
}

// CancelUnbridged requests one exact native Cancel. An ambiguous result can
// only leave the attempt held for further independent reconciliation.
func (n *Native) CancelUnbridged(ctx context.Context, scope BridgeScope, request string) (int64, error) {
	if !n.validCancelScope(scope, request) || !n.joined.admitted || n.joined.requesting || n.joined.cancelling ||
		n.joined.recipientParkSequence != 0 || n.joined.committed.Sequence != 0 {
		return 0, errors.New("native Cancel lacks its exact live unbridged admitted pair")
	}
	n.joined.cancelling = true
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	fields := cancelUnbridgedFields(cancelUnbridgedVerb, n.boot, n.runtime, scope, request)
	reply, err := n.api(ctx, "poutine_station_guard "+fields+" "+n.cancelUnbridgedMAC(fields))
	parts := strings.Split(reply, " ")
	if err != nil || len(parts) != 4 || parts[0] != "+OK" || parts[1] != "station-cancel-unbridged" || parts[2] != request {
		return 0, errors.New("native Cancel did not confirm the first exact cancellation")
	}
	commit, err := parsePositive(parts[3])
	if err != nil || commit < n.parked.commit.UnixMicro() || commit >= scope.Deadline.UnixMicro() {
		return 0, errors.New("native Cancel commitment was outside the exact original window")
	}
	return commit, nil
}

// SignCancelUnbridgedRead delegates only the fixed status query for an exact
// pair and request. It can be issued before dispatch to an independent witness.
func (n *Native) SignCancelUnbridgedRead(scope BridgeScope, request string) (NoAnswerReadToken, error) {
	if !n.validCancelScope(scope, request) {
		return NoAnswerReadToken{}, errors.New("native Cancel read lacks an exact live joined scope")
	}
	fields := cancelUnbridgedFields(cancelUnbridgedStatusVerb, n.boot, n.runtime, scope, request)
	return NoAnswerReadToken{Boot: n.boot, Runtime: n.runtime, MAC: n.cancelUnbridgedMAC(fields)}, nil
}

func (n *Native) validCancelScope(scope BridgeScope, request string) bool {
	return validCancelScope(scope, request) && n.liveScope(scope) && voicewire.IsUUID(n.boot) && voicewire.IsUUID(n.runtime) &&
		len(n.key) == sha256.Size && time.Now().Before(scope.Deadline)
}

func validCancelScope(scope BridgeScope, request string) bool {
	return scope.valid() && voicewire.IsUUID(request) && time.UnixMicro(scope.Deadline.UnixMicro()).Equal(scope.Deadline)
}

func cancelUnbridgedFields(verb, boot, runtime string, scope BridgeScope, request string) string {
	return verb + " " + noAnswerReadFields(boot, runtime, scope) + " " + request + " " + strconv.FormatInt(scope.Deadline.UnixMicro(), 10)
}

func (n *Native) cancelUnbridgedMAC(fields string) string {
	mac := hmac.New(sha256.New, n.key)
	_, _ = io.WriteString(mac, "station-v2 "+fields)
	return hex.EncodeToString(mac.Sum(nil))
}

type CancelUnbridgedFact struct {
	Terminal        NativeFact
	CancelUTCMicros int64
}

// CancelUnbridgedWitness independently reads exact Ringing and terminal events.
// It receives only the scope-bound read token, never the native signing key.
type CancelUnbridgedWitness struct {
	events  *NoAnswerWitness
	request string
}

func OpenCancelUnbridgedWitness(ctx context.Context, scope BridgeScope, park NativeFact, request string, token NoAnswerReadToken) (*CancelUnbridgedWitness, error) {
	if !validCancelScope(scope, request) {
		return nil, errors.New("native unbridged Cancel witness scope is invalid")
	}
	fields := cancelUnbridgedFields(cancelUnbridgedStatusVerb, token.Boot, token.Runtime, scope, request)
	events, err := openUnbridgedWitness(ctx, scope, park, token, fields, "ORIGINATOR_CANCEL")
	if err != nil {
		return nil, err
	}
	return &CancelUnbridgedWitness{events: events, request: request}, nil
}

func (w *CancelUnbridgedWitness) Close() error { return w.events.Close() }

func (w *CancelUnbridgedWitness) AwaitProgress(ctx context.Context) error {
	return w.events.AwaitProgress(ctx)
}

func (w *CancelUnbridgedWitness) AwaitStation(ctx context.Context) (NativeFact, error) {
	return w.events.AwaitStation(ctx)
}

func (w *CancelUnbridgedWitness) AwaitRecipient(ctx context.Context) (CancelUnbridgedFact, error) {
	ctx, cancel := context.WithTimeout(ctx, terminalWaitLimit)
	defer cancel()
	if err := w.events.awaitRecipientEvents(ctx); err != nil {
		return CancelUnbridgedFact{}, err
	}
	unconfirmed := errors.New("native Cancel did not confirm the observed exact recipient terminal")
	reply, err := w.events.readUnbridgedStatus(ctx, cancelUnbridgedPending, unconfirmed)
	if err != nil {
		return CancelUnbridgedFact{}, err
	}
	fields := strings.Split(reply, " ")
	if len(fields) != 6 || fields[0] != "+OK" || fields[1] != "station-cancel-unbridged" || fields[2] != w.request {
		return CancelUnbridgedFact{}, unconfirmed
	}
	commit, commitErr := parsePositive(fields[3])
	sequence, sequenceErr := parsePositive(fields[4])
	rawUTC, rawErr := parsePositive(fields[5])
	terminal := w.events.recipient
	if commitErr != nil || sequenceErr != nil || rawErr != nil || commit < w.events.park.At.UnixMicro() ||
		commit >= w.events.scope.Deadline.UnixMicro() || sequence != terminal.Sequence || rawUTC != terminal.At.UnixMicro() {
		return CancelUnbridgedFact{}, unconfirmed
	}
	return CancelUnbridgedFact{Terminal: terminal, CancelUTCMicros: commit}, nil
}
