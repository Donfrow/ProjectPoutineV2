package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSystemAccountBoundaries(t *testing.T) {
	system := &application{
		system: true, host: "127.0.0.1:28444", origin: "https://127.0.0.1:28444",
		token: strings.Repeat("a", 64), hashSlots: make(chan struct{}, 1),
	}
	tenant := &application{host: "localhost:28443", origin: "https://localhost:28443"}
	systemRoutes, tenantRoutes := system.routes(), tenant.routes()
	check := func(handler http.Handler, method, url, origin, body, bearer string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s %s from %q returned %d, want %d", method, url, origin, w.Code, want)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s allowed caching", method, url)
		}
	}
	for _, route := range []struct{ method, path string }{
		{"POST", "/api/system/login"},
		{"GET", "/api/system/session"},
		{"POST", "/api/system/password"},
		{"POST", "/api/system/logout"},
		{"GET", "/api/system/users"},
		{"POST", "/api/system/users"},
	} {
		check(tenantRoutes, route.method, tenant.origin+route.path, tenant.origin, "{}", "", http.StatusNotFound)
		if route.method == "POST" {
			for _, origin := range []string{"", tenant.origin} {
				check(systemRoutes, route.method, system.origin+route.path, origin, "{}", "", http.StatusForbidden)
			}
		}
	}
	for _, body := range []string{`{"username":`, `{"username":"alice","password":"test","role":"admin"}`} {
		check(systemRoutes, "POST", system.origin+"/api/system/login", system.origin, body, "", http.StatusBadRequest)
	}
	check(systemRoutes, "GET", system.origin+"/api/system/session", system.origin, "", "", http.StatusUnauthorized)
	check(systemRoutes, "GET", system.origin+"/api/system/users", system.origin, "", "", http.StatusUnauthorized)
	check(systemRoutes, "POST", system.origin+"/api/system/users", system.origin, `{"username":"alice","password":"Example!123456"}`, "", http.StatusUnauthorized)
	check(systemRoutes, "POST", system.origin+"/api/system/password", system.origin, `{"currentPassword":"example","newPassword":"Example!123456"}`, "", http.StatusUnauthorized)

	// A malformed body reaches the decoder only after automation authentication.
	for _, bearer := range []string{"", strings.Repeat("b", 64)} {
		check(systemRoutes, "POST", system.origin+"/api/tenants", system.origin, "{", bearer, http.StatusUnauthorized)
	}
	check(systemRoutes, "POST", system.origin+"/api/tenants", system.origin, "{", system.token, http.StatusBadRequest)
}
