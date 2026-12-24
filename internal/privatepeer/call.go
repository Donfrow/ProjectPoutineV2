// Package privatepeer connects one local switch stream to one authorized SIP
// endpoint. Signaling and media stay pinned to the destination IPv4 address.
package privatepeer

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"projectpoutinev2/internal/callbacknative"
)

// Only a correlated ringing timeout is a proved customer no-answer.
// Errors after submission without a conclusive response stay ambiguous.
var (
	ErrUnanswered = errors.New("private peer rang unanswered")
	ErrBusy       = errors.New("private peer busy")
	ErrDeclined   = errors.New("private peer declined")
	ErrPlatform   = errors.New("private SIP setup failed")
)
var errProtocol = errors.New("private SIP exchange failed")

type Call struct {
	signal, local, remote                     *net.UDPConn
	peer, switchAddr                          netip.AddrPort
	target, from, to, contact, callID, branch string
	done                                      chan struct{}
	once                                      sync.Once
}

func (c *Call) Port() int             { return c.local.LocalAddr().(*net.UDPAddr).Port }
func (c *Call) Done() <-chan struct{} { return c.done }
func (c *Call) Close()                { c.stop(true) }
func (c *Call) stop(sendBye bool) {
	c.once.Do(func() {
		c.local.Close()
		c.remote.Close()
		if sendBye {
			c.send("BYE", c.to, branch(), "")
		}
		c.signal.Close()
		close(c.done)
	})
}

func branch() string { return "z9hG4bK-" + rand.Text() }

// Dial expects a target already selected by the scoped dispatch allowlist.
// The context bounds setup only. The owner must close a successful call.
func Dial(ctx context.Context, target string, localRTP *net.UDPAddr) (*Call, error) {
	// Limit the loopback side to the configured switch RTP pool, just as
	// localsip.LoopbackPCMUOfferPort does for incoming offers.
	if !callbacknative.ValidTarget(target) || localRTP == nil || !localRTP.IP.Equal(net.IPv4(127, 0, 0, 1)) ||
		localRTP.Port < 16384 || localRTP.Port > 16407 || localRTP.Port%2 != 0 {
		return nil, errProtocol
	}
	_, host, _ := strings.Cut(target, "@")
	return dial(ctx, target, netip.MustParseAddrPort(host), netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(localRTP.Port)))
}

func dial(ctx context.Context, target string, peer, local netip.AddrPort) (*Call, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sig, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(peer))
	if err != nil {
		return nil, ErrPlatform
	}
	ip := sig.LocalAddr().(*net.UDPAddr).IP
	ext, err := mediaSocket(ip)
	if err != nil {
		sig.Close()
		return nil, ErrPlatform
	}
	loop, err := mediaSocket(net.IPv4(127, 0, 0, 1))
	if err != nil {
		sig.Close()
		ext.Close()
		return nil, ErrPlatform
	}
	contact := "<sip:callback@" + sig.LocalAddr().String() + ">"
	c := &Call{signal: sig, local: loop, remote: ext, peer: peer, switchAddr: local, target: target,
		from: contact + ";tag=" + rand.Text(), contact: contact, callID: rand.Text() + "@" + ip.String(), branch: branch(), done: make(chan struct{})}
	id := time.Now().UnixNano()
	sdp := fmt.Sprintf("v=0\r\no=- %d %d IN IP4 %s\r\ns=Callback\r\nc=IN IP4 %s\r\nt=0 0\r\nm=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=sendrecv\r\n", id, id, ip, ip, ext.LocalAddr().(*net.UDPAddr).Port)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err = c.establish(ctx, sdp); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Call) send(method, to, transaction, body string) error {
	n := 1
	if method == "BYE" {
		n = 2
	}
	content := ""
	if body != "" {
		content = "Content-Type: application/sdp\r\n"
	}
	packet := fmt.Sprintf("%s %s SIP/2.0\r\nVia: SIP/2.0/UDP %s;branch=%s;rport\r\nMax-Forwards: 1\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\nContact: %s\r\n%sContent-Length: %d\r\n\r\n%s",
		method, c.target, c.signal.LocalAddr(), transaction, c.from, to, c.callID, n, method, c.contact, content, len(body), body)
	_, err := c.signal.Write([]byte(packet))
	return err
}

func (c *Call) establish(ctx context.Context, sdp string) error {
	to := "<" + c.target + ">"
	next := time.Now()
	retry := 500 * time.Millisecond
	ringing := ""
	provisional, sent := false, false
	for {
		if ctx.Err() != nil {
			if sent {
				c.send("CANCEL", to, c.branch, "")
				go c.clearLateAnswer()
			} else {
				c.stop(false)
			}
			return ctx.Err()
		}
		now := time.Now()
		if !provisional && !now.Before(next) {
			if c.send("INVITE", to, c.branch, sdp) != nil {
				c.stop(false)
				if !sent {
					return ErrPlatform
				}
				return errProtocol
			}
			next = now.Add(retry)
			retry = min(retry*2, 4*time.Second)
			sent = true
		}
		m, err := c.read(now.Add(100 * time.Millisecond))
		if err != nil {
			if e, ok := err.(net.Error); ok && e.Timeout() {
				continue
			}
			c.stop(false)
			return errProtocol
		}
		code := c.status(m)
		if code == 0 {
			continue
		}
		if code < 200 {
			provisional = true
			if code == 180 && param(m["to"], "tag") != "" {
				ringing = m["to"]
			}
			continue
		}
		if code >= 300 {
			ackErr := c.send("ACK", m["to"], c.branch, "")
			c.stop(false)
			if ackErr == nil && ctx.Err() == nil && (ringing == "" || ringing == m["to"]) {
				switch code {
				case 480:
					if ringing != "" && noAnswerReason(m["reason"]) {
						return ErrUnanswered
					}
				case 486, 600:
					return ErrBusy
				case 603:
					return ErrDeclined
				case 401, 403, 404, 407, 415, 488, 500, 501, 502, 503, 505:
					return ErrPlatform
				}
			}
			return errProtocol
		}
		c.to = m["to"]
		media, ok := parseMedia(m["body"], c.peer.Addr())
		if c.send("ACK", c.to, branch(), "") != nil || ctx.Err() != nil || code != 200 || !ok || !strings.EqualFold(m["content-type"], "application/sdp") || m["record-route"] != "" || !c.directContact(m["contact"]) {
			c.stop(true)
			return errProtocol
		}
		go c.listen()
		go c.relay(c.local, c.remote, c.switchAddr, media)
		go c.relay(c.remote, c.local, media, c.switchAddr)
		return nil
	}
}

