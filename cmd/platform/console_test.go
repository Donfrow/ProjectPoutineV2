package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConsoleBoundaries(t *testing.T) {
	for _, role := range []string{"owner", "tenants", "telephony", "auditor", "unknown", ""} {
		for _, capability := range []string{"read", "tenants", "telephony", "accounts", "unknown"} {
			want := capability != "unknown" && (role == "owner" || (role == "tenants" || role == "telephony") && (capability == role || capability == "read") || role == "auditor" && capability == "read")
			if consoleAllowed(role, capability) != want {
				t.Fatalf("%s/%s", role, capability)
			}
		}
	}
	for _, system := range []bool{true, false} {
		app := &application{system: system, host: "localhost:28443"}
		if system {
			app.host = "127.0.0.1:28444"
		}
		app.origin = "https://" + app.host
		routes := app.routes()
		for _, p := range []string{"tenants", "summary", "activity/calls", "activity/events", "activity/audit", "activity/failures", "telecom/00000000-0000-0000-0000-000000000000"} {
			w := httptest.NewRecorder()
			routes.ServeHTTP(w, httptest.NewRequest(http.MethodGet, app.origin+"/api/console/"+p, nil))
			want := 404
			if system {
				want = 401
			}
			if w.Code != want {
				t.Fatalf("system=%t %s: %d", system, p, w.Code)
			}
		}
	}
}
