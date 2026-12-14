package stationrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const recipientPeerByeTrigger = "recipient-bye.json"

var recipientPeerContact = regexp.MustCompile(`^sip:(?:[A-Za-z0-9_.+!-]+@)?127\.0\.0\.1:5072(?:;transport=udp)?$`)

type RecipientPeerByePlan struct {
	Pickup       PhysicalTerminalCustodyV6Pickup `json:"pickup"`
	CaptureUntil time.Time                       `json:"captureUntil"`
}

func recipientPeerByeContact(invite []byte) (string, error) {
	head, _, ok := strings.Cut(string(invite), "\r\n\r\n")
	var contact string
	if !ok {
		return "", errors.New("recipient BYE has no original well-framed INVITE")
	}
	for _, line := range strings.Split(head, "\r\n")[1:] {
		name, value, _ := strings.Cut(line, ":")
		switch strings.ToLower(name) {
		case "route", "record-route":
			return "", errors.New("recipient BYE requires the original loopback peer without routing")
		case "contact", "m":
			if contact != "" {
				return "", errors.New("recipient BYE original INVITE has multiple Contacts")
			}
			contact = strings.TrimSpace(value)
		}
	}
	if strings.HasPrefix(contact, "<") && strings.HasSuffix(contact, ">") {
		contact = contact[1 : len(contact)-1]
	}
	if !recipientPeerContact.MatchString(contact) {
		return "", errors.New("recipient BYE original Contact is not its exact loopback switch")
	}
	return contact, nil
}

func awaitRecipientPeerBye(ctx context.Context, scope RecipientAdmissionScope) (RecipientPeerByePlan, error) {
	var plan RecipientPeerByePlan
	dir, err := openPhysicalPickupDirectory(physicalPickupAuditDir)
	if err != nil {
		return plan, err
	}
	defer unix.Close(dir)
	bridge, err := awaitPhysicalPickupBridge(ctx, PhysicalPickupMediaScope{
		Attempt: scope.Attempt, Runtime: scope.Runtime, SwitchCore: scope.SwitchCore, AdapterBoot: scope.AdapterBoot,
		Station: scope.Station, Recipient: scope.Recipient, Nonce: scope.Nonce, Deadline: scope.OriginalDeadline,
	})
	if err != nil {
		return plan, err
	}
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		body, err := readPhysicalPickupInput(dir, recipientPeerByeTrigger, 1536)
		if err == nil {
			if !wirejson.Decode(body, &plan) || plan.Pickup.Anchor != bridge || !physicalTerminalV6Clock(plan.Pickup.ProjectedAt) ||
				!physicalTerminalV6Clock(plan.CaptureUntil) || plan.Pickup.ProjectedAt.Before(bridge.CommitAt) ||
				!plan.Pickup.ProjectedAt.Before(bridge.CommitAt.Add(2*time.Second)) || !plan.Pickup.ProjectedAt.Before(scope.OriginalDeadline) ||
				plan.Pickup.ProjectedAt.After(time.Now()) || !plan.CaptureUntil.After(scope.OriginalDeadline) ||
				plan.CaptureUntil.Sub(scope.OriginalDeadline) > 30*time.Second || !plan.CaptureUntil.After(time.Now()) ||
				plan.Pickup.Revision < 3 || !recipientPeerByeUUID(plan.Pickup.InteractionID) || !recipientPeerByeUUID(plan.Pickup.EventID) {
				break
			}
			canonical, err := json.Marshal(plan)
			if err == nil && bytes.Equal(body, canonical) {
				return plan, nil
			}
			break
		}
		if !errors.Is(err, unix.ENOENT) {
			break
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
		}
	}
	return RecipientPeerByePlan{}, errors.New("recipient BYE lacks the original committed physical pickup")
}

func recipientPeerByeUUID(value string) bool {
	return voicewire.IsUUID(value) && value != "00000000-0000-0000-0000-000000000000"
}

type recipientPeerByeTransaction struct {
	branch, from, to, callID string
	sequence                 uint32
}

