package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestCallbackNoAnswerReceiptsRequireExactWitnessTrustAndScope(t *testing.T) {
	root, _, issue := newPreflightTestPKI(t)
	station := issue(voicewire.CallbackNoAnswerStationName, x509.ExtKeyUsageClientAuth)
	recipient := issue(voicewire.CallbackNoAnswerRecipientName, x509.ExtKeyUsageClientAuth)
	otherStation := issue(voicewire.CallbackNoAnswerStationName, x509.ExtKeyUsageClientAuth)
	state := func(leaf tls.Certificate) *tls.ConnectionState {
		cert, err := x509.ParseCertificate(leaf.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert, root}}}
	}
	const id = "10000000-0000-0000-0000-000000000001"
	const other = "10000000-0000-0000-0000-000000000002"
	instant := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	transport := &callbackNoAnswerReceiptTransport{clientCA: root, scope: callbackPhysicalEndScope{tenant: id, runtime: id},
		leaves: [len(callbackNoAnswerLanes)][sha256.Size]byte{sha256.Sum256(station.Certificate[0]), sha256.Sum256(recipient.Certificate[0])}}
	foreign := voicewire.CallbackNoAnswerStation{CallbackNoAnswerScope: voicewire.CallbackNoAnswerScope{Tenant: other, Attempt: id,
		Runtime: id, SwitchCore: id, AdapterBoot: id}, Park: voicewire.CallbackNoAnswerEvent{Leg: other, Sequence: 1, RawAt: instant},
		Terminal: voicewire.CallbackNoAnswerEvent{Leg: other, Sequence: 2, RawAt: instant}, CommitAt: instant, ObservedAt: instant}
	if !foreign.Valid() {
		t.Fatal("expected valid wire input for foreign scope test")
	}
	canonical, err := json.Marshal(foreign)
	if err != nil {
		t.Fatal(err)
	}
	alias := json.RawMessage(strings.Replace(string(canonical), `"tenant":`, `"Tenant":`, 1))
	duplicate := json.RawMessage(`{"tenant":"` + id + `",` + string(canonical[1:]))
	handler := transport.privateHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, scenario := range []struct {
		name, method, path string
		client             *tls.ConnectionState
		body               any
		status             int
	}{
		{"untrusted transport", http.MethodPost, voicewire.CallbackNoAnswerStationPath, nil, foreign, http.StatusForbidden},
		{"cross-purpose", http.MethodPost, voicewire.CallbackNoAnswerStationPath, state(recipient), foreign, http.StatusForbidden},
		{"other exact-purpose certificate", http.MethodPost, voicewire.CallbackNoAnswerStationPath, state(otherStation), foreign, http.StatusForbidden},
		{"foreign scope", http.MethodPost, voicewire.CallbackNoAnswerStationPath, state(station), foreign, http.StatusForbidden},
		{"aliased scope field", http.MethodPost, voicewire.CallbackNoAnswerStationPath, state(station), alias, http.StatusBadRequest},
		{"duplicate scope field", http.MethodPost, voicewire.CallbackNoAnswerStationPath, state(station), duplicate, http.StatusBadRequest},
		{"wrong method", http.MethodGet, voicewire.CallbackNoAnswerRecipientPath, state(recipient), nil, http.StatusMethodNotAllowed},
		{"query", http.MethodPost, voicewire.CallbackNoAnswerStationPath + "?extra=1", state(station), foreign, http.StatusNotFound},
		{"dedicated identity cannot call other voice methods", http.MethodPost, voicewire.Path, state(station), nil, http.StatusForbidden},
		{"ordinary voice path remains accessible", http.MethodPost, voicewire.Path, nil, nil, http.StatusNoContent},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			body, err := json.Marshal(scenario.body)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(scenario.method, "https://"+voicewire.ServerName+scenario.path, bytes.NewReader(body))
			req.TLS = scenario.client
			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, req)
			if out.Code != scenario.status || (scenario.status != http.StatusNoContent && out.Header().Get("Cache-Control") != "no-store") {
				t.Fatalf("got HTTP %d with Cache-Control %q, want %d", out.Code, out.Header().Get("Cache-Control"), scenario.status)
			}
		})
	}
	t.Setenv(callbackNoAnswerProfileEnv, "installed-local")
	if err := (&application{}).configureCallbackNoAnswerReceipts(t.Context()); err == nil {
		t.Fatal("unprotected Platform accepted the no-answer receipt profile")
	}
}

func TestCallbackNoAnswerApplierIsDefaultOffAndDigestOnly(t *testing.T) {
	root, _, issue := newPreflightTestPKI(t)
	station := issue(voicewire.CallbackNoAnswerStationName, x509.ExtKeyUsageClientAuth)
	applier := issue(voicewire.CallbackNoAnswerApplyName, x509.ExtKeyUsageClientAuth)
	state := func(leaf tls.Certificate) *tls.ConnectionState {
		cert, err := x509.ParseCertificate(leaf.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert, root}}}
	}
	const tenant = "333d0000-0000-0000-0000-000000000001"
	const attempt = "333d0000-0000-0000-0000-000000000002"
	const runtime = "333d0000-0000-0000-0000-000000000003"
	transport := &callbackNoAnswerReceiptTransport{clientCA: root, scope: callbackPhysicalEndScope{tenant: tenant, runtime: runtime},
		leaves: [len(callbackNoAnswerLanes)][sha256.Size]byte{sha256.Sum256(station.Certificate[0]), {}, sha256.Sum256(applier.Certificate[0])}}
	input := voicewire.CallbackNoAnswerApply{Tenant: attempt, Attempt: attempt, Runtime: runtime,
		StationDigest: strings.Repeat("1", 64), RecipientDigest: strings.Repeat("2", 64)}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name, path string
		enabled    bool
		client     *tls.ConnectionState
		body       []byte
		status     int
	}{
		{"default off", voicewire.CallbackNoAnswerApplyPath, false, state(applier), body, 403},
		{"witness cannot apply", voicewire.CallbackNoAnswerApplyPath, true, state(station), body, 403},
		{"applier cannot file receipt", voicewire.CallbackNoAnswerStationPath, true, state(applier), body, 403},
		{"foreign tenant", voicewire.CallbackNoAnswerApplyPath, true, state(applier), body, 403},
		{"cannot supply a retry budget", voicewire.CallbackNoAnswerApplyPath, true, state(applier),
			[]byte(string(body[:len(body)-1]) + `,"maxCustomerAttempts":100}`), 400},
		{"two different exact digests required", voicewire.CallbackNoAnswerApplyPath, true, state(applier),
			bytes.ReplaceAll(body, []byte(input.RecipientDigest), []byte(input.StationDigest)), 400},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			transport.apply = scenario.enabled
			req := httptest.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+scenario.path, bytes.NewReader(scenario.body))
			req.TLS = scenario.client
			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			transport.privateHandler(http.NotFoundHandler()).ServeHTTP(out, req)
			if out.Code != scenario.status || out.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("got HTTP %d, want %d and no-store", out.Code, scenario.status)
			}
		})
	}
}
