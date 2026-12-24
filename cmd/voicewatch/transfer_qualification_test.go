package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/voicewire"
)

const (
	qaTransferContext = "voice-transfer"
	qaTransferMarker  = "v2-transfer-park"
	qaTransferRelease = "7005"
)

// This native qualification runs only within a disposable loopback switch pod.
func TestNativeColdTransferQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_TRANSFER_QA") != "1" {
		t.Skip("requires the disposable V2 native transfer switch")
	}
	password := os.Getenv("V2_VOICE_TRANSFER_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, stop := context.WithTimeout(context.Background(), 59*time.Second)
	defer stop()
	events := qaTransferEvents(t, ctx, password)
	qaRejectDirectTransferSIP(t)
	qaWait(t, ctx, 1200*time.Millisecond)

	caller := qaOpenTransferLeg(t, ctx, localsip.Admission, "", 1)
	a := qaTransferEvent(t, ctx, events, "original admission park", func(e qaNativeTransferEvent) bool {
		return e.parked("voice-switch", "7003", eslAdmissionID)
	})
	qaWait(t, ctx, 1200*time.Millisecond)
	oldCode, oldDigest := qaStationCode(t)
	first := qaOpenTransferLeg(t, ctx, localsip.Station, oldCode, 2)
	b := qaTransferEvent(t, ctx, events, "first station park", func(e qaNativeTransferEvent) bool {
		return e.parked("voice-switch", "7004", eslStationID) && e.core == a.core && e.digest == oldDigest
	})
	qaBridgeTransferLegs(t, ctx, password, a.leg, b.leg, eslAdmissionID)
	qaTransferEvent(t, ctx, events, "first exact native bridge", func(e qaNativeTransferEvent) bool {
		return e.bridge(a, b)
	})
	qaVerifyTransferMedia(t, ctx, caller, first)
	t.Log("phase 1 matched 12 distinct PCMU packets in each direction")
	// Leave enough elapsed time to distinguish the original deadline from a reset.
	qaWait(t, ctx, 7*time.Second)

	dispatch := qaTransferDispatch{password: password}
	if c, status := dispatch.try(ctx, a.leg, callerUUIDForNegative(), time.Now().Add(time.Second)); c != nil || status != "wrong_pair" {
		t.Fatalf("wrong pair was not fenced: %s", status)
	}
	if c, status := dispatch.try(ctx, a.leg, b.leg, time.Now().Add(-time.Millisecond)); c != nil || status != "stale" {
		t.Fatalf("stale request was not fenced: %s", status)
	}
	writeAt := time.Now()
	command, status := dispatch.try(ctx, a.leg, b.leg, time.Now().Add(time.Second))
	if command == nil || status != "sent" {
		t.Fatalf("one-shot native transfer write failed: %s", status)
	}
	defer command.Close()
	release, stopRelease := context.WithTimeout(ctx, 5*time.Second)
	var repark, oldEnd qaNativeTransferEvent
	for repark.at.IsZero() || oldEnd.at.IsZero() {
		e := qaAwaitTransferEvent(t, release, events, "same caller park and exact old station terminal")
		if e.core != a.core || e.at.Before(writeAt.Add(-100*time.Millisecond)) {
			continue
		}
		if e.kind == "CHANNEL_HANGUP_COMPLETE" && e.leg == a.leg {
			t.Fatalf("caller ended instead of reaching internal park, cause=%s", e.cause)
		}
		if e.leg == a.leg && e.parked(qaTransferContext, qaTransferRelease, qaTransferMarker) {
			repark = e
		}
		if e.leg == b.leg && e.kind == "CHANNEL_HANGUP_COMPLETE" && e.marker == eslStationID {
			oldEnd = e
		}
	}
	if err := first.sip.AwaitRemoteBye(release); err != nil {
		t.Fatal("old station native terminal did not match its SIP dialog")
	}
	stopRelease()
	_ = command.Close() // Intentionally discard the native API reply.
	first.cancel()
	t.Logf("exact original caller PARK and old station BYE proved release with unread command reply, repark=%s from original park", repark.at.Sub(a.at).Round(time.Millisecond))
	if c, status := dispatch.try(ctx, a.leg, b.leg, time.Now().Add(time.Second)); c != nil || status != "replay" {
		t.Fatalf("retry was not fenced after release: %s", status)
	}

	qaWait(t, ctx, 1200*time.Millisecond)
	newCode, newDigest := qaStationCode(t)
	second := qaOpenTransferLeg(t, ctx, localsip.Station, newCode, 3)
	c := qaTransferEvent(t, ctx, events, "second station park", func(e qaNativeTransferEvent) bool {
		return e.parked("voice-switch", "7004", eslStationID) && e.core == a.core && e.digest == newDigest
	})
	if c.leg == b.leg || c.leg == a.leg || c.at.Before(repark.at) || c.at.Before(oldEnd.at) {
		t.Fatal("the second station overlapped the old station or reused a native leg")
	}
	qaBridgeTransferLegs(t, ctx, password, a.leg, c.leg, qaTransferMarker)
	qaTransferEvent(t, ctx, events, "second exact native bridge", func(e qaNativeTransferEvent) bool {
		return e.bridge(a, c)
	})
	qaVerifyTransferMedia(t, ctx, caller, second)
	t.Log("phase 2 matched 12 distinct PCMU packets in each direction on original caller RTP socket")
	if conn, status := dispatch.try(ctx, a.leg, c.leg, time.Now().Add(time.Second)); conn != nil || status != "replay" || dispatch.writes != 1 {
		t.Fatalf("replacement bridge did not retain the one-shot transfer fence: %s writes=%d", status, dispatch.writes)
	}

	// The old caller dialog must receive a matched native BYE on the original
	// +45s scheduler. In particular the internal 8s park did not replace it.
	callerBYE, stationBYE := make(chan error, 1), make(chan error, 1)
	go func() { callerBYE <- caller.sip.AwaitRemoteBye(ctx) }()
	go func() { stationBYE <- second.sip.AwaitRemoteBye(ctx) }()
	end := qaTransferEvent(t, ctx, events, "original caller native timeout", func(e qaNativeTransferEvent) bool {
		return e.kind == "CHANNEL_HANGUP_COMPLETE" && e.core == a.core && e.leg == a.leg
	})
	elapsed := end.at.Sub(a.at)
	if end.cause != "ALLOTTED_TIMEOUT" || elapsed < 43*time.Second || elapsed > 48*time.Second {
		t.Fatalf("original native scheduler was not preserved: cause=%s elapsed=%s", end.cause, elapsed.Round(time.Millisecond))
	}
	for _, result := range []<-chan error{callerBYE, stationBYE} {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for matched final SIP BYE")
		case err := <-result:
			if err != nil {
				t.Fatal("final switch BYE failed original SIP-dialog validation")
			}
		}
	}
	t.Logf("original caller SIP dialog and native 45s cutoff preserved, elapsed=%s, transfer writes=%d", elapsed.Round(time.Millisecond), dispatch.writes)
}

