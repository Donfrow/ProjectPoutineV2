package localsip

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"projectpoutinev2/internal/voicewire"
)

const (
	protectedStationTarget = "sip:7004@127.0.0.1:5074"
	protectedStationAgent  = "sip:agent@127.0.0.1:5076"
	protectedStationHeader = "X-Poutine-Station-Capability"
)

var (
	protectedStationContact = regexp.MustCompile(`^sip:[A-Za-z0-9_.+!-]+@127\.0\.0\.1:5074(?:;transport=udp)?$`)
	protectedStationToken   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type protectedStation struct {
	capability string
	answerWire string
}

// NewProtectedStationDialog owns the disposable client socket. The connected
// socket accepts packets only from the protected loopback switch profile.
func NewProtectedStationDialog(generation, attempt, capability string) (*Dialog, error) {
	if !voicewire.IsUUID(generation) || !voicewire.IsUUID(attempt) || !protectedStationToken.MatchString(capability) {
		return nil, errors.New("invalid protected station scope")
	}
	conn, err := net.DialUDP("udp4", loopback(5076), loopback(5074))
	if err != nil {
		return nil, fmt.Errorf("open protected station SIP socket: %w", err)
	}
	dialog := NewDialog(conn, Target(protectedStationTarget))
	dialog.protected = &protectedStation{capability: generation + "." + attempt + "." + capability}
	return dialog, nil
}

// CloseProtectedStation releases the owned SIP socket. Use Cleanup first when
// the caller still needs the SIP protocol to cancel or end the dialog.
func (dialog *Dialog) CloseProtectedStation() error {
	if dialog == nil || dialog.protected == nil {
		return errors.New("socket is not an owned protected station")
	}
	return dialog.conn.Close()
}

func (station *protectedStation) begin(rtpPort int) error {
	if rtpPort != 5080 || station.capability == "" {
		return errors.New("protected station requires a fresh capability and RTP port 5080")
	}
	return nil
}

func (station *protectedStation) contact() string { return protectedStationAgent }

func (station *protectedStation) initialHeader() string {
	if station.capability == "" {
		return ""
	}
	header := protectedStationHeader + ": " + station.capability + "\r\n"
	station.capability = ""
	return header
}

func protectedAddress(value, expectedURI string, untagged bool) (string, bool) {
	if !safeHeader.MatchString(value) || strings.Contains(value, ",") || strings.Count(value, "<") != 1 || strings.Count(value, ">") != 1 {
		return "", false
	}
	_, address, _ := strings.Cut(value, "<")
	uri, parameters, closed := strings.Cut(address, ">")
	if !closed || (uri != expectedURI && uri != expectedURI+";transport=udp") {
		return "", false
	}
	if parameters == "" {
		return "", untagged
	}
	tag, ok := strings.CutPrefix(parameters, ";tag=")
	return tag, ok && sipToken.MatchString(tag)
}

func protectedVia(value, port, branch string) bool {
	if !safeHeader.MatchString(value) || !strings.HasPrefix(branch, "z9hG4bK") || !sipToken.MatchString(branch) {
		return false
	}
	parts := strings.Split(value, ";")
	if parts[0] != "SIP/2.0/UDP 127.0.0.1:"+port {
		return false
	}
	seen := make(map[string]bool, 3)
	for _, part := range parts[1:] {
		name, value, hasValue := strings.Cut(part, "=")
		if seen[name] {
			return false
		}
		seen[name] = true
		switch name {
		case "branch":
			if !hasValue || value != branch {
				return false
			}
		case "rport":
			if hasValue && value != port {
				return false
			}
		case "received":
			if !hasValue || value != "127.0.0.1" {
				return false
			}
		default:
			return false
		}
	}
	return seen["branch"]
}

func (station *protectedStation) matchesReply(dialog *Dialog, reply sipReply, method, branch string) bool {
	from, fromOK := protectedAddress(reply.one("from"), protectedStationAgent, false)
	to, toOK := protectedAddress(reply.one("to"), protectedStationTarget, reply.code < 200 && method == "INVITE")
	return fromOK && from == dialog.from && toOK && reply.one("content-length") != "" &&
		protectedVia(reply.one("via"), "5076", branch) &&
		(method != "BYE" || (to == parameter(dialog.remoteTo, "tag") && protectedNoRoutes(reply) && reply.body == ""))
}

func protectedNoRoutes(reply sipReply) bool {
	for _, header := range [...]string{"route", "record-route", "path", "service-route", "replaces", "refer-to", "require", "proxy-require", "x-poutine-station-capability"} {
		if len(reply.head[header]) != 0 {
			return false
		}
	}
	return true
}

func (station *protectedStation) provisional(reply sipReply) error {
	if reply.code != 100 || reply.body != "" || len(reply.head["content-type"]) != 0 || !protectedNoRoutes(reply) {
		return errors.New("protected station received unsupported provisional signaling")
	}
	return nil
}

func protectedResponseContact(value string) (string, bool) {
	if !safeHeader.MatchString(value) || strings.Contains(value, ",") {
		return "", false
	}
	if _, address, bracketed := strings.Cut(value, "<"); bracketed {
		var suffix string
		var closed bool
		value, suffix, closed = strings.Cut(address, ">")
		if !closed || suffix != "" {
			return "", false
		}
	}
	return value, protectedStationContact.MatchString(value)
}

func protectedMediaPort(body string) (int, error) {
	for _, raw := range strings.Split(body, "\n") {
		line := strings.ToLower(strings.TrimSpace(raw))
		for _, prefix := range [...]string{"a=ice-", "a=candidate:", "a=remote-candidates:", "a=crypto:", "a=fingerprint:", "a=key-mgmt:"} {
			if strings.HasPrefix(line, prefix) {
				return 0, errors.New("protected station SDP offered unsupported media transport")
			}
		}
		if rtcp, ok := strings.CutPrefix(line, "a=rtcp:"); ok {
			fields := strings.Fields(rtcp)
			if len(fields) != 1 && (len(fields) != 4 || strings.Join(fields[1:], " ") != "in ip4 127.0.0.1") {
				return 0, errors.New("protected station SDP offered a foreign RTCP endpoint")
			}
			port, err := strconv.Atoi(fields[0])
			if err != nil || port < firstSwitchRTP || port > lastSwitchRTP {
				return 0, errors.New("protected station SDP offered an out-of-scope RTCP port")
			}
		}
	}
	return mediaPort(body)
}

func (station *protectedStation) acknowledge(ctx context.Context, dialog *Dialog, reply sipReply) error {
	if !protectedNoRoutes(reply) {
		return errors.New("protected station response attempted unsupported routing")
	}
	to := reply.one("to")
	if reply.code >= 300 && reply.body == "" {
		_, err := dialog.sendForContext(ctx, dialog.request("ACK", protectedStationTarget, dialog.inviteBranch, 1, to, ""))
		dialog.finished = err == nil
		return err
	}
	if reply.code != 200 || !strings.EqualFold(reply.one("content-type"), "application/sdp") {
		return errors.New("protected station response did not confirm loopback media")
	}
	target, ok := protectedResponseContact(reply.one("contact"))
	if !ok {
		return errors.New("protected station response Contact is outside the fixture")
	}
	if _, err := protectedMediaPort(reply.body); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dialog.remoteTo, dialog.target = to, target
	dialog.ack = dialog.request("ACK", target, branch(), 1, to, "")
	station.answerWire = reply.wire
	_, err := dialog.sendForContext(ctx, dialog.ack)
	return err
}

func (station *protectedStation) replaysInvite(reply sipReply) bool {
	return station.answerWire != "" && reply.wire == station.answerWire
}

func (station *protectedStation) remoteBye(dialog *Dialog, raw []byte) ([]byte, string) {
	line, message, valid := splitSIPMessage(raw)
	if !valid || message.body != "" || message.one("content-length") == "" || !protectedNoRoutes(message) ||
		(line != "BYE "+protectedStationAgent+" SIP/2.0" && line != "BYE "+protectedStationAgent+";transport=udp SIP/2.0") {
		return nil, "protected BYE syntax or route"
	}
	from, to, via := message.one("from"), message.one("to"), message.one("via")
	fromTag, fromOK := protectedAddress(from, protectedStationTarget, false)
	toTag, toOK := protectedAddress(to, protectedStationAgent, false)
	if !fromOK || !toOK || fromTag != parameter(dialog.remoteTo, "tag") || toTag != dialog.from || message.one("call-id") != dialog.id ||
		!protectedVia(via, "5074", parameter(via, "branch")) {
		return nil, "protected BYE dialog"
	}
	sequence := message.one("cseq")
	number, method, ok := strings.Cut(sequence, " ")
	cseq, err := strconv.ParseUint(number, 10, 31)
	if !ok || method != "BYE" || err != nil || cseq == 0 || strconv.FormatUint(cseq, 10) != number {
		return nil, "protected BYE sequence"
	}
	return fmt.Appendf(nil, "SIP/2.0 200 OK\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\nContent-Length: 0\r\n\r\n",
		via, from, to, dialog.id, sequence), ""
}
