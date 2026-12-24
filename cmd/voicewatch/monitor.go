package main

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"projectpoutinev2/internal/voicewire"
	"strings"
	"time"
)

func monitorEffects(v voicewire.MonitorCommand) []string {
	if !v.Valid() || !v.Start {
		return nil
	}
	prefix := "uuid_setvar " + v.Observer + " eavesdrop_"
	out := []string{"sched_hangup +10 " + v.Observer + " NORMAL_CLEARING", prefix + "enable_dtmf false", prefix + "whisper_bleg false", prefix + "whisper_aleg false"}
	if v.Mode != "listen" {
		out[2] = prefix + "whisper_bleg true"
	}
	if v.Mode == "barge" {
		out[3] = prefix + "whisper_aleg true"
	}
	return append(out, "uuid_broadcast "+v.Observer+" eavesdrop::"+v.Station+" aleg")
}

// The switch owns a short hard stop even if the observer disappears.
// Missing authorization or pair evidence withdraws the monitor immediately.
func (s *deliverySpool) monitorWorker(ctx context.Context, client *http.Client, password string) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	var active voicewire.MonitorCommand
	stop := func() {
		if active.Observer == "" {
			return
		}
		_ = withSwitchControl(context.Background(), password, time.Now().Add(time.Second), func(_ context.Context, c net.Conn, r *bufio.Reader) error {
			if verifySwitchLeg(c, r, active.Observer, eslStationID) {
				_, _ = boundedESLAPI(c, r, "uuid_kill "+active.Observer+" NORMAL_CLEARING")
			}
			// If withdrawal is uncertain, retry on the next poll and
			// refuse any replacement monitor until absence is proven.
			if exists, err := boundedESLAPI(c, r, "uuid_exists "+active.Observer); err == nil && exists == "false" {
				active = voicewire.MonitorCommand{}
			}
			return nil
		})
	}
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		claim, ok := s.endClaim(time.Now())
		if !ok {
			stop()
			continue
		}
		var v voicewire.MonitorCommand
		limited, cancel := context.WithTimeout(ctx, 650*time.Millisecond)
		ok = fetchVoiceCommand(limited, client, claim, voicewire.MonitorPath, &v)
		cancel()
		if !ok || !v.Valid() || v.Core != claim.Core || v.Observation != claim.Observation || !time.Now().Before(v.Deadline) {
			stop()
			continue
		}
		s.mu.Lock()
		live := s.eligibleLivePair(v.BridgeCommand, time.Now())
		s.mu.Unlock()
		if !live {
			stop()
			continue
		}
		if active.Observer != "" && !sameMonitor(active, v) {
			stop()
			if active.Observer != "" {
				continue
			}
		}
		if !v.Start || active.Observer != "" {
			continue
		}
		started := false
		_ = withSwitchPair(ctx, password, v.BridgeCommand, func(_ context.Context, c net.Conn, r *bufio.Reader) error {
			if !verifySwitchLeg(c, r, v.Observer, eslStationID) || !verifySwitchPeers(c, r, v.BridgeCommand) {
				return nil
			}
			active = v
			for _, cmd := range monitorEffects(v) {
				if time.Now().After(v.Deadline) {
					return nil
				}
				reply, err := boundedESLAPI(c, r, cmd)
				if err != nil || !strings.HasPrefix(reply, "+OK") {
					return nil
				}
			}
			started = true
			return nil
		})
		if !started {
			stop()
		}
	}
}

func sameMonitor(a, b voicewire.MonitorCommand) bool {
	return a.Observer == b.Observer && a.Mode == b.Mode && a.Attempt == b.Attempt &&
		a.Observation == b.Observation && a.Core == b.Core && a.Caller == b.Caller &&
		a.Station == b.Station && a.Transfer == b.Transfer
}
