package main

import (
	"projectpoutinev2/internal/voicewire"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrivatePlanSingleConsumer(t *testing.T) {
	id := func(n string) string { return "aea00000-0000-4000-8000-00000000000" + n }
	slot := &callbackBrowserLinkSlot{scope: voicewire.CallbackBrowserLinkScope{Tenant: id("1"), Attempt: id("2"), Runtime: id("3"), Request: id("4"), Grant: id("5"), AdapterBoot: id("6"), Revision: 1},
		station: callbackStationServiceClaim{Tenant: id("1"), Attempt: id("2"), Runtime: id("3"), Request: id("7")}, privatePlan: &privateStationPlan{Capability: "sentinel"}}
	slot.intent.Attempt = id("2")
	slot.intent.Cutoff = time.Now().Add(time.Second)
	req := privatePlanRequest{Tenant: id("1"), Runtime: id("3")}
	if slot.takePrivatePlan(req) != nil {
		t.Fatal("not ready")
	}
	slot.readyUntil = slot.intent.Cutoff
	slot.proof[0] = 1
	if slot.takePrivatePlan(privatePlanRequest{Tenant: id("4"), Runtime: id("3")}) != nil {
		t.Fatal("wrong tenant")
	}
	var n atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if p := slot.takePrivatePlan(req); p != nil {
				if p.Capability != "sentinel" || p.Browser != slot.scope || p.Station != slot.station {
					t.Error("plan scope changed")
				}
				n.Add(1)
			}
		}()
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatal("capability spent multiple times")
	}
}
func TestPrivateProfileRequiresExclusiveStation(t *testing.T) {
	t.Setenv(privateStationEnv, "installed-local")
	if !callbackBrowserBindingConfigured() {
		t.Fatal("profile ignored")
	}
	if _, e := configuredCallbackBrowserBinding(t.Context(), &application{}); e == nil {
		t.Fatal("unconfigured tenant accepted")
	}
}
