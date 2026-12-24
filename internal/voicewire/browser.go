package voicewire

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	BrowserClaimPath          = "/internal/voice/v1/browser/claim"
	BrowserResultPath         = "/internal/voice/v1/browser/result"
	BrowserLeasePath          = "/internal/voice/v1/browser/lease"
	BrowserRecoveryLostPath   = "/internal/voice/v1/browser/recover/lost"
	BrowserRecoveryClaimPath  = "/internal/voice/v1/browser/recover/claim"
	BrowserRecoveryResultPath = "/internal/voice/v1/browser/recover/result"
	BrowserRecoveryAttachPath = "/internal/voice/v1/browser/recover/attach"
	BrowserRecoveryLimit      = 8 * time.Second
	BrowserName               = "voice-browser.projectpoutine-v2.internal"
	BrowserPort               = 28572
	PrivateBrowserPort        = 28573
	MaxBrowserSDP             = 8192
)

type BrowserMessage struct {
	Binding   string `json:"binding"`
	RequestID string `json:"requestId,omitempty"`
	Answer    string `json:"answer,omitempty"`
}

type BrowserOffer struct {
	RequestID      string     `json:"requestId"`
	Offer          string     `json:"offer"`
	StationCode    string     `json:"stationCode"`
	Deadline       time.Time  `json:"deadline"`
	NativeDeadline *time.Time `json:"nativeDeadline,omitempty"`
}

type BrowserRecoveryMessage struct {
	Binding   string `json:"binding"`
	StationID string `json:"stationId"`
	RequestID string `json:"requestId,omitempty"`
	Answer    string `json:"answer,omitempty"`
}

type BrowserRecoveryOffer struct {
	RequestID string    `json:"requestId"`
	Offer     string    `json:"offer"`
	Deadline  time.Time `json:"deadline"`
}

type BrowserRecoveryDeadline struct {
	Deadline time.Time `json:"deadline"`
}

var browserFingerprint = regexp.MustCompile(`^a=fingerprint:sha-256 [0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){31}$`)

// BrowserSDP limits this single-audio lab protocol before any peer is made.
// Chrome can discover its active TCP candidate from the passive answer.
func BrowserSDP(sdp string, answer bool) bool {
	return browserSDP(sdp, answer, BrowserPort)
}

func PrivateBrowserAnswer(sdp string) bool {
	return browserSDP(sdp, true, PrivateBrowserPort)
}

func browserSDP(sdp string, answer bool, port int) bool {
	if len(sdp) > MaxBrowserSDP || !strings.HasPrefix(sdp, "v=0\r\n") {
		return false
	}
	media, candidates, mappings := 0, 0, 0
	var fingerprint string
	var rtcpMux bool
	for _, line := range strings.Split(sdp, "\r\n") {
		if len(line) > 1024 || strings.ContainsAny(line, "\r\n\x00") {
			return false
		}
		switch {
		case strings.HasPrefix(line, "m="):
			f := strings.Fields(line)
			media++
			if len(f) != 4 || f[0] != "m=audio" || f[2] != "UDP/TLS/RTP/SAVPF" || f[3] != "0" {
				return false
			}
			port, err := strconv.Atoi(f[1])
			if err != nil || port < 1 || port > 65535 {
				return false
			}
		case strings.HasPrefix(line, "a=rtpmap:"):
			if !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000") {
				return false
			}
			mappings++
		case strings.HasPrefix(line, "a=candidate:"):
			candidates++
			f := strings.Fields(line)
			if !answer || len(f) < 10 || f[1] != "1" || !strings.EqualFold(f[2], "tcp") ||
				f[4] != "127.0.0.1" || f[5] != strconv.Itoa(port) || f[6] != "typ" || f[7] != "host" ||
				f[8] != "tcptype" || f[9] != "passive" {
				return false
			}
		case strings.HasPrefix(line, "a=fingerprint:"):
			if !browserFingerprint.MatchString(line) || (fingerprint != "" && fingerprint != line) {
				return false
			}
			fingerprint = line
		case line == "a=rtcp-mux":
			rtcpMux = true
		case strings.HasPrefix(line, "a=remote-candidates:") || strings.HasPrefix(line, "a=crypto:"),
			line == "a=inactive" || line == "a=recvonly" || line == "a=sendonly":
			return false
		}
	}
	return media == 1 && mappings == 1 && rtcpMux && fingerprint != "" && ((!answer && candidates == 0) || (answer && candidates == 1))
}