type qaNativeTransferEvent struct {
	kind, core, leg, first, second, context, destination, marker, direction, cause, digest string
	at                                                                                     time.Time
}

func (e qaNativeTransferEvent) parked(context, destination, marker string) bool {
	return e.kind == "CHANNEL_PARK" && e.context == context && e.destination == destination &&
		e.marker == marker && e.direction == "inbound" && eslUUID(e.leg)
}

func (e qaNativeTransferEvent) bridge(first, second qaNativeTransferEvent) bool {
	return e.kind == "CHANNEL_BRIDGE" && e.core == first.core && e.first == first.leg && e.second == second.leg
}

func qaESL(tctx context.Context, password string) (net.Conn, *bufio.Reader, error) {
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(tctx, "tcp4", eslAddress)
	if err != nil {
		return nil, nil, err
	}
	reader := bufio.NewReaderSize(conn, eslMaxLine)
	if err = conn.SetDeadline(time.Now().Add(2 * time.Second)); err == nil {
		challenge, e := readESLFrame(reader)
		if e == nil && challenge.contentType == "auth/request" && len(challenge.body) == 0 &&
			eslCommand(conn, reader, "auth "+password+"\n\n") == nil {
			return conn, reader, nil
		}
	}
	_ = conn.Close()
	return nil, nil, fmt.Errorf("disposable ESL authentication failed")
}

