//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const recipientMarker = "v2-callback-recipient"

// NativeFact carries an authenticated switch sequence and UTC microsecond time.
type NativeFact struct {
	Sequence int64
	At       time.Time
}

type BridgeScope struct {
	Generation, Attempt, Station, Recipient string
	Digest                                  [32]byte
	Deadline                                time.Time
}

// RecipientMessage is the bounded transport between the fixture coordinator
// and the synthetic SIP recipient. The child holds no settlement authority.
type RecipientMessage struct {
	Kind       string    `json:"kind"`
	Attempt    string    `json:"attempt,omitempty"`
	Recipient  string    `json:"recipient,omitempty"`
	Branch     string    `json:"branch,omitempty"`
	Digest     string    `json:"digest,omitempty"`
	Deadline   time.Time `json:"deadline,omitzero"`
	ReceivedAt time.Time `json:"receivedAt,omitzero"`
	CSeq       uint64    `json:"cseq,omitempty"`
}

type joinedBridge struct {
	scope                 BridgeScope
	confirmed             bool
	dispatch              atomic.Bool
	admitting, admitted   bool
	requesting, requested bool
	cancelling            bool
	recipientParkSequence int64
	committed             NativeFact
}

func (s BridgeScope) valid() bool {
	return voicewire.IsUUID(s.Generation) && voicewire.IsUUID(s.Attempt) && voicewire.IsUUID(s.Station) &&
		voicewire.IsUUID(s.Recipient) && s.Station != s.Recipient && s.Station != s.Attempt && s.Recipient != s.Attempt &&
		s.Digest != ([32]byte{}) && s.Deadline.UnixMicro() > 0
}

func (s BridgeScope) matches(other BridgeScope) bool {
	return s.Generation == other.Generation && s.Attempt == other.Attempt && s.Station == other.Station &&
		s.Recipient == other.Recipient && s.Digest == other.Digest && s.Deadline.Equal(other.Deadline)
}

// ParkedFact pairs the authenticated native Park sequence with the UTC time
// from the signed Answer commitment. The Park event's cached time is unused.
func (n *Native) ParkedFact() (NativeFact, bool) {
	p := n.parked
	return NativeFact{Sequence: p.parkSequence, At: p.commit}, p.channel != "" && p.parkSequence > 0 && !p.commit.IsZero()
}

func (n *Native) JoinBridge(ctx context.Context, scope BridgeScope) error {
	p := n.parked
	if !scope.valid() || n.joined.scope.Attempt != "" || p.generation != scope.Generation || p.attempt != scope.Attempt ||
		p.channel != scope.Station || p.digest != scope.Digest || !p.deadline.Equal(scope.Deadline) || !time.Now().Before(scope.Deadline) {
		return errors.New("protected join does not identify the exact verified Park and cutoff")
	}
	// Consume this fixture's one native join attempt even if its reply is lost.
	n.joined.scope = scope
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	if err := n.mutate(ctx, "join-bridge", scope.Generation, scope.Attempt, scope.Digest, scope.Deadline, scope.Recipient); err != nil {
		return err
	}
	n.joined.confirmed = true
	return nil
}

func (n *Native) liveScope(scope BridgeScope) bool {
	return n.joined.confirmed && n.joined.scope.matches(scope)
}

// DispatchRecipient waits for the single guarded originate result. The
// coordinator runs it alongside the recipient's native-admission exchange.
func (n *Native) DispatchRecipient(ctx context.Context, scope BridgeScope) error {
	return n.dispatchRecipient(ctx, scope, 3, 3, "+OK "+scope.Recipient)
}

// DispatchRecipientNoAnswer uses the same one-shot dispatch. Its command
// result is diagnostic until the independent witness verifies the native event.
func (n *Native) DispatchRecipientNoAnswer(ctx context.Context, scope BridgeScope) error {
	if time.Until(scope.Deadline) < 4*time.Second {
		return errors.New("protected no-answer dispatch lacks its original timer margin")
	}
	return n.dispatchRecipient(ctx, scope, 3, 5, "-ERR NO_ANSWER")
}

