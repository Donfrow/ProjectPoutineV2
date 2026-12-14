package voicewire

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCallbackPhysicalWrapPrivateTransport(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	identity := issue(CallbackPhysicalWrapName, x509.ExtKeyUsageClientAuth)
	serverIdentity := issue(ServerName, x509.ExtKeyUsageServerAuth)
	plan := CallbackPhysicalWrapPlan{
		Tenant: "10000000-0000-4000-8000-000000000001", Attempt: "20000000-0000-4000-8000-000000000002",
		Runtime: "30000000-0000-4000-8000-000000000003", GrantID: "40000000-0000-4000-8000-000000000004",
		Digest: strings.Repeat("a", 64), Endpoint: "10.43.0.9:9443", ClientSHA256: enrollmentTestPin(identity),
		ServerSHA256: enrollmentTestPin(serverIdentity), Deadline: time.Now().UTC().Add(20 * time.Second).Truncate(time.Microsecond),
	}
	if _, err := NewCallbackPhysicalWrapClient(identity, roots, plan); err != nil {
		t.Fatal(err)
	}
	var requests, mode atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.EscapedPath() != CallbackPhysicalWrapPath || r.Host != ServerName || r.TLS.Version != tls.VersionTLS13 ||
			!CallbackStationLeafHasPurpose(r.TLS.PeerCertificates[0], CallbackPhysicalWrapName) {
			t.Error("Wrap transport used the wrong purpose or destination")
		}
		var input map[string]string
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input) != 5 ||
			input["tenant"] != plan.Tenant || input["attempt"] != plan.Attempt || input["runtime"] != plan.Runtime ||
			input["grantId"] != plan.GrantID || input["digest"] != plan.Digest {
			t.Error("Wrap request widened the exact committed receipt scope")
		}
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusForbidden)
		case 1:
			connection, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = connection.Close()
		case 2:
			_ = json.NewEncoder(w).Encode(map[string]string{"outcome": "replayed", "extra": "authority"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]string{"outcome": "replayed"})
		}
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{serverIdentity}, MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	server.StartTLS()
	t.Cleanup(server.Close)
	client, err := newCallbackPhysicalWrapClient(identity, roots, plan, server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []int32{0, 1, 2} {
		mode.Store(phase)
		if result, err := ProjectCallbackPhysicalWrap(t.Context(), client, plan); err == nil || result != "" || requests.Load() != phase+1 {
			t.Fatal("missing evidence, lost reply or extra authority was accepted or retried")
		}
	}
	mode.Store(3)
	if result, err := ProjectCallbackPhysicalWrap(t.Context(), client, plan); err != nil || result != "replayed" || requests.Load() != 4 {
		t.Fatalf("exact Wrap replay failed: %q, %v", result, err)
	}
	wrongScope := plan
	wrongScope.Digest = strings.Repeat("b", 64)
	if _, err := ProjectCallbackPhysicalWrap(t.Context(), client, wrongScope); err == nil || requests.Load() != 4 {
		t.Fatal("a changed digest escaped the authenticated plan")
	}
	for _, path := range []string{CallbackPhysicalEndClaimPath, "/internal/voice/v1/callback-recipient/physical-terminal-pair"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+ServerName+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Do(req); err == nil || requests.Load() != 4 {
			t.Fatal("Wrap client reached a different actor's route")
		}
	}
	wrongActor := issue(CallbackPhysicalEndWorkerName, x509.ExtKeyUsageClientAuth)
	wrongScope = plan
	wrongScope.ClientSHA256 = enrollmentTestPin(wrongActor)
	if _, err := NewCallbackPhysicalWrapClient(wrongActor, roots, wrongScope); err == nil {
		t.Fatal("End client identity could obtain Wrap transport")
	}
}
