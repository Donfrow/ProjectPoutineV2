package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"math/big"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestGenerateWorkers(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	ingress, serverPin := testIngress(t, now, voicewire.ServerName)
	var out bytes.Buffer
	if err := run([]string{"workers"}, bytes.NewReader(ingress), &out, now); err != nil {
		t.Fatal(err)
	}
	var result workerIdentities
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ServerSHA256 != serverPin {
		t.Fatal("worker bundles have the wrong ingress pin")
	}
	browser := testPublicCA(t, result.BrowserIssuer)
	station := testPublicCA(t, result.StationIssuer)
	if bytes.Equal(browser.RawSubjectPublicKeyInfo, station.RawSubjectPublicKeyInfo) {
		t.Fatal("Browser and Station roots share a public key")
	}
	var input ingressIdentity
	if err := json.Unmarshal(ingress, &input); err != nil {
		t.Fatal(err)
	}
	keys := make(map[string]bool)
	for _, check := range []struct {
		name               string
		identity           workerIdentity
		root, isolatedRoot *x509.Certificate
	}{
		{voicewire.CallbackBrowserLinkAdapterName, result.BrowserAdapter, browser, station},
		{voicewire.CallbackStationExecutorDNS, result.Claim, station, browser},
		{voicewire.CallbackStationWitnessDNS, result.Witness, station, browser},
	} {
		t.Run(check.name, func(t *testing.T) {
			leaf := testWorkerLeaf(t, check.identity, check.name, input.CA)
			if keys[string(leaf.RawSubjectPublicKeyInfo)] {
				t.Fatal("a worker public key was reused")
			}
			keys[string(leaf.RawSubjectPublicKeyInfo)] = true
			if err := verifyLeaf(leaf, check.root, now, x509.ExtKeyUsageClientAuth); err != nil {
				t.Fatalf("worker failed client verification under its dedicated root: %v", err)
			}
			if err := verifyLeaf(leaf, check.isolatedRoot, now, x509.ExtKeyUsageClientAuth); err == nil {
				t.Fatal("other profile's root accepted the worker")
			}
			if err := verifyLeaf(leaf, check.root, now, x509.ExtKeyUsageServerAuth); err == nil {
				t.Fatal("worker certificate was accepted for server authentication")
			}
		})
	}
}

func TestLauncherCommandRetainsOutputShape(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	ingress, serverPin := testIngress(t, now, voicewire.ServerName)
	var out bytes.Buffer
	if err := run(nil, bytes.NewReader(ingress), &out, now); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tls", "issuer", "clientSha256", "serverSha256"} {
		if len(fields) != 4 || fields[name] == nil {
			t.Fatalf("launcher JSON shape changed at %q", name)
		}
	}
	var result launcherIdentity
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ServerSHA256 != serverPin {
		t.Fatal("launcher bundle has the wrong ingress pin")
	}
	var input ingressIdentity
	if err := json.Unmarshal(ingress, &input); err != nil {
		t.Fatal(err)
	}
	leaf := testWorkerLeaf(t, workerIdentity{TLS: result.TLS, ClientSHA256: result.ClientSHA256}, voicewire.CallbackStationEnrollmentName, input.CA)
	if err := verifyLeaf(leaf, testPublicCA(t, result.Issuer), now, x509.ExtKeyUsageClientAuth); err != nil {
		t.Fatalf("launcher identity failed client verification: %v", err)
	}
}

func TestRejectsInvalidInput(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	wrongHost, _ := testIngress(t, now, "wrong.projectpoutine-v2.internal")
	for _, check := range []struct {
		name string
		args []string
		in   []byte
	}{
		{"wrong ingress host", []string{"workers"}, wrongHost},
		{"wrong ingress host for delivery", []string{"delivery"}, wrongHost},
		{"unknown input field", []string{"workers"}, []byte(`{"ca":"","leaf":"","extra":true}`)},
		{"unknown command", []string{"worker"}, wrongHost},
		{"extra arguments", []string{"workers", "extra"}, wrongHost},
	} {
		t.Run(check.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := run(check.args, bytes.NewReader(check.in), &out, now); err == nil || out.Len() != 0 {
				t.Fatal("invalid input did not fail before emitting identities")
			}
		})
	}
}

func testIngress(t *testing.T, now time.Time, name string) ([]byte, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test ingress root"},
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	server := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter}
	serverDER, err := x509.CreateCertificate(rand.Reader, server, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(ingressIdentity{CA: certificatePEM(caDER), Leaf: certificatePEM(serverDER)})
	if err != nil {
		t.Fatal(err)
	}
	return payload, fmt.Sprintf("%x", sha256.Sum256(serverDER))
}

func testPublicCA(t *testing.T, certificate string) *x509.Certificate {
	t.Helper()
	der, err := singleCertificate([]byte(certificate))
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil || !ca.IsCA || !ca.MaxPathLenZero || ca.CheckSignatureFrom(ca) != nil {
		t.Fatal("issuer output must be a single self-signed, nondelegating public root")
	}
	return ca
}

func testWorkerLeaf(t *testing.T, identity workerIdentity, purpose string, ingressCA []byte) *x509.Certificate {
	t.Helper()
	if len(identity.TLS) != 3 || !bytes.Equal(identity.TLS["ca.crt"], ingressCA) {
		t.Fatal("worker TLS bundle did not preserve ingress trust")
	}
	pair, err := tls.X509KeyPair(identity.TLS["tls.crt"], identity.TLS["tls.key"])
	if err != nil || len(pair.Certificate) != 1 {
		t.Fatal("worker TLS bundle did not contain a single matching key pair")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || !voicewire.CallbackStationLeafHasPurpose(leaf, purpose) || leaf.IsCA || len(leaf.ExtKeyUsage) != 1 ||
		leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(leaf.UnknownExtKeyUsage) != 0 {
		t.Fatalf("certificate was issued with the wrong purpose for %s", purpose)
	}
	if identity.ClientSHA256 != fmt.Sprintf("%x", sha256.Sum256(leaf.Raw)) {
		t.Fatal("worker pin does not match the issued DER")
	}
	return leaf
}

func verifyLeaf(leaf, root *x509.Certificate, now time.Time, usage x509.ExtKeyUsage) error {
	roots := x509.NewCertPool()
	roots.AddCert(root)
	_, err := leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{usage}})
	return err
}
