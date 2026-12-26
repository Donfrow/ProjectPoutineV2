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
		{"agent", "/assets/admin/dialing.js", 403},
		{"admin", "/assets/admin/directory.js", 200},
		{"portal", "/assets/admin/directory.css", 200},
		{"agent", "/assets/admin/directory.js", 403},
		{"admin", "/assets/admin/canvas.js", 200},
		{"admin", "/assets/admin/inspector.css", 200},
		{"portal", "/assets/admin/simulator.js", 200},
		{"admin", "/assets/admin/ivr.js", 200},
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
