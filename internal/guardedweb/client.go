// Package guardedweb runs bounded synthetic workflow requests. The trusted
// fixture owner pins a single literal loopback address, path and certificate.
// No ambient proxy, resolver, redirects or automatic retries participate.
package guardedweb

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
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrDenied   = errors.New("web request denied")
	ErrUnknown  = errors.New("web request outcome unknown; do not retry")
	ErrRejected = errors.New("web request rejected")
	identifier  = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")
	route       = regexp.MustCompile("^(/[A-Za-z0-9_-]+)*/?$")
)

type Client struct {
	tenant, endpoint string
	http             *http.Client
}

func New(tenant, endpoint string, cert *x509.Certificate) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || !identifier.MatchString(tenant) || cert == nil || len(endpoint) > 2048 || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Port() == "" || !route.MatchString(u.Path) || endpoint != "https://"+u.Host+u.Path {
		return nil, ErrDenied
	}
	addr, err := net.ResolveTCPAddr("tcp4", u.Host)
	if err != nil || addr.Port < 1 || addr.String() != u.Host {
		return nil, ErrDenied
	}
	pinned, err := x509.ParseCertificate(bytes.Clone(cert.Raw))
	if err != nil || pinned.VerifyHostname("127.0.0.1") != nil {
		return nil, ErrDenied
	}
	roots := x509.NewCertPool()
	roots.AddCert(pinned)
	tr := &http.Transport{
		DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 16384,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != addr.String() {
				return nil, ErrDenied
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp4", addr.String())
		},
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12, VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) == 0 || !pinned.Equal(s.PeerCertificates[0]) {
				return ErrDenied
			}
			return nil
		}},
	}
	return &Client{tenant, endpoint, &http.Client{Transport: tr, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Post is one attempt. The owner must persist its effect claim before calling.
// Picks map output variable names to JSON pointers over string-valued leaves.
// Only a complete validated result can be applied by the caller.
func (c *Client) Post(ctx context.Context, tenant, requestID string, body, picks map[string]string) (map[string]string, error) {
	if c == nil || c.http == nil || tenant != c.tenant || !identifier.MatchString(requestID) || len(body) > 64 || len(picks) > 32 {
		return nil, ErrDenied
	}
	for k, v := range body {
		if !identifier.MatchString(k) || !utf8.ValidString(v) || len(v) > 65536 {
			return nil, ErrDenied
		}
	}
	for k, p := range picks {
		if !identifier.MatchString(k) || !strings.HasPrefix(p, "/") || !route.MatchString(p) || len(p) > 512 || strings.Count(p, "/") > 16 {
			return nil, ErrDenied
		}
	}
	data, err := json.Marshal(body)
	if err != nil || len(data) > 65536 {
		return nil, ErrDenied
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, ErrDenied
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", requestID)
	req.Header.Set("Accept-Encoding", "identity")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, ErrUnknown
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 && res.StatusCode < 500 {
		return nil, ErrRejected
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 || len(res.Header.Values("Content-Encoding")) != 0 || res.ContentLength > 65536 {
		return nil, ErrUnknown
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(raw) > 65536 || !utf8.Valid(raw) {
		return nil, ErrUnknown
	}
	if len(picks) == 0 {
		return map[string]string{}, nil
	}
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return nil, ErrUnknown
	}
	result := map[string]string{}
	total := 0
	for name, p := range picks {
		var value any = root
		for _, part := range strings.Split(p[1:], "/") {
			obj, ok := value.(map[string]any)
			if !ok {
				return nil, ErrUnknown
			}
			value = obj[part]
		}
		text, ok := value.(string)
		if !ok {
			return nil, ErrUnknown
		}
		total += len(text)
		if total > 65536 {
			return nil, ErrUnknown
		}
		result[name] = text
	}
	return result, nil
}
