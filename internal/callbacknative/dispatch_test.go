package callbacknative

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPrivateTarget(t *testing.T) {
	for _, addr := range []string{"10.0.0.1", "172.16.0.10", "172.31.255.1", "192.168.1.2"} {
		if !ValidTarget("sip:01@" + addr + ":5060") {
			t.Fatal(addr)
		}
	}
	for _, addr := range []string{"172.32.0.1", "127.0.0.1", "8.8.8.8", "[::1]", "169.254.169.254", "10.0.0.01", "localhost"} {
		if ValidTarget("sip:123@" + addr + ":5060") {
			t.Fatal(addr)
		}
	}
	for _, s := range []string{"sip:12@10.0.0.1:05060", "sip:12@10.0.0.1:5060;transport=tcp", "sip:12@10.0.0.1:5060\n", "sip:1,2@10.0.0.1:5060", "sip:1234567890123@10.0.0.1:5060"} {
		if ValidTarget(s) {
			t.Fatal(s)
		}
	}
}
func TestDispatchBoundary(t *testing.T) {
	id := func(n string) string { return "00000000-0000-4000-8000-00000000000" + n }
	leaf := &x509.Certificate{Raw: []byte("worker"), DNSNames: []string{ClientName}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	tlsState := &tls.ConnectionState{Version: tls.VersionTLS13, PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	scope := Scope{id("1"), id("2"), "sip:34@10.1.0.3:5060", sha256.Sum256(leaf.Raw)}
	d := Dispatch{scope.Tenant, scope.Station, id("3"), id("4"), 1, id("5"), id("6"), id("7"), time.Now().UTC().Add(10 * time.Second), scope.Target}
	calls := 0
	handler := Handler(scope, func(_ context.Context, got Dispatch) bool { calls++; return got == d && calls == 1 })
	body, _ := json.Marshal(d)
	run := func(input string, state *tls.ConnectionState, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", Path, strings.NewReader(input))
		r.TLS = state
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d want %d", w.Code, want)
		}
	}
	raw := string(body)
	run(raw, nil, 403)
	leaf.Raw = []byte("other")
	run(raw, tlsState, 403)
	leaf.Raw = []byte("worker")
	for _, bad := range []string{strings.Replace(raw, id("1"), id("8"), 1), strings.Replace(raw, id("6"), id("5"), 1), strings.Replace(raw, "sip:34", "sip:35", 1), "{\"epoch\":2," + raw[1:], raw + "{}", strings.Repeat("x", 1537)} {
		run(bad, tlsState, 400)
	}
	run(raw, tlsState, 200)
	run(raw, tlsState, 409)
	if calls != 2 {
		t.Fatal(calls)
	}
}
func TestTargetAllowlist(t *testing.T) {
	a, b := "sip:100@10.0.0.1:5060", "sip:101@10.0.0.1:5060"
	if !TargetAllowed(a+"\n"+b, b) || !TargetAllowed(a+"\n"+b, a) || TargetAllowed(a, b) {
		t.Fatal("route set")
	}
	for _, bad := range []string{a + "\n" + a, a + "\n", a + "\n" + "sip:10@8.8.8.8:5060"} {
		if TargetAllowed(bad, a) {
			t.Fatal("invalid configuration accepted")
		}
	}
}
