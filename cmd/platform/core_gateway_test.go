package main

import (
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/reportwire"
)

// TOP-2, INV-1. No opt-in means the original tenant handler remains authoritative.
func TestCoreSelection(t *testing.T) {
	g, err := newCoreGateway("", "", true, true)
	if g != nil || err != nil {
		t.Fatal("embedded default changed")
	}
	for _, s := range []string{"tenant", "REPORTING", "task-initiator,", "reporting, reporting", "agent-presence,agent-presence", "https://other", "admin-history", "live-supervision", "reporting"} {
		if _, err := parseCoreServices(s, true, true); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	if _, err := newCoreGateway("reporting", t.TempDir(), false, false); err == nil {
		t.Fatal("missing TLS accepted")
	}
	if got, err := parseCoreServices("task-initiator,agent-presence", true, true); err != nil || len(got) != 2 {
		t.Fatal(err)
	}
	name := coreHost("platform-tenant")
	for _, names := range [][]string{nil, {"*.projectpoutine-v2.svc.cluster.local"}, {name, coreHost("reporting")}, {coreHost("reporting")}} {
		if corePeer(&x509.Certificate{DNSNames: names, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, name, x509.ExtKeyUsageClientAuth) {
			t.Errorf("accepted %q", names)
		}
	}
}

func TestCoreBusinessRoutes(t *testing.T) {
	patterns := map[string][]string{
		"directory":        {"POST /api/directory/rows", "POST /api/directory/contacts"},
		"workflow-preview": {"GET /api/admin/workflows/catalog", "POST /api/admin/workflows/preview"},
		"queue-insights":   {"GET /api/admin/queue-insights"},
		"delivery-health":  {"GET /api/admin/delivery-health"},
		"worker-health":    {"GET /api/admin/worker-health"},
		"task-initiator":   {"POST /api/admin/interactions", "GET /api/admin/intake/id"},
		"agent-presence":   {"POST /api/agent/availability", "POST /api/agent/presence"},
		"admin-history":    {"GET /api/admin/history"},
		"live-supervision": {"GET /api/supervisor", "GET /api/supervisor/work"},
		"reporting":        {"GET /api/reporting", "GET /api/reporting/analysis", "GET /api/reporting/records"},
		"report-exports":   {"POST /api/reporting/exports", "GET /api/reporting/exports/ABCDEFGHIJKLMNOPQRSTUVWXYZ"},
		"interaction-log":  {"GET /api/admin/interaction-log/id"},
		"queue-position":   {"POST /api/agent/position"},
		"schedule":         {"GET /api/admin/schedules", "POST /api/admin/schedules", "POST /api/admin/schedules/evaluate", "POST /api/admin/schedules/remove"},
		"worker-pool":      {"GET /api/admin/jobs", "POST /api/admin/jobs/id/retry"},
		"media-library":    {"GET /api/admin/media-library", "GET /api/admin/media-library/id", "POST /api/admin/media-library/upload", "POST /api/admin/media-library/assign", "POST /api/admin/media-library/remove"},
	}
	if len(coreRoles) != len(patterns) {
		t.Fatal("unexpected profile count")
	}
	for mode := range coreRoles {
		mux := http.NewServeMux()
		app := &application{}
		app.coreRoutes(mux, mode)
		for target, paths := range patterns {
			for _, spec := range paths {
				method, path, _ := strings.Cut(spec, " ")
				req := httptest.NewRequest(method, path, nil)
				_, pattern := mux.Handler(req)
				if (pattern != "") != (target == mode) {
					t.Errorf("%s: %s -> %s", mode, spec, pattern)
				}
				if mode != target {
					continue
				}
				if method == "GET" {
					denied := httptest.NewRecorder()
					mux.ServeHTTP(denied, httptest.NewRequest("HEAD", path, nil))
					if denied.Code != 405 {
						t.Errorf("HEAD %s returned %d", path, denied.Code)
					}
				} else {
					req.Header.Set("Content-Type", "application/json")
					req.Header.Add("Origin", "https://tenant")
					req.Header.Add("Origin", "https://other")
					denied := httptest.NewRecorder()
					mux.ServeHTTP(denied, req)
					if denied.Code != 403 {
						t.Errorf("ambiguous Origin %s returned %d", path, denied.Code)
					}
					req.Header.Set("Origin", "https://tenant")
				}
				req.Header.Add("Cookie", sessionCookie+"=first")
				req.Header.Add("Cookie", sessionCookie+"=second")
				denied := httptest.NewRecorder()
				mux.ServeHTTP(denied, req)
				if denied.Code != 401 {
					t.Errorf("ambiguous cookie %s returned %d", path, denied.Code)
				}
			}
		}
	}
}

type coreTrip func(*http.Request) (*http.Response, error)

func TestCoreExportBoundary(t *testing.T) {
	const id = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	const claim = reportwire.Path + "/" + id
	const ticket = `{"id":"` + id + `"}`
	from, to, err := operations.CivilRange("2026-11-01", "2026-11-02", "America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	report := operations.Report{Version: "3.44.1", From: from, To: to, Zone: "America/New_York", AsOf: to,
		Queues: []operations.QueueReport{{Name: "=Risk, Sales"}}, Daily: []operations.DayReport{{Date: "2026-11-01"}}}
	data, err := report.DailyCSV(report.Zone)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode, path, body string
		status, want     int
	}{
		{"report-exports", reportwire.Path, ticket, 201, 201},
		{"report-exports", reportwire.Path, "{}", 201, 503},
		{"report-exports", claim, string(data), 200, 200},
		{"report-exports", claim, "invalid", 200, 503},
		{"report-exports", claim + "?other=1", string(data), 200, 403},
		{"report-exports", claim, `{"error":"expired"}`, 404, 404},
		{"reporting", "/api/reporting", string(data), 200, 503},
	} {
		method := "GET"
		if tc.path == reportwire.Path {
			method = "POST"
		}
		req := httptest.NewRequest(method, tc.path, nil)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", sessionCookie+"=abc")
		w := httptest.NewRecorder()
		calls := 0
		forwardCore(w, req, tc.mode, coreTrip(func(out *http.Request) (*http.Response, error) {
			calls++
			if tc.mode == "report-exports" && (out.Body == nil || out.GetBody != nil || out.Header.Get("Cookie") != sessionCookie+"=abc" || out.URL.Host != coreHost(tc.mode)+":8443") {
				t.Fatal("wrong host, cookie or replayable request")
			}
			h := http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}, "Set-Cookie": {"secret=1"}}
			if tc.status == 200 {
				h.Set("Content-Type", reportwire.ContentType)
				h.Set("Content-Disposition", reportwire.Disposition)
				h.Set("Cache-Control", "private, no-store")
			}
			return &http.Response{StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		}))
		if w.Code != tc.want || calls > 1 || (tc.want == 403) != (calls == 0) || w.Header().Get("Set-Cookie") != "" || tc.want == tc.status && w.Body.String() != tc.body {
			t.Errorf("%s status %d, got %d want %d, attempts %d", tc.mode, tc.status, w.Code, tc.want, calls)
		}
	}
}

