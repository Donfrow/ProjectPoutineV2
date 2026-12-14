package stationrelay

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const recipientAdmissionTarget = "sip:recipient@127.0.0.1:5078"
const recipientAdmissionVia = "SIP/2.0/UDP 127.0.0.1:5072"

var recipientAdmissionSender = netip.MustParseAddrPort("127.0.0.1:5072")

type recipientAdmissionSIP struct {
	method  string
	via     string
	from    string
	to      string
	callID  string
	branch  string
	attempt string
	cseq    uint32
}

func parseRecipientAdmissionSIP(scope RecipientAdmissionScope, packet []byte) (recipientAdmissionSIP, error) {
	var sip recipientAdmissionSIP
	if len(packet) == 0 || len(packet) > maxRecipientSIPDatagram {
		return sip, errors.New("recipient SIP datagram is outside its bounded size")
	}
	head, body, separated := strings.Cut(string(packet), "\r\n\r\n")
	lines := strings.Split(head, "\r\n")
	if !separated || len(lines) < 2 || len(lines) > 48 {
		return sip, errors.New("invalid recipient SIP framing")
	}
	method, rest, ok := strings.Cut(lines[0], " ")
	if !ok || rest != recipientAdmissionTarget+" SIP/2.0" ||
		(method != "INVITE" && method != "CANCEL" && method != "ACK" && method != "BYE") {
		return sip, errors.New("invalid fixed recipient SIP request line")
	}
	headers := make(map[string]string, 7)
	for _, line := range lines[1:] {
		name, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) != name || !safeRecipientHeader(line) {
			return sip, errors.New("invalid recipient SIP header")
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
		case "via", "from", "to", "call-id", "cseq", "content-length", "x-poutine-callback-attempt":
			if _, duplicate := headers[name]; duplicate {
				return sip, errors.New("duplicate required recipient SIP header")
			}
			headers[name] = strings.TrimSpace(value)
		}
	}
	via, from, to := headers["via"], headers["from"], headers["to"]
	viaEndpoint, _, _ := strings.Cut(via, ";")
	branch, branchOK := uniqueRecipientSIPParameter(via, "branch")
	fromTag, fromOK := uniqueRecipientSIPParameter(from, "tag")
	toTag, toOK := uniqueRecipientSIPParameter(to, "tag")
	sequence, sequenceMethod, validSequence := strings.Cut(headers["cseq"], " ")
	cseq, seqErr := strconv.ParseUint(sequence, 10, 31)
	length, lenErr := strconv.Atoi(headers["content-length"])
	attempt := headers["x-poutine-callback-attempt"]
	if viaEndpoint != recipientAdmissionVia || !branchOK || !recipientAdmissionBranch.MatchString(branch) ||
		!fromOK || fromTag == "" || !toOK || to == "" || headers["call-id"] != scope.Recipient ||
		!validSequence || sequenceMethod != method || seqErr != nil || cseq == 0 || strconv.FormatUint(cseq, 10) != sequence ||
		lenErr != nil || length != len(body) || strconv.Itoa(length) != headers["content-length"] ||
		(method == "INVITE" && (attempt != scope.Attempt || toTag != "" || length == 0)) ||
		(method != "INVITE" && (length != 0 || (attempt != "" && attempt != scope.Attempt))) {
		return sip, errors.New("recipient SIP transaction does not match the exact prepared scope")
	}
	return recipientAdmissionSIP{method: method, via: via, from: from, to: to, callID: scope.Recipient,
		branch: branch, attempt: attempt, cseq: uint32(cseq)}, nil
}

func safeRecipientHeader(value string) bool {
	if len(value) == 0 || len(value) > 1024 {
		return false
	}
	for i := range len(value) {
		if value[i] != '\t' && (value[i] < ' ' || value[i] > '~') {
			return false
		}
	}
	return true
}

func uniqueRecipientSIPParameter(value, expected string) (string, bool) {
	if _, rest, ok := strings.Cut(value, ">"); ok {
		value = ";" + strings.TrimPrefix(rest, ";")
	}
	var result string
	seen := false
	for _, part := range strings.Split(value, ";")[1:] {
		key, parameter, hasValue := strings.Cut(strings.TrimSpace(part), "=")
		if !strings.EqualFold(key, expected) {
			continue
		}
		if seen || !hasValue || parameter == "" {
			return "", false
		}
		result, seen = parameter, true
	}
	return result, true
}

func openTimestampedRecipientSocket() (*net.UDPConn, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5078})
	if err != nil {
		return nil, err
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		conn.Close()
		return nil, err
	}
	var optionErr error
	err = raw.Control(func(fd uintptr) {
		optionErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, 1)
	})
	if err != nil || optionErr != nil {
		conn.Close()
		return nil, errors.New("kernel recipient timestamp option is unavailable")
	}
	return conn, nil
}

