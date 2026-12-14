//go:build linux && amd64 && callbackstationqa

// Package callbackstationqa supplies native station evidence to the disposable
// browser fixture. Its control credentials never leave the trusted process.
package callbackstationqa

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	nativeAddress     = "127.0.0.1:8021"
	nativePath        = "/voice-runtime/"
	nativeContext     = "voice-callback-station"
	commitSubclass    = "poutine::station-answer-commit"
	nativeSubscribe   = "event json CHANNEL_ANSWER CHANNEL_PARK CHANNEL_BRIDGE CHANNEL_HANGUP_COMPLETE CUSTOM " + commitSubclass
	nativeAPITimeout  = 2 * time.Second
	terminalWaitLimit = 7 * time.Second
	nativeEventLimit  = 128
)

// Native owns a single ESL subscription. The fixture consumes native evidence
// in sequence. The one recipient dispatch runs on a separate control connection.
type Native struct {
	password, runtime, boot string
	key                     []byte
	watch                   net.Conn
	reader                  *bufio.Reader
	parked                  parkedStation
	joined                  joinedBridge
}

type parkedStation struct {
	generation, attempt, channel string
	digest                       [32]byte
	commit                       time.Time
	deadline                     time.Time
	parkSequence                 int64
}

func OpenNative(ctx context.Context) (*Native, error) {
	password, passErr := readConfig("transfer-qa-credential", 64)
	keyText, keyErr := readConfig("station-qa-key", 64)
	runtime, runtimeErr := readConfig("station-qa-runtime", 36)
	key, decodeErr := hex.DecodeString(keyText)
	if passErr != nil || keyErr != nil || runtimeErr != nil || decodeErr != nil || !isLowerHex(password, 64) ||
		!isLowerHex(keyText, 64) || !voicewire.IsUUID(runtime) {
		return nil, errors.New("invalid disposable ESL configuration")
	}
	n := &Native{password: password, runtime: runtime, key: key}
	boot, err := n.api(ctx, "global_getvar core_uuid")
	if err != nil || !voicewire.IsUUID(boot) {
		return nil, errors.New("could not identify the disposable switch boot")
	}
	n.boot = boot
	setup, cancel := context.WithTimeout(ctx, nativeAPITimeout)
	defer cancel()
	n.watch, n.reader, err = connect(setup, password)
	if err != nil {
		return nil, err
	}
	if err := command(n.watch, n.reader, nativeSubscribe); err != nil {
		_ = n.Close()
		return nil, errors.New("could not subscribe to disposable station events")
	}
	return n, nil
}

