package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"projectpoutinev2/internal/voicewire"
)

func TestPionAnswerAdvertisesOnlyTheLoopbackRTCPMuxCandidate(t *testing.T) {
	fingerprint := strings.TrimSuffix(strings.Repeat("aa:", 32), ":")
	const candidate = "a=candidate:7 1 tcp 1234 127.0.0.1 28572 typ host tcptype passive\r\n"
	other := strings.Replace(candidate, "7 1", "7 2", 1)
	raw := "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 0\r\na=rtcp-mux\r\na=rtpmap:0 PCMU/8000/1\r\na=fingerprint:sha-256 " +
		fingerprint + "\r\n" + candidate + other
	answer := passiveAnswer(raw)
	if !voicewire.BrowserSDP(answer, true) || strings.Count(answer, "a=candidate:") != 1 ||
		strings.Contains(answer, "PCMU/8000/1") {
		t.Fatal("expected one authorized browser PCMU and RTCP-mux response")
	}
	if passiveAnswer(strings.Replace(raw, "127.0.0.1", "192.0.2.7", 1)) != "" {
		t.Fatal("accepted a non-loopback component-1 candidate")
	}
}

func TestPionActuallyGathersTheScopedBrowserAnswer(t *testing.T) {
	api, closeListener, err := newPeerAPI()
	if err != nil {
		t.Fatal(err)
	}
	defer closeListener()

	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	track, err := webrtc.NewTrackLocalStaticRTP(pcmu, "station", "voice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pc.AddTrack(track); err != nil {
		t.Fatal(err)
	}
	// A deterministic, candidate-free Chromium-shaped offer. The placeholder
	// fingerprints and ICE strings belong only to this in-process SDP test.
	lines := []string{
		"v=0", "o=- 12345 2 IN IP4 127.0.0.1", "s=-", "t=0 0", "a=group:BUNDLE 0",
		"m=audio 9 UDP/TLS/RTP/SAVPF 0", "c=IN IP4 0.0.0.0", "a=rtcp:9 IN IP4 0.0.0.0",
		"a=ice-ufrag:abcd", "a=ice-pwd:deterministic-test-value-only",
		"a=fingerprint:sha-256 " + strings.TrimSuffix(strings.Repeat("aa:", 32), ":"),
		"a=setup:actpass", "a=mid:0", "a=sendrecv", "a=rtcp-mux", "a=rtpmap:0 PCMU/8000", "",
	}
	offer := strings.Join(lines, "\r\n")
	if !voicewire.BrowserSDP(offer, false) {
		t.Fatal("test offer did not match the authorized browser shape")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	answer := negotiate(ctx, pc, offer)
	privateAPI, stopPrivate, e := peerAPI(true)
	if e != nil {
		t.Fatal(e)
	}
	defer stopPrivate()
	privatePC, e := privateAPI.NewPeerConnection(webrtc.Configuration{})
	if e != nil {
		t.Fatal(e)
	}
	defer privatePC.Close()
	privateTrack, e := webrtc.NewTrackLocalStaticRTP(pcmu, "station", "private")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = privatePC.AddTrack(privateTrack); e != nil {
		t.Fatal(e)
	}
	privateAnswer := negotiateStation(ctx, privatePC, offer, true)
	if !voicewire.PrivateBrowserAnswer(privateAnswer) || voicewire.BrowserSDP(privateAnswer, true) || voicewire.PrivateBrowserAnswer(answer) {
		t.Fatal("normal and private callback candidates were not isolated")
	}
	if !voicewire.BrowserSDP(answer, true) || strings.Count(answer, "a=candidate:") != 1 {
		rawCount := 0
		if local := pc.LocalDescription(); local != nil {
			rawCount = strings.Count(local.SDP, "a=candidate:")
		}
		t.Fatalf("generated answer must have one scoped TCP candidate (local candidate lines: %d)", rawCount)
	}
}

func TestInitialPeerStopsWaitingWhenSetupGrantIsWithdrawn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	setupChecked := false
	idle := func() bool { return false }
	if waitForBrowserPeer(ctx, idle, idle, func(check context.Context) bool {
		setupChecked = true
		deadline, ok := check.Deadline()
		if !ok || time.Until(deadline) > setupLeasePeriod {
			t.Fatal("pre-ICE lease check is not individually bounded")
		}
		return false
	}) || !setupChecked || ctx.Err() != nil {
		t.Fatal("candidate waited until offer expiry after authorization was withdrawn")
	}
}

func TestInitialPeerCanBecomeReadyWithLiveSetupGrant(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ready := false
	if !waitForBrowserPeer(ctx, func() bool { return ready }, func() bool { return false }, func(context.Context) bool {
		ready = true
		return true
	}) {
		t.Fatal("authorized candidate failed to continue when its peer became ready")
	}
}
