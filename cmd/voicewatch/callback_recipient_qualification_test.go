package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The independent recipient accepts traffic only from the disposable switch's
// loopback SIP port. Reading is driven by the test so answer and cancel races
// can be reproduced without a timer in the recipient.
type qaCallbackRecipient struct {
	sip, rtp        *net.UDPConn
	switchPort      int
	datagrams       <-chan qaCallbackSIPDatagram
	tag             string
	invite          qaCallbackSIPRequest
	inviteFinal     int
	requests        map[qaCallbackTransaction]qaCallbackSIPRequest
	replies         map[qaCallbackTransaction][]byte
	uniqueDials     int
	retransmissions int
	inviteArrivals  []qaCallbackArrival
	permit          *qaRecipientPermit
}

type qaCallbackArrival struct{ at, readAt time.Time }

type qaReadCallbackDatagram func([]byte) (int, *net.UDPAddr, qaCallbackArrival, error)

type qaCallbackSIPDatagram struct {
	request qaCallbackSIPRequest
	arrival qaCallbackArrival
	err     error
}

type qaCallbackSIPRequest struct {
	qaCallbackTransaction
	at                     time.Time
	attempt, target, body  string
	from, to, via, rawCSeq string
	wireHash               [sha256.Size]byte
}

type qaCallbackTransaction struct {
	callID, branch, method string
	seq                    uint64
}

func qaOpenCallbackRecipientWithReader(t *testing.T, port, switchPort int,
	openReader func(*net.UDPConn) (qaReadCallbackDatagram, error)) *qaCallbackRecipient {
	t.Helper()
	sip, err := net.ListenUDP("udp4", qaLoopback(port))
	if err != nil {
		t.Fatal(err)
	}
	read := func(buffer []byte) (int, *net.UDPAddr, qaCallbackArrival, error) {
		n, addr, err := sip.ReadFromUDP(buffer)
		return n, addr, qaCallbackArrival{at: time.Now()}, err
	}
	if openReader != nil {
		read, err = openReader(sip)
		if err != nil {
			_ = sip.Close()
			t.Fatal(err)
		}
	}
	rtp, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		_ = sip.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rtp.Close() })
	datagrams, stop := make(chan qaCallbackSIPDatagram, 32), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(datagrams)
		var wire [16384]byte
		for {
			n, addr, arrival, err := read(wire[:])
			result := qaCallbackSIPDatagram{arrival: arrival, err: err}
			if err != nil {
				select {
				case datagrams <- result:
				case <-stop:
				}
				return
			}
			if addr == nil || !addr.IP.Equal(qaLoopback(0).IP) || addr.Port != switchPort {
				result.err = fmt.Errorf("recipient SIP request came from outside the switch endpoint")
			} else {
				result.request, result.err = qaParseCallbackSIPRequest(string(wire[:n]), arrival.at, switchPort)
				if !arrival.readAt.IsZero() {
					result.request.wireHash = sha256.Sum256(wire[:n])
				}
			}
			select {
			case datagrams <- result:
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { close(stop); _ = sip.Close(); <-done })
	return &qaCallbackRecipient{
		sip: sip, rtp: rtp, switchPort: switchPort, datagrams: datagrams, tag: rand.Text(),
		requests: make(map[qaCallbackTransaction]qaCallbackSIPRequest),
		replies:  make(map[qaCallbackTransaction][]byte),
	}
}

func (r *qaCallbackRecipient) port() int { return r.sip.LocalAddr().(*net.UDPAddr).Port }

func (r *qaCallbackRecipient) dialCounts() (unique, retransmissions int) {
	return r.uniqueDials, r.retransmissions
}

func (r *qaCallbackRecipient) await(t *testing.T, ctx context.Context, method string) qaCallbackSIPRequest {
	t.Helper()
	deadline, bounded := ctx.Deadline()
	if !bounded {
		t.Fatal("recipient await requires a test deadline")
	}
	request, err := r.next(deadline)
	if err != nil {
		t.Fatalf("await recipient %s: %v", method, err)
	}
	if request.method != method {
		t.Fatalf("recipient expected %s, saw an exact %s request", method, request.method)
	}
	return request
}

