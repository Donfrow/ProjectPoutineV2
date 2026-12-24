package callmedia

import (
	"bytes"
	"fmt"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	e "projectpoutinev2/internal/recordingevidence"
)

func id(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
func key(n int) Binding {
	return Binding{e.Scope{TenantID: id(1), TaskID: id(n), LegID: id(n + 1), SegmentID: id(n + 2), MediaVersionID: id(n + 3)}, id(2), id(n + 4), id(n + 5), id(n + 6), id(n + 7)}
}

var sup = Principal{id(1), id(3), id(4)}

func allowed(k Binding) State {
	return State{Binding: k, Revision: 1, SyntheticConnected: true, Record: true, Consent: true, PauseAllowed: true, PauseSeconds: 5, Supervisor: sup, HumanSupervisor: true, QueueVisible: true, AgentVisible: true, Listen: true, Coach: true, Barge: true}
}
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func register(t *testing.T, o *e.Owner, k Binding, now time.Time) e.Request {
	obs := e.Observation{CheckedAt: now, ValidUntil: now.Add(25 * time.Second)}
	window := e.Window{NotBefore: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
	seg := e.Segment{Scope: k.Scope, OriginalQueueID: k.QueueID, AgentID: k.AgentID, AcceptedSessionID: k.AgentSession, AcceptanceID: k.AcceptanceID, AcceptedAt: now.Add(-time.Minute), StartedAt: now.Add(-time.Second), EndedAt: now}
	check(t, o.Register(seg, e.Consent{Scope: k.Scope, Synthetic: true, Granted: true, GrantedAt: seg.StartedAt, Observation: obs}, now.Add(time.Hour)))
	o.SetAccess(e.Facts{Segment: seg, Session: e.Session{TenantID: k.TenantID, ID: sup.SessionID, UserID: sup.UserID, Role: e.Supervisor, UserActive: true, Observation: obs, Window: window}, QueueGrant: e.QueueGrant{TenantID: k.TenantID, UserID: sup.UserID, QueueID: k.QueueID, Role: e.Supervisor, Window: window, Observation: obs}})
	return e.Request{Scope: k.Scope, SessionID: sup.SessionID}
}

// Send complete 20 ms frames through real local UDP sockets. No provider,
// microphone, native switch, or installed service participates.
func loop(t *testing.T, frequencies ...float64) PCMU {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(t, err)
	defer conn.Close()
	check(t, conn.SetDeadline(time.Now().Add(2*time.Second)))
	var input, output PCMU
	for i := range input {
		v := 0.
		for _, hz := range frequencies {
			v += 3000 * math.Sin(2*math.Pi*float64(i)*hz/8000)
		}
		input[i] = encode(int(v))
	}
	_, err = conn.WriteToUDP(input[:], conn.LocalAddr().(*net.UDPAddr))
	check(t, err)
	n, from, err := conn.ReadFromUDP(output[:])
	check(t, err)
	if n != len(input) || from.String() != conn.LocalAddr().String() || output != input {
		t.Fatal("loopback")
	}
	return output
}
func send(t *testing.T, b *Bridge, k Binding, a, c, s PCMU) Output {
	token, err := b.Begin(k)
	check(t, err)
	out, err := b.Deliver(token, a, c, s, sup)
	check(t, err)
	if _, err = b.Deliver(token, a, c, s, sup); err == nil {
		t.Fatal("replayed frame")
	}
	return out
}

func TestLoopbackMaskHoldTransferAndOwner(t *testing.T) {
	now := time.Now()
	clock := func() time.Time { return now }
	owner, err := e.NewOwner(t.TempDir(), clock)
	check(t, err)
	defer owner.Close()
	k, n := key(10), key(20)
	r := register(t, owner, k, now)
	r2 := register(t, owner, n, now)
	b, err := Open(k, func(k Binding, _ Principal) State { return allowed(k) }, owner, clock)
	check(t, err)
	a, c, d := loop(t, 350), loop(t, 900), loop(t, 697, 1209)
	send(t, b, k, a, c, d)
	check(t, b.Monitor(sup, Listen))
	stale, err := b.Begin(k)
	check(t, err)
	agent := Principal{k.TenantID, k.AgentID, k.AgentSession}
	if _, err = b.SecurePause(sup, true); err == nil {
		t.Fatal("supervisor paused")
	}
	_, err = b.SecurePause(agent, true)
	check(t, err)
	if _, err = b.Deliver(stale, d, d, d, sup); err == nil {
		t.Fatal("pre-pause ticket")
	}
	if out := send(t, b, k, a, c, d); out.MonitorCustomer != c {
		t.Fatal("pause muted live listener")
	}
	check(t, b.Treatment(k, true, false))
	send(t, b, k, d, d, d)
	check(t, b.Treatment(k, false, true))
	if b.Monitor(sup, Listen) == nil {
		t.Fatal("protected monitor")
	}
	if out := send(t, b, k, d, d, d); out.Mode != Off || out.ToAgent[1] != 255 {
		t.Fatal("protected digits")
	}
	stale, err = b.Begin(k)
	check(t, err)
	next, err := b.Transfer(k, n)
	check(t, err)
	if _, err = b.Deliver(stale, d, d, d, sup); err == nil {
		t.Fatal("stale leg")
	}
	if _, err = next.Deliver(stale, d, d, d, sup); err == nil {
		t.Fatal("foreign ticket")
	}
	check(t, next.Treatment(n, false, false))
	send(t, next, n, d, d, d)
	if _, err = next.SecurePause(agent, false); err == nil {
		t.Fatal("old session resumed")
	}
	stale, err = next.Begin(n)
	check(t, err)
	now = now.Add(6 * time.Second)
	if _, err = next.Deliver(stale, d, d, d, sup); err == nil {
		t.Fatal("delayed paused digits")
	}
	send(t, next, n, a, c, d)
	check(t, next.End(n))
	check(t, next.End(n))
	x, err := owner.Play(r)
	check(t, err)
	y, err := owner.Play(r2)
	check(t, err)
	if len(x) != 640 || len(y) != 320 || !bytes.Equal(x[160:], bytes.Repeat([]byte{255}, 480)) || !bytes.Equal(y[:160], bytes.Repeat([]byte{255}, 160)) {
		t.Fatal("mask length or content")
	}
	for i := range a {
		if x[i] != encode(decode(a[i])+decode(c[i])) || x[i] != y[i+160] {
			t.Fatal("unmasked audio")
		}
	}
}

func TestMonitorMixRevalidation(t *testing.T) {
	k := key(10)
	state := allowed(k)
	owner, err := e.NewOwner(t.TempDir(), time.Now)
	check(t, err)
	defer owner.Close()
	req := register(t, owner, k, time.Now())
	b, err := Open(k, func(Binding, Principal) State { return state }, owner, time.Now)
	check(t, err)
	a, c, v := loop(t, 400), loop(t, 800), loop(t, 1200)
	state.Listen = false
	if b.Monitor(sup, Listen) == nil {
		t.Fatal("listen prerequisite")
	}
	state.Listen = true
	var expected []byte
	for _, mode := range []Mode{Listen, Barge, Coach} {
		check(t, b.Monitor(sup, mode))
		out := send(t, b, k, a, c, v)
		if out.Mode != mode || out.Recipient != sup || out.MonitorAgent != a || out.MonitorCustomer != c {
			t.Fatal("monitor isolation")
		}
		for i := range a {
			av, cv := 0, 0
			if mode != Listen {
				av = decode(v[i])
			}
			if mode == Barge {
				cv = av
			}
			if out.ToAgent[i] != encode(decode(c[i])+av) || out.ToCustomer[i] != encode(decode(a[i])+cv) {
				t.Fatal("talk path")
			}
			expected = append(expected, encode(decode(a[i])+decode(c[i])+cv))
		}
	}
	pending, err := b.Begin(k)
	check(t, err)
	state.Coach = false
	if _, err = b.Deliver(pending, a, c, v, sup); err == nil {
		t.Fatal("revoked coach injected")
	}
	if _, m := b.Notice(); m != Listen || b.Monitor(sup, Coach) == nil {
		t.Fatal("downgrade")
	}
	state.AgentVisible = false
	if _, m := b.Notice(); m != Off {
		t.Fatal("scope revocation")
	}
	state.AgentVisible = true
	check(t, b.Monitor(sup, Listen))
	check(t, b.End(k))
	if _, m := b.Notice(); m != Off || b.Monitor(sup, Listen) == nil {
		t.Fatal("terminal monitor")
	}
	media, err := owner.Play(req)
	check(t, err)
	if !bytes.Equal(media, expected) {
		t.Fatal("coach recorded or barge missing")
	}
}

type failed struct{ calls int }

func (f *failed) Finalize(e.Scope, []byte) error { f.calls++; return ErrUnavailable }
func TestConcurrentTerminalFailure(t *testing.T) {
	k := key(10)
	sink := &failed{}
	b, err := Open(k, func(Binding, Principal) State { return allowed(k) }, sink, time.Now)
	check(t, err)
	send(t, b, k, PCMU{}, PCMU{}, PCMU{})
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if b.End(k) == nil {
				t.Error("failed sink succeeded")
			}
		})
	}
	wg.Wait()
	if sink.calls != 1 || len(b.audio) != 0 {
		t.Fatal("failure cleanup")
	}
}

