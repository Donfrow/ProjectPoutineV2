package voicewire

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Exercise both pins across a same-authority replacement. No station keys
// leave the process and the test endpoint cannot issue native commands.
func TestCallbackStationEnrollmentRotation(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	old := issue(CallbackStationEnrollmentName, x509.ExtKeyUsageClientAuth)
	next := issue(CallbackStationEnrollmentName, x509.ExtKeyUsageClientAuth)
	server := issue(ServerName, x509.ExtKeyUsageServerAuth)
	replacement := issue(ServerName, x509.ExtKeyUsageServerAuth)
	current := enrollmentTestPlan(next, replacement)
	var calls atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if callbackPrivateCertificateSHA256(r.TLS.PeerCertificates[0]) != current.ClientSHA256 {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case CallbackStationEnrollmentLookupPath:
			_ = json.NewEncoder(w).Encode(map[string]string{"attempt": current.Attempt})
		case CallbackStationEnrollmentPath, CallbackStationEnrollmentPromotePath:
			_ = json.NewEncoder(w).Encode(map[string]string{"outcome": "replayed"})
		default:
			t.Error("unexpected enrollment phase")
			w.WriteHeader(404)
		}
	}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{replacement}, MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	s.StartTLS()
	defer s.Close()
	address := s.Listener.Addr().String()
	if _, err := newCallbackStationEnrollmentClient(old, roots, current, address); err == nil {
		t.Fatal("accepted retired client against new plan")
	}
	stale := enrollmentTestPlan(next, server)
	client, err := newCallbackStationEnrollmentClient(next, roots, stale, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnrollCallbackStation(t.Context(), client, stale); err == nil || calls.Load() != 0 {
		t.Fatal("server rotation failed to fence stale pin")
	}
	client, err = newCallbackStationEnrollmentClient(next, roots, current, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnrollCallbackStation(t.Context(), client, stale); err == nil || calls.Load() != 0 {
		t.Fatal("stale plan advanced")
	}
	if result, err := EnrollCallbackStation(t.Context(), client, current); err != nil || result != "replayed" || calls.Load() != 3 {
		t.Fatalf("fresh identity failed: %q %v", result, err)
	}
}
