package voicewire

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCallbackStationEnrollmentPlan(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	identity := issue(CallbackStationEnrollmentName, x509.ExtKeyUsageClientAuth)
	server := issue(ServerName, x509.ExtKeyUsageServerAuth)
	plan := enrollmentTestPlan(identity, server)
	if _, err := NewCallbackStationEnrollmentClient(identity, roots, plan); err != nil {
		t.Fatal(err)
	}
	for _, broken := range []func(*CallbackStationEnrollmentPlan){
		func(p *CallbackStationEnrollmentPlan) { p.Endpoint = "127.0.0.1:9443" },
		func(p *CallbackStationEnrollmentPlan) { p.Endpoint = "voice.example:9443" },
		func(p *CallbackStationEnrollmentPlan) { p.Endpoint = "10.43.0.11:443" },
		func(p *CallbackStationEnrollmentPlan) { p.ReserveRequest = p.Request },
		func(p *CallbackStationEnrollmentPlan) { p.Core = "00000000-0000-0000-0000-000000000000" },
		func(p *CallbackStationEnrollmentPlan) { p.Deadline = p.Deadline.Add(time.Minute) },
		func(p *CallbackStationEnrollmentPlan) { p.Deadline = p.Deadline.Add(-time.Minute) },
		func(p *CallbackStationEnrollmentPlan) { p.ServerSHA256 = strings.Repeat("a", 100) },
		func(p *CallbackStationEnrollmentPlan) { p.ClientSHA256 = strings.Repeat("a", 64) },
	} {
		invalid := plan
		broken(&invalid)
		if _, err := NewCallbackStationEnrollmentClient(identity, roots, invalid); err == nil {
			t.Fatal("invalid enrollment plan obtained a client")
		}
	}
	wrong := issue(CallbackStationWitnessDNS, x509.ExtKeyUsageClientAuth)
	plan.ClientSHA256 = enrollmentTestPin(wrong)
	if _, err := NewCallbackStationEnrollmentClient(wrong, roots, plan); err == nil {
		t.Fatal("wrong client purpose obtained an enrollment client")
	}
}

func TestCallbackStationEnrollmentTLSReplayAndPhaseFencing(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	identity := issue(CallbackStationEnrollmentName, x509.ExtKeyUsageClientAuth)
	serverIdentity := issue(ServerName, x509.ExtKeyUsageServerAuth)
	plan := enrollmentTestPlan(identity, serverIdentity)
	var mode, lookup, prepare, promote atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.Version != tls.VersionTLS13 || r.TLS.ServerName != ServerName || r.Host != ServerName ||
			!CallbackStationLeafHasPurpose(r.TLS.PeerCertificates[0], CallbackStationEnrollmentName) {
			t.Error("wrong TLS route or client purpose")
		}
		var received map[string]string
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil || received["tenant"] != plan.Tenant ||
			received["generation"] != plan.Generation || received["pod"] != plan.Pod ||
			received["core"] != plan.Core || received["adapterBoot"] != plan.AdapterBoot {
			t.Error("immutable enrollment scope changed")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case CallbackStationEnrollmentLookupPath:
			lookup.Add(1)
			attempt := plan.Attempt
			if mode.Load() == 1 {
				attempt = plan.Core
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"attempt": attempt})
		case CallbackStationEnrollmentPath:
			prepare.Add(1)
			if received["attempt"] != plan.Attempt || received["request"] != plan.Request {
				t.Error("prepare changed the attempt or request")
			}
			if mode.Load() == 2 {
				w.Header().Set("Location", "https://"+ServerName+CallbackStationEnrollmentPromotePath)
				w.WriteHeader(http.StatusTemporaryRedirect)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"outcome": "replayed"})
		case CallbackStationEnrollmentPromotePath:
			promote.Add(1)
			if received["attempt"] != plan.Attempt || received["request"] != plan.Request {
				t.Error("promotion changed the attempt or request")
			}
			if mode.Load() == 3 {
				connection, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = connection.Close()
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"outcome": "replayed"})
		default:
			t.Error("enrollment used an unrelated private route")
		}
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{serverIdentity}, MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	server.StartTLS()
	t.Cleanup(server.Close)
	address := server.Listener.Addr().String()
	client, err := newCallbackStationEnrollmentClient(identity, roots, plan, address)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []struct{ mode, wantLookup, wantPrepare, wantPromote int32 }{{1, 1, 0, 0}, {2, 2, 1, 0}, {3, 3, 2, 1}} {
		mode.Store(phase.mode)
		if result, err := EnrollCallbackStation(t.Context(), client, plan); err == nil || result != "" {
			t.Fatal("failed phase was accepted")
		}
		if lookup.Load() != phase.wantLookup || prepare.Load() != phase.wantPrepare || promote.Load() != phase.wantPromote {
			t.Fatal("failed phase was auto-retried or advanced")
		}
	}
	mode.Store(0)
	if outcome, err := EnrollCallbackStation(t.Context(), client, plan); err != nil || outcome != "replayed" || promote.Load() != 2 {
		t.Fatalf("expected outcome-only replay after lost response, got %q and %v", outcome, err)
	}
	for _, path := range []string{CallbackStationPairPath, CallbackStationEnrollmentPath + "?retry=1"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+ServerName+path,
			io.NopCloser(strings.NewReader("{}")))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Do(req); err == nil {
			t.Fatal("enrollment transport allowed an unrelated private request")
		}
	}
	wrong := plan
	wrong.ServerSHA256 = strings.Repeat("a", 64)
	client, err = newCallbackStationEnrollmentClient(identity, roots, wrong, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnrollCallbackStation(t.Context(), client, wrong); err == nil || lookup.Load() != 4 {
		t.Fatal("wrong server pin reached the receiver")
	}
}

func enrollmentTestPlan(identity, server tls.Certificate) CallbackStationEnrollmentPlan {
	return CallbackStationEnrollmentPlan{
		Tenant: "10000000-0000-4000-8000-000000000001", Attempt: "20000000-0000-4000-8000-000000000002",
		Request: "30000000-0000-4000-8000-000000000003", ReserveRequest: "40000000-0000-4000-8000-000000000004",
		Generation: "50000000-0000-4000-8000-000000000005", Pod: "60000000-0000-4000-8000-000000000006",
		Core: "70000000-0000-4000-8000-000000000007", AdapterBoot: "80000000-0000-4000-8000-000000000008",
		Endpoint: "10.43.0.11:9443", ClientSHA256: enrollmentTestPin(identity), ServerSHA256: enrollmentTestPin(server),
		Deadline: time.Now().UTC().Add(20 * time.Second).Truncate(time.Microsecond),
	}
}

func enrollmentTestPin(identity tls.Certificate) string {
	sum := sha256.Sum256(identity.Certificate[0])
	return hex.EncodeToString(sum[:])
}