func (n *Native) dispatchRecipient(ctx context.Context, scope BridgeScope, originateTimeout, legTimeout int, expected string) error {
	if !n.liveScope(scope) || !time.Now().Before(scope.Deadline) || !n.joined.dispatch.CompareAndSwap(false, true) {
		return errors.New("native recipient dispatch did not match an unused joined scope")
	}
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	command := fmt.Sprintf("originate {origination_uuid=%s,sip_invite_call_id=%s,sip_h_X-Poutine-Callback-Attempt=%s,"+
		"poutine_callback_attempt=%s,poutine_voice_observer="+recipientMarker+",ignore_early_media=true,"+
		"originate_timeout=%d,leg_timeout=%d,hangup_after_bridge=true,absolute_codec_string=PCMU,"+
		"poutine_callback_cutoff=%d}sofia/voice-callback-guard/sip:recipient@127.0.0.1:5078 7006 XML voice-callback-qualification",
		scope.Recipient, scope.Recipient, scope.Attempt, scope.Attempt, originateTimeout, legTimeout, scope.Deadline.Unix())
	timeout := time.Duration(originateTimeout+2) * time.Second
	if expected == "" {
		_, err := n.apiWithTimeout(ctx, command, timeout)
		return err
	}
	return n.expectReply(ctx, command, expected, timeout)
}

func (n *Native) AdmitRecipient(ctx context.Context, scope BridgeScope, wire RecipientMessage) error {
	if !n.liveScope(scope) || !n.joined.dispatch.Load() || n.joined.admitting || wire.Kind != "invite" ||
		wire.Attempt != scope.Attempt || wire.Recipient != scope.Recipient || !validBranch(wire.Branch) ||
		wire.CSeq == 0 || wire.CSeq > math.MaxUint32 || !isLowerHex(wire.Digest, 64) ||
		wire.ReceivedAt.Before(n.parked.commit) || !wire.ReceivedAt.Before(scope.Deadline) || !time.Now().Before(scope.Deadline) {
		return errors.New("recipient admission does not match the exact joined wire witness")
	}
	n.joined.admitting = true
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	command := fmt.Sprintf("poutine_callback_guard recipient-admit %s %s %s %s %d %d %s", scope.Attempt,
		n.boot, scope.Recipient, wire.Branch, wire.CSeq, wire.ReceivedAt.UnixMicro(), wire.Digest)
	if err := n.expectReply(ctx, command, "+OK recipient-admitted", 250*time.Millisecond); err != nil {
		return err
	}
	n.joined.admitted = true
	return nil
}

