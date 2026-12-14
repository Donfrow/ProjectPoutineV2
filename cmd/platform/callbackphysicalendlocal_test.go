package main

import (
	"bytes"
	"context"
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

const (
	localEndTenant  = "10000000-0000-4000-8000-000000000001"
	localEndRuntime = "20000000-0000-4000-8000-000000000002"
	localEndOther   = "30000000-0000-4000-8000-000000000003"
)

func TestCallbackPhysicalEndLocalProfile(t *testing.T) {
	dsn := "postgres://v2_callback_physical_end_worker_local:" + strings.Repeat("b", 64) +
		"@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
	hash := strings.Repeat("a", 64)
	scope := callbackPhysicalEndScope{tenant: localEndTenant, runtime: localEndRuntime}
	for _, tc := range []struct {
		name, profile, dsn, wrapper, inputs string
		scope                               callbackPhysicalEndScope
		role                                string
	}{
		{"scratch default", "", "", "", "", callbackPhysicalEndScope{}, callbackPhysicalEndWorkerRole},
		{"exact local", "installed-local", dsn, hash, hash, scope, callbackPhysicalEndLocalRole},
		{"missing profile", "", dsn, hash, hash, scope, ""},
		{"wrong database", "installed-local", strings.Replace(dsn, "poutine_v2?", "scratch?", 1), hash, hash, scope, ""},
		{"wrong network target", "installed-local", strings.Replace(dsn, "postgres.projectpoutine-v2", "other.projectpoutine-v2", 1), hash, hash, scope, ""},
		{"wrong worker role", "installed-local", strings.Replace(dsn, "_local:", "_qa:", 1), hash, hash, scope, ""},
		{"missing receipt", "installed-local", dsn, "", hash, scope, ""},
		{"ambiguous scope", "installed-local", dsn, hash, hash, callbackPhysicalEndScope{tenant: localEndTenant}, ""},
		{"empty UUID scope", "installed-local", dsn, hash, hash, callbackPhysicalEndScope{tenant: localEndTenant, runtime: "00000000-0000-0000-0000-000000000000"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			role, err := selectCallbackPhysicalEndProfile(tc.profile, tc.dsn, tc.scope, tc.wrapper, tc.inputs)
			if role != tc.role || (err == nil) != (tc.role != "") {
				t.Fatalf("unexpected role selection %q, success %t", role, err == nil)
			}
		})
	}
	for _, variable := range []string{callbackPhysicalEndWorkerDBEnv, callbackPhysicalEndClientCAEnv, callbackPhysicalEndProfileEnv,
		callbackPhysicalEndTenantEnv, callbackPhysicalEndRuntimeEnv, callbackPhysicalEndWrapperEnv, callbackPhysicalEndInputsEnv} {
		t.Setenv(variable, "")
	}
	if actual, err := configuredCallbackPhysicalEndTransport(context.Background(), true); err != nil || actual != nil {
		t.Fatal("absent installed profile changed default startup")
	}
	t.Setenv(callbackPhysicalEndProfileEnv, "installed-local")
	if actual, err := configuredCallbackPhysicalEndTransport(context.Background(), true); err == nil || actual != nil {
		t.Fatal("partial installed profile was accepted")
	}
}

func TestCallbackPhysicalEndLocalScopeRefusesBeforeDatabase(t *testing.T) {
	ca := newStationServiceFixtureTLS(t).ca
	leaf := &x509.Certificate{Raw: []byte("End worker"), DNSNames: []string{voicewire.CallbackPhysicalEndWorkerName},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	state := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf, ca}}}
	transport := &callbackPhysicalEndTransport{db: new(sql.DB), clientCA: ca, role: callbackPhysicalEndLocalRole,
		scope: callbackPhysicalEndScope{tenant: localEndTenant, runtime: localEndRuntime}}
	handler := transport.privateHandler(http.NotFoundHandler())
	for _, path := range []string{voicewire.CallbackPhysicalEndDispatchPath, voicewire.CallbackPhysicalEndClaimPath,
		voicewire.CallbackPhysicalConnectedEndClaimPath} {
		for _, mismatch := range []callbackPhysicalEndScope{{tenant: localEndOther, runtime: localEndRuntime},
			{tenant: localEndTenant, runtime: localEndOther}} {
			var payload any = voicewire.CallbackPhysicalEndClaimRequest{Tenant: mismatch.tenant, Runtime: mismatch.runtime,
				Attempt: "40000000-0000-4000-8000-000000000004", Request: "50000000-0000-4000-8000-000000000005"}
			if path == voicewire.CallbackPhysicalEndDispatchPath {
				payload = voicewire.CallbackPhysicalEndDispatchRequest{Tenant: mismatch.tenant, Runtime: mismatch.runtime}
			}
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+path, bytes.NewReader(body))
			r.TLS = state
			r.Header.Set("Content-Type", "application/json")
			reply := httptest.NewRecorder()
			handler.ServeHTTP(reply, r)
			if reply.Code != http.StatusForbidden || reply.Body.Len() != 0 {
				t.Errorf("%s crossed the installed scope boundary: HTTP %d", path, reply.Code)
			}
		}
	}
}
