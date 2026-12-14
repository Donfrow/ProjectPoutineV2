//go:build linux && amd64

package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	stationQualificationPort = 5074
	stationWitnessSIPPort    = 5076
	stationWitnessRTPPort    = 5080
	stationCapabilityHeader  = "X-Poutine-Station-Capability"
)

type stationQualification struct {
	ctx                     context.Context
	password, boot, runtime string
	key                     []byte
	sip, rtp                *net.UDPConn
	events                  <-chan stationQualificationEvent
}

type stationQualificationEvent struct {
	Name            string `json:"Event-Name"`
	Subclass        string `json:"Event-Subclass"`
	Boot            string `json:"Core-UUID"`
	Channel         string `json:"Unique-ID"`
	Context         string `json:"Caller-Context"`
	Answer          string `json:"Answer-State"`
	Sequence        string `json:"Event-Sequence"`
	Attempt         string `json:"variable_poutine_station_attempt"`
	Generation      string `json:"variable_poutine_station_generation"`
	Commit          string `json:"Poutine-Station-Attempt"`
	CommitGen       string `json:"Poutine-Station-Generation"`
	CommitUTC       string `json:"Poutine-Station-Commit-UTC"`
	CallbackAttempt string `json:"variable_poutine_callback_attempt"`
	Observer        string `json:"variable_poutine_voice_observer"`
	Direction       string `json:"Call-Direction"`
	Raw             []byte `json:"-"`
}

type stationPermitWitness struct {
	generation, attempt, raw, digest string
	cutoff                           time.Time
}

func TestNativeCallbackStationQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_QA") != "1" {
		t.Skip("requires the disposable protected V2 station")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	t.Cleanup(cancel)
	q := newStationQualification(t, ctx)
	generation := qaCallbackUUID(t)
	q.requireOK(t, q.control(t, "open", q.boot, stationPermitWitness{generation: generation}, "-"))

	if !t.Run("exact answer and park with one commitment", func(t *testing.T) {
		permit := q.arm(t, generation, 6*time.Second, "ready")
		q.provePositive(t, permit, true, true)
		q.denyNewInvite(t, permit.raw, stationQualificationPort, permit.header())
	}) {
		return
	}
	if !t.Run("silent protected station processes BYE", func(t *testing.T) {
		qaWait(t, q.ctx, 350*time.Millisecond)
		permit := q.arm(t, generation, 6*time.Second, "ready")
		q.provePositive(t, permit, false, false)
		q.assertNoRTP(t)
	}) {
		return
	}
	if !t.Run("silent protected station times out without peer BYE", func(t *testing.T) {
		qaWait(t, q.ctx, 350*time.Millisecond)
		permit := q.arm(t, generation, 6*time.Second, "ready")
		call := q.establish(t, permit, false)
		start := time.Now()
		q.awaitTerminalEventWithin(t, permit, call.status.channel, 7*time.Second)
		elapsed := time.Since(start)
		if elapsed < 3500*time.Millisecond || elapsed > 7*time.Second {
			t.Fatalf("silent station did not honor its fixed park interval: %s", elapsed.Round(time.Millisecond))
		}
		q.requireTerminal(t, permit, call.status)
		q.assertNoAnswerEvents(t, permit.raw, 100*time.Millisecond)
		q.assertNoRTP(t)
		t.Logf("silent park reached exact terminal without peer BYE or RTP in %s", elapsed.Round(time.Millisecond))
	}) {
		return
	}

	var retired stationPermitWitness
	for _, item := range []struct{ name, verb string }{
		{"explicit revoke before Answer", "revoke"},
		{"peer CANCEL before Answer", "cancel"},
		{"expiry after prepare", "expire"},
		{"retired generation before Answer", "retire"},
	} {
		if !t.Run(item.name, func(t *testing.T) {
			qaWait(t, q.ctx, 350*time.Millisecond)
			permit := q.arm(t, generation, 3*time.Second, "hold")
			dialog := newStationDialog(t, stationQualificationPort, permit.header())
			q.writeSIP(t, dialog, dialog.invite())
			status := q.awaitState(t, permit, "waiting", 1400*time.Millisecond)
			if status.channel == "" || !status.commit.IsZero() {
				t.Fatal("native pre-commit barrier omitted its prepared channel")
			}
			switch item.verb {
			case "revoke":
				q.requireOK(t, q.control(t, "revoke", q.boot, permit, "-"))
			case "cancel":
				q.writeSIP(t, dialog, dialog.request("CANCEL", dialog.target, dialog.branch, dialog.to, 1, "", ""))
				if reply := q.final(t, dialog, "CANCEL", dialog.branch, 1, time.Second); reply.code != 200 {
					t.Fatalf("matched precommit CANCEL got SIP %d", reply.code)
				}
				terminal := q.awaitState(t, permit, "terminal", time.Second)
				if terminal.channel != status.channel || !terminal.commit.IsZero() || !time.Now().Before(permit.cutoff) {
					t.Fatal("matched CANCEL did not terminate the prepared channel before the cutoff")
				}
			case "expire":
				qaWait(t, q.ctx, time.Until(permit.cutoff)+45*time.Millisecond)
			case "retire":
				retired = permit
				q.requireOK(t, q.control(t, "retire", q.boot, stationPermitWitness{generation: generation}, "-"))
			}
			q.requireOK(t, q.control(t, "release", q.boot, permit, "-"))
			q.assertRejected(t, dialog)
			q.awaitTerminalEvent(t, permit, status.channel)
			q.assertNoAnswerEvents(t, permit.raw, 100*time.Millisecond)
			q.assertNoRTP(t)
		}) {
			return
		}
	}

	t.Run("invalid authority and retired generation cannot affect a fresh station", func(t *testing.T) {
		qaWait(t, q.ctx, 350*time.Millisecond)
		fresh := qaCallbackUUID(t)
		if reply := q.control(t, "open", qaCallbackUUID(t), stationPermitWitness{generation: fresh}, "-"); !strings.HasPrefix(reply, "-ERR") {
			t.Fatal("correct MAC for a different switch boot opened a generation")
		}
		q.requireOK(t, q.control(t, "open", q.boot, stationPermitWitness{generation: fresh}, "-"))
		q.denyNewInvite(t, retired.raw, stationQualificationPort, retired.header())
		permit := q.arm(t, fresh, 9*time.Second, "ready")
		command := q.controlCommand("revoke", q.boot, permit, "-")
		last := byte('0')
		if command[len(command)-1] == last {
			last = '1'
		}
		if reply := q.api(t, command[:len(command)-1]+string(last)); !strings.HasPrefix(reply, "-ERR") {
			t.Fatal("invalid HMAC changed an armed station permit")
		}
		q.denyNewInvite(t, permit.raw, stationQualificationPort, "")
		wrong := newStationPermitWitness(t, fresh)
		q.denyNewInvite(t, wrong.raw, stationQualificationPort, permit.generation+"."+permit.attempt+"."+wrong.raw)
		qaWait(t, q.ctx, 350*time.Millisecond)
		q.denyNewInvite(t, permit.raw, 5060, permit.header())
		q.awaitState(t, permit, "armed", time.Second)
		qaWait(t, q.ctx, 350*time.Millisecond)
		q.provePositive(t, permit, false, true)
		q.requireOK(t, q.control(t, "retire", q.boot, stationPermitWitness{generation: fresh}, "-"))
	})
}

type stationConfirmedDialog struct {
	dialog     stationQualificationDialog
	to, target string
	mediaPort  int
	status     stationGuardStatus
}

