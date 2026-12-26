package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	portalHost = "acme.agent.localhost:28445"
	testTenant = "01234567-89ab-4def-8abc-0123456789ab"
	testCookie = "__Host-poutinev2=" + testTenant + ".aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testLogin  = `{"tenant":"acme","email":"test@example.test","password":"synthetic"}`
)

// A fake platform behind the real gateway, with no cluster or network calls.
type fakeTenantService struct {
	t                         *testing.T
	tenant, role              string
	denied, redirect, offline bool
	calls                     []string
}

func (f *fakeTenantService) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Helper()
	f.calls = append(f.calls, r.URL.Path)
	if r.URL.Scheme != "https" || r.URL.Host != "localhost:28443" || r.Host != "" && r.Host != "localhost:28443" {
		f.t.Fatal("unexpected upstream authority", r.URL, r.Host)
	}
	for _, key := range []string{"Forwarded", "X-Forwarded-Host", "X-Forwarded-For", "X-Forwarded-Proto", "Authorization"} {
		if r.Header.Get(key) != "" {
			f.t.Fatalf("leaked %s", key)
		}
	}
	if r.Method == "POST" && r.Header.Get("Origin") != "https://localhost:28443" {
		f.t.Error("missing upstream origin")
	}
	if f.offline {
		return nil, errors.New("private connection detail")
	}
	headers := http.Header{"Content-Type": {"application/json"}}
	status, body := 200, `{"ok":true}`
	if f.redirect {
		status = 302
		headers.Set("Location", "https://unexpected.invalid/")
	} else if f.denied {
		status, body = 401, `{"error":"inactive"}`
	} else {
		switch r.URL.Path {
		case "/":
			headers.Set("Content-Type", "text/html")
			body = `<form><input name="tenant" required></form>`
		case "/api/login", "/api/session":
			if r.URL.Path == "/api/login" {
				var dto map[string]string
				if json.NewDecoder(r.Body).Decode(&dto) != nil || dto["tenant"] != "acme" || dto["email"] != "test@example.test" || dto["password"] != "synthetic" {
					f.t.Error("incorrect login payload")
				}
				headers.Add("Set-Cookie", testCookie+"; Path=/; Secure; HttpOnly; SameSite=Strict")
			}
			body = `{"tenantSlug":"` + f.tenant + `","role":"` + f.role + `","userId":"12345678-1234-4567-8000-123456789abc","tenantId":"` + testTenant + `"}`
		case "/api/logout":
			headers.Add("Set-Cookie", "__Host-poutinev2=; Path=/; Max-Age=0; Secure; HttpOnly; SameSite=Strict")
		case "/assets/app.js", "/assets/workspace-stream.js", "/assets/whatsapp.js", "/assets/quality-feedback.js", "/assets/reports.js", "/assets/work-history.js":
			headers.Set("Content-Type", "text/javascript")
			body = "void 0;"
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/login" && r.Header.Get("Cookie") != testCookie {
			f.t.Error("incorrect upstream session cookie")
		}
	}
	return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}
