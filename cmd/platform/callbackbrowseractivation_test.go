package main

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/callbacksignal"
	"projectpoutinev2/internal/voicewire"
)

func TestInstalledBrowserActivationDefaultsOff(t *testing.T) {
	for _, key := range []string{browserActivationProfileEnv, browserActivationDBEnv, browserActivationRuntimeEnv, browserActivationLeafEnv} {
		t.Setenv(key, "")
	}
	if activation, pool, err := configuredCallbackBrowserActivation(t.Context(), nil, nil); activation != nil || pool != nil || err != nil {
		t.Fatal("absent configuration changed startup")
	}
	t.Setenv(browserActivationLeafEnv, strings.Repeat("a", 64))
	if activation, pool, err := configuredCallbackBrowserActivation(t.Context(), nil, nil); activation != nil || pool != nil || err == nil {
		t.Fatal("accepted partial activation")
	}
}

func TestInstalledBrowserActivationPublishesOnlyCommittedSlot(t *testing.T) {
	id := func(n int) string { return fmt.Sprintf("94d390d9-3f4a-478f-82fd-%012d", n) }
	offer := "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 0\r\na=rtpmap:0 PCMU/8000\r\na=rtcp-mux\r\na=fingerprint:sha-256 A0" +
		strings.Repeat(":A0", 31) + "\r\n"
	intent := callbacksignal.Intent{Tenant: id(1), Agent: id(2), Binding: id(3), Queue: id(4), Attempt: id(5), Interaction: id(6),
		Request: id(7), Revision: 3, Session: [32]byte{8}, OfferDigest: sha256.Sum256([]byte(offer)), Cutoff: time.Now().UTC().Add(10 * time.Second)}
	adapter := callbacksignal.Adapter{Grant: id(9), Boot: id(10), Leaf: [32]byte{11}}
	scope := voicewire.CallbackBrowserLinkScope{Tenant: intent.Tenant, Attempt: intent.Attempt, Runtime: id(11), Request: intent.Request,
		Revision: intent.Revision, Grant: adapter.Grant, AdapterBoot: adapter.Boot}
	slot := &callbackBrowserLinkSlot{intent: intent, adapter: adapter, scope: scope}
	link := &callbackBrowserLinkService{tenant: intent.Tenant, epoch: 1, activation: &callbackBrowserActivation{runtime: id(12), leaf: adapter.Leaf}}
	if err := link.publishCommitted(t.Context(), slot, offer); err == nil || link.currentSlot() != nil {
		t.Fatal("mismatched runtime installed an offer")
	}
	link.activation.runtime = scope.Runtime
	if err := link.publishCommitted(t.Context(), slot, offer+"a=sendrecv\r\n"); err == nil || link.currentSlot() != nil {
		t.Fatal("changed offer installed an offer")
	}
	if err := link.publishCommitted(t.Context(), slot, offer); err != nil || link.currentSlot() != slot {
		t.Fatalf("confirmed offer required a live runtime pool: %v", err)
	}
	t.Cleanup(func() { link.stop(intent.Session, intent.Attempt) })
	proof := callbackBrowserBoundReceipt{tenant: intent.Tenant, agent: intent.Agent, session: intent.Session, attempt: intent.Attempt,
		request: intent.Request, interaction: intent.Interaction, revision: intent.Revision, epoch: 1, deadline: intent.Cutoff, digest: intent.OfferDigest}
	if !link.hasBoundSlot(proof) || link.publishCommitted(t.Context(), &callbackBrowserLinkSlot{intent: intent, adapter: adapter, scope: scope}, offer) == nil {
		t.Fatal("published offer identity was lost or replaced")
	}
	proof.session = [32]byte{99}
	if link.hasBoundSlot(proof) {
		t.Fatal("sibling session could replay the original bound slot")
	}
	proof.session = intent.Session
	slot.signaling.Close()
	if link.hasBoundSlot(proof) {
		t.Fatal("a closed rendezvous could replay the original bound slot")
	}
}