func readTimestampedRecipientDatagram(conn *net.UDPConn) ([]byte, int64, error) {
	packet := make([]byte, maxRecipientSIPDatagram)
	metadata := make([]byte, unix.CmsgSpace(16))
	n, size, flags, remote, err := conn.ReadMsgUDPAddrPort(packet, metadata)
	if err != nil || remote != recipientAdmissionSender || n == 0 {
		return nil, 0, errors.New("could not receive exact loopback recipient datagram")
	}
	ns, err := recipientKernelNS(metadata[:size], flags)
	if err != nil {
		return nil, 0, err
	}
	return packet[:n], ns, nil
}

func recipientKernelNS(metadata []byte, flags int) (int64, error) {
	if flags&(unix.MSG_TRUNC|unix.MSG_CTRUNC) == 0 && len(metadata) == unix.CmsgSpace(16) {
		cmsgs, err := unix.ParseSocketControlMessage(metadata)
		if err == nil && len(cmsgs) == 1 && cmsgs[0].Header.Level == unix.SOL_SOCKET &&
			cmsgs[0].Header.Type == unix.SO_TIMESTAMPNS_NEW && len(cmsgs[0].Data) == 16 {
			data := cmsgs[0].Data
			seconds := int64(binary.NativeEndian.Uint64(data[:8]))
			nanos := int64(binary.NativeEndian.Uint64(data[8:]))
			if seconds > 0 && nanos >= 0 && nanos < int64(time.Second) && seconds <= (math.MaxInt64-nanos)/int64(time.Second) {
				return seconds*int64(time.Second) + nanos, nil
			}
		}
	}
	return 0, errors.New("recipient SIP datagram lacked one exact SO_TIMESTAMPNS_NEW value")
}

func validRecipientKernelTime(scope RecipientAdmissionScope, ns int64) bool {
	if ns <= 0 {
		return false
	}
	received, now := time.Unix(0, ns), time.Now()
	return !received.After(now) && now.Before(scope.EffectiveDeadline) && received.Before(scope.EffectiveDeadline)
}

func writeRecipientSIP(conn *net.UDPConn, sip recipientAdmissionSIP, status, to string) error {
	return writeRecipientSIPBytes(conn, recipientSIPResponse(sip, status, to, "", ""))
}

func recipientSIPResponse(sip recipientAdmissionSIP, status, to, extraHeaders, content string) []byte {
	via := strings.Replace(sip.via, ";rport;", ";rport=5072;", 1)
	if strings.HasSuffix(via, ";rport") {
		via += "=5072"
	}
	return []byte(fmt.Sprintf("SIP/2.0 %s\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\n%sContent-Length: %d\r\n\r\n%s",
		status, via, sip.from, to, sip.callID, sip.cseq, sip.method, extraHeaders, len(content), content))
}

func writeRecipientSIPBytes(conn *net.UDPConn, reply []byte) error {
	n, err := conn.WriteToUDPAddrPort(reply, recipientAdmissionSender)
	if err != nil || n != len(reply) {
		return errors.New("recipient SIP reply was unconfirmed")
	}
	return nil
}

func drainRecipientSIP(ctx context.Context, conn *net.UDPConn, scope RecipientAdmissionScope, original recipientAdmissionSIP, invite []byte) error {
	deadline := scope.OriginalDeadline.Add(2 * time.Second)
	if parent, ok := ctx.Deadline(); ok && parent.Before(deadline) {
		deadline = parent
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	finalTo := original.to + ";tag=receipt-" + scope.Nonce
	cancelled := false
	for range 12 {
		packet, _, err := readTimestampedRecipientDatagram(conn)
		if err != nil || ctx.Err() != nil {
			return errors.New("recipient SIP drain ended before exact ACK")
		}
		message, err := parseRecipientAdmissionSIP(scope, packet)
		if err != nil || message.from != original.from || message.branch != original.branch || message.cseq != original.cseq {
			return errors.New("recipient SIP drain received a different transaction")
		}
		switch {
		case message.method == "INVITE" && !cancelled && bytes.Equal(invite, packet):
			if err := writeRecipientSIP(conn, original, "100 Trying", original.to); err != nil {
				return err
			}
		case message.method == "CANCEL" && message.to == original.to:
			if err := writeRecipientSIP(conn, message, "200 OK", finalTo); err != nil {
				return err
			}
			if err := writeRecipientSIP(conn, original, "487 Request Terminated", finalTo); err != nil {
				return err
			}
			cancelled = true
		case message.method == "ACK" && cancelled && message.to == finalTo:
			return nil
		default:
			return errors.New("recipient SIP drain did not match the cancelled INVITE")
		}
	}
	return errors.New("recipient SIP drain exceeded its datagram budget")
}
