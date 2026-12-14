//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	noAnswerSubscription = "event json CHANNEL_PROGRESS CHANNEL_ANSWER CHANNEL_PARK CHANNEL_BRIDGE CHANNEL_HANGUP_COMPLETE"
	noAnswerQueryLimit   = 750 * time.Millisecond
	noAnswerPendingReply = "-ERR station-no-answer-unconfirmed"
)

// NoAnswerReadToken carries the signature for a single exact native status
// query. The trusted coordinator signs the complete pair before dispatch.
type NoAnswerReadToken struct {
	Boot    string `json:"boot"`
	Runtime string `json:"runtime"`
	MAC     string `json:"mac"`
}

type NoAnswerFact struct {
	Terminal       NativeFact
	TimerUTCMicros int64
}

// SignNoAnswerRead delegates only the fixed status query for the admitted pair.
func (n *Native) SignNoAnswerRead(scope BridgeScope) (NoAnswerReadToken, error) {
	if !n.liveScope(scope) || !time.Now().Before(scope.Deadline) {
		return NoAnswerReadToken{}, errors.New("native no-answer read lacks an exact live joined scope")
	}
	fields := noAnswerReadFields(n.boot, n.runtime, scope)
	signature := hmac.New(sha256.New, n.key)
	_, _ = io.WriteString(signature, "station-v2 no-answer "+fields)
	return NoAnswerReadToken{Boot: n.boot, Runtime: n.runtime, MAC: hex.EncodeToString(signature.Sum(nil))}, nil
}

func noAnswerReadFields(boot, runtime string, scope BridgeScope) string {
	return strings.Join([]string{boot, runtime, scope.Generation, scope.Attempt, hex.EncodeToString(scope.Digest[:]), scope.Station, scope.Recipient}, " ")
}

// NoAnswerWitness has a single event reader. Call the Await methods serially.
// Close may interrupt an outstanding read.
type NoAnswerWitness struct {
	watch          *Native
	scope          BridgeScope
	park           NativeFact
	query          string
	recipientCause string

	closed           atomic.Bool
	eventsRemaining  int
	recipientChecked bool
	recipient, agent NativeFact
	progress         int64
}

// OpenNoAnswerWitness establishes its own subscription before dispatch.
func OpenNoAnswerWitness(ctx context.Context, scope BridgeScope, park NativeFact, token NoAnswerReadToken) (*NoAnswerWitness, error) {
	return openUnbridgedWitness(ctx, scope, park, token, "no-answer "+noAnswerReadFields(token.Boot, token.Runtime, scope), "NO_ANSWER")
}

func openUnbridgedWitness(ctx context.Context, scope BridgeScope, park NativeFact, token NoAnswerReadToken, commandFields, cause string) (*NoAnswerWitness, error) {
	if !scope.valid() || park.Sequence <= 0 || park.At.UnixMicro() <= 0 ||
		!time.UnixMicro(park.At.UnixMicro()).Equal(park.At) || !park.At.Before(scope.Deadline) ||
		!voicewire.IsUUID(token.Boot) || !voicewire.IsUUID(token.Runtime) || !isLowerHex(token.MAC, 64) {
		return nil, errors.New("native unbridged witness scope is invalid")
	}
	password, err := readConfig("transfer-qa-credential", 64)
	if err != nil || !isLowerHex(password, 64) {
		return nil, errors.New("native unbridged witness requires a disposable ESL identity")
	}
	setup, cancel := context.WithTimeout(ctx, nativeAPITimeout)
	defer cancel()
	conn, reader, err := connect(setup, password)
	if err != nil {
		return nil, errors.New("could not open native unbridged event stream")
	}
	if err := command(conn, reader, noAnswerSubscription); err != nil || setup.Err() != nil {
		_ = conn.Close()
		return nil, errors.New("could not subscribe to native unbridged events")
	}
	return &NoAnswerWitness{
		watch: &Native{watch: conn, reader: reader, boot: token.Boot, password: password},
		scope: scope, park: park, query: "api poutine_station_guard " + commandFields + " " + token.MAC,
		recipientCause: cause, eventsRemaining: nativeEventLimit,
	}, nil
}

func (w *NoAnswerWitness) Close() error {
	if w.closed.Swap(true) {
		return nil
	}
	return w.watch.Close()
}

// AwaitProgress confirms exact recipient ringing before the observer sees a terminal.
func (w *NoAnswerWitness) AwaitProgress(ctx context.Context) error {
	ctx, cancel := context.WithDeadline(ctx, w.scope.Deadline)
	defer cancel()
	for !w.closed.Load() && w.recipient.Sequence == 0 && w.agent.Sequence == 0 {
		if w.progress != 0 && ctx.Err() == nil {
			return nil
		}
		if err := w.observeNext(ctx); err != nil {
			return err
		}
	}
	return errors.New("native recipient progress was unavailable while both legs were live")
}

// AwaitRecipient corroborates the observed recipient terminal with the
// native timer query. Each attempt uses the one pre-signed request.
func (w *NoAnswerWitness) AwaitRecipient(ctx context.Context) (NoAnswerFact, error) {
	ctx, cancel := context.WithTimeout(ctx, terminalWaitLimit)
	defer cancel()
	if err := w.awaitRecipientEvents(ctx); err != nil {
		return NoAnswerFact{}, err
	}
	unconfirmed := errors.New("native no-answer timer did not confirm the observed recipient terminal")
	reply, err := w.readUnbridgedStatus(ctx, noAnswerPendingReply, unconfirmed)
	if err != nil {
		return NoAnswerFact{}, err
	}
	return w.matchTimer(reply, unconfirmed)
}