func (f coreTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCoreForwarding(t *testing.T) {
	const location = "/api/admin/intake/12345678-1111-2222-3333-444444444444"
	for _, tc := range []struct {
		upstream, want    int
		payload, redirect string
	}{
		{201, 201, "{}", location}, {202, 202, "{}", location}, {429, 429, "{}", ""}, {409, 409, "{}", ""},
		{302, 503, "{}", "https://other"}, {201, 503, "{}", "https://other"}, {200, 503, "broken", ""},
		{0, 503, "", ""}, {200, 503, strings.Repeat(" ", coreResponseLimit) + "{}", ""},
	} {
		r := httptest.NewRequest("POST", "https://tenant/api/admin/interactions", strings.NewReader("{}"))
		r.Header.Set("Cookie", "secret=private; "+sessionCookie+"=ticket")
		r.Header.Set("Content-Type", "application/json")
		for _, key := range []string{"Authorization", "Origin", "X-Tenant", "Forwarded", "Idempotency-Key"} {
			r.Header.Set(key, "secret")
		}
		calls := 0
		trip := coreTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.String() != "https://task-initiator.projectpoutine-v2.svc.cluster.local:8443/api/admin/interactions" ||
				req.Header.Get("Origin") != "https://"+req.URL.Host || req.Header.Get("Cookie") != sessionCookie+"=ticket" ||
				req.Header.Get("Content-Type") != "application/json" || len(req.Header) != 3 || req.GetBody != nil {
				t.Fatal("unsafe forwarded request")
			}
			if tc.upstream == 0 {
				return nil, errors.New("secret")
			}
			h := http.Header{}
			h.Set("Content-Type", "application/json")
			h.Set("Location", tc.redirect)
			h.Set("Retry-After", "30")
			h.Set("Set-Cookie", "secret")
			h.Set("X-Internal", "secret")
			return &http.Response{StatusCode: tc.upstream, Header: h, Body: io.NopCloser(strings.NewReader(tc.payload))}, nil
		})
		w := httptest.NewRecorder()
		forwardCore(w, r, "task-initiator", trip)
		if calls != 1 || w.Code != tc.want || strings.Contains(w.Body.String(), "secret") || w.Header().Get("Set-Cookie") != "" || w.Header().Get("X-Internal") != "" {
			t.Fatalf("upstream %d: calls %d status %d", tc.upstream, calls, w.Code)
		}
		if (w.Header().Get("Retry-After") == "30") != (tc.want == 429) || (w.Header().Get("Location") == location) != (tc.want == 201 || tc.want == 202) {
			t.Fatal("invalid response headers")
		}
	}
}

func TestCoreLimits(t *testing.T) {
	for _, tc := range []struct {
		mode, path string
		size, want int
	}{
		{"media-library", "/api/admin/media-library/upload", 16385, 200},
		{"media-library", "/api/admin/media-library/upload", 2<<20 + 1, 413},
		{"media-library", "/api/admin/media-library/assign", 16385, 413},
		{"schedule", "/api/admin/media-library/upload", 16385, 413},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", tc.path, strings.NewReader(strings.Repeat("x", tc.size)))
		forwardCore(w, r, tc.mode, coreTrip(func(req *http.Request) (*http.Response, error) {
			if tc.want == 413 || req.ContentLength != int64(tc.size) {
				t.Fatal("incorrect upload boundary")
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}))
		if w.Code != tc.want {
			t.Fatalf("%s returned %d", tc.path, w.Code)
		}
	}
	if coreBudget("queue-position") >= 3*time.Second {
		t.Fatal("position request exceeds workspace budget")
	}
	if coreBudget("agent-presence") >= 4*time.Second || coreBudget("live-supervision") >= 4*time.Second || coreBudget("reporting") >= 10*time.Second {
		t.Fatal("gateway exceeds browser budget")
	}
	r := httptest.NewRequest("POST", "/api/agent/availability", strings.NewReader(strings.Repeat("a", 16385)))
	w := httptest.NewRecorder()
	forwardCore(w, r, "agent-presence", coreTrip(func(*http.Request) (*http.Response, error) { t.Fatal("oversize reached core"); return nil, nil }))
	if w.Code != 413 {
		t.Fatal(w.Code)
	}
}
