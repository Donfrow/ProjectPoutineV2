//go:build callbackendtransportqa

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const endTransportFixtureDir = "/tmp/end-transport/certs"

func TestCallbackPhysicalEndTransportAcrossPods(t *testing.T) {
	switch os.Getenv("V2_CALLBACK_END_TRANSPORT_QA") {
	case "prepare":
		prepareEndTransportFixture(t)
	case "server":
		serveEndTransportFixture(t)
	case "authorized":
		verifyEndTransportClient(t)
	case "denied":
		verifyEndTransportNetworkDenial(t)
	default:
		t.Skip("requires the disposable callback End transport runner")
	}
}

func prepareEndTransportFixture(t *testing.T) {
	legacy, legacyKey := endTransportCertificate(t, "fixture legacy", nil, nil, nil)
	end, endKey := endTransportCertificate(t, "fixture End", nil, nil, nil)
	for _, scope := range []string{"server", "client"} {
		if err := os.MkdirAll(filepath.Join(endTransportFixtureDir, scope), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, scope := range []string{"server", "client"} {
		writeEndTransportPEM(t, scope, "legacy-ca.pem", "CERTIFICATE", legacy.Raw)
		writeEndTransportPEM(t, scope, "end-ca.pem", "CERTIFICATE", end.Raw)
	}
	server, serverKey := endTransportCertificate(t, voicewire.ServerName, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, legacy, legacyKey)
	writeEndTransportIdentity(t, "server", "voice", server, serverKey)
	worker, workerKey := endTransportCertificate(t, voicewire.CallbackPhysicalEndWorkerName, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, end, endKey)
	writeEndTransportIdentity(t, "client", "worker", worker, workerKey)
	for _, sample := range []struct {
		name, purpose string
		ca            *x509.Certificate
		key           ed25519.PrivateKey
	}{
		{"switch", voicewire.SwitchName, legacy, legacyKey},
		{"old-ca-worker", voicewire.CallbackPhysicalEndWorkerName, legacy, legacyKey},
		{"end-ca-switch", voicewire.SwitchName, end, endKey},
	} {
		cert, key := endTransportCertificate(t, sample.purpose, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, sample.ca, sample.key)
		writeEndTransportIdentity(t, "client", sample.name, cert, key)
	}
}

func endTransportCertificate(t *testing.T, name string, usage []x509.ExtKeyUsage, parent *x509.Certificate, signer ed25519.PrivateKey) (*x509.Certificate, ed25519.PrivateKey) {
	t.Helper()
	key, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: serial.Add(serial, big.NewInt(1)), Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(15 * time.Minute), BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: usage}
	if parent == nil {
		cert.IsCA = true
		cert.KeyUsage |= x509.KeyUsageCertSign
		parent, signer = cert, private
	} else {
		cert.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, parent, key, signer)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return parsed, private
}

func writeEndTransportIdentity(t *testing.T, directory, name string, cert *x509.Certificate, key ed25519.PrivateKey) {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	writeEndTransportPEM(t, directory, name+".crt", "CERTIFICATE", cert.Raw)
	writeEndTransportPEM(t, directory, name+".key", "PRIVATE KEY", der)
}

func writeEndTransportPEM(t *testing.T, directory, name, kind string, der []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(endTransportFixtureDir, directory, name), pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
}

func endTransportPEM(t *testing.T, scope, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(endTransportFixtureDir, scope, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func endTransportIdentity(t *testing.T, directory, name string) tls.Certificate {
	t.Helper()
	cert, err := tls.X509KeyPair(endTransportPEM(t, directory, name+".crt"), endTransportPEM(t, directory, name+".key"))
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func endTransportPool(t *testing.T, root []byte) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(root) {
		t.Fatal("could not load the disposable trust root")
	}
	return pool
}

func serveEndTransportFixture(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	t.Run("default-off", func(t *testing.T) {
		t.Setenv(callbackPhysicalEndWorkerDBEnv, "")
		t.Setenv(callbackPhysicalEndClientCAEnv, "")
		if transport, err := configuredCallbackPhysicalEndTransport(ctx, true); transport != nil || err != nil {
			t.Fatalf("empty configuration enabled End transport: %v", err)
		}
		t.Setenv(callbackPhysicalEndClientCAEnv, endTransportFixtureDir+"/server/end-ca.pem")
		if transport, err := configuredCallbackPhysicalEndTransport(ctx, true); transport != nil || err == nil {
			t.Fatal("partial configuration enabled End transport")
		}
	})
	transport, err := configuredCallbackPhysicalEndTransport(ctx, true)
	if err != nil || transport == nil {
		t.Fatalf("configure real End receiver and its exact disposable database login: %v", err)
	}
	defer transport.db.Close()
	legacy := endTransportPEM(t, "server", "legacy-ca.pem")
	roots := endTransportPool(t, legacy)
	if err := transport.addClientCA(roots, legacy); err != nil {
		t.Fatal(err)
	}
	app := &application{callbackPhysicalEndTransport: transport}
	legacyRoutes := http.NewServeMux()
	legacyRoutes.HandleFunc("POST "+voicewire.Path, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	server := &http.Server{Handler: app.privateVoiceHandler(legacyRoutes), ReadHeaderTimeout: 3 * time.Second,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{endTransportIdentity(t, "server", "voice")},
			ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, VerifyConnection: app.verifyPrivateVoiceTLS}}
	listener, err := net.Listen("tcp4", ":9443")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("CALLBACK_END_TRANSPORT_SERVER_READY")
	if err := server.ServeTLS(listener, "", ""); !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}

func verifyEndTransportClient(t *testing.T) {
	ip := os.Getenv("V2_CALLBACK_END_TRANSPORT_QA_IP")
	address := net.JoinHostPort(ip, "9443")
	root := endTransportPool(t, endTransportPEM(t, "client", "legacy-ca.pem"))
	worker := endTransportIdentity(t, "client", "worker")
	client, err := voicewire.NewCallbackPhysicalEndPrivateClient(worker, root, address)
	if err != nil {
		t.Fatal(err)
	}
	input := voicewire.CallbackPhysicalEndDispatchRequest{Tenant: "ca33f7a8-5dfa-48c1-bd38-4b894fb37b4c", Runtime: "dad56472-aa9a-440d-b947-f41d4c62c531"}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for attempts := 0; ; attempts++ {
		reply, err := voicewire.RequestCallbackPhysicalEndDispatch(ctx, client, input)
		if err == nil && reply.Work == nil {
			break
		}
		if err == nil || attempts == 4 || ctx.Err() != nil {
			t.Fatalf("production End wire client could not read an empty disposable workload: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
	for _, check := range []struct {
		identity, path string
		status         int
	}{
		{"switch", voicewire.Path, http.StatusNoContent},
		{"switch", voicewire.CallbackPhysicalEndDispatchPath, http.StatusForbidden},
		{"switch", voicewire.CallbackPhysicalEndClaimPath, http.StatusForbidden},
		{"switch", voicewire.CallbackPhysicalConnectedEndClaimPath, http.StatusForbidden},
		{"worker", voicewire.Path, http.StatusForbidden},
		{"worker", voicewire.CallbackPhysicalEndClaimPath, http.StatusForbidden},
		{"worker", voicewire.CallbackPhysicalConnectedEndClaimPath, http.StatusForbidden},
		{"old-ca-worker", voicewire.CallbackPhysicalEndDispatchPath, 0},
		{"end-ca-switch", voicewire.Path, 0},
	} {
		status, err := endTransportStatus(ip, root, endTransportIdentity(t, "client", check.identity), check.path)
		if (check.status == 0 && err == nil) || (check.status != 0 && (err != nil || status != check.status)) {
			t.Fatalf("%s %s: got HTTP %d, %v, want HTTP %d or TLS rejection for zero", check.identity, check.path, status, err, check.status)
		}
	}
	wrongRoot := endTransportPool(t, endTransportPEM(t, "client", "end-ca.pem"))
	badClient, err := voicewire.NewCallbackPhysicalEndPrivateClient(worker, wrongRoot, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := voicewire.RequestCallbackPhysicalEndDispatch(ctx, badClient, input); err == nil {
		t.Fatal("End worker accepted the receiver without the expected server root")
	}
	t.Log("CALLBACK_END_TRANSPORT_AUTHORIZED_EMPTY_AND_TLS_MATRIX")
}

func verifyEndTransportNetworkDenial(t *testing.T) {
	ip := os.Getenv("V2_CALLBACK_END_TRANSPORT_QA_IP")
	connection, err := net.DialTimeout("tcp4", net.JoinHostPort(ip, "9443"), 2*time.Second)
	if err == nil {
		_ = connection.Close()
		t.Fatal("unselected pod reached the End TCP listener through the ClusterIP")
	}
	t.Log("CALLBACK_END_TRANSPORT_UNSELECTED_POD_DENIED")
}

func endTransportStatus(ip string, roots *x509.CertPool, cert tls.Certificate, path string) (int, error) {
	address := net.JoinHostPort(ip, "9443")
	dial := (&net.Dialer{Timeout: 2 * time.Second}).DialContext
	transport := &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, ServerName: voicewire.ServerName, RootCAs: roots,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &cert, nil }},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, "tcp4", address) }}
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	body := `{"tenant":"ca33f7a8-5dfa-48c1-bd38-4b894fb37b4c","attempt":"b5d889d9-9e90-4f3d-816e-03d6a9ecdd2d","runtime":"dad56472-aa9a-440d-b947-f41d4c62c531","request":"4bbdf835-e069-40d6-be3b-6676e454dc07"}`
	request, err := http.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+path, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	_, err = io.Copy(io.Discard, response.Body)
	return response.StatusCode, err
}
