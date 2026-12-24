//go:build linux && securepauseqa

package main

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	media "projectpoutinev2/internal/callmedia"
	"projectpoutinev2/internal/localsip"
	rec "projectpoutinev2/internal/recordingevidence"
	"projectpoutinev2/internal/voicewire"
)

// Only the grant response is simulated. The production monitor worker owns
// peer verification, all ESL effects and automatic withdrawal on lease loss.
type qaMonitorGrant struct {
	command          voicewire.MonitorCommand
	revoked, started atomic.Bool
}

func (g *qaMonitorGrant) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var q voicewire.Claim
	v := g.command
	if req.URL.Path != voicewire.MonitorPath || json.NewDecoder(req.Body).Decode(&q) != nil || !q.Valid() ||
		q.Observation != v.Observation || q.Core != v.Core || g.revoked.Load() {
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	}
	v.Start = !g.started.Swap(true)
	v.Deadline = time.Now().Add(time.Second)
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
}

func qaMonitorNative(t *testing.T, ctx context.Context, password string, mode media.Mode, a, b, c qaNativeTransferEvent) (*qaMonitorGrant, func()) {
	t.Helper()
	pair := voicewire.BridgeCommand{Attempt: newObservationID(), Observation: newObservationID(), Core: a.core, Caller: a.leg, Station: b.leg, Deadline: time.Now().Add(12 * time.Second)}
	g := &qaMonitorGrant{command: voicewire.MonitorCommand{BridgeCommand: pair, Observer: c.leg, Mode: map[media.Mode]string{media.Listen: "listen", media.Coach: "coach", media.Barge: "barge"}[mode]}}
	spool := deliverySpool{state: deliveryState{Active: &voicewire.Event{Observation: pair.Observation, Binding: newObservationID()}}, connected: map[string]connectedPair{pair.Attempt: {command: pair, deadline: pair.Deadline}}}
	sub, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); spool.monitorWorker(sub, &http.Client{Transport: g}, password) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return g, stop
}

type qaNoSupervisorCapture struct{}

func (qaNoSupervisorCapture) Finalize(rec.Scope, []byte) error { return media.ErrUnavailable }

// Use orthogonal 20 ms PCMU tones to detect each talker after native mixing.
func qaSupervisorSignals(p []byte) int {
	mask := 0
	for bit, hz := range []float64{400, 950, 1550} {
		x, y := 0., 0.
		for i, s := range p {
			u := ^s
			v := (((int(u&15) << 3) + 132) << int(u>>4&7)) - 132
			if u&128 != 0 {
				v = -v
			}
			angle := 2 * math.Pi * float64(i) * hz / 8000
			x += float64(v) * math.Cos(angle)
			y += float64(v) * math.Sin(angle)
		}
		if math.Hypot(x, y) > 500*float64(len(p))/2 {
			mask |= 1 << bit
		}
	}
	return mask
}

func qaSupervisorHear(t *testing.T, l *qaTransferLeg, want, forbid int) {
	t.Helper()
	qaDrainNativeRTP(l.rtp)
	l.rtp.SetReadDeadline(time.Now().Add(850 * time.Millisecond))
	var raw [2048]byte
	heard := map[uint16]bool{}
	for len(heard) < 10 {
		n, from, err := l.rtp.ReadFromUDP(raw[:])
		if err != nil {
			t.Fatalf("native audience %d got %d matching packets", want, len(heard))
		}
		if n != 172 || from.String() != l.peer.String() || raw[0] != 128 || raw[1]&127 != 0 {
			continue
		}
		got := qaSupervisorSignals(raw[12:n])
		if got&forbid != 0 {
			t.Fatalf("native audience %d received forbidden mix %d", want, got)
		}
		if got&want == want {
			heard[uint16(raw[2])<<8|uint16(raw[3])] = true
		}
	}
}

func TestNativeSupervisorQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("isolated switch only")
	}
	password := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() != 65532 {
		t.Fatal("invalid fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Second)
	t.Cleanup(cancel)
	q := qaCallbackTrial{t: t, ctx: ctx, password: password}
	// The dedicated SurveyPromptQualification adds this immutable ConfigMap
	// entry. Preserve the historical test on the original qualification image.
	_, promptErr := os.Stat("/voice-config/resolved.PCMU")
	if promptErr != nil && !os.IsNotExist(promptErr) {
		t.Fatal(promptErr)
	}
	events := qaHoldEvents(t, ctx, password)
	var phase atomic.Uint32
	open := func(target localsip.Target, code string, hz float64) *qaTransferLeg {
		qaWait(t, ctx, 1200*time.Millisecond)
		return openSecurePauseLeg(t, ctx, target, code, [3]securePauseSpectrum{{hz, 0, 0}}, &phase)
	}
	customer := open(localsip.Admission, "", 400)
	a := qaTransferEvent(t, ctx, events, "caller", func(e qaNativeTransferEvent) bool { return e.parked("voice-switch", "7003", eslAdmissionID) })
	station := func(hz float64) (*qaTransferLeg, qaNativeTransferEvent) {
		code, digest := qaStationCode(t)
		leg := open(localsip.Station, code, hz)
		ev := qaTransferEvent(t, ctx, events, "station", func(e qaNativeTransferEvent) bool {
			return e.core == a.core && e.parked("voice-switch", "7004", eslStationID) && e.digest == digest
		})
		return leg, ev
	}
	agent, b := station(950)
	qaBridgeTransferLegs(t, ctx, password, a.leg, b.leg, eslAdmissionID)
	qaTransferEvent(t, ctx, events, "connected pair", func(e qaNativeTransferEvent) bool { return e.bridge(a, b) })
	qaSupervisorHear(t, agent, 1, 4)
	qaSupervisorHear(t, customer, 2, 4)
	k := media.Binding{Scope: rec.Scope{TenantID: newObservationID(), TaskID: newObservationID(), LegID: b.leg, SegmentID: newObservationID(), MediaVersionID: newObservationID()}, CallID: a.leg, QueueID: newObservationID(), AgentID: newObservationID(), AgentSession: newObservationID(), AcceptanceID: newObservationID()}
	p := media.Principal{TenantID: k.TenantID, UserID: newObservationID(), SessionID: newObservationID()}
	s := media.State{Binding: k, Revision: 1, SyntheticConnected: true, Supervisor: p, HumanSupervisor: true, QueueVisible: true, AgentVisible: true, Listen: true}
	bridge, err := media.Open(k, func(media.Binding, media.Principal) media.State { return s }, qaNoSupervisorCapture{}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	wrong := p
	wrong.SessionID = newObservationID()
	if bridge.Monitor(wrong, media.Listen) == nil {
		t.Fatal("foreign session")
	}
	for _, mode := range []media.Mode{media.Listen, media.Coach, media.Barge} {
		supervisor, c := station(1550)
		if c.leg == b.leg || c.leg == a.leg || bridge.Monitor(p, media.Listen) != nil {
			t.Fatal("listen admission")
		}
		if mode != media.Listen {
			if bridge.Monitor(p, mode) == nil {
				t.Fatal("missing separate grant")
			}
			s.Revision++
			s.Coach = mode == media.Coach
			s.Barge = mode == media.Barge
			if bridge.Monitor(p, mode) != nil {
				t.Fatal("mode denied")
			}
		}
		var grant *qaMonitorGrant
		var stop func()
		if promptErr == nil {
			grant, stop = qaMonitorNative(t, ctx, password, mode, a, b, c)
		} else {
			// Target the station. WRITE injects audio heard by this station.
			// READ also sends it along the customer's side of the bridge.
			set := func(key, value string) {
				if q.api("uuid_setvar "+c.leg+" eavesdrop_"+key+" "+value) != "+OK" {
					t.Fatal("native monitor policy")
				}
			}
			set("enable_dtmf", "false")
			if mode >= media.Coach {
				set("whisper_bleg", "true")
			}
			if mode == media.Barge {
				set("whisper_aleg", "true")
			}
			if who, active := bridge.Notice(); who != p || active != mode {
				t.Fatal("intervention authorization changed")
			}
			if !strings.HasPrefix(q.api("uuid_broadcast "+c.leg+" eavesdrop::"+b.leg+" aleg"), "+OK") {
				t.Fatal("monitor refused")
			}
		}
		qaSupervisorHear(t, supervisor, 3, 0)
		aw, cw := 1, 2
		if mode >= media.Coach {
			aw |= 4
		}
		if mode == media.Barge {
			cw |= 4
		}
		qaSupervisorHear(t, agent, aw, 4&^aw)
		qaSupervisorHear(t, customer, cw, 4&^cw)
		s.Revision++
		s.QueueVisible = false
		if _, active := bridge.Notice(); active != media.Off {
			t.Fatal("revocation ignored")
		}
		revokedAt := time.Now()
		if grant != nil {
			grant.revoked.Store(true)
		} else {
			q.killBridgeLeg(c.leg)
		}
		cutoff := ctx
		var cancelBye context.CancelFunc
		if grant != nil {
			cutoff, cancelBye = context.WithTimeout(ctx, 2*time.Second)
		}
		err := supervisor.sip.AwaitRemoteBye(cutoff)
		if cancelBye != nil {
			cancelBye()
		}
		if err != nil {
			t.Fatal("monitor release")
		}
		if grant != nil {
			t.Logf("production monitor mode %d withdrawn after %v", mode, time.Since(revokedAt))
			stop()
		}
		supervisor.cancel()
		qaWait(t, ctx, 160*time.Millisecond)
		qaSupervisorHear(t, agent, 1, 4)
		qaSupervisorHear(t, customer, 2, 4)
		if bridge.Monitor(p, media.Listen) == nil {
			t.Fatal("revoked rejoin")
		}
		t.Logf("mode %d verified and revoked", mode)
		s.Revision++
		s.QueueVisible = true
	}
	bye := make(chan error, 1)
	go func() { bye <- agent.sip.AwaitRemoteBye(ctx) }()
	if customer.sip.TerminateConfirmed(ctx) != nil {
		t.Fatal("customer release")
	}
	qaAwaitHoldBye(t, ctx, bye)
	if bridge.End(k) != nil || len(bridge.Interventions()) != 8 {
		t.Fatal("intervention audit")
	}
	t.Log("NATIVE_SUPERVISOR_VERIFIED")
	if promptErr == nil {
		t.Log("NATIVE_MONITOR_WORKER_VERIFIED")
	}
}
