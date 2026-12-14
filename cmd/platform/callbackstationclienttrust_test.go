package main

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"projectpoutinev2/internal/voicewire"
)

func TestCallbackStationClientDedicatedTrustConfiguration(t *testing.T) {
	legacy := newStationServiceFixtureTLS(t).ca
	scoped := newStationServiceFixtureTLS(t).ca
	encode := func(cert *x509.Certificate) []byte {
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	}
	if root, err := loadCallbackStationClientCA(""); err != nil || root != nil {
		t.Fatal("omitting the optional CA changed default trust")
	}
	if _, err := loadCallbackStationClientCA("relative-ca.crt"); err == nil {
		t.Fatal("accepted a relative CA path")
	}
	rootPath := filepath.Join(t.TempDir(), "scope-ca.crt")
	if err := os.WriteFile(rootPath, encode(scoped), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := loadCallbackStationClientCA(rootPath)
	if err != nil || !scoped.Equal(root) {
		t.Fatalf("could not load scoped CA: %v", err)
	}
	roots := x509.NewCertPool()
	if err := addCallbackStationClientCA(roots, legacy, encode(legacy), nil); err == nil {
		t.Fatal("accepted the legacy key for dedicated trust")
	}
	if err := addCallbackStationClientCA(roots, root, encode(legacy), []*x509.Certificate{scoped}); err == nil {
		t.Fatal("accepted a dedicated key shared with another lane")
	}
	if err := addCallbackStationClientCA(roots, root, encode(legacy), nil); err != nil {
		t.Fatal(err)
	}
	t.Setenv(browserActivationCAEnv, rootPath)
	if _, _, err := configuredCallbackBrowserActivation(t.Context(), nil, nil); err == nil {
		t.Fatal("enabled Browser activation using only a client CA")
	}
	t.Setenv(stationActivationCAEnv, rootPath)
	if _, err := configuredCallbackStationActivation(t.Context(), nil); err == nil {
		t.Fatal("enabled Station activation using only a client CA")
	}
}

func TestCallbackStationClientDedicatedTLSAndRoutes(t *testing.T) {
	legacy := newStationServiceFixtureTLS(t)
	station := newStationServiceFixtureTLS(t)
	browserCA, browserAdapter, otherAdapter := newCallbackFixtureClients(t, voicewire.CallbackBrowserLinkAdapterName)
	link := &callbackBrowserLinkService{activation: &callbackBrowserActivation{
		clientCA: browserCA, leaf: sha256.Sum256(browserAdapter.Certificate[0]),
	}}
	app := &application{callbackBrowserLink: link, callbackStation: &callbackStationService{browserLink: link,
		activation: &callbackStationActivation{clientCA: station.ca, claimLeaf: sha256.Sum256(station.executor.Certificate[0]),
			witnessLeaf: sha256.Sum256(station.witness.Certificate[0])}}}
	roots := x509.NewCertPool()
	for _, root := range []*x509.Certificate{legacy.ca, station.ca, browserCA} {
		roots.AddCert(root)
	}
	server := httptest.NewUnstartedServer(app.privateVoiceHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{legacy.server},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, VerifyConnection: app.verifyPrivateVoiceTLS}
	server.StartTLS()
	t.Cleanup(server.Close)

	for _, tc := range []struct {
		name, path string
		client     tls.Certificate
		want       int
	}{
		{"Browser checkout", voicewire.CallbackBrowserLinkCheckout, browserAdapter, http.StatusMethodNotAllowed},
		{"Station claim", callbackStationServiceClaimV2Path, station.executor, http.StatusMethodNotAllowed},
		{"Station witness", callbackStationServicePairPath, station.witness, http.StatusMethodNotAllowed},
		{"legacy client", voicewire.Path, legacy.switcher, http.StatusNoContent},
		{"unpinned Browser", voicewire.CallbackBrowserLinkCheckout, otherAdapter, 0},
		{"unpinned executor", callbackStationServiceClaimV2Path, station.other, 0},
		{"legacy-issued executor", callbackStationServiceClaimV2Path, legacy.executor, 0},
		{"Switch issued by Station CA", voicewire.Path, station.switcher, 0},
		{"Browser on Station route", callbackStationServiceClaimV2Path, browserAdapter, http.StatusForbidden},
		{"Station on Browser route", voicewire.CallbackBrowserLinkCheckout, station.executor, http.StatusForbidden},
		{"Station witness on claim route", callbackStationServiceClaimV2Path, station.witness, http.StatusForbidden},
		{"Browser on legacy route", voicewire.Path, browserAdapter, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := legacy.client(t, tc.client).Get(server.URL + tc.path)
			if err != nil && tc.want == 0 {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("HTTP %d, want %d", resp.StatusCode, tc.want)
			}
		})
	}

	for _, root := range []*x509.Certificate{browserCA, station.ca} {
		for _, name := range []string{voicewire.SwitchName, voicewire.BrowserName} {
			state := activationTestStationIdentity(name, name)
			state.VerifiedChains[0] = append(state.VerifiedChains[0], root)
			if err := app.verifyPrivateVoiceTLS(*state); err == nil {
				t.Fatalf("dedicated CA granted the generic voice role %s", name)
			}
		}
	}

	for _, tc := range []struct {
		name, path string
		client     tls.Certificate
		root       *x509.Certificate
	}{
		{"Browser", voicewire.CallbackBrowserLinkCheckout, browserAdapter, browserCA},
		{"Station", callbackStationServiceClaimV2Path, station.executor, station.ca},
	} {
		t.Run(tc.name+" exact chain", func(t *testing.T) {
			leaf, err := x509.ParseCertificate(tc.client.Certificate[0])
			if err != nil {
				t.Fatal(err)
			}
			for _, chains := range [][][]*x509.Certificate{{{leaf, legacy.ca}}, {{leaf, tc.root}, {leaf, legacy.ca}}} {
				state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: chains}
				if err := app.verifyPrivateVoiceTLS(state); err == nil {
					t.Fatal("accepted a pinned leaf with wrong or mixed trust")
				}
				req := httptest.NewRequest(http.MethodGet, tc.path, nil)
				req.TLS = &state
				w := httptest.NewRecorder()
				server.Config.Handler.ServeHTTP(w, req)
				if w.Code != http.StatusForbidden {
					t.Fatalf("private route accepted wrong or mixed trust with HTTP %d", w.Code)
				}
			}
		})
	}
}