func (r *qaCallbackRecipient) observe(t *testing.T, duration time.Duration) {
	t.Helper()
	deadline := time.Now().Add(duration)
	request, err := r.next(deadline)
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		return
	}
	if err != nil {
		t.Fatalf("observe recipient: %v", err)
	}
	t.Fatalf("unexpected new recipient %s while observing", request.method)
}

func (r *qaCallbackRecipient) next(deadline time.Time) (qaCallbackSIPRequest, error) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		var datagram qaCallbackSIPDatagram
		select {
		case result, open := <-r.datagrams:
			if !open {
				return qaCallbackSIPRequest{}, fmt.Errorf("recipient SIP reader stopped")
			}
			datagram = result
		case <-timer.C:
			return qaCallbackSIPRequest{}, os.ErrDeadlineExceeded
		}
		if datagram.err != nil {
			return qaCallbackSIPRequest{}, datagram.err
		}
		request := datagram.request
		if request.method == "INVITE" && !datagram.arrival.readAt.IsZero() {
			if len(r.inviteArrivals) >= cap(r.datagrams) {
				return qaCallbackSIPRequest{}, fmt.Errorf("too many timestamped INVITE datagrams")
			}
			r.inviteArrivals = append(r.inviteArrivals, datagram.arrival)
		}
		key := request.qaCallbackTransaction
		if original, duplicate := r.requests[key]; duplicate {
			request.at = original.at
			if request != original {
				return qaCallbackSIPRequest{}, fmt.Errorf("recipient %s retransmission changed the original request", request.method)
			}
			if request.method == "INVITE" {
				r.retransmissions++
			}
			canReplay := true
			if r.permit != nil && request.method == "INVITE" {
				now := time.Now()
				canReplay = r.permit.stableClock(now) && r.permit.beforeCutoff(now)
			}
			if response := r.replies[key]; response != nil && canReplay {
				if _, err := r.sip.WriteToUDP(response, qaLoopback(r.switchPort)); err != nil {
					return qaCallbackSIPRequest{}, err
				}
			}
			continue
		}
		if request.method == "INVITE" {
			if request.target != fmt.Sprintf("sip:recipient@127.0.0.1:%d", r.port()) || !eslUUID(request.attempt) ||
				qaCallbackSIPParameter(request.to, "tag") != "" {
				return qaCallbackSIPRequest{}, fmt.Errorf("recipient INVITE did not address the exact unbound fixture and attempt")
			}
			if _, err := qaCallbackOfferPort(request.body); err != nil {
				return qaCallbackSIPRequest{}, err
			}
			if r.permit != nil && !r.permit.admit(request, datagram.arrival) {
				continue
			}
			r.uniqueDials++
			if r.uniqueDials != 1 {
				return qaCallbackSIPRequest{}, fmt.Errorf("recipient got %d distinct INVITE transactions", r.uniqueDials)
			}
			r.invite = request
		} else {
			if r.permit != nil && r.invite.callID == "" {
				// A CANCEL or other control for a dropped INVITE has no dialog to mutate.
				continue
			}
			if err := r.match(request); err != nil {
				return qaCallbackSIPRequest{}, err
			}
		}
		r.requests[key] = request
		return request, nil
	}
}

func (r *qaCallbackRecipient) match(request qaCallbackSIPRequest) error {
	if r.invite.callID == "" || request.callID != r.invite.callID || request.from != r.invite.from {
		return fmt.Errorf("recipient %s does not match the original SIP dialog", request.method)
	}
	localTag := qaCallbackSIPParameter(request.to, "tag")
	switch request.method {
	case "CANCEL":
		if request.branch == r.invite.branch && request.seq == r.invite.seq && request.target == r.invite.target &&
			(localTag == "" || localTag == r.tag) && r.inviteFinal == 0 {
			return nil
		}
	case "ACK":
		if request.seq == r.invite.seq && localTag == r.tag &&
			(r.inviteFinal == 200 || (r.inviteFinal >= 300 && request.branch == r.invite.branch)) {
			return nil
		}
	case "BYE":
		if request.seq > r.invite.seq && localTag == r.tag && r.inviteFinal == 200 {
			return nil
		}
	}
	return fmt.Errorf("recipient %s has no exact matching transaction or dialog", request.method)
}

