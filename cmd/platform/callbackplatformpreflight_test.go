package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestInstalledPlatformPreflightDeniesBeforeClaimDatabase(t *testing.T) {
	const tenant = "10000000-0000-0000-0000-000000000001"
	const runtime = "10000000-0000-0000-0000-000000000002"
	const attempt = "10000000-0000-0000-0000-000000000003"
	const request = "10000000-0000-0000-0000-000000000004"
	const core = "10000000-0000-0000-0000-000000000005"
	const path = voicewire.CallbackPlatformPreflightPath
	executor := activationTestStationIdentity(callbackStationServiceExecutorName, "executor")
	witness := activationTestStationIdentity(callbackStationServiceWitnessName, "witness")
	other := activationTestStationIdentity(callbackStationServiceExecutorName, "other executor")
	activation := &callbackStationActivation{tenant: tenant, runtime: runtime,
		claimLeaf: sha256.Sum256(executor.PeerCertificates[0].Raw), witnessLeaf: sha256.Sum256(witness.PeerCertificates[0].Raw)}
	input := voicewire.CallbackPlatformPreflightReport{Tenant: tenant, Attempt: attempt, Runtime: runtime, Request: request,
		SwitchCore: core, ObservedAt: time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC), Stage: voicewire.CallbackPlatformPreflightStage}
	wrongTenant, wrongStage := input, input
	wrongTenant.Tenant = core
	wrongStage.Stage = "telephony_link_unavailable_before_forward"
	for _, scenario := range []struct {
		name, target string
		enabled      bool
		client       *tls.ConnectionState
		report       voicewire.CallbackPlatformPreflightReport
		status       int
	}{
		{"default off", path, false, executor, input, http.StatusNotFound},
		{"wrong purpose", path, true, witness, input, http.StatusForbidden},
		{"wrong leaf", path, true, other, input, http.StatusForbidden},
		{"foreign scope", path, true, executor, wrongTenant, http.StatusForbidden},
		{"unapproved reason", path, true, executor, wrongStage, http.StatusBadRequest},
		{"query", path + "?extra=1", true, executor, input, http.StatusNotFound},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			service := &callbackStationService{activation: activation, browserLink: &callbackBrowserLinkService{}, platformPreflight: scenario.enabled}
			handler := service.privateHandler(http.NotFoundHandler())
			body, err := json.Marshal(scenario.report)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+scenario.target, bytes.NewReader(body))
			req.TLS = scenario.client
			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, req)
			if out.Code != scenario.status || out.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status %d, expected %d and no-store", out.Code, scenario.status)
			}
		})
	}
	t.Setenv(callbackPlatformPreflightEnv, "true")
	if err := (&application{}).configureCallbackPlatformPreflight(t.Context()); err == nil {
		t.Fatal("unprotected platform enabled an installed preflight route")
	}
}
