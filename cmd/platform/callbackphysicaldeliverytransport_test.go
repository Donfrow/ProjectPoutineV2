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

func TestPhysicalDeliveryReceiverDefaultsOff(t *testing.T) {
	for _, key := range []string{deliveryProfileEnv, deliveryCAEnv, deliveryTenantEnv, deliveryRuntimeEnv} {
		t.Setenv(key, "")
	}
	for _, lane := range callbackPhysicalDeliveryLanes {
		t.Setenv(deliveryActorEnv(lane.actor, "DB"), "")
		t.Setenv(deliveryActorEnv(lane.actor, "LEAF_SHA256"), "")
	}
	if receiver, err := configuredCallbackPhysicalDeliveryTransport(t.Context(), true); receiver != nil || err != nil {
		t.Fatalf("absent profile changed startup: %v", err)
	}
	t.Setenv(deliveryActorEnv("PROJECT", "DB"), "partial")
	if receiver, err := configuredCallbackPhysicalDeliveryTransport(t.Context(), true); receiver != nil || err == nil {
		t.Fatal("accepted a partial delivery profile")
	}
}

func TestPhysicalDeliveryReceiverPurposeAndScope(t *testing.T) {
	tenant, runtime := "b2a54ce3-ed0c-4936-87e0-f212a19dc179", "a36cd2bf-a7ba-4cb1-b5ac-0aa67109846a"
	other := "7b8535cf-5fe5-42e5-8b12-4eb85c3e976a"
	root := &x509.Certificate{Raw: []byte("delivery root"), RawSubjectPublicKeyInfo: []byte("delivery key")}
	receiver := &callbackPhysicalDeliveryTransport{clientCA: root, scope: callbackPhysicalEndScope{tenant: tenant, runtime: runtime}}
	if err := receiver.addClientCA(x509.NewCertPool(), nil, &x509.Certificate{RawSubjectPublicKeyInfo: root.RawSubjectPublicKeyInfo}); err == nil {
		t.Fatal("accepted an overlapping dedicated CA key")
	}
	handler := receiver.privateHandler(http.NotFoundHandler())
	digest := strings.Repeat("a", 64)
	for index, lane := range callbackPhysicalDeliveryLanes {
		t.Run(lane.actor, func(t *testing.T) {
			leaf := &x509.Certificate{Raw: []byte(lane.actor), DNSNames: []string{lane.purpose},
				ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
			receiver.pins[index] = sha256.Sum256(leaf.Raw)
			probe := func(certificate, ca *x509.Certificate, method, path string, input any, want int) {
				t.Helper()
				body, err := json.Marshal(input)
				if err != nil {
					t.Fatal(err)
				}
				r := httptest.NewRequest(method, "https://"+voicewire.ServerName+path, bytes.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{certificate},
					VerifiedChains: [][]*x509.Certificate{{certificate, ca}}}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("got HTTP %d, want %d", w.Code, want)
				}
			}
			probe(leaf, root, http.MethodGet, lane.path, nil, http.StatusMethodNotAllowed)
			probe(leaf, root, http.MethodGet, voicewire.Path, nil, http.StatusForbidden)
			probe(leaf, &x509.Certificate{Raw: []byte("wrong root")}, http.MethodGet, lane.path, nil, http.StatusForbidden)
			unpinned := *leaf
			unpinned.Raw = []byte("wrong leaf")
			probe(&unpinned, root, http.MethodGet, lane.path, nil, http.StatusForbidden)
			switch lane.actor {
			case "BRIDGE":
				request := voicewire.CallbackPhysicalBridgeGrantRequest{Tenant: tenant, Runtime: runtime, Attempt: other, Request: other,
					ProofDigest: digest, AnchorDigest: digest, V4GrantDigest: digest, EnvelopeDigest: digest}
				probe(leaf, root, http.MethodPost, lane.path, request, http.StatusServiceUnavailable)
				request.Tenant = other
				probe(leaf, root, http.MethodPost, lane.path, request, http.StatusForbidden)
			case "PROJECT":
				request := voicewire.CallbackPhysicalPickupRequest{Tenant: tenant, Runtime: runtime, Attempt: other, GrantID: other}
				probe(leaf, root, http.MethodPost, lane.path, request, http.StatusServiceUnavailable)
				request.Runtime = other
				probe(leaf, root, http.MethodPost, lane.path, request, http.StatusForbidden)
			default:
				now := time.Now().UTC().Truncate(time.Microsecond)
				request := voicewire.CallbackPhysicalPickupEvidence{Tenant: tenant, Runtime: runtime, Attempt: other,
					SwitchCore: other, AdapterBoot: other, Station: tenant, Recipient: runtime, GrantID: other, Nonce: other,
					ProofDigest: digest, Kind: "native_bridge", SourceID: other, BridgeSequence: 10, CommitAt: now,
					FirstSequence: 10, LastSequence: 10, FirstRawAt: now, LastRawAt: now, ObservedAt: now.Add(time.Second)}
				if lane.actor != "NATIVE" {
					request.Kind = strings.ToLower(lane.actor) + "_media"
					request.Packets, request.LastSequence, request.LastRawAt = 12, 21, now.Add(200*time.Millisecond)
				}
				probe(leaf, root, http.MethodPost, lane.path, request, http.StatusServiceUnavailable)
				request.Runtime = other
				probe(leaf, root, http.MethodPost, lane.path, request, http.StatusForbidden)
				if lane.actor == "STATION" {
					request.Runtime = runtime
					request.Kind = "recipient_media"
					probe(leaf, root, http.MethodPost, lane.path, request, http.StatusBadRequest)
				}
			}
		})
	}
}

func TestPhysicalDeliveryReceiverTLSHandshake(t *testing.T) {
	serverIdentity := newStationServiceFixtureTLS(t)
	lane := callbackPhysicalDeliveryLanes[0]
	root, approved, unpinned := newCallbackFixtureClients(t, lane.purpose)
	roots := x509.NewCertPool()
	roots.AddCert(serverIdentity.ca)
	receiver := &callbackPhysicalDeliveryTransport{clientCA: root}
	receiver.pins[0] = sha256.Sum256(approved.Certificate[0])
	if err := receiver.addClientCA(roots, nil); err != nil {
		t.Fatal(err)
	}
	app := application{callbackPhysicalDeliveryTransport: receiver}
	server := httptest.NewUnstartedServer(app.privateVoiceHandler(http.NotFoundHandler()))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{serverIdentity.server},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, VerifyConnection: app.verifyPrivateVoiceTLS}
	server.StartTLS()
	defer server.Close()
	for _, tc := range []struct {
		desc string
		cert tls.Certificate
		path string
		want int
	}{
		{"pinned Bridge", approved, lane.path, http.StatusMethodNotAllowed},
		{"wrong pin", unpinned, lane.path, 0},
		{"wrong purpose path", approved, voicewire.CallbackPhysicalPickupEvidencePath, http.StatusForbidden},
		{"legacy certificate", serverIdentity.switcher, lane.path, http.StatusForbidden},
	} {
		t.Run(tc.desc, func(t *testing.T) {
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
