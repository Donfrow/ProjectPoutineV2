package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminProfileValidation(t *testing.T) {
	valid := adminProfile{"Éva", "D’Arcy", "eva+admin@example.test"}
	p, ok := normalizedAdminProfile(" Éva ", "D’Arcy", " Eva+ADMIN@EXAMPLE.TEST ")
	if !ok || p != valid {
		t.Fatalf("normalization: %#v", p)
	}
	if _, ok := normalizedAdminProfile(strings.Repeat("命", 80), "王", valid.email); !ok {
		t.Fatal("80 Unicode letters rejected")
	}
	for _, name := range []string{"", "  ", "A\nB", strings.Repeat("王", 81), "\u200b"} {
		if _, ok := normalizedAdminProfile(name, valid.last, valid.email); ok {
			t.Errorf("accepted first name %q", name)
		}
		if _, ok := normalizedAdminProfile(valid.first, name, valid.email); ok {
			t.Errorf("accepted last name %q", name)
		}
	}
	for _, address := range []string{"", "bad@", "a@b", "a@-host.org", "name <a@b.test>", "a b@host.test", "a@host..test", "a@host.test\nbad", "a@host_name.test", "é@example.test", strings.Repeat("a", 65) + "@host.test", "a@" + strings.Repeat("x", 64) + ".test", "a@" + strings.Repeat("abc.", 64) + "test"} {
		if _, ok := normalizedAdminProfile(valid.first, valid.last, address); ok {
			t.Errorf("accepted %q", address)
		}
	}
}

func TestAdminProfileEndpointBoundary(t *testing.T) {
	for _, tc := range []struct {
		system       bool
		host, origin string
		status       int
	}{
		{true, "127.0.0.1:28444", "https://127.0.0.1:28444", 401},
		{true, "127.0.0.1:28444", "https://localhost:28443", 403},
		{false, "localhost:28443", "https://localhost:28443", 404},
	} {
		app := &application{system: tc.system, host: tc.host, origin: "https://" + tc.host, token: strings.Repeat("a", 64)}
		r := httptest.NewRequest("POST", app.origin+"/api/system/profile", strings.NewReader("{}"))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Authorization", "Bearer "+app.token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.routes().ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("host %q origin %q: got %d want %d", tc.host, tc.origin, w.Code, tc.status)
		}
	}
	for _, role := range []string{"tenants", "telephony", "auditor", ""} {
		if consoleAllowed(role, "accounts") {
			t.Errorf("account edit available to %q", role)
		}
	}
	if !consoleAllowed("owner", "accounts") {
		t.Fatal("owner access unavailable")
	}
}
