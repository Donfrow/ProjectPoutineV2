package stationrelay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	nativeAddress      = "127.0.0.1:8021"
	stationContext     = "voice-callback-station"
	commitSubclass     = "poutine::station-answer-commit"
	nativeSubscription = "event json CHANNEL_ANSWER CHANNEL_PARK CHANNEL_BRIDGE CHANNEL_HANGUP_COMPLETE CUSTOM " + commitSubclass
	nativeAPILimit     = 2 * time.Second
	terminalLimit      = 7 * time.Second
	eventLimit         = 128
)

// Scope is the single provisioned station attempt. The MAC authenticates only
// its read-only native station status command.
type Scope struct {
	Tenant     string    `json:"tenant"`
	Attempt    string    `json:"attempt"`
	Runtime    string    `json:"runtime"`
	Core       string    `json:"core"`
	Generation string    `json:"generation"`
	Digest     string    `json:"digest"`
	StatusMAC  string    `json:"statusMac"`
	IssuedAt   time.Time `json:"issuedAt"`
	Deadline   time.Time `json:"deadline"`
}

func (s Scope) Valid() bool {
	return voicewire.IsUUID(s.Tenant) && voicewire.IsUUID(s.Attempt) && voicewire.IsUUID(s.Runtime) &&
		voicewire.IsUUID(s.Core) && voicewire.IsUUID(s.Generation) && validHex(s.Digest) && validHex(s.StatusMAC) &&
		validTimestamp(s.IssuedAt) && validTimestamp(s.Deadline) && s.IssuedAt.Before(s.Deadline)
}

func validTimestamp(at time.Time) bool {
	return at.Year() <= 9999 && at.UnixMicro() > 0 && at.Equal(time.UnixMicro(at.UnixMicro()))
}

func validHex(value string) bool {
	return len(value) == 64 && value != strings.Repeat("0", 64) && strings.IndexFunc(value, func(c rune) bool {
		return (c < '0' || c > '9') && (c < 'a' || c > 'f')
	}) == -1
}

// Fact retains the native event clock and sequence verbatim.
type Fact struct {
	Leg      string    `json:"leg"`
	Sequence int64     `json:"sequence"`
	RawAt    time.Time `json:"rawAt"`
}

// Pair carries the sealed evidence and excludes the native credential, digest
// and signed status command. CommitAt is the separate native Answer clock.
type Pair struct {
	Tenant     string    `json:"tenant"`
	Attempt    string    `json:"attempt"`
	Runtime    string    `json:"runtime"`
	Core       string    `json:"core"`
	Generation string    `json:"generation"`
	Park       Fact      `json:"park"`
	Terminal   Fact      `json:"terminal"`
	CommitAt   time.Time `json:"commitAt"`
}

// Capture opens one fixed passive subscription. ready runs only after the
// intended boot and subscription are confirmed. No reconnect can fill a gap.
func Capture(ctx context.Context, scope Scope, password string, ready func()) (Pair, error) {
	return capture(ctx, scope, password, ready, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	})
}

type nativeDial func(context.Context) (net.Conn, error)

type nativeSource struct {
	scope    Scope
	password string
	dial     nativeDial
}