func recipientPeerByeRequest(scope RecipientAdmissionScope, original recipientAdmissionSIP, finalTo, contact string) ([]byte, recipientPeerByeTransaction, error) {
	tx := recipientPeerByeTransaction{branch: "z9hG4bK-peer-bye-" + scope.Nonce, from: finalTo, to: original.from,
		callID: scope.Recipient, sequence: original.cseq + 1}
	originalFromTag, fromOK := uniqueRecipientSIPParameter(original.from, "tag")
	expectedToTag, toOK := uniqueRecipientSIPParameter(finalTo, "tag")
	if original.method != "INVITE" || original.callID != scope.Recipient || original.cseq == 0 || original.cseq >= 2147483647 ||
		!recipientAdmissionBranch.MatchString(tx.branch) || tx.branch == original.branch || !recipientPeerContact.MatchString(contact) ||
		!safeRecipientHeader(finalTo) || !safeRecipientHeader(original.from) || !fromOK || originalFromTag == "" || !toOK ||
		expectedToTag != "recipient-park-"+scope.Nonce || finalTo != original.to+";tag="+expectedToTag {
		return nil, tx, errors.New("recipient BYE cannot use an inexact original SIP dialog")
	}
	wire := fmt.Sprintf("BYE %s SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:5078;branch=%s\r\nMax-Forwards: 1\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d BYE\r\nContent-Length: 0\r\n\r\n",
		contact, tx.branch, tx.from, tx.to, tx.callID, tx.sequence)
	return []byte(wire), tx, nil
}

func (tx recipientPeerByeTransaction) confirms(packet []byte) bool {
	head, payload, separated := strings.Cut(string(packet), "\r\n\r\n")
	lines := strings.Split(head, "\r\n")
	if !separated || payload != "" || len(lines) < 7 || len(lines) > 48 || lines[0] != "SIP/2.0 200 OK" {
		return false
	}
	headers := make(map[string]string, 6)
	for _, line := range lines[1:] {
		name, value, ok := strings.Cut(line, ":")
		if !ok || name == "" || strings.TrimSpace(name) != name || !safeRecipientHeader(line) {
			return false
		}
		name = strings.ToLower(name)
		switch name {
		case "v":
			name = "via"
		case "f":
			name = "from"
		case "t":
			name = "to"
		case "i":
			name = "call-id"
		case "l":
			name = "content-length"
		}
		switch name {
		case "via", "from", "to", "call-id", "cseq", "content-length":
			if _, exists := headers[name]; exists {
				return false
			}
			headers[name] = strings.TrimSpace(value)
		}
	}
	via := headers["via"]
	endpoint, _, _ := strings.Cut(via, ";")
	branch, ok := uniqueRecipientSIPParameter(via, "branch")
	received, receivedOK := uniqueRecipientSIPParameter(via, "received")
	rport, rportOK := uniqueRecipientSIPParameter(via, "rport")
	return endpoint == "SIP/2.0/UDP 127.0.0.1:5078" && ok && branch == tx.branch &&
		receivedOK && (received == "" || received == "127.0.0.1") && rportOK && (rport == "" || rport == "5078") &&
		headers["from"] == tx.from && headers["to"] == tx.to && headers["call-id"] == tx.callID &&
		headers["cseq"] == strconv.FormatUint(uint64(tx.sequence), 10)+" BYE" && headers["content-length"] == "0"
}

