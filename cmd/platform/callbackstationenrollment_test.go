package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestCallbackStationEnrollmentTLSHandshake(t *testing.T) {
	serverIdentity := newStationServiceFixtureTLS(t)
	parsedRoot, approved, unpinned := newCallbackFixtureClients(t, callbackStationEnrollmentName)
	roots := x509.NewCertPool()
	roots.AddCert(parsedRoot)
	transport := &callbackStationEnrollmentTransport{db: new(sql.DB), clientCA: parsedRoot,
		leaf: sha256.Sum256(approved.Certificate[0])}
	server := httptest.NewUnstartedServer(transport)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{serverIdentity.server},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, VerifyConnection: transport.verifyConnection}
	server.StartTLS()
	t.Cleanup(server.Close)

	for _, probe := range []struct {
		name  string
		cert  tls.Certificate
		allow bool
	}{
		{"exact leaf", approved, true},
		{"same purpose and CA but different leaf", unpinned, false},
		{"legacy client", serverIdentity.switcher, false},
	} {
		t.Run(probe.name, func(t *testing.T) {
			resp, err := serverIdentity.client(t, probe.cert).Get(server.URL + callbackStationEnrollmentPath)
			if err != nil {
				if probe.allow {
					t.Fatal(err)
				}
				return
			}
			defer resp.Body.Close()
			if !probe.allow || resp.StatusCode != http.StatusMethodNotAllowed {
				t.Fatalf("unexpected HTTP status from private TLS route: %d", resp.StatusCode)
			}
		})
	}
}

func newCallbackFixtureClients(t *testing.T, purpose string) (*x509.Certificate, tls.Certificate, tls.Certificate) {
	t.Helper()
	caPublic, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(5 * time.Minute)}
	root.Raw, err = x509.CreateCertificate(rand.Reader, root, root, caPublic, caKey)
	if err != nil {
		t.Fatal(err)
	}
	identity := func(serial int64) tls.Certificate {
		t.Helper()
		publicKey, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{purpose},
			NotBefore: root.NotBefore, NotAfter: root.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		raw, err := x509.CreateCertificate(rand.Reader, leaf, root, publicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key}
	}
	parsedRoot, err := x509.ParseCertificate(root.Raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsedRoot, identity(2), identity(3)
}

func TestCallbackStationEnrollmentTransportScope(t *testing.T) {
	ca := newStationServiceFixtureTLS(t).ca
	otherCA := newStationServiceFixtureTLS(t).ca
	leaf := &x509.Certificate{Raw: []byte("approved enrollment leaf"),
		DNSNames: []string{callbackStationEnrollmentName}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	transport := &callbackStationEnrollmentTransport{
		db: new(sql.DB), clientCA: ca, leaf: sha256.Sum256(leaf.Raw),
		tenant: "10000000-0000-4000-8000-000000000001", generation: "20000000-0000-4000-8000-000000000002",
	}
	connection := func(client *x509.Certificate, authorities ...*x509.Certificate) *tls.ConnectionState {
		state := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{client}}
		for _, authority := range authorities {
			state.VerifiedChains = append(state.VerifiedChains, []*x509.Certificate{client, authority})
		}
		return state
	}
	otherLeaf := *leaf
	otherLeaf.Raw = []byte("different leaf with the same purpose")
	legacyLeaf := *leaf
	legacyLeaf.DNSNames = []string{voicewire.SwitchName}
	multiplePurposes := *leaf
	multiplePurposes.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}
	validState := connection(leaf, ca)
	if err := transport.verifyConnection(*validState); err != nil {
		t.Fatal(err)
	}
	input := callbackStationEnrollmentRequest{
		Tenant: transport.tenant, Attempt: "30000000-0000-4000-8000-000000000003",
		Request: "40000000-0000-4000-8000-000000000004", Generation: transport.generation,
		Pod: "50000000-0000-4000-8000-000000000005", Core: "60000000-0000-4000-8000-000000000006",
		AdapterBoot: "70000000-0000-4000-8000-000000000007",
	}
	encode := func(request callbackStationEnrollmentRequest) []byte {
		t.Helper()
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	body := encode(input)
	otherTenant := input
	otherTenant.Tenant = "90000000-0000-4000-8000-000000000009"
	otherGeneration := input
	otherGeneration.Generation = "90000000-0000-4000-8000-000000000009"
	noAttempt := input
	noAttempt.Attempt = ""

	for _, test := range []struct {
		name   string
		method string
		path   string
		tls    *tls.ConnectionState
		body   []byte
		status int
	}{
		{"no trusted peer", http.MethodPost, callbackStationEnrollmentPath, nil, body, http.StatusForbidden},
		{"no verified chain", http.MethodPost, callbackStationEnrollmentPath, connection(leaf), body, http.StatusForbidden},
		{"other leaf", http.MethodPost, callbackStationEnrollmentPath, connection(&otherLeaf, ca), body, http.StatusForbidden},
		{"other trust root", http.MethodPost, callbackStationEnrollmentPath, connection(leaf, otherCA), body, http.StatusForbidden},
		{"mixed chains", http.MethodPost, callbackStationEnrollmentPath, connection(leaf, ca, otherCA), body, http.StatusForbidden},
		{"legacy purpose", http.MethodPost, callbackStationEnrollmentPath, connection(&legacyLeaf, ca), body, http.StatusForbidden},
		{"mixed key uses", http.MethodPost, callbackStationEnrollmentPath, connection(&multiplePurposes, ca), body, http.StatusForbidden},
		{"legacy route", http.MethodPost, voicewire.Path, validState, body, http.StatusNotFound},
		{"lookup disabled", http.MethodPost, callbackStationEnrollmentLookupPath, validState, body, http.StatusNotFound},
		{"promotion disabled", http.MethodPost, callbackStationEnrollmentPromotePath, validState, body, http.StatusNotFound},
		{"wrong method", http.MethodGet, callbackStationEnrollmentPath, validState, body, http.StatusMethodNotAllowed},
		{"query parameters", http.MethodPost, callbackStationEnrollmentPath + "?extra=1", validState, body, http.StatusNotFound},
		{"other tenant", http.MethodPost, callbackStationEnrollmentPath, validState, encode(otherTenant), http.StatusNotFound},
		{"other generation", http.MethodPost, callbackStationEnrollmentPath, validState, encode(otherGeneration), http.StatusNotFound},
		{"missing attempt", http.MethodPost, callbackStationEnrollmentPath, validState, encode(noAttempt), http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "https://"+voicewire.ServerName+test.path, bytes.NewReader(test.body))
			request.TLS = test.tls
			request.Header.Set("Content-Type", "application/json")
			reply := httptest.NewRecorder()
			transport.ServeHTTP(reply, request)
			if reply.Code != test.status || reply.Body.Len() != 0 || reply.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status %d body %q headers %v, want %d, empty and no-store",
					reply.Code, reply.Body.String(), reply.Header(), test.status)
			}
		})
	}

	transport.allowPromotion = true
	for _, path := range []string{callbackStationEnrollmentLookupPath, callbackStationEnrollmentPromotePath} {
		request := httptest.NewRequest(http.MethodGet, "https://"+voicewire.ServerName+path, nil)
		request.TLS = validState
		reply := httptest.NewRecorder()
		transport.ServeHTTP(reply, request)
		if reply.Code != http.StatusMethodNotAllowed || reply.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("enabled launcher path %s did not require POST", path)
		}
	}
}

