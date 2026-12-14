package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestStationOperatorSigner(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1),
		Subject:   pkix.Name{CommonName: voicewire.CallbackStationEnrollmentName},
		DNSNames:  []string{voicewire.CallbackStationEnrollmentName},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	identity := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	leafPin := sha256.Sum256(der)
	id := func(i int) string { return fmt.Sprintf("12345678-1234-1234-1234-%012d", i) }
	plan := voicewire.CallbackStationOperatorPlan{
		Tenant: id(1), Binding: id(2), Queue: id(3), Observation: id(4), Generation: id(5), VoicePod: id(6),
		SwitchCore: id(7), AdapterBoot: id(8), LauncherLeaf: hex.EncodeToString(leafPin[:]),
		AdapterLeaf: strings.Repeat("1", 64), ClaimLeaf: strings.Repeat("2", 64), WitnessLeaf: strings.Repeat("3", 64),
		Interaction: id(9), Agent: id(10), SessionFingerprint: strings.Repeat("4", 64), ReserveRequest: id(11),
		PrepareRequest: id(12), Runtime: id(13), NativeRequest: id(14), AdapterGrant: id(15),
		TokenDigest: strings.Repeat("5", 64), OfferRevision: 1,
	}
	wire, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(wire)
	inputPin := hex.EncodeToString(hash[:])
	var out bytes.Buffer
	if err := signStationOperatorPlan(bytes.NewReader(wire), &out, identity, inputPin, now); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Certificate []byte `json:"certificate"`
		Signature   []byte `json:"signature"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || !bytes.Equal(result.Certificate, der) {
		t.Fatal("the result did not contain the exact public enrollment certificate")
	}
	domainDigest := sha256.Sum256(append([]byte(voicewire.CallbackStationOperatorPlanDomain), wire...))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, domainDigest[:], result.Signature); err != nil {
		t.Fatal(err)
	}

	t.Run("wrong input pin", func(t *testing.T) {
		out.Reset()
		if err := signStationOperatorPlan(bytes.NewReader(wire), &out, identity, strings.Repeat("6", 64), now); err == nil || out.Len() != 0 {
			t.Fatal("the signer accepted an altered input pin")
		}
	})
	t.Run("noncanonical input", func(t *testing.T) {
		out.Reset()
		noncanonical := append([]byte(" "), wire...)
		pin := sha256.Sum256(noncanonical)
		if err := signStationOperatorPlan(bytes.NewReader(noncanonical), &out, identity, hex.EncodeToString(pin[:]), now); err == nil || out.Len() != 0 {
			t.Fatal("the signer accepted noncanonical input")
		}
	})
	t.Run("wrong launcher", func(t *testing.T) {
		out.Reset()
		otherPlan := plan
		otherPlan.LauncherLeaf = strings.Repeat("6", 64)
		raw, err := json.Marshal(otherPlan)
		if err != nil {
			t.Fatal(err)
		}
		pin := sha256.Sum256(raw)
		if err := signStationOperatorPlan(bytes.NewReader(raw), &out, identity, hex.EncodeToString(pin[:]), now); err == nil || out.Len() != 0 {
			t.Fatal("the signer accepted a plan for the wrong launcher")
		}
	})
}
