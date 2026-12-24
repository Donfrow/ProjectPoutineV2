package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"projectpoutinev2/internal/callbacknative"
)

func privateTLS(t *testing.T) (inputs, *tls.Config, [32]byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	root := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	issue := func(name string, usage x509.ExtKeyUsage) (string, string, [32]byte) {
		leafKey, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(int64(usage) + 10), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, DNSNames: []string{name}, ExtKeyUsage: []x509.ExtKeyUsage{usage}, KeyUsage: x509.KeyUsageDigitalSignature}
		raw, e := x509.CreateCertificate(rand.Reader, tmpl, ca, &leafKey.PublicKey, key)
		if e != nil {
			t.Fatal(e)
		}
		k, e := x509.MarshalECPrivateKey(leafKey)
		if e != nil {
			t.Fatal(e)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k})), sha256.Sum256(raw)
	}
	c, ck, cp := issue(clientName, x509.ExtKeyUsageClientAuth)
	s, sk, sp := issue(server, x509.ExtKeyUsageServerAuth)
	leaf, err := tls.X509KeyPair([]byte(s), []byte(sk))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(root)) {
		t.Fatal("invalid root")
	}
	return inputs{ca: root, key: ck, cert: c, pin: fmt.Sprintf("%x", sp)}, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{leaf}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}, cp
}

func testSend(t *testing.T, h http.Handler, cfg *tls.Config, in inputs, d dispatch) bool {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.TLS = cfg.Clone()
	s.StartTLS()
	defer s.Close()
	n, e := nativeClient(in)
	if e != nil {
		t.Fatal(e)
	}
	defer n.CloseIdleConnections()
	n.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != server+":9443" {
			return nil, unavailable
		}
		return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
	}
	return n.dispatch(t.Context(), d)
}

func TestNativeReceiverContract(t *testing.T) {
	in, cfg, cp := privateTLS(t)
	db, e := openDB(testDSN(), in.ca)
	if e != nil {
		t.Fatal("valid database certificate rejected", e)
	}
	db.Close()
	_, l := fixture()
	d := l.d
	var calls atomic.Int32
	scope := callbacknative.Scope{Tenant: d.Tenant, Station: d.Station, Target: d.Target, ClientPin: cp}
	h := callbacknative.Handler(scope, func(ctx context.Context, got callbacknative.Dispatch) bool {
		calls.Add(1)
		limit, ok := ctx.Deadline()
		return dispatch(got) == d && ok && limit.Equal(d.Deadline)
	})
	if !testSend(t, h, cfg, in, d) {
		t.Fatal("receiver rejected request")
	}
	scope.ClientPin[0] ^= 1
	if testSend(t, callbacknative.Handler(scope, func(context.Context, callbacknative.Dispatch) bool { calls.Add(1); return true }), cfg, in, d) {
		t.Fatal("wrong client pin")
	}
	in.pin = strings.Repeat("a", 64)
	if testSend(t, h, cfg, in, d) || calls.Load() != 1 {
		t.Fatal("server pin was bypassed")
	}
	in.cert = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cfg.Certificates[0].Certificate[0]}))
	raw, err := x509.MarshalECPrivateKey(cfg.Certificates[0].PrivateKey.(*ecdsa.PrivateKey))
	if err != nil {
		t.Fatal(err)
	}
	in.key = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}))
	if _, e := nativeClient(in); e == nil {
		t.Fatal("server used as worker")
	}
}

func TestRejectAmbiguousResponse(t *testing.T) {
	in, cfg, _ := privateTLS(t)
	_, l := fixture()
	d := l.d
	good := fmt.Sprintf("{\"attempt\":%q,\"epoch\":%d,\"status\":\"accepted\"}", d.Attempt, d.Epoch)
	for _, body := range []string{"redirect", strings.Replace(good, d.Attempt, workerID(), 1), strings.Replace(good, ":4,", ":5,", 1), strings.Replace(good, "accepted", "settled", 1), good + strings.Repeat(" ", 513), strings.Replace(good, "{", "{\"epoch\":4,", 1), good + "{}"} {
		var calls atomic.Int32
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if body == "redirect" {
				http.Redirect(w, r, endpoint, http.StatusTemporaryRedirect)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
		})
		if testSend(t, h, cfg, in, d) || calls.Load() != 1 {
			t.Fatal("invalid receipt or retry")
		}
	}
}
