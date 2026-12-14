package voicewire

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func physicalPickupProjectTestPlan(now time.Time) CallbackPhysicalPickupProjectPlan {
	return CallbackPhysicalPickupProjectPlan{
		Anchor: CallbackPhysicalPickupAnchor{
			Tenant: "10000000-0000-4000-8000-000000000001", Attempt: "10000000-0000-4000-8000-000000000002",
			Runtime: "10000000-0000-4000-8000-000000000003", SwitchCore: "10000000-0000-4000-8000-000000000004",
			AdapterBoot: "10000000-0000-4000-8000-000000000005", Station: "10000000-0000-4000-8000-000000000006",
			Recipient: "10000000-0000-4000-8000-000000000007", GrantID: "10000000-0000-4000-8000-000000000008",
			Nonce: "10000000-0000-4000-8000-000000000009", ProofDigest: strings.Repeat("1", 64),
			BridgeSequence: 4, CommitAt: now,
		},
		OriginalDeadline: now.Add(20 * time.Second), Endpoint: "10.43.0.9:9443",
		ClientSHA256: strings.Repeat("2", 64), ServerSHA256: strings.Repeat("3", 64),
	}
}

func TestCallbackPhysicalPickupProjectPlanCutoffs(t *testing.T) {
	commit := time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC)
	plan := physicalPickupProjectTestPlan(commit)
	if !plan.Valid(commit.Add(2*time.Second-time.Nanosecond)) || plan.Valid(commit.Add(2*time.Second)) ||
		plan.Valid(commit.Add(-time.Nanosecond)) {
		t.Fatal("projection escaped the exact native bridge evidence window")
	}
	plan.OriginalDeadline = commit.Add(time.Second)
	if !plan.Valid(commit.Add(time.Second-time.Nanosecond)) || plan.Valid(commit.Add(time.Second)) {
		t.Fatal("projection escaped the earlier original attempt cutoff")
	}
	for _, mutate := range []func(*CallbackPhysicalPickupProjectPlan){
		func(p *CallbackPhysicalPickupProjectPlan) { p.Anchor.ProofDigest = strings.Repeat("0", 64) },
		func(p *CallbackPhysicalPickupProjectPlan) { p.Anchor.Station = p.Anchor.Recipient },
		func(p *CallbackPhysicalPickupProjectPlan) { p.Anchor.BridgeSequence = 0 },
		func(p *CallbackPhysicalPickupProjectPlan) { p.Endpoint = "127.0.0.1:9443" },
		func(p *CallbackPhysicalPickupProjectPlan) { p.Endpoint = "10.43.0.9:443" },
		func(p *CallbackPhysicalPickupProjectPlan) { p.ClientSHA256 = p.ServerSHA256 },
		func(p *CallbackPhysicalPickupProjectPlan) { p.ServerSHA256 = strings.Repeat("0", 64) },
	} {
		wrong := plan
		mutate(&wrong)
		if wrong.Valid(commit) {
			t.Fatal("invalid native scope or private identity was accepted")
		}
	}
}

func TestCallbackPhysicalPickupProjectPinnedTransport(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	identity := issue(CallbackPhysicalPickupProjectName, x509.ExtKeyUsageClientAuth)
	serverIdentity := issue(ServerName, x509.ExtKeyUsageServerAuth)
	plan := physicalPickupProjectTestPlan(time.Now().UTC().Truncate(time.Microsecond))
	plan.ClientSHA256 = enrollmentTestPin(identity)
	plan.ServerSHA256 = enrollmentTestPin(serverIdentity)
	var requests, mode atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.EscapedPath() != CallbackPhysicalPickupProjectPath || r.Host != ServerName ||
			r.TLS.Version != tls.VersionTLS13 || !CallbackStationLeafHasPurpose(r.TLS.PeerCertificates[0], CallbackPhysicalPickupProjectName) {
			t.Error("pickup projection escaped its private route or actor purpose")
		}
		payload, err := io.ReadAll(r.Body)
		anchor := plan.Anchor
		expected, _ := json.Marshal(CallbackPhysicalPickupRequest{Tenant: anchor.Tenant, Attempt: anchor.Attempt, Runtime: anchor.Runtime, GrantID: anchor.GrantID})
		if err != nil || string(payload) != string(expected) {
			t.Error("wire projection did not select the exact original bridge grant")
		}
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			_, _ = io.WriteString(w, "{\"outcome\":\"stored\"}\n")
		case 1:
			_, _ = io.WriteString(w, "{\"outcome\":\"replayed\"}\n")
		case 2:
			_, _ = io.WriteString(w, "{\"outcome\":\"replayed\",\"extra\":\"authority\"}\n")
		case 3:
			_, _ = io.WriteString(w, "{\"outcome\":\"conflict\"}\n")
		case 4:
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
		case 5:
			<-r.Context().Done()
		}
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{serverIdentity}, MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	server.StartTLS()
	t.Cleanup(server.Close)
	address := server.Listener.Addr().String()
	if _, err := NewCallbackPhysicalPickupProjectClient(identity, roots, plan); err != nil {
		t.Fatal(err)
	}
	projector, err := newCallbackPhysicalPickupProjectClient(identity, roots, plan, address)
	if err != nil {
		t.Fatal(err)
	}
	for phase, expected := range []string{"stored", "replayed", "", "", ""} {
		mode.Store(int32(phase))
		got, err := projector.Project(t.Context())
		if got != expected || (err == nil) != (expected != "") || requests.Load() != int32(phase+1) {
			t.Fatalf("phase %d issued another request or accepted an unconfirmed outcome: %q, %v", phase, got, err)
		}
	}
	wrong := plan
	wrong.ClientSHA256 = strings.Repeat("4", 64)
	if _, err := newCallbackPhysicalPickupProjectClient(identity, roots, wrong, address); err == nil {
		t.Fatal("unpinned projector leaf was accepted")
	}
	wrongActor := issue(CallbackPhysicalPickupNativeName, x509.ExtKeyUsageClientAuth)
	wrong.ClientSHA256 = enrollmentTestPin(wrongActor)
	if _, err := newCallbackPhysicalPickupProjectClient(wrongActor, roots, wrong, address); err == nil {
		t.Fatal("native evidence purpose was accepted for projection")
	}
	wrong = plan
	wrong.ServerSHA256 = strings.Repeat("4", 64)
	untrusted, err := newCallbackPhysicalPickupProjectClient(identity, roots, wrong, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := untrusted.Project(t.Context()); err == nil || requests.Load() != 5 {
		t.Fatal("unpinned server received a projection")
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		"https://"+ServerName+CallbackPhysicalPickupEvidencePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projector.client.Do(request); err == nil || requests.Load() != 5 {
		t.Fatal("projector transport allowed a witness route")
	}
	mode.Store(5)
	short := plan
	short.OriginalDeadline = time.Now().UTC().Truncate(time.Microsecond).Add(200 * time.Millisecond)
	shortProjector, err := newCallbackPhysicalPickupProjectClient(identity, roots, short, address)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := shortProjector.Project(t.Context()); err == nil || value != "" || requests.Load() != 6 {
		t.Fatalf("projector accepted a late or retried request: %q, %v", value, err)
	}
}
