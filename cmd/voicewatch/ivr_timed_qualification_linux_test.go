//go:build linux && timedivrqa

package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	timedIVRTarget = "sip:7003@127.0.0.1:5060"
	timedIVRDTMF   = 101
)

func TestNativeTimedIVRQualification(t *testing.T) {
	if os.Getenv("V2_IVR_TIMED_QA") != "1" {
		t.Skip("requires the disposable timed IVR switch")
	}
	boundary, err := time.Parse(time.RFC3339Nano, os.Getenv("V2_IVR_TIMED_QA_BOUNDARY"))
	password := os.Getenv("V2_IVR_TIMED_QA_PASSWORD")
	if err != nil || !boundary.Equal(boundary.Truncate(time.Minute)) || !eslValidPassword(password) ||
		time.Until(boundary) < 2*time.Second || time.Until(boundary) > 75*time.Second {
		t.Fatal("timed IVR requires a future minute boundary and the disposable ESL identity")
	}
	ctx, stop := context.WithDeadline(context.Background(), boundary.Add(35*time.Second))
	defer stop()
	events := timedIVREvents(t, ctx, password)
	fmt.Printf("TIMED_IVR_NATIVE_READY %d\n", boundary.UnixMicro())
	qaWait(t, ctx, time.Until(boundary.Add(-450*time.Millisecond)))
	open := startTimedIVRCall(t, ctx, events, "open", boundary)
	defer open.close()
	open.treatment(t, ctx, events, boundary, password)
	open.awaitCheck(t, ctx, "open")
	open.finish(t, ctx, events, "open")
	closed := startTimedIVRCall(t, ctx, events, "closed", boundary)
	defer closed.close()
	closed.awaitCheck(t, ctx, "closed")
	closed.finish(t, ctx, events, "closed")
}

type timedIVREvent struct {
	fields map[string]string
	callID string
	at     time.Time
	seq    int64
}

