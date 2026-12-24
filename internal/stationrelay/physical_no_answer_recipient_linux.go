package stationrelay

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const physicalNoAnswerReadLimit = 250 * time.Millisecond

// CapturePhysicalNoAnswerRecipient observes the exact protected B leg from
// before dispatch through its terminal, then confirms the native timer.
func CapturePhysicalNoAnswerRecipient(ctx context.Context, scope PhysicalNoAnswerRecipientScope, password string,
	ready func()) (voicewire.CallbackNoAnswerRecipient, error) {
	return capturePhysicalNoAnswerRecipient(ctx, scope, password, ready, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	})
}

func capturePhysicalNoAnswerRecipient(ctx context.Context, scope PhysicalNoAnswerRecipientScope, password string,
	ready func(), dial nativeDial) (voicewire.CallbackNoAnswerRecipient, error) {
	start := time.Now()
	if !scope.valid(start) || ready == nil {
		return voicewire.CallbackNoAnswerRecipient{}, errors.New("invalid physical no-answer recipient capture scope")
	}
	readyCtx, cancelReady := context.WithDeadline(ctx, start.Add(scope.ReadyUntil.Sub(start)))
	defer cancelReady()
	stream, err := preparePhysicalNoAnswerRecipient(readyCtx, scope.SwitchCore, password, dial)
	if err != nil {
		return voicewire.CallbackNoAnswerRecipient{}, err
	}
	defer stream.Close()
	return stream.Capture(readyCtx, scope, ready)
}

// PreparedPhysicalNoAnswerRecipient holds one authenticated native subscription.
type PreparedPhysicalNoAnswerRecipient struct {
	core   string
	source nativeSource
	conn   net.Conn
	reader *bufio.Reader
	used   atomic.Bool
}

// PreparePhysicalNoAnswerRecipient subscribes before a physical grant is opened.
func PreparePhysicalNoAnswerRecipient(ctx context.Context, core, password string) (*PreparedPhysicalNoAnswerRecipient, error) {
	return preparePhysicalNoAnswerRecipient(ctx, core, password, dialPhysicalAdmission)
}

func preparePhysicalNoAnswerRecipient(ctx context.Context, core, password string, dial nativeDial) (*PreparedPhysicalNoAnswerRecipient, error) {
	if !voicewire.IsUUID(core) || !validHex(password) || ctx.Err() != nil {
		return nil, errors.New("invalid physical no-answer recipient subscription")
	}
	source := nativeSource{password: password, dial: dial}
	setup, cancelSetup := context.WithTimeout(ctx, nativeAPILimit)
	defer cancelSetup()
	conn, reader, err := source.connect(setup)
	if err != nil {
		return nil, err
	}
	stopSetup := context.AfterFunc(setup, func() { _ = conn.Close() })
	boot, err := nativeAPIRequest(setup, conn, reader, "global_getvar core_uuid", 128, nil)
	if err != nil || boot != core ||
		nativeCommand(conn, reader, noAnswerRecipientSubscription+" CHANNEL_PARK", "+OK event listener enabled json") != nil ||
		!stopSetup() || setup.Err() != nil {
		_ = conn.Close()
		return nil, errors.New("physical no-answer recipient witness could not bind the expected native stream")
	}
	return &PreparedPhysicalNoAnswerRecipient{core: core, source: source, conn: conn, reader: reader}, nil
}

func (stream *PreparedPhysicalNoAnswerRecipient) Close() error { return stream.conn.Close() }

// Capture binds the existing subscription once before acknowledging readiness.
func (stream *PreparedPhysicalNoAnswerRecipient) Capture(ctx context.Context, scope PhysicalNoAnswerRecipientScope,
	ready func()) (voicewire.CallbackNoAnswerRecipient, error) {
	start := time.Now()
	if !stream.used.CompareAndSwap(false, true) || ctx.Err() != nil || !scope.valid(start) || scope.SwitchCore != stream.core || ready == nil {
		return voicewire.CallbackNoAnswerRecipient{}, errors.New("invalid physical no-answer recipient capture scope")
	}
	readyCtx, cancelReady := context.WithDeadline(ctx, start.Add(scope.ReadyUntil.Sub(start)))
	defer cancelReady()
	stopReady := context.AfterFunc(readyCtx, func() { _ = stream.Close() })
	defer stopReady()
	ready()

	var progress voicewire.CallbackNoAnswerEvent
	for range eventLimit {
		event, err := readNativeEvent(readyCtx, stream.conn, stream.reader, scope.SwitchCore, decodePhysicalNoAnswerEvent)
		now := time.Now()
		if err != nil || !now.Before(scope.ReadyUntil) {
			return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient event was unavailable before Ready expiry")
		}
		leg := event["Unique-ID"]
		kind := event["Event-Name"]
		if kind == "CHANNEL_BRIDGE" && physicalNoAnswerPairEvent(event, scope) ||
			leg == scope.Station && kind == "CHANNEL_HANGUP_COMPLETE" {
			return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient witness saw a competing Station terminal or Bridge")
		}
		if leg != scope.Recipient && event["variable_poutine_callback_attempt"] != scope.Attempt {
			continue
		}
		if leg != scope.Recipient || event["Call-Direction"] != "outbound" ||
			event["variable_poutine_callback_attempt"] != scope.Attempt ||
			event["variable_poutine_voice_observer"] != custodyRecipientMark ||
			event["variable_poutine_station_attempt"] != "" || event["Poutine-Station-Attempt"] != "" {
			return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient witness saw conflicting native identity")
		}
		seq, seqOK := nativeInteger(event["Event-Sequence"])
		at, atOK := nativeTime(event["Event-Date-Timestamp"])
		if !seqOK || !atOK || at.After(now) || !at.Before(scope.ReadyUntil) {
			return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient witness saw invalid native chronology")
		}
		fact := voicewire.CallbackNoAnswerEvent{Leg: leg, Sequence: uint64(seq), RawAt: at}
		switch kind {
		case "CHANNEL_PROGRESS":
			if progress.Sequence != 0 || event["Answer-State"] == "answered" || event["Answer-State"] == "early" {
				return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient witness saw ambiguous progress")
			}
			progress = fact
		case "CHANNEL_HANGUP_COMPLETE":
			if progress.Sequence == 0 || seq <= int64(progress.Sequence) || event["Hangup-Cause"] != "NO_ANSWER" {
				return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient terminal lacked exact ringing provenance")
			}
			return confirmPhysicalNoAnswerRecipient(ctx, stream.source, scope, progress, fact)
		default:
			return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient witness saw a competing native transition")
		}
	}
	return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient event budget exhausted")
}

