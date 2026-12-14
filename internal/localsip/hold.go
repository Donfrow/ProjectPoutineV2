package localsip

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type stationRenegotiation struct {
	localRTP, peerRTP int
	sequence          uint64
	offerHash         [32]byte
	reply             []byte
	acknowledged      bool
	direction         string
	changes           chan string
}

// EnableStationHold opts a fixed station into switch-initiated media direction
// changes. A matching SIP ACK publishes the negotiated local direction.
func (dialog *Dialog) EnableStationHold() (<-chan string, error) {
	if Target(dialog.initialTarget) != Station || dialog.inviteSent || dialog.stationMedia != nil {
		return nil, errors.New("hold negotiation requires a fresh fixed loopback station")
	}
	dialog.stationMedia = &stationRenegotiation{changes: make(chan string, 8)}
	return dialog.stationMedia.changes, nil
}

func (dialog *Dialog) remoteMediaReply(raw []byte) ([]byte, bool) {
	line, msg, valid := splitSIPMessage(raw)
	parts := strings.Fields(line)
	if !valid || len(parts) != 3 || (parts[0] != "INVITE" && parts[0] != "ACK") {
		return nil, false
	}
	target := fmt.Sprintf("sip:mediaqa@127.0.0.1:%d", dialog.localPort)
	if parts[2] != "SIP/2.0" || (parts[1] != target && parts[1] != target+";transport=udp") {
		return nil, true
	}
	from, to := msg.one("from"), msg.one("to")
	cseq, via := msg.one("cseq"), msg.one("via")
	sequences := strings.Fields(cseq)
	if !safeHeader.MatchString(from) || !safeHeader.MatchString(to) || !safeHeader.MatchString(via) ||
		!safeHeader.MatchString(cseq) || msg.one("call-id") != dialog.id || len(sequences) != 2 ||
		sequences[1] != parts[0] || parameter(from, "tag") != parameter(dialog.remoteTo, "tag") ||
		parameter(to, "tag") != dialog.from || !sipToken.MatchString(parameter(via, "branch")) ||
		(!strings.HasPrefix(via, "SIP/2.0/UDP 127.0.0.1:5060;") && !strings.HasPrefix(via, "SIP/2.0/UDP 127.0.0.1;")) {
		return nil, true
	}
	sequence, err := strconv.ParseUint(sequences[0], 10, 31)
	if err != nil || sequence == 0 || sequence < dialog.stationMedia.sequence {
		return nil, true
	}
	media := dialog.stationMedia
	if parts[0] == "ACK" {
		if msg.body == "" && sequence == media.sequence && media.reply != nil && !media.acknowledged {
			media.acknowledged = true
			select {
			case media.changes <- media.direction:
			default:
			}
		}
		return nil, true
	}
	hash := sha256.Sum256(raw)
	if sequence == media.sequence {
		if hash == media.offerHash {
			return media.reply, true
		}
		return nil, true
	}
	respond := func(status, data string) []byte {
		content := ""
		if data != "" {
			content = "Contact: <" + target + ">\r\nContent-Type: application/sdp\r\n"
		}
		return []byte(fmt.Sprintf("SIP/2.0 %s\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\n%sContent-Length: %d\r\n\r\n%s",
			status, via, from, to, dialog.id, cseq, content, len(data), data))
	}
	if media.reply != nil && !media.acknowledged {
		return respond("491 Request Pending", ""), true
	}
	port, direction, err := parseMediaDescription(msg.body)
	contentType, _, _ := strings.Cut(msg.one("content-type"), ";")
	if err != nil || port != media.peerRTP || !strings.EqualFold(strings.TrimSpace(contentType), "application/sdp") ||
		len(msg.head["record-route"]) != 0 || len(msg.head["route"]) != 0 || len(msg.head["require"]) != 0 {
		return respond("488 Not Acceptable Here", ""), true
	}
	switch direction {
	case "sendonly":
		direction = "recvonly"
	case "recvonly":
		direction = "sendonly"
	}
	body := fmt.Sprintf("v=0\r\no=mediaqa 1 %d IN IP4 127.0.0.1\r\ns=V2 loopback audio\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\n"+
		"m=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=%s\r\n", sequence+2, media.localRTP, direction)
	media.sequence, media.offerHash, media.direction, media.acknowledged = sequence, hash, direction, false
	media.reply = respond("200 OK", body)
	return media.reply, true
}