func TestMonitorIdentityAndPolicyFences(t *testing.T) {
	k := key(10)
	state := allowed(k)
	b, err := Open(k, func(Binding, Principal) State { return state }, &failed{}, time.Now)
	check(t, err)
	for name, modify := range map[string]func(*State){
		"service token": func(s *State) { s.HumanSupervisor = false },
		"busy":          func(s *State) { s.OnCall = true },
		"wrong queue":   func(s *State) { s.QueueVisible = false },
		"wrong agent":   func(s *State) { s.AgentVisible = false },
		"self":          func(s *State) { s.Supervisor.UserID = k.AgentID },
		"other tenant":  func(s *State) { s.Supervisor.TenantID = id(99) },
	} {
		state = allowed(k)
		modify(&state)
		if b.Monitor(state.Supervisor, Listen) == nil {
			t.Fatal(name)
		}
	}
	state = allowed(k)
	state.Barge = false
	check(t, b.Monitor(sup, Listen))
	if b.Monitor(sup, Barge) == nil {
		t.Fatal("barge without grant")
	}
	other := sup
	other.SessionID = id(77)
	if b.Monitor(other, Off) == nil || b.Monitor(other, Coach) == nil {
		t.Fatal("session takeover")
	}
	check(t, b.Monitor(sup, Coach))
	pending, err := b.Begin(k)
	check(t, err)
	state.Revision++
	if _, err = b.Deliver(pending, PCMU{}, PCMU{}, PCMU{}, sup); err == nil {
		t.Fatal("prior revision")
	}
	state.Binding.LegID = id(99)
	if _, err = b.Begin(k); err == nil {
		t.Fatal("leg replaced")
	}
	if _, m := b.Notice(); m != Off {
		t.Fatal("retained monitor")
	}
}