func capture(ctx context.Context, scope Scope, password string, ready func(), dial nativeDial) (Pair, error) {
	now := time.Now()
	if !scope.Valid() || !validHex(password) || ready == nil || now.Before(scope.IssuedAt) ||
		!now.Before(scope.Deadline) || scope.Deadline.Sub(now) > time.Minute {
		return Pair{}, errors.New("invalid station relay capture configuration")
	}
	source := nativeSource{scope: scope, password: password, dial: dial}
	parkCtx, cancelPark := context.WithDeadline(ctx, scope.Deadline)
	defer cancelPark()
	boot, err := source.api(parkCtx, "global_getvar core_uuid")
	if err != nil || boot != scope.Core {
		return Pair{}, errors.New("station relay could not confirm the configured switch boot")
	}
	setup, cancelSetup := context.WithTimeout(parkCtx, nativeAPILimit)
	conn, reader, err := source.connect(setup)
	if err != nil {
		cancelSetup()
		return Pair{}, err
	}
	defer conn.Close()
	stopSetup := context.AfterFunc(setup, func() { _ = conn.Close() })
	subErr := nativeCommand(conn, reader, nativeSubscription, "+OK event listener enabled json")
	setupExpired := setup.Err() != nil
	stopSetup()
	cancelSetup()
	if subErr != nil || setupExpired {
		return Pair{}, errors.New("station relay could not confirm the fixed native subscription")
	}
	stopCapture := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCapture()
	if parkCtx.Err() != nil {
		return Pair{}, errors.New("station relay capture expired before readiness")
	}
	ready()

	witness := stationWitness{scope: scope, bridged: make(map[string]bool)}
	readCtx := parkCtx
	for range eventLimit {
		event, err := nextNativeEvent(readCtx, conn, reader, scope.Core)
		if err != nil {
			return Pair{}, err
		}
		if err := witness.add(event); err != nil {
			return Pair{}, err
		}
		if witness.terminal.Sequence > 0 {
			if err := source.confirmTerminal(readCtx, witness.leg, witness.commitAt); err != nil {
				return Pair{}, err
			}
			return Pair{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Core: scope.Core,
				Generation: scope.Generation, Park: witness.park, Terminal: witness.terminal, CommitAt: witness.commitAt}, nil
		}
		if !witness.parkConfirmed && witness.park.Sequence > 0 && witness.commitSequence > 0 && witness.answerSequence > 0 {
			status, err := source.status(readCtx)
			if err != nil || !witness.confirmPark(status) || parkCtx.Err() != nil {
				return Pair{}, errors.New("station relay native Park and signed guard status did not agree")
			}
			terminalCtx, cancelTerminal := context.WithTimeout(ctx, terminalLimit)
			defer cancelTerminal()
			readCtx = terminalCtx
		}
	}
	return Pair{}, errors.New("station relay native event budget exhausted")
}

type guardStatus struct {
	state, leg string
	commitAt   time.Time
}

func (n nativeSource) status(ctx context.Context) (guardStatus, error) {
	s := n.scope
	request := "poutine_station_guard status " + strings.Join([]string{s.Core, s.Runtime, s.Generation, s.Attempt,
		s.Digest, "0", "-", s.StatusMAC}, " ")
	response, err := n.api(ctx, request)
	fields := strings.Split(response, " ")
	if err != nil || len(fields) != 5 || fields[0] != "+OK" || fields[1] != "station-status" || !voicewire.IsUUID(fields[3]) {
		return guardStatus{}, errors.New("station relay did not receive exact signed status")
	}
	commit, ok := nativeTime(fields[4])
	if !ok {
		return guardStatus{}, errors.New("station relay signed status lacked a commitment clock")
	}
	return guardStatus{state: fields[2], leg: fields[3], commitAt: commit}, nil
}

func (n nativeSource) confirmTerminal(ctx context.Context, leg string, commitAt time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		s, err := n.status(ctx)
		if err != nil || s.leg != leg || !s.commitAt.Equal(commitAt) {
			return errors.New("station relay native terminal and signed guard status did not agree")
		}
		switch s.state {
		case "terminal":
			return nil
		case "committed", "revoked", "retired":
		default:
			return errors.New("station relay lost the exact native commitment before terminal")
		}
		select {
		case <-ctx.Done():
			return errors.New("station relay signed guard did not confirm terminal")
		case <-ticker.C:
		}
	}
}

type stationWitness struct {
	scope                          Scope
	leg                            string
	bridged                        map[string]bool
	commitSequence, answerSequence int64
	commitAt                       time.Time
	park, terminal                 Fact
	parkConfirmed                  bool
}

