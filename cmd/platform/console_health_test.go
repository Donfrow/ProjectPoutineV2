package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServiceHealthPlacementAndReadiness(t *testing.T) {
	gateway := healthInstance{Service: "platform-tenant", ControlV2: true, Ready: true, Profiles: []string{"report-exports"}}
	stopped := healthInstance{Service: "platform-tenant", Stopped: true, Stale: true}
	target := healthInstance{Service: "report-exports", PodUID: "first", PodName: "exports-a", ControlV2: true, Ready: true, CanRestart: true, Supervised: true}
	peer := healthInstance{Service: "report-exports", PodUID: "second", PodName: "exports-b", ControlV2: true, Ready: true}
	rows := func(role string, v healthView, instances ...healthInstance) map[string]healthService {
		t.Helper()
		result := map[string]healthService{}
		for _, s := range buildHealthServices(v, instances, role) {
			if _, ok := result[s.ID]; ok || s.Instances == nil {
				t.Fatalf("duplicate or incomplete row %s", s.ID)
			}
			result[s.ID] = s
		}
		for id := range coreRoles {
			if result[id].Name == "" {
				t.Fatalf("missing profile %s", id)
			}
		}
		if len(result) != len(coreRoles)+len(healthHosts) {
			t.Fatal("unexpected profile")
		}
		return result
	}
	active := healthView{Active: true}
	all := rows("owner", active, stopped, gateway, target, peer, healthInstance{Service: "workflow", CanRestart: true})
	if all["platform-tenant"].Status != "ready" || all["workflow"].Instances[0].CanRestart ||
		all["tenantportal"].Status != "unknown" || all["schedule"].Scope != "disabled" ||
		all["reporting"].Scope != "embedded" || !all[target.Service].Instances[0].CanRestart {
		t.Fatal("incorrect mapping or action scope")
	}
	for _, tc := range []struct {
		name, role    string
		view          healthView
		members       []healthInstance
		scope, status string
	}{
		{"no gateway", "owner", active, []healthInstance{target, peer}, "unknown", "ready"},
		{"conflict", "owner", active, []healthInstance{target, peer, gateway, {Service: "platform-tenant", Ready: true}}, "unknown", "ready"},
		{"stale gateway", "owner", active, []healthInstance{target, peer, gateway, {Service: "platform-tenant", Stale: true}}, "unknown", "ready"},
		{"archived", "owner", healthView{Active: true, Archived: true}, []healthInstance{target, peer, gateway}, "shared", "ready"},
		{"suspended", "owner", healthView{}, []healthInstance{target, peer, gateway}, "shared", "ready"},
		{"read only", "auditor", active, []healthInstance{target, peer, gateway}, "shared", "ready"},
		{"stopped", "owner", active, []healthInstance{target, gateway, {Service: target.Service, Stopped: true}}, "shared", "ready"},
		{"stale peer", "owner", active, []healthInstance{target, gateway, {Service: target.Service, Stale: true}}, "shared", "degraded"},
		{"singleton", "owner", active, []healthInstance{target, gateway}, "shared", "ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := rows(tc.role, tc.view, tc.members...)[target.Service]
			if s.Status != tc.status || s.Scope != tc.scope || s.Instances[0].CanRestart || s.Instances[0].Blocked == "" {
				t.Fatalf("unsafe scope %+v", s)
			}
		})
	}
	if healthStatus([]healthInstance{stopped}) != "unavailable" || healthStatus([]healthInstance{{Stale: true}}) != "stale" {
		t.Fatal("lost stopped or stale distinction")
	}
}

func TestLifecycleProfileScope(t *testing.T) {
	enabled := map[string]bool{"admin-history": true, "reporting": true, "live-supervision": true, "report-exports": true, "queue-position": true, "workflow-preview": true, "queue-insights": true, "delivery-health": true, "worker-health": true}
	for _, s := range buildHealthServices(healthView{}, nil, "owner") {
		for _, op := range []string{"restart", "terminate", "cancel-restart", "cancel-terminate", "kill", "stop-all"} {
			allowed := enabled[s.ID] && op != "kill" && op != "stop-all"
			cmd := healthCommand{op, s.ID, "00000000-0000-4000-b000-000000000001", "00000000-0000-4000-b000-000000000002", "00000000-0000-4000-b000-000000000003", "maintenance", "all-tenants"}
			if cmd.valid() != allowed {
				t.Fatalf("incorrect command scope %s %s", s.ID, op)
			}
		}
	}
}

func TestServiceHealthRequestBoundary(t *testing.T) {
	app := &application{system: true, origin: "https://system.invalid"}
	const tenant = "817f3343-cbed-4dff-aa23-bdbca427fb25"
	for _, bad := range []string{"query", "duplicate", "authorization", "missing", "origin", "escaped", "unsigned", "large"} {
		t.Run(bad, func(t *testing.T) {
			body := `{"action":"inspect"}`
			if bad == "large" {
				body += strings.Repeat(" ", 1024)
			}
			r := httptest.NewRequest(http.MethodPost, "/api/console/tenants/"+tenant+"/health", strings.NewReader(body))
			r.SetPathValue("id", tenant)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", app.origin)
			cookie := &http.Cookie{Name: systemCookie, Value: "invalid"}
			r.AddCookie(cookie)
			want := 403
			switch bad {
			case "query":
				r.URL.ForceQuery = true
			case "duplicate":
				r.AddCookie(cookie)
			case "authorization":
				r.Header.Set("Authorization", "Bearer fake")
			case "missing":
				r.Header.Del("Cookie")
			case "origin":
				r.Header.Add("Origin", app.origin)
			case "escaped":
				r.URL.RawPath = strings.Replace(r.URL.Path, "health", "%68ealth", 1)
			case "unsigned":
				want = 401
			case "large":
				want = 413
			}
			w := httptest.NewRecorder()
			app.consoleHealth(w, r)
			if w.Code != want {
				t.Fatalf("got %d expected %d", w.Code, want)
			}
		})
	}
	for _, role := range []string{"tenant", "tenants", "telephony", "", "agent"} {
		if canInspectHealth(role) {
			t.Fatal("exposed process IDs to " + role)
		}
	}
}
