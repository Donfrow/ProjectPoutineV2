package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCoreRuntimeEnvironment(t *testing.T) {
	for mode, role := range coreRoles {
		env := []string{"PLATFORM_MODE=" + mode, "CORE_DB=x", "CORE_SESSION_DB=y", "CORE_TLS_DIR=/core-tls", "CORE_ADDR=:8443", "PATH=/bin"}
		if mode == "workflow-preview" {
			if coreRuntimeEnv(mode, env) {
				t.Fatal("preview accepted an authoring credential")
			}
			env = append(env[:1], env[2:]...)
		}
		if !coreRuntimeEnv(mode, env) {
			t.Fatalf("denied own configuration for %s", mode)
		}
		for _, extra := range []string{"IDENTITY_DB", "CORE_SERVICES", "VOICE_INGRESS_ENABLED", "OPERATOR_TOKEN", "V2_CONNECTOR_CONFIG", "V2_CALLBACK_ALERTS", "PGOPTIONS", "MATCH_REDIS_ADDR", "WORKFLOW_RUN_KEY", "SMS_FIXTURE_KEY", "VOICE_CALLBACK_PHYSICAL_CUSTODY_TRANSFER_DSN"} {
			if coreRuntimeEnv(mode, append(env, extra+"=value")) {
				t.Fatalf("%s accepted %s", mode, extra)
			}
		}
		for _, raw := range []string{"", "sensitive_invalid", "host=/var/run/postgresql user=postgres dbname=qa password=sensitive_invalid", "host=/var/run/postgresql user=" + role + " dbname=qa options='-c role=postgres'"} {
			if _, err := coreDBConfig(raw, role); err == nil || strings.Contains(err.Error(), "sensitive_invalid") {
				t.Fatalf("unsafe database configuration for %s", mode)
			}
		}
		config, err := coreDBConfig("host=/var/run/postgresql user="+role+" dbname=qa sslmode=disable", role)
		if err != nil || config.User != role || config.ConnectTimeout == 0 || config.RuntimeParams["synchronous_commit"] != "on" {
			t.Errorf("invalid database configuration for %s", mode)
		}
	}
	if coreRuntimeEnv("tenant", nil) {
		t.Fatal("tenant is not an exclusive core mode")
	}
}

func TestCorePrivateBoundary(t *testing.T) {
	mode := "agent-presence"
	base := "https://" + coreHost(mode) + ":8443"
	cert := func(name string) *x509.Certificate {
		return &x509.Certificate{DNSNames: []string{coreHost(name)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	}
	handler := coreGuard(mode, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }), func(context.Context) bool { return false })
	for _, test := range []struct {
		name   string
		change func(*http.Request)
		want   int
	}{
		{"tenant", func(*http.Request) {}, 204},
		{"no TLS", func(r *http.Request) { r.TLS = nil }, 403},
		{"no chain", func(r *http.Request) { r.TLS.VerifiedChains = nil }, 403},
		{"wrong client", func(r *http.Request) { r.TLS.VerifiedChains[0][0] = cert("reporting") }, 403},
		{"expired", func(r *http.Request) { r.TLS.VerifiedChains[0][0].NotAfter = time.Now().Add(-time.Second) }, 403},
		{"unrestricted key", func(r *http.Request) { r.TLS.VerifiedChains[0][0].ExtKeyUsage = nil }, 403},
		{"dual use key", func(r *http.Request) {
			r.TLS.VerifiedChains[0][0].ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}
		}, 403},
		{"wrong host", func(r *http.Request) { r.Host = coreHost("reporting") + ":8443" }, 403},
		{"missing Origin", func(r *http.Request) { r.Header.Del("Origin") }, 403},
		{"wrong Origin", func(r *http.Request) { r.Header.Set("Origin", "https://localhost:28443") }, 403},
		{"ambiguous Origin", func(r *http.Request) { r.Header.Add("Origin", base) }, 403},
		{"nonprobe", func(r *http.Request) { r.URL.Path = "/healthz"; r.TLS.VerifiedChains = nil }, 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", base+"/api/agent/availability", nil)
			r.Header.Set("Origin", base)
			r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert("platform-tenant")}}}
			test.change(r)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != test.want || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status %d, cache %q", w.Code, w.Header().Get("Cache-Control"))
			}
		})
	}
	for path, status := range map[string]int{"/healthz": 200, "/readyz": 503, "/healthz/": 403, "/api/session": 403} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "https://127.0.0.1"+path, nil))
		if w.Code != status {
			t.Errorf("probe %s got %d want %d", path, w.Code, status)
		}
	}
}
