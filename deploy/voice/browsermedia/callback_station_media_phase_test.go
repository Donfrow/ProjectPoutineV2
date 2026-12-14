package main

import (
	"testing"
	"time"
)

func TestCallbackStationMediaPhase(t *testing.T) {
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	ready := now.Add(5 * time.Second)
	connected := now.Add(9 * time.Second)
	hard := now.Add(10 * time.Second)
	setup := callbackStationOwnerLeaseResponse{Deadline: hard, ReadyUntil: ready}
	grant := setup
	grant.ConnectedLeaseID = "12345678-1234-1234-1234-123456789abc"
	grant.ConnectedUntil = &connected

	t.Run("exact grant survives setup cutoff once", func(t *testing.T) {
		phase := newCallbackStationMediaPhase(now, hard, ready, true)
		if !phase.accept(now, setup) || !phase.accept(ready.Add(-time.Microsecond), grant) || !phase.accept(ready, grant) {
			t.Fatal("exact pre-cutoff grant did not continue the media phase")
		}
		if phase.remaining(ready) != connected.Sub(ready) || phase.accept(connected, grant) || phase.accept(now, grant) {
			t.Fatal("connected cutoff did not permanently seal authority")
		}
	})

	for _, tc := range []struct {
		name    string
		enabled bool
		at      time.Time
		change  func(*callbackStationOwnerLeaseResponse)
	}{
		{name: "disabled", at: now},
		{name: "late", enabled: true, at: ready},
		{name: "missing ID", enabled: true, at: now, change: func(r *callbackStationOwnerLeaseResponse) { r.ConnectedLeaseID = "" }},
		{name: "missing cutoff", enabled: true, at: now, change: func(r *callbackStationOwnerLeaseResponse) { r.ConnectedUntil = nil }},
		{name: "unchanged setup cutoff", enabled: true, at: now, change: func(r *callbackStationOwnerLeaseResponse) { r.ConnectedUntil = &ready }},
		{name: "exceeds hard cutoff", enabled: true, at: now, change: func(r *callbackStationOwnerLeaseResponse) {
			beyond := hard.Add(time.Microsecond)
			r.ConnectedUntil = &beyond
		}},
		{name: "changed original readiness", enabled: true, at: now, change: func(r *callbackStationOwnerLeaseResponse) {
			r.ReadyUntil = ready.Add(time.Microsecond)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			phase := newCallbackStationMediaPhase(now, hard, ready, tc.enabled)
			changed := grant
			if tc.change != nil {
				tc.change(&changed)
			}
			if phase.accept(tc.at, changed) || phase.accept(now, setup) {
				t.Fatal("invalid transition did not seal the original live phase")
			}
		})
	}

	t.Run("changed grant or setup fallback cannot rehydrate", func(t *testing.T) {
		changed := grant
		changed.ConnectedLeaseID = "42345678-1234-1234-1234-123456789abc"
		later := connected.Add(time.Microsecond)
		changedUntil := grant
		changedUntil.ConnectedUntil = &later
		for _, downgrade := range []callbackStationOwnerLeaseResponse{changed, changedUntil, setup} {
			phase := newCallbackStationMediaPhase(now, hard, ready, true)
			if !phase.accept(now, grant) || phase.accept(now, downgrade) || phase.accept(now, grant) {
				t.Fatal("lease replacement or lost authorization permitted media rehydration")
			}
		}
	})
}