func validBranch(value string) bool {
	const sipToken = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-.!%*_+`'~"
	return len(value) < 128 && strings.HasPrefix(value, "z9hG4bK") && strings.IndexFunc(value, func(c rune) bool {
		return !strings.ContainsRune(sipToken, c)
	}) < 0
}

func (n *Native) expectReply(ctx context.Context, command, expected string, timeout time.Duration) error {
	reply, err := n.apiWithTimeout(ctx, command, timeout)
	if err != nil {
		return err
	}
	if reply != expected {
		return errors.New("native switch rejected the exact callback operation")
	}
	return nil
}

func (e nativeEvent) recipient(scope BridgeScope) bool {
	return e.Channel == scope.Recipient && e.Direction == "outbound" && e.RecipientMarker == recipientMarker &&
		e.CallbackAttempt == scope.Attempt
}

func (e nativeEvent) fact() (NativeFact, error) {
	seq, seqErr := parsePositive(e.Sequence)
	at, atErr := parsePositive(e.At)
	if seqErr != nil || atErr != nil {
		return NativeFact{}, errors.New("native event lacked sequence or timestamp")
	}
	return NativeFact{Sequence: seq, At: time.UnixMicro(at).UTC()}, nil
}

func (n *Native) AwaitRecipientPark(ctx context.Context, scope BridgeScope) error {
	if !n.liveScope(scope) || !n.joined.admitted || n.joined.recipientParkSequence != 0 {
		return errors.New("recipient park witness lacks an exact admitted scope")
	}
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	var answer, park int64
	for range nativeEventLimit {
		e, err := n.nextEvent(ctx)
		if err != nil {
			return err
		}
		if e.Channel == scope.Station || e.First == scope.Station || e.Second == scope.Station ||
			e.First == scope.Recipient || e.Second == scope.Recipient {
			return errors.New("a protected leg changed before recipient Answer and Park")
		}
		if e.Channel != scope.Recipient {
			continue
		}
		sequence, err := parsePositive(e.Sequence)
		if err != nil || !e.recipient(scope) || sequence <= n.parked.parkSequence {
			return errors.New("invalid exact native recipient evidence")
		}
		switch {
		case e.Name == "CHANNEL_ANSWER" && answer == 0:
			answer = sequence
		case e.Name == "CHANNEL_PARK" && park == 0:
			park = sequence
		default:
			return errors.New("recipient reached repeated or unexpected native state before Park")
		}
		if answer > 0 && park > 0 {
			if park <= answer {
				return errors.New("recipient native Park did not follow Answer")
			}
			n.joined.recipientParkSequence = park
			return nil
		}
	}
	return errors.New("native recipient park evidence exceeded the event budget")
}

func (n *Native) RequestBridge(ctx context.Context, scope BridgeScope) error {
	if !n.liveScope(scope) || n.joined.recipientParkSequence == 0 || n.joined.requesting || n.joined.cancelling || !time.Now().Before(scope.Deadline) {
		return errors.New("native bridge request lacks the exact live admitted and parked pair")
	}
	n.joined.requesting = true
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	if err := n.expectReply(ctx, "poutine_callback_guard bridge "+scope.Attempt+" ready", "+OK bridge-queued", nativeAPITimeout); err != nil {
		return err
	}
	n.joined.requested = true
	return nil
}

// CleanupJoinedPair performs disposable exact-channel stops. It records no
// native evidence and does not permit callback settlement.
func (n *Native) CleanupJoinedPair(ctx context.Context, scope BridgeScope) error {
	if !n.liveScope(scope) || n.joined.committed.Sequence == 0 {
		return errors.New("native cleanup lacks an exact committed pair")
	}
	for _, channel := range []string{scope.Station, scope.Recipient} {
		if err := n.cleanupJoinedChannel(ctx, channel); err != nil {
			return err
		}
	}
	return nil
}

func (n *Native) cleanupJoinedChannel(ctx context.Context, channel string) error {
	exists, err := n.api(ctx, "uuid_exists "+channel)
	if err != nil || exists != "true" && exists != "false" {
		return errors.New("could not check the exact disposable recipient channel")
	}
	if exists == "false" {
		return nil
	}
	result, err := n.api(ctx, "uuid_kill "+channel+" NORMAL_CLEARING")
	if err != nil || !strings.HasPrefix(result, "+OK") {
		gone, err := n.api(ctx, "uuid_exists "+channel)
		if err != nil || gone != "false" {
			return errors.New("could not stop the exact disposable recipient channel")
		}
	}
	return nil
}

func (n *Native) AwaitBridge(ctx context.Context, scope BridgeScope) (NativeFact, error) {
	if !n.liveScope(scope) || !n.joined.requested || n.joined.committed.Sequence != 0 {
		return NativeFact{}, errors.New("native bridge witness lacks the exact requested pair")
	}
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	for range nativeEventLimit {
		e, err := n.nextEvent(ctx)
		if err != nil {
			return NativeFact{}, err
		}
		if !e.involves(scope) {
			continue
		}
		fact, err := e.bridgeFact(scope, n.joined.recipientParkSequence, n.parked.commit)
		if err != nil {
			return NativeFact{}, err
		}
		if err := n.expectReply(ctx, "poutine_callback_guard status "+scope.Attempt, "+OK bridge-committed", nativeAPITimeout); err != nil {
			return NativeFact{}, err
		}
		n.joined.committed = fact
		return fact, nil
	}
	return NativeFact{}, errors.New("native bridge commitment evidence exceeded the event budget")
}

func (e nativeEvent) involves(scope BridgeScope) bool {
	return e.Channel == scope.Station || e.Channel == scope.Recipient ||
		e.First == scope.Station || e.Second == scope.Station || e.First == scope.Recipient || e.Second == scope.Recipient ||
		e.BridgeAttempt == scope.Attempt
}

func (e nativeEvent) bridgeFact(scope BridgeScope, parkSequence int64, stationCommit time.Time) (NativeFact, error) {
	sequence, seqErr := parsePositive(e.Sequence)
	commit, commitErr := parsePositive(e.BridgeCommitUTC)
	at := time.UnixMicro(commit).UTC()
	// Event time is cached by FreeSWITCH. Use sequence for event order and the
	// sampled native clock values for both commitments and the original cutoff.
	if e.Name != "CHANNEL_BRIDGE" || e.Channel != scope.Station || !e.matches(scope.Generation, scope.Attempt) ||
		e.First != scope.Station || e.Second != scope.Recipient || e.BridgeAttempt != scope.Attempt ||
		seqErr != nil || commitErr != nil || sequence <= parkSequence || at.Before(stationCommit) || !at.Before(scope.Deadline) {
		return NativeFact{}, errors.New("invalid exact native bridge commitment event")
	}
	return NativeFact{Sequence: sequence, At: at}, nil
}

// AwaitJoinedTerminals reads both existing legs in either receipt order. Only
// exact same-boot evidence following the committed bridge can release them.
func (n *Native) AwaitJoinedTerminals(ctx context.Context, scope BridgeScope) (NativeFact, NativeFact, error) {
	if !n.liveScope(scope) || n.joined.committed.Sequence == 0 || n.parked.channel == "" {
		return NativeFact{}, NativeFact{}, errors.New("native terminal witness lacks a confirmed exact bridge")
	}
	ctx, cancel := context.WithTimeout(ctx, terminalWaitLimit)
	defer cancel()
	var station, recipient NativeFact
	for range nativeEventLimit {
		e, err := n.nextEvent(ctx)
		if err != nil {
			return NativeFact{}, NativeFact{}, err
		}
		if !e.involves(scope) {
			continue
		}
		fact, err := e.fact()
		if err != nil || e.Name != "CHANNEL_HANGUP_COMPLETE" || fact.Sequence <= n.joined.committed.Sequence ||
			fact.At.Before(n.joined.committed.At) || fact.Sequence == station.Sequence || fact.Sequence == recipient.Sequence {
			return NativeFact{}, NativeFact{}, errors.New("unexpected or repeated native evidence after the exact bridge")
		}
		switch {
		case e.Channel == scope.Station && station.Sequence == 0:
			if _, err := n.parked.terminal(e); err != nil {
				return NativeFact{}, NativeFact{}, err
			}
			station = fact
		case e.recipient(scope) && recipient.Sequence == 0:
			recipient = fact
		default:
			return NativeFact{}, NativeFact{}, errors.New("native terminal did not match an unsettled leg of the exact callback")
		}
		if station.Sequence > 0 && recipient.Sequence > 0 {
			if err := n.confirmTerminal(ctx, n.parked); err != nil {
				return NativeFact{}, NativeFact{}, err
			}
			// The native ledger retains the accepted admission after terminal.
			// Only the exact recipient HANGUP_COMPLETE above proves teardown.
			if err := n.expectReply(ctx, "poutine_callback_guard recipient-status "+scope.Attempt, "+OK recipient-admitted", nativeAPITimeout); err != nil {
				return NativeFact{}, NativeFact{}, err
			}
			n.parked = parkedStation{}
			return station, recipient, nil
		}
	}
	return NativeFact{}, NativeFact{}, errors.New("exact native terminal evidence exceeded the event budget")
}
