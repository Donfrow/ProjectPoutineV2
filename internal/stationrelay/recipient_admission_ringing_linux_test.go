package stationrelay

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestRingingRecipientUsesOriginalUDPTransaction(t *testing.T) {
	for _, test := range []struct {
		name        string
		deny        bool
		wrongCancel bool
	}{
		{name: "180 then CANCEL 200 and INVITE 487 followed by ACK"},
		{name: "broker refusal has no SIP response", deny: true},
		{name: "foreign CANCEL gets no response", wrongCancel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			peer, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(recipientAdmissionSender))
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			listener, err := openTimestampedRecipientSocket()
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			deadline := time.Now().Add(3 * time.Second)
			ctx, cancel := context.WithDeadline(t.Context(), deadline)
			defer cancel()
			scope := RecipientAdmissionScope{
				Nonce: "edc58494-1878-4c08-a8b8-a23f66f42ed0", Recipient: "e6b895ed-8d28-4ae0-b7e7-f6020d50339a",
				Attempt: "a9220494-4079-4db6-8567-8625953bf838", OriginalDeadline: deadline, EffectiveDeadline: deadline.Add(-time.Second),
			}
			result := make(chan error, 1)
			go func() {
				result <- ringRecipientAdmission(ctx, listener, scope, func(_ context.Context, got RecipientAdmissionScope,
					invite recipientAdmissionSIP, _ []byte, ns int64, version int, domain string) (RecipientAdmissionReceipt, error) {
					if got != scope || invite.branch != "z9hG4bK-ring" || invite.cseq != 12 || ns <= 0 || version != 2 || domain != recipientParkDomain || test.deny {
						return RecipientAdmissionReceipt{}, errors.New("isolated broker refused")
					}
					return RecipientAdmissionReceipt{}, nil
				})
			}()
			const to = "<sip:recipient@127.0.0.1:5078>"
			send := func(method, branch, destination, body string) {
				wire := fmt.Sprintf("%s %s SIP/2.0\r\nVia: %s;branch=%s\r\nFrom: <sip:station@127.0.0.1>;tag=original\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: 12 %s\r\nX-Poutine-Callback-Attempt: %s\r\nContent-Length: %d\r\n\r\n%s",
					method, recipientAdmissionTarget, recipientAdmissionVia, branch, destination, scope.Recipient, method, scope.Attempt, len(body), body)
				if _, err := peer.WriteToUDP([]byte(wire), listener.LocalAddr().(*net.UDPAddr)); err != nil {
					t.Fatal(err)
				}
			}
			read := func(status, method string) {
				t.Helper()
				_ = peer.SetReadDeadline(deadline)
				var buf [1024]byte
				n, sender, err := peer.ReadFromUDP(buf[:])
				response := string(buf[:n])
				if err != nil || !sender.IP.IsLoopback() || sender.Port != 5078 || !strings.HasPrefix(response, "SIP/2.0 "+status) ||
					!strings.Contains(response, "\r\nCSeq: 12 "+method+"\r\n") || !strings.HasSuffix(response, "\r\nContent-Length: 0\r\n\r\n") {
					t.Fatalf("unexpected original UDP response for %s %s: %q (%v)", status, method, response, err)
				}
			}
			noResponse := func() {
				t.Helper()
				_ = peer.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
				if n, _, err := peer.ReadFromUDP(make([]byte, 1024)); n != 0 || err == nil {
					t.Fatal("refused transaction received a SIP response")
				}
			}
			send("INVITE", "z9hG4bK-ring", to, "offer")
			if test.deny {
				if err := <-result; err == nil {
					t.Fatal("broker refusal did not stop the ringing peer")
				}
				noResponse()
				return
			}
			read("180 Ringing", "INVITE")
			if test.wrongCancel {
				send("CANCEL", "z9hG4bK-foreign", to, "")
				if err := <-result; err == nil {
					t.Fatal("foreign CANCEL did not stop the ringing peer")
				}
				noResponse()
				return
			}
			send("CANCEL", "z9hG4bK-ring", to, "")
			read("200 OK", "CANCEL")
			read("487 Request Terminated", "INVITE")
			send("ACK", "z9hG4bK-ring", to+";tag=recipient-ring-"+scope.Nonce, "")
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}
