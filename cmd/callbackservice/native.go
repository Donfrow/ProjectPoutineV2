package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"projectpoutinev2/internal/callbacknative"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	server     = callbacknative.ServerName
	clientName = callbacknative.ClientName
	endpoint   = "https://" + server + ":9443" + callbacknative.Path
)

type inputs struct{ tenant, station, target, dbca, dsn, cert, key, ca, pin string }

func load() (inputs, error) {
	if os.Getenv("V2_CALLBACK_SERVICE") != "installed-local" {
		return inputs{}, unavailable
	}
	for _, env := range os.Environ() {
		if strings.HasPrefix(env, "PG") {
			return inputs{}, unavailable
		}
	}
	var in inputs
	for file, dest := range map[string]*string{
		"/callback-service-db/db-ca.crt":      &in.dbca,
		"/callback-service-scope/target":      &in.target,
		"/callback-service-db/database-url":   &in.dsn,
		"/callback-service-scope/tenant":      &in.tenant,
		"/callback-service-scope/station":     &in.station,
		"/callback-service-tls/ca.crt":        &in.ca,
		"/callback-service-tls/tls.crt":       &in.cert,
		"/callback-service-tls/tls.key":       &in.key,
		"/callback-service-tls/server.sha256": &in.pin,
	} {
		f, err := os.Open(file)
		if err != nil {
			return inputs{}, unavailable
		}
		stat, err := f.Stat()
		if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm() != 0440 || stat.Size() < 1 || stat.Size() > 16384 {
			f.Close()
			return inputs{}, unavailable
		}
		raw, err := io.ReadAll(io.LimitReader(f, 16385))
		f.Close()
		if err != nil || int64(len(raw)) != stat.Size() {
			return inputs{}, unavailable
		}
		*dest = string(raw)
	}
	if !callbacknative.ValidTargets(in.target) || !voicewire.IsUUID(in.tenant) || !voicewire.IsUUID(in.station) || in.tenant == in.station {
		return inputs{}, unavailable
	}
	return in, nil
}

type native struct {
	*http.Client
	expires time.Time
}

func nativeClient(in inputs) (native, error) {
	cert, err := tls.X509KeyPair([]byte(in.cert), []byte(in.key))
	if err != nil || len(cert.Certificate) != 1 {
		return native{}, unavailable
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || !purpose(leaf, clientName, x509.ExtKeyUsageClientAuth) {
		return native{}, unavailable
	}
	block, rest := pem.Decode([]byte(in.ca))
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) > 0 {
		return native{}, unavailable
	}
	root, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !root.IsCA || time.Now().Before(root.NotBefore) || !time.Now().Before(root.NotAfter) {
		return native{}, unavailable
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	pin, err := hex.DecodeString(in.pin)
	if err != nil || len(pin) != 32 || in.pin != strings.ToLower(in.pin) || bytes.Equal(pin, make([]byte, 32)) {
		return native{}, unavailable
	}
	config := &tls.Config{MinVersion: tls.VersionTLS13, ServerName: server, RootCAs: roots, Certificates: []tls.Certificate{cert}, VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.VerifiedChains) == 0 || len(cs.PeerCertificates) == 0 {
			return unavailable
		}
		peer := cs.PeerCertificates[0]
		if !purpose(peer, server, x509.ExtKeyUsageServerAuth) || sha256.Sum256(peer.Raw) != [32]byte(pin) {
			return unavailable
		}
		return nil
	}}
	// A fresh connection per POST avoids stale TLS identities and HTTP retries.
	transport := &http.Transport{TLSClientConfig: config, DisableKeepAlives: true, DisableCompression: true,
		DialContext: (&net.Dialer{Timeout: 700 * time.Millisecond}).DialContext, TLSHandshakeTimeout: time.Second, MaxResponseHeaderBytes: 4096}
	expires := leaf.NotAfter
	if root.NotAfter.Before(expires) {
		expires = root.NotAfter
	}
	return native{&http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, expires}, nil
}

func purpose(c *x509.Certificate, dns string, eku x509.ExtKeyUsage) bool {
	now := time.Now()
	return !c.IsCA && !now.Before(c.NotBefore) && now.Before(c.NotAfter) && len(c.DNSNames) == 1 && c.DNSNames[0] == dns &&
		len(c.IPAddresses)+len(c.EmailAddresses)+len(c.URIs)+len(c.UnknownExtKeyUsage) == 0 && len(c.ExtKeyUsage) == 1 && c.ExtKeyUsage[0] == eku
}

func (n native) dispatch(ctx context.Context, d dispatch) bool {
	raw, err := json.Marshal(d)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := n.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	media, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || res.StatusCode != http.StatusOK {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 513))
	var ack struct {
		Attempt string `json:"attempt"`
		Epoch   int64  `json:"epoch"`
		Status  string `json:"status"`
	}
	return err == nil && len(data) <= 512 && wirejson.Decode(data, &ack) && ack.Attempt == d.Attempt && ack.Epoch == d.Epoch && ack.Status == "accepted"
}