func (w *stationWitness) add(e nativeEvent) error {
	leg := e["Unique-ID"]
	matching := e["variable_poutine_station_attempt"] == w.scope.Attempt || e["Poutine-Station-Attempt"] == w.scope.Attempt
	if e["Event-Name"] == "CHANNEL_BRIDGE" {
		for _, channel := range []string{leg, e["Bridge-A-Unique-ID"], e["Bridge-B-Unique-ID"], e["Other-Leg-Unique-ID"]} {
			if voicewire.IsUUID(channel) {
				w.bridged[channel] = true
			}
		}
		if matching || w.bridged[w.leg] {
			return errors.New("station relay observed a bridge touching the protected station")
		}
		return nil
	}
	if !matching && (w.leg == "" || leg != w.leg) {
		return nil
	}
	seq, ok := nativeInteger(e["Event-Sequence"])
	if !ok || !voicewire.IsUUID(leg) || leg == w.scope.Attempt || (w.leg != "" && w.leg != leg) || w.bridged[leg] {
		return errors.New("station relay observed conflicting protected station identity or sequence")
	}
	w.leg = leg
	if e["Event-Name"] == "CUSTOM" {
		at, ok := nativeTime(e["Poutine-Station-Commit-UTC"])
		if w.commitSequence != 0 || e["Event-Subclass"] != commitSubclass || e["Poutine-Station-Attempt"] != w.scope.Attempt ||
			e["Poutine-Station-Generation"] != w.scope.Generation || !ok || !w.inSetup(at) {
			return errors.New("station relay observed conflicting private Answer commitment")
		}
		w.commitSequence, w.commitAt = seq, at
		return nil
	}
	if e["variable_poutine_station_attempt"] != w.scope.Attempt || e["variable_poutine_station_generation"] != w.scope.Generation ||
		e["Caller-Context"] != stationContext || e["Call-Direction"] != "inbound" {
		return errors.New("station relay observed conflicting protected station labels")
	}
	switch e["Event-Name"] {
	case "CHANNEL_ANSWER":
		if w.answerSequence != 0 || e["Answer-State"] != "answered" {
			return errors.New("station relay observed a repeated or unconfirmed native Answer")
		}
		w.answerSequence = seq
	case "CHANNEL_PARK":
		at, ok := nativeTime(e["Event-Date-Timestamp"])
		if w.park.Sequence != 0 || e["Answer-State"] != "answered" || !ok || !w.inSetup(at) {
			return errors.New("station relay observed a repeated or unconfirmed native Park")
		}
		w.park = Fact{Leg: leg, Sequence: seq, RawAt: at}
	case "CHANNEL_HANGUP_COMPLETE":
		at, ok := nativeTime(e["Event-Date-Timestamp"])
		// Cached native UTC can lag the private commit or another event. The
		// original claim lower bound plus same-boot sequence qualifies storage.
		if !w.parkConfirmed || seq <= w.park.Sequence || e["Hangup-Cause"] == "" || !ok ||
			at.Before(w.scope.IssuedAt) || at.After(time.Now()) {
			return errors.New("station relay observed an unqualified native terminal")
		}
		w.terminal = Fact{Leg: leg, Sequence: seq, RawAt: at}
	default:
		return errors.New("station relay observed an unexpected protected station event")
	}
	return nil
}

func (w *stationWitness) inSetup(at time.Time) bool {
	return !at.Before(w.scope.IssuedAt) && at.Before(w.scope.Deadline) && !at.After(time.Now())
}

func (w *stationWitness) confirmPark(status guardStatus) bool {
	w.parkConfirmed = w.commitSequence < w.answerSequence && w.answerSequence < w.park.Sequence &&
		status.state == "committed" && status.leg == w.leg && status.commitAt.Equal(w.commitAt)
	return w.parkConfirmed
}

func nativeInteger(raw string) (int64, bool) {
	value, err := strconv.ParseInt(raw, 10, 64)
	return value, err == nil && value > 0 && strconv.FormatInt(value, 10) == raw
}

func nativeTime(raw string) (time.Time, bool) {
	micros, ok := nativeInteger(raw)
	at := time.UnixMicro(micros).UTC()
	return at, ok && validTimestamp(at)
}

type nativeEvent map[string]string

// Parse each security-relevant field once. Other FreeSWITCH channel data is
// neither interpreted nor copied into the typed result.
func decodeNativeEvent(body []byte) (nativeEvent, error) {
	return decodeNativeEventFields(body, false)
}

func decodeNativeEventFields(body []byte, recipientFields bool) (nativeEvent, error) {
	return decodeNativeEventTypes(body, recipientFields, false)
}