func qaParseCallbackSIPRequest(datagram string, observedAt time.Time, switchPort int) (qaCallbackSIPRequest, error) {
	head, body, separated := strings.Cut(datagram, "\r\n\r\n")
	lines := strings.Split(head, "\r\n")
	start := strings.Fields(lines[0])
	if !separated || len(start) != 3 || start[2] != "SIP/2.0" {
		return qaCallbackSIPRequest{}, fmt.Errorf("invalid recipient SIP request line")
	}
	method, target := start[0], start[1]
	if !slices.Contains([]string{"INVITE", "CANCEL", "ACK", "BYE"}, method) {
		return qaCallbackSIPRequest{}, fmt.Errorf("unexpected recipient SIP method %q", method)
	}
	compact := map[string]string{"v": "via", "f": "from", "t": "to", "i": "call-id", "l": "content-length"}
	headers := make(map[string]string)
	for _, line := range lines[1:] {
		name, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) != name || strings.ContainsAny(value, "\r\n") {
			return qaCallbackSIPRequest{}, fmt.Errorf("invalid recipient SIP header")
		}
		name = strings.ToLower(name)
		if alias := compact[name]; alias != "" {
			name = alias
		}
		switch name {
		case "via", "from", "to", "call-id", "cseq", "content-length", "x-poutine-callback-attempt":
			if _, duplicate := headers[name]; duplicate {
				return qaCallbackSIPRequest{}, fmt.Errorf("duplicate recipient SIP header %q", name)
			}
			headers[name] = strings.TrimSpace(value)
		}
	}
	seqFields := strings.Fields(headers["cseq"])
	branch := qaCallbackSIPParameter(headers["via"], "branch")
	viaEndpoint, _, _ := strings.Cut(headers["via"], ";")
	wantVia := "SIP/2.0/UDP 127.0.0.1:" + strconv.Itoa(switchPort)
	if len(seqFields) != 2 || seqFields[1] != method || !strings.HasPrefix(branch, "z9hG4bK") ||
		(viaEndpoint != wantVia && (switchPort != 5060 || viaEndpoint != "SIP/2.0/UDP 127.0.0.1")) || headers["call-id"] == "" ||
		headers["to"] == "" || qaCallbackSIPParameter(headers["from"], "tag") == "" {
		return qaCallbackSIPRequest{}, fmt.Errorf("recipient SIP request is missing transaction or dialog identity")
	}
	seq, seqErr := strconv.ParseUint(seqFields[0], 10, 32)
	length, lenErr := strconv.Atoi(headers["content-length"])
	if seqErr != nil || seq == 0 || lenErr != nil || length != len(body) {
		return qaCallbackSIPRequest{}, fmt.Errorf("recipient SIP request has an invalid sequence or body size")
	}
	return qaCallbackSIPRequest{
		qaCallbackTransaction: qaCallbackTransaction{callID: headers["call-id"], branch: branch, method: method, seq: seq},
		at:                    observedAt, target: target, body: body, attempt: headers["x-poutine-callback-attempt"],
		from: headers["from"], to: headers["to"], via: headers["via"], rawCSeq: headers["cseq"],
	}, nil
}

func qaCallbackSIPParameter(value, name string) string {
	if _, rest, ok := strings.Cut(value, ">"); ok {
		value = rest
	}
	for _, part := range strings.Split(value, ";")[1:] {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

func qaCallbackOfferPort(body string) (int, error) {
	port, connection := 0, false
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "c="):
			if line != "c=IN IP4 127.0.0.1" {
				return 0, fmt.Errorf("recipient SIP offer has a non-loopback RTP address")
			}
			connection = true
		case strings.HasPrefix(line, "m="):
			parts := strings.Fields(line)
			if port != 0 || len(parts) < 4 || parts[0] != "m=audio" || parts[2] != "RTP/AVP" || !slices.Contains(parts[3:], "0") {
				return 0, fmt.Errorf("recipient SIP offer does not contain one RTP/AVP PCMU stream")
			}
			port, _ = strconv.Atoi(parts[1])
			if port < 16384 || port > 16407 || port%2 != 0 {
				return 0, fmt.Errorf("recipient SIP offer RTP port is outside the disposable range")
			}
		case strings.HasPrefix(line, "a=rtpmap:0 "):
			if !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000") && !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000/1") {
				return 0, fmt.Errorf("recipient SIP offer remapped PCMU payload 0")
			}
		case line == "a=inactive" || line == "a=sendonly" || line == "a=recvonly":
			return 0, fmt.Errorf("recipient SIP offer does not permit two-way media")
		}
	}
	if !connection || port == 0 {
		return 0, fmt.Errorf("recipient SIP offer did not supply loopback PCMU media")
	}
	return port, nil
}

