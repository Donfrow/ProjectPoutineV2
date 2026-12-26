package main

import "testing"

// Verify the actual portal TLS host, same-origin and session checks. Only
// the upstream transport is fake. No request should reach a real listener.
func TestDialRouteScope(t *testing.T) {
	const shared = "acme.portal.localhost:28445"
	const admin = "acme.admin.localhost:28445"
	const adminCheck = "/api/admin/dial/check"
	const other = "other.agent.localhost:28445"
	f := fakeTenantService{t: t, tenant: "acme", role: "agent"}
	for _, host := range []string{shared, portalHost, admin} {
		f.execute(portalRequest(host, "/assets/dial.js", ""), 200)
		f.execute(portalRequest(host, "/assets/dial.js?v=2", ""), 403)
	}
	for _, path := range []string{"/api/agent/dial/check", "/api/agent/dial/manual", "/api/agent/dial/transfer"} {
		for _, host := range []string{shared, portalHost} {
			f.execute(portalRequest(host, path, "{}"), 200)
			if len(f.calls) != 2 || f.calls[0] != "/api/session" || f.calls[1] != path {
				t.Fatal("missing current session check")
			}
			f.execute(portalRequest(host, path, ""), 403)
			f.execute(portalRequest(host, path+"?digits=1", "{}"), 403)
			if len(f.calls) > 0 {
				t.Fatal("query string forwarded")
			}
			r := portalRequest(host, path, "{}")
			r.Header.Set("Origin", "https://"+other)
			f.execute(r, 403)
			if len(f.calls) > 0 {
				t.Fatal("cross-origin input forwarded")
			}
		}
		f.execute(portalRequest(admin, path, "{}"), 403)
		f.execute(portalRequest(other, path, "{}"), 403)
		f.execute(portalRequest(shared, adminCheck, "{}"), 403)
		f.role = "admin"
		f.execute(portalRequest(shared, path, "{}"), 403)
		f.execute(portalRequest(shared, adminCheck, "{}"), 200)
		f.execute(portalRequest(admin, adminCheck, "{}"), 200)
		f.role = "agent"
	}
	for _, path := range []string{"/api/agent/dial/originate", "/api/agent/dial/refer", "/api/admin/dial/manual"} {
		f.execute(portalRequest(shared, path, "{}"), 403)
		if len(f.calls) > 0 {
			t.Fatal("unexpected dial endpoint")
		}
	}
}
