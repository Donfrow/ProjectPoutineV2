package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"projectpoutinev2/internal/identity"
)

func TestCallbackCallLaterDisabledAndUnsignedRoutes(t *testing.T) {
	app := &application{host: "localhost:28443", origin: "https://localhost:28443"}
	for _, test := range []struct {
		enabled bool
		status  int
	}{
		{false, http.StatusNotFound},
		{true, http.StatusUnauthorized},
	} {
		app.callbackCallLaterEnabled = test.enabled
		req := httptest.NewRequest(http.MethodPost, app.origin+callbackManualDeferralPath, nil)
		req.Header.Set("Origin", app.origin)
		response := httptest.NewRecorder()
		app.routes().ServeHTTP(response, req)
		if response.Code != test.status {
			t.Fatalf("enabled=%t returned %d, want %d", test.enabled, response.Code, test.status)
		}
	}
	t.Setenv(callbackCallLaterEnv, "true")
	if err := (&application{}).configureCallbackCallLater(t.Context()); err == nil {
		t.Fatal("Call Later configuration was accepted without an installed physical owner")
	}
}

func TestCallbackCallLaterRejectsInvalidScopeBeforeDatabase(t *testing.T) {
	const tenant = "00000000-0000-4000-8000-000000000001"
	const body = `{"attemptId":"00000000-0000-4000-8000-000000000002",` +
		`"interactionId":"00000000-0000-4000-8000-000000000003",` +
		`"requestId":"00000000-0000-4000-8000-000000000004","wrapRevision":5}`
	app := &application{host: "localhost:28443", origin: "https://localhost:28443", routingDB: &sql.DB{},
		callbackCallLaterEnabled: true, callbackPhysicalOwner: &callbackPhysicalEndScope{tenant: tenant},
		callbackPhysicalCompletionEnabled: true}
	for _, test := range []struct {
		name, path, tenant, origin, body string
		status                           int
	}{
		{"foreign tenant", callbackManualDeferralPath, "foreign", app.origin, body, http.StatusNotFound},
		{"query", callbackManualDeferralPath + "?extra=x", tenant, app.origin, body, http.StatusNotFound},
		{"foreign origin", callbackManualDeferralPath, tenant, "https://foreign.test", body, http.StatusForbidden},
		{"invalid revision", callbackManualDeferralPath, tenant, app.origin, strings.Replace(body, `:5}`, `:3}`, 1), http.StatusUnprocessableEntity},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, app.origin+test.path, strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", test.origin)
			response := httptest.NewRecorder()
			app.requestCallbackCallLater(response, req, identity.Session{TenantID: test.tenant})
			if response.Code != test.status || response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("response was %d with Cache-Control %q, want %d and no-store", response.Code, response.Header().Get("Cache-Control"), test.status)
			}
		})
	}
}
