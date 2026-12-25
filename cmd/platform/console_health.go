package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"projectpoutinev2/internal/servicehealth"
)

// OPC-6, TOP-2. These are the only service identities accepted from the
// reporter registry. The caller can select a tenant, never a database or host.
var healthHosts = []struct{ id, name, probe string }{
	{"platform-tenant", "Tenant gateway", "Database connections for the tenant application."},
	{"platform-system", "System Admin", "Operator database connectivity."},
	{"taskrouter", "Task Router", "Routing store and Redis matcher."},
	{"events-relay", "Event relay", "Broker and event database connectivity."},
	{"events-projector", "History projector", "Broker and projection database connectivity."},
	{"tenantadmin", "Tenant setup", "Tenant setup database connectivity."},
	{"workflow", "Workflow validator", "Validator process liveness."},
	{"tenantportal", "Tenant portal", "Portal availability needs an independent host check."},
	{"voicewatch", "Voice observer", "Use the switch and media checks to verify voice readiness."},
	{"callbackservice", "Callback delivery", "Requires separate station and delivery qualification."},
}

var healthProfiles = []struct{ id, name string }{
	{"task-initiator", "Task Initiator"}, {"agent-presence", "Agent presence"},
	{"admin-history", "Admin history"}, {"live-supervision", "Live supervision"},
	{"reporting", "Reporting"}, {"report-exports", "Report exports"},
	{"queue-position", "Queue position"}, {"interaction-log", "Interaction log"},
	{"schedule", "Schedules"}, {"worker-pool", "Worker pool"}, {"media-library", "Media library"},
	{"directory", "Contacts and data tables"}, {"workflow-preview", "Workflow preview"},
	{"queue-insights", "Queue insights"}, {"delivery-health", "Delivery health"}, {"worker-health", "Worker health"},
}

type healthInstance struct {
	CanTerminate bool      `json:"canTerminate"`
	ControlV2    bool      `json:"controlV2"`
	Service      string    `json:"service"`
	PodUID       string    `json:"podUid"`
	BootID       string    `json:"bootId"`
	PodName      string    `json:"podName"`
	PID          int       `json:"pid"`
	Ready        bool      `json:"ready"`
	Stopped      bool      `json:"stopped"`
	Profiles     []string  `json:"profiles"`
	Supervised   bool      `json:"supervised"`
	LastSeen     time.Time `json:"lastSeen"`
	StartedAt    time.Time `json:"startedAt"`
	Stale        bool      `json:"stale"`
	CanRestart   bool      `json:"canRestart"`
	Blocked      string    `json:"blocked"`
}

