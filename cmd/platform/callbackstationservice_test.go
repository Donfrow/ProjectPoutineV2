package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"projectpoutinev2/internal/voicewire"
)

func TestCallbackStationServiceDefaultsOff(t *testing.T) {
	t.Setenv(callbackStationServiceEnabledEnv, "")
	t.Setenv(callbackStationServiceClaimDBEnv, "")
	t.Setenv(callbackStationServiceWitnessDBEnv, "")
	if service, err := configuredCallbackStationService(t.Context(), true); err != nil || service != nil || callbackStationServiceConfigured() {
		t.Fatal("unconfigured private station service did not remain disabled")
	}
	t.Setenv(callbackStationServiceClaimDBEnv, "unused")
	if service, err := configuredCallbackStationService(t.Context(), true); err == nil || service != nil {
		t.Fatal("disabled private station service accepted a claim credential")
	}
	t.Setenv(callbackStationServiceEnabledEnv, "true")
	t.Setenv(callbackStationServiceWitnessDBEnv, "different")
	if service, err := configuredCallbackStationService(context.Background(), false); err == nil || service != nil {
		t.Fatal("private station service accepted credentials without the private voice listener")
	}
}

func TestCallbackStationServiceCanonicalRequestsAndVerifiedLeaf(t *testing.T) {
	const (
		tenant  = "00000000-0000-4000-8000-000000000001"
		attempt = "00000000-0000-4000-8000-000000000002"
		runtime = "00000000-0000-4000-8000-000000000003"
		request = "00000000-0000-4000-8000-000000000004"
		core    = "00000000-0000-4000-8000-000000000005"
		adapter = "00000000-0000-4000-8000-000000000006"
		leg     = "00000000-0000-4000-8000-000000000007"
	)
	validBody := `{"tenant":"` + tenant + `","attempt":"` + attempt + `","runtime":"` + runtime + `","request":"` + request + `"}`
	evidenceBody := `{"tenant":"` + tenant + `","attempt":"` + attempt + `","runtime":"` + runtime + `","kind":"station_park","leg":"` + leg +
		`","sequence":11,"rawAt":"2026-12-08T15:01:02.2Z"}`
	pairBody := `{"tenant":"` + tenant + `","attempt":"` + attempt + `","runtime":"` + runtime +
		`","switchCore":"` + core + `","adapterBoot":"` + adapter + `","observationId":"` + request + `","leg":"` + leg +
		`","commitAt":"2026-12-08T15:01:02.3Z","park":{"sequence":11,"rawAt":"2026-12-08T15:01:02.2Z"},` +
		`"terminal":{"sequence":12,"rawAt":"2026-12-08T15:01:02.1Z"}}`
	executor := &x509.Certificate{Raw: []byte("executor leaf"), DNSNames: []string{callbackStationServiceExecutorName}}
	witness := &x509.Certificate{Raw: []byte("witness leaf"), DNSNames: []string{callbackStationServiceWitnessName}}
	legacy := &x509.Certificate{Raw: []byte("switch leaf"), DNSNames: []string{voicewire.SwitchName}}
	state := func(certificate *x509.Certificate) *tls.ConnectionState {
		return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{certificate}, VerifiedChains: [][]*x509.Certificate{{certificate}}}
	}
	if voiceTLSVerify(*state(executor), false) == nil || voiceTLSVerify(*state(witness), false) == nil ||
		voiceTLSVerify(*state(executor), true) != nil || voiceTLSVerify(*state(legacy), false) != nil {
		t.Fatal("private TLS did not isolate default-disabled station purposes from legacy ingress")
	}
	for _, scenario := range []struct {
		name, method, path, body string
		peer                     *tls.ConnectionState
		want                     int
	}{
		{"witness cannot claim", http.MethodPost, callbackStationServiceClaimPath, validBody, state(witness), http.StatusForbidden},
		{"legacy switch cannot claim", http.MethodPost, callbackStationServiceClaimPath, validBody, state(legacy), http.StatusForbidden},
		{"leaf must occur in verified chain", http.MethodPost, callbackStationServiceClaimPath, validBody,
			&tls.ConnectionState{PeerCertificates: []*x509.Certificate{executor}, VerifiedChains: [][]*x509.Certificate{{witness}}}, http.StatusForbidden},
		{"post only", http.MethodGet, callbackStationServiceClaimPath, validBody, state(executor), http.StatusMethodNotAllowed},
		{"no query aliases", http.MethodPost, callbackStationServiceClaimPath + "?x=1", validBody, state(executor), http.StatusNotFound},
		{"no leading whitespace", http.MethodPost, callbackStationServiceClaimPath, " " + validBody, state(executor), http.StatusBadRequest},
		{"bounded body", http.MethodPost, callbackStationServiceClaimPath, validBody + strings.Repeat(" ", 2048), state(executor), http.StatusBadRequest},
		{"executor cannot submit a pair", http.MethodPost, callbackStationServicePairPath, pairBody, state(executor), http.StatusForbidden},
		{"pair post only", http.MethodGet, callbackStationServicePairPath, pairBody, state(witness), http.StatusMethodNotAllowed},
		{"one v1 receipt cannot use the pair route", http.MethodPost, callbackStationServicePairPath, evidenceBody, state(witness), http.StatusBadRequest},
		{"pair cannot use the v1 route", http.MethodPost, callbackStationServiceEvidencePath, pairBody, state(witness), http.StatusBadRequest},
		{"nested duplicate sequence", http.MethodPost, callbackStationServicePairPath, strings.Replace(pairBody, `"sequence":11`, `"sequence":11,"sequence":11`, 1), state(witness), http.StatusBadRequest},
		{"reversed sequence", http.MethodPost, callbackStationServicePairPath, strings.Replace(pairBody, `"sequence":12`, `"sequence":10`, 1), state(witness), http.StatusBadRequest},
		{"non-microsecond commit clock", http.MethodPost, callbackStationServicePairPath, strings.Replace(pairBody, `02.3Z`, `02.3000001Z`, 1), state(witness), http.StatusBadRequest},
		{"pair route rejects escaped alias", http.MethodPost, strings.Replace(callbackStationServicePairPath, "evidence", "%65vidence", 1), pairBody, state(witness), http.StatusNotFound},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			service := &callbackStationService{}
			h := service.privateHandler(voiceRoleHandler(http.NotFoundHandler()))
			req := httptest.NewRequest(scenario.method, "https://"+voicewire.ServerName+scenario.path, strings.NewReader(scenario.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Forwarded-Client-Cert", "ignored")
			req.TLS = scenario.peer
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != scenario.want || res.Body.Len() != 0 || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("private boundary returned status %d with %d body bytes, want %d with no body", res.Code, res.Body.Len(), scenario.want)
			}
		})
	}
}