func (q *stationQualification) establish(t *testing.T, permit stationPermitWitness, replay bool) stationConfirmedDialog {
	t.Helper()
	dialog := newStationDialog(t, stationQualificationPort, permit.header())
	q.writeSIP(t, dialog, dialog.invite())
	answered := q.final(t, dialog, "INVITE", dialog.branch, 1, 3*time.Second)
	if answered.code != 200 || qaCallbackSIPParameter(answered.to, "tag") == "" {
		t.Fatalf("protected initial INVITE got SIP %d without an accepted dialog", answered.code)
	}
	mediaPort, err := qaCallbackOfferPort(answered.body)
	if err != nil {
		t.Fatal(err)
	}
	target := stationResponseTarget(t, answered.contact)
	if replay {
		q.writeSIP(t, dialog, dialog.invite())
		// Sofia may retransmit its cached SIP 200 for this same transaction.
		duplicate := q.final(t, dialog, "INVITE", dialog.branch, 1, 450*time.Millisecond)
		if duplicate.code != 0 && (duplicate.code != 200 || duplicate.to != answered.to) {
			t.Fatalf("exact transaction replay changed the initial result to %d", duplicate.code)
		}
	}
	q.writeSIP(t, dialog, dialog.request("ACK", target, qaCallbackUUID(t), answered.to, 1, "", ""))
	status := q.awaitState(t, permit, "committed", time.Second)
	if status.commit.IsZero() || !status.commit.Before(permit.cutoff) || status.channel == "" {
		t.Fatal("native commitment lacks exact channel or preceded cutoff proof")
	}
	q.requirePositiveEvents(t, permit, status)
	q.assertNoAnswerEvents(t, permit.raw, 120*time.Millisecond)
	return stationConfirmedDialog{dialog: dialog, to: answered.to, target: target, mediaPort: mediaPort, status: status}
}

func (q *stationQualification) provePositive(t *testing.T, permit stationPermitWitness, replay, withMedia bool) {
	t.Helper()
	call := q.establish(t, permit, replay)
	if withMedia {
		mediaCtx, stopMedia := context.WithCancel(q.ctx)
		media := qaTransferLeg{rtp: q.rtp, peer: stationLoopback(call.mediaPort), seed: sha256.Sum256([]byte{81})}
		mediaDone := make(chan struct{})
		go func() {
			defer close(mediaDone)
			media.send(mediaCtx)
		}()
		defer func() { stopMedia(); <-mediaDone }()
		qaWait(t, q.ctx, 80*time.Millisecond)
	}
	start := time.Now()
	byeBranch := qaCallbackUUID(t)
	bye := call.dialog.request("BYE", call.target, byeBranch, call.to, 2, "", "")
	q.writeSIP(t, call.dialog, bye)
	reply := q.final(t, call.dialog, "BYE", byeBranch, 2, 450*time.Millisecond)
	if reply.code == 0 {
		q.writeSIP(t, call.dialog, bye)
		reply = q.final(t, call.dialog, "BYE", byeBranch, 2, 750*time.Millisecond)
	}
	if reply.code != 200 || qaCallbackSIPParameter(reply.to, "tag") != qaCallbackSIPParameter(call.to, "tag") {
		t.Fatalf("SIP terminal BYE got %d or the wrong dialog identity; receiver state %q", reply.code,
			q.control(t, "status", q.boot, permit, "-"))
	}
	q.requireTerminal(t, permit, call.status)
	q.awaitTerminalEvent(t, permit, call.status.channel)
	elapsed := time.Since(start)
	if !withMedia {
		if elapsed > 1500*time.Millisecond {
			t.Fatal("silent station did not terminate within the verified BYE window")
		}
		t.Logf("silent station confirmed matched peer BYE and exact native terminal in %s", elapsed.Round(time.Millisecond))
	}
}

func (q *stationQualification) requireTerminal(t *testing.T, permit stationPermitWitness, status stationGuardStatus) {
	t.Helper()
	terminal := q.awaitState(t, permit, "terminal", time.Second)
	if terminal != (stationGuardStatus{state: "terminal", channel: status.channel, commit: status.commit}) {
		t.Fatal("terminal did not match the exact committed native channel")
	}
}

