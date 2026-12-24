package main

import (
	"bufio"
	"fmt"
	"net"
	vm "projectpoutinev2/internal/voicemailreturn"
	"strings"
	"testing"
	"time"
)

func TestReturnNativeMarker(t *testing.T) {
	p := vm.Permit{Attempt: testCoreID, RecipientLeg: testLegID}
	for _, marker := range []string{"v2-voicemail-return", eslStationID} {
		a, b := net.Pipe()
		_ = a.SetDeadline(time.Now().Add(time.Second))
		go func() {
			defer b.Close()
			r := bufio.NewReader(b)
			for _, value := range []string{"true", marker, p.Attempt} {
				if _, err := r.ReadString('\n'); err != nil {
					return
				}
				if _, err := r.ReadString('\n'); err != nil {
					return
				}
				fmt.Fprintf(b, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(value), value)
			}
		}()
		ok := returnRecipient(a, bufio.NewReader(a), p)
		a.Close()
		if ok != (marker == "v2-voicemail-return") {
			t.Fatal("recipient marker mismatch")
		}
	}
}

func TestReturnDialAndRecipient(t *testing.T) {
	now := time.Now()
	p := vm.Permit{State: "dialing", Attempt: testCoreID, Recipient: testLeg(3), RecipientLeg: testLegID, Deadline: now.Add(4 * time.Second)}
	dial := returnDial(p, now)
	if !strings.HasSuffix(dial, "sip:recipient-"+p.Recipient+"@127.0.0.1:5091 &park()") || returnDial(p, p.Deadline) != "" {
		t.Fatal("dial binding")
	}
	bad := p
	bad.Recipient = "remote@example.org"
	if returnDial(bad, now) != "" {
		t.Fatal("accepted arbitrary target")
	}
	for _, pickup := range []bool{true, false} {
		f := returnFixture{pickup: pickup, port: 20000}
		request := func(method string) string {
			return method + " sip:recipient-" + p.Recipient + "@127.0.0.1:5091 SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:5060\r\nTo: <sip:recipient@127.0.0.1>\r\nFrom: <sip:local@127.0.0.1>;tag=a\r\nCall-ID: " + p.RecipientLeg + "\r\nCSeq: 1 " + method + "\r\n\r\n"
		}
		a, done := f.reply(request("INVITE"))
		if done || len(a) != 1 || strings.Contains(a[0], "200 OK") != pickup || strings.Contains(a[0], "180 Ringing") == pickup {
			t.Fatal("unexpected INVITE result")
		}
		if b, _ := f.reply(request("INVITE")); len(b) != 1 || b[0] != a[0] {
			t.Fatal("changed response")
		}
		if b, _ := f.reply(strings.ReplaceAll(request("BYE"), p.RecipientLeg, testLeg(7))); len(b) != 0 {
			t.Fatal("foreign leg")
		}
		if pickup {
			if b, end := f.reply(request("BYE")); len(b) != 1 || !end {
				t.Fatal("pickup termination")
			}
		} else {
			if b, end := f.reply(request("CANCEL")); len(b) != 2 || end || !strings.Contains(b[1], "487") {
				t.Fatal("no-answer termination")
			}
			if _, end := f.reply(request("ACK")); !end {
				t.Fatal("missing ACK")
			}
		}
	}
}
