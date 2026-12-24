package stationrelay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"projectpoutinev2/internal/callbacknative"
	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/privatepeer"
)

// StartPrivateRecipient reserves the guarded Sofia loopback port before originate.
// Only the kernel-stamped INVITE accepted by the native switch may reach a peer.
// The call lives under the service context after dispatch returns.
func StartPrivateRecipient(lifetime, setup context.Context, d callbacknative.Dispatch, admit, report func(string) bool, end func()) (context.CancelFunc, error) {
	return StartPrivateRecipientWithCustody(lifetime, setup, d, admit, report, end, nil, nil)
}

// StartPrivateRecipientWithCustody allows an established SIP dialog to survive
// admission only after local bridge confirmation and an independent SQL witness.
// Neither signal can authorize dialing, a new INVITE or a second bridge.
func StartPrivateRecipientWithCustody(lifetime, setup context.Context, d callbacknative.Dispatch, admit, report func(string) bool, end func(), committed <-chan struct{}, proof func(context.Context) (time.Time, error)) (context.CancelFunc, error) {
	if (committed == nil) != (proof == nil) || (committed != nil && time.Until(d.Deadline) > 30*time.Second) {
		return nil, errors.New("invalid private recipient custody")
	}
	if !callbacknative.ValidTarget(d.Target) || time.Until(d.Deadline) < time.Second {
		return nil, errors.New("invalid private recipient scope")
	}
	socket, err := openTimestampedRecipientSocket()
	if err != nil {
		return nil, err
	}
	stopAt := d.Deadline.Add(2 * time.Second)
	if proof != nil {
		stopAt = d.Deadline.Add(15 * time.Minute)
	}
	call, cancel := context.WithDeadline(lifetime, stopAt)
	end = sync.OnceFunc(end)
	go func() {
		defer cancel()
		defer socket.Close()
		stop := context.AfterFunc(call, func() { socket.Close() })
		defer stop()
		scope := RecipientAdmissionScope{Attempt: d.Attempt, Recipient: d.RecipientLeg, OriginalDeadline: d.Deadline, EffectiveDeadline: d.Deadline}
		if socket.SetDeadline(d.Deadline) != nil {
			return
		}
		packet, ns, err := readTimestampedRecipientDatagram(socket)
		if err != nil || ns <= 0 || ns/1000 >= d.Deadline.UnixMicro() || setup.Err() != nil {
			return
		}
		invite, err := parseRecipientAdmissionSIP(scope, packet)
		if err != nil || invite.method != "INVITE" {
			return
		}
		_, offer, _ := strings.Cut(string(packet), "\r\n\r\n")
		port, err := localsip.LoopbackPCMUOfferPort(offer)
		if err != nil {
			return
		}
		command := fmt.Sprintf("poutine_callback_guard recipient-admit %s %s %s %s %d %d %x", d.Attempt, d.SwitchCore, d.RecipientLeg, invite.branch, invite.cseq, ns/1000, sha256.Sum256(packet))
		if !admit(command) || writeRecipientSIP(socket, invite, "100 Trying", invite.to) != nil {
			return
		}
		to := invite.to + ";tag=private-" + d.RecipientLeg
		dial, stopDial := context.WithDeadline(setup, d.Deadline.Add(-2*time.Second))
		defer stopDial()
		// Never let a slow remote endpoint delay a local SIP CANCEL. Hand
		// the socket back to the established dialog before sending 200.
		done := make(chan struct{})
		stopped := make(chan bool, 1)
		go func() {
			stopped <- cancelPrivateInvite(socket, scope, invite, packet, to, done, stopDial)
		}()
		peer, err := privatepeer.Dial(dial, d.Target, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		close(done)
		_ = socket.SetReadDeadline(time.Now())
		if <-stopped {
			if peer != nil {
				peer.Close()
			}
			return
		}
		_ = socket.SetReadDeadline(d.Deadline)
		if err != nil {
			status := privateFailure(err, report)
			_ = writeRecipientSIP(socket, invite, status, to)
			return
		}
		defer peer.Close()
		if setup.Err() != nil || call.Err() != nil {
			return
		}
		response := recipientParkResponse(invite, to, peer.Port())
		if writeRecipientSIPBytes(socket, response) != nil {
			return
		}
		if proof != nil {
			// BYE can arrive later than the original INVITE. Never change the
			// effective deadline used for original INVITE retransmission.
			scope.OriginalDeadline = stopAt
			gate, _ := setup.Deadline()
			go func() {
				watchPrivateCustody(call, d.Deadline, gate, committed, proof)
				if call.Err() == nil {
					cancel() // Close the socket and peer before attempting ESL.
					end()
				}
			}()
		}
		go func() {
			select {
			case <-peer.Done():
				if call.Err() == nil {
					end()
				}
			case <-call.Done():
			}
		}()
		if err := drainRecipientParkDialog(call, socket, scope, invite, packet, response, to, nil); err != nil && proof != nil && call.Err() == nil {
			cancel()
			peer.Close()
			end()
		}
	}()
	return cancel, nil
}

// A clock adjustment cannot buy time. Record each monotonic limit only once
// and compare the wall clock too. The first proof must arrive while admission
// is still valid. Missing evidence after promotion immediately ends custody.
func watchPrivateCustody(ctx context.Context, admission, ready time.Time, committed <-chan struct{}, proof func(context.Context) (time.Time, error)) {
	start := time.Now()
	limit := start.Add(admission.Sub(start))
	if ready.Before(limit) {
		limit = start.Add(ready.Sub(start))
	}
	if !start.Before(limit) {
		return
	}
	timer := time.NewTimer(time.Until(limit))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
		return
	case <-committed:
	}
	// Allow the independent event reader a bounded interval to commit.
	if grace := time.Now().Add(time.Second); grace.Before(limit) {
		limit = grace
	}
	var verified time.Time
	for ctx.Err() == nil {
		if !time.Now().Before(limit) {
			return
		}
		check, cancel := context.WithTimeout(ctx, min(time.Until(limit), 500*time.Millisecond))
		until, err := proof(check)
		stale := check.Err() != nil
		cancel()
		now := time.Now()
		if stale || err != nil || !now.Before(limit) {
			return
		}
		delay := 500 * time.Millisecond
		if verified.IsZero() {
			if !now.Before(admission) {
				return
			}
			if until.IsZero() {
				delay = 50 * time.Millisecond
			} else {
				if !until.After(now) || until.After(admission.Add(15*time.Minute)) {
					return
				}
				verified = until
				limit = start.Add(verified.Sub(start))
			}
		} else if !until.Equal(verified) || !now.Before(verified) {
			return
		}
		timer.Reset(min(time.Until(limit), delay))
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func cancelPrivateInvite(socket *net.UDPConn, scope RecipientAdmissionScope, original recipientAdmissionSIP, invite []byte, to string, done <-chan struct{}, stop context.CancelFunc) bool {
	for {
		packet, _, err := readTimestampedRecipientDatagram(socket)
		if err != nil {
			select {
			case <-done:
				return false
			default:
				stop()
				return true
			}
		}
		if bytes.Equal(packet, invite) {
			_ = writeRecipientSIP(socket, original, "100 Trying", original.to)
			continue
		}
		m, err := parseRecipientAdmissionSIP(scope, packet)
		if err != nil || m.method != "CANCEL" || m.from != original.from || m.to != original.to || m.branch != original.branch || m.cseq != original.cseq {
			continue
		}
		stop()
		_ = writeRecipientSIP(socket, m, "200 OK", to)
		_ = writeRecipientSIP(socket, original, "487 Request Terminated", to)
		return true
	}
}

// Deliver the local final response only after the receiver has durably
// reported its independent evidence. An ambiguous failure cannot settle.
func privateFailure(err error, report func(string) bool) string {
	switch {
	case errors.Is(err, privatepeer.ErrUnanswered) && report("no_answer"):
		return "480 Temporarily Unavailable"
	case errors.Is(err, privatepeer.ErrPlatform) && report("platform_fault"):
		return "503 Service Unavailable"
	case errors.Is(err, privatepeer.ErrBusy) && report("busy"):
		return "486 Busy Here"
	case errors.Is(err, privatepeer.ErrDeclined) && report("declined"):
		return "603 Decline"
	default:
		return "504 Server Time-out"
	}
}