func TestRevokedOwnerLeavesNoPlayback(t *testing.T) {
	k := key(10)
	owner, err := e.NewOwner(t.TempDir(), time.Now)
	check(t, err)
	defer owner.Close()
	req := register(t, owner, k, time.Now())
	b, err := Open(k, func(Binding, Principal) State { return allowed(k) }, owner, time.Now)
	check(t, err)
	send(t, b, k, PCMU{}, PCMU{}, PCMU{})
	check(t, owner.RevokeConsent(k.Scope))
	if b.End(k) == nil {
		t.Fatal("finalized revoked evidence")
	}
	if pcm, err := owner.Play(req); len(pcm) > 0 || err == nil {
		t.Fatal("played revoked evidence")
	}
}

func TestTerminalRechecksLookup(t *testing.T) {
	for _, action := range []string{"end", "transfer"} {
		for _, field := range []string{"consent", "record"} {
			t.Run(action+"_"+field, func(t *testing.T) {
				k := key(10)
				state := allowed(k)
				owner, err := e.NewOwner(t.TempDir(), time.Now)
				check(t, err)
				defer owner.Close()
				req := register(t, owner, k, time.Now())
				b, err := Open(k, func(Binding, Principal) State { return state }, owner, time.Now)
				check(t, err)
				send(t, b, k, PCMU{}, PCMU{}, PCMU{})
				if field == "consent" {
					state.Consent = false
				} else {
					state.Record = false
				}
				if action == "end" {
					err = b.End(k)
				} else {
					_, err = b.Transfer(k, key(20))
				}
				if err == nil || b.End(k) == nil || len(b.audio) != 0 {
					t.Fatal("revocation bypassed")
				}
				if pcm, err := owner.Play(req); len(pcm) != 0 || err == nil {
					t.Fatal("published after revocation")
				}
			})
		}
	}
}

func TestIdempotentStopAndInterventionAudit(t *testing.T) {
	k := key(10)
	s := allowed(k)
	s.Record = false
	b, err := Open(k, func(Binding, Principal) State { return s }, &failed{}, time.Now)
	check(t, err)
	token, err := b.Begin(k)
	check(t, err)
	check(t, b.Monitor(Principal{}, Off))
	_, err = b.Deliver(token, PCMU{}, PCMU{}, PCMU{}, sup)
	check(t, err)
	check(t, b.Monitor(sup, Listen))
	check(t, b.Monitor(sup, Barge))
	s.Barge = false
	b.Notice()
	check(t, b.End(k))
	entries := b.Interventions()
	if len(entries) != 4 {
		t.Fatal("audit length")
	}
	for i, mode := range []Mode{Listen, Barge, Listen, Off} {
		a := entries[i]
		if a.Supervisor != sup || a.Binding != k || a.To != mode || a.At.IsZero() || a.Reason == "" {
			t.Fatal("missing intervention context")
		}
	}
	if entries[2].Reason != "permission_revoked" || entries[3].Reason != "ended" {
		t.Fatal("wrong closure reason")
	}
	entries[0].Supervisor = Principal{}
	if b.Interventions()[0].Supervisor != sup {
		t.Fatal("mutable audit")
	}
}
