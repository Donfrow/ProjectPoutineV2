package main

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// serveReturnFixture is an explicit one-call lab command. Never invoked by
// the observer. It only talks to the private switch in its own namespace.
func serveReturnFixture(pickup bool) error {
	return serveReturnObserved(pickup, nil)
}

func serveReturnObserved(pickup bool, observe func(string, *net.UDPConn)) error {
	sip, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5091})
	if err != nil {
		return err
	}
	defer sip.Close()
	media, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer media.Close()
	peer := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5060}
	if err = sip.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		return err
	}
	packet := make([]byte, 8193)
	f := returnFixture{pickup: pickup, port: media.LocalAddr().(*net.UDPAddr).Port}
	for {
		n, src, err := sip.ReadFromUDP(packet)
		if err != nil {
			return err
		}
		if n >= len(packet) || src.Port != peer.Port || !src.IP.Equal(peer.IP) {
			continue
		}
		replies, done := f.reply(string(packet[:n]))
		if observe != nil && f.invite != "" {
			observe(f.invite, media)
			observe = nil
		}
		for _, reply := range replies {
			if _, err = sip.WriteToUDP([]byte(reply), peer); err != nil {
				return errors.New("return fixture response failed")
			}
		}
		if done {
			return nil
		}
	}
}

type returnFixture struct {
	pickup                       bool
	port                         int
	id, invite, final, cancelled string
}

func (f *returnFixture) reply(packet string) ([]string, bool) {
	headers, _, ok := strings.Cut(packet, "\r\n\r\n")
	if !ok {
		return nil, false
	}
	lines := strings.Split(headers, "\r\n")
	fields := strings.Fields(lines[0])
	if len(fields) != 3 || fields[2] != "SIP/2.0" {
		return nil, false
	}
	method := fields[0]
	h := map[string]string{}
	for _, line := range lines[1:] {
		key, val, ok := strings.Cut(line, ":")
		key = strings.ToLower(key)
		switch key {
		case "v":
			key = "via"
		case "t":
			key = "to"
		case "f":
			key = "from"
		case "i":
			key = "call-id"
		}
		if !ok || strings.ContainsAny(line, "\r\n") {
			return nil, false
		}
		switch key {
		case "via", "to", "from", "call-id", "cseq":
			if _, dup := h[key]; dup {
				return nil, false
			}
			h[key] = strings.TrimSpace(val)
		}
	}
	id := h["call-id"]
	if !voicewire.IsUUID(id) || h["via"] == "" || h["to"] == "" || h["from"] == "" || !strings.HasSuffix(h["cseq"], " "+method) {
		return nil, false
	}
	if f.id != "" && id != f.id {
		return nil, false
	}
	respond := func(status, body string) string {
		to := h["to"]
		if !strings.Contains(to, ";tag=") {
			to += ";tag=local-return"
		}
		mime := ""
		if body != "" {
			mime = "Content-Type: application/sdp\r\n"
		}
		return fmt.Sprintf("SIP/2.0 %s\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\nContact: <sip:recipient@127.0.0.1:5091>\r\n%sContent-Length: %d\r\n\r\n%s",
			status, h["via"], h["from"], to, id, h["cseq"], mime, len(body), body)
	}
	if method == "INVITE" {
		recipient, ok := strings.CutPrefix(fields[1], "sip:recipient-")
		if !ok || !strings.HasSuffix(recipient, "@127.0.0.1:5091") || !voicewire.IsUUID(strings.TrimSuffix(recipient, "@127.0.0.1:5091")) {
			return nil, false
		}
		if f.id != "" {
			if packet != f.invite {
				return nil, false
			}
			return []string{f.final}, false
		}
		f.id, f.invite = id, packet
		f.final = respond("180 Ringing", "")
		if f.pickup {
			sdp := fmt.Sprintf("v=0\r\no=fixture 1 1 IN IP4 127.0.0.1\r\ns=Local voicemail\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=sendrecv\r\n", f.port)
			f.final = respond("200 OK", sdp)
		} else {
			f.cancelled = respond("487 Request Terminated", "")
		}
		return []string{f.final}, false
	}
	if f.id == "" {
		return nil, false
	}
	if method == "CANCEL" && !f.pickup {
		f.final = f.cancelled
		return []string{respond("200 OK", ""), f.cancelled}, false
	}
	if method == "ACK" && !f.pickup && f.final == f.cancelled {
		return nil, true
	}
	if method == "BYE" && f.pickup {
		return []string{respond("200 OK", "")}, true
	}
	return nil, false
}