func decodeNativeEventTypes(body []byte, recipientFields, ringing bool) (nativeEvent, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('{') {
		return nil, errors.New("invalid native station event object")
	}
	event := make(nativeEvent)
	duplicateHangupCause := false
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, errors.New("invalid native station event key")
		}
		var collect bool
		switch key {
		case "Event-Name", "Event-Subclass", "Core-UUID", "Unique-ID", "Other-Leg-Unique-ID", "Caller-Context",
			"Call-Direction", "Answer-State", "Hangup-Cause", "Event-Sequence", "Event-Date-Timestamp",
			"variable_poutine_station_attempt", "variable_poutine_station_generation", "Poutine-Station-Attempt",
			"Poutine-Station-Generation", "Poutine-Station-Commit-UTC", "Bridge-A-Unique-ID", "Bridge-B-Unique-ID":
			collect = true
		case "variable_poutine_callback_attempt", "variable_poutine_voice_observer":
			collect = recipientFields
		case "Poutine-Callback-Bridge-Grant", "Poutine-Callback-Bridge-Commit", "Poutine-Callback-Bridge-Commit-UTC-Usec":
			collect = recipientFields
		}
		if collect {
			name := key.(string)
			var value *string
			if decoder.Decode(&value) != nil || value == nil || len(*value) > 128 {
				return nil, fmt.Errorf("invalid native station event field %s", name)
			}
			if previous, exists := event[name]; exists {
				// The HangupComplete builder and channel data each add the cause.
				if name != "Hangup-Cause" || duplicateHangupCause || previous == "" || previous != *value {
					return nil, fmt.Errorf("repeated or conflicting native station event field %s", name)
				}
				duplicateHangupCause = true
			}
			event[name] = *value
		} else {
			var discard json.RawMessage
			if decoder.Decode(&discard) != nil {
				return nil, errors.New("invalid native station event field")
			}
		}
	}
	closeToken, err := decoder.Token()
	if err != nil || closeToken != json.Delim('}') {
		return nil, errors.New("incomplete native station event object")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after native station event")
	}
	if duplicateHangupCause && event["Event-Name"] != "CHANNEL_HANGUP_COMPLETE" {
		return nil, errors.New("repeated Hangup-Cause outside native station HangupComplete")
	}
	switch event["Event-Name"] {
	case "CHANNEL_ANSWER", "CHANNEL_PARK", "CHANNEL_BRIDGE", "CHANNEL_HANGUP_COMPLETE", "CUSTOM":
		return event, nil
	case "CHANNEL_PROGRESS", "CHANNEL_PROGRESS_MEDIA":
		if ringing {
			return event, nil
		}
	}
	return nil, errors.New("unexpected native station event type")
}

func nextNativeEvent(ctx context.Context, conn net.Conn, reader *bufio.Reader, boot string) (nativeEvent, error) {
	return readNativeEvent(ctx, conn, reader, boot, decodeNativeEvent)
}

func readNativeEvent(ctx context.Context, conn net.Conn, reader *bufio.Reader, boot string, decode func([]byte) (nativeEvent, error)) (nativeEvent, error) {
	deadline, _ := ctx.Deadline()
	if ctx.Err() != nil || conn.SetReadDeadline(deadline) != nil {
		return nil, errors.New("station relay native watch exceeded its read deadline")
	}
	frame, err := readNativeFrame(reader)
	if err != nil || frame.kind != "text/event-json" || ctx.Err() != nil {
		return nil, errors.New("station relay native stream ended or delivered an invalid frame")
	}
	event, err := decode(frame.body)
	if err != nil {
		return nil, fmt.Errorf("station relay native event format: %w", err)
	}
	if !voicewire.IsUUID(event["Core-UUID"]) {
		return nil, errors.New("station relay native event lacks a valid Core-UUID")
	}
	if event["Core-UUID"] != boot {
		return nil, errors.New("station relay native event switched boot")
	}
	return event, nil
}

