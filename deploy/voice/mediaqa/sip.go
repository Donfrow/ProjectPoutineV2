package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	echoURI      = "sip:7001@127.0.0.1:5060"
	parkURI      = "sip:7002@127.0.0.1:5060"
	admissionURI = "sip:7003@127.0.0.1:5060"
	stationURI   = "sip:7004@127.0.0.1:5060"
)

var (
	contactURI = regexp.MustCompile(`(?i)^sip:(?:[A-Za-z0-9_.+!-]+@)?127\.0\.0\.1(?::5060)?(?:;transport=udp)?$`)
	sipToken   = regexp.MustCompile(`^[A-Za-z0-9_.!%*+~'-]{1,96}$`)
	safeHeader = regexp.MustCompile(`^[\x20-\x7e]{1,512}$`)
)

type sipReply struct {
	code int
	head map[string][]string
	body string
}

func (reply sipReply) one(name string) string {
	if values := reply.head[name]; len(values) == 1 {
		return values[0]
	}
	return ""
}

var compactHeaders = map[string]string{
	"v": "via", "f": "from", "t": "to", "i": "call-id", "m": "contact", "l": "content-length", "c": "content-type",
}

func parseReply(raw []byte) (sipReply, bool) {
	firstLine, reply, valid := splitSIPMessage(raw)
	if !valid {
		return sipReply{}, false
	}
	parts := strings.Fields(firstLine)
	if len(parts) < 2 || parts[0] != "SIP/2.0" || len(parts[1]) != 3 {
		return sipReply{}, false
	}
	code, err := strconv.Atoi(parts[1])
	if err != nil || code < 100 || code > 699 {
		return sipReply{}, false
	}
	reply.code = code
	return reply, true
}

func splitSIPMessage(raw []byte) (string, sipReply, bool) {
	header, body, ok := strings.Cut(string(raw), "\r\n\r\n")
	if !ok {
		return "", sipReply{}, false
	}
	lines := strings.Split(header, "\r\n")
	reply := sipReply{head: make(map[string][]string), body: body}
	for _, line := range lines[1:] {
		name, value, ok := strings.Cut(line, ":")
		if !ok || name == "" || name[0] == ' ' || name[0] == '\t' {
			return "", sipReply{}, false
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if expanded := compactHeaders[name]; expanded != "" {
			name = expanded
		}
		reply.head[name] = append(reply.head[name], strings.TrimSpace(value))
	}
	if values := reply.head["content-length"]; len(values) != 0 {
		length, err := strconv.Atoi(values[0])
		if len(values) != 1 || err != nil || length != len(body) {
			return "", sipReply{}, false
		}
	}
	return lines[0], reply, true
}

func parameter(header, name string) string {
	if _, remainder, ok := strings.Cut(header, ">"); ok {
		header = remainder
	}
	for _, part := range strings.Split(header, ";")[1:] {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

func responseContact(value string) (string, bool) {
	if !safeHeader.MatchString(value) || strings.Contains(value, ",") {
		return "", false
	}
	if _, address, bracketed := strings.Cut(value, "<"); bracketed {
		var trailing string
		var closed bool
		value, trailing, closed = strings.Cut(address, ">")
		if !closed || strings.TrimSpace(trailing) != "" {
			return "", false
		}
	}
	return value, contactURI.MatchString(value)
}

type sipDialog struct {
	conn                        *net.UDPConn
	localPort                   int
	id, from, inviteBranch      string
	stationCode                 string
	initialTarget               string
	remoteTo, target, byeBranch string
	ack                         []byte
	inviteSent, finished        bool
}

func branch() string { return "z9hG4bK-" + rand.Text() }

func newDialog(conn *net.UDPConn, target string) *sipDialog {
	return &sipDialog{conn: conn, localPort: conn.LocalAddr().(*net.UDPAddr).Port,
		id: rand.Text() + "@127.0.0.1", from: rand.Text(), inviteBranch: branch(), target: target, initialTarget: target}
}

func (dialog *sipDialog) send(packet []byte) (int, error) {
	return dialog.conn.WriteToUDP(packet, loopback(5060))
}

func (dialog *sipDialog) receive(buffer []byte) (count int, fromSwitch bool, err error) {
	count, peer, err := dialog.conn.ReadFromUDP(buffer)
	return count, err == nil && peer.IP.Equal(loopback(5060).IP) && peer.Port == 5060, err
}

func (dialog *sipDialog) request(method, target, via string, seq int, to, body string) []byte {
	var packet strings.Builder
	fmt.Fprintf(&packet, "%s %s SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:%d;branch=%s;rport\r\nMax-Forwards: 1\r\n",
		method, target, dialog.localPort, via)
	fmt.Fprintf(&packet, "From: <sip:mediaqa@127.0.0.1>;tag=%s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\n",
		dialog.from, to, dialog.id, seq, method)
	fmt.Fprintf(&packet, "Contact: <sip:mediaqa@127.0.0.1:%d>\r\n", dialog.localPort)
	if method == "INVITE" && dialog.stationCode != "" {
		fmt.Fprintf(&packet, "X-Poutine-Station: %s\r\n", dialog.stationCode)
	}
	if body != "" {
		packet.WriteString("Content-Type: application/sdp\r\n")
	}
	fmt.Fprintf(&packet, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return []byte(packet.String())
}

func (dialog *sipDialog) matches(reply sipReply, method, via string, seq int) bool {
	sequence := strings.Fields(reply.one("cseq"))
	return reply.one("call-id") == dialog.id && parameter(reply.one("from"), "tag") == dialog.from &&
		parameter(reply.one("via"), "branch") == via && len(sequence) == 2 &&
		sequence[0] == strconv.Itoa(seq) && sequence[1] == method
}

func (dialog *sipDialog) exchange(ctx context.Context, method, via string, seq int, packet []byte, timeout time.Duration) (sipReply, error) {
	deadline := until(ctx, timeout)
	if err := dialog.conn.SetWriteDeadline(deadline); err != nil {
		return sipReply{}, err
	}
	if _, err := dialog.send(packet); err != nil {
		return sipReply{}, err
	}
	retransmit, delay := time.Now().Add(500*time.Millisecond), 500*time.Millisecond
	buffer := make([]byte, 8192)
	var packets, otherSource, malformed, remoteBye, unmatched, provisional int
	for range 64 {
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			break
		}
		if err := dialog.conn.SetReadDeadline(minTime(retransmit, deadline)); err != nil {
			return sipReply{}, err
		}
		count, fromSwitch, err := dialog.receive(buffer)
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) && time.Now().Before(deadline) {
				if _, err := dialog.send(packet); err != nil {
					return sipReply{}, err
				}
				delay = min(delay*2, time.Second)
				retransmit = time.Now().Add(delay)
				continue
			}
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				return sipReply{}, err
			}
			break
		}
		packets++
		if !fromSwitch {
			otherSource++
			continue
		}
		reply, valid := parseReply(buffer[:count])
		if !valid {
			if strings.HasPrefix(string(buffer[:count]), "BYE ") {
				remoteBye++
			} else {
				malformed++
			}
			continue
		}
		if method == "BYE" && reply.code == 200 && dialog.matches(reply, "INVITE", dialog.inviteBranch, 1) &&
			parameter(reply.one("to"), "tag") == parameter(dialog.remoteTo, "tag") {
			if _, err := dialog.send(dialog.ack); err != nil {
				return sipReply{}, err
			}
			continue
		}
		if !dialog.matches(reply, method, via, seq) {
			unmatched++
			continue
		}
		if reply.code >= 200 {
			return reply, nil
		}
		provisional++
		if method == "INVITE" {
			retransmit = deadline
		}
	}
	return sipReply{}, fmt.Errorf("bounded SIP transaction had no final response (packets=%d otherSource=%d malformed=%d remoteBye=%d unmatched=%d provisional=%d)",
		packets, otherSource, malformed, remoteBye, unmatched, provisional)
}