func qaTransferEvents(t *testing.T, ctx context.Context, password string) <-chan qaNativeTransferEvent {
	t.Helper()
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if eslCommand(conn, reader, eslSubscription) != nil || conn.SetDeadline(time.Time{}) != nil {
		t.Fatal("could not subscribe to disposable switch events")
	}
	events := make(chan qaNativeTransferEvent, 64)
	go func() {
		defer close(events)
		for {
			frame, err := readESLFrame(reader)
			if err != nil || frame.contentType != "text/event-json" {
				return
			}
			f, err := eslEventFields(frame.body)
			if err != nil {
				return
			}
			kind := f["Event-Name"]
			if kind != "CHANNEL_PARK" && kind != "CHANNEL_HANGUP_COMPLETE" && kind != "CHANNEL_BRIDGE" {
				continue
			}
			micros, err := strconv.ParseInt(f["Event-Date-Timestamp"], 10, 64)
			if err != nil || micros <= 0 || !eslUUID(f["Core-UUID"]) {
				return
			}
			digest, _ := voicewire.StationDigest(f[stationHeader])
			event := qaNativeTransferEvent{kind: kind, core: f["Core-UUID"], leg: f["Unique-ID"],
				first: f["Bridge-A-Unique-ID"], second: f["Bridge-B-Unique-ID"], context: f["Caller-Context"],
				destination: f["Caller-Destination-Number"], marker: f["variable_poutine_voice_observer"],
				direction: f["Call-Direction"], cause: f["Hangup-Cause"], digest: digest,
				at: time.UnixMicro(micros)}
			select {
			case events <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	return events
}

func qaAwaitTransferEvent(t *testing.T, ctx context.Context, events <-chan qaNativeTransferEvent, expectation string) qaNativeTransferEvent {
	t.Helper()
	select {
	case <-ctx.Done():
		t.Fatalf("timed out waiting for %s", expectation)
	case event, ok := <-events:
		if ok {
			return event
		}
		t.Fatalf("native event stream stopped waiting for %s", expectation)
	}
	return qaNativeTransferEvent{}
}

func qaTransferEvent(t *testing.T, ctx context.Context, events <-chan qaNativeTransferEvent, expectation string,
	match func(qaNativeTransferEvent) bool) qaNativeTransferEvent {
	t.Helper()
	for {
		if e := qaAwaitTransferEvent(t, ctx, events, expectation); match(e) {
			return e
		}
	}
}

type qaTransferDispatch struct {
	password string
	writes   int
}

func (dispatch *qaTransferDispatch) try(ctx context.Context, caller, station string, until time.Time) (net.Conn, string) {
	if dispatch.writes != 0 {
		return nil, "replay"
	}
	if !until.After(time.Now()) {
		return nil, "stale"
	}
	if !eslUUID(caller) || !eslUUID(station) || caller == station {
		return nil, "wrong_pair"
	}
	conn, reader, err := qaESL(ctx, dispatch.password)
	if err != nil {
		return nil, "connection"
	}
	if conn.SetDeadline(until) != nil ||
		!verifySwitchLeg(conn, reader, caller, eslAdmissionID) ||
		!verifySwitchLeg(conn, reader, station, eslStationID) ||
		!verifySwitchPeers(conn, reader, voicewire.BridgeCommand{Attempt: caller, Observation: caller, Core: caller, Caller: caller, Station: station, Deadline: until}) {
		_ = conn.Close()
		return nil, "wrong_pair"
	}
	if !until.After(time.Now()) {
		_ = conn.Close()
		return nil, "stale"
	}
	dispatch.writes++
	_, err = io.WriteString(conn, "api uuid_transfer "+caller+" "+qaTransferRelease+" XML "+qaTransferContext+"\n\n")
	if err != nil {
		_ = conn.Close()
		return nil, "write_ambiguous"
	}
	return conn, "sent"
}

func callerUUIDForNegative() string { return "0e30a2d8-d5f2-4c77-ba60-ff8b2da03a91" }

func qaBridgeTransferLegs(t *testing.T, ctx context.Context, password, caller, station, callerMarker string) {
	t.Helper()
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	marker, mErr := boundedESLAPI(conn, reader, "uuid_getvar "+caller+" poutine_voice_observer")
	if mErr != nil || marker != callerMarker || !verifySwitchLeg(conn, reader, station, eslStationID) {
		t.Fatal("native bridge leg markers did not match")
	}
	if reply, err := boundedESLAPI(conn, reader, "uuid_bridge "+caller+" "+station); err != nil || !strings.HasPrefix(reply, "+OK") {
		t.Fatal("disposable switch did not accept bridge command")
	}
}

func qaStationCode(t *testing.T) (string, string) {
	t.Helper()
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		t.Fatal(err)
	}
	code := hex.EncodeToString(data[:])
	digest, _ := voicewire.StationDigest(code)
	return code, digest
}

func qaWait(t *testing.T, ctx context.Context, delay time.Duration) {
	t.Helper()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal("disposable native test exceeded its allotted time")
	}
}

func qaLoopback(port int) *net.UDPAddr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}

