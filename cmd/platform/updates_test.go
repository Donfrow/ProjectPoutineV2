package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"projectpoutinev2/internal/identity"
)

func TestWorkspaceUpdateCapability(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		app := application{updatesEnabled: enabled}
		for _, role := range []string{"agent", "supervisor", "admin", "quality", "reporting"} {
			principal := identity.Session{Role: role, TenantID: "tenant", UserID: "user"}
			data, err := json.Marshal(app.workspaceSession(principal))
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if json.Unmarshal(data, &fields) != nil || fields["role"] != role || fields["userId"] != "user" || fields["tenantId"] != "tenant" {
				t.Fatal("session identity changed")
			}
			want := enabled && (role == "agent" || role == "supervisor")
			value, has := fields["workspaceUpdates"]
			if has != want || has && value != true {
				t.Errorf("unexpected update capability for role %s and enabled=%v", role, enabled)
			}
		}
	}
}

func TestWorkspaceUpdateBoundary(t *testing.T) {
	for _, tc := range []struct {
		system, enabled              bool
		method, path, cookie, origin string
		want                         int
	}{
		{false, false, "POST", "agent/updates/ticket", "", "https://gateway", 404},
		{true, true, "POST", "agent/updates/ticket", "", "https://gateway", 404},
		{false, true, "GET", "agent/updates/redeem", "", "https://gateway", 405},
		{false, true, "POST", "supervisor/updates/ticket", "", "https://wrong", 403},
		{false, true, "POST", "agent/updates/ticket", "", "https://gateway", 401},
		{false, true, "POST", "supervisor/updates/redeem", sessionCookie + "=a; " + sessionCookie + "=b", "https://gateway", 401},
		{false, true, "POST", "admin/updates/ticket", "", "https://gateway", 404},
		{false, true, "POST", "agent/updates/redeem?ticket=bad", "", "https://gateway", 404},
	} {
		app := &application{system: tc.system, updatesEnabled: tc.enabled, host: "gateway", origin: "https://gateway"}
		req := httptest.NewRequest(tc.method, app.origin+"/api/"+tc.path, strings.NewReader("{}"))
		req.Header.Set("Origin", tc.origin)
		if tc.cookie != "" {
			req.Header.Set("Cookie", tc.cookie)
		}
		recorder := httptest.NewRecorder()
		app.routes().ServeHTTP(recorder, req)
		if recorder.Code != tc.want || recorder.Header().Get("Cache-Control") != "no-store" || strings.Contains(recorder.Body.String(), "ticket=bad") {
			t.Errorf("unexpected response for %s %s, status %d", tc.method, tc.path, recorder.Code)
		}
	}
}

func TestWorkspaceUpdateErrorsAreRedacted(t *testing.T) {
	reply := httptest.NewRecorder()
	updateError(reply, identity.ErrTicket)
	if reply.Code != http.StatusForbidden || strings.Contains(reply.Body.String(), identity.ErrTicket.Error()) {
		t.Fatal("ticket details leaked")
	}
}
