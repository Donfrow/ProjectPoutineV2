package callmedia

import (
	"encoding/binary"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

// Each fixed test leg has its own switch socket, endpoint socket and SSRC.
// The two listening legs are independent of the supervisor talk leg.
type rtpLeg struct {
	endpoint, relay *net.UDPConn
	ssrc            uint32
}

func newLeg(t *testing.T, ssrc uint32) rtpLeg {
	socket := func() *net.UDPConn {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		check(t, err)
		t.Cleanup(func() { c.Close() })
		return c
	}
	return rtpLeg{socket(), socket(), ssrc}
}
func header(ssrc uint32, seq uint16) [12]byte {
	h := [12]byte{0x80, 0} // RTP v2, static payload type 0 (PCMU)
	binary.BigEndian.PutUint16(h[2:], seq)
	binary.BigEndian.PutUint32(h[4:], uint32(seq)*160)
	binary.BigEndian.PutUint32(h[8:], ssrc)
	return h
}
func (l rtpLeg) reverse() rtpLeg { return rtpLeg{l.relay, l.endpoint, l.ssrc + 100} }
func (l rtpLeg) send(t *testing.T, seq uint16, audio PCMU) {
	t.Helper()
	h := header(l.ssrc, seq)
	_, err := l.endpoint.WriteToUDP(append(h[:], audio[:]...), l.relay.LocalAddr().(*net.UDPAddr))
	check(t, err)
}
func (l rtpLeg) receive(t *testing.T, seq uint16) (PCMU, bool) {
	t.Helper()
	var packet [173]byte
	check(t, l.relay.SetReadDeadline(time.Now().Add(2*time.Second)))
	n, from, err := l.relay.ReadFromUDP(packet[:])
	check(t, err)
	if n != 172 || from.AddrPort() != l.endpoint.LocalAddr().(*net.UDPAddr).AddrPort() || [12]byte(packet[:12]) != header(l.ssrc, seq) {
		return PCMU{}, false
	}
	return PCMU(packet[12:172]), true
}
func (l rtpLeg) expect(t *testing.T, seq uint16, want PCMU) {
	t.Helper()
	audio, ok := l.reverse().receive(t, seq)
	if !ok || audio != want {
		t.Fatalf("unexpected RTP audio on leg %d sequence %d", l.ssrc, seq)
	}
}
func (l rtpLeg) quiet(t *testing.T) {
	t.Helper()
	check(t, l.endpoint.SetReadDeadline(time.Now().Add(35*time.Millisecond)))
	var buf [256]byte
	_, _, err := l.endpoint.ReadFromUDP(buf[:])
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("leg %d expected no packets, got %v", l.ssrc, err)
	}
}

func TestThreePartyLoopbackRTP(t *testing.T) {
	agent, customer, talk := newLeg(t, 1), newLeg(t, 2), newLeg(t, 3)
	hearAgent, hearCustomer := newLeg(t, 4), newLeg(t, 5)
	k := key(10)
	state := allowed(k)
	state.Record = false
	b, err := Open(k, func(Binding, Principal) State { return state }, &failed{}, time.Now)
	check(t, err)
	a, c, v := loop(t, 400), loop(t, 800), loop(t, 1200)
	// A valid-looking supervisor packet from the customer port cannot join.
	rtpLeg{customer.endpoint, talk.relay, talk.ssrc}.send(t, 0, v)
	if _, ok := talk.receive(t, 0); ok {
		t.Fatal("cross-leg RTP accepted")
	}
	var seq uint16
	exchange := func(beforeDelivery func()) error {
		seq++
		ticket, err := b.Begin(k)
		if err != nil {
			return err
		}
		agent.send(t, seq, a)
		customer.send(t, seq, c)
		talk.send(t, seq, v)
		if beforeDelivery != nil {
			beforeDelivery()
		}
		read := func(l rtpLeg) PCMU {
			pcm, ok := l.receive(t, seq)
			if !ok {
				t.Fatalf("bad inbound RTP on leg %d", l.ssrc)
			}
			return pcm
		}
		out, err := b.Deliver(ticket, read(agent), read(customer), read(talk), sup)
		if err != nil {
			return err
		}
		agent.reverse().send(t, seq, out.ToAgent)
		customer.reverse().send(t, seq, out.ToCustomer)
		if out.Mode != Off {
			if out.Recipient != sup {
				t.Fatal("wrong supervisor session")
			}
			hearAgent.reverse().send(t, seq, out.MonitorAgent)
			hearCustomer.reverse().send(t, seq, out.MonitorCustomer)
		}
		return nil
	}
	mix := func(p PCMU) PCMU {
		for i := range p {
			p[i] = encode(decode(p[i]) + decode(v[i]))
		}
		return p
	}
	for _, mode := range []Mode{Listen, Coach, Barge, Coach} {
		check(t, b.Monitor(sup, mode))
		check(t, exchange(nil))
		wantA, wantC := c, a
		if mode != Listen {
			wantA = mix(c)
		}
		if mode == Barge {
			wantC = mix(a)
		}
		agent.expect(t, seq, wantA)
		customer.expect(t, seq, wantC)
		hearAgent.expect(t, seq, a)
		hearCustomer.expect(t, seq, c)
	}
	// Revoke while the packets are waiting on the relay sockets.
	if exchange(func() { state.Listen = false }) == nil {
		t.Fatal("forwarded revoked frame")
	}
	check(t, exchange(nil))
	agent.expect(t, seq, c)
	customer.expect(t, seq, a)
	hearAgent.quiet(t)
	hearCustomer.quiet(t)
	state.Listen = true
	check(t, b.Monitor(sup, Listen))
	if exchange(func() { check(t, b.End(k)) }) == nil || exchange(nil) == nil {
		t.Fatal("forwarded after end")
	}
	for _, l := range []rtpLeg{agent, customer, talk, hearAgent, hearCustomer} {
		l.quiet(t)
	}
}
