package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConsoleStationScope(t *testing.T) {
	const id = "f0000000-2222-4321-9999-3456789abcde"
	path := "/api/console/tenants/" + id + "/stations"
	for _, system := range []bool{false, true} {
		app := &application{system: system, host: "localhost:28443"}
		if system {
			app.host = "127.0.0.1:28444"
		}
		app.origin = "https://" + app.host
		handler := app.routes()
		for method, url := range map[string]string{"GET": path, "POST": path + "/" + id + "/release"} {
			for _, ambiguous := range []bool{false, true} {
				req := httptest.NewRequest(method, app.origin+url, nil)
				req.Header.Set("Origin", app.origin)
				want := http.StatusNotFound
				if system {
					want = http.StatusUnauthorized
				}
				if ambiguous {
					req.AddCookie(&http.Cookie{Name: systemCookie, Value: "aaa"})
					req.AddCookie(&http.Cookie{Name: systemCookie, Value: "bbb"})
					if system {
						want = http.StatusForbidden
					}
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Code != want {
					t.Fatalf("system=%v method=%s ambiguous=%v status=%d, want %d", system, method, ambiguous, w.Code, want)
				}
			}
		}
	}
}

func TestConsoleStationFilters(t *testing.T) {
	const key = "s00000000-2222-4321-9999-3456789abcde"
	const q = "q=+Alex%2BTest+&registration=registered"
	filter, ok := parseStationFilter("a", q)
	if !ok || filter.search != "Alex+Test" || filter.registration != "registered" {
		t.Fatal("lost search terms")
	}
	cursor := filter.cursor(key)
	current, ok := parseStationFilter("a", q+"&after="+cursor)
	if !ok || current.after != key {
		t.Fatal("first page cursor rejected")
	}
	if _, ok := parseStationFilter("b", q+"&after="+cursor); ok {
		t.Fatal("cross-tenant cursor")
	}
	for _, bad := range []string{
		"q=hello&q=bye", "q=" + strings.Repeat("a", 121), "q=%00", "q=%ff", "q=%", "registration=stale",
		"after=", "after=abc", "after=" + cursor, q + "&after=" + filter.cursor("x"+key[1:]),
		"q=foo&registration=registered&after=" + cursor, "q=Alex%2BTest&registration=unknown&after=" + cursor,
		"tenant_id=other", "limit=10000",
	} {
		if _, ok := parseStationFilter("a", bad); ok {
			t.Errorf("accepted invalid filter %q", bad)
		}
	}
}

func TestConsoleStationsExpireAtDatabaseTime(t *testing.T) {
	now := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	deadline := now.Format(time.RFC3339Nano)
	future := now.Add(time.Second).Format(time.RFC3339Nano)
	page := stationPage{AsOf: now, Items: []consoleStation{
		{Registration: "registered", RegistrationExpiresAt: deadline, LeaseExpiresAt: future, LeaseGeneration: "g", CanRelease: true},
		{Registration: "unregistered", RegistrationExpiresAt: future, LeaseExpiresAt: deadline, LeaseGeneration: "g", CanRelease: true},
		{Registration: "unregistered", RegistrationExpiresAt: "", LeaseGeneration: "g", CanRelease: true},
	}}
	page.expire()
	a, b, c := page.Items[0], page.Items[1], page.Items[2]
	if a.Registration != "unknown" || !a.CanRelease || a.LeaseGeneration != "g" {
		t.Fatal("stale registration changed the current lease")
	}
	if b.Registration != "unregistered" || b.CanRelease || b.LeaseGeneration != "" || b.LeaseExpiresAt != "" {
		t.Fatal("stale lease or lost current absence evidence")
	}
	if c.Registration != "unknown" || c.CanRelease || c.LeaseGeneration != "" {
		t.Fatal("missing validity deadline must fail closed")
	}
}
