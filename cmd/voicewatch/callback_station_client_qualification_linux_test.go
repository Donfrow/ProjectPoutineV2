//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
)

func TestNativeCallbackStationClientQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_QA") != "1" {
		t.Skip("requires the disposable protected V2 station")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	q := openStationControl(t, ctx)
	var err error
	q.rtp, err = net.ListenUDP("udp4", stationLoopback(stationWitnessRTPPort))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.rtp.Close() })
	generation := stationPermitWitness{generation: qaCallbackUUID(t)}
	q.requireOK(t, q.control(t, "open", q.boot, generation, "-"))
	t.Cleanup(func() { q.requireOK(t, q.control(t, "retire", q.boot, generation, "-")) })

	for _, test := range []struct {
		name       string
		fromSwitch bool
	}{
		{"exact client BYE without incoming RTP", false},
		{"exact switch BYE without incoming RTP", true},
	} {
		if !t.Run(test.name, func(t *testing.T) {
			qaWait(t, ctx, 450*time.Millisecond)
			permit := q.arm(t, generation.generation, 6*time.Second, "ready")
			dialog, err := localsip.NewProtectedStationDialog(permit.generation, permit.attempt, permit.raw)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				dialog.Cleanup(ctx)
				if err := dialog.CloseProtectedStation(); err != nil {
					t.Error(err)
				}
			})
			if _, err := dialog.Establish(ctx, stationWitnessRTPPort); err != nil {
				t.Fatalf("protected shared SIP client failed to establish: %v", err)
			}
			status := q.awaitState(t, permit, "committed", time.Second)
			if status.channel == "" || status.commit.IsZero() || !status.commit.Before(permit.cutoff) {
				t.Fatal("shared client did not reach an exact timely native commitment")
			}
			q.requirePositiveEvents(t, permit, status)

			terminalCtx, finish := context.WithTimeout(ctx, 1400*time.Millisecond)
			defer finish()
			start := time.Now()
			if test.fromSwitch {
				if reply := q.api(t, "uuid_kill "+status.channel+" NORMAL_CLEARING"); !strings.HasPrefix(reply, "+OK") {
					t.Fatal("could not terminate the exact disposable switch channel")
				}
				err = dialog.AwaitRemoteBye(terminalCtx)
			} else {
				err = dialog.TerminateConfirmed(terminalCtx)
			}
			if err != nil {
				t.Fatalf("shared client did not complete exact SIP teardown: %v", err)
			}
			q.requireTerminal(t, permit, status)
			q.awaitTerminalEvent(t, permit, status.channel)
			elapsed := time.Since(start)
			q.assertNoAnswerEvents(t, permit.raw, 100*time.Millisecond)
			q.assertNoRTP(t)
			t.Logf("protected SIP shared client verified exact native terminal in %s with no RTP sent", elapsed.Round(time.Millisecond))
		}) {
			return
		}
	}
}