func (f *fakeTenantService) execute(req *http.Request, want int) *httptest.ResponseRecorder {
	f.t.Helper()
	f.calls = nil
	p := &portal{client: &http.Client{Transport: f}}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	if w.Code != want {
		f.t.Errorf("%s %s %s: got %d want %d; upstream %v", req.Method, req.Host, req.URL.Path, w.Code, want, f.calls)
	}
	if want >= 400 {
		if strings.Contains(w.Header().Get("Set-Cookie"), testCookie) || strings.Contains(w.Body.String(), "private connection detail") || strings.Contains(w.Body.String(), testTenant) || w.Header().Get("Location") != "" {
			f.t.Error("rejection leaked a cookie, private data or redirect")
		}
	}
	return w
}
func portalRequest(host, path, body string) *http.Request {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	r.TLS = &tls.ConnectionState{ServerName: strings.Split(host, ":")[0]}
	if method == "POST" {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://"+host)
	}
	if path != "/api/login" {
		r.Header.Set("Cookie", testCookie)
	}
	return r
}
func TestDirectoryAndInsightsScope(t *testing.T) {
	for _, role := range []string{"admin", "agent", "supervisor", "quality", "reporting"} {
		f := fakeTenantService{t: t, tenant: "acme", role: role}
		for _, host := range []string{"acme.portal.localhost:28445", "acme." + role + ".localhost:28445"} {
			directory, insights := 403, 403
			if role == "admin" || role == "agent" || role == "supervisor" {
				directory = 200
			}
			if role == "admin" {
				insights = 200
			}
			for _, path := range []string{"/api/directory/contacts", "/api/directory/rows"} {
				f.execute(portalRequest(host, path, `{"action":"books"}`), directory)
				f.execute(portalRequest(host, path, ""), 403)
				f.execute(portalRequest("foreign.portal.localhost:28445", path, "{}"), 403)
				if role != "admin" {
					f.execute(portalRequest("acme.admin.localhost:28445", path, "{}"), 403)
				}
			}
			for _, name := range []string{"queue-insights", "delivery-health", "worker-health"} {
				f.execute(portalRequest(host, "/api/admin/"+name, ""), insights)
				f.execute(portalRequest(host, "/api/admin/"+name, "{}"), 403)
			}
		}
	}
}

func TestPortalHostAndPath(t *testing.T) {
	f := fakeTenantService{t: t, tenant: "acme", role: "agent"}
	for _, host := range []string{"localhost:28445", "acme.bad.localhost:28445", "acme.localhost.example:28445", "acme.agent.localhost:28443", "acme.agent.localhost.evil:28445"} {
		f.execute(portalRequest(host, "/api/agent", ""), 403)
		if len(f.calls) > 0 {
			t.Error("bad host reached platform")
		}
	}
	for _, path := range []string{"/webhooks/sms", "/api/chat", "/api/system/users", "/api/console/tenants", "/api/agent/../system/users", "/api/agent%2f..%2fsystem/users"} {
		f.execute(portalRequest(portalHost, path, ""), 403)
		if len(f.calls) > 0 {
			t.Error("unsafe path reached platform", path)
		}
	}
	r := portalRequest(portalHost, "/api/agent", "")
	r.TLS.ServerName = "other.agent.localhost"
	f.execute(r, 403)
	r.TLS = nil
	f.execute(r, 403)
	r = portalRequest(portalHost, "/api/agent/next", "{}")
	r.Header.Add("Origin", "https://other.agent.localhost:28445")
	f.execute(r, 403)
	for _, origin := range []string{"", "null", "https://other.agent.localhost:28445", "https://localhost:28443"} {
		r = portalRequest(portalHost, "/api/agent/next", "{}")
		r.Header.Set("Origin", origin)
		f.execute(r, 403)
		if len(f.calls) > 0 {
			t.Error("invalid origin reached platform")
		}
	}
}
func TestIntakeAndPresenceAuthorization(t *testing.T) {
	f := fakeTenantService{t: t, tenant: "acme", role: "agent"}
	const shared = "acme.portal.localhost:28445"
	receipt := "/api/admin/intake/" + testTenant
	f.execute(portalRequest(shared, receipt, ""), 403)
	f.execute(portalRequest(shared, "/api/agent/presence", "{}"), 200)
	f.execute(portalRequest(shared, "/api/agent/presence", ""), 403)
	f.role = "admin"
	f.execute(portalRequest(shared, receipt, ""), 200)
	f.execute(portalRequest(shared, receipt, "{}"), 403)
	f.execute(portalRequest(shared, "/api/agent/presence", "{}"), 403)
}

