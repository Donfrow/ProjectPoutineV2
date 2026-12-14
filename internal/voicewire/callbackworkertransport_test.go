package voicewire

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConfiguredCallbackWorkerEndpoint(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	leaf := issue(CallbackStationExecutorDNS, x509.ExtKeyUsageClientAuth)
	pin := sha256.Sum256(issue(ServerName, x509.ExtKeyUsageServerAuth).Certificate[0])
	t.Setenv(callbackWorkerIngressEnv, "")
	t.Setenv(callbackWorkerServerPinEnv, "")
	if client, err := ConfiguredCallbackWorkerClient(leaf, roots, CallbackStationExecutorDNS); err != nil ||
		len(client.Transport.(*callbackStationPrivateTransport).paths) != 0 {
		t.Fatal("default worker transport changed")
	}
	for _, address := range []string{"", "127.0.0.1:9443", "169.254.169.254:9443", "1.1.1.1:9443", "10.43.0.17:09443", "10.43.0.17:443", ServerName + ":9443"} {
		if _, err := newCallbackWorkerClient(leaf, roots, CallbackStationExecutorDNS, address, hex.EncodeToString(pin[:])); err == nil {
			t.Fatalf("accepted unexpected endpoint %q", address)
		}
	}
	t.Setenv(callbackWorkerIngressEnv, "10.43.0.17:9443")
	if _, err := ConfiguredCallbackWorkerClient(leaf, roots, CallbackStationExecutorDNS); err == nil {
		t.Fatal("accepted missing leaf pin")
	}
	t.Setenv(callbackWorkerServerPinEnv, hex.EncodeToString(pin[:]))
	if _, err := ConfiguredCallbackWorkerClient(leaf, roots, CallbackStationWitnessDNS); err == nil {
		t.Fatal("accepted a correct issuer and wrong client purpose")
	}
	client, err := ConfiguredCallbackWorkerClient(leaf, roots, CallbackStationExecutorDNS)
	if err != nil || len(client.Transport.(*callbackStationPrivateTransport).paths) != 1 {
		t.Fatalf("exact endpoint was refused: %v", err)
	}
}

func TestConfiguredNativePickupWorkerPurpose(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	leaf := issue(CallbackPhysicalPickupNativeName, x509.ExtKeyUsageClientAuth)
	pin := sha256.Sum256(issue(ServerName, x509.ExtKeyUsageServerAuth).Certificate[0])
	t.Setenv(callbackWorkerIngressEnv, "10.43.0.17:9443")
	t.Setenv(callbackWorkerServerPinEnv, hex.EncodeToString(pin[:]))
	client, err := ConfiguredCallbackWorkerClient(leaf, roots, CallbackPhysicalPickupNativeName)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	paths := client.Transport.(*callbackStationPrivateTransport).paths
	if len(paths) != 1 || paths[0] != CallbackPhysicalPickupEvidencePath {
		t.Fatalf("unexpected native pickup paths: %v", paths)
	}
	wrongLeaf := issue(CallbackPhysicalPickupStationName, x509.ExtKeyUsageClientAuth)
	if _, err := ConfiguredCallbackWorkerClient(wrongLeaf, roots, CallbackPhysicalPickupNativeName); err == nil {
		t.Fatal("accepted a different pickup purpose even though it shares the evidence route")
	}
}

func TestPinnedCallbackWorkerTLSAndPath(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	clientLeaf := issue(CallbackStationExecutorDNS, x509.ExtKeyUsageClientAuth)
	serverLeaf := issue(ServerName, x509.ExtKeyUsageServerAuth)
	serverPin := sha256.Sum256(serverLeaf.Certificate[0])
	var requests atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != ServerName || r.Host != ServerName || r.Method != http.MethodPost || r.URL.Path != CallbackStationClaimV2Path ||
			!CallbackStationLeafHasPurpose(r.TLS.PeerCertificates[0], CallbackStationExecutorDNS) {
			t.Error("an unexpected identity, method, or route reached the worker receiver")
		}
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.Header().Set("Location", "https://"+ServerName+CallbackStationClaimV2Path)
			w.WriteHeader(http.StatusTemporaryRedirect)
		}
	})
	start := func(identity tls.Certificate) *httptest.Server {
		server := httptest.NewUnstartedServer(handler)
		server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{identity},
			ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
		server.StartTLS()
		t.Cleanup(server.Close)
		return server
	}
	send := func(client *http.Client, method, target string, replayable bool) (int, error) {
		r, err := http.NewRequestWithContext(t.Context(), method, target, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		if !replayable {
			r.GetBody = nil
		}
		reply, err := client.Do(r)
		if err != nil {
			return 0, err
		}
		defer reply.Body.Close()
		_, _ = io.Copy(io.Discard, reply.Body)
		return reply.StatusCode, nil
	}
	exact := start(serverLeaf)
	client, err := newPinnedCallbackWorkerClient(clientLeaf, roots, CallbackStationExecutorDNS, exact.Listener.Addr().String(), serverPin)
	if err != nil {
		t.Fatal(err)
	}
	target := "https://" + ServerName + CallbackStationClaimV2Path
	for _, endpoint := range []string{"https://" + ServerName + CallbackStationPairPath, target + "?retry=1", strings.Replace(target, ServerName, "localhost", 1),
		strings.Replace(target, "/claim", "/%63laim", 1), strings.Replace(target, "/v2/", "/v1/", 1)} {
		if _, err := send(client, http.MethodPost, endpoint, false); err == nil {
			t.Fatalf("unexpected route reached transport: %s", endpoint)
		}
	}
	if _, err := send(client, http.MethodPost, target, true); err == nil {
		t.Fatal("transport accepted a replayable body")
	}
	if _, err := send(client, http.MethodGet, target, false); err == nil || requests.Load() != 0 {
		t.Fatal("request filter did not deny before reaching the server")
	}
	if status, err := send(client, http.MethodPost, target, false); err != nil || status != 204 {
		t.Fatalf("exact private TLS request failed: HTTP %d, %v", status, err)
	}
	if status, err := send(client, http.MethodPost, target, false); err != nil || status != 307 || requests.Load() != 2 {
		t.Fatalf("redirect was followed or altered: HTTP %d, %v", status, err)
	}
	for _, impostor := range []tls.Certificate{
		issue(ServerName, x509.ExtKeyUsageServerAuth),
		issue("not-voice.projectpoutine-v2.internal", x509.ExtKeyUsageServerAuth),
	} {
		wrong := start(impostor)
		badClient, err := newPinnedCallbackWorkerClient(clientLeaf, roots, CallbackStationExecutorDNS, wrong.Listener.Addr().String(), serverPin)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := send(badClient, http.MethodPost, target, false); err == nil || requests.Load() != 2 {
			t.Fatal("wrong TLS server received a request")
		}
	}
}
