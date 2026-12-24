package main

import (
	"testing"
	"time"
)

func TestPrivatePhasePromotionBound(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	orig, ready := now.Add(30*time.Second), now.Add(5*time.Second)
	until := orig.Add(15 * time.Minute)
	r := callbackStationOwnerLeaseResponse{Deadline: orig, ReadyUntil: ready, ConnectedUntil: &until, ConnectedLeaseID: "29eede07-943d-43cf-8854-96e942363507"}
	fresh := func() *callbackStationMediaPhase {
		p := newCallbackStationMediaPhase(now, orig, ready, true)
		p.allowExtended = true
		return p
	}
	if newCallbackStationMediaPhase(now, orig, ready, true).accept(now, r) || fresh().accept(ready, r) {
		t.Fatal("promotion outside private setup")
	}
	p := fresh()
	if !p.accept(now, r) || !p.accept(orig.Add(time.Second), r) || p.remaining(until) > 0 {
		t.Fatal("post-setup cutoff")
	}
	until = until.Add(time.Microsecond)
	if fresh().accept(now, r) || p.accept(orig, r) || p.remaining(orig) > 0 {
		t.Fatal("unbounded or changed promotion")
	}
}
