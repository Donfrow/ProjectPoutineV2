package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"projectpoutinev2/internal/identity"
)

type consoleTenant struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Slug         string           `json:"slug"`
	Active       bool             `json:"active"`
	WorkClear    bool             `json:"workClear"`
	Archived     bool             `json:"archived"`
	Revision     int64            `json:"revision,string"`
	Lifecycle    int64            `json:"lifecycle,string"`
	Quality      *bool            `json:"quality"`
	Channels     []string         `json:"channels"`
	Limits       map[string]int64 `json:"limits"`
	StationCount int              `json:"stationCount"`
}

type consoleTenantChange struct {
	Action    string            `json:"action"`
	Revision  *int64            `json:"revision,string"`
	Lifecycle *int64            `json:"lifecycle,string"`
	Name      string            `json:"name"`
	Quality   *bool             `json:"quality"`
	Channels  []string          `json:"channels"`
	Limits    map[string]*int64 `json:"limits"`
}

var consoleChannels = []string{"Voice", "Voicemail", "Callback", "Web chat", "SMS", "Email", "WhatsApp", "Custom API"}

func (in *consoleTenantChange) valid() bool {
	if in.Revision == nil || *in.Revision < 0 || in.Lifecycle == nil || *in.Lifecycle < 0 {
		return false
	}
	switch in.Action {
	case "suspend", "purge_sessions", "reactivate", "archive", "restore":
		return in.Name == "" && in.Quality == nil && in.Channels == nil && in.Limits == nil
	case "save":
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || len(in.Name) > 120 || strings.ContainsAny(in.Name, "\r\n\x00") || in.Quality == nil || in.Channels == nil || in.Limits == nil {
			return false
		}
		allowed := map[string]bool{}
		for _, channel := range consoleChannels {
			allowed[channel] = true
		}
		for _, channel := range in.Channels {
			if !allowed[channel] {
				return false
			}
			delete(allowed, channel)
		}
		n := 0
		for _, l := range tenantLimitCatalogue {
			if v, ok := in.Limits[l.Key]; ok {
				if v == nil || *v < l.Min || *v > l.Max {
					return false
				}
				n++
			}
		}
		return n == len(in.Limits)
	}
	return false
}

func (app *application) consoleTenantRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/console/tenants", app.consoleListTenants)
	mux.HandleFunc("POST /api/console/tenants/{id}", app.consoleChangeTenant)
}

func (app *application) consoleListTenants(w http.ResponseWriter, r *http.Request) {
	account, ok := app.requireSystemAccount(w, r, false)
	if !ok {
		return
	}
	if !consoleAllowed(account.Role, "read") {
		writeError(w, errAccess)
		return
	}
	rows, err := app.systemAccounts.db.QueryContext(r.Context(), `SELECT t.id::text,t.name,t.slug,t.active,
 coalesce(c.archived,false),coalesce(c.revision,0),v2_identity.console_lifecycle_revision(t.id),
 c.quality,coalesce(c.channels,'[]'),coalesce(c.limits,'{}'),v2_identity.console_work_clear(t.id),t.station_count
 FROM v2_identity.tenants t LEFT JOIN v2_identity.console_tenants c ON c.tenant_id=t.id ORDER BY t.slug`)
	if err != nil {
		writeError(w, err)
		return
	}
	defer rows.Close()
	tenants := []consoleTenant{}
	for rows.Next() {
		var t consoleTenant
		var channels, limits []byte
		if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.Active, &t.Archived, &t.Revision, &t.Lifecycle, &t.Quality, &channels, &limits, &t.WorkClear, &t.StationCount); err != nil {
			writeError(w, err)
			return
		}
		if err := json.Unmarshal(channels, &t.Channels); err != nil {
			writeError(w, err)
			return
		}
		if err := json.Unmarshal(limits, &t.Limits); err != nil {
			writeError(w, err)
			return
		}
		tenants = append(tenants, t)
	}
	if err := rows.Err(); err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]any{"tenants": tenants, "catalogue": tenantLimitCatalogue, "channels": consoleChannels,
		"lifecycleEnabled": app.lifecycleEnabled, "operatorServices": app.operatorServices, "serviceHealth": canInspectHealth(account.Role)})
}

