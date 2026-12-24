package protecteddigits

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const marker = "692784192384"

type truncatedBody struct{}

func (truncatedBody) Read(p []byte) (int, error) {
	return copy(p, marker[:3]), io.ErrUnexpectedEOF
}

func TestProtectedLoopback(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	x := Scope{"01111111-1111-1111-1111-111111111111", "02222222-1111-1111-1111-111111111111", "03333333-1111-1111-1111-111111111111", "04444444-1111-1111-1111-111111111111", "05555555-1111-1111-1111-111111111111", 1}
	var native *nativeSwitch
	if os.Getenv("V2_NATIVE_DIGITS") == "1" && os.Getenv("V2_TEST_LUA") == "1" {
		native = newNative(t)
		x.Call = native.call
		x.Leg = native.call
		x.Session = native.core
	}
	trusted := State{Scope: x, Principal: "service:workflow", Role: "service", Active: true, Parked: true, SensitiveDTMF: true, CriticalLogging: true}
	var state atomic.Value
	state.Store(trusted)
	var expired atomic.Bool
	r := New(func(Scope) (State, error) { return state.Load().(State), nil }, func() time.Time {
		if expired.Load() {
			return now.Add(time.Minute)
		}
		if native != nil {
			return time.Now()
		}
		return now
	})
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	check(e)
	public := x509.MarshalPKCS1PublicKey(&key.PublicKey)
	for _, change := range []func(*State){
		func(s *State) { s.Recording = true }, func(s *State) { s.Bridged = true }, func(s *State) { s.SensitiveDTMF = false }, func(s *State) { s.CriticalLogging = false }, func(s *State) { s.MediaBug = true }, func(s *State) { s.Transcribing = true }, func(s *State) { s.Active = false }, func(s *State) { s.Parked = false }, func(s *State) { s.Principal = "service:other" }, func(s *State) { s.Role = "agent" }, func(s *State) { s.Session = x.Leg }, func(s *State) { s.Tenant = x.Leg }, func(s *State) { s.Task = x.Leg },
	} {
		s := trusted
		change(&s)
		state.Store(s)
		if _, e := r.Begin(x, public); e == nil {
			t.Fatal("unsafe admission")
		}
	}
	state.Store(trusted)
	id, e := r.Begin(x, public)
	check(e)
	if _, e = r.Begin(x, public); e == nil {
		t.Fatal("concurrent operation")
	}
	caPub, caKey, e := ed25519.GenerateKey(rand.Reader)
	check(e)
	ca := &x509.Certificate{Subject: pkix.Name{CommonName: "Protected Fixture CA"}, SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	raw, e := x509.CreateCertificate(rand.Reader, ca, ca, caPub, caKey)
	check(e)
	ca, e = x509.ParseCertificate(raw)
	check(e)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	issue := func(n int64, uri string) tls.Certificate {
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		check(e)
		leaf := &x509.Certificate{SerialNumber: big.NewInt(n), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature}
		if uri == "" {
			leaf.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		} else {
			u, e := url.Parse(uri)
			check(e)
			leaf.URIs = []*url.URL{u}
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
		der, e := x509.CreateCertificate(rand.Reader, leaf, ca, pub, caKey)
		check(e)
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	}
	server := httptest.NewUnstartedServer(r)
	cert := issue(2, "")
	server.TLS = ServerConfig(cert, roots)
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	pin := sha256.Sum256(cert.Certificate[0])
	client := func(peer tls.Certificate, p [32]byte) *http.Client {
		c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: ClientConfig(peer, roots, p)}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		t.Cleanup(c.CloseIdleConnections)
		return c
	}
	peer := issue(3, clientURI)
	if os.Getenv("V2_TEST_LUA") == "1" {
		// The disposable image creates this directory exclusively for this test.
		const dir = "/run/protected-digits/"
		write := func(name string, data []byte) {
			f, err := os.OpenFile(dir+name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			check(err)
			t.Cleanup(func() { os.Remove(dir + name) })
			_, err = f.Write(data)
			check(err)
			check(f.Close())
		}
		priv, err := x509.MarshalPKCS8PrivateKey(peer.PrivateKey)
		check(err)
		write("ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}))
		write("client.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate[0]}))
		write("client.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}))
		write("server.sha256", []byte(fmt.Sprintf("%x", pin)))

		ctx, cancel := context.WithCancel(t.Context())
		ready := make(chan struct{})
		ended := make(chan error, 1)
		go func() { ended <- r.serveLoopback(ctx, cert, roots, ready) }()
		defer cancel()
		select {
		case <-ready:
		case err := <-ended:
			t.Fatal(err)
		}
		if native != nil {
			native.execute(id, r)
		} else {
			for _, want := range []string{"ok", "replay"} {
				cmd := exec.Command("lua5.3", "/test.lua", id, x.Call, want)
				out, err := cmd.CombinedOutput()
				if err != nil || len(out) != 0 {
					t.Fatalf("Lua %s failed or emitted output", want)
				}
			}
		}
		var event Event
		check(r.Release(x, id, true, func(v Event) error { event = v; return nil }))
		plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, key, event.Sealed, sealLabel(x, id))
		check(err)
		defer clear(plain)
		if string(plain) != marker {
			t.Fatal("unexpected Lua result")
		}
		if r.Release(x, id, true, func(Event) error { t.Fatal("repeated publication"); return nil }) == nil {
			t.Fatal("release replay")
		}
		t.Log("sealed result verified and duplicate release denied")
		cancel()
		check(<-ended)
		if native != nil {
			native.finish()
		}
		return
	}
	c := client(peer, pin)
	invoke := func(c *http.Client, action, body, call string) int {
		req, e := http.NewRequest("POST", server.URL+"/"+action+"/"+id, strings.NewReader(body))
		if e != nil {
			return -1
		}
		req.Header.Set("X-Call-ID", call)
		req.Header.Set("X-Outcome", "ok")
		res, err := c.Do(req)
		if err != nil {
			return 0
		}
		defer res.Body.Close()
		reply, _ := io.ReadAll(res.Body)
		if strings.Contains(string(reply), marker) || action == "result" && len(reply) > 0 {
			t.Error("response leakage")
		}
		if res.StatusCode == 200 && strings.Count(string(reply), "\n") != 6 {
			t.Error("claim protocol")
		}
		return res.StatusCode
	}
	if invoke(client(issue(4, clientURI+"-wrong"), pin), "claim", "", x.Call) != 403 || invoke(client(peer, [32]byte{}), "claim", "", x.Call) != 0 || invoke(c, "claim", "", x.Leg) != 403 {
		t.Fatal("peer fence")
	}
	race := func(action, body string, want int) {
		var ok atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				status := invoke(c, action, body, x.Call)
				if status == want {
					ok.Add(1)
				} else if status != 403 {
					t.Error(status)
				}
			})
		}
		wg.Wait()
		if ok.Load() != 1 {
			t.Fatalf("%s successes %d", action, ok.Load())
		}
	}
	race("claim", "", 200)
	race("result", marker, 202)
	var event Event
	publish := func(v Event) error { event = v; return nil }
	changed := trusted
	changed.Leg = x.Tenant
	changed.Epoch++
	state.Store(changed)
	if r.Release(x, id, true, publish) == nil || event.Operation != "" {
		t.Fatal("transfer")
	}
	state.Store(trusted)
	if r.Release(x, id, true, func(Event) error {
		if r.Release(x, id, true, publish) == nil {
			t.Fatal("duplicate release during publication")
		}
		return unavailable
	}) == nil {
		t.Fatal("lost bus failure")
	}
	check(r.Release(x, id, true, publish))
	data, e := json.Marshal(event)
	check(e)
	if strings.Contains(string(data), marker) || event.Operation != id || r.Release(x, id, true, publish) == nil {
		t.Fatal("unsafe event")
	}
	plain, e := rsa.DecryptOAEP(sha256.New(), rand.Reader, key, event.Sealed, sealLabel(x, id))
	check(e)
	defer clear(plain)
	if string(plain) != marker {
		t.Fatal("sealed mismatch")
	}
	x.Call = x.Leg
	trusted.Scope = x
	state.Store(trusted)
	if _, e = r.Begin(x, public); e == nil {
		t.Fatal("recipient key reuse")
	}
	second, e := rsa.GenerateKey(rand.Reader, 2048)
	check(e)
	id, e = r.Begin(x, x509.MarshalPKCS1PublicKey(&second.PublicKey))
	check(e)
	expired.Store(true)
	if invoke(c, "claim", "", x.Call) != 403 {
		t.Fatal("expiry")
	}
	expired.Store(false)
	x.Call = x.Task
	trusted.Scope = x
	state.Store(trusted)
	third, e := rsa.GenerateKey(rand.Reader, 2048)
	check(e)
	id, e = r.Begin(x, x509.MarshalPKCS1PublicKey(&third.PublicKey))
	check(e)
	if invoke(c, "result", marker, x.Call) != 403 || invoke(c, "claim", "", x.Call) != 200 || invoke(c, "result", strings.Repeat("8", 17), x.Call) != 403 || invoke(c, "result", marker, x.Call) != 403 || r.Release(x, id, true, publish) == nil {
		t.Fatal("overflow or replacement")
	}
	leaf, e := x509.ParseCertificate(peer.Certificate[0])
	check(e)
	for _, length := range []int64{-1, 8} {
		fresh := New(func(Scope) (State, error) { return trusted, nil }, time.Now)
		op, e := fresh.Begin(x, public)
		check(e)
		fresh.ops[op].claimed = true
		req := httptest.NewRequest("POST", "/result/"+op, truncatedBody{})
		req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{leaf, ca}}, PeerCertificates: []*x509.Certificate{leaf}}
		req.Header.Set("X-Call-ID", x.Call)
		req.Header.Set("X-Outcome", "ok")
		req.ContentLength = length
		w := httptest.NewRecorder()
		fresh.ServeHTTP(w, req)
		if w.Code != 403 || fresh.ops[op] != nil || fresh.Release(x, op, true, publish) == nil {
			t.Fatal("truncated callback not consumed")
		}
	}
}