func TestPrivateServicePaths(t *testing.T) {
	f := fakeTenantService{t: t, tenant: "acme", role: "admin"}
	const shared = "acme.portal.localhost:28445"
	f.execute(portalRequest(shared, "/api/admin/campaigns", ""), 200)
	rehearsals := "/api/admin/workflows/" + testTenant + "/rehearsals"
	f.execute(portalRequest(shared, "/api/admin/rehearsals", ""), 200)
	f.execute(portalRequest(shared, rehearsals, "{}"), 200)
	f.execute(portalRequest(shared, rehearsals+"/"+testTenant, ""), 200)
	f.execute(portalRequest(shared, rehearsals+"/"+testTenant+"/prompt", ""), 200)
	f.execute(portalRequest(shared, rehearsals+"/"+testTenant+"/advance", "{}"), 200)
	f.execute(portalRequest(shared, rehearsals+"/"+testTenant+"/advance", ""), 403)
	f.execute(portalRequest(shared, "/api/admin/priority/"+testTenant, ""), 200)
	for _, path := range []string{"campaigns/intake", "campaigns/save", "campaigns/remove", "priority/" + testTenant} {
		f.execute(portalRequest(shared, "/api/admin/"+path, "{}"), 200)
	}
	for _, path := range []string{"interaction-log/" + testTenant, "services", "schedules", "jobs", "media-library", "media-library/" + testTenant} {
		f.execute(portalRequest(shared, "/api/admin/"+path, ""), 200)
	}
	for _, path := range []string{"schedules", "schedules/evaluate", "schedules/remove", "jobs/" + testTenant + "/retry", "media-library/upload", "media-library/assign", "media-library/remove"} {
		f.execute(portalRequest(shared, "/api/admin/"+path, "{}"), 200)
	}
	f.execute(portalRequest(shared, "/api/admin/jobs/"+testTenant+"/retry", ""), 403)
	f.execute(portalRequest(shared, "/api/admin/interaction-log/"+testTenant, "{}"), 403)
	f.role = "agent"
	f.execute(portalRequest(shared, "/api/admin/jobs", ""), 403)
	f.execute(portalRequest(shared, "/api/agent/position", "{}"), 200)
	f.execute(portalRequest(shared, rehearsals, "{}"), 403)
	for _, role := range []string{"agent", "supervisor"} {
		f.role = role
		f.execute(portalRequest(shared, "/api/"+role+"/updates/ticket", "{}"), 200)
		f.execute(portalRequest(shared, "/api/"+role+"/updates/redeem", "{}"), 200)
		f.execute(portalRequest(shared, "/api/"+role+"/updates/ticket", ""), 403)
		f.execute(portalRequest(shared, "/api/admin/campaigns", ""), 403)
	}
}

// REP-2, ACD-26. The portal validates the viewer against the current
// session before it forwards the read with its cookie.
func TestPortalHistoryReads(t *testing.T) {
	const shared = "acme.portal.localhost:28445"
	for _, tc := range []struct{ role, path string }{
		{"reporting", "/api/reporting/analysis"},
		{"reporting", "/api/reporting/records"},
		{"agent", "/api/agent/history"},
		{"supervisor", "/api/supervisor/work"},
	} {
		f := fakeTenantService{t: t, tenant: "acme", role: tc.role}
		req := portalRequest(shared, tc.path, "")
		req.Header.Set("X-Report-Tenant", testTenant)
		req.Header.Set("X-Report-User", "12345678-1234-4567-8000-123456789abc")
		f.execute(req, 200)
		if strings.Join(f.calls, ",") != "/api/session,"+tc.path {
			t.Fatal("expected session check before history read", f.calls)
		}
		req.Header.Set("X-Report-User", "different")
		f.execute(req, 401)
		f.execute(portalRequest(shared, tc.path, "{}"), 403)
		f.role = "admin"
		f.execute(portalRequest(shared, tc.path, ""), 403)
	}
}

func TestPortalWorkspaceAssetsAndActions(t *testing.T) {
	const shared = "acme.portal.localhost:28445"
	f := fakeTenantService{t: t, tenant: "acme", role: "agent"}
	for _, asset := range []string{"locale", "workspace-stream", "whatsapp", "quality-feedback", "reports", "work-history"} {
		f.execute(portalRequest(shared, "/assets/"+asset+".js", ""), 200)
	}
	for _, tc := range []struct{ role, path string }{
		{"agent", "/api/agent/quality/task"},
		{"quality", "/api/quality/evidence/task/feedback"},
		{"agent", "/api/agent/connectors/whatsapp/task/replies"},
	} {
		f.role = tc.role
		for _, payload := range []string{"", "{}"} {
			f.execute(portalRequest(shared, tc.path, payload), 200)
			if strings.Join(f.calls, ",") != "/api/session,"+tc.path {
				t.Fatal("workspace route bypassed the session gate", f.calls)
			}
		}
		f.role = "supervisor"
		f.execute(portalRequest(shared, tc.path, "{}"), 403)
	}
	f.role = "agent"
	f.execute(portalRequest(shared, "/api/agent/quality", ""), 200)
	f.execute(portalRequest(shared, "/api/agent/quality", "{}"), 403)
	f.execute(portalRequest(shared, "/api/agent/connectors/customApi/task/replies", "{}"), 403)
}