func (app *application) consoleChangeTenant(w http.ResponseWriter, r *http.Request) {
	actor, ok := app.consoleAccess(w, r, "tenants")
	if !ok {
		return
	}
	id := r.PathValue("id")
	var in consoleTenantChange
	if !decode(w, r, &in) {
		return
	}
	if !uuidPattern.MatchString(id) || !in.valid() {
		writeError(w, errInput)
		return
	}
	if !app.lifecycleEnabled && in.Action != "save" {
		writeError(w, errAccess)
		return
	}
	ctx := r.Context()
	tx, err := app.systemAccounts.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, err)
		return
	}
	defer tx.Rollback()
	removed, err := applyConsoleTenant(ctx, tx, id, in)
	if identity.StationUnavailable(err) {
		write(w, 409, map[string]string{"error": "Station limit is below current usage. Refresh and increase the limit or retire unused agent accounts first."})
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		write(w, 409, map[string]string{"error": "Change unavailable. Refresh the tenant and check its status, active work and remaining sessions."})
		return
	}
	if err == nil {
		err = consoleAudit(ctx, tx, actor, "tenant."+in.Action, id, id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]any{"removed": removed, "revision": strconv.FormatInt(*in.Revision+1, 10)})
}

func applyConsoleTenant(ctx context.Context, tx *sql.Tx, id string, in consoleTenantChange) (int, error) {
	// Take the lifecycle lock before the tenant row, including for operator-only edits.
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true),pg_advisory_xact_lock(hashtextextended($1,963634))`, id); err != nil {
		return 0, err
	}
	var active, archived bool
	err := tx.QueryRowContext(ctx, `SELECT t.active,coalesce(c.archived,false)
 FROM v2_identity.tenants t LEFT JOIN v2_identity.console_tenants c ON c.tenant_id=t.id
 WHERE t.id=$1 AND coalesce(c.revision,0)=$2 AND v2_identity.console_lifecycle_revision(t.id)=$3 FOR UPDATE OF t`, id, *in.Revision, *in.Lifecycle).Scan(&active, &archived)
	if err != nil {
		return 0, err
	}
	if archived != (in.Action == "restore") || active && (in.Action == "archive" || in.Action == "restore" || in.Action == "purge_sessions") {
		return 0, sql.ErrNoRows
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO v2_identity.console_tenants(tenant_id,revision) VALUES ($1,1)
 ON CONFLICT(tenant_id) DO UPDATE SET revision=console_tenants.revision+1`, id)
	if err != nil {
		return 0, err
	}
	var removed int
	switch in.Action {
	case "save":
		if _, err = tx.ExecContext(ctx, "UPDATE v2_identity.tenants SET name=$2 WHERE id=$1", id, in.Name); err != nil {
			return 0, err
		}
		channels, _ := json.Marshal(in.Channels)
		limits, _ := json.Marshal(in.Limits)
		_, err = tx.ExecContext(ctx, `UPDATE v2_identity.console_tenants SET quality=$2,channels=$3,limits=$4 WHERE tenant_id=$1`, id, *in.Quality, string(channels), string(limits))
	case "archive", "restore":
		_, err = tx.ExecContext(ctx, "UPDATE v2_identity.console_tenants SET archived=$2 WHERE tenant_id=$1", id, in.Action == "archive")
	default:
		var revision int64
		err = tx.QueryRowContext(ctx, "SELECT revision_out,removed FROM v2_identity.lifecycle_step($1,$2,$3)", id, *in.Lifecycle, in.Action).Scan(&revision, &removed)
	}
	return removed, err
}

type tenantLimitDefinition struct {
	Area    string `json:"area"`
	Key     string `json:"key"`
	Label   string `json:"label"`
	Unit    string `json:"unit"`
	Default int64  `json:"default"`
	Min     int64  `json:"min"`
	Max     int64  `json:"max"`
}

