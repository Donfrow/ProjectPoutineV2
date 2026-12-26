package main

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"
)

func TestSetupBoundaries(t *testing.T) {
	for _, tc := range []struct {
		host, path string
		want       int
	}{
		{"admin", "/assets/admin/routing.js", 200},
		{"admin", "/assets/admin/people.js", 200},
		{"admin", "/assets/admin/dialing.js", 200},
		{"admin", "/assets/admin/settings.js", 200},
		{"agent", "/assets/admin/settings.js", 403},
		{"agent", "/assets/admin/dialing.js", 403},
		{"admin", "/assets/admin/directory.js", 200},
		{"portal", "/assets/admin/directory.css", 200},
		{"agent", "/assets/admin/directory.js", 403},
		{"admin", "/assets/admin/canvas.js", 200},
		{"admin", "/assets/admin/inspector.css", 200},
		{"portal", "/assets/admin/simulator.js", 200},
		{"admin", "/assets/admin/ivr.js", 200},
		{"admin", "/assets/admin/expression-parser.js", 200},
		{"admin", "/assets/admin/rules.js", 200},
		{"portal", "/assets/admin/rules.css", 200},
		{"supervisor", "/assets/admin/expression-parser.js", 403},
		{"agent", "/assets/admin/rules.js", 403},
		{"supervisor", "/assets/admin/canvas.js", 403},
		{"agent", "/assets/admin/ivr.js", 403},
		{"portal", "/assets/admin/shell.css", 200},
		{"agent", "/assets/admin/people.js", 403},
		{"admin", "/api/admin/setup", 401},
		{"supervisor", "/api/admin/setup", 403},
		{"admin", "/api/admin/setup/preview", 403},
	} {
		host := "acme." + tc.host + ".localhost"
		r := httptest.NewRequest("GET", "https://"+host+":28445"+tc.path, nil)
		r.TLS = &tls.ConnectionState{ServerName: host}
		w := httptest.NewRecorder()
		portal{}.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s got %d", host, tc.path, w.Code)
		}
	}
}

func TestSetupChangedAdmin(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"/api/admin/setup", ""},
		{"/api/admin/setup", "{}"},
		{"/api/admin/setup/preview", "{}"},
	} {
		f := fakeTenantService{t: t, tenant: "acme", role: "admin"}
		req := portalRequest("acme.portal.localhost:28445", tc.path, tc.body)
		req.Header.Set("X-Report-Tenant", testTenant)
		req.Header.Set("X-Report-User", "another-user")
		f.execute(req, 401)
		if len(f.calls) != 1 || f.calls[0] != "/api/session" {
			t.Fatal("forwarded stale admin credentials", f.calls)
		}
	}
}