func TestPortalAuthenticatedRoutes(t *testing.T) {
	f := fakeTenantService{t: t, tenant: "acme", role: "agent"}
	for _, role := range []string{"agent", "admin", "supervisor", "reporting", "quality"} {
		f.role = role
		f.execute(portalRequest("acme."+role+".localhost:28445", "/api/session", ""), 200)
		f.execute(portalRequest("acme.portal.localhost:28445", "/api/session", ""), 200)
	}
	f.role = "agent"
	r := portalRequest(portalHost, "/api/agent/next", "{}")
	for _, name := range []string{"Forwarded", "X-Forwarded-Host", "X-Forwarded-For", "X-Forwarded-Proto", "Authorization"} {
		r.Header.Set(name, "unexpected")
		f.execute(r, 403)
		if len(f.calls) > 0 {
			t.Error("forwarded header reached platform", name)
		}
		r.Header.Del(name)
	}
	r.Header.Set("Cookie", testCookie+"; unrelated=ignored")
	f.execute(r, 200)
	if strings.Join(f.calls, ",") != "/api/session,/api/agent/next" {
		t.Error("missing session gate", f.calls)
	}
	f.execute(portalRequest(portalHost, "/api/agent", ""), 200)
	r = portalRequest(portalHost, "/api/agent", "")
	r.Header.Del("Cookie")
	f.execute(r, 401)
	r.Header.Add("Cookie", testCookie)
	r.Header.Add("Cookie", testCookie+"x")
	f.execute(r, 403)
	for _, host := range []string{"other.agent.localhost:28445", "acme.admin.localhost:28445"} {
		f.execute(portalRequest(host, "/api/agent", ""), 403)
		for _, path := range f.calls {
			if path == "/api/agent" {
				t.Error("cross-tenant/role read forwarded")
			}
		}
	}
	f.denied = true
	f.execute(portalRequest(portalHost, "/api/agent", ""), 401)
	f.denied = false
	f.offline = true
	f.execute(portalRequest(portalHost, "/api/agent", ""), 502)
	f.offline = false
	f.redirect = true
	f.execute(portalRequest(portalHost, "/api/agent", ""), 502)
}

func TestPortalLogin(t *testing.T) {
	f := fakeTenantService{t: t, tenant: "acme", role: "agent"}
	page := f.execute(portalRequest(portalHost, "/", ""), 200)
	if !strings.Contains(page.Body.String(), `name="tenant" readonly value="acme"`) {
		t.Error("tenant field not bound to host")
	}
	r := portalRequest(portalHost, "/assets/app.js", "")
	r.Header.Del("Cookie")
	f.execute(r, 200)
	f.execute(portalRequest(portalHost, "/api/login", strings.Replace(testLogin, "acme", "other", 1)), 403)
	if len(f.calls) > 0 {
		t.Error("foreign login reached platform")
	}
	w := f.execute(portalRequest(portalHost, "/api/login", testLogin), 200)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].Domain != "" || cookies[0].Path != "/" || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Error("invalid login cookie")
	}
	f.execute(portalRequest(portalHost, "/api/logout", "{}"), 200)
	f.denied = true
	f.execute(portalRequest(portalHost, "/api/login", testLogin), 401)
	f.denied = false
	for _, p := range [][2]string{{"acme", "admin"}, {"other", "agent"}} {
		f.tenant, f.role = p[0], p[1]
		f.execute(portalRequest(portalHost, "/api/login", testLogin), 403)
		if strings.Join(f.calls, ",") != "/api/login,/api/logout" {
			t.Error("mismatched login session not revoked", f.calls)
		}
	}
}
