package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"time"

	"projectpoutinev2/internal/voicewire"
)

type ingressIdentity struct {
	CA   []byte `json:"ca"`
	Leaf []byte `json:"leaf"`
}

type launcherIdentity struct {
	TLS          map[string][]byte `json:"tls"`
	Issuer       string            `json:"issuer"`
	ClientSHA256 string            `json:"clientSha256"`
	ServerSHA256 string            `json:"serverSha256"`
}

type workerIdentity struct {
	TLS          map[string][]byte `json:"tls"`
	ClientSHA256 string            `json:"clientSha256"`
}

type workerIdentities struct {
	BrowserIssuer  string         `json:"browserIssuer"`
	StationIssuer  string         `json:"stationIssuer"`
	ServerSHA256   string         `json:"serverSha256"`
	BrowserAdapter workerIdentity `json:"browserAdapter"`
	Claim          workerIdentity `json:"claim"`
	Witness        workerIdentity `json:"witness"`
}

type issuerIdentity struct {
	certificate *x509.Certificate
	key         *rsa.PrivateKey
	pem         string
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer, now time.Time) error {
	switch {
	case len(args) == 0:
		if err := generate(in, out, now); err != nil {
			return fmt.Errorf("could not provision the private Station enrollment identity: %w", err)
		}
	case len(args) == 1 && args[0] == "workers":
		if err := generateWorkers(in, out, now); err != nil {
			return fmt.Errorf("could not provision the private Browser and Station worker identities: %w", err)
		}
	case len(args) == 1 && args[0] == "delivery":
		if err := generateDelivery(in, out, now); err != nil {
			return fmt.Errorf("could not provision private callback delivery worker identities: %w", err)
		}
	case len(args) == 1 && args[0] == "no-answer":
		if err := generateNoAnswer(in, out, now); err != nil {
			return fmt.Errorf("could not provision private callback no-answer worker identities: %w", err)
		}
	default:
		return errors.New("usage: callbackstationpki [workers|delivery|no-answer]")
	}
	return nil
}

func generate(in io.Reader, out io.Writer, now time.Time) error {
	input, serverPin, err := readIngress(in, now)
	if err != nil {
		return err
	}
	issuer, err := newIssuer("Local V2 Station Enrollment", now)
	if err != nil {
		return err
	}
	client, err := issuer.issue(voicewire.CallbackStationEnrollmentName, input.CA)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(launcherIdentity{
		TLS: client.TLS, Issuer: issuer.pem, ClientSHA256: client.ClientSHA256, ServerSHA256: serverPin,
	})
}

func generateWorkers(in io.Reader, out io.Writer, now time.Time) error {
	input, serverPin, err := readIngress(in, now)
	if err != nil {
		return err
	}
	browserIssuer, err := newIssuer("Local V2 Callback Browser Workers", now)
	if err != nil {
		return err
	}
	stationIssuer, err := newIssuer("Local V2 Callback Station Workers", now)
	if err != nil {
		return err
	}
	adapter, err := browserIssuer.issue(voicewire.CallbackBrowserLinkAdapterName, input.CA)
	if err != nil {
		return err
	}
	claim, err := stationIssuer.issue(voicewire.CallbackStationExecutorDNS, input.CA)
	if err != nil {
		return err
	}
	witness, err := stationIssuer.issue(voicewire.CallbackStationWitnessDNS, input.CA)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(workerIdentities{
		BrowserIssuer: browserIssuer.pem, StationIssuer: stationIssuer.pem, ServerSHA256: serverPin,
		BrowserAdapter: adapter, Claim: claim, Witness: witness,
	})
}

func readIngress(in io.Reader, now time.Time) (ingressIdentity, string, error) {
	var input ingressIdentity
	decoder := json.NewDecoder(io.LimitReader(in, 32768))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		return ingressIdentity{}, "", errors.New("invalid ingress certificates")
	}
	serverDER, err := singleCertificate(input.Leaf)
	if err != nil {
		return ingressIdentity{}, "", err
	}
	caDER, err := singleCertificate(input.CA)
	if err != nil {
		return ingressIdentity{}, "", err
	}
	server, err := x509.ParseCertificate(serverDER)
	if err != nil {
		return ingressIdentity{}, "", err
	}
	serverCA, err := x509.ParseCertificate(caDER)
	if err != nil || !serverCA.IsCA {
		return ingressIdentity{}, "", errors.New("invalid installed ingress trust root")
	}
	roots := x509.NewCertPool()
	roots.AddCert(serverCA)
	if _, err := server.Verify(x509.VerifyOptions{DNSName: voicewire.ServerName, Roots: roots, CurrentTime: now}); err != nil {
		return ingressIdentity{}, "", errors.New("installed ingress leaf did not verify under its trust root")
	}
	return input, fmt.Sprintf("%x", sha256.Sum256(serverDER)), nil
}

func newIssuer(name string, now time.Time, usages ...x509.ExtKeyUsage) (issuerIdentity, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return issuerIdentity{}, err
	}
	cert := &x509.Certificate{Subject: pkix.Name{CommonName: name}, IsCA: true,
		BasicConstraintsValid: true, MaxPathLen: 0, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
		ExtKeyUsage: usages,
		NotBefore:   now.Add(-time.Minute), NotAfter: now.Add(7 * 24 * time.Hour)}
	der, err := sign(cert, cert, &key.PublicKey, key)
	if err != nil {
		return issuerIdentity{}, err
	}
	return issuerIdentity{certificate: cert, key: key, pem: string(certificatePEM(der))}, nil
}

func (issuer issuerIdentity) issue(name string, ingressCA []byte) (workerIdentity, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return workerIdentity{}, err
	}
	client := &x509.Certificate{Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		NotBefore: issuer.certificate.NotBefore, NotAfter: issuer.certificate.NotAfter}
	der, err := sign(client, issuer.certificate, &key.PublicKey, issuer.key)
	if err != nil {
		return workerIdentity{}, err
	}
	return workerIdentity{
		TLS: map[string][]byte{"ca.crt": ingressCA, "tls.crt": certificatePEM(der),
			"tls.key": pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})},
		ClientSHA256: fmt.Sprintf("%x", sha256.Sum256(der)),
	}, nil
}

func singleCertificate(data []byte) ([]byte, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("expected one public certificate")
	}
	return block.Bytes, nil
}

func sign(cert, parent *x509.Certificate, public *rsa.PublicKey, private *rsa.PrivateKey) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	cert.SerialNumber = serial
	return x509.CreateCertificate(rand.Reader, cert, parent, public, private)
}

func certificatePEM(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
