package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/reportwire"
)

// TOP-2. Membership here selects the same single-purpose startup path in
// platformMain and the fixed set of possible destinations on the tenant API.
var coreRoles = map[string]string{
	"task-initiator":   "v2_routing",
	"agent-presence":   "v2_routing",
	"admin-history":    "v2_core_history",
	"live-supervision": "v2_ops_supervisor",
	"reporting":        "v2_ops_reporting",
	"report-exports":   "v2_report_export",
	"queue-position":   "v2_routing",
	"directory":        "v2_directory",
	"workflow-preview": coreSessionRole,
}

const (
	coreRequestLimit  = 16 << 10 // same bound as decode
	coreResponseLimit = 4 << 20
)

type coreGateway struct {
	enabled   map[string]bool
	transport *http.Transport
}

func (g *coreGateway) uses(mode string) bool { return g != nil && g.enabled[mode] }
func coreHost(mode string) string            { return mode + ".projectpoutine-v2.svc.cluster.local" }

func parseCoreServices(selection string, alerts, lifecycle bool) (map[string]bool, error) {
	enabled := make(map[string]bool)
	if selection == "" {
		return enabled, nil
	}
	for _, mode := range strings.Split(selection, ",") {
		if coreRoles[mode] == "" || enabled[mode] {
			return nil, errors.New("CORE_SERVICES contains an invalid or duplicate service")
		}
		if alerts && mode == "admin-history" {
			return nil, errors.New("admin-history requires embedded callback alerts to be disabled")
		}
		if lifecycle && (mode == "live-supervision" || mode == "reporting") {
			return nil, errors.New("callback lifecycle requires embedded supervision and reporting")
		}
		enabled[mode] = true
	}
	return enabled, nil
}

// INV-1. A trusted CA alone cannot make a sibling service the tenant gateway.
// Do not accept wildcards or certificates shared across multiple identities.
func corePeer(leaf *x509.Certificate, name string, usage x509.ExtKeyUsage) bool {
	return leaf != nil && !leaf.IsCA && len(leaf.DNSNames) == 1 && leaf.DNSNames[0] == name &&
		len(leaf.ExtKeyUsage) == 1 && leaf.ExtKeyUsage[0] == usage && len(leaf.UnknownExtKeyUsage) == 0 &&
		len(leaf.IPAddresses) == 0 && len(leaf.EmailAddresses) == 0 && len(leaf.URIs) == 0
}

func coreTLS(dir, name string, usage x509.ExtKeyUsage) (tls.Certificate, *x509.CertPool, error) {
	if dir == "" {
		dir = "/core-tls"
	}
	invalid := errors.New("invalid core TLS credentials or trust")
	ca, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return tls.Certificate{}, nil, invalid
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
	if err != nil {
		return tls.Certificate{}, nil, invalid
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || !corePeer(leaf, name, usage) {
		return tls.Certificate{}, nil, invalid
	}
	intermediates := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return tls.Certificate{}, nil, invalid
		}
		intermediates.AddCert(cert)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, DNSName: name, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
		return tls.Certificate{}, nil, invalid
	}
	return pair, roots, nil
}

func newCoreGateway(selection, dir string, alerts, lifecycle bool) (*coreGateway, error) {
	enabled, err := parseCoreServices(selection, alerts, lifecycle)
	if err != nil || len(enabled) == 0 {
		return nil, err
	}
	pair, roots, err := coreTLS(dir, coreHost("platform-tenant"), x509.ExtKeyUsageClientAuth)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{pair},
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.VerifiedChains) == 0 || !corePeer(state.VerifiedChains[0][0], state.ServerName, x509.ExtKeyUsageServerAuth) {
					return errors.New("unexpected core service identity")
				}
				return nil
			},
		},
		MaxConnsPerHost: 16, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
		TLSHandshakeTimeout: 2 * time.Second, MaxResponseHeaderBytes: 16 << 10, DisableCompression: true,
	}
	return &coreGateway{enabled: enabled, transport: transport}, nil
}

// Start the timer before the first session check. Leave room for the browser's
// four-second renewal and board deadlines or its ten-second default.
func coreBudget(mode string) time.Duration {
	if mode == "queue-position" {
		return 2500 * time.Millisecond
	}
	if mode == "agent-presence" || mode == "live-supervision" {
		return 3 * time.Second
	}
	return 8 * time.Second
}

var errCoreUnavailable = errors.New("core service unavailable")

// RoundTrip never follows redirects. The non-rewindable POST body and fresh
// headers prevent a transport retry after an ambiguous write (INT-4).
func forwardCore(w http.ResponseWriter, r *http.Request, mode string, transport http.RoundTripper) {
	if mode == "report-exports" && !reportwire.ValidRequest(r) {
		writeError(w, errAccess)
		return
	}
	target := url.URL{Scheme: "https", Host: coreHost(mode) + ":8443", Path: r.URL.Path, RawQuery: r.URL.RawQuery}
	out := (&http.Request{Method: r.Method, URL: &target, Header: make(http.Header)}).WithContext(r.Context())
	if r.Method == http.MethodPost {
		limitBytes := int64(coreRequestLimit)
		if mode == "media-library" && r.URL.Path == "/api/admin/media-library/upload" {
			limitBytes = 2 << 20
		}
		if mode == "workflow-preview" && r.URL.Path == "/api/admin/workflows/preview" {
			limitBytes = workflowRequestLimit
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limitBytes))
		if err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				write(w, 413, map[string]string{"error": "request is too large"})
			} else {
				write(w, 400, map[string]string{"error": "request could not be read"})
			}
			return
		}
		out.Body = io.NopCloser(bytes.NewReader(body))
		out.ContentLength = int64(len(body))
		out.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		out.Header.Set("Origin", "https://"+target.Host)
	}
	if mode == "report-exports" {
		reportwire.Prepare(out)
	}
	out.AddCookie(&http.Cookie{Name: sessionCookie, Value: tokenFrom(r)})
	response, err := transport.RoundTrip(out)
	if err != nil {
		writeError(w, errCoreUnavailable)
		return
	}
	defer response.Body.Close()
	if mode == "report-exports" {
		if !reportwire.CopyResponse(w, r.Method, response) {
			writeError(w, errCoreUnavailable)
		}
		return
	}
	status := response.StatusCode
	if response.Header.Get("Content-Type") != "application/json" || status < 200 || status >= 300 && status < 400 || status >= 500 {
		writeError(w, errCoreUnavailable)
		return
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, coreResponseLimit+1))
	if err != nil || len(payload) > coreResponseLimit || !json.Valid(payload) {
		writeError(w, errCoreUnavailable)
		return
	}
	if status == http.StatusAccepted || status == http.StatusCreated {
		loc := response.Header.Get("Location")
		id, ok := strings.CutPrefix(loc, "/api/admin/intake/")
		if mode != "task-initiator" || r.Method != http.MethodPost || !ok || !uuidPattern.MatchString(id) {
			writeError(w, errCoreUnavailable)
			return
		}
		w.Header().Set("Location", loc)
	}
	if status == http.StatusTooManyRequests {
		if seconds, err := strconv.ParseUint(response.Header.Get("Retry-After"), 10, 32); err == nil {
			w.Header().Set("Retry-After", strconv.FormatUint(seconds, 10))
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}