type healthEvent struct {
	Operation string    `json:"operation,omitempty"`
	Service   string    `json:"service"`
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	PodUID    string    `json:"podUid"`
	BootID    string    `json:"bootId"`
	Actor     string    `json:"actor,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	RequestID string    `json:"requestId,omitempty"`
}

type healthReceipt struct {
	Operation string    `json:"operation"`
	Reason    string    `json:"reason"`
	BootID    string    `json:"bootId"`
	CanCancel bool      `json:"canCancel"`
	RequestID string    `json:"requestId"`
	Status    string    `json:"status"`
	Service   string    `json:"service"`
	PodUID    string    `json:"podUid"`
	At        time.Time `json:"at"`
}

type healthService struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Scope     string           `json:"scope"`
	Status    string           `json:"status"`
	Summary   string           `json:"summary"`
	Instances []healthInstance `json:"instances"`
}

type healthView struct {
	Pending    []healthReceipt `json:"pending"`
	TenantID   string          `json:"tenantId"`
	ObservedAt time.Time       `json:"observedAt"`
	Active     bool            `json:"active"`
	Archived   bool            `json:"archived"`
	Quality    *bool           `json:"quality"`
	Channels   []string        `json:"channels"`
	WorkClear  bool            `json:"workClear"`
	Services   []healthService `json:"services"`
	Events     []healthEvent   `json:"events"`
	Receipt    *healthReceipt  `json:"receipt,omitempty"`
}

type healthCommand struct {
	Action    string `json:"action"`
	Service   string `json:"service"`
	PodUID    string `json:"podUid"`
	BootID    string `json:"bootId"`
	RequestID string `json:"requestId"`
	Reason    string `json:"reason"`
	Impact    string `json:"impact"`
}

func (in healthCommand) valid() bool {
	if in.Action == "inspect" {
		return in == (healthCommand{Action: "inspect"})
	}
	switch in.Action {
	case "restart", "terminate", "cancel-restart", "cancel-terminate":
	default:
		return false
	}
	return servicehealth.Controllable(in.Service) && in.Impact == "all-tenants" &&
		ids(in.PodUID, in.BootID, in.RequestID) && (in.Reason == "maintenance" || in.Reason == "diagnostics" || in.Reason == "recovery")
}

func canInspectHealth(role string) bool { return role == "owner" || role == "auditor" }

func (app *application) consoleHealth(w http.ResponseWriter, r *http.Request) {
	tenant := r.PathValue("id")
	if !ids(tenant) || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path ||
		len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != app.origin ||
		len(r.CookiesNamed(systemCookie)) != 1 || len(r.Header.Values("Authorization")) != 0 {
		writeError(w, errAccess)
		return
	}
	var in healthCommand
	if !decodeBounded(w, r, &in, 1024) {
		return
	}
	a, ok := app.requireSystemAccount(w, r, false)
	if !ok {
		return
	}
	if !canInspectHealth(a.Role) {
		writeError(w, errAccess)
		return
	}
	if in.Action != "inspect" && a.Role != "owner" {
		writeError(w, errAccess)
		return
	}
	if !in.valid() {
		writeError(w, errInput)
		return
	}

	// Never interpolate a target identifier. A single database call checks
	// current permissions, records the decision and reads a coherent snapshot.
	var raw []byte
	err := app.systemAccounts.db.QueryRowContext(r.Context(),
		`SELECT v2_health.console_v2($1,$2,$3,$4,$5,nullif($6,'')::uuid,nullif($7,'')::uuid,nullif($8,'')::uuid,$9,$10)`,
		tenant, a.Username, a.revision, in.Action, in.Service, in.PodUID, in.BootID, in.RequestID, in.Reason, in.Impact).Scan(&raw)
	var data struct {
		healthView
		Instances []healthInstance `json:"instances"`
	}
	if err == nil && len(raw) == 0 {
		write(w, 409, map[string]string{"error": "Access, tenant state or instance eligibility changed. Refresh service health."})
		return
	}
	if err != nil || json.Unmarshal(raw, &data) != nil || data.ObservedAt.IsZero() || data.Instances == nil || data.Events == nil {
		write(w, 503, map[string]string{"error": "Service health is unavailable. Check the monitoring database and migration before trying again."})
		return
	}
	data.TenantID = tenant
	data.Services = buildHealthServices(data.healthView, data.Instances, a.Role)
	write(w, 200, data.healthView)
}

func healthStatus(instances []healthInstance) string {
	live, ready, current := 0, 0, 0
	for _, inst := range instances {
		if inst.Stopped {
			continue
		}
		current++
		if !inst.Stale {
			live++
			if inst.Ready {
				ready++
			}
		}
	}
	switch {
	case len(instances) == 0:
		return "unknown"
	case current == 0:
		return "unavailable"
	case live == 0:
		return "stale"
	case ready == 0:
		return "unavailable"
	case ready != current:
		return "degraded"
	default:
		return "ready"
	}
}

func buildHealthServices(v healthView, instances []healthInstance, role string) []healthService {
	byName := make(map[string][]healthInstance)
	for _, inst := range instances {
		if !servicehealth.Controllable(inst.Service) || !inst.ControlV2 || inst.Stopped {
			inst.CanRestart, inst.CanTerminate = false, false
		}
		byName[inst.Service] = append(byName[inst.Service], inst)
	}
	var result []healthService
	makeRow := func(id, name, summary string) healthService {
		rows := byName[id]
		if rows == nil {
			rows = []healthInstance{}
		}
		return healthService{id, name, "shared", healthStatus(rows), summary, rows}
	}
	for _, host := range healthHosts {
		row := makeRow(host.id, host.name, host.probe)
		if len(row.Instances) == 0 {
			row.Summary += " No runtime report received."
		}
		if host.id == "taskrouter" {
			if v.WorkClear {
				row.Summary += " No outstanding tenant work."
			} else {
				row.Summary += " Check pending intake and open tenant work."
			}
		}
		result = append(result, row)
	}
	// Absent telemetry is not evidence that an embedded fallback is active.
	gateways := slices.DeleteFunc(slices.Clone(byName["platform-tenant"]), func(g healthInstance) bool { return g.Stopped })
	mapped := len(gateways) > 0
	upgraded := mapped
	for _, g := range gateways {
		upgraded = upgraded && g.ControlV2
		if g.Stale || !g.Ready || !slices.Equal(g.Profiles, gateways[0].Profiles) {
			mapped = false
		}
	}
	for _, profile := range healthProfiles {
		row := makeRow(profile.id, profile.name, "Routed through the shared private service.")
		switch {
		case !mapped:
			row.Scope = "unknown"
			row.Summary = "No consistent, ready gateway configuration. Any process status shown is independent of routing."
		case slices.Contains(gateways[0].Profiles, profile.id):
			if len(row.Instances) == 0 {
				row.Summary += " No runtime report received."
			}
		case privateServices[profile.id].role != "":
			row.Scope, row.Status, row.Summary = "disabled", "disabled", "This profile is off in the tenant gateway."
		case profile.id == "directory":
			row.Scope, row.Status, row.Summary = "unknown", "unknown", "No private directory selected. Check the gateway for optional embedded directory access."
		default:
			row.Scope, row.Status, row.Summary = "embedded", "unknown", "Runs inside the tenant gateway. Check gateway health. No separate process probe."
		}
		for n := range row.Instances {
			i := &row.Instances[n]
			if role != "owner" || !v.Active || v.Archived || row.Scope != "shared" || !upgraded || !i.ControlV2 || !servicehealth.Controllable(i.Service) ||
				!i.Supervised || i.Stale || !i.Ready || !slices.ContainsFunc(row.Instances, func(peer healthInstance) bool {
				return peer.ControlV2 && !peer.Stopped && !peer.Stale && peer.Ready && peer.PodUID != i.PodUID && peer.PodName != i.PodName
			}) {
				i.CanRestart, i.CanTerminate = false, false
				if i.Blocked == "" {
					i.Blocked = "A full administrator, active tenant and verified redundant service are required."
				}
			}
		}
		result = append(result, row)
	}
	return result
}