func timedIVREvents(t *testing.T, ctx context.Context, password string) <-chan timedIVREvent {
	t.Helper()
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	const subscribe = "event json CHANNEL_PARK PLAYBACK_START PLAYBACK_STOP DTMF CHANNEL_HANGUP_COMPLETE\n\n"
	if eslCommand(conn, reader, subscribe) != nil || conn.SetDeadline(time.Time{}) != nil {
		t.Fatal("timed IVR observer could not subscribe to the real switch")
	}
	result := make(chan timedIVREvent, 64)
	go func() {
		defer close(result)
		for {
			frame, err := readESLFrame(reader)
			if err != nil || frame.contentType != "text/event-json" {
				return
			}
			fields, err := eslEventFields(frame.body)
			if err != nil {
				return
			}
			if fields["Caller-Context"] != "voice-switch" || fields["Caller-Destination-Number"] != "7003" ||
				fields["Call-Direction"] != "inbound" || fields["variable_poutine_voice_observer"] != eslAdmissionID {
				continue
			}
			var identity struct {
				CallID   string `json:"variable_sip_call_id"`
				Sequence string `json:"Event-Sequence"`
			}
			stamp, stampErr := strconv.ParseInt(fields["Event-Date-Timestamp"], 10, 64)
			if json.Unmarshal(frame.body, &identity) != nil || stampErr != nil || stamp <= 0 ||
				!eslUUID(fields["Core-UUID"]) || !eslUUID(fields["Unique-ID"]) {
				return
			}
			sequence, err := strconv.ParseInt(identity.Sequence, 10, 64)
			if err != nil || sequence <= 0 {
				return
			}
			select {
			case result <- timedIVREvent{fields: fields, callID: identity.CallID, at: time.UnixMicro(stamp).UTC(), seq: sequence}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return result
}

type timedIVRCall struct {
	sip, rtp                          *net.UDPConn
	callID, from, to, contact, target string
	inviteBranch                      string
	park                              timedIVREvent
	peer                              *net.UDPAddr
	started                           time.Time
	stopMedia                         context.CancelFunc
	toneFrames                        atomic.Int64
	digitRequests                     chan chan timedIVRDigit
}

func startTimedIVRCall(t *testing.T, ctx context.Context, events <-chan timedIVREvent, phase string, boundary time.Time) *timedIVRCall {
	t.Helper()
	openSocket := func() *net.UDPConn {
		conn, err := net.ListenUDP("udp4", qaLoopback(0))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	call := &timedIVRCall{sip: openSocket(), rtp: openSocket(), callID: qaCallbackUUID(t) + "@127.0.0.1",
		inviteBranch: "z9hG4bK-" + qaCallbackUUID(t), to: "<" + timedIVRTarget + ">", target: timedIVRTarget,
		digitRequests: make(chan chan timedIVRDigit, 1)}
	call.contact = fmt.Sprintf("<sip:timed-ivr@127.0.0.1:%d>", call.sip.LocalAddr().(*net.UDPAddr).Port)
	call.from = call.contact + ";tag=" + qaCallbackUUID(t)
	sdp := fmt.Sprintf("v=0\r\no=timed-ivr 1 1 IN IP4 127.0.0.1\r\ns=Timed IVR\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\n"+
		"m=audio %d RTP/AVP 0 %d\r\na=rtpmap:0 PCMU/8000\r\na=rtpmap:%d telephone-event/8000\r\na=fmtp:%d 0-15\r\na=ptime:20\r\na=sendrecv\r\n",
		call.rtp.LocalAddr().(*net.UDPAddr).Port, timedIVRDTMF, timedIVRDTMF, timedIVRDTMF)
	call.started = time.Now()
	call.send(t, "INVITE", call.inviteBranch, 1, sdp)
	head, body := call.reply(t, "INVITE", call.inviteBranch, 1)
	call.to = head["to"]
	if qaCallbackSIPParameter(call.to, "tag") == "" {
		t.Fatal("timed IVR received an untagged SIP answer")
	}
	call.target = timedIVRContact(t, head["contact"])
	call.send(t, "ACK", "z9hG4bK-"+qaCallbackUUID(t), 1, "")
	call.peer = qaLoopback(timedIVRPeerPort(t, body))
	media, cancel := context.WithCancel(ctx)
	call.stopMedia = cancel
	go call.sendMedia(media)
	go call.receiveMedia(media)
	call.park = call.awaitNative(t, ctx, events, "CHANNEL_PARK", "")
	if call.park.at.Before(call.started.Add(-50*time.Millisecond)) ||
		phase == "open" && !call.park.at.Before(boundary) || phase == "closed" && call.park.at.Before(boundary) {
		t.Fatalf("%s Park at %s was on the wrong side of the real boundary %s", phase, call.park.at, boundary)
	}
	fmt.Printf("TIMED_IVR_NATIVE_PARK %s %s %s %d\n", phase, call.park.fields["Core-UUID"], call.park.fields["Unique-ID"], call.park.at.UnixMicro())
	return call
}

func timedIVRContact(t *testing.T, contact string) string {
	t.Helper()
	if before, target, ok := strings.Cut(contact, "<"); ok && strings.TrimSpace(before) == "" {
		contact, _, _ = strings.Cut(target, ">")
	}
	contact = strings.TrimSuffix(contact, ";transport=udp")
	user, host, ok := strings.Cut(strings.TrimPrefix(contact, "sip:"), "@")
	if !ok || !strings.HasPrefix(contact, "sip:") || user == "" || strings.ContainsAny(user, " \r\n\t:;<>") ||
		host != "127.0.0.1" && host != "127.0.0.1:5060" {
		t.Fatal("timed IVR did not negotiate a fixed loopback SIP contact")
	}
	return contact
}

func timedIVRPeerPort(t *testing.T, sdp string) int {
	t.Helper()
	var port int
	var validHost, pcmu, dtmf bool
	for _, line := range strings.Split(sdp, "\r\n") {
		if strings.HasPrefix(line, "c=") {
			if line != "c=IN IP4 127.0.0.1" {
				t.Fatal("timed IVR negotiated a non-loopback SDP address")
			}
			validHost = true
		}
		if strings.HasPrefix(line, "m=audio ") {
			parts := strings.Fields(line)
			if port != 0 || len(parts) < 5 || parts[2] != "RTP/AVP" {
				t.Fatal("timed IVR did not negotiate a single RTP/AVP stream")
			}
			var err error
			if port, err = strconv.Atoi(parts[1]); err != nil || port <= 0 || port > 65535 {
				t.Fatal("timed IVR received an invalid media port")
			}
			for _, payload := range parts[3:] {
				pcmu, dtmf = pcmu || payload == "0", dtmf || payload == strconv.Itoa(timedIVRDTMF)
			}
		}
	}
	if !validHost || port == 0 || !pcmu || !dtmf || !strings.Contains(strings.ToLower(sdp), "a=rtpmap:101 telephone-event/8000\r\n") {
		t.Fatal("timed IVR did not negotiate PCMU and the exact RFC4733 RTP payload")
	}
	return port
}

func (c *timedIVRCall) send(t *testing.T, method, branch string, sequence int, body string) {
	t.Helper()
	var contentType string
	if body != "" {
		contentType = "Content-Type: application/sdp\r\n"
	}
	packet := fmt.Sprintf("%s %s SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:%d;rport;branch=%s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\n"+
		"CSeq: %d %s\r\nContact: %s\r\nMax-Forwards: 70\r\n%sContent-Length: %d\r\n\r\n%s", method, c.target,
		c.sip.LocalAddr().(*net.UDPAddr).Port, branch, c.from, c.to, c.callID, sequence, method, c.contact, contentType, len(body), body)
	if _, err := c.sip.WriteToUDP([]byte(packet), qaLoopback(5060)); err != nil {
		t.Fatal(err)
	}
}

func (c *timedIVRCall) reply(t *testing.T, method, branch string, sequence int) (map[string]string, string) {
	t.Helper()
	if err := c.sip.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var packet [8192]byte
	for range 24 {
		n, from, err := c.sip.ReadFromUDP(packet[:])
		if err != nil || n == len(packet) {
			t.Fatalf("timed IVR did not receive a bounded %s reply: %v", method, err)
		}
		if !from.IP.Equal(net.IPv4(127, 0, 0, 1)) || from.Port != 5060 {
			t.Fatal("timed IVR received a nonfixture SIP datagram")
		}
		head, body, _ := strings.Cut(string(packet[:n]), "\r\n\r\n")
		lines := strings.Split(head, "\r\n")
		status := strings.Fields(lines[0])
		if len(status) < 2 || status[0] != "SIP/2.0" {
			continue
		}
		fields := make(map[string]string)
		for _, line := range lines[1:] {
			key, value, valid := strings.Cut(line, ":")
			if !valid {
				continue
			}
			key = strings.ToLower(key)
			if name := (map[string]string{"v": "via", "i": "call-id", "t": "to", "m": "contact", "l": "content-length"})[key]; name != "" {
				key = name
			}
			fields[key] = strings.TrimSpace(value)
		}
		if fields["call-id"] != c.callID || fields["cseq"] != fmt.Sprintf("%d %s", sequence, method) ||
			qaCallbackSIPParameter(fields["via"], "branch") != branch {
			continue
		}
		code, err := strconv.Atoi(status[1])
		if err == nil && code >= 100 && code < 200 {
			continue
		}
		length, lengthErr := strconv.Atoi(fields["content-length"])
		if err != nil || code != 200 || lengthErr != nil || length != len(body) || method == "BYE" && fields["to"] != c.to {
			t.Fatalf("timed IVR received an invalid final %s response: %s", method, lines[0])
		}
		return fields, body
	}
	t.Fatalf("timed IVR exceeded the SIP response budget for %s", method)
	return nil, ""
}

func (c *timedIVRCall) close() {
	if c.stopMedia != nil {
		c.stopMedia()
	}
	_ = c.sip.Close()
	_ = c.rtp.Close()
}

func (c *timedIVRCall) awaitNative(t *testing.T, ctx context.Context, stream <-chan timedIVREvent, kind, phase string) timedIVREvent {
	t.Helper()
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed IVR did not observe native %s: %v", kind, ctx.Err())
		case event, ok := <-stream:
			if !ok {
				t.Fatal("independent native IVR event stream stopped")
			}
			name := event.fields["Event-Name"]
			if c.park.seq == 0 {
				if name == kind && event.callID == c.callID {
					return event
				}
				continue
			}
			if event.fields["Core-UUID"] != c.park.fields["Core-UUID"] || event.fields["Unique-ID"] != c.park.fields["Unique-ID"] {
				continue
			}
			if event.seq <= c.park.seq || event.callID != "" && event.callID != c.callID {
				t.Fatal("timed IVR event changed the original Park scope or sequence")
			}
			if phase == "closed" && (name == "PLAYBACK_START" || name == "PLAYBACK_STOP" || name == "DTMF") {
				t.Fatal("closed IVR caller entered a treatment or digit flow")
			}
			if name == kind {
				return event
			}
			if name == "CHANNEL_HANGUP_COMPLETE" {
				t.Fatalf("timed IVR caller terminated before native %s", kind)
			}
		}
	}
}

func (c *timedIVRCall) treatment(t *testing.T, ctx context.Context, stream <-chan timedIVREvent, boundary time.Time, password string) {
	t.Helper()
	// The DB assertions run separately. The actual audio and terminal evidence
	// come only from the original SIP/RTP caller and this ESL subscription.
	start := c.awaitNative(t, ctx, stream, "PLAYBACK_START", "open")
	stop := c.awaitNative(t, ctx, stream, "PLAYBACK_STOP", "open")
	hold := start.fields[workflowMarkerHeader]
	elapsed := stop.at.Sub(start.at)
	frames := c.toneFrames.Load()
	if !eslUUID(hold) || stop.fields[workflowMarkerHeader] != hold || start.fields["Playback-File-Path"] != workflowHoldTone ||
		stop.fields["Playback-File-Path"] != workflowHoldTone || stop.fields["Playback-File-Type"] != "tone_stream" ||
		stop.fields["Playback-Status"] != "done" || stop.fields["Event-Calling-Function"] != "switch_ivr_play_file" ||
		start.at.Before(boundary) || stop.seq <= start.seq || elapsed < 1900*time.Millisecond || elapsed > 3*time.Second || frames < 50 {
		t.Fatalf("timed IVR did not play the exact two-second native hold after the boundary: start=%s elapsed=%s frames=%d",
			start.at, elapsed, frames)
	}
	core, leg := c.park.fields["Core-UUID"], c.park.fields["Unique-ID"]
	fmt.Printf("TIMED_IVR_NATIVE_PLAYBACK %s %s %s %d %d %d\n", core, leg, hold, start.at.UnixMicro(), stop.at.UnixMicro(), frames)
	menu := c.awaitMenu(t, ctx, password, hold)
	reply := make(chan timedIVRDigit, 1)
	select {
	case c.digitRequests <- reply:
	case <-ctx.Done():
		t.Fatal("timed IVR did not submit its real RTP digit")
	}
	var sent timedIVRDigit
	select {
	case sent = <-reply:
	case <-ctx.Done():
		t.Fatal("timed IVR did not finish the RFC4733 packet group")
	}
	if sent.start.IsZero() || sent.count != 7 {
		t.Fatal("timed IVR did not send the complete one-digit RFC4733 group")
	}
	digit := c.awaitNative(t, ctx, stream, "DTMF", "open")
	if digit.fields[workflowMarkerHeader] != menu || digit.fields["DTMF-Source"] != "RTP" ||
		digit.fields["DTMF-Category"] != "chosen" || digit.seq <= stop.seq ||
		digit.at.Before(sent.start.Add(-5*time.Millisecond)) || digit.at.Before(stop.at) {
		t.Fatal("timed IVR did not observe the exact native RTP digit after hold on the same leg")
	}
	fmt.Printf("TIMED_IVR_NATIVE_DIGIT %s %s %s %d %d %d %d\n", core, leg, menu, digit.at.UnixMicro(),
		timedIVRDTMF, sent.firstSequence, sent.timestamp)
}

func (c *timedIVRCall) awaitMenu(t *testing.T, ctx context.Context, password, hold string) string {
	t.Helper()
	setup, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, reader, err := qaESL(setup, password)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline, _ := setup.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	leg := c.park.fields["Unique-ID"]
	for setup.Err() == nil {
		marker, err := boundedESLAPI(conn, reader, "uuid_getvar "+leg+" "+workflowMarkerVariable)
		if err != nil {
			t.Fatalf("timed IVR could not read its native menu marker: %v", err)
		}
		if eslUUID(marker) && marker != hold {
			// The unchanged observer still has to publish its durable menu arm
			// before it can accept this separate caller's RTP event.
			qaWait(t, setup, 150*time.Millisecond)
			return marker
		}
		qaWait(t, setup, 15*time.Millisecond)
	}
	t.Fatal("timed IVR never armed a separate native menu operation")
	return ""
}

func (c *timedIVRCall) awaitCheck(t *testing.T, ctx context.Context, phase string) {
	t.Helper()
	if os.Getenv("V2_IVR_TIMED_QA_SYNC") != "1" {
		if phase == "closed" {
			qaWait(t, ctx, 700*time.Millisecond)
		}
		return
	}
	await, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	for await.Err() == nil {
		info, err := os.Lstat("/voice-runtime/timed-ivr-" + phase + "-checked")
		if err == nil {
			if !info.Mode().IsRegular() {
				t.Fatal("timed IVR check marker was not a local regular file")
			}
			return
		}
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		qaWait(t, await, 20*time.Millisecond)
	}
	t.Fatalf("timed IVR did not receive the %s durable database check", phase)
}

func (c *timedIVRCall) finish(t *testing.T, ctx context.Context, stream <-chan timedIVREvent, phase string) {
	t.Helper()
	branch := "z9hG4bK-" + qaCallbackUUID(t)
	c.send(t, "BYE", branch, 2, "")
	c.reply(t, "BYE", branch, 2)
	terminal := c.awaitNative(t, ctx, stream, "CHANNEL_HANGUP_COMPLETE", phase)
	if terminal.at.Before(c.park.at) || terminal.fields["Hangup-Cause"] != "NORMAL_CLEARING" {
		t.Fatal("timed IVR did not corroborate the exact normal caller BYE")
	}
	fmt.Printf("TIMED_IVR_NATIVE_TERMINAL %s %s %s %d\n", phase, terminal.fields["Core-UUID"], terminal.fields["Unique-ID"], terminal.at.UnixMicro())
}

type timedIVRDigit struct {
	start         time.Time
	firstSequence uint16
	timestamp     uint32
	count         int
}

func (c *timedIVRCall) sendMedia(ctx context.Context) {
	const silence = 0xff
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var digit timedIVRDigit
	var result chan timedIVRDigit
	var sequence uint16
	var clock uint32
	var pcmu [172]byte
	pcmu[0] = 0x80
	binary.BigEndian.PutUint32(pcmu[8:12], 0x49565231)
	for index := 12; index < len(pcmu); index++ {
		pcmu[index] = silence
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if result == nil {
			select {
			case result = <-c.digitRequests:
				digit = timedIVRDigit{start: time.Now(), firstSequence: sequence, timestamp: clock}
			default:
			}
		}
		var body []byte
		var event [16]byte
		if result == nil {
			binary.BigEndian.PutUint32(pcmu[4:8], clock)
			body = pcmu[:]
		} else {
			copy(event[:12], pcmu[:12])
			event[1] = timedIVRDTMF
			if digit.count == 0 {
				event[1] |= 0x80 // First packet marks the start of this digit.
			}
			binary.BigEndian.PutUint32(event[4:8], digit.timestamp)
			event[12], event[13] = 1, 10
			if digit.count >= 4 {
				event[13] |= 0x80 // Retransmit the final duration three times.
			}
			binary.BigEndian.PutUint16(event[14:16], uint16(min(digit.count+1, 4)*160))
			body = event[:]
		}
		binary.BigEndian.PutUint16(body[2:4], sequence)
		if _, err := c.rtp.WriteToUDP(body, c.peer); err != nil {
			return
		}
		sequence++
		clock += 160
		if result != nil {
			digit.count++
			if digit.count == 7 {
				result <- digit
				result = nil
			}
		}
	}
}

func (c *timedIVRCall) receiveMedia(ctx context.Context) {
	var packet [1200]byte
	seen := make(map[uint16]struct{}, 160)
	for ctx.Err() == nil {
		if c.rtp.SetReadDeadline(time.Now().Add(250*time.Millisecond)) != nil {
			return
		}
		n, peer, err := c.rtp.ReadFromUDP(packet[:])
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				continue
			}
			return
		}
		if n != 172 || packet[0] != 0x80 || packet[1]&0x7f != 0 || peer.Port != c.peer.Port ||
			!peer.IP.Equal(c.peer.IP) || !qaIsTone(packet[12:n], 440) || len(seen) >= 512 {
			continue
		}
		sequence := binary.BigEndian.Uint16(packet[2:4])
		if _, replay := seen[sequence]; !replay {
			seen[sequence] = struct{}{}
			c.toneFrames.Add(1)
		}
	}
}
