package privatepeer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func socket(t *testing.T) *net.UDPConn {
	t.Helper()
	s, err := mediaSocket(net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func addr(s *net.UDPConn) netip.AddrPort { return s.LocalAddr().(*net.UDPAddr).AddrPort() }
func receive(t *testing.T, s *net.UDPConn) (string, netip.AddrPort) {
	t.Helper()
	var b [8192]byte
	s.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, p, err := s.ReadFromUDPAddrPort(b[:])
	if err != nil {
		t.Fatal(err)
	}
	return string(b[:n]), p
}
func put(t *testing.T, s *net.UDPConn, dest netip.AddrPort, data string) {
	t.Helper()
	if _, err := s.WriteToUDPAddrPort([]byte(data), dest); err != nil {
		t.Fatal(err)
	}
}

type result struct {
	c   *Call
	err error
}
type fixture struct {
	peer, sw, media *net.UDPConn
	cancel          context.CancelFunc
	target, body    string
	headers         map[string]string
	client, relay   netip.AddrPort
	outcome         chan result
}

func start(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{peer: socket(t), sw: socket(t), media: socket(t), headers: map[string]string{}, outcome: make(chan result, 1)}
	f.target = "sip:111@" + addr(f.peer).String()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	f.cancel = cancel
	t.Cleanup(cancel)
	go func() { c, err := dial(ctx, f.target, addr(f.peer), addr(f.sw)); f.outcome <- result{c, err} }()
	invite, client := receive(t, f.peer)
	f.client = client
	if !strings.HasPrefix(invite, "INVITE "+f.target+" SIP/2.0\r\n") {
		t.Fatal("invalid INVITE")
	}
	head, sdp, _ := strings.Cut(invite, "\r\n\r\n")
	for _, line := range strings.Split(head, "\r\n")[1:] {
		k, v, _ := strings.Cut(line, ": ")
		f.headers[k] = v
	}
	var ok bool
	f.relay, ok = parseMedia(sdp, addr(f.peer).Addr())
	if !ok {
		t.Fatal("invalid offer")
	}
	f.body = fmt.Sprintf("v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio %d RTP/AVP 0\r\na=sendrecv\r\n", addr(f.media).Port())
	return f
}

func (f *fixture) reply(code int) string {
	h := f.headers
	body := ""
	if code == 200 {
		body = f.body
	}
	return fmt.Sprintf("SIP/2.0 %d Response\r\nVia: %s\r\nCall-ID: %s\r\nFrom: %s\r\nTo: %s;tag=peer\r\nCSeq: 1 INVITE\r\nContact: <%s>\r\nContent-Type: application/sdp\r\nContent-Length: %d\r\n\r\n%s", code, h["Via"], h["Call-ID"], h["From"], h["To"], f.target, len(body), body)
}

func TestRelayAndHangup(t *testing.T) {
	f := start(t)
	put(t, f.peer, f.client, f.reply(180))
	put(t, f.peer, f.client, strings.Replace(f.reply(486), f.headers["Call-ID"], "wrong", 1))
	for range 2 {
		put(t, f.peer, f.client, f.reply(200))
		if ack, _ := receive(t, f.peer); !strings.HasPrefix(ack, "ACK "+f.target+" ") {
			t.Fatal("missing ACK")
		}
	}
	r := <-f.outcome
	if r.err != nil {
		t.Fatal(r.err)
	}
	defer r.c.Close()
	f.cancel()
	local := netip.AddrPortFrom(addr(f.sw).Addr(), uint16(r.c.Port()))
	pcmu := bytes.Repeat([]byte{0xff}, 172)
	pcmu[0] = 0x80
	pcmu[1] = 0
	other := socket(t)
	for _, direction := range []struct {
		from, to     *net.UDPConn
		dest, source netip.AddrPort
	}{
		{f.sw, f.media, local, f.relay}, {f.media, f.sw, f.relay, local},
	} {
		pcmu[2] = 22
		put(t, other, direction.dest, string(pcmu))
		pcmu[1] = 8
		put(t, direction.from, direction.dest, string(pcmu))
		pcmu[1] = 0
		pcmu[2] = 23
		put(t, direction.from, direction.dest, string(pcmu))
		data, src := receive(t, direction.to)
		if data != string(pcmu) || src != direction.source {
			t.Fatal("unexpected relay data or source")
		}
	}
	h := f.headers
	bye := fmt.Sprintf("BYE %s SIP/2.0\r\nVia: SIP/2.0/UDP %s;branch=z9hG4bKn\r\nCall-ID: %s\r\nFrom: %s;tag=peer\r\nTo: %s\r\nCSeq: 2 BYE\r\nContent-Length: 0\r\n\r\n", strings.Trim(h["Contact"], "<>"), addr(f.peer), h["Call-ID"], h["To"], h["From"])
	put(t, f.peer, f.client, bye)
	if response, _ := receive(t, f.peer); !strings.HasPrefix(response, "SIP/2.0 200") {
		t.Fatal("missing BYE response")
	}
	select {
	case <-r.c.Done():
	case <-time.After(time.Second):
		t.Fatal("remote hangup lost")
	}
}

func TestFinalResponses(t *testing.T) {
	for _, code := range []int{480, 486, 600, 603, 302, 401, 408, 487, 503, 200} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			f := start(t)
			f.body = strings.Replace(f.body, "127.0.0.1", "10.20.30.40", 1)
			put(t, f.peer, f.client, f.reply(code))
			r := <-f.outcome
			want := map[int]error{486: ErrBusy, 600: ErrBusy, 603: ErrDeclined, 401: ErrPlatform, 503: ErrPlatform}[code]
			if want == nil {
				want = errProtocol
			}
			if !errors.Is(r.err, want) {
				t.Fatal("incorrect classification")
			}
			if packet, _ := receive(t, f.peer); !strings.HasPrefix(packet, "ACK ") {
				t.Fatal("missing ACK")
			}
			if code == 200 {
				if packet, _ := receive(t, f.peer); !strings.HasPrefix(packet, "BYE ") {
					t.Fatal("invalid SDP session left open")
				}
			}
		})
	}
}

