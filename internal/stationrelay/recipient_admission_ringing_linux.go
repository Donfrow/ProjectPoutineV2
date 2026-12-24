package stationrelay

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"time"
)

// ReadAndRingRecipientAdmission handles the original unanswered SIP
// transaction without opening RTP or accepting the INVITE.
func ReadAndRingRecipientAdmission(ctx context.Context, ready func(), receiveScope func(context.Context) (RecipientAdmissionScope, error)) error {
	if os.Geteuid() != recipientAdmissionReaderUID || os.Getegid() != relayGID || ready == nil || receiveScope == nil {
		return errors.New("recipient ringing reader prerequisites are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	conn, err := openTimestampedRecipientSocket()
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	ready()
	scope, err := receiveScope(ctx)
	if err != nil || !scope.Valid() || !time.Now().Before(scope.EffectiveDeadline) || scope.EffectiveDeadline.Equal(scope.OriginalDeadline) {
		return errors.New("recipient ringing reader lacks an exact unexpired admission scope")
	}
	return ringRecipientAdmission(ctx, conn, scope, submitRecipientAdmissionPacket)
}

type recipientRingAdmit func(context.Context, RecipientAdmissionScope, recipientAdmissionSIP, []byte, int64, int, string) (RecipientAdmissionReceipt, error)

func ringRecipientAdmission(ctx context.Context, conn *net.UDPConn, scope RecipientAdmissionScope, admit recipientRingAdmit) error {
	admission, cancel := context.WithDeadline(ctx, scope.EffectiveDeadline)
	defer cancel()
	if err := conn.SetDeadline(scope.EffectiveDeadline); err != nil {
		return err
	}
	packet, ns, err := readTimestampedRecipientDatagram(conn)
	if err != nil || admission.Err() != nil || !validRecipientKernelTime(scope, ns) {
		return errors.New("recipient ringing reader lacked a timely loopback datagram")
	}
	invite, err := parseRecipientAdmissionSIP(scope, packet)
	if err != nil || invite.method != "INVITE" {
		return errors.New("recipient ringing reader did not receive the exact SIP INVITE")
	}
	if _, err := admit(admission, scope, invite, packet, ns, 2, recipientParkDomain); err != nil {
		return err
	}
	if admission.Err() != nil || !time.Now().Before(scope.EffectiveDeadline) {
		return errors.New("recipient ringing window closed before progress")
	}
	finalTo := invite.to + ";tag=recipient-ring-" + scope.Nonce
	ringing := recipientSIPResponse(invite, "180 Ringing", finalTo, "", "")
	if err := writeRecipientSIPBytes(conn, ringing); err != nil {
		return err
	}
	cancel()
	deadline := scope.OriginalDeadline
	if parent, ok := ctx.Deadline(); ok && parent.Before(deadline) {
		deadline = parent
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	return drainRingingRecipient(ctx, conn, scope, invite, packet, ringing, finalTo, deadline)
}

func drainRingingRecipient(ctx context.Context, conn *net.UDPConn, scope RecipientAdmissionScope, invite recipientAdmissionSIP,
	original, ringing []byte, finalTo string, deadline time.Time) error {
	terminated := recipientSIPResponse(invite, "487 Request Terminated", finalTo, "", "")
	canceled := false
	for range 12 {
		packet, _, err := readTimestampedRecipientDatagram(conn)
		if err != nil || ctx.Err() != nil || !time.Now().Before(deadline) {
			return errors.New("recipient ringing transaction lacked its original CANCEL and ACK")
		}
		message, err := parseRecipientAdmissionSIP(scope, packet)
		if err != nil || message.from != invite.from || message.branch != invite.branch || message.cseq != invite.cseq {
			return errors.New("recipient ringing traffic changed the original transaction")
		}
		switch {
		case message.method == "INVITE" && bytes.Equal(original, packet):
			response := ringing
			if canceled {
				response = terminated
			}
			if err := writeRecipientSIPBytes(conn, response); err != nil {
				return err
			}
		case message.method == "CANCEL" && message.to == invite.to:
			if err := writeRecipientSIP(conn, message, "200 OK", finalTo); err != nil {
				return err
			}
			if err := writeRecipientSIPBytes(conn, terminated); err != nil {
				return err
			}
			canceled = true
		case message.method == "ACK" && canceled && message.to == finalTo:
			return nil
		default:
			return errors.New("recipient ringing expected the original INVITE, CANCEL and final ACK")
		}
	}
	return errors.New("recipient ringing exceeded its datagram budget")
}
