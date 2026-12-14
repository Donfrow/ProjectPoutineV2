package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The HTTP integration test guards and owns the committed scratch fixture.
// The optional wrapper installs additional routes for a tagged disposable trial.
func serveCallbackReservationBrowserFixture(t *testing.T, app *application, tenant string,
	wrap func(context.Context, http.Handler) http.Handler) {
	t.Helper()
	const port = "29343"
	if os.Getenv("V2_CALLBACK_BROWSER_PORT") != port {
		t.Fatalf("set V2_CALLBACK_BROWSER_PORT=%s for the loopback fixture", port)
	}
	marker := os.Getenv("V2_CALLBACK_BROWSER_STOP_FILE")
	if marker != "" {
		if !filepath.IsAbs(marker) {
			t.Fatal("V2_CALLBACK_BROWSER_STOP_FILE must be an absolute fixture marker path")
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("V2_CALLBACK_BROWSER_STOP_FILE must name an absent fixture marker")
		}
	}
	cert := callbackBrowserLocalhostCertificate(t)
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatalf("listen on browser fixture loopback: %v", err)
	}
	app.host = net.JoinHostPort("localhost", port)
	app.origin = "https://" + app.host
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signals, 3*time.Minute)
	defer cancel()
	handler := app.routes()
	if wrap != nil {
		handler = wrap(ctx, handler)
	}
	server := &httptest.Server{
		Listener: listener,
		Config:   &http.Server{Handler: handler, ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 5 * time.Second},
		TLS:      &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
	}
	server.StartTLS()
	defer server.Close()

	client := server.Client()
	client.Timeout = 5 * time.Second
	response, err := client.Get(server.URL + "/healthz")
	if err != nil {
		t.Fatalf("browser fixture TLS readiness: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("browser fixture health status = %d", response.StatusCode)
	}
	fmt.Printf("CALLBACK_BROWSER_READY url=%s tenant=%s email=agent@example.invalid\n", app.origin, tenant)
	if marker == "" {
		<-ctx.Done()
		return
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := os.Stat(marker); err == nil {
				return
			} else if !os.IsNotExist(err) {
				t.Fatalf("read callback browser stop marker: %v", err)
			}
		}
	}
}

func callbackBrowserLocalhostCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	serial.Add(serial, big.NewInt(1))
	now := time.Now()
	self := &x509.Certificate{
		SerialNumber: serial, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(10 * time.Minute),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, self, self, &private.PublicKey, private)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private}
}
