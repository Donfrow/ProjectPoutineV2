package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"projectpoutinev2/internal/reportwire"
)

type exportTransport func(*http.Request) (*http.Response, error)

func (f exportTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPortalReportViewer(t *testing.T) {
	f := fakeTenantService{t: t, tenant: "acme", role: "reporting"}
	r := portalRequest("acme.reporting.localhost:28445", "/api/reporting", "")
	r.Header.Set("X-Report-Tenant", testTenant)
	f.execute(r, 401)
	r.Header.Set("X-Report-User", "different")
	f.execute(r, 401)
	if len(f.calls) != 1 || f.calls[0] != "/api/session" {
		t.Fatal("stale tab loaded report data")
	}
	r.Header.Set("X-Report-User", "12345678-1234-4567-8000-123456789abc")
	f.execute(r, 200)
	r.Header.Add("X-Report-Tenant", testTenant)
	f.execute(r, 401)
	for _, path := range []string{"/api/reporting/callback-queues", "/api/reporting/callbacks"} {
		r.URL.Path = path
		f.execute(r, 401)
	}
}

func TestPortalReportExports(t *testing.T) {
	const host = "acme.reporting.localhost:28445"
	const id = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	const issue = reportwire.Path
	const claim = issue + "/" + id
	const input = `{"from":"2026-12-24","to":"2026-12-25","zone":"UTC"}`
	const ticket = `{"id":"` + id + `"}`
	csv := strings.Join(reportwire.CSVHeader(false), ",") + "\r\n3.44.1,UTC,2026-12-24T00:00:00Z,2026-12-25T00:00:00Z,2026-12-25T05:23:00Z,Tenant,,3,2,3,0,0,2,0,0,\r\n"
	f := fakeTenantService{t: t, tenant: "acme", role: "reporting"}
	for _, path := range []string{claim + "?download=1", issue + "//" + id, issue + "/%41" + id[1:], issue + "/../exports/" + id, issue + "/abc", claim + "/"} {
		f.execute(portalRequest(host, path, ""), 403)
		if len(f.calls) != 0 {
			t.Fatal("ambiguous path reached upstream")
		}
	}
	for key, value := range map[string]string{"Range": "bytes=0-1", "If-Modified-Since": "", "Sec-Purpose": "prefetch", "Cookie": testCookie} {
		r := portalRequest(host, claim, "")
		r.Header.Add(key, value)
		f.execute(r, 403)
		if len(f.calls) != 0 {
			t.Fatalf("%s reached upstream", key)
		}
	}
	r := portalRequest(host, claim, "")
	r.Method = "HEAD"
	f.execute(r, 403)
	r = portalRequest(host, claim, "{}")
	r.Method = "GET"
	f.execute(r, 403)
	f.execute(portalRequest(host, issue, strings.Repeat("x", 1+16<<10)), 413)
	f.role = "agent"
	f.execute(portalRequest(host, claim, ""), 403)
	f.role = "reporting"
	for _, tc := range []struct {
		path, body   string
		status, want int
	}{
		{issue, ticket, 201, 201}, {issue, "{}", 201, 502}, {claim, csv, 200, 200}, {claim, csv + "bad", 200, 502},
		{claim, "", 307, 502}, {claim, `{"error":"expired"}`, 404, 404}, {claim, strings.Repeat("x", 1+reportwire.MaxCSVBytes), 200, 502},
	} {
		calls := 0
		f.calls = nil
		p := portal{client: &http.Client{Transport: exportTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/api/session" {
				return f.RoundTrip(req)
			}
			calls++
			if len(f.calls) != 1 || req.URL.Path != tc.path || req.Header.Get("Cookie") != testCookie || req.GetBody != nil || req.Body == nil || req.Header.Get("Accept-Encoding") != "identity" {
				t.Fatal("unguarded or replayable export request")
			}
			h := http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}, "Set-Cookie": {"secret=1"}}
			if tc.status == 200 {
				h.Set("Content-Type", reportwire.ContentType)
				h.Set("Content-Disposition", reportwire.Disposition)
				h.Set("Cache-Control", "private, no-store")
			}
			if tc.status == 307 {
				h.Set("Location", "https://unexpected.invalid/")
			}
			return &http.Response{StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(tc.body)), Request: req}, nil
		})}}
		w := httptest.NewRecorder()
		body := ""
		if tc.path == issue {
			body = input
		}
		p.ServeHTTP(w, portalRequest(host, tc.path, body))
		if calls != 1 || w.Code != tc.want || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "" ||
			tc.want != 502 && w.Body.String() != tc.body || tc.want == 502 && w.Body.Len() > 128 {
			t.Errorf("status %d, got %d want %d, attempts %d", tc.status, w.Code, tc.want, calls)
		}
		if tc.want == 200 && (w.Header().Get("Content-Disposition") != reportwire.Disposition || w.Header().Get("Cache-Control") != "private, no-store") {
			t.Fatal("unsafe attachment headers")
		}
	}
}
