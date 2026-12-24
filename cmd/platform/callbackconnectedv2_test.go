package main

import (
	"testing"
	"time"
)

func TestPrivateConnectedBounds(t *testing.T) {
	now := time.Now()
	slot := &callbackBrowserLinkSlot{originalLimit: now.Add(time.Second)}
	slot.intent.Cutoff = slot.originalLimit.UTC()
	link := &callbackBrowserLinkService{privateClaim: [32]byte{1}}
	bound := slot.intent.Cutoff.Add(15 * time.Minute)
	t.Setenv("V2_CALLBACK_CONNECTED_V2", "")
	if link.connectedBound(slot, now, bound) {
		t.Fatal("unapproved extension")
	}
	t.Setenv("V2_CALLBACK_CONNECTED_V2", "true")
	if (&callbackBrowserLinkService{}).connectedBound(slot, now, bound) || !link.connectedBound(slot, now, bound) || link.connectedBound(slot, now, bound.Add(time.Microsecond)) {
		t.Fatal("private limit")
	}
	slot.connected = callbackBrowserConnectedLease{id: "lease", until: bound, limit: slot.originalLimit.Add(15 * time.Minute)}
	slot.ownerLimit = now.Add(3 * time.Second)
	slot.adapterLimit = now.Add(4 * time.Second)
	if !link.connectedBound(slot, now.Add(2*time.Second), bound) || link.connectedBound(slot, slot.ownerLimit, bound) {
		t.Fatal("browser heartbeat")
	}
	slot.ownerLimit = bound
	if link.connectedBound(slot, slot.adapterLimit, bound) {
		t.Fatal("adapter heartbeat")
	}
	slot.adapterLimit = bound
	if link.connectedBound(slot, bound, bound) {
		t.Fatal("hard cap")
	}
}
