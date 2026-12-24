//go:build linux && timedivrqa

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
)

// Exercise the installed admission route. Send ordinary PCMU and no
// telephone events so that the callback menu takes its enqueue fallback.
func TestInstalledPositionC1(t *testing.T) {
	if os.Getenv("V2_CALLBACK_C1_POSITION") != "1" {
		t.Skip("requires scoped synthetic admission route")
	}
	password := os.Getenv("ESL_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("installed loopback ESL identity is unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 19*time.Second)
	t.Cleanup(cancel)
	events := qaTransferEvents(t, ctx, password)
	caller := qaOpenTransferLeg(t, ctx, localsip.Admission, "", 55)
	a := qaTransferEvent(t, ctx, events, "position caller park", func(e qaNativeTransferEvent) bool {
		return e.parked("voice-switch", "7003", eslAdmissionID)
	})
	if err := caller.rtp.SetReadDeadline(time.Now().Add(16 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var data []byte
	var packet [1500]byte
	for _, word := range []string{"position", "1"} {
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
			if e != nil || len(data) > 160000 {
				t.Fatalf("missing spoken token %s", word)
			}
			if n == 172 && packet[1]&127 == 0 && remote.String() == caller.peer.String() {
				data = append(data, packet[12:n]...)
			}
		}
	}

	if err := caller.sip.TerminateConfirmed(ctx); err != nil {
		t.Fatal("caller BYE")
	}
	qaTransferEvent(t, ctx, events, "position hangup", func(e qaNativeTransferEvent) bool {
		return e.kind == "CHANNEL_HANGUP_COMPLETE" && e.core == a.core && e.leg == a.leg
	})
	fmt.Printf("CALLBACK_C1_POSITION %s %s 1\n", a.core, a.leg)
}
