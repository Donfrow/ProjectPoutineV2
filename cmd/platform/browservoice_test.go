package main

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestPrivateVoiceCertificateRoles(t *testing.T) {
	handler := voiceRoleHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, c := range []struct {
		name, path string
		want       int
	}{
		{voicewire.BrowserName, voicewire.BrowserClaimPath, http.StatusNoContent},
		{voicewire.BrowserName, voicewire.ClaimPath, http.StatusForbidden},
		{voicewire.BrowserName, voicewire.EndClaimPath, http.StatusForbidden},
		{voicewire.BrowserName, voicewire.Path, http.StatusForbidden},
		{voicewire.SwitchName, voicewire.BrowserResultPath, http.StatusForbidden},
		{voicewire.SwitchName, voicewire.BrowserRecoveryAttachPath, http.StatusForbidden},
		{voicewire.BrowserName, voicewire.BrowserRecoveryAttachPath, http.StatusNoContent},
		{voicewire.SwitchName, voicewire.Path, http.StatusNoContent},
	} {
		req := httptest.NewRequest(http.MethodPost, c.path, nil)
		req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{DNSNames: []string{c.name}}}}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		if result.Code != c.want {
			t.Errorf("%s on %s returned %d, want %d", c.name, c.path, result.Code, c.want)
		}
	}
}

func TestBrowserRecoveryGraceAndGeneration(t *testing.T) {
	now := time.Now()
	a := &browserAttempt{request: "initial", claimed: true, lastSeen: now.Add(-4 * time.Second),
		recoverUntil: now.Add(8 * time.Second), recovery: &browserRecovery{request: "replacement", lastSeen: now}}
	hub := browserRendezvous{current: a}
	if hub.currentAt(now.Add(7*time.Second)) != a {
		t.Fatal("original browser heartbeat shortened the fixed detached grace")
	}
	if a.acceptsSidecar(voicewire.BrowserLeasePath, "initial") || a.acceptsSidecar(voicewire.BrowserLeasePath, "replacement") {
		t.Fatal("detached station accepted a peer lease before attach")
	}
	a.recovery.lastSeen = now.Add(7 * time.Second)
	if a.validAt(now.Add(8 * time.Second)) {
		t.Fatal("pending candidate heartbeat extended recovery")
	}
	a.recovery.attached = true
	if a.acceptsSidecar(voicewire.BrowserLeasePath, "initial") || !a.acceptsSidecar(voicewire.BrowserLeasePath, "replacement") ||
		a.acceptsSidecar(voicewire.BrowserResultPath, "replacement") {
		t.Fatal("installed media credentials authorized the wrong generation or route")
	}
	if !a.validAt(now.Add(8*time.Second)) || a.validAt(now.Add(13*time.Second)) {
		t.Fatal("installed replacement did not use the ordinary heartbeat")
	}
}

func TestRendezvousKeepsRecentHeartbeatAcrossParkDeadline(t *testing.T) {
	now := time.Now()
	a := &browserAttempt{parkDeadline: now.Add(-time.Millisecond), lastSeen: now.Add(-time.Second)}
	hub := browserRendezvous{current: a}
	if hub.currentAt(now) != a {
		t.Fatal("cached park deadline erased a peer before checking authoritative bridge state")
	}
	if hub.currentAt(now.Add(browserHeartbeat)) != nil || hub.current != nil {
		t.Fatal("an expired browser heartbeat retained its rendezvous")
	}
}