func qaRejectDirectTransferSIP(t *testing.T) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	id, branch := rand.Text()+"@127.0.0.1", "z9hG4bK-"+rand.Text()
	target := "sip:7005@127.0.0.1:5060"
	from := "<sip:qa@127.0.0.1>;tag=" + rand.Text()
	request := func(method, to, body string) []byte {
		return []byte(fmt.Sprintf("%s %s SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:%d;branch=%s;rport\r\nFrom: %s\r\nTo: %s\r\n"+
			"Call-ID: %s\r\nCSeq: 1 %s\r\nContact: <sip:qa@127.0.0.1:%d>\r\nMax-Forwards: 1\r\nContent-Type: application/sdp\r\nContent-Length: %d\r\n\r\n%s",
			method, target, conn.LocalAddr().(*net.UDPAddr).Port, branch, from, to, id, method, conn.LocalAddr().(*net.UDPAddr).Port, len(body), body))
	}
	sdp := "v=0\r\no=qa 1 1 IN IP4 127.0.0.1\r\ns=Local rejection QA\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio 29999 RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\n"
	if _, err := conn.WriteToUDP(request("INVITE", "<"+target+">", sdp), qaLoopback(5060)); err != nil {
		t.Fatal("could not send fixed negative SIP probe")
	}
	var response [4096]byte
	for {
		n, sender, err := conn.ReadFromUDP(response[:])
		if err != nil {
			t.Fatal("no final response to direct 7005 ingress probe")
		}
		if sender.Port != 5060 || !sender.IP.Equal(qaLoopback(0).IP) {
			continue
		}
		lines := strings.Split(string(response[:n]), "\r\n")
		status := strings.Fields(lines[0])
		if len(status) < 2 || status[0] != "SIP/2.0" {
			continue
		}
		header := make(map[string]string)
		for _, line := range lines[1:] {
			if line == "" {
				break
			}
			name, value, ok := strings.Cut(line, ":")
			if ok {
				header[strings.ToLower(name)] = strings.TrimSpace(value)
			}
		}
		if header["call-id"] != id || header["cseq"] != "1 INVITE" || !strings.Contains(header["via"], "branch="+branch) {
			continue
		}
		code, err := strconv.Atoi(status[1])
		if err != nil || code < 200 {
			continue
		}
		if code != 404 || !strings.Contains(header["to"], ";tag=") {
			t.Fatalf("direct ingress did not reject the internal extension: SIP %d", code)
		}
		if _, err := conn.WriteToUDP(request("ACK", header["to"], ""), qaLoopback(5060)); err != nil {
			t.Fatal("could not acknowledge expected SIP rejection")
		}
		t.Log("direct public-context SIP INVITE to 7005 rejected with matched 404")
		return
	}
}

type qaTransferLeg struct {
	sip    *localsip.Dialog
	rtp    *net.UDPConn
	peer   *net.UDPAddr
	seed   [32]byte
	cancel context.CancelFunc
}

func qaOpenTransferLeg(t *testing.T, ctx context.Context, target localsip.Target, code string, mediaIdentity byte) *qaTransferLeg {
	return qaOpenMediaLeg(t, ctx, target, code, mediaIdentity, (*qaTransferLeg).send)
}