func drainRecipientParkPeerBye(ctx context.Context, conn *net.UDPConn, scope RecipientAdmissionScope, original recipientAdmissionSIP,
	invite, response []byte, finalTo, contact string, onACK func(), mediaDone <-chan struct{}, mediaError func() error,
	confirmed func(uint32)) error {
	deadline := scope.OriginalDeadline.Add(2 * time.Second)
	if parent, ok := ctx.Deadline(); ok && parent.Before(deadline) {
		deadline = parent
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	for range 12 {
		packet, _, err := readTimestampedRecipientDatagram(conn)
		if err != nil || ctx.Err() != nil {
			return errors.New("recipient peer BYE did not receive the original SIP ACK")
		}
		message, err := parseRecipientAdmissionSIP(scope, packet)
		if err != nil || message.from != original.from {
			return errors.New("recipient peer BYE activity changed its original dialog")
		}
		switch {
		case message.method == "INVITE" && bytes.Equal(invite, packet):
			if scope.EffectiveDeadline.After(time.Now()) {
				if err := conn.SetWriteDeadline(scope.EffectiveDeadline); err != nil {
					return err
				}
				if err := writeRecipientSIPBytes(conn, response); err != nil {
					return err
				}
				if err := conn.SetWriteDeadline(deadline); err != nil {
					return err
				}
			}
		case message.method == "ACK" && message.to == finalTo && message.cseq == original.cseq && message.branch != original.branch:
			onACK()
			select {
			case <-ctx.Done():
				return errors.New("recipient peer BYE lacked its own committed media evidence")
			case <-mediaDone:
				if err := mediaError(); err != nil {
					return err
				}
			}
			plan, err := awaitRecipientPeerBye(ctx, scope)
			if err != nil {
				return err
			}
			return issueRecipientPeerBye(ctx, conn, scope, original, finalTo, contact, invite, plan, confirmed)
		default:
			return errors.New("recipient peer BYE did not start from the direct ACK of the original dialog")
		}
	}
	return errors.New("recipient peer BYE exceeded its pre-ACK datagram budget")
}

func issueRecipientPeerBye(ctx context.Context, conn *net.UDPConn, scope RecipientAdmissionScope, original recipientAdmissionSIP,
	finalTo, contact string, invite []byte, plan RecipientPeerByePlan, confirmed func(uint32)) error {
	deadline := time.Now().Add(750 * time.Millisecond)
	if plan.CaptureUntil.Before(deadline) {
		deadline = plan.CaptureUntil
	}
	if outer, ok := ctx.Deadline(); ok && outer.Before(deadline) {
		deadline = outer
	}
	if ctx.Err() != nil || !time.Now().Before(deadline) || conn.SetDeadline(deadline) != nil {
		return errors.New("recipient peer BYE dialog window closed")
	}
	request, tx, err := recipientPeerByeRequest(scope, original, finalTo, contact)
	if err != nil {
		return err
	}
	if err := rejectEndedRecipientPeerDialog(conn, scope, original, finalTo, invite); err != nil {
		return err
	}
	if ctx.Err() != nil || !time.Now().Before(deadline) {
		return errors.New("recipient peer BYE dialog window closed before submission")
	}
	sent := time.Now()
	if err := writeRecipientSIPBytes(conn, request); err != nil {
		return err
	}
	for range 8 {
		reply, stamp, err := readTimestampedRecipientDatagram(conn)
		if err != nil || ctx.Err() != nil || stamp <= 0 || !time.Unix(0, stamp).Before(deadline) {
			return errors.New("recipient peer BYE did not receive its exact transaction acknowledgement")
		}
		if tx.confirms(reply) {
			received := time.Unix(0, stamp)
			if received.Before(sent) || received.After(time.Now()) {
				return errors.New("recipient peer BYE acknowledgement was outside its exact transaction clock")
			}
			confirmed(tx.sequence)
			return nil
		}
		if recipientPeerByeDialogReplay(scope, original, finalTo, invite, reply) {
			continue
		}
		return errors.New("recipient peer BYE received a conflicting SIP transaction")
	}
	return errors.New("recipient peer BYE exceeded its acknowledgement datagram budget")
}

func rejectEndedRecipientPeerDialog(conn *net.UDPConn, scope RecipientAdmissionScope, original recipientAdmissionSIP,
	finalTo string, invite []byte) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	for range 8 {
		var waiting int
		var pollErr error
		err := raw.Control(func(fd uintptr) {
			waiting, pollErr = unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 0)
		})
		if err != nil || pollErr != nil {
			return errors.New("recipient peer BYE could not verify its original socket was live")
		}
		if waiting == 0 {
			return nil
		}
		packet, _, err := readTimestampedRecipientDatagram(conn)
		if err != nil || !recipientPeerByeDialogReplay(scope, original, finalTo, invite, packet) {
			return errors.New("recipient peer BYE withheld after contradictory original dialog activity")
		}
	}
	return errors.New("recipient peer BYE original dialog replay budget exceeded")
}

func recipientPeerByeDialogReplay(scope RecipientAdmissionScope, original recipientAdmissionSIP, finalTo string, invite, packet []byte) bool {
	message, err := parseRecipientAdmissionSIP(scope, packet)
	return err == nil && message.from == original.from && ((message.method == "INVITE" && bytes.Equal(packet, invite)) ||
		(message.method == "ACK" && message.to == finalTo && message.cseq == original.cseq && message.branch != original.branch))
}