func readConfig(name string, length int) (string, error) {
	file, err := os.Open(nativePath + name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	value, err := io.ReadAll(io.LimitReader(file, int64(length+2)))
	clean := strings.TrimSuffix(string(value), "\n")
	if err != nil || len(clean) != length {
		return "", errors.New("invalid native fixture credential length")
	}
	return clean, nil
}

func isLowerHex(s string, size int) bool {
	return len(s) == size && strings.IndexFunc(s, func(c rune) bool {
		return (c < '0' || c > '9') && (c < 'a' || c > 'f')
	}) < 0
}

func (n *Native) Boot() string { return n.boot }

func (n *Native) Close() error { return n.watch.Close() }

func (n *Native) OpenGeneration(ctx context.Context, generation string) error {
	return n.mutate(ctx, "open", generation, "", [32]byte{}, time.Time{}, "-")
}

func (n *Native) Arm(ctx context.Context, generation, attempt string, digest [32]byte, deadline time.Time, mode string) error {
	if deadline.UnixMicro() <= time.Now().UnixMicro() || mode != "ready" && mode != "hold" {
		return errors.New("invalid protected station arm deadline or mode")
	}
	return n.mutate(ctx, "arm", generation, attempt, digest, deadline, mode)
}

func (n *Native) Revoke(ctx context.Context, generation, attempt string, digest [32]byte) error {
	return n.mutate(ctx, "revoke", generation, attempt, digest, time.Time{}, "-")
}

func (n *Native) Retire(ctx context.Context, generation string) error {
	return n.mutate(ctx, "retire", generation, "", [32]byte{}, time.Time{}, "-")
}

func (n *Native) mutate(ctx context.Context, action, generation, attempt string, digest [32]byte, deadline time.Time, mode string) error {
	reply, err := n.control(ctx, action, generation, attempt, digest, deadline, mode)
	if err != nil {
		return err
	}
	if reply != "+OK station-ok" && (action != "revoke" || reply != "+OK station-after-commit") {
		return errors.New("native station guard rejected the requested transition")
	}
	return nil
}

func (n *Native) control(ctx context.Context, action, generation, attempt string, digest [32]byte, deadline time.Time, mode string) (string, error) {
	if !voicewire.IsUUID(generation) {
		return "", errors.New("invalid protected station generation")
	}
	digestText, cutoff := "-", "0"
	if action == "open" || action == "retire" {
		attempt = "-"
	} else {
		if !voicewire.IsUUID(attempt) || digest == ([32]byte{}) {
			return "", errors.New("invalid protected station attempt scope")
		}
		digestText = hex.EncodeToString(digest[:])
	}
	if action == "arm" || action == "join-bridge" {
		cutoff = strconv.FormatInt(deadline.UnixMicro(), 10)
	}
	args := strings.Join([]string{action, n.boot, n.runtime, generation, attempt, digestText, cutoff, mode}, " ")
	mac := hmac.New(sha256.New, n.key)
	_, _ = io.WriteString(mac, "station-v2 "+args)
	return n.api(ctx, "poutine_station_guard "+args+" "+hex.EncodeToString(mac.Sum(nil)))
}

type guardStatus struct {
	state, channel string
	commit         time.Time
}

func (n *Native) status(ctx context.Context, generation, attempt string, digest [32]byte) (guardStatus, error) {
	reply, err := n.control(ctx, "status", generation, attempt, digest, time.Time{}, "-")
	if err != nil {
		return guardStatus{}, err
	}
	parts := strings.Fields(reply)
	if len(parts) != 5 || parts[0] != "+OK" || parts[1] != "station-status" || !voicewire.IsUUID(parts[3]) {
		return guardStatus{}, errors.New("native station status lacks exact channel evidence")
	}
	commit, err := parsePositive(parts[4])
	if err != nil {
		return guardStatus{}, errors.New("native station status lacks commitment time")
	}
	return guardStatus{state: parts[2], channel: parts[3], commit: time.UnixMicro(commit).UTC()}, nil
}

type nativeEvent struct {
	Name            string `json:"Event-Name"`
	Subclass        string `json:"Event-Subclass"`
	Boot            string `json:"Core-UUID"`
	Channel         string `json:"Unique-ID"`
	Context         string `json:"Caller-Context"`
	Answer          string `json:"Answer-State"`
	Cause           string `json:"Hangup-Cause"`
	Sequence        string `json:"Event-Sequence"`
	At              string `json:"Event-Date-Timestamp"`
	Attempt         string `json:"variable_poutine_station_attempt"`
	Generation      string `json:"variable_poutine_station_generation"`
	Commit          string `json:"Poutine-Station-Attempt"`
	CommitGen       string `json:"Poutine-Station-Generation"`
	CommitUTC       string `json:"Poutine-Station-Commit-UTC"`
	Direction       string `json:"Call-Direction"`
	RecipientMarker string `json:"variable_poutine_voice_observer"`
	CallbackAttempt string `json:"variable_poutine_callback_attempt"`
	First           string `json:"Bridge-A-Unique-ID"`
	Second          string `json:"Bridge-B-Unique-ID"`
	BridgeAttempt   string `json:"Poutine-Callback-Bridge-Commit"`
	BridgeCommitUTC string `json:"Poutine-Callback-Bridge-Commit-UTC-Usec"`
}

func (e nativeEvent) matches(generation, attempt string) bool {
	if e.Name == "CUSTOM" {
		return e.Subclass == commitSubclass && e.Commit == attempt && e.CommitGen == generation
	}
	return e.Attempt == attempt && e.Generation == generation
}

func parsePositive(raw string) (int64, error) {
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 || strconv.FormatInt(value, 10) != raw {
		return 0, errors.New("invalid native evidence integer")
	}
	return value, nil
}

type parkEvidence struct {
	channel, commitUTC string
	seen               map[string]int64
}

func (p *parkEvidence) add(e nativeEvent) error {
	sequence, err := parsePositive(e.Sequence)
	if err != nil || !voicewire.IsUUID(e.Channel) || p.seen[e.Name] != 0 || p.channel != "" && p.channel != e.Channel {
		return errors.New("invalid or repeated exact native station event")
	}
	switch e.Name {
	case "CUSTOM":
		p.commitUTC = e.CommitUTC
	case "CHANNEL_ANSWER", "CHANNEL_PARK":
		if e.Context != nativeContext || e.Answer != "answered" {
			return errors.New("native station did not enter the exact answered context")
		}
	default:
		return errors.New("native station terminated before Park could be proved")
	}
	p.channel = e.Channel
	p.seen[e.Name] = sequence
	return nil
}

func (p *parkEvidence) confirms(status guardStatus, deadline time.Time) bool {
	return len(p.seen) == 3 && p.seen["CUSTOM"] < p.seen["CHANNEL_ANSWER"] && p.seen["CHANNEL_ANSWER"] < p.seen["CHANNEL_PARK"] &&
		status.state == "committed" && p.channel == status.channel && status.commit.Before(deadline) &&
		p.commitUTC == strconv.FormatInt(status.commit.UnixMicro(), 10)
}

func (n *Native) AwaitPark(ctx context.Context, generation, attempt string, digest [32]byte, deadline time.Time) (string, error) {
	if n.parked.channel != "" || !voicewire.IsUUID(generation) || !voicewire.IsUUID(attempt) || digest == ([32]byte{}) {
		return "", errors.New("invalid protected Park witness scope")
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	p := parkEvidence{seen: make(map[string]int64, 3)}
	for range nativeEventLimit {
		e, err := n.nextEvent(ctx)
		if err != nil {
			return "", err
		}
		if !e.matches(generation, attempt) {
			continue
		}
		if err := p.add(e); err != nil {
			return "", err
		}
		if len(p.seen) == 3 {
			status, err := n.status(ctx, generation, attempt, digest)
			if err != nil || !p.confirms(status, deadline) {
				return "", errors.New("exact native Park and station guard evidence did not agree")
			}
			n.parked = parkedStation{generation: generation, attempt: attempt, channel: p.channel, digest: digest,
				commit: status.commit, deadline: deadline, parkSequence: p.seen["CHANNEL_PARK"]}
			return p.channel, nil
		}
	}
	return "", errors.New("protected station Park evidence exceeded the event budget")
}

func (n *Native) AwaitTerminal(ctx context.Context, generation, attempt, channel string, digest [32]byte) (time.Time, error) {
	p := n.parked
	if n.joined.scope.Attempt != "" || p.channel == "" || p.channel != channel || p.generation != generation || p.attempt != attempt || p.digest != digest {
		return time.Time{}, errors.New("terminal witness does not identify the verified Park")
	}
	ctx, cancel := context.WithTimeout(ctx, terminalWaitLimit)
	defer cancel()
	for range nativeEventLimit {
		e, err := n.nextEvent(ctx)
		if err != nil {
			return time.Time{}, err
		}
		if !e.matches(generation, attempt) && e.Channel != channel {
			continue
		}
		at, err := p.terminal(e)
		if err != nil {
			return time.Time{}, err
		}
		if err := n.confirmTerminal(ctx, p); err != nil {
			return time.Time{}, err
		}
		n.parked = parkedStation{}
		return at, nil
	}
	return time.Time{}, errors.New("protected station terminal evidence exceeded the event budget")
}

func (n *Native) confirmTerminal(ctx context.Context, p parkedStation) error {
	// The event and the guard may become visible through different ESL reads.
	// Retry only while the exact committed channel still awaits the guard hook.
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := n.status(ctx, p.generation, p.attempt, p.digest)
		if err != nil || status.channel != p.channel || !status.commit.Equal(p.commit) {
			return errors.New("exact native terminal event and station guard evidence did not agree")
		}
		if status.state == "terminal" {
			return nil
		}
		if status.state != "committed" && status.state != "revoked" && status.state != "retired" {
			return errors.New("native station guard lost the exact committed state")
		}
		select {
		case <-ctx.Done():
			return errors.New("native station guard did not confirm exact terminal")
		case <-ticker.C:
		}
	}
}

func (p parkedStation) terminal(e nativeEvent) (time.Time, error) {
	sequence, seqErr := parsePositive(e.Sequence)
	atMicros, timeErr := parsePositive(e.At)
	at := time.UnixMicro(atMicros).UTC()
	if e.Name != "CHANNEL_HANGUP_COMPLETE" || !e.matches(p.generation, p.attempt) || e.Channel != p.channel ||
		e.Context != nativeContext || seqErr != nil || timeErr != nil || sequence <= p.parkSequence || at.Before(p.commit) {
		return time.Time{}, errors.New("invalid exact native terminal event")
	}
	return at, nil
}

func (n *Native) nextEvent(ctx context.Context) (nativeEvent, error) {
	if err := ctx.Err(); err != nil {
		return nativeEvent{}, err
	}
	deadline, _ := ctx.Deadline()
	if err := n.watch.SetReadDeadline(deadline); err != nil {
		return nativeEvent{}, errors.New("could not bound native station event read")
	}
	stop := context.AfterFunc(ctx, func() { _ = n.Close() })
	defer stop()
	frame, err := readFrame(n.reader)
	if err != nil || frame.kind != "text/event-json" || ctx.Err() != nil {
		_ = n.Close()
		return nativeEvent{}, errors.New("native station event stream failed")
	}
	var event nativeEvent
	if json.Unmarshal(frame.body, &event) != nil || event.Boot != n.boot {
		_ = n.Close()
		return nativeEvent{}, errors.New("native station event stream changed boot or format")
	}
	return event, nil
}

func (n *Native) api(ctx context.Context, request string) (string, error) {
	return n.apiWithTimeout(ctx, request, nativeAPITimeout)
}

func (n *Native) apiWithTimeout(ctx context.Context, request string, limit time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	conn, reader, err := connect(ctx, n.password)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if _, err := io.WriteString(conn, "api "+request+"\n\n"); err != nil {
		return "", errors.New("could not send native station command")
	}
	frame, err := readFrame(reader)
	if err != nil || frame.kind != "api/response" || len(frame.body) > 128 || ctx.Err() != nil {
		return "", errors.New("invalid native station command response")
	}
	return strings.TrimSpace(string(frame.body)), nil
}

func connect(ctx context.Context, password string) (net.Conn, *bufio.Reader, error) {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp4", nativeAddress)
	if err != nil {
		return nil, nil, errors.New("could not connect to disposable ESL")
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		_ = conn.Close()
		return nil, nil, errors.New("could not bound disposable ESL authentication")
	}
	reader := bufio.NewReaderSize(conn, 4096)
	frame, err := readFrame(reader)
	if err != nil || frame.kind != "auth/request" || len(frame.body) != 0 || command(conn, reader, "auth "+password) != nil {
		_ = conn.Close()
		return nil, nil, errors.New("disposable ESL authentication failed")
	}
	return conn, reader, nil
}

func command(conn net.Conn, reader *bufio.Reader, request string) error {
	if _, err := io.WriteString(conn, request+"\n\n"); err != nil {
		return errors.New("could not send ESL command")
	}
	frame, err := readFrame(reader)
	if err != nil || frame.kind != "command/reply" || len(frame.body) != 0 ||
		frame.reply != "+OK" && !strings.HasPrefix(frame.reply, "+OK ") {
		return errors.New("ESL command refused")
	}
	return nil
}

type eslFrame struct {
	kind, reply string
	body        []byte
}

func readFrame(reader *bufio.Reader) (eslFrame, error) {
	var frame eslFrame
	var total, size int
	seen := make(map[string]bool, 4)
	for {
		line, err := reader.ReadSlice('\n')
		total += len(line)
		if err != nil || total > 12*1024 {
			return eslFrame{}, errors.New("invalid ESL frame header size")
		}
		lineText := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
		if lineText == "" {
			break
		}
		name, value, ok := strings.Cut(lineText, ":")
		name = strings.ToLower(name)
		if !ok || name == "" || seen[name] {
			return eslFrame{}, errors.New("missing or repeated ESL frame header")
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
				return eslFrame{}, errors.New("invalid ESL frame length")
			}
		}
	}
	if frame.kind == "" {
		return eslFrame{}, errors.New("missing ESL frame type")
	}
	if size > 0 {
		frame.body = make([]byte, size)
		if _, err := io.ReadFull(reader, frame.body); err != nil {
			return eslFrame{}, errors.New("incomplete ESL frame body")
		}
	}
	return frame, nil
}
