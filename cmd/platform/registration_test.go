package main

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"projectpoutinev2/internal/voicewire"
)

func TestPrivateRegistrationIngress(t *testing.T) {
	handler := new(application).voiceIngressHandler()
	const fields = `{"binding":"00000000-0000-0000-0000-000000000001","observation":"00000000-0000-0000-0000-000000000002","at":"2026-01-01T00:00:00Z"`
	const empty = fields + `,"rows":[]}`
	for _, tc := range []struct {
		name, cert, body string
		want             int
	}{
		{"no certificate", "", empty, 403},
		{"browser", voicewire.BrowserName, empty, 403},
		{"caller tenant", voicewire.SwitchName, fields + `,"tenant":"a","rows":[]}`, 400},
		{"missing rows", voicewire.SwitchName, fields + `}`, 400},
		{"null rows", voicewire.SwitchName, fields + `,"rows":null}`, 400},
		{"duplicate key", voicewire.SwitchName, fields + `,"rows":[],"rows":[]}`, 400},
		{"extra contact", voicewire.SwitchName, fields + `,"rows":[{"number":"0021","realm":"office.example","expires":1767225660,"contact":"private"}]}`, 400},
		{"oversize", voicewire.SwitchName, empty + strings.Repeat(" ", 192<<10), 400},
		{"store unavailable", voicewire.SwitchName, empty, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, voicewire.RegistrationsPath, strings.NewReader(tc.body))
			req.Host = voicewire.ServerName
			req.Header.Set("Content-Type", "application/json")
			if tc.cert != "" {
				req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{DNSNames: []string{tc.cert}}}}
			}
			result := httptest.NewRecorder()
			handler.ServeHTTP(result, req)
			if result.Code != tc.want || result.Body.Len() != 0 {
				t.Fatalf("got %d with %d bytes, want %d without a body", result.Code, result.Body.Len(), tc.want)
			}
		})
	}
}
