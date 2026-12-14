package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

var connectedTestScope = callbackPhysicalEndScope{tenant: "b2a54ce3-ed0c-4936-87e0-f212a19dc179", runtime: "a36cd2bf-a7ba-4cb1-b5ac-0aa67109846a"}

func TestConnectedBrokerDefaultsOffAndFencesActivation(t *testing.T) {
	for _, key := range []string{connectedActivationProfileEnv, connectedActivationDBEnv, connectedActivationCAEnv, connectedActivationLeafEnv} {
		t.Setenv(key, "")
	}
	if transport, err := configuredCallbackPhysicalConnectedTransport(t.Context(), nil, nil, nil); transport != nil || err != nil {
		t.Fatalf("absent profile changed startup: %v", err)
	}
	t.Setenv(connectedActivationLeafEnv, strings.Repeat("a", 64))
	if transport, err := configuredCallbackPhysicalConnectedTransport(t.Context(), nil, nil, nil); transport != nil || err == nil {
		t.Fatal("accepted a partial connected broker configuration")
	}
	leaf := sha256.Sum256([]byte("broker"))
	browser := &callbackBrowserLinkService{active: true, tenant: connectedTestScope.tenant, control: &sql.DB{},
		activation: &callbackBrowserActivation{runtime: connectedTestScope.runtime}}
	station := &callbackStationService{browserLink: browser, activation: &callbackStationActivation{
		tenant: connectedTestScope.tenant, runtime: connectedTestScope.runtime}}
	delivery := &callbackPhysicalDeliveryTransport{scope: connectedTestScope}
	if !connectedBrokerMatchesActivation(browser, station, delivery, leaf) {
		t.Fatal("rejected exact configured authority")
	}
	browser.active = false
	if connectedBrokerMatchesActivation(browser, station, delivery, leaf) {
		t.Fatal("accepted pre-active Browser profile")
	}
	browser.active = true
	station.activation.runtime = connectedTestScope.tenant
	if connectedBrokerMatchesActivation(browser, station, delivery, leaf) {
		t.Fatal("accepted a crossed runtime")
	}
	station.activation.runtime = connectedTestScope.runtime
	delivery.pins[0] = leaf
	if connectedBrokerMatchesActivation(browser, station, delivery, leaf) {
		t.Fatal("accepted a delivery worker leaf for the connected broker")
	}
}

func TestConnectedBrokerPinsTLSAndPurpose(t *testing.T) {
	serverIdentity := newStationServiceFixtureTLS(t)
	root, approved, unpinned := newCallbackFixtureClients(t, voicewire.CallbackPhysicalConnectedBrokerName)
	transport := &callbackPhysicalConnectedTransport{clientCA: root, leaf: sha256.Sum256(approved.Certificate[0]), scope: connectedTestScope}
	roots := x509.NewCertPool()
	roots.AddCert(serverIdentity.ca)
	if err := transport.addClientCA(roots, nil, root); err == nil {
		t.Fatal("accepted a connected CA also used by another lane")
	}
	if err := transport.addClientCA(roots, nil); err != nil {
		t.Fatal(err)
	}
	app := application{callbackPhysicalConnectedTransport: transport}
	server := httptest.NewUnstartedServer(app.privateVoiceHandler(http.NotFoundHandler()))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{serverIdentity.server},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, VerifyConnection: app.verifyPrivateVoiceTLS}
	server.StartTLS()
	defer server.Close()
	for _, tc := range []struct {
		name string
		cert tls.Certificate
		path string
		want int
	}{
		{"claim", approved, voicewire.CallbackPhysicalConnectedClaimPath, http.StatusMethodNotAllowed},
		{"confirm", approved, voicewire.CallbackPhysicalConnectedConfirmPath, http.StatusMethodNotAllowed},
		{"wrong pin", unpinned, voicewire.CallbackPhysicalConnectedClaimPath, 0},
		{"wrong route", approved, voicewire.Path, http.StatusForbidden},
		{"legacy client", serverIdentity.switcher, voicewire.CallbackPhysicalConnectedClaimPath, http.StatusForbidden},
		{"legacy route", serverIdentity.switcher, voicewire.Path, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := serverIdentity.client(t, tc.cert).Get(server.URL + tc.path)
			if err != nil && tc.want == 0 {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("got HTTP %d, want %d", resp.StatusCode, tc.want)
			}
		})
	}
}

func TestConnectedBrokerChecksCanonicalScopeBeforeDatabase(t *testing.T) {
	other := "7b8535cf-5fe5-42e5-8b12-4eb85c3e976a"
	root := &x509.Certificate{Raw: []byte("connected root")}
	leaf := &x509.Certificate{Raw: []byte("connected client"), DNSNames: []string{voicewire.CallbackPhysicalConnectedBrokerName},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	transport := &callbackPhysicalConnectedTransport{clientCA: root, scope: connectedTestScope, leaf: sha256.Sum256(leaf.Raw)}
	handler := transport.privateHandler(http.NotFoundHandler())
	tlsState := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf, root}}}
	probe := func(path string, payload any, space bool, want int) {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if space {
			body = append(body, ' ')
		}
		r := httptest.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.TLS = tlsState
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got HTTP %d, want %d", w.Code, want)
		}
	}
	claim := voicewire.CallbackPhysicalConnectedClaimRequest{Tenant: connectedTestScope.tenant, Runtime: connectedTestScope.runtime, Attempt: other, Request: other}
	probe(voicewire.CallbackPhysicalConnectedClaimPath, claim, false, http.StatusServiceUnavailable)
	probe(voicewire.CallbackPhysicalConnectedClaimPath, claim, true, http.StatusBadRequest)
	claim.Tenant = other
	probe(voicewire.CallbackPhysicalConnectedClaimPath, claim, false, http.StatusForbidden)
	confirm := voicewire.CallbackPhysicalConnectedConfirmation{Tenant: connectedTestScope.tenant, Runtime: connectedTestScope.runtime,
		Attempt: other, Request: other, LeaseID: other, ScopeDigest: strings.Repeat("a", 64), Signature: strings.Repeat("a", 128),
		AcknowledgedAt: time.Now().UTC().Truncate(time.Microsecond)}
	probe(voicewire.CallbackPhysicalConnectedConfirmPath, confirm, false, http.StatusServiceUnavailable)
	confirm.Runtime = other
	probe(voicewire.CallbackPhysicalConnectedConfirmPath, confirm, false, http.StatusForbidden)
}