func TestSetupCancellation(t *testing.T) {
	f := start(t)
	put(t, f.peer, f.client, f.reply(180))
	f.cancel()
	if r := <-f.outcome; !errors.Is(r.err, context.Canceled) {
		t.Fatal("cancel classified as customer outcome")
	}
	if packet, _ := receive(t, f.peer); !strings.HasPrefix(packet, "CANCEL ") {
		t.Fatal("no cancel")
	}
	put(t, f.peer, f.client, f.reply(200))
	for _, method := range []string{"ACK ", "BYE "} {
		if packet, _ := receive(t, f.peer); !strings.HasPrefix(packet, method) {
			t.Fatal("late answer not cleared")
		}
	}
}

func TestPublicBoundary(t *testing.T) {
	for _, target := range []string{"sip:44@127.0.0.1:5060", "sip:42@8.8.8.8:5060", "sip:42@10.0.0.1:5060;transport=tcp", "tel:+123", "sip:42@example.com:5060"} {
		if _, err := Dial(context.Background(), target, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 16384}); !errors.Is(err, errProtocol) {
			t.Fatal("unsafe destination")
		}
	}
}

func TestLocalClose(t *testing.T) {
	f := start(t)
	put(t, f.peer, f.client, f.reply(200))
	r := <-f.outcome
	if r.err != nil {
		t.Fatal(r.err)
	}
	if packet, _ := receive(t, f.peer); !strings.HasPrefix(packet, "ACK ") {
		t.Fatal("missing ACK")
	}
	r.c.Close()
	r.c.Close()
	if packet, _ := receive(t, f.peer); !strings.HasPrefix(packet, "BYE "+f.target+" ") || !strings.Contains(packet, "CSeq: 2 BYE") {
		t.Fatal("missing local BYE")
	}
	select {
	case <-r.c.Done():
	default:
		t.Fatal("media still open after close")
	}
}

func TestMediaBoundary(t *testing.T) {
	for _, line := range []string{"m=audio 16001 RTP/AVP 0", "m=audio 16000 RTP/AVP 8", "m=audio 5060 RTP/AVP 0", "m=audio 16000 RTP/AVP 0\r\na=recvonly", "m=audio 16000 RTP/AVP 0\r\na=rtpmap:0 PCMA/8000", "m=audio 16000 RTP/AVP 0\r\nc=IN IP4 10.0.0.2"} {
		if _, ok := parseMedia("v=0\r\nc=IN IP4 10.0.0.1\r\n"+line+"\r\n", netip.MustParseAddr("10.0.0.1")); ok {
			t.Fatal("unsafe SDP accepted")
		}
	}
}

func TestNoAnswerRequiresDialogAndReason(t *testing.T) {
	for _, tc := range []struct {
		ring, reason string
		ok           bool
	}{
		{"peer", "Q.850;cause=19", true}, {"peer", `Q.850;cause=19;text="No answer"`, true},
		{"", "Q.850;cause=19", false}, {"other", "Q.850;cause=19", false},
		{"peer", "Q.850;cause=19;cause=17", false}, {"peer", "Q.850;cause=18", false},
	} {
		f := start(t)
		if tc.ring != "" {
			put(t, f.peer, f.client, strings.Replace(f.reply(180), "tag=peer", "tag="+tc.ring, 1))
		}
		put(t, f.peer, f.client, strings.Replace(f.reply(480), "Via:", "Reason: "+tc.reason+"\r\nVia:", 1))
		if err := (<-f.outcome).err; errors.Is(err, ErrUnanswered) != tc.ok {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}
