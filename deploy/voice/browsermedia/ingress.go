package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const maxSignalBytes = 24 << 10

type ingressClient struct{ client *http.Client }

func newIngress(address string) (*ingressClient, error) {
	const certDir = "/voice-browser-tls/"
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return nil, errors.New("browser media receiver address is invalid")
	}
	ca, err := os.ReadFile(certDir + "ca.crt")
	if err != nil {
		return nil, errors.New("browser media receiver CA unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("browser media receiver CA invalid")
	}
	keypair, err := tls.LoadX509KeyPair(certDir+"tls.crt", certDir+"tls.key")
	if err != nil {
		return nil, errors.New("browser media client identity unavailable")
	}
	dialer := net.Dialer{Timeout: 800 * time.Millisecond}
	httpClient := &http.Client{Timeout: 1200 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if network != "tcp" || addr != voicewire.ServerName+":9443" {
					return nil, errors.New("unexpected browser media receiver target")
				}
				return dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), "9443"))
			},
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, ServerName: voicewire.ServerName,
				RootCAs: roots, Certificates: []tls.Certificate{keypair}},
			TLSHandshakeTimeout: 800 * time.Millisecond,
			IdleConnTimeout:     5 * time.Second, MaxIdleConnsPerHost: 1,
		}}
	return &ingressClient{httpClient}, nil
}

func (ingress *ingressClient) post(ctx context.Context, path string, value any, out any) int {
	payload, err := json.Marshal(value)
	if err != nil || len(payload) > maxSignalBytes {
		return 0
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+voicewire.ServerName+":9443"+path, bytes.NewReader(payload))
	if err != nil {
		return 0
	}
	request.Header.Set("Content-Type", "application/json")
	res, err := ingress.client.Do(request)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxSignalBytes+1))
	if err != nil || len(body) > maxSignalBytes {
		return 0
	}
	if res.StatusCode == http.StatusOK && out != nil && !wirejson.Decode(body, out) {
		return 0
	}
	return res.StatusCode
}