// A 200 may cross CANCEL. Acknowledge and terminate it without opening media.
func (c *Call) clearLateAnswer() {
	defer c.stop(false)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m, err := c.read(deadline)
		if err != nil {
			return
		}
		code := c.status(m)
		if code >= 300 {
			c.send("ACK", m["to"], c.branch, "")
			return
		}
		if code >= 200 {
			c.send("ACK", m["to"], branch(), "")
			c.send("BYE", m["to"], branch(), "")
			return
		}
	}
}

func (c *Call) directContact(value string) bool {
	uri := value
	if strings.HasPrefix(value, "<") {
		if !strings.HasSuffix(value, ">") {
			return false
		}
		uri = value[1 : len(value)-1]
	}
	uri = strings.TrimSuffix(uri, ";transport=udp")
	if !strings.Contains(uri, ":5060") && c.peer.Port() == 5060 {
		uri += ":5060"
	}
	return uri == c.target
}

func (c *Call) status(m message) int {
	fields := strings.Fields(m["start"])
	if len(fields) < 2 || fields[0] != "SIP/2.0" || len(fields[1]) != 3 || m["call-id"] != c.callID || m["cseq"] != "1 INVITE" ||
		param(m["via"], "branch") != c.branch || param(m["from"], "tag") != param(c.from, "tag") {
		return 0
	}
	code, _ := strconv.Atoi(fields[1])
	if code < 100 || code > 699 || (code >= 200 && (param(m["to"], "tag") == "" || !strings.HasPrefix(m["to"], "<"+c.target+">;"))) {
		return 0
	}
	return code
}

func (c *Call) listen() {
	defer c.stop(false)
	for {
		m, err := c.read(time.Time{})
		if err != nil {
			return
		}
		if c.status(m) == 200 && m["to"] == c.to {
			c.send("ACK", c.to, branch(), "")
			continue
		}
		seq, method, _ := strings.Cut(m["cseq"], " ")
		n, err := strconv.ParseUint(seq, 10, 31)
		if err != nil || n == 0 || method != "BYE" || m["start"] != "BYE "+strings.Trim(c.contact, "<>")+" SIP/2.0" || m["call-id"] != c.callID ||
			param(m["to"], "tag") != param(c.from, "tag") || param(m["from"], "tag") != param(c.to, "tag") || param(m["via"], "branch") == "" {
			continue
		}
		fmt.Fprintf(c.signal, "SIP/2.0 200 OK\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\nContent-Length: 0\r\n\r\n", m["via"], m["from"], m["to"], c.callID, m["cseq"])
		return
	}
}

type message map[string]string

func param(value, key string) string {
	var found string
	for _, p := range strings.Split(value, ";")[1:] {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		if strings.EqualFold(k, key) {
			if found != "" {
				return ""
			}
			found = v
		}
	}
	return found
}

func (c *Call) read(deadline time.Time) (message, error) {
	var buf [8193]byte
	c.signal.SetReadDeadline(deadline)
	n, err := c.signal.Read(buf[:])
	if err != nil || n == len(buf) {
		return nil, err
	}
	header, body, ok := strings.Cut(string(buf[:n]), "\r\n\r\n")
	if !ok {
		return nil, nil
	}
	lines := strings.Split(header, "\r\n")
	m := message{"start": lines[0], "body": body}
	for _, line := range lines[1:] {
		k, v, ok := strings.Cut(line, ":")
		k = strings.ToLower(strings.TrimSpace(k))
		if !ok || strings.ContainsAny(line, "\r\n\x00") || k == "" {
			return nil, nil
		}
		switch k {
		case "i":
			k = "call-id"
		case "v":
			k = "via"
		case "t":
			k = "to"
		case "f":
			k = "from"
		case "m":
			k = "contact"
		case "l":
			k = "content-length"
		case "c":
			k = "content-type"
		}
		if _, exists := m[k]; exists {
			return nil, nil
		}
		m[k] = strings.TrimSpace(v)
	}
	if m["content-length"] != strconv.Itoa(len(body)) {
		return nil, nil
	}
	return m, nil
}

// Accept one Q.850 cause. A generic 480 can also mean unreachable.
func noAnswerReason(reason string) bool {
	parts := strings.Split(reason, ";")
	if len(parts) < 2 || len(parts) > 3 || !strings.EqualFold(strings.TrimSpace(parts[0]), "Q.850") || !strings.EqualFold(strings.TrimSpace(parts[1]), "cause=19") {
		return false
	}
	if len(parts) == 2 {
		return true
	}
	text := strings.TrimSpace(parts[2])
	return len(text) >= 7 && strings.EqualFold(text[:6], "text=\"") && text[len(text)-1] == '"' && !strings.ContainsAny(text[6:len(text)-1], "\",")
}
