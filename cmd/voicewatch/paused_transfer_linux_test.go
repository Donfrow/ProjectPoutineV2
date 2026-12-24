//go:build linux && securepauseqa

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"projectpoutinev2/internal/localsip"
	"testing"
	"time"
)

// Keep the original recorder masked through Hold and Resume. Close the
// segment before releasing its station. A transferred call still on pause
// must not start a new recorder while protected frames can arrive.
func TestNativePausedTransfer(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("isolated switch only")
	}
	password := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() != 65532 {
		t.Fatal("invalid fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	t.Cleanup(cancel)
	qaWait(t, ctx, 1200*time.Millisecond)
	events := qaHoldEvents(t, ctx, password)
	pair := qaBuildHoldPair(t, ctx, password, events)
	a, b := pair.a, pair.b
	caller := pair.caller
	qaVerifyTransferMedia(t, ctx, caller, pair.station)
	root, err := os.OpenRoot(securePauseCaptureDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	base := newObservationID()
	path := filepath.Join(securePauseCaptureDir, base)
	in, out := base+"-in.PCMU", base+"-out.PCMU"
	x, y := securePauseCreate(t, root, in), securePauseCreate(t, root, out)
	defer root.Remove(in)
	defer root.Remove(out)
	securePauseControl(t, ctx, password, a.leg, "start", path, true)
	qaWait(t, ctx, 400*time.Millisecond)
	securePauseControl(t, ctx, password, a.leg, "mask", path, true)
	qaWait(t, ctx, 300*time.Millisecond)
	qaSetNativeHold(t, ctx, password, events, pair, true)
	qaWait(t, ctx, 400*time.Millisecond)
	qaSetNativeHold(t, ctx, password, events, pair, false)
	qaDrainNativeRTP(caller.rtp)
	qaDrainNativeRTP(pair.station.rtp)
	qaVerifyTransferMedia(t, ctx, caller, pair.station)
	qaWait(t, ctx, 300*time.Millisecond)
	securePauseControl(t, ctx, password, a.leg, "stop", path, true)
	release := qaTransferDispatch{password: password}
	conn, status := release.try(ctx, a.leg, b.leg, time.Now().Add(time.Second))
	if status != "sent" {
		t.Fatal(status)
	}
	defer conn.Close()
	qaTransferEvent(t, ctx, events, "repark", func(e qaNativeTransferEvent) bool {
		return e.core == a.core && e.leg == a.leg && e.parked(qaTransferContext, qaTransferRelease, qaTransferMarker)
	})
	qaAwaitHoldBye(t, ctx, pair.stationBye)
	pair.station.cancel()
	qaWait(t, ctx, 1200*time.Millisecond)
	code, digest := qaStationCode(t)
	next := qaOpenTransferLeg(t, ctx, localsip.Station, code, 51)
	c := qaTransferEvent(t, ctx, events, "new station", func(e qaNativeTransferEvent) bool {
		return e.core == a.core && e.leg != b.leg && e.parked("voice-switch", "7004", eslStationID) && e.digest == digest
	})
	qaBridgeTransferLegs(t, ctx, password, a.leg, c.leg, qaTransferMarker)
	qaTransferEvent(t, ctx, events, "replacement bridge", func(e qaNativeTransferEvent) bool { return e.bridge(a, c) })
	qaVerifyTransferMedia(t, ctx, caller, next)
	securePauseControl(t, ctx, password, a.leg, "unmask", path, false)
	for _, data := range [][]byte{securePauseRead(t, root, in, x), securePauseRead(t, root, out, y)} {
		if len(data) < 8000 || len(data) > 24000 {
			t.Fatalf("unexpected paused length %d", len(data))
		}
		for _, v := range data[4800:] {
			if v != 255 && v != 127 {
				t.Fatalf("non-silent hold/resume tail %x", v)
			}
		}
	}
	// Explicit resume on the replacement bridge opens a distinct segment.
	// Require both fresh sources and reject any old station frames.
	resumed := newObservationID()
	left, right := resumed+"-in.PCMU", resumed+"-out.PCMU"
	l, r := securePauseCreate(t, root, left), securePauseCreate(t, root, right)
	defer root.Remove(left)
	defer root.Remove(right)
	newPath := filepath.Join(securePauseCaptureDir, resumed)
	securePauseControl(t, ctx, password, a.leg, "start", newPath, true)
	qaWait(t, ctx, 600*time.Millisecond)
	securePauseControl(t, ctx, password, a.leg, "stop", newPath, true)
	for i, data := range [][]byte{securePauseRead(t, root, left, l), securePauseRead(t, root, right, r)} {
		seed := [][32]byte{caller.seed, next.seed}[i]
		matches := 0
		for j := range 256 {
			old := qaTransferSamples(pair.station.seed, byte(j))
			current := qaTransferSamples(seed, byte(j))
			if bytes.Contains(data, old[:]) {
				t.Fatal("old station leaked into replacement recording")
			}
			if bytes.Contains(data, current[:]) {
				matches++
			}
		}
		if matches < 12 {
			t.Fatalf("replacement direction %d had %d distinct frames", i, matches)
		}
	}
	bye := make(chan error, 1)
	go func() { bye <- next.sip.AwaitRemoteBye(ctx) }()
	if caller.sip.TerminateConfirmed(ctx) != nil {
		t.Fatal("caller BYE")
	}
	qaAwaitHoldBye(t, ctx, bye)
	t.Log("PAUSED_TRANSFER_VERIFIED")
}
