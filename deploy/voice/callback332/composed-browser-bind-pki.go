//go:build ignore

// Generates private, short-lived test certificates for one composed bind run.
package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

type identity struct {
	certificate *x509.Certificate
	key         crypto.Signer
}

func main() {
	if len(os.Args) != 2 {
		panic("provide the disposable output directory")
	}
	out := os.Args[1]
	now := time.Now()
	serverCA := issue(now, 1, "scratch server CA", true, 0, nil)
	launcherCA := issue(now, 2, "scratch launcher CA", true, 0, nil)
	legacyCA := issue(now, 3, "unused scratch legacy CA", true, 0, nil)
	public := issue(now, 4, "localhost", false, x509.ExtKeyUsageServerAuth, nil)
	server := issue(now, 5, "voice-ingress.projectpoutine-v2.svc.cluster.local", false, x509.ExtKeyUsageServerAuth, &serverCA)
	launcher := issue(now, 6, "callback-station-enrollment.projectpoutine-v2.internal", false, x509.ExtKeyUsageClientAuth, &launcherCA)
	for purpose, id := range map[string]identity{"public": public, "server": server, "launcher": launcher} {
		write(out, purpose+".crt", "CERTIFICATE", id.certificate.Raw)
		key, err := x509.MarshalPKCS8PrivateKey(id.key)
		must(err)
		write(out, purpose+".key", "PRIVATE KEY", key)
	}
	for purpose, ca := range map[string]identity{"server-ca": serverCA, "launcher-ca": launcherCA, "legacy-ca": legacyCA} {
		write(out, purpose+".crt", "CERTIFICATE", ca.certificate.Raw)
	}
	chromePin := sha256.Sum256(public.certificate.RawSubjectPublicKeyInfo)
	serverPin := sha256.Sum256(server.certificate.Raw)
	launcherPin := sha256.Sum256(launcher.certificate.Raw)
	must(json.NewEncoder(os.Stdout).Encode(map[string]string{
		"chromePin": base64.StdEncoding.EncodeToString(chromePin[:]),
		"serverPin": hex.EncodeToString(serverPin[:]), "launcherPin": hex.EncodeToString(launcherPin[:]),
	}))
}

func issue(now time.Time, serial int64, name string, ca bool, usage x509.ExtKeyUsage, parent *identity) identity {
	var key crypto.Signer
	if name == "localhost" {
		// Chromium negotiates the public local HTTPS listener with this algorithm.
		generated, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(err)
		key = generated
	} else {
		_, generated, err := ed25519.GenerateKey(rand.Reader)
		must(err)
		key = generated
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(20 * time.Minute),
		BasicConstraintsValid: true, IsCA: ca, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	if ca {
		template.KeyUsage = x509.KeyUsageCertSign
	} else {
		template.DNSNames = []string{name}
		template.ExtKeyUsage = []x509.ExtKeyUsage{usage}
	}
	issuer, signer := template, key
	if parent != nil {
		issuer, signer = parent.certificate, parent.key
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, issuer, key.Public(), signer)
	must(err)
	certificate, err := x509.ParseCertificate(raw)
	must(err)
	return identity{certificate: certificate, key: key}
}

func write(out, name, kind string, bytes []byte) {
	path := filepath.Join(out, name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	must(err)
	must(pem.Encode(file, &pem.Block{Type: kind, Bytes: bytes}))
	must(file.Close())
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not create disposable bind trust material:", err)
		os.Exit(1)
	}
}
