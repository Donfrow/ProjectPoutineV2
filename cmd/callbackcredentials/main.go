// Command callbackcredentials creates a fresh, single-use trust hierarchy
// per direction. No CA signing key is exported. Use CallbackCredentials.cjs.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"os"
	"time"

	"projectpoutinev2/internal/callbacknative"
	"projectpoutinev2/internal/voicewire"
)

type scope struct{ Tenant, Station, AdapterBoot, Runtime, Target string }
type credential struct{ Cert, Key, CA, Pin string }
type pair struct {
	Worker, Receiver, Adapter, Executor credential
	Expires                             time.Time
}

var invalid = errors.New("invalid callback credential scope")

func issue(now time.Time, dns string, usage x509.ExtKeyUsage) (credential, error) {
	var result credential
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return result, err
	}
	defer clear(key)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: dns + " issuer"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(31 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		return result, err
	}
	ca, err = x509.ParseCertificate(der)
	if err != nil {
		return result, err
	}
	leafPub, leafKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return result, err
	}
	defer clear(leafKey)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{dns}, NotBefore: ca.NotBefore, NotAfter: now.Add(30 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, ca, leafPub, key)
	if err != nil {
		return result, err
	}
	secret, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		return result, err
	}
	defer clear(secret)
	encode := func(kind string, data []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}))
	}
	pin := sha256.Sum256(cert)
	return credential{encode("CERTIFICATE", cert), encode("PRIVATE KEY", secret), encode("CERTIFICATE", der), hex.EncodeToString(pin[:])}, nil
}

func generate(s scope, now time.Time) (pair, error) {
	var result pair
	if !callbacknative.ValidTargets(s.Target) {
		return result, invalid
	}
	ids := map[string]bool{}
	for _, id := range []string{s.Tenant, s.Station, s.AdapterBoot, s.Runtime} {
		if !voicewire.IsUUID(id) || ids[id] || id == "00000000-0000-0000-0000-000000000000" {
			return result, invalid
		}
		ids[id] = true
	}
	now = now.UTC().Truncate(time.Second)
	var err error
	result.Worker, err = issue(now, callbacknative.ClientName, x509.ExtKeyUsageClientAuth)
	if err != nil {
		return pair{}, err
	}
	result.Receiver, err = issue(now, callbacknative.ServerName, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return pair{}, err
	}
	result.Adapter, err = issue(now, voicewire.CallbackBrowserLinkAdapterName, x509.ExtKeyUsageClientAuth)
	if err != nil {
		return pair{}, err
	}
	result.Executor, err = issue(now, voicewire.CallbackStationExecutorDNS, x509.ExtKeyUsageClientAuth)
	result.Expires = now.Add(30 * 24 * time.Hour)
	return result, err
}

func main() {
	info, err := os.Stdout.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice != 0 || info.Mode().IsRegular() || len(os.Args) != 2 || os.Args[1] != "issue-pipe" {
		os.Exit(2)
	}
	var s scope
	raw, e := io.ReadAll(io.LimitReader(os.Stdin, 32769))
	if e != nil || len(raw) > 32768 {
		os.Exit(2)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&s) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		os.Exit(2)
	}
	result, e := generate(s, time.Now())
	if e != nil || json.NewEncoder(os.Stdout).Encode(result) != nil {
		os.Exit(1)
	}
}
