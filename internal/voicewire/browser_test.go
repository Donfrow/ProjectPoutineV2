package voicewire

import (
	"strings"
	"testing"
)

func TestBrowserSDPRestrictsMediaAndCandidates(t *testing.T) {
	offer := "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 0\r\na=rtcp-mux\r\na=rtpmap:0 PCMU/8000\r\na=fingerprint:sha-256 " +
		strings.Repeat("11:", 31) + "22\r\n"
	passive := "a=candidate:fixed 1 tcp 1000 127.0.0.1 28572 typ host tcptype passive\r\n"
	if !BrowserSDP(offer, false) || !BrowserSDP(offer+passive, true) {
		t.Fatal("the qualified candidate-less offer or passive answer was rejected")
	}
	cases := map[string]string{
		"extra media":     offer + "m=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\n",
		"arbitrary peer":  offer + "a=remote-candidates:1 192.0.2.1 443\r\n",
		"offer candidate": offer + passive,
		"codec":           strings.Replace(offer, "PCMU", "opus", 1),
		"oversize":        offer + strings.Repeat("x", MaxBrowserSDP),
	}
	for name, sdp := range cases {
		t.Run(name, func(t *testing.T) {
			if BrowserSDP(sdp, false) {
				t.Fatal("invalid browser offer permitted")
			}
		})
	}
	if BrowserSDP(offer+strings.Replace(passive, "127.0.0.1", "192.0.2.1", 1), true) ||
		BrowserSDP(offer+passive+passive, true) {
		t.Fatal("invalid passive answer permitted")
	}
}
