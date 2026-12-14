//go:build linux && amd64

package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCallbackRecipientAcceptanceReplay(t *testing.T) {
	t.Run("late datagram and exact replay never ring", func(t *testing.T) {
		sender, recipient := qaRecipientAcceptanceSockets(t)
		attempt, callID := qaCallbackUUID(t), qaCallbackUUID(t)
		armedAt := time.Now().Add(-2 * time.Second)
		recipient.permit = qaNewRecipientPermit(attempt, callID, armedAt, armedAt.Add(time.Second))
		invite := qaRecipientAcceptanceInvite(recipient, attempt, callID, "z9hG4bK-late")
		for i := 0; i < 2; i++ {
			qaSendRecipientAcceptanceInvite(t, sender, recipient, invite)
			qaExpectRecipientAcceptanceQuiet(t, recipient)
		}
		decisions := recipient.permit.decisions
		if len(decisions) != 2 || decisions[0].reason != "late-arrival" || decisions[1].reason != "late-arrival" ||
			len(recipient.inviteArrivals) != 2 {
			t.Fatalf("both exact datagrams must have late receive evidence: %+v", decisions)
		}
		qaAssertRecipientUnaccepted(t, recipient)
		qaExpectNoRecipientAcceptanceReply(t, sender)
	})

	t.Run("wrong identity, cached replay and conflicting transactions", func(t *testing.T) {
		sender, recipient := qaRecipientAcceptanceSockets(t)
		attempt, callID := qaCallbackUUID(t), qaCallbackUUID(t)
		armedAt := time.Now()
		recipient.permit = qaNewRecipientPermit(attempt, callID, armedAt, armedAt.Add(6*time.Second))
		const branch = "z9hG4bK-recipient"
		wrongID := qaRecipientAcceptanceInvite(recipient, attempt, qaCallbackUUID(t), branch)
		qaSendRecipientAcceptanceInvite(t, sender, recipient, wrongID)
		qaExpectRecipientAcceptanceQuiet(t, recipient)
		qaAssertRecipientUnaccepted(t, recipient)
		if got := recipient.permit.decisions; len(got) != 1 || got[0].reason != "wrong-permit" {
			t.Fatalf("wrong Call-ID did not reach the permit decision: %+v", got)
		}
		qaExpectNoRecipientAcceptanceReply(t, sender)

		invite := qaRecipientAcceptanceInvite(recipient, attempt, callID, branch)
		qaSendRecipientAcceptanceInvite(t, sender, recipient, invite)
		accepted, err := recipient.next(time.Now().Add(time.Second))
		if err != nil || accepted.callID != callID || accepted.branch != branch || !recipient.permit.accepted {
			t.Fatalf("wrong recipient INVITE was accepted: %+v, %v", accepted, err)
		}
		recipient.reply(t, accepted, 180)
		cached := bytes.Clone(recipient.replies[accepted.qaCallbackTransaction])
		if response := qaReadRecipientAcceptanceReply(t, sender, recipient); !bytes.HasPrefix(response, []byte("SIP/2.0 180 Ringing\r\n")) || !bytes.Equal(response, cached) {
			t.Fatal("initial UDP reply did not match the ringing cache")
		}

		qaSendRecipientAcceptanceInvite(t, sender, recipient, invite)
		qaExpectRecipientAcceptanceQuiet(t, recipient)
		if response := qaReadRecipientAcceptanceReply(t, sender, recipient); !bytes.Equal(response, cached) {
			t.Fatal("exact retransmission did not return the original cached bytes")
		}

		// A header outside the parsed transaction key still changes the wire request.
		conflicting := strings.Replace(invite, "Content-Length:", "X-V2-Fixture-Variant: different\r\nContent-Length:", 1)
		qaSendRecipientAcceptanceInvite(t, sender, recipient, conflicting)
		if _, err := recipient.next(time.Now().Add(time.Second)); err == nil || !strings.Contains(err.Error(), "retransmission changed the original request") {
			t.Fatalf("changed raw retransmission was not refused: %v", err)
		}
		distinct := qaRecipientAcceptanceInvite(recipient, attempt, callID, branch+"-different")
		qaSendRecipientAcceptanceInvite(t, sender, recipient, distinct)
		qaExpectRecipientAcceptanceQuiet(t, recipient)
		qaExpectNoRecipientAcceptanceReply(t, sender)

		key := accepted.qaCallbackTransaction
		decisions := recipient.permit.decisions
		if len(decisions) != 3 || decisions[1].reason != "accepted" || decisions[2].reason != "permit-used" ||
			len(recipient.requests) != 1 || len(recipient.replies) != 1 || recipient.invite != accepted ||
			recipient.requests[key] != accepted || !bytes.Equal(recipient.replies[key], cached) ||
			recipient.uniqueDials != 1 || recipient.retransmissions != 1 || recipient.inviteFinal != 0 || len(recipient.inviteArrivals) != 5 {
			t.Fatalf("rejected requests changed the accepted transaction, cache or decision state: %+v", decisions)
		}
	})

	t.Run("cached ringing stops at the deadline", func(t *testing.T) {
		sender, recipient := qaRecipientAcceptanceSockets(t)
		attempt, callID := qaCallbackUUID(t), qaCallbackUUID(t)
		armedAt := time.Now()
		permit := qaNewRecipientPermit(attempt, callID, armedAt, armedAt.Add(400*time.Millisecond))
		recipient.permit = permit
		invite := qaRecipientAcceptanceInvite(recipient, attempt, callID, "z9hG4bK-expiring-cache")
		qaSendRecipientAcceptanceInvite(t, sender, recipient, invite)
		accepted, err := recipient.next(permit.due)
		if err != nil {
			t.Fatal(err)
		}
		recipient.reply(t, accepted, 180)
		qaReadRecipientAcceptanceReply(t, sender, recipient)
		time.Sleep(time.Until(permit.due) + 10*time.Millisecond)
		qaSendRecipientAcceptanceInvite(t, sender, recipient, invite)
		qaExpectRecipientAcceptanceQuiet(t, recipient)
		qaExpectNoRecipientAcceptanceReply(t, sender)
		if len(permit.decisions) != 1 || recipient.uniqueDials != 1 || recipient.retransmissions != 1 || len(recipient.inviteArrivals) != 2 {
			t.Fatal("expired exact retransmission did not stay on the original transaction")
		}
	})
}