func stationResponseTarget(t *testing.T, header string) string {
	t.Helper()
	_, value, bracket := strings.Cut(header, "<")
	if bracket {
		var after string
		value, after, bracket = strings.Cut(value, ">")
		if !bracket || strings.TrimSpace(after) != "" {
			t.Fatal("invalid protected station Contact")
		}
	} else {
		value = header
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "sip" || parsed.RawQuery != "" || parsed.Fragment != "" {
		t.Fatal("invalid protected station Contact URI")
	}
	user, endpoint, ok := strings.Cut(parsed.Opaque, "@")
	if !ok || user == "" || (endpoint != "127.0.0.1:5074" && endpoint != "127.0.0.1:5074;transport=udp") {
		t.Fatal("protected station Contact did not stay on the fixed loopback profile")
	}
	return value
}

func newStationQualification(t *testing.T, ctx context.Context) *stationQualification {
	t.Helper()
	q := openStationControl(t, ctx)
	var err error
	q.sip, err = net.ListenUDP("udp4", stationLoopback(stationWitnessSIPPort))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.sip.Close() })
	q.rtp, err = net.ListenUDP("udp4", stationLoopback(stationWitnessRTPPort))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.rtp.Close() })
	return q
}

func openStationControl(t *testing.T, ctx context.Context) *stationQualification {
	t.Helper()
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	keyText, keyErr := os.ReadFile("/voice-runtime/station-qa-key")
	key, decodeErr := hex.DecodeString(strings.TrimSpace(string(keyText)))
	runtimeText, runtimeErr := os.ReadFile("/voice-runtime/station-qa-runtime")
	runtime := strings.TrimSpace(string(runtimeText))
	if keyErr != nil || decodeErr != nil || len(key) != 32 || runtimeErr != nil || !eslUUID(runtime) {
		t.Fatal("missing test-only station control identity")
	}
	q := &stationQualification{ctx: ctx, password: password, key: key, runtime: runtime}
	q.boot = q.api(t, "global_getvar core_uuid")
	if !eslUUID(q.boot) {
		t.Fatal("could not witness the exact switch boot")
	}
	q.events = stationQualificationEvents(t, ctx, password)
	return q
}

func stationLoopback(port int) *net.UDPAddr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}

func (q *stationQualification) api(t *testing.T, command string) string {
	t.Helper()
	conn, reader, err := qaESL(q.ctx, q.password)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	result, err := boundedESLAPI(conn, reader, command)
	if err != nil {
		t.Fatalf("disposable station API failed: %v", err)
	}
	return result
}

func (q *stationQualification) control(t *testing.T, verb, boot string, permit stationPermitWitness, mode string) string {
	t.Helper()
	return q.api(t, q.controlCommand(verb, boot, permit, mode))
}

func (q *stationQualification) controlCommand(verb, boot string, permit stationPermitWitness, mode string) string {
	attempt, digest, cutoff := permit.attempt, permit.digest, "0"
	if attempt == "" {
		attempt, digest = "-", "-"
	}
	if verb == "arm" {
		cutoff = strconv.FormatInt(permit.cutoff.UnixMicro(), 10)
	}
	args := strings.Join([]string{verb, boot, q.runtime, permit.generation, attempt, digest, cutoff, mode}, " ")
	mac := hmac.New(sha256.New, q.key)
	_, _ = mac.Write([]byte("station-v2 " + args))
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}

func (q *stationQualification) requireOK(t *testing.T, reply string) {
	t.Helper()
	if !strings.HasPrefix(reply, "+OK ") {
		t.Fatalf("native station control failed: %q", reply)
	}
}

func newStationPermitWitness(t *testing.T, generation string) stationPermitWitness {
	t.Helper()
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		t.Fatal(err)
	}
	raw := hex.EncodeToString(token[:])
	digest := sha256.Sum256([]byte(raw))
	return stationPermitWitness{generation: generation, attempt: qaCallbackUUID(t), raw: raw, digest: hex.EncodeToString(digest[:])}
}

func (q *stationQualification) arm(t *testing.T, generation string, ttl time.Duration, mode string) stationPermitWitness {
	t.Helper()
	permit := newStationPermitWitness(t, generation)
	permit.cutoff = time.Now().Add(ttl).Truncate(time.Microsecond)
	q.requireOK(t, q.control(t, "arm", q.boot, permit, mode))
	return permit
}

func (p stationPermitWitness) header() string { return p.generation + "." + p.attempt + "." + p.raw }

