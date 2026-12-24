package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

type ledger struct {
	d                                 dispatch
	state                             string
	events                            string
	fence, loseCommit, loseQuarantine bool
}

func (l *ledger) reconcile(context.Context, scope) (string, error) {
	l.events += "r"
	return l.state, nil
}
func (l *ledger) poll(context.Context, scope) (dispatch, bool, error) {
	l.events += "p"
	return l.d, true, nil
}
func (l *ledger) intent(_ context.Context, d dispatch) (bool, error) {
	l.events += "i"
	if d != l.d || l.fence {
		return false, nil
	}
	l.state = "pending"
	if l.loseCommit {
		return false, unavailable
	}
	return true, nil
}
func (l *ledger) unknown(ctx context.Context, d dispatch) (bool, error) {
	l.events += "u"
	if ctx.Err() != nil || d != l.d || l.loseQuarantine {
		return false, unavailable
	}
	l.state = "unknown"
	return true, nil
}
func fixture() (service, *ledger) {
	s := scope{workerID(), workerID(), workerID(), "sip:1234@10.10.0.10:5060"}
	l := &ledger{state: "idle", d: dispatch{s.tenant, s.station, s.worker, workerID(), 4, workerID(), workerID(), workerID(), time.Now().UTC().Add(15 * time.Second), s.target}}
	return service{s, l, func(ctx context.Context, d dispatch) bool {
		deadline, ok := ctx.Deadline()
		if !ok || !deadline.Equal(d.Deadline) || d != l.d || l.state != "pending" {
			panic("unfenced dispatch")
		}
		l.events += "s"
		return true
	}, func() bool { return true }}, l
}

func TestAcceptedRequiresIndependentTerminal(t *testing.T) {
	s, l := fixture()
	for _, want := range []string{"accepted", "pending", "pending"} {
		if got, e := s.step(t.Context(), false); e != nil || got != want {
			t.Fatal(got, e)
		}
	}
	l.state = "settled"
	if e := s.loop(t.Context(), true); e != nil || l.events != "rpisrrr" {
		t.Fatal(l.events, e)
	}
}
func TestUnknownNeverRedials(t *testing.T) {
	for _, lost := range []bool{false, true} {
		s, l := fixture()
		l.loseQuarantine = lost
		ctx, stop := context.WithCancel(t.Context())
		s.send = func(context.Context, dispatch) bool { l.events += "s"; stop(); return false }
		got, err := s.step(ctx, false)
		stop()
		if (err != nil) != lost || (!lost && got != "unknown") {
			t.Fatal(got, err)
		}
		// A new process must respect a committed intent even after a lost quarantine write.
		s.worker = workerID()
		if got, e := s.step(t.Context(), false); e != nil || got != l.state {
			t.Fatal(got, e)
		}
		l.state = "unknown"
		if s.loop(t.Context(), true) == nil || l.events != "rpisurr" {
			t.Fatal(l.events)
		}
	}
}
func TestIntentAndConfigFences(t *testing.T) {
	for _, tc := range []struct {
		kind, events string
		fail         bool
	}{
		{"stale", "rpi", false}, {"commit", "rpi", true}, {"rotated", "rpiu", false}, {"unaligned", "rp", true}, {"revoked", "", true},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			s, l := fixture()
			l.fence = tc.kind == "stale"
			l.loseCommit = tc.kind == "commit"
			if tc.kind == "unaligned" {
				l.d.Station = workerID()
			}
			s.unchanged = func() bool { return tc.kind != "revoked" && !(tc.kind == "rotated" && l.state == "pending") }
			_, e := s.step(t.Context(), false)
			if (e != nil) != tc.fail || l.events != tc.events {
				t.Fatal(l.events, e)
			}
		})
	}
}
func TestRejectInvalidLeases(t *testing.T) {
	for _, change := range []func(*dispatch){
		func(d *dispatch) { d.Worker = workerID() }, func(d *dispatch) { d.Tenant = workerID() },
		func(d *dispatch) { d.RecipientLeg = d.StationLeg }, func(d *dispatch) { d.Epoch = 0 },
		func(d *dispatch) { d.SwitchCore = "bad" }, func(d *dispatch) { d.Target = "sip:1235@10.10.0.10:5060" },
		func(d *dispatch) { d.Deadline = time.Now().Add(time.Minute) }, func(d *dispatch) { d.Deadline = time.Now().Add(-time.Second) },
	} {
		s, l := fixture()
		change(&l.d)
		if got, e := s.step(t.Context(), false); l.events != "rp" || e == nil && got != "expired" {
			t.Fatal(l.events, got, e)
		}
	}
}
func TestFailClosedInputs(t *testing.T) {
	t.Setenv("V2_CALLBACK_SERVICE", "qa")
	for _, args := range [][]string{nil, {"--pilot"}, {"--check", "--drain"}, {"--target=127.0.0.1"}} {
		if run(t.Context(), args) == nil {
			t.Fatal(args)
		}
	}
	if !dsnPattern.MatchString(testDSN()) {
		t.Fatal("fixed database path rejected")
	}
	for _, bad := range []string{strings.Replace(testDSN(), "verify-full", "disable", 1), strings.Replace(testDSN(), dbHost, "localhost", 1), testDSN() + "&sslrootcert=file", strings.Replace(testDSN(), role, "v2_bootstrap", 1)} {
		if dsnPattern.MatchString(bad) {
			t.Fatal("unexpected DSN accepted")
		}
	}
}
func testDSN() string {
	return "postgres://" + role + ":" + strings.Repeat("a", 64) + "@" + dbHost + ":5432/poutine_v2?sslmode=verify-full"
}
