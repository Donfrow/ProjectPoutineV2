package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"projectpoutinev2/internal/voicewire"
)

func TestCallbackPhysicalTerminalLocalProfileDefaults(t *testing.T) {
	for _, variable := range []string{terminalProfileEnv, terminalReportDBEnv, terminalWrapDBEnv, terminalCAEnv,
		terminalReporterEnv, terminalProjectorEnv, terminalNativePinEnv, terminalTenantEnv, terminalRuntimeEnv, terminalWrapperEnv, terminalInputEnv} {
		t.Setenv(variable, "")
	}
	ctx := context.Background()
	if transport, err := configuredCallbackPhysicalTerminalTransport(ctx, true); err != nil || transport != nil {
		t.Fatal("absent profile changed default startup")
	}
	t.Setenv(terminalProfileEnv, "installed-local")
	if transport, err := configuredCallbackPhysicalTerminalTransport(ctx, true); err == nil || transport != nil {
		t.Fatal("partial installed profile was accepted")
	}
	dsn := "postgres://" + localTerminalReport + ":" + strings.Repeat("a", 64) +
		"@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
	if db, err := openCallbackTerminalRole(ctx, dsn, localTerminalWrap, "", ""); err == nil || db != nil {
		t.Fatal("report account accepted for Wrap")
	}
}

func TestCallbackPhysicalTerminalLocalIsolation(t *testing.T) {
	ca := newStationServiceFixtureTLS(t).ca
	otherCA := newStationServiceFixtureTLS(t).ca
	client := func(purpose, raw string, roots ...*x509.Certificate) *tls.ConnectionState {
		leaf := &x509.Certificate{Raw: []byte(raw), DNSNames: []string{purpose},
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		state := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
		for _, root := range roots {
			state.VerifiedChains = append(state.VerifiedChains, []*x509.Certificate{leaf, root})
		}
		return state
	}
	report := client(callbackPhysicalTerminalReportName, "report", ca)
	wrap := client(callbackPhysicalTerminalWrapName, "wrap", ca)
	transport := &callbackPhysicalTerminalTransport{
		report: new(sql.DB), wrap: new(sql.DB), clientCA: ca,
		reporterLeaf: sha256.Sum256(report.PeerCertificates[0].Raw), projectorLeaf: sha256.Sum256(wrap.PeerCertificates[0].Raw),
		scope: callbackPhysicalEndScope{tenant: localEndTenant, runtime: localEndRuntime},
	}
	app := &application{callbackPhysicalTerminalTransport: transport}
	for _, state := range []*tls.ConnectionState{
		client(callbackPhysicalTerminalReportName, "replacement", ca),
		client(callbackPhysicalTerminalReportName, "report", otherCA),
		client(callbackPhysicalTerminalReportName, "report", ca, otherCA),
		client(voicewire.SwitchName, "switch", ca),
	} {
		if err := app.verifyPrivateVoiceTLS(*state); err == nil {
			t.Fatal("untrusted terminal peer passed TLS")
		}
	}
	for _, state := range []*tls.ConnectionState{report, wrap, client(voicewire.SwitchName, "switch", otherCA)} {
		if err := app.verifyPrivateVoiceTLS(*state); err != nil {
			t.Fatalf("expected peer failed TLS: %v", err)
		}
	}
	input := callbackPhysicalTerminalWrap{Tenant: localEndOther, Runtime: localEndRuntime,
		Attempt: localEndTenant, GrantID: localEndRuntime, Digest: strings.Repeat("a", 64)}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	handler := transport.privateHandler(http.NotFoundHandler())
	for _, tc := range []struct {
		name, path string
		peer       *tls.ConnectionState
	}{
		{"report cannot project", callbackPhysicalTerminalWrapPath, report},
		{"projector cannot report", callbackPhysicalTerminalReportPath, wrap},
		{"projector cannot use legacy route", voicewire.Path, wrap},
		{"wrong tenant fenced before DB", callbackPhysicalTerminalWrapPath, wrap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+tc.path, bytes.NewReader(body))
			r.TLS = tc.peer
			r.Header.Set("Content-Type", "application/json")
			reply := httptest.NewRecorder()
			handler.ServeHTTP(reply, r)
			if reply.Code != http.StatusForbidden || reply.Body.Len() != 0 {
				t.Fatalf("unexpected response %d", reply.Code)
			}
		})
	}
}
