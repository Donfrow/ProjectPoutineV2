package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

func TestCallbackBrowserBindingDefaultOffAndExclusive(t *testing.T) {
	t.Setenv(callbackBrowserBindingProfileEnv, "")
	t.Setenv(callbackBrowserBindingDBEnv, "")
	ctx := context.Background()
	app := &application{router: routing.New(nil), voice: voice.New(nil), callbackBrowserPendingEnabled: true}
	if binding, err := configuredCallbackBrowserBinding(ctx, app); binding != nil || err != nil {
		t.Fatal("absent binding profile changed startup")
	}
	t.Setenv(callbackBrowserBindingProfileEnv, "installed-local")
	if binding, err := configuredCallbackBrowserBinding(ctx, app); binding != nil || err == nil {
		t.Fatal("partial binding profile was accepted")
	}
	t.Setenv(callbackBrowserLinkRuntimeDSNEnv, "unexpected")
	if callbackBrowserBindingExclusive() {
		t.Fatal("bind-only profile accepted legacy runtime configuration")
	}

	if app.callbackBrowserRouter(localEndTenant) != app.router {
		t.Fatal("default Browser router was replaced")
	}
	promoted := app.router.WithPromotedCallbackBrowserIntents()
	app.callbackBrowserBinding = &callbackBrowserBinding{
		link: &callbackBrowserLinkService{tenant: localEndTenant}, store: promoted,
	}
	if app.callbackBrowserRouter(localEndTenant) != promoted || app.callbackBrowserRouter(localEndOther) != nil {
		t.Fatal("bind-only store escaped its tenant")
	}
	req := httptest.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+voicewire.CallbackBrowserLinkCheckout, nil)
	reply := httptest.NewRecorder()
	app.privateVoiceHandler(http.NotFoundHandler()).ServeHTTP(reply, req)
	if reply.Code != http.StatusForbidden {
		t.Fatal("bind-only profile opened a private Browser route")
	}
}

func TestCallbackBrowserBindingRequiresConfirmedExactCommit(t *testing.T) {
	link := &callbackBrowserLinkService{tenant: localEndTenant, epoch: 1}
	binding := &callbackBrowserBinding{link: link}
	receipt := routing.CallbackBrowserIntent{AttemptID: localEndRuntime, InteractionID: localEndTenant,
		RequestID: localEndOther, Revision: 3, Deadline: time.Now().UTC().Add(time.Minute)}
	session := [32]byte{1}
	proof := binding.proof(localEndTenant, localEndOther, session, receipt)
	proof.digest = [32]byte{2}
	for _, failure := range []struct {
		name string
		slot *callbackBrowserLinkSlot
		err  error
	}{
		{"no matching link", nil, nil},
		{"bind failed", nil, errors.New("scope retired")},
		{"unknown commit outcome", &callbackBrowserLinkSlot{}, errors.New("connection lost")},
	} {
		t.Run(failure.name, func(t *testing.T) {
			if binding.recordConfirmedBind(proof, func() (*callbackBrowserLinkSlot, error) {
				return failure.slot, failure.err
			}) || binding.hasProof(localEndTenant, localEndOther, session, receipt) {
				t.Fatal("unconfirmed binding appeared pending")
			}
		})
	}
	if !binding.recordConfirmedBind(proof, func() (*callbackBrowserLinkSlot, error) { return &callbackBrowserLinkSlot{}, nil }) ||
		!binding.hasProof(localEndTenant, localEndOther, session, receipt) || !binding.matchesProof(proof) {
		t.Fatal("confirmed exact binding was refused")
	}
	changed := proof
	changed.digest = [32]byte{3}
	if binding.matchesProof(changed) || binding.hasProof(localEndOther, localEndOther, session, receipt) ||
		binding.hasProof(localEndTenant, localEndOther, [32]byte{3}, receipt) {
		t.Fatal("mismatched scope matched the existing proof")
	}
	replacement := &callbackBrowserBinding{link: link}
	if replacement.hasProof(localEndTenant, localEndOther, session, receipt) {
		t.Fatal("replacement process inferred a pending binding")
	}
	expired := proof
	expired.deadline = time.Now().UTC().Add(-time.Second)
	binding.bound = expired
	if binding.matchesProof(expired) {
		t.Fatal("expired binding was accepted")
	}
}