func qaRecipientAcceptanceSockets(t *testing.T) (*net.UDPConn, *qaCallbackRecipient) {
	t.Helper()
	sender, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sender.Close() })
	return sender, qaOpenCallbackRecipientWithReader(t, 0, sender.LocalAddr().(*net.UDPAddr).Port, qaKernelTimestampReader)
}

func qaRecipientAcceptanceInvite(recipient *qaCallbackRecipient, attempt, callID, branch string) string {
	const body = "v=0\r\no=fixture 1 1 IN IP4 127.0.0.1\r\ns=Recipient admission QA\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio 16384 RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\n"
	return fmt.Sprintf("INVITE sip:recipient@127.0.0.1:%d SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:%d;branch=%s;rport\r\n"+
		"From: <sip:fixture@127.0.0.1>;tag=local-fixture\r\nTo: <sip:recipient@127.0.0.1>\r\nCall-ID: %s\r\nCSeq: 1 INVITE\r\n"+
		"X-Poutine-Callback-Attempt: %s\r\nContent-Type: application/sdp\r\nContent-Length: %d\r\n\r\n%s",
		recipient.port(), recipient.switchPort, branch, callID, attempt, len(body), body)
}

func qaSendRecipientAcceptanceInvite(t *testing.T, sender *net.UDPConn, recipient *qaCallbackRecipient, invite string) {
	t.Helper()
	if err := sender.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if n, err := sender.WriteToUDP([]byte(invite), qaLoopback(recipient.port())); err != nil || n != len(invite) {
		t.Fatalf("could not send exact loopback fixture: %d bytes, %v", n, err)
	}
}

func qaExpectRecipientAcceptanceQuiet(t *testing.T, recipient *qaCallbackRecipient) {
	t.Helper()
	if request, err := recipient.next(time.Now().Add(200 * time.Millisecond)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("unexpected new recipient request or read error: %s, %v", request.method, err)
	}
}

func qaAssertRecipientUnaccepted(t *testing.T, recipient *qaCallbackRecipient) {
	t.Helper()
	if recipient.permit.accepted || recipient.invite != (qaCallbackSIPRequest{}) || recipient.inviteFinal != 0 ||
		len(recipient.requests) != 0 || len(recipient.replies) != 0 || recipient.uniqueDials != 0 || recipient.retransmissions != 0 {
		t.Fatal("rejected datagram changed recipient dialog, ring cache or counters")
	}
}

func qaExpectNoRecipientAcceptanceReply(t *testing.T, sender *net.UDPConn) {
	t.Helper()
	if err := sender.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var packet [2048]byte
	if _, _, err := sender.ReadFromUDP(packet[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected no SIP reply on loopback, got %v", err)
	}
}

func qaReadRecipientAcceptanceReply(t *testing.T, sender *net.UDPConn, recipient *qaCallbackRecipient) []byte {
	t.Helper()
	if err := sender.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var packet [2048]byte
	n, peer, err := sender.ReadFromUDP(packet[:])
	if err != nil || peer == nil || peer.Port != recipient.port() || !peer.IP.Equal(qaLoopback(0).IP) {
		t.Fatalf("response did not come from the exact loopback recipient: %v, %v", peer, err)
	}
	return packet[:n]
}