func TestCallbackStationEnrollmentInstalledProfile(t *testing.T) {
	for _, variable := range []string{enrollmentProfileEnv, enrollmentDBEnv, enrollmentCAEnv, enrollmentLeafEnv,
		enrollmentTenantEnv, enrollmentGenerationEnv, enrollmentWrapperEnv, enrollmentPreparationEnv,
		enrollmentPromotionEnv, enrollmentPromotePathsEnv} {
		t.Setenv(variable, "")
	}
	ctx := context.Background()
	if transport, err := configuredCallbackStationEnrollment(ctx, true); transport != nil || err != nil {
		t.Fatal("absent enrollment profile changed startup")
	}
	t.Setenv(enrollmentProfileEnv, "installed-local")
	if transport, err := configuredCallbackStationEnrollment(ctx, true); transport != nil || err == nil {
		t.Fatal("partial enrollment profile was accepted")
	}
	root, approved, _ := newCallbackFixtureClients(t, callbackStationEnrollmentName)
	legacy := newStationServiceFixtureTLS(t).ca
	end := newStationServiceFixtureTLS(t).ca
	terminal := newStationServiceFixtureTLS(t).ca
	leaf, err := x509.ParseCertificate(approved.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	transport := &callbackStationEnrollmentTransport{db: new(sql.DB), clientCA: root,
		leaf: sha256.Sum256(leaf.Raw), role: localEnrollmentRole}
	roots := x509.NewCertPool()
	pemCert := func(ca *x509.Certificate) []byte {
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	}
	if err := transport.addInstalledClientCA(roots, pemCert(root)); err == nil {
		t.Fatal("accepted a legacy root sharing the enrollment key")
	}
	if err := transport.addInstalledClientCA(roots, pemCert(legacy), end, root); err == nil {
		t.Fatal("accepted another private root sharing the enrollment key")
	}
	if err := transport.addInstalledClientCA(roots, pemCert(legacy), end, terminal); err != nil {
		t.Fatal(err)
	}
	app := &application{callbackStationEnrollment: transport}
	for _, authority := range []*x509.Certificate{root, legacy, end, terminal} {
		peer := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf, authority}}}
		if err := app.verifyPrivateVoiceTLS(*peer); (err == nil) != (authority == root) {
			t.Fatal("installed enrollment trusted an unexpected root")
		}
		r := httptest.NewRequest(http.MethodGet, "https://"+voicewire.ServerName+voicewire.Path, nil)
		r.TLS = peer
		reply := httptest.NewRecorder()
		app.privateVoiceHandler(http.NotFoundHandler()).ServeHTTP(reply, r)
		if reply.Code != http.StatusForbidden {
			t.Fatal("enrollment certificate reached a legacy route")
		}
	}
}