func qaOpenMediaLeg(t *testing.T, ctx context.Context, target localsip.Target, code string, mediaIdentity byte, send func(*qaTransferLeg, context.Context)) *qaTransferLeg {
	t.Helper()
	sip, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sip.Close() })
	media, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = media.Close() })
	dialog := localsip.NewDialog(sip, target)
	t.Cleanup(func() { dialog.Cleanup(ctx) })
	if target == localsip.Station && dialog.SetStationCode(code) != nil {
		t.Fatal("fixture station capability was invalid")
	}
	port, err := dialog.Establish(ctx, media.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		t.Fatalf("fixed local SIP dialog did not establish: %v", err)
	}
	mediaCtx, cancel := context.WithCancel(ctx)
	leg := &qaTransferLeg{sip: dialog, rtp: media, peer: qaLoopback(port), seed: sha256.Sum256([]byte{mediaIdentity}), cancel: cancel}
	done := make(chan struct{})
	go func() { defer close(done); send(leg, mediaCtx) }()
	t.Cleanup(func() { cancel(); <-done })
	return leg
}

const qaSamplesPerFrame = 160

func qaTransferSamples(seed [32]byte, frame byte) [qaSamplesPerFrame]byte {
	const symbols = "\x9c\x1c\xae\x2e"
	var source [34]byte
	copy(source[:], seed[:])
	source[32] = frame
	var result [qaSamplesPerFrame]byte
	for start := 0; start < len(result); start += sha256.Size {
		source[33] = byte(start / sha256.Size)
		block := sha256.Sum256(source[:])
		for i, b := range block {
			result[start+i] = symbols[b&3]
		}
	}
	return result
}

func (leg *qaTransferLeg) send(ctx context.Context) {
	var initial [10]byte
	if _, err := rand.Read(initial[:]); err != nil {
		return
	}
	sequence := binary.BigEndian.Uint16(initial[:2])
	stamp := binary.BigEndian.Uint32(initial[2:6])
	var packet [12 + qaSamplesPerFrame]byte
	packet[0], packet[1] = 0x80, 0x80
	copy(packet[8:12], initial[6:])
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	var frame byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		payload := qaTransferSamples(leg.seed, frame)
		copy(packet[12:], payload[:])
		binary.BigEndian.PutUint16(packet[2:4], sequence)
		binary.BigEndian.PutUint32(packet[4:8], stamp)
		if leg.rtp.SetWriteDeadline(time.Now().Add(100*time.Millisecond)) != nil {
			return
		}
		if _, err := leg.rtp.WriteToUDP(packet[:], leg.peer); err != nil {
			return
		}
		packet[1] = 0
		sequence++
		stamp += qaSamplesPerFrame
		frame++
	}
}

func (leg *qaTransferLeg) receive(deadline time.Time, seed [32]byte) int {
	expected := make(map[[qaSamplesPerFrame]byte]struct{}, 256)
	for i := range 256 {
		expected[qaTransferSamples(seed, byte(i))] = struct{}{}
	}
	var packet [1024]byte
	matched := 0
	if leg.rtp.SetReadDeadline(deadline) != nil {
		return 0
	}
	for matched < 12 {
		n, sender, err := leg.rtp.ReadFromUDP(packet[:])
		if err != nil {
			break
		}
		if sender.Port != leg.peer.Port || !sender.IP.Equal(leg.peer.IP) || n < 12 || packet[0]>>6 != 2 || packet[1]&0x7f != 0 {
			continue
		}
		offset := 12 + 4*int(packet[0]&0x0f)
		if packet[0]&0x10 != 0 {
			if n-offset < 4 {
				continue
			}
			offset += 4 + 4*int(binary.BigEndian.Uint16(packet[offset+2:offset+4]))
		}
		if packet[0]&0x20 != 0 {
			padding := int(packet[n-1])
			if padding == 0 || padding > n-offset {
				continue
			}
			n -= padding
		}
		if n-offset != qaSamplesPerFrame {
			continue
		}
		payload := [qaSamplesPerFrame]byte(packet[offset:n])
		if _, ok := expected[payload]; ok {
			delete(expected, payload)
			matched++
		}
	}
	return matched
}

func qaVerifyTransferMedia(t *testing.T, ctx context.Context, caller, station *qaTransferLeg) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	fromCaller, fromStation := make(chan int, 1), make(chan int, 1)
	go func() { fromCaller <- station.receive(deadline, caller.seed) }()
	go func() { fromStation <- caller.receive(deadline, station.seed) }()
	s, c := <-fromCaller, <-fromStation
	if s != 12 || c != 12 {
		t.Fatalf("distinct bidirectional PCMU proof failed: caller heard %d, station heard %d", c, s)
	}
}
