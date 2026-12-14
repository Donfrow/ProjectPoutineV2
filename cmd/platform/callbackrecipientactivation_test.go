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

func TestCallbackRecipientActivationDefaultsOff(t *testing.T) {
	for _, env := range []string{recipientActivationProfileEnv, recipientActivationCAEnv} {
		t.Setenv(env, "")
	}
	for _, lane := range callbackRecipientActivationLanes {
		t.Setenv(recipientActivationActorEnv(lane.actor, "DB"), "")
		t.Setenv(recipientActivationActorEnv(lane.actor, "LEAF_SHA256"), "")
	}
	if receiver, err := configuredCallbackRecipientActivation(t.Context(), nil, nil); receiver != nil || err != nil {
		t.Fatalf("absent profile changed startup: %v", err)
	}
	t.Setenv(recipientActivationActorEnv("CHECKPOINT", "DB"), "partial")
	if receiver, err := configuredCallbackRecipientActivation(t.Context(), nil, nil); receiver != nil || err == nil {
		t.Fatal("accepted a partial recipient activation profile")
	}
}

func TestCallbackRecipientActivationExactDatabasePurpose(t *testing.T) {
	const tail = "@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
	for index, lane := range callbackRecipientActivationLanes {
		dsn := "postgres://" + lane.role + ":" + strings.Repeat("a", 64) + tail
		if configured, err := parseRecipientActivationDSN(dsn, lane.role); err != nil || configured.User != lane.role {
			t.Fatalf("rejected exact %s database purpose: %v", lane.actor, err)
		}
		crossed := callbackRecipientActivationLanes[(index+1)%len(callbackRecipientActivationLanes)]
		for _, candidate := range []struct{ dsn, role string }{
			{dsn, crossed.role},
			{strings.Replace(dsn, "postgres.projectpoutine-v2", "other.projectpoutine-v2", 1), lane.role},
			{dsn + "&application_name=other", lane.role},
		} {
			if config, err := parseRecipientActivationDSN(candidate.dsn, candidate.role); config != nil || err == nil {
				t.Fatalf("accepted invalid %s database purpose", lane.actor)
			}
		}
	}
}

func TestCallbackRecipientActivationPurposeAndScope(t *testing.T) {
	tenant, runtime := "b2a54ce3-ed0c-4936-87e0-f212a19dc179", "a36cd2bf-a7ba-4cb1-b5ac-0aa67109846a"
	other := "7b8535cf-5fe5-42e5-8b12-4eb85c3e976a"
	root := &x509.Certificate{Raw: []byte("recipient root"), RawSubjectPublicKeyInfo: []byte("recipient root key")}
	unrelated := &x509.Certificate{Raw: []byte("legacy root")}
	activation := &callbackRecipientActivation{clientCA: root, scope: callbackPhysicalEndScope{tenant: tenant, runtime: runtime}}
	if err := activation.addClientCA(x509.NewCertPool(), nil, &x509.Certificate{RawSubjectPublicKeyInfo: root.RawSubjectPublicKeyInfo}); err == nil {
		t.Fatal("accepted an overlapping dedicated CA key")
	}
	handler := activation.privateHandler(http.NotFoundHandler())
	digest := strings.Repeat("a", 64)
	now := time.Now().UTC().Truncate(time.Microsecond)
	// Every body has a valid wire format and the wrong tenant or runtime.
	// A scoped denial must happen before the unopened pool can be reached.
	bodies := [...]any{
		voicewire.CallbackStationParkCheckpoint{Tenant: other, Attempt: other, Runtime: runtime, SwitchCore: other,
			AdapterBoot: other, ObservationID: other, Challenge: other, Leg: tenant, Sequence: 1, RawAt: now, CommitAt: now, ObservedAt: now},
		voicewire.CallbackRecipientEligibilityRequest{Tenant: tenant, Attempt: other, Runtime: other,
			Request: other, Recipient: runtime, ParkDigest: digest},
		voicewire.CallbackCustodyAttestation{Tenant: other, Attempt: other, Runtime: runtime, SwitchCore: other,
			AdapterBoot: other, ObservationID: other, Station: tenant, Recipient: runtime, ParkSequence: 1, ParkRawAt: now,
			ParkCommitAt: now, ParkDigest: digest, EligibilityID: other, PlanDigest: digest, Challenge: other, BoundAt: now},
		voicewire.CallbackPhysicalTransferRequest{Tenant: tenant, Attempt: other, Runtime: other, Request: other,
			EligibilityID: other, CustodyDigest: digest, ReadinessNonce: other, ReadinessProof: digest},
	}
	for index, lane := range callbackRecipientActivationLanes {
		t.Run(lane.actor, func(t *testing.T) {
			leaf := &x509.Certificate{Raw: []byte(lane.actor), DNSNames: []string{lane.purpose},
				ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
			activation.pins[index] = sha256.Sum256(leaf.Raw)
			probe := func(method, path string, input any, chains [][]*x509.Certificate, want int) {
				t.Helper()
				body, err := json.Marshal(input)
				if err != nil {
					t.Fatal(err)
				}
				r := httptest.NewRequest(method, "https://"+voicewire.ServerName+path, bytes.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{chains[0][0]}, VerifiedChains: chains}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("got HTTP %d, want %d for %s", w.Code, want, path)
				}
			}
			approved := [][]*x509.Certificate{{leaf, root}}
			probe(http.MethodGet, lane.path, nil, approved, http.StatusMethodNotAllowed)
			probe(http.MethodPost, lane.path, bodies[index], approved, http.StatusForbidden)
			probe(http.MethodGet, lane.path, nil, [][]*x509.Certificate{{leaf, unrelated}}, http.StatusForbidden)
			probe(http.MethodGet, lane.path, nil, [][]*x509.Certificate{{leaf, root}, {leaf, unrelated}}, http.StatusForbidden)
			unpinned := *leaf
			unpinned.Raw = []byte("wrong leaf")
			probe(http.MethodGet, lane.path, nil, [][]*x509.Certificate{{&unpinned, root}}, http.StatusForbidden)
			probe(http.MethodGet, callbackRecipientActivationLanes[(index+1)%len(bodies)].path, nil, approved, http.StatusForbidden)
			probe(http.MethodGet, voicewire.CallbackCustodyTransferPath, nil, approved, http.StatusForbidden)
			probe(http.MethodGet, voicewire.Path, nil, approved, http.StatusForbidden)
		})
	}
}