func minTime(left, right time.Time) time.Time {
	if left.Before(right) {
		return left
	}
	return right
}

func (dialog *sipDialog) acknowledgeInvite(reply sipReply) error {
	to := reply.one("to")
	if !safeHeader.MatchString(to) || !sipToken.MatchString(parameter(to, "tag")) {
		return errors.New("SIP response did not establish a valid To tag")
	}
	if reply.code >= 300 {
		_, err := dialog.send(dialog.request("ACK", dialog.initialTarget, dialog.inviteBranch, 1, to, ""))
		dialog.finished = err == nil
		return err
	}
	dialog.remoteTo = to
	target, valid := responseContact(reply.one("contact"))
	if valid {
		dialog.target = target
	}
	dialog.ack = dialog.request("ACK", dialog.target, branch(), 1, to, "")
	if _, err := dialog.send(dialog.ack); err != nil {
		return err
	}
	if !valid || len(reply.head["record-route"]) != 0 {
		return errors.New("SIP response attempted unsupported dialog routing")
	}
	return nil
}

func (dialog *sipDialog) establish(ctx context.Context, rtpPort int) (int, error) {
	const sdpPrefix = "v=0\r\no=mediaqa 1 1 IN IP4 127.0.0.1\r\ns=V2 loopback audio\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\n"
	sdp := sdpPrefix + fmt.Sprintf("m=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=sendrecv\r\n", rtpPort)
	dialog.inviteSent = true
	reply, err := dialog.exchange(ctx, "INVITE", dialog.inviteBranch, 1,
		dialog.request("INVITE", dialog.initialTarget, dialog.inviteBranch, 1, "<"+dialog.initialTarget+">", sdp), 3*time.Second)
	if err != nil {
		return 0, fmt.Errorf("SIP INVITE: %w", err)
	}
	if err := dialog.acknowledgeInvite(reply); err != nil {
		return 0, fmt.Errorf("SIP ACK: %w", err)
	}
	if reply.code != 200 {
		return 0, fmt.Errorf("SIP INVITE returned %d", reply.code)
	}
	mediaType, _, _ := strings.Cut(reply.one("content-type"), ";")
	if !strings.EqualFold(strings.TrimSpace(mediaType), "application/sdp") {
		return 0, errors.New("SIP answer did not provide SDP")
	}
	return mediaPort(reply.body)
}