// Operator capacity overrides precede the Appendix B application catalogue.
var tenantLimitCatalogue = []tenantLimitDefinition{
	{"Telephony and messaging", "capacity.provider", "VoIP providers", "count", 1000, 0, 10000},
	{"Telephony and messaging", "capacity.domain", "SIP domains", "count", 1000, 0, 10000},
	{"Telephony and messaging", "capacity.trunk", "SIP trunks", "count", 1000, 0, 10000},
	{"Telephony and messaging", "capacity.extension", "Extensions", "count", 10000, 0, 100000},
	{"Telephony and messaging", "capacity.station", "Agent stations", "count", 10000, 0, 100000},
	{"Telephony and messaging", "capacity.plan", "Switch dial plans", "count", 1000, 0, 10000},
	{"Telephony and messaging", "capacity.did", "DIDs", "count", 10000, 0, 100000},
	{"Telephony and messaging", "capacity.callerid", "Caller ID rules", "count", 1000, 0, 10000},
	{"Telephony and messaging", "capacity.smsprovider", "SMS providers", "count", 1000, 0, 10000},
	{"Telephony and messaging", "capacity.smsnumber", "SMS numbers", "count", 10000, 0, 100000},
	{"Custom API", "custom_api.connections", "Custom API connections", "count", 10, 0, 1000},
	{"Custom API", "custom_api.definition_bytes", "Connection definition bytes", "bytes", 65536, 1024, 262144},
	{"Custom API", "custom_api.credential_bytes", "Credential bytes", "bytes", 8192, 256, 65536},
	{"Custom API", "custom_api.webhook_bytes", "Webhook payload bytes", "bytes", 1048576, 1024, 16777216},
	{"Custom API", "custom_api.identifier_bytes", "Provider identifier bytes", "bytes", 512, 32, 4096},
	{"Custom API", "custom_api.text_characters", "Text message characters", "characters", 4096, 1, 16384},
	{"Custom API", "custom_api.history_page", "Messages per history page", "count", 200, 1, 2000},
	{"Custom API", "custom_api.history_loaded", "Messages loaded in the workspace", "count", 1000, 1, 10000},
	{"Custom API", "custom_api.stored_records", "Stored conversation records", "count", 1000000, 0, 50000000},
	{"Custom API", "custom_api.retention_days", "Conversation retention", "days", 90, 1, 3650},
	{"Custom API", "custom_api.request_bytes", "API request bytes", "bytes", 1048576, 1024, 16777216},
	{"Custom API", "custom_api.response_bytes", "API response bytes", "bytes", 65536, 1024, 1048576},
	{"Custom API", "custom_api.mapping_depth", "Mapping depth", "count", 16, 1, 64},
	{"WhatsApp", "whatsapp.connections", "WhatsApp connections", "count", 10, 0, 1000},
	{"WhatsApp", "whatsapp.credential_bytes", "Credential bytes", "bytes", 8192, 256, 65536},
	{"WhatsApp", "whatsapp.webhook_bytes", "Webhook payload bytes", "bytes", 1048576, 1024, 16777216},
	{"WhatsApp", "whatsapp.identifier_bytes", "Provider identifier bytes", "bytes", 512, 32, 4096},
	{"WhatsApp", "whatsapp.text_characters", "Text message characters", "characters", 4096, 1, 4096},
	{"WhatsApp", "whatsapp.history_page", "Messages per history page", "count", 200, 1, 2000},
	{"WhatsApp", "whatsapp.history_loaded", "Messages loaded in the workspace", "count", 1000, 1, 10000},
	{"WhatsApp", "whatsapp.stored_records", "Stored conversation records", "count", 1000000, 0, 50000000},
	{"WhatsApp", "whatsapp.retention_days", "Conversation retention", "days", 90, 1, 3650},
	{"Workflow variables", "variables.reported", "Reported variables", "count", 100, 0, 2147483647},
	{"Data Tables", "data_tables.tables", "Tables", "count", 20, 0, 2147483647},
	{"Data Tables", "data_tables.rows", "Rows per table", "count", 10000, 0, 2147483647},
	{"Data Tables", "data_tables.columns", "Columns per table", "count", 30, 0, 2147483647},
	{"Agent stickiness", "stickiness.history_days", "Customer history kept", "days", 90, 0, 365},
	{"Chat widgets", "chat.prechat_fields", "Questions before the chat", "count", 8, 0, 20},
	{"Chat widgets", "chat.prechat_label_characters", "Question label", "characters", 60, 1, 200},
	{"Chat widgets", "chat.prechat_answer_characters", "Visitor answer", "characters", 200, 1, 500},
	{"Agent buttons", "agent_buttons.buttons", "Custom buttons", "count", 50, 0, 1000},
	{"Agent buttons", "agent_buttons.banners", "Notification banners", "count", 20, 0, 200},
	{"Agent buttons", "agent_buttons.connectors", "Connectors", "count", 20, 0, 200},
	{"Agent buttons", "agent_buttons.name_characters", "Button, banner and connector name", "characters", 60, 1, 60},
	{"Agent buttons", "agent_buttons.banner_message_characters", "Banner message", "characters", 200, 1, 500},
	{"Agent buttons", "agent_buttons.banner_hours", "Banner message lifetime", "hours", 8, 1, 168},
	{"Contacts", "contacts.per_person", "Personal contacts per person", "count", 200, 0, 5000},
	{"Contacts", "contacts.shared", "Shared contacts", "count", 500, 0, 20000},
	{"Contacts", "contacts.name_characters", "Contact name and company", "characters", 80, 1, 200},
	{"Contacts", "contacts.note_characters", "Contact note", "characters", 300, 0, 2000},
	{"Contacts", "contacts.directories", "Contact directories", "count", 25, 0, 500},
	{"Call monitoring", "monitoring.per_call", "Supervisors on one call or interaction", "count", 5, 0, 20},
	{"Call monitoring", "monitoring.per_tenant", "Supervisors monitoring at once", "count", 50, 0, 500},
	{"Contacts", "contacts.per_directory", "Contacts per directory", "count", 500, 0, 20000},
	{"Contacts", "contacts.layout_directories", "Directories per layout", "count", 5, 0, 20},
	{"Layouts · library and sharing", "layouts.templates", "Layout templates", "count", 50, 0, 2147483647},
	{"Layouts · library and sharing", "layouts.templates_per_creator", "Templates per creator", "count", 100, 0, 10000},
	{"Layouts · library and sharing", "layouts.assignment_users", "People per assignment", "count", 500, 1, 5000},
	{"Layouts · library and sharing", "layouts.active_shares", "Live share links per person", "count", 20, 0, 2000},
	{"Layouts · library and sharing", "layouts.share_days", "Share link lifetime", "days", 30, 1, 365},
	{"Layouts · library and sharing", "layouts.usage_users", "People in usage report", "count", 2000, 1, 2000},
	{"Layouts · files and text", "layouts.file_bytes", "Layout file size", "bytes", 262144, 4096, 2097152},
	{"Layouts · files and text", "layouts.json_tokens", "Layout processing budget", "tokens", 50000, 1000, 200000},
	{"Layouts · files and text", "layouts.input_objects", "Layout input records", "count", 2048, 32, 16384},
	{"Layouts · files and text", "layouts.import_notes", "Import change notes", "count", 100, 1, 1000},
	{"Layouts · files and text", "layouts.name_characters", "Layout name", "characters", 60, 1, 200},
	{"Layouts · files and text", "layouts.page_name_characters", "Page name", "characters", 30, 4, 200},
	{"Layouts · files and text", "layouts.bar_title_characters", "Link bar heading", "characters", 30, 1, 200},
	{"Layouts · files and text", "layouts.note_characters", "Unavailable-section note", "characters", 60, 1, 2000},
	{"Layouts · arrangement", "layouts.pages", "Custom pages", "count", 8, 0, 64},
	{"Layouts · arrangement", "layouts.items", "Sections per screen", "count", 32, 2, 256},
	{"Layouts · arrangement", "layouts.rows", "Section height", "rows", 60, 18, 600},
	{"Layouts · arrangement", "layouts.link_bars", "Link bars per layout", "count", 8, 0, 128},
	{"Layouts · arrangement", "layouts.links", "Links per link bar", "count", 12, 1, 256},
	{"Layouts · arrangement", "layouts.menu_links", "Items per menu", "count", 24, 1, 256},
	{"Layouts · arrangement", "layouts.pinned_rows", "Additional bar height", "rows", 8, 1, 60},
	{"Layouts · arrangement", "layouts.header_rows", "Top bar height", "rows", 2, 1, 60},
	{"Layouts · arrangement", "layouts.sidebar_rows", "Side menu height", "rows", 60, 19, 600},
	{"Quality Management", "quality.scorecards", "Scorecards", "count", 50, 0, 1000},
	{"Quality Management", "quality.sections_per_scorecard", "Sections per scorecard", "count", 20, 1, 100},
	{"Quality Management", "quality.questions_per_scorecard", "Questions per scorecard", "count", 100, 1, 500},
	{"Quality Management", "quality.options_per_question", "Choices per question", "count", 10, 2, 50},
	{"Quality Management", "quality.name_characters", "Scorecard, section and choice names", "characters", 80, 1, 200},
	{"Quality Management", "quality.text_characters", "Question text and guidance", "characters", 300, 1, 2000},
	{"Quality Management", "quality.annotations_per_evaluation", "Notes on one evaluation", "count", 200, 1, 2000},
	{"Quality Management", "quality.note_characters", "Evaluation notes and answer comments", "characters", 1000, 1, 10000},
	{"Quality Management", "quality.open_evaluations_per_evaluator", "Unfinished evaluations per evaluator", "count", 50, 1, 1000},
	{"Quality Management", "quality.report_evaluations", "Evaluations in one report", "count", 20000, 100, 200000},
	{"Quality Management", "quality.open_assignments_per_evaluator", "Unstarted assignments per evaluator", "count", 200, 1, 5000},
	{"Quality Management", "quality.assignments_per_sample", "Interactions in one sample", "count", 100, 1, 1000},
	{"Quality Management", "quality.sample_candidates", "Interactions looked at when drawing a sample", "count", 2000, 50, 20000},
	{"Quality Management", "quality.disputes_per_evaluation", "Disputes per evaluation", "count", 1, 1, 20},
	{"Quality Management", "quality.open_followups_per_agent", "Open coaching follow-ups per agent", "count", 20, 1, 500},
}
