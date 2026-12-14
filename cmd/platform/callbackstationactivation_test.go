package main

import (
	"bytes"
	"context"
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

func TestInstalledStationActivationPrivateRoutes(t *testing.T) {
	const tenant = "10000000-0000-0000-0000-000000000001"
	const runtime = "10000000-0000-0000-0000-000000000002"
	const attempt = "10000000-0000-0000-0000-000000000003"
	const request = "10000000-0000-0000-0000-000000000004"
	const other = "10000000-0000-0000-0000-000000000005"
	executor := activationTestStationIdentity(callbackStationServiceExecutorName, "executor")
	witness := activationTestStationIdentity(callbackStationServiceWitnessName, "witness")
	replacement := activationTestStationIdentity(callbackStationServiceExecutorName, "unregistered executor")
	legacy := activationTestStationIdentity(voicewire.SwitchName, "ordinary observer")
	activation := &callbackStationActivation{tenant: tenant, runtime: runtime,
		claimLeaf: sha256.Sum256(executor.PeerCertificates[0].Raw), witnessLeaf: sha256.Sum256(witness.PeerCertificates[0].Raw)}
	service := &callbackStationService{activation: activation, browserLink: &callbackBrowserLinkService{}}
	handler := service.privateHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	claim := callbackStationServiceClaim{Tenant: tenant, Runtime: runtime, Attempt: attempt, Request: request}
	wrongClaim := claim
	wrongClaim.Runtime = other
	instant := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	wrongPair := callbackStationServicePair{Tenant: other, Runtime: runtime, Attempt: attempt, SwitchCore: request,
		AdapterBoot: request, ObservationID: request, Leg: request, CommitAt: instant,
		Park:     callbackStationServicePairFact{Sequence: 1, RawAt: instant},
		Terminal: callbackStationServicePairFact{Sequence: 2, RawAt: instant.Add(time.Second)}}
	for _, item := range []struct {
		name, path string
		client     *tls.ConnectionState
		body       any
		want       int
	}{
		{"v1 claim unavailable", callbackStationServiceClaimPath, executor, claim, http.StatusNotFound},
		{"v1 evidence unavailable", callbackStationServiceEvidencePath, witness, nil, http.StatusNotFound},
		{"before-ready claim cannot fall back", callbackStationServiceClaimV2Path, executor, claim, http.StatusForbidden},
		{"wrong runtime stops before database", callbackStationServiceClaimV2Path, executor, wrongClaim, http.StatusForbidden},
		{"wrong tenant pair stops before database", callbackStationServicePairPath, witness, wrongPair, http.StatusForbidden},
		{"wrong claim leaf", callbackStationServiceClaimV2Path, replacement, claim, http.StatusForbidden},
		{"witness cannot claim", callbackStationServiceClaimV2Path, witness, claim, http.StatusForbidden},
		{"executor cannot report", callbackStationServicePairPath, executor, wrongPair, http.StatusForbidden},
		{"Station cannot reach unrelated private handler", voicewire.Path, executor, nil, http.StatusForbidden},
		{"ordinary request retains its private handler", voicewire.Path, legacy, nil, http.StatusNoContent},
	} {
		t.Run(item.name, func(t *testing.T) {
			body, err := json.Marshal(item.body)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+item.path, bytes.NewReader(body))
			req.TLS = item.client
			req.Header.Set("Content-Type", "application/json")
			writer := httptest.NewRecorder()
			handler.ServeHTTP(writer, req)
			if writer.Code != item.want {
				t.Fatalf("HTTP %d, expected %d", writer.Code, item.want)
			}
			if item.want != http.StatusNoContent && writer.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("private Station result is cacheable")
			}
		})
	}

	for _, item := range []struct {
		client           *tls.ConnectionState
		allowed, belongs bool
	}{
		{executor, true, true}, {witness, true, true}, {replacement, false, true}, {legacy, false, false},
	} {
		allowed, belongs := activation.verifyStationTLS(*item.client)
		if allowed != item.allowed || belongs != item.belongs {
			t.Fatalf("unexpected Station TLS classification for %s", item.client.PeerCertificates[0].DNSNames[0])
		}
	}
}

func TestInstalledStationActivationRequiresScopedConfiguration(t *testing.T) {
	for _, name := range []string{stationActivationProfileEnv, stationActivationClaimDBEnv, stationActivationWitnessDBEnv,
		stationActivationClaimLeafEnv, stationActivationWitnessLeafEnv} {
		t.Setenv(name, "")
	}
	if service, err := configuredCallbackStationActivation(context.Background(), nil); service != nil || err != nil {
		t.Fatal("empty profile enabled Station activation")
	}
	t.Setenv(stationActivationProfileEnv, "installed-local")
	if service, err := configuredCallbackStationActivation(context.Background(), nil); service != nil || err == nil {
		t.Fatal("partial profile enabled Station activation")
	}
	dsn := "postgres://" + callbackStationServiceExecutor + ":" + strings.Repeat("1", 64) +
		"@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
	if _, err := parseStationActivationDSN(dsn, callbackStationServiceExecutor); err != nil {
		t.Fatal(err)
	}
	if _, err := parseStationActivationDSN(dsn, callbackStationServiceWitness); err == nil {
		t.Fatal("executor DSN accepted as a witness")
	}
	if _, err := parseStationActivationDSN(strings.Replace(dsn, "/poutine_v2?", "/postgres?", 1), callbackStationServiceExecutor); err == nil {
		t.Fatal("an unrelated database was accepted")
	}
}

func activationTestStationIdentity(purpose, raw string) *tls.ConnectionState {
	leaf := &x509.Certificate{DNSNames: []string{purpose}, Raw: []byte(raw), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
}
