package voicewire

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrivatePhysicalEndEndpointAndPurpose(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	end := issue(CallbackPhysicalEndWorkerName, x509.ExtKeyUsageClientAuth)
	for _, address := range []string{"10.43.0.17:9443", "172.16.0.4:9443", "192.168.1.4:9443"} {
		if _, err := NewCallbackPhysicalEndPrivateClient(end, roots, address); err != nil {
			t.Fatalf("private cluster destination %q rejected: %v", address, err)
		}
	}
	for _, address := range []string{
		"", "127.0.0.1:9443", "0.0.0.0:9443", "169.254.169.254:9443", "8.8.8.8:9443",
		"10.43.0.17", "10.43.0.17:443", "10.43.0.17:09443", "[::ffff:10.43.0.17]:9443",
		ServerName + ":9443", "https://10.43.0.17:9443", "10.43.0.17:9443 ",
	} {
		if _, err := NewCallbackPhysicalEndPrivateClient(end, roots, address); err == nil {
			t.Fatalf("accepted unintended route %q", address)
		}
	}
	for _, identity := range []tls.Certificate{
		issue(CallbackStationWitnessDNS, x509.ExtKeyUsageClientAuth),
		issue(CallbackPhysicalEndWorkerName, x509.ExtKeyUsageServerAuth),
	} {
		if _, err := NewCallbackPhysicalEndPrivateClient(identity, roots, "10.43.0.17:9443"); err == nil {
			t.Fatal("non-End identity obtained a remote End client")
		}
	}
}

func TestPrivatePhysicalEndTransportPinsTLSAndRequest(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	identity := issue(CallbackPhysicalEndWorkerName, x509.ExtKeyUsageClientAuth)
	lookup := CallbackPhysicalEndDispatchRequest{
		Tenant: "10000000-0000-4000-8000-000000000001", Runtime: "20000000-0000-4000-8000-000000000002",
	}
	var requests atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.TLS.Version != tls.VersionTLS13 || r.TLS.ServerName != ServerName || r.Host != ServerName ||
			!CallbackStationLeafHasPurpose(r.TLS.PeerCertificates[0], CallbackPhysicalEndWorkerName) {
			t.Error("remote End TLS or HTTP identity changed")
		}
		switch r.URL.Path {
		case CallbackPhysicalEndDispatchPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(CallbackPhysicalEndDispatchResponse{})
		case CallbackPhysicalEndClaimPath:
			w.Header().Set("Location", "https://"+ServerName+CallbackPhysicalConnectedEndClaimPath)
			w.WriteHeader(http.StatusTemporaryRedirect)
		case CallbackPhysicalConnectedEndClaimPath:
			connection, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = connection.Close()
		default:
			t.Error("remote End reached an unrelated role's route")
		}
	})
	start := func(name string) *httptest.Server {
		server := httptest.NewUnstartedServer(handler)
		server.TLS = &tls.Config{
			Certificates: []tls.Certificate{issue(name, x509.ExtKeyUsageServerAuth)},
			MinVersion:   tls.VersionTLS13,
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    roots,
		}
		server.StartTLS()
		t.Cleanup(server.Close)
		return server
	}
	// Use the same private transport with a local numeric listener so this
	// test needs no service network. The public constructor's IP policy is
	// checked separately above.
	server := start(ServerName)
	client, err := newCallbackStationPrivateClient(identity, roots, server.Listener.Addr().String(), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RequestCallbackPhysicalEndDispatch(t.Context(), client, lookup); err != nil {
		t.Fatalf("authorized lookup on pinned TLS listener failed: %v", err)
	}
	claim := CallbackPhysicalEndClaimRequest{
		Tenant: lookup.Tenant, Runtime: lookup.Runtime, Attempt: "30000000-0000-4000-8000-000000000003",
		Request: "40000000-0000-4000-8000-000000000004",
	}
	if _, err := RequestCallbackPhysicalEndClaim(t.Context(), client, claim); err == nil || requests.Load() != 2 {
		t.Fatalf("a redirected claim was accepted or followed, %d HTTP requests", requests.Load())
	}
	if _, err := RequestCallbackPhysicalConnectedEndClaim(t.Context(), client, claim); err == nil || requests.Load() != 3 {
		t.Fatalf("a lost claim reply was accepted or retried, %d HTTP requests", requests.Load())
	}
	for _, target := range []string{CallbackStationPairPath, CallbackPhysicalEndDispatchPath + "?other=1"} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+ServerName+target,
			io.NopCloser(strings.NewReader("{}")))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Do(request); err == nil || requests.Load() != 3 {
			t.Fatalf("remote client sent an unauthorized path %q, %d HTTP requests", target, requests.Load())
		}
	}

	wildcard := start("*" + ServerName[strings.IndexByte(ServerName, '.'):])
	client, err = newCallbackStationPrivateClient(identity, roots, wildcard.Listener.Addr().String(), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RequestCallbackPhysicalEndDispatch(t.Context(), client, lookup); err == nil || requests.Load() != 3 {
		t.Fatal("remote End accepted a trusted wildcard instead of the exact server SAN")
	}
}

func physicalEndTestCertificates(t *testing.T) (*x509.CertPool, func(string, x509.ExtKeyUsage) tls.Certificate) {
	t.Helper()
	rootPublic, rootKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	root := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, root, root, rootPublic, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	root, err = x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	serial := int64(1)
	return roots, func(name string, usage x509.ExtKeyUsage) tls.Certificate {
		t.Helper()
		public, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		serial++
		leaf := &x509.Certificate{
			SerialNumber: big.NewInt(serial), DNSNames: []string{name}, NotBefore: root.NotBefore, NotAfter: root.NotAfter,
			ExtKeyUsage: []x509.ExtKeyUsage{usage}, KeyUsage: x509.KeyUsageDigitalSignature,
		}
		der, err := x509.CreateCertificate(rand.Reader, leaf, root, public, rootKey)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
}