func (n nativeSource) connect(ctx context.Context) (net.Conn, *bufio.Reader, error) {
	conn, err := n.dial(ctx)
	if err != nil {
		return nil, nil, errors.New("station relay could not connect to local FreeSWITCH")
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		_ = conn.Close()
		return nil, nil, errors.New("station relay could not bound native authentication")
	}
	reader := bufio.NewReaderSize(conn, 4096)
	frame, err := readNativeFrame(reader)
	if err != nil || frame.kind != "auth/request" || frame.reply != "" || len(frame.body) != 0 ||
		nativeCommand(conn, reader, "auth "+n.password, "+OK accepted") != nil || ctx.Err() != nil {
		_ = conn.Close()
		return nil, nil, errors.New("station relay native authentication failed")
	}
	return conn, reader, nil
}

func (n nativeSource) api(ctx context.Context, request string) (string, error) {
	return n.apiWithin(ctx, request, nil)
}

func (n nativeSource) apiWithin(ctx context.Context, request string, withinWindow func() bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, nativeAPILimit)
	defer cancel()
	conn, reader, err := n.connect(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return nativeAPIRequest(ctx, conn, reader, request, 128, withinWindow)
}

func nativeAPIRequest(ctx context.Context, conn net.Conn, reader *bufio.Reader, request string,
	maxResponse int, withinWindow func() bool) (string, error) {
	if ctx.Err() != nil || (withinWindow != nil && !withinWindow()) {
		return "", errors.New("station relay native API window closed before its request")
	}
	wire := "api " + request + "\n\n"
	if n, err := io.WriteString(conn, wire); err != nil || n != len(wire) {
		return "", errors.New("station relay could not send the fixed native API request")
	}
	frame, err := readNativeFrame(reader)
	if err != nil || frame.kind != "api/response" || frame.reply != "" || len(frame.body) > maxResponse || ctx.Err() != nil ||
		(withinWindow != nil && !withinWindow()) {
		return "", errors.New("station relay received an invalid native API response")
	}
	response := string(frame.body)
	if line, ok := strings.CutSuffix(response, "\r\n"); ok {
		return line, nil
	}
	return strings.TrimSuffix(response, "\n"), nil
}

func nativeCommand(conn net.Conn, reader *bufio.Reader, request, expectedReply string) error {
	if _, err := io.WriteString(conn, request+"\n\n"); err != nil {
		return errors.New("station relay could not send its fixed native request")
	}
	response, err := readNativeFrame(reader)
	if err != nil || response.kind != "command/reply" || response.reply != expectedReply || len(response.body) != 0 {
		return errors.New("station relay fixed native request refused")
	}
	return nil
}

type nativeFrame struct {
	kind, reply string
	body        []byte
}

func readNativeFrame(reader *bufio.Reader) (nativeFrame, error) {
	var frame nativeFrame
	total, size := 0, 0
	seen := make(map[string]bool)
	for {
		line, err := reader.ReadSlice('\n')
		total += len(line)
		if err != nil || total > 12*1024 {
			return nativeFrame{}, errors.New("invalid native station frame header size")
		}
		clean := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
		if clean == "" {
			break
		}
		name, value, ok := strings.Cut(clean, ":")
		name = strings.ToLower(name)
		if !ok || name == "" || seen[name] || strings.IndexFunc(name, func(c rune) bool {
			return (c < 'a' || c > 'z') && c != '-'
		}) >= 0 {
			return nativeFrame{}, errors.New("invalid or repeated native station frame header")
		}
		seen[name] = true
		value = strings.TrimSpace(value)
		switch name {
		case "content-type":
			frame.kind = value
		case "reply-text":
			frame.reply = value
		case "content-length":
			size, err = strconv.Atoi(value)
			if err != nil || size < 0 || size > 128*1024 || strconv.Itoa(size) != value {
				return nativeFrame{}, errors.New("invalid native station frame body size")
			}
		}
	}
	if frame.kind == "" {
		return nativeFrame{}, errors.New("missing native station frame type")
	}
	if size > 0 {
		frame.body = make([]byte, size)
		if _, err := io.ReadFull(reader, frame.body); err != nil {
			return nativeFrame{}, errors.New("incomplete native station frame")
		}
	}
	return frame, nil
}