func decodePhysicalNoAnswerEvent(body []byte) (nativeEvent, error) {
	return decodeNativeEventTypes(body, true, true)
}

func physicalNoAnswerPairEvent(event nativeEvent, scope PhysicalNoAnswerRecipientScope) bool {
	for _, key := range []string{"Unique-ID", "Other-Leg-Unique-ID", "Bridge-A-Unique-ID", "Bridge-B-Unique-ID"} {
		if leg := event[key]; leg == scope.Station || leg == scope.Recipient {
			return true
		}
	}
	return event["variable_poutine_callback_attempt"] == scope.Attempt ||
		event["variable_poutine_station_attempt"] == scope.Attempt
}

func confirmPhysicalNoAnswerRecipient(ctx context.Context, source nativeSource, scope PhysicalNoAnswerRecipientScope,
	progress, terminal voicewire.CallbackNoAnswerEvent) (voicewire.CallbackNoAnswerRecipient, error) {
	command := "poutine_station_guard " + strings.Join([]string{"physical-no-answer", scope.SwitchCore, scope.Runtime,
		scope.AdapterBoot, scope.Attempt, scope.TokenDigest, scope.Station, scope.Recipient, scope.ReadinessNonce, scope.ReadMAC}, " ")
	deadline := time.Now().Add(physicalNoAnswerReadLimit)
	if scope.OriginalDeadline.Before(deadline) {
		deadline = scope.OriginalDeadline
	}
	verify, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	conn, reader, err := source.connect(verify)
	if err != nil {
		return voicewire.CallbackNoAnswerRecipient{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(verify, func() { _ = conn.Close() })
	defer stop()
	boot, err := nativeAPIRequest(verify, conn, reader, "global_getvar core_uuid", 128, nil)
	if err != nil || boot != scope.SwitchCore {
		return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer readback switched native core")
	}
	for verify.Err() == nil {
		reply, err := nativeAPIRequest(verify, conn, reader, command, 512, nil)
		if err != nil {
			break
		}
		if reply != "-ERR station-physical-no-answer-unconfirmed" {
			at := time.Now().UTC().Truncate(time.Microsecond)
			return parsePhysicalNoAnswerRecipient(reply, scope, progress, terminal, at)
		}
		// The native publisher can deliver the raw terminal before it
		// stores the matching sequence in the readback record.
		select {
		case <-verify.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
	return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer recipient lacked exact native readback")
}

func parsePhysicalNoAnswerRecipient(raw string, scope PhysicalNoAnswerRecipientScope,
	progress, terminal voicewire.CallbackNoAnswerEvent, observedAt time.Time) (voicewire.CallbackNoAnswerRecipient, error) {
	fields := strings.Split(raw, " ")
	if len(fields) != 10 || fields[0] != "+OK" || fields[1] != "station-physical-no-answer" {
		return voicewire.CallbackNoAnswerRecipient{}, errors.New("malformed native physical no-answer readback")
	}
	values := make([]int64, 6)
	for i := range values {
		value, ok := nativeInteger(fields[i+2])
		if !ok || strconv.FormatInt(value, 10) != fields[i+2] {
			return voicewire.CallbackNoAnswerRecipient{}, errors.New("invalid native physical no-answer clock or sequence")
		}
		values[i] = value
	}
	cseq, err := strconv.ParseUint(fields[9], 10, 32)
	receipt := voicewire.CallbackNoAnswerRecipient{
		CallbackNoAnswerScope: scope.CallbackNoAnswerScope, Station: scope.Station, Recipient: scope.Recipient,
		ReadinessNonce: scope.ReadinessNonce, OriginalDeadline: scope.OriginalDeadline, ReadyUntil: scope.ReadyUntil,
		Progress: progress, Terminal: terminal, ObservedAt: observedAt, NativeProgressUTCMicros: values[0],
		NativeProgressMonoMicros: values[1], TimerUTCMicros: values[2], TimerMonoMicros: values[3],
		Branch: fields[8], CSeq: uint32(cseq),
	}
	if err != nil || strconv.FormatUint(cseq, 10) != fields[9] || uint64(values[4]) != terminal.Sequence ||
		values[5] != terminal.RawAt.UnixMicro() || !receipt.Valid() {
		return voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer readback did not match the independently observed recipient terminal")
	}
	return receipt, nil
}