func (r *qaCallbackRecipient) reply(t *testing.T, request qaCallbackSIPRequest, code int) {
	t.Helper()
	if original, seen := r.requests[request.qaCallbackTransaction]; !seen || original != request {
		t.Fatal("cannot reply to an unmatched recipient SIP request")
	}
	if request.method == "INVITE" && r.inviteFinal != 0 || request.method != "INVITE" && r.replies[request.qaCallbackTransaction] != nil {
		t.Fatal("recipient SIP transaction already has a final reply")
	}
	status, body := "", ""
	contactPort := r.port()
	switch {
	case request.method == "INVITE" && code == 180:
		status = "180 Ringing"
	case request.method == "INVITE" && code == 183:
		status, body = "183 Session Progress", r.sdp()
	case request.method == "INVITE" && code == 200:
		status, body = "200 OK", r.sdp()
	case request.method == "INVITE" && code == 302:
		status = "302 Moved Temporarily"
		contactPort = 5079
	case request.method == "INVITE" && code == 487:
		status = "487 Request Terminated"
	case (request.method == "CANCEL" || request.method == "BYE") && code == 200:
		status = "200 OK"
	default:
		t.Fatalf("invalid recipient SIP reply %d for %s", code, request.method)
	}
	to := request.to
	if qaCallbackSIPParameter(to, "tag") == "" {
		to += ";tag=" + r.tag
	}
	rport := ";rport=" + strconv.Itoa(r.switchPort)
	via := strings.Replace(request.via, ";rport;", rport+";", 1)
	if strings.HasSuffix(via, ";rport") {
		via += "=" + strconv.Itoa(r.switchPort)
	}
	contentType := ""
	if body != "" {
		contentType = "Content-Type: application/sdp\r\n"
	}
	response := []byte(fmt.Sprintf("SIP/2.0 %s\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\n"+
		"Contact: <sip:recipient@127.0.0.1:%d>\r\n%sContent-Length: %d\r\n\r\n%s",
		status, via, request.from, to, request.callID, request.rawCSeq, contactPort, contentType, len(body), body))
	if err := r.sip.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.sip.WriteToUDP(response, qaLoopback(r.switchPort)); err != nil {
		t.Fatalf("send recipient SIP response: %v", err)
	}
	r.replies[request.qaCallbackTransaction] = response
	if request.method == "INVITE" && code >= 200 {
		r.inviteFinal = code
	}
}

func (r *qaCallbackRecipient) sdp() string {
	return fmt.Sprintf("v=0\r\no=qa 1 1 IN IP4 127.0.0.1\r\ns=Local callback QA\r\nc=IN IP4 127.0.0.1\r\n"+
		"t=0 0\r\nm=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=sendrecv\r\n",
		r.rtp.LocalAddr().(*net.UDPAddr).Port)
}

func (r *qaCallbackRecipient) media(t *testing.T, ctx context.Context, invite qaCallbackSIPRequest, identity byte) *qaTransferLeg {
	t.Helper()
	if invite != r.invite || invite.method != "INVITE" {
		t.Fatal("cannot start RTP for an unmatched recipient INVITE")
	}
	port, err := qaCallbackOfferPort(invite.body)
	if err != nil {
		t.Fatal(err)
	}
	mediaCtx, cancel := context.WithCancel(ctx)
	leg := &qaTransferLeg{rtp: r.rtp, peer: qaLoopback(port), seed: sha256.Sum256([]byte{identity}), cancel: cancel}
	done := make(chan struct{})
	go func() {
		defer close(done)
		leg.send(mediaCtx)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return leg
}
