package main

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"

	"projectpoutinev2/internal/voicewire"
)

func TestCallbackCustodyTransferDefaultsOff(t *testing.T) {
	t.Setenv(callbackCustodyTransferEnabledEnv, "")
	t.Setenv(callbackCustodyWitnessDSNEnv, "")
	t.Setenv(callbackCustodyTransferDSNEnv, "")
	service, err := newConfiguredCallbackCustodyTransferService(t.Context(), true, nil)
	if err != nil || service != nil || callbackCustodyTransferConfigured() {
		t.Fatal("the unconfigured Platform enabled callback custody transfer")
	}
	app := &application{}
	handler := app.privateVoiceHandler(http.NotFoundHandler())
	for _, path := range []string{voicewire.CallbackCustodyAttestationPath, voicewire.CallbackCustodyTransferPath} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, path, nil)
		request.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{DNSNames: []string{voicewire.SwitchName}}}}
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusNotFound {
			t.Fatalf("disabled custody route %s returned HTTP %d", path, response.Code)
		}
	}
	t.Setenv(callbackCustodyWitnessDSNEnv, "stray-credentials")
	if service, err := newConfiguredCallbackCustodyTransferService(t.Context(), true, nil); err == nil || service != nil {
		t.Fatal("disabled custody transfer accepted credentials")
	}
	t.Setenv(callbackCustodyTransferEnabledEnv, "true")
	t.Setenv(callbackCustodyTransferDSNEnv, "other-credentials")
	if service, err := newConfiguredCallbackCustodyTransferService(t.Context(), true, nil); err == nil || service != nil {
		t.Fatal("custody transfer accepted an absent eligibility service")
	}
}