type stationGuardStatus struct {
	state, channel string
	commit         time.Time
}

func (q *stationQualification) awaitState(t *testing.T, permit stationPermitWitness, want string, wait time.Duration) stationGuardStatus {
	t.Helper()
	until := time.Now().Add(wait)
	for time.Now().Before(until) {
		parts := strings.Fields(q.control(t, "status", q.boot, permit, "-"))
		if len(parts) != 5 || parts[0] != "+OK" || parts[1] != "station-status" {
			t.Fatal("invalid signed station status response")
		}
		if parts[2] == want {
			value := stationGuardStatus{state: want}
			if parts[3] != "-" {
				if !eslUUID(parts[3]) {
					t.Fatal("station status returned an invalid native channel")
				}
				value.channel = parts[3]
			}
			micros, err := strconv.ParseInt(parts[4], 10, 64)
			if err != nil || micros < 0 {
				t.Fatal("station status returned an invalid commitment timestamp")
			}
			if micros > 0 {
				value.commit = time.UnixMicro(micros)
			}
			return value
		}
		qaWait(t, q.ctx, 25*time.Millisecond)
	}
	t.Fatalf("native station did not reach %s", want)
	return stationGuardStatus{}
}

func stationQualificationEvents(t *testing.T, ctx context.Context, password string) <-chan stationQualificationEvent {
	t.Helper()
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if eslCommand(conn, reader, "event json CHANNEL_ANSWER CHANNEL_PARK CHANNEL_HANGUP_COMPLETE CUSTOM poutine::station-answer-commit\n\n") != nil ||
		conn.SetDeadline(time.Time{}) != nil {
		t.Fatal("could not subscribe to disposable protected station events")
	}
	events := make(chan stationQualificationEvent, 32)
	go func() {
		defer close(events)
		for {
			frame, err := readESLFrame(reader)
			if err != nil || frame.contentType != "text/event-json" {
				return
			}
			var event stationQualificationEvent
			if json.Unmarshal(frame.body, &event) != nil {
				return
			}
			event.Raw = frame.body
			select {
			case events <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	return events
}

func (q *stationQualification) event(t *testing.T, raw string, until time.Time) (stationQualificationEvent, bool) {
	t.Helper()
	select {
	case e, ok := <-q.events:
		if !ok || e.Boot != q.boot {
			t.Fatal("native station event stream ended or changed boot")
		}
		if strings.Contains(string(e.Raw), raw) {
			t.Fatal("station capability leaked into a native event")
		}
		return e, true
	case <-time.After(time.Until(until)):
		return stationQualificationEvent{}, false
	case <-q.ctx.Done():
		t.Fatal(q.ctx.Err())
		return stationQualificationEvent{}, false
	}
}

func (q *stationQualification) requirePositiveEvents(t *testing.T, permit stationPermitWitness, status stationGuardStatus) {
	t.Helper()
	seen := make(map[string]int64, 3)
	until := time.Now().Add(1600 * time.Millisecond)
	for len(seen) < 3 {
		e, ok := q.event(t, permit.raw, until)
		if !ok || e.Channel != status.channel || seen[e.Name] != 0 {
			t.Fatalf("missing or repeated native station event, got %q", e.Name)
		}
		sequence, err := strconv.ParseInt(e.Sequence, 10, 64)
		if err != nil || sequence <= 0 {
			t.Fatal("invalid native station event sequence")
		}
		switch e.Name {
		case "CUSTOM":
			if e.Subclass != "poutine::station-answer-commit" || e.Commit != permit.attempt || e.CommitGen != permit.generation ||
				e.CommitUTC != strconv.FormatInt(status.commit.UnixMicro(), 10) {
				t.Fatal("native commitment event carried the wrong exact scope or cutoff evidence")
			}
		case "CHANNEL_ANSWER", "CHANNEL_PARK":
			if e.Context != "voice-callback-station" || e.Answer != "answered" || e.Attempt != permit.attempt || e.Generation != permit.generation {
				t.Fatal("native station Answer or Park lost answered state or exact scope")
			}
		default:
			t.Fatalf("unexpected event %q before station Park", e.Name)
		}
		seen[e.Name] = sequence
	}
	if seen["CUSTOM"] >= seen["CHANNEL_ANSWER"] || seen["CHANNEL_ANSWER"] >= seen["CHANNEL_PARK"] {
		t.Fatalf("native event sequence put commitment %d, Answer %d and Park %d out of order", seen["CUSTOM"], seen["CHANNEL_ANSWER"], seen["CHANNEL_PARK"])
	}
}

func (q *stationQualification) awaitTerminalEvent(t *testing.T, permit stationPermitWitness, channel string, recipient ...string) {
	t.Helper()
	q.awaitTerminalEventWithin(t, permit, channel, 1200*time.Millisecond, recipient...)
}

func (q *stationQualification) awaitTerminalEventWithin(t *testing.T, permit stationPermitWitness, channel string, wait time.Duration, recipient ...string) {
	t.Helper()
	until := time.Now().Add(wait)
	for {
		e, ok := q.event(t, permit.raw, until)
		if !ok {
			t.Fatal("missing native switch termination for the exact station channel")
		}
		if e.Name == "CHANNEL_HANGUP_COMPLETE" && e.Channel == channel && e.Attempt == permit.attempt && e.Generation == permit.generation {
			return
		}
		if len(recipient) == 1 && e.Channel == recipient[0] && e.Channel != channel && e.CallbackAttempt == permit.attempt &&
			e.Observer == qaCallbackCallee && e.Direction == "outbound" &&
			(e.Name == "CHANNEL_ANSWER" || e.Name == "CHANNEL_PARK" || e.Name == "CHANNEL_HANGUP_COMPLETE") {
			continue
		}
		if e.Name == "CUSTOM" || e.Name == "CHANNEL_ANSWER" || e.Name == "CHANNEL_PARK" {
			t.Fatal("native station answered or parked during terminal reconciliation")
		}
	}
}

func (q *stationQualification) assertNoAnswerEvents(t *testing.T, raw string, wait time.Duration) {
	t.Helper()
	until := time.Now().Add(wait)
	for {
		e, ok := q.event(t, raw, until)
		if !ok {
			return
		}
		if e.Name == "CUSTOM" || e.Name == "CHANNEL_ANSWER" || e.Name == "CHANNEL_PARK" {
			t.Fatal("unexpected native station commitment, Answer, or Park")
		}
	}
}

type stationQualificationDialog struct {
	port                             int
	callID, from, to, branch, target string
	contact, capability              string
}

func newStationDialog(t *testing.T, port int, capability string) stationQualificationDialog {
	t.Helper()
	contact := fmt.Sprintf("<sip:agent@127.0.0.1:%d>", stationWitnessSIPPort)
	target := fmt.Sprintf("sip:7004@127.0.0.1:%d", port)
	return stationQualificationDialog{port: port, callID: qaCallbackUUID(t) + "@127.0.0.1", from: contact + ";tag=" + qaCallbackUUID(t),
		to: "<" + target + ">", branch: qaCallbackUUID(t), target: target, contact: contact, capability: capability}
}

func (d stationQualificationDialog) invite() string {
	sdp := fmt.Sprintf("v=0\r\no=mediaqa 1 1 IN IP4 127.0.0.1\r\ns=V2 loopback audio\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=sendrecv\r\n", stationWitnessRTPPort)
	return d.request("INVITE", d.target, d.branch, d.to, 1, sdp, d.capability)
}

func (d stationQualificationDialog) request(method, target, branch, to string, cseq int, body, capability string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:%d;branch=z9hG4bK-%s\r\nMax-Forwards: 70\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\nContact: %s\r\n",
		method, target, stationWitnessSIPPort, branch, d.from, to, d.callID, cseq, method, d.contact)
	if capability != "" {
		fmt.Fprintf(&b, "%s: %s\r\n", stationCapabilityHeader, capability)
	}
	if body != "" {
		b.WriteString("Content-Type: application/sdp\r\n")
	}
	fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return b.String()
}

func (q *stationQualification) writeSIP(t *testing.T, d stationQualificationDialog, packet string) {
	t.Helper()
	if _, err := q.sip.WriteToUDP([]byte(packet), stationLoopback(d.port)); err != nil {
		t.Fatal(err)
	}
}

type stationSIPReply struct {
	code              int
	to, contact, body string
}

func (q *stationQualification) final(t *testing.T, d stationQualificationDialog, method, branch string, seq int, wait time.Duration) stationSIPReply {
	t.Helper()
	if err := q.sip.SetReadDeadline(time.Now().Add(wait)); err != nil {
		t.Fatal(err)
	}
	var packet [8192]byte
	matchedDialog := false
	for {
		n, from, err := q.sip.ReadFromUDP(packet[:])
		var deadline net.Error
		if errors.As(err, &deadline) && deadline.Timeout() {
			if method == "BYE" {
				t.Logf("disposable UDP BYE saw a response for this dialog=%t", matchedDialog)
			}
			return stationSIPReply{}
		}
		if err != nil || !from.IP.Equal(stationLoopback(d.port).IP) {
			t.Fatal("invalid protected station SIP source")
		}
		if from.Port != d.port {
			continue
		}
		head, body, ok := strings.Cut(string(packet[:n]), "\r\n\r\n")
		lines := strings.Split(head, "\r\n")
		status := strings.Fields(lines[0])
		if !ok || len(status) < 2 || status[0] != "SIP/2.0" {
			continue
		}
		headers := make(map[string]string)
		for _, line := range lines[1:] {
			key, value, found := strings.Cut(line, ":")
			if found {
				key = strings.ToLower(key)
				if alias := (map[string]string{"v": "via", "i": "call-id", "t": "to", "m": "contact"})[key]; alias != "" {
					key = alias
				}
				headers[key] = strings.TrimSpace(value)
			}
		}
		matchedDialog = matchedDialog || headers["call-id"] == d.callID
		if headers["call-id"] != d.callID || headers["cseq"] != fmt.Sprintf("%d %s", seq, method) ||
			qaCallbackSIPParameter(headers["via"], "branch") != "z9hG4bK-"+branch {
			continue
		}
		if strings.Contains(strings.ToLower(head), strings.ToLower(stationCapabilityHeader)) {
			t.Fatal("station capability echoed in the SIP response")
		}
		code, parseErr := strconv.Atoi(status[1])
		if parseErr != nil || code < 100 || code > 699 {
			t.Fatal("invalid station SIP result")
		}
		if code == 100 && body == "" {
			continue
		}
		if code < 200 {
			t.Fatalf("protected station emitted premature SIP %d", code)
		}
		return stationSIPReply{code: code, to: headers["to"], contact: headers["contact"], body: body}
	}
}

func (q *stationQualification) assertRejected(t *testing.T, d stationQualificationDialog) {
	t.Helper()
	reply := q.final(t, d, "INVITE", d.branch, 1, 1200*time.Millisecond)
	if (reply.code != 0 && (reply.code < 400 || reply.code > 699)) || reply.body != "" {
		t.Fatalf("protected station denial had SIP %d or a media body", reply.code)
	}
	if reply.code != 0 {
		q.writeSIP(t, d, d.request("ACK", d.target, d.branch, reply.to, 1, "", ""))
	}
}

func (q *stationQualification) denyNewInvite(t *testing.T, raw string, port int, capability string) {
	t.Helper()
	dialog := newStationDialog(t, port, capability)
	q.writeSIP(t, dialog, dialog.invite())
	q.assertRejected(t, dialog)
	q.assertNoAnswerEvents(t, raw, 100*time.Millisecond)
	q.assertNoRTP(t)
}

func (q *stationQualification) assertNoRTP(t *testing.T) {
	t.Helper()
	if err := q.rtp.SetReadDeadline(time.Now().Add(60 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var buffer [512]byte
	_, _, err := q.rtp.ReadFromUDP(buffer[:])
	var deadline net.Error
	if !errors.As(err, &deadline) || !deadline.Timeout() {
		t.Fatal("station emitted unexpected RTP or its RTP witness failed")
	}
}
