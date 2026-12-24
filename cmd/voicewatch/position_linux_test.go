//go:build linux && securepauseqa

package main

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
	qp "projectpoutinev2/internal/queueposition"
)

// The admission projection is synthetic. The caller, switch, playback
// command, temporary media and RTP capture use the native serving path.
func TestServingPositionAnnouncement(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("isolated switch only")
	}
	password := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() != 65532 {
		t.Fatal("invalid isolated switch identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
	t.Cleanup(cancel)
	events := qaTransferEvents(t, ctx, password)
	qaWait(t, ctx, 1200*time.Millisecond)
	caller := qaOpenTransferLeg(t, ctx, localsip.Admission, "", 55)
	a := qaTransferEvent(t, ctx, events, "position caller park", func(e qaNativeTransferEvent) bool {
		return e.parked("voice-switch", "7003", eslAdmissionID)
	})
	s, _, _ := endFixture(t)
	clear(s.connected)
	p := positionLeg{s.state.Active.Binding, s.state.Active.Observation, a.core, a.leg}
	s.parked = map[string]parkedLeg{a.leg: {kind: "park", core: a.core, observation: p.Observation, deadline: time.Now().Add(12 * time.Second)}}
	result := qp.Result{State: qp.Pending, Position: 3, SnapshotAt: time.Now(), Wait: &qp.WaitEstimate{Available: true, Seconds: 120, Basis: qp.LiveSamples, Samples: 8}}
	play := make(announcements)
	defer play.retire(time.Now().Add(time.Minute))
	play.play(ctx, s, positionClient(t, p, result), password)
	v := play[p]
	if v.operation == "" {
		t.Fatal("position not dispatched")
	}
	if candidate, _ := play.next(s, time.Now()); candidate.Leg != "" {
		t.Fatal("repeated position")
	}
	if err := caller.rtp.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var data []byte
	var packet [1500]byte
	for _, word := range []string{"position", "3", "wait", "2", "minutes"} {
		clip, err := positionClips.ReadFile("position/" + word + ".PCMU")
		if err != nil {
			t.Fatal(err)
		}
		// Locate a high-energy slice within this exact rendered speech token.
		best, peak := 0, 0
		for i := 0; i+80 <= len(clip); i += 80 {
			energy := 0
			for _, x := range clip[i : i+80] {
				energy += 127 - int(x&127)
			}
			if energy > peak {
				peak, best = energy, i
			}
		}
		if peak < 200 {
			t.Fatal("silent speech clip")
		}
		for {
			if i := bytes.Index(data, clip[best:best+80]); i >= 0 {
				data = data[i+80:]
				break
			}
			n, remote, e := caller.rtp.ReadFromUDP(packet[:])
			if e != nil || len(data) > 80000 {
				t.Fatalf("missing spoken token %s", word)
			}
			if n == 172 && packet[1]&127 == 0 && remote.String() == caller.peer.String() {
				data = append(data, packet[12:n]...)
			}
		}
	}
	play.interrupt(ctx, password, p.Leg)
	if _, err := os.Lstat(capturePath(v.operation)); !os.IsNotExist(err) {
		t.Fatal("prompt not retired")
	}
	if err := caller.sip.TerminateConfirmed(ctx); err != nil {
		t.Fatal("caller BYE")
	}
	t.Log("SERVING_POSITION_VERIFIED")
}