func (w *NoAnswerWitness) awaitRecipientEvents(ctx context.Context) error {
	if w.closed.Load() || w.recipientChecked {
		return errors.New("native unbridged recipient witness is unavailable")
	}
	w.recipientChecked = true
	for w.progress == 0 || w.recipient.Sequence == 0 {
		if err := w.observeNext(ctx); err != nil {
			return err
		}
	}
	if w.recipient.Sequence <= w.progress {
		_ = w.Close()
		return errors.New("native unbridged terminal did not follow exact recipient progress")
	}
	return nil
}

// AwaitStation checks the station terminal independently of the recipient
// timer. The reader may already have received it during AwaitRecipient.
func (w *NoAnswerWitness) AwaitStation(ctx context.Context) (NativeFact, error) {
	if w.closed.Load() {
		return NativeFact{}, errors.New("native unbridged station witness is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, terminalWaitLimit)
	defer cancel()
	for w.agent.Sequence == 0 {
		if err := w.observeNext(ctx); err != nil {
			return NativeFact{}, err
		}
	}
	return w.agent, nil
}

func (w *NoAnswerWitness) observeNext(ctx context.Context) error {
	for w.eventsRemaining > 0 {
		w.eventsRemaining--
		event, err := w.watch.nextEvent(ctx)
		if err != nil {
			_ = w.Close()
			return errors.New("native unbridged event stream failed")
		}
		if !event.involves(w.scope) && event.Attempt != w.scope.Attempt && event.CallbackAttempt != w.scope.Attempt {
			continue
		}
		if w.observe(event) {
			return nil
		}
		_ = w.Close()
		return errors.New("native unbridged event contradicted the exact protected call")
	}
	_ = w.Close()
	return errors.New("native unbridged witness exceeded its event budget")
}

func (w *NoAnswerWitness) observe(event nativeEvent) bool {
	if event.Name == "CHANNEL_BRIDGE" {
		return false
	}
	fact, err := event.fact()
	if err != nil {
		return false
	}
	if event.Channel == w.scope.Station && event.Direction == "inbound" && event.Context == nativeContext &&
		event.matches(w.scope.Generation, w.scope.Attempt) {
		switch event.Name {
		case "CHANNEL_ANSWER":
			return fact.Sequence < w.park.Sequence
		case "CHANNEL_PARK":
			return fact.Sequence == w.park.Sequence
		case "CHANNEL_HANGUP_COMPLETE":
			if w.agent.Sequence != 0 || fact.Sequence <= w.park.Sequence ||
				fact.Sequence == w.recipient.Sequence || fact.Sequence == w.progress {
				return false
			}
			w.agent = fact
			return true
		}
	}
	if !event.recipient(w.scope) || fact.Sequence <= w.park.Sequence || fact.Sequence == w.agent.Sequence {
		return false
	}
	switch event.Name {
	case "CHANNEL_PROGRESS":
		if w.progress != 0 || fact.Sequence == w.recipient.Sequence {
			return false
		}
		w.progress = fact.Sequence
		return true
	case "CHANNEL_HANGUP_COMPLETE":
		if event.Cause != w.recipientCause || w.recipient.Sequence != 0 || fact.Sequence == w.progress {
			return false
		}
		w.recipient = fact
		return true
	default:
		return false
	}
}

func (w *NoAnswerWitness) readUnbridgedStatus(ctx context.Context, pending string, unconfirmed error) (string, error) {
	if w.closed.Load() {
		return "", unconfirmed
	}
	ctx, cancel := context.WithTimeout(ctx, noAnswerQueryLimit)
	defer cancel()
	conn, reader, err := connect(ctx, w.watch.password)
	if err != nil {
		return "", unconfirmed
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for !w.closed.Load() && ctx.Err() == nil {
		if _, err := io.WriteString(conn, w.query+"\n\n"); err != nil {
			return "", unconfirmed
		}
		frame, err := readFrame(reader)
		if err != nil || frame.kind != "api/response" || len(frame.body) > 128 || ctx.Err() != nil || w.closed.Load() {
			return "", unconfirmed
		}
		reply := strings.TrimSpace(string(frame.body))
		if reply != pending {
			return reply, nil
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return "", unconfirmed
		}
	}
	return "", unconfirmed
}

func (w *NoAnswerWitness) matchTimer(reply string, unconfirmed error) (NoAnswerFact, error) {
	fields := strings.Split(reply, " ")
	if len(fields) != 5 || fields[0] != "+OK" || fields[1] != "station-no-answer" {
		return NoAnswerFact{}, unconfirmed
	}
	timer, timerErr := parsePositive(fields[2])
	sequence, sequenceErr := parsePositive(fields[3])
	rawUTC, rawErr := parsePositive(fields[4])
	if timerErr != nil || sequenceErr != nil || rawErr != nil ||
		timer < w.park.At.UnixMicro() || timer >= w.scope.Deadline.UnixMicro() ||
		sequence != w.recipient.Sequence || rawUTC != w.recipient.At.UnixMicro() {
		return NoAnswerFact{}, unconfirmed
	}
	return NoAnswerFact{Terminal: w.recipient, TimerUTCMicros: timer}, nil
}