func (dialog *sipDialog) terminate(ctx context.Context) error {
	if dialog.byeBranch == "" {
		dialog.byeBranch = branch()
	}
	reply, err := dialog.exchange(ctx, "BYE", dialog.byeBranch, 2,
		dialog.request("BYE", dialog.target, dialog.byeBranch, 2, dialog.remoteTo, ""), 7*time.Second)
	if err != nil {
		return fmt.Errorf("SIP BYE: %w", err)
	}
	if reply.code != 200 || parameter(reply.one("to"), "tag") != parameter(dialog.remoteTo, "tag") {
		return fmt.Errorf("SIP BYE did not confirm dialog closure (status %d)", reply.code)
	}
	dialog.finished = true
	return nil
}

func (dialog *sipDialog) remoteByeReply(raw []byte) ([]byte, string) {
	line, message, valid := splitSIPMessage(raw)
	target := fmt.Sprintf("sip:mediaqa@127.0.0.1:%d", dialog.localPort)
	fields := strings.Fields(line)
	if !valid || message.body != "" || len(fields) != 3 || fields[0] != "BYE" || fields[2] != "SIP/2.0" {
		return nil, "syntax"
	}
	if fields[1] != target && fields[1] != target+";transport=udp" {
		return nil, "target"
	}
	from, to, via, id, sequence := message.one("from"), message.one("to"), message.one("via"), message.one("call-id"), message.one("cseq")
	sequenceParts := strings.Fields(sequence)
	if id != dialog.id || parameter(from, "tag") != parameter(dialog.remoteTo, "tag") || parameter(to, "tag") != dialog.from ||
		!safeHeader.MatchString(from) || !safeHeader.MatchString(to) {
		return nil, "dialog"
	}
	if !safeHeader.MatchString(via) || !sipToken.MatchString(parameter(via, "branch")) ||
		(!strings.HasPrefix(via, "SIP/2.0/UDP 127.0.0.1:5060;") && !strings.HasPrefix(via, "SIP/2.0/UDP 127.0.0.1;")) {
		return nil, "via"
	}
	if len(sequenceParts) != 2 || sequenceParts[1] != "BYE" {
		return nil, "sequence"
	}
	if number, err := strconv.ParseUint(sequenceParts[0], 10, 31); err != nil || number == 0 || !safeHeader.MatchString(sequence) {
		return nil, "sequence"
	}
	reply := fmt.Sprintf("SIP/2.0 200 OK\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\nContent-Length: 0\r\n\r\n",
		via, from, to, id, sequence)
	return []byte(reply), ""
}

func (dialog *sipDialog) awaitRemoteBye(ctx context.Context) error {
	if err := dialog.conn.SetDeadline(until(ctx, 48*time.Second)); err != nil {
		return err
	}
	buffer := make([]byte, 8192)
	var requests, untrusted int
	lastMismatch := "none"
	for range 64 {
		count, fromSwitch, err := dialog.receive(buffer)
		if err != nil {
			return fmt.Errorf("waiting for a switch BYE (BYE requests=%d, other sources=%d, last mismatch=%s): %w",
				requests, untrusted, lastMismatch, err)
		}
		if !fromSwitch {
			untrusted++
			continue
		}
		if strings.HasPrefix(string(buffer[:count]), "BYE ") {
			requests++
			packet, mismatch := dialog.remoteByeReply(buffer[:count])
			if mismatch != "" {
				lastMismatch = mismatch
				continue
			}
			if _, err := dialog.send(packet); err != nil {
				return err
			}
			dialog.finished = true
			return nil
		}
		reply, valid := parseReply(buffer[:count])
		if valid && reply.code == 200 && dialog.matches(reply, "INVITE", dialog.inviteBranch, 1) &&
			parameter(reply.one("to"), "tag") == parameter(dialog.remoteTo, "tag") {
			if _, err := dialog.send(dialog.ack); err != nil {
				return err
			}
		}
	}
	return errors.New("no matching loopback BYE within the bounded park receive window")
}

func (dialog *sipDialog) cleanup(ctx context.Context) {
	if !dialog.inviteSent || dialog.finished {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = dialog.conn.SetDeadline(until(ctx, 2*time.Second))
	if dialog.remoteTo != "" {
		_, _ = dialog.send(dialog.ack)
		_ = dialog.terminate(ctx)
		return
	}
	_, _ = dialog.send(dialog.request("CANCEL", dialog.initialTarget, dialog.inviteBranch, 1, "<"+dialog.initialTarget+">", ""))
	buffer := make([]byte, 8192)
	for range 32 {
		count, fromSwitch, err := dialog.receive(buffer)
		if err != nil {
			return
		}
		if !fromSwitch {
			continue
		}
		reply, valid := parseReply(buffer[:count])
		if valid && reply.code >= 200 && dialog.matches(reply, "INVITE", dialog.inviteBranch, 1) {
			_ = dialog.acknowledgeInvite(reply)
			if dialog.remoteTo != "" {
				_ = dialog.terminate(ctx)
			}
			return
		}
	}
}
