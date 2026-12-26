package main

import "testing"

func TestPhonePortalScope(t *testing.T) {
	const endpoint = "/api/agent/phone/lease"
	f := fakeTenantService{t: t, tenant: "acme", role: "agent"}
	f.execute(portalRequest(portalHost, "/assets/phone.js", ""), 200)
	f.execute(portalRequest(portalHost, endpoint, "{}"), 200)
	if len(f.calls) != 2 || f.calls[0] != "/api/session" || f.calls[1] != endpoint {
		t.Fatal("missing phone session check")
	}
	for _, invalid := range []string{endpoint + "?holder=unknown", endpoint + "?", endpoint + "/takeover"} {
		f.execute(portalRequest(portalHost, invalid, "{}"), 403)
		if len(f.calls) > 0 {
			t.Fatal("invalid phone request reached upstream")
		}
	}
	f.execute(portalRequest(portalHost, endpoint, ""), 403)
	f.execute(portalRequest("acme.admin.localhost:28445", endpoint, "{}"), 403)
	f.execute(portalRequest("other.agent.localhost:28445", endpoint, "{}"), 403)
	f.role = "admin"
	f.execute(portalRequest("acme.portal.localhost:28445", endpoint, "{}"), 403)
}
