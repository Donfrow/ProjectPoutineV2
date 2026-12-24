//go:build ignore

// Fixed loopback probes only, executed in the previously verified V2 switch pod.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"projectpoutinev2/internal/localsip"
)

func addr(port int) *net.UDPAddr { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port} }
func must(err error) {
	if err != nil {
		panic(err)
	}
}
func socket() *net.UDPConn { c, e := net.ListenUDP("udp4", addr(0)); must(e); return c }
func id() string           { var b [16]byte; _, e := rand.Read(b[:]); must(e); return fmt.Sprintf("%x", b) }

// No arbitrary targets or redirects. A local SIP 404 proves the private
// survey extension cannot be reached from the public dialplan context.
func private() {
	s, r := socket(), socket()
	defer s.Close()
	defer r.Close()
	const uri = "sip:9358@127.0.0.1:5060"
	call := id() + "@127.0.0.1"
	branch := "z9hG4bK-" + id()
	contact := fmt.Sprintf("<sip:u1@%s>", s.LocalAddr())
	from := contact + ";tag=" + id()
	sdp := fmt.Sprintf("v=0\r\no=u1 1 1 IN IP4 127.0.0.1\r\ns=u1\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=sendrecv\r\n", r.LocalAddr().(*net.UDPAddr).Port)
	send := func(method, to, body string, seq int, key string) {
		mime := ""
		if body != "" {
			mime = "Content-Type: application/sdp\r\n"
		}
		pkt := fmt.Sprintf("%s %s SIP/2.0\r\nVia: SIP/2.0/UDP %s;rport;branch=%s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\nContact: %s\r\nMax-Forwards: 70\r\n%sContent-Length: %d\r\n\r\n%s", method, uri, s.LocalAddr(), key, from, to, call, seq, method, contact, mime, len(body), body)
		_, e := s.WriteToUDP([]byte(pkt), addr(5060))
		must(e)
	}
	send("INVITE", "<"+uri+">", sdp, 1, branch)
	must(s.SetReadDeadline(time.Now().Add(3 * time.Second)))
	var b [8192]byte
	for {
		n, p, e := s.ReadFromUDP(b[:])
		must(e)
		if p.String() != addr(5060).String() {
			panic("non-loopback SIP source")
		}
		head, _, _ := strings.Cut(string(b[:n]), "\r\n\r\n")
		lines := strings.Split(head, "\r\n")
		fields := map[string]string{}
		for _, line := range lines[1:] {
			k, v, ok := strings.Cut(line, ":")
			if ok {
				fields[strings.ToLower(k)] = strings.TrimSpace(v)
			}
		}
		if fields["call-id"] != call || fields["cseq"] != "1 INVITE" || !strings.Contains(fields["via"], branch) {
			panic("mismatched SIP transaction")
		}
		if strings.HasPrefix(lines[0], "SIP/2.0 1") {
			continue
		}
		if !strings.Contains(fields["to"], ";tag=") {
			panic("missing response tag")
		}
		if strings.HasPrefix(lines[0], "SIP/2.0 2") {
			send("ACK", fields["to"], "", 1, "z9hG4bK-"+id())
			send("BYE", fields["to"], "", 2, "z9hG4bK-"+id())
			panic("private survey answered")
		}
		send("ACK", fields["to"], "", 1, branch)
		if !strings.HasPrefix(lines[0], "SIP/2.0 404 ") {
			panic("expected 404, received " + lines[0])
		}
		fmt.Println("private 9358 rejected 404")
		return
	}
}

type call struct {
	s, r *net.UDPConn
	d    *localsip.Dialog
	peer *net.UDPAddr
}

func (c *call) close(ctx context.Context) { c.d.Cleanup(ctx); c.s.Close(); c.r.Close() }
func (c *call) open(ctx context.Context) error {
	c.s, c.r = socket(), socket()
	c.d = localsip.NewDialog(c.s, localsip.Echo)
	port, e := c.d.Establish(ctx, c.r.LocalAddr().(*net.UDPAddr).Port)
	if e == nil {
		c.peer = addr(port)
	}
	return e
}
func (c *call) echo(stop <-chan struct{}) {
	var packet [172]byte
	_, err := rand.Read(packet[:])
	must(err)
	packet[0] = 128
	packet[1] = 0
	for i := 12; i < len(packet); i++ {
		packet[i] = "\x9c\x1c\xae\x2e"[packet[i]&3]
	}
	matches := 0
	var b [2048]byte
	for seq := 0; seq < 40; seq++ {
		binary.BigEndian.PutUint16(packet[2:], uint16(seq))
		binary.BigEndian.PutUint32(packet[4:], uint32(seq)*160)
		_, e := c.r.WriteToUDP(packet[:], c.peer)
		must(e)
		until := time.Now().Add(20 * time.Millisecond)
		must(c.r.SetReadDeadline(until))
		n, peer, e := c.r.ReadFromUDP(b[:])
		if e == nil && peer.String() == c.peer.String() && n == 172 && b[1]&127 == 0 && bytes.Equal(b[12:n], packet[12:]) {
			matches++
		}
		if matches >= 5 {
			// Keep the echo application reading media through the BYE.
			go func(seq int) {
				tick := time.NewTicker(20 * time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case <-stop:
						return
					case <-tick.C:
						seq++
						binary.BigEndian.PutUint16(packet[2:], uint16(seq))
						binary.BigEndian.PutUint32(packet[4:], uint32(seq)*160)
						if _, err := c.r.WriteToUDP(packet[:], c.peer); err != nil {
							return
						}
					}
				}
			}(seq)
			return
		}
		time.Sleep(time.Until(until))
	}
	panic("missing matched PCMU echo")
}

func probe(ctx context.Context) {
	private()
	time.Sleep(1100 * time.Millisecond)
	// Sofia checks sess_count >= sess_max after allocating the inbound session. The eighth INVITE reaches that boundary.
	var calls [7]call
	stop := make(chan struct{})
	defer close(stop)
	for i := range calls {
		c := &calls[i]
		err := c.open(ctx)
		defer c.close(ctx)
		fmt.Printf("admission %d %v\n", i+1, err)
		must(err)
		c.echo(stop)
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Println("seven independent PCMU echoes")
	time.Sleep(1100 * time.Millisecond)
	var extra call
	err := extra.open(ctx)
	defer extra.close(ctx)
	if err == nil || err.Error() != "SIP INVITE returned 503" {
		panic(fmt.Sprintf("expected 503 at capacity, received %v", err))
	}
	fmt.Println("eighth rejected 503")
	for i := range calls {
		must(calls[i].d.TerminateConfirmed(ctx))
		fmt.Println("confirmed BYE", i+1)
	}
	time.Sleep(1100 * time.Millisecond)
	var final call
	err = final.open(ctx)
	defer final.close(ctx)
	must(err)
	final.echo(stop)
	must(final.d.TerminateConfirmed(ctx))
	fmt.Println("recovery echo verified")
}
func main() {
	if os.Geteuid() != 65532 || os.Getenv("U1_LOOPBACK") != "1" {
		panic("isolated V2 only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 28*time.Second)
	defer cancel()
	probe(ctx)
}
