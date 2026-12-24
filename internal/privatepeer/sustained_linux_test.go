package privatepeer

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// Exercise the isolated relay only. No production station authorization,
// switch lease or controller deadline is modified by this test.
func TestSustainedPrivateLoopback(t *testing.T) {
	if os.Getenv("V2_TEST_CALLBACK_SOAK") != "1" {
		t.Skip("opt in to wall-clock relay qualification")
	}
	f := start(t)
	put(t, f.peer, f.client, f.reply(200))
	if ack, _ := receive(t, f.peer); !strings.HasPrefix(ack, "ACK ") {
		t.Fatal("missing ACK")
	}
	r := <-f.outcome
	if r.err != nil {
		t.Fatal(r.err)
	}
	defer r.c.Close()
	f.cancel()
	local := netip.AddrPortFrom(addr(f.sw).Addr(), uint16(r.c.Port()))
	packet := bytes.Repeat([]byte{0xff}, 172)
	packet[0], packet[1] = 0x80, 0
	startTime := time.Now()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for n := 0; n < 1750; n++ {
		select {
		case <-r.c.Done():
			t.Fatal("early disconnect")
		case <-tick.C:
		}
		binary.BigEndian.PutUint16(packet[2:4], uint16(n))
		binary.BigEndian.PutUint32(packet[4:8], uint32(160*n))
		packet[11] = 1
		put(t, f.sw, local, string(packet))
		if b, src := receive(t, f.media); b != string(packet) || src != f.relay {
			t.Fatal("forward packet mismatch", n)
		}
		packet[11] = 2
		put(t, f.media, f.relay, string(packet))
		if b, src := receive(t, f.sw); b != string(packet) || src != local {
			t.Fatal("reverse packet mismatch", n)
		}
	}
	if time.Since(startTime) <= 30*time.Second {
		t.Fatal("missing sustained interval")
	}
	r.c.Close()
	if bye, _ := receive(t, f.peer); !strings.HasPrefix(bye, "BYE ") {
		t.Fatal("missing disconnect")
	}
	t.Log("1750 packets each way, no mismatch, relay disconnected")
}
