package stationrelay

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"projectpoutinev2/internal/privatepeer"
)

// This opt-in clock test exchanges SIP packets only between the kernel-
// timestamped loopback sockets. The SQL witness is synthetic.
func TestPrivateSustainedDialog(t *testing.T) {
	if os.Getenv("V2_TEST_CALLBACK_SOAK") != "1" {
		t.Skip("requires dedicated network namespace and wall clock")
	}
	local, err := openTimestampedRecipientSocket()
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	sw, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(recipientAdmissionSender))
	if err != nil {
		t.Fatal(err)
	}
	defer sw.Close()
	start := time.Now()
	admission := start.Add(30 * time.Second)
	expiry := start.Add(45 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), expiry)
	defer cancel()
	scope := RecipientAdmissionScope{Recipient: "10000000-0000-4000-8000-000000000003", OriginalDeadline: expiry, EffectiveDeadline: admission}
	finalTo := "<sip:y@localhost>;tag=peer"
	original := recipientAdmissionSIP{from: "<sip:x@localhost>;tag=orig", branch: "z9hG4bK-original", cseq: 4}
	send := func(verb string, n int) {
		req := fmt.Sprintf("%s sip:recipient@127.0.0.1:5078 SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:5072;branch=z9hG4bK-%s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\nContent-Length: 0\r\n\r\n", verb, verb, original.from, finalTo, scope.Recipient, n, verb)
		if _, err := sw.WriteTo([]byte(req), local.LocalAddr()); err != nil {
			t.Fatal(err)
		}
	}
	committed := make(chan struct{})
	done := make(chan error, 1)
	polls := make(chan int, 1)
	go func() {
		n := 0
		watchPrivateCustody(ctx, admission, start.Add(5*time.Second), committed, func(context.Context) (time.Time, error) { n++; return expiry, nil })
		polls <- n
	}()
	go func() {
		done <- drainRecipientParkDialog(ctx, local, scope, original, nil, nil, finalTo, func() { close(committed) })
	}()
	send("ACK", 4)
	select {
	case n := <-polls:
		t.Fatal("premature custody loss", n)
	case err := <-done:
		t.Fatal("premature dialog end", err)
	case <-time.After(35 * time.Second):
	}
	send("BYE", 5)
	sw.SetReadDeadline(time.Now().Add(2 * time.Second))
	var packet [1024]byte
	n, _, err := sw.ReadFrom(packet[:])
	if err != nil || !strings.HasPrefix(string(packet[:n]), "SIP/2.0 200 OK") {
		t.Fatal("late BYE", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	cancel()
	if n := <-polls; n < 60 {
		t.Fatal("insufficient rechecks", n)
	} else {
		t.Log("rechecks", n)
	}
}

func TestPrivateCustodyFences(t *testing.T) {
	for _, mode := range []string{"admitted", "missing-commit", "late-proof", "changed", "denied", "excess", "blocked", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				admission := start.Add(30 * time.Second)
				ready := start.Add(5 * time.Second)
				committed := make(chan struct{})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if mode != "missing-commit" {
					close(committed)
				}
				if mode == "shutdown" {
					time.AfterFunc(34*time.Second, cancel)
				}
				calls := 0
				watchPrivateCustody(ctx, admission, ready, committed, func(q context.Context) (time.Time, error) {
					calls++
					if mode == "late-proof" {
						return time.Time{}, nil
					}
					if mode == "blocked" {
						<-q.Done()
						return time.Time{}, q.Err()
					}
					if mode == "excess" {
						return admission.Add(15*time.Minute + time.Microsecond), nil
					}
					if calls == 1 {
						return time.Time{}, nil
					}
					if time.Since(start) > 31*time.Second {
						if mode == "denied" {
							return time.Time{}, nil
						}
						if mode == "changed" {
							return admission.Add(14 * time.Minute), nil
						}
					}
					return admission.Add(15 * time.Minute), nil
				})
				duration := time.Since(start)
				switch mode {
				case "admitted":
					if duration != 15*time.Minute+30*time.Second || calls < 1800 {
						t.Fatal(duration, calls)
					}
				case "missing-commit":
					if calls != 0 || duration != 5*time.Second {
						t.Fatal(duration, calls)
					}
				case "late-proof":
					if duration != time.Second {
						t.Fatal(duration)
					}
				case "changed", "denied":
					if duration <= 31*time.Second || duration > 31500*time.Millisecond {
						t.Fatal(duration)
					}
				case "shutdown":
					if duration != 34*time.Second {
						t.Fatal(duration)
					}
				case "blocked", "excess":
					if duration > 500*time.Millisecond || calls != 1 {
						t.Fatal(duration, calls)
					}
				}
			})
		})
	}
}

func TestPrivateCancelDuringDial(t *testing.T) {
	local, err := openTimestampedRecipientSocket()
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	sw, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(recipientAdmissionSender))
	if err != nil {
		t.Fatal(err)
	}
	defer sw.Close()
	cutoff := time.Now().Add(2 * time.Second)
	sw.SetDeadline(cutoff)
	local.SetDeadline(cutoff)
	s := RecipientAdmissionScope{Recipient: "10000000-0000-4000-8000-000000000003"}
	header := "CANCEL sip:recipient@127.0.0.1:5078 SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:5072;branch=z9hG4bK-real\r\nFrom: <sip:x@localhost>;tag=orig\r\nTo: <sip:y@localhost>\r\nCall-ID: " + s.Recipient + "\r\nCSeq: 4 CANCEL\r\nContent-Length: 0\r\n\r\n"
	invite, err := parseRecipientAdmissionSIP(s, []byte(header))
	if err != nil {
		t.Fatal(err)
	}
	invite.method = "INVITE"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for _, req := range []string{strings.Replace(header, "-real", "-wrong", 1), header} {
		if _, err = sw.WriteTo([]byte(req), local.LocalAddr()); err != nil {
			t.Fatal(err)
		}
	}
	if !cancelPrivateInvite(local, s, invite, nil, invite.to+";tag=end", make(chan struct{}), cancel) || ctx.Err() == nil {
		t.Fatal("CANCEL ignored")
	}
	for _, want := range []string{"SIP/2.0 200 OK", "SIP/2.0 487 Request Terminated"} {
		var b [1024]byte
		n, _, err := sw.ReadFrom(b[:])
		if err != nil || !strings.HasPrefix(string(b[:n]), want) || strings.Contains(string(b[:n]), "-wrong") {
			t.Fatal("wrong CANCEL response", err)
		}
	}
}

func TestPrivateRecipientFailureRequiresReceipt(t *testing.T) {
	for _, tc := range []struct {
		err          error
		code, result string
	}{
		{privatepeer.ErrBusy, "486", "busy"},
		{privatepeer.ErrDeclined, "603", "declined"},
		{privatepeer.ErrPlatform, "503", "platform_fault"},
		{privatepeer.ErrUnanswered, "480", "no_answer"},
		{context.Canceled, "504", ""},
		{context.DeadlineExceeded, "504", ""},
	} {
		var reported string
		got := privateFailure(tc.err, func(result string) bool { reported = result; return true })
		if !strings.HasPrefix(got, tc.code+" ") || reported != tc.result {
			t.Fatal(tc.err, got, reported)
		}
		if !strings.HasPrefix(privateFailure(tc.err, func(string) bool { return false }), "504 ") {
			t.Fatal("lost receipt changed outcome")
		}
	}
}
