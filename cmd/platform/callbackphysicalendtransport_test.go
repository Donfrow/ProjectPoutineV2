package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestCallbackPhysicalEndTransportTrustAndRoutes(t *testing.T) {
	legacyCA := newStationServiceFixtureTLS(t).ca
	endCA := newStationServiceFixtureTLS(t).ca
	transport := &callbackPhysicalEndTransport{clientCA: endCA, db: new(sql.DB)}
	app := &application{callbackPhysicalEndTransport: transport}
	client := func(name string, roots ...*x509.Certificate) *tls.ConnectionState {
		leaf := &x509.Certificate{DNSNames: []string{name}, Raw: []byte(name), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		state := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
		for _, root := range roots {
			state.VerifiedChains = append(state.VerifiedChains, []*x509.Certificate{leaf, root})
		}
		return state
	}
	end := client(voicewire.CallbackPhysicalEndWorkerName, endCA)
	legacy := client(voicewire.SwitchName, legacyCA)
	for _, test := range []struct {
		name  string
		state *tls.ConnectionState
		valid bool
	}{
		{"End worker", end, true},
		{"legacy switch", legacy, true},
		{"End CA used for switch", client(voicewire.SwitchName, endCA), false},
		{"legacy CA used for End", client(voicewire.CallbackPhysicalEndWorkerName, legacyCA), false},
		{"End leaf with both chains", client(voicewire.CallbackPhysicalEndWorkerName, legacyCA, endCA), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := app.verifyPrivateVoiceTLS(*test.state); (err == nil) != test.valid {
				t.Fatalf("private TLS identity accepted=%t, want %t", err == nil, test.valid)
			}
		})
	}
	if err := (&application{}).verifyPrivateVoiceTLS(*end); err == nil {
		t.Fatal("disabled End transport accepted an End worker")
	}
	legacyHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := app.privateVoiceHandler(legacyHandler)
	for _, test := range []struct {
		path  string
		state *tls.ConnectionState
		want  int
	}{
		{voicewire.CallbackPhysicalEndDispatchPath, end, http.StatusMethodNotAllowed},
		{voicewire.CallbackPhysicalEndClaimPath, end, http.StatusMethodNotAllowed},
		{voicewire.CallbackPhysicalConnectedEndClaimPath, end, http.StatusMethodNotAllowed},
		{voicewire.CallbackPhysicalEndDispatchPath, legacy, http.StatusForbidden},
		{voicewire.CallbackPhysicalEndClaimPath, legacy, http.StatusForbidden},
		{voicewire.CallbackPhysicalConnectedEndClaimPath, legacy, http.StatusForbidden},
		{voicewire.Path, end, http.StatusForbidden},
		{voicewire.Path, client(voicewire.SwitchName, endCA), http.StatusForbidden},
		{voicewire.CallbackPhysicalEndDispatchPath + "/", end, http.StatusForbidden},
		{voicewire.Path, legacy, http.StatusNoContent},
	} {
		r := httptest.NewRequest(http.MethodGet, "https://"+voicewire.ServerName+test.path, nil)
		r.TLS = test.state
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, r)
		if reply.Code != test.want {
			t.Errorf("private route %s as %s: HTTP %d, want %d", test.path, test.state.PeerCertificates[0].DNSNames[0], reply.Code, test.want)
		}
	}
}

func TestCallbackPhysicalEndTransportRequiresCompleteSeparateTrust(t *testing.T) {
	ca := newStationServiceFixtureTLS(t).ca
	pemRoot := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	if _, err := parseCallbackPhysicalEndClientCA(pemRoot, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := parseCallbackPhysicalEndClientCA(append(append([]byte(nil), pemRoot...), pemRoot...), time.Now()); err == nil {
		t.Fatal("accepted multiple End roots")
	}
	if _, err := parseCallbackPhysicalEndClientCA(pemRoot, ca.NotAfter); err == nil {
		t.Fatal("accepted expired End root")
	}
	transport := &callbackPhysicalEndTransport{clientCA: ca}
	if err := transport.addClientCA(x509.NewCertPool(), pemRoot); err == nil {
		t.Fatal("accepted an End root shared with the legacy voice client trust")
	}

	t.Setenv(callbackPhysicalEndWorkerDBEnv, "")
	t.Setenv(callbackPhysicalEndClientCAEnv, "")
	if end, err := configuredCallbackPhysicalEndTransport(context.Background(), true); end != nil || err != nil {
		t.Fatal("absent End transport configuration affected legacy startup")
	}
	t.Setenv(callbackPhysicalEndClientCAEnv, filepath.Join(t.TempDir(), "end.ca"))
	if end, err := configuredCallbackPhysicalEndTransport(context.Background(), true); end != nil || err == nil {
		t.Fatal("partial End transport configuration was accepted")
	}
	t.Setenv(callbackPhysicalEndWorkerDBEnv, "postgres://v2_routing@localhost/ppv2_offer_qa_end")
	if end, err := configuredCallbackPhysicalEndTransport(context.Background(), true); end != nil || err == nil {
		t.Fatal("End transport accepted the routing database identity")
	}
}
