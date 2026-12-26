package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"
)

type telecomItem struct {
	ID              string            `json:"id"`
	Kind            string            `json:"kind"`
	Name            string            `json:"name"`
	Settings        map[string]string `json:"settings"`
	Revision        string            `json:"revision"`
	RouteBlocked    bool              `json:"routeBlocked,omitempty"`
	RouteUnverified bool              `json:"routeUnverified,omitempty"`
}

var telecomFields = map[string]string{
	"provider": "host port transport credential", "domain": "domain",
	"trunk": "provider domain username credential", "plan": "patterns",
	"extension": "domain extension plan credential", "did": "trunk number",
	"callerid": "trunk did", "smsprovider": "host port transport credential",
	"smsnumber": "smsprovider number",
}

var (
	telecomHost   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	telecomNumber = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)
	telecomExt    = regexp.MustCompile(`^[0-9]{1,12}$`)
	telecomDigits = regexp.MustCompile(`^\+?[0-9]+$`)
	telecomUser   = regexp.MustCompile(`^[a-zA-Z0-9+._-]{1,64}$`)
	telecomKey    = regexp.MustCompile(`^secret:[a-z0-9][a-z0-9._-]{0,62}$`)
)

func telecomPatterns(input string) (string, bool) {
	rules, err := dialRules(input)
	if err != nil {
		return "", false
	}
	var list []string
	for _, rule := range rules {
		list = append(list, rule.Pattern)
	}
	return strings.Join(list, "\n"), true
}

func telecomAllowed(patterns, digits string) bool {
	rules, err := dialRules(patterns)
	return err == nil && matchDialRule(rules, digits) != ""
}

// A DID belongs to the trunk's tenant. Inbound routing is a separate responsibility.
func legacyDID(item telecomItem) bool {
	_, present := item.Settings["extension"]
	return item.Kind == "did" && present
}

func validateTelecom(item *telecomItem, all map[string]telecomItem) string {
	fields, known := telecomFields[item.Kind]
	item.Name = strings.TrimSpace(item.Name)
	if !known || item.Name == "" || len([]rune(item.Name)) > 80 || strings.IndexFunc(item.Name, unicode.IsControl) >= 0 {
		return "Check the record type and name."
	}
	s := item.Settings
	if legacyDID(*item) {
		return "A DID belongs to its tenant. Choose a trunk without an extension override."
	}
	if len(s) != len(strings.Fields(fields)) {
		return "Unexpected configuration fields."
	}
	for _, key := range strings.Fields(fields) {
		val, present := s[key]
		if !present {
			return "Missing field: " + key
		}
		val = strings.TrimSpace(val)
		switch {
		case key == "domain" && item.Kind == "domain", key == "host":
			val = strings.ToLower(val)
			if len(val) > 253 || !telecomHost.MatchString(val) {
				return "Enter a hostname without a protocol or port."
			}
		case key == "extension" && item.Kind == "extension":
			if !telecomExt.MatchString(val) {
				return "Extension must contain 1 to 12 digits."
			}
		case key == "patterns":
			var ok bool
			val, ok = telecomPatterns(val)
			if !ok {
				_, err := dialRules(s[key])
				return err.Error()
			}
		case key == "port":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > 65535 {
				return "Use a port from 1 to 65535."
			}
			val = strconv.Itoa(n)
		case key == "transport":
			if item.Kind == "provider" && val != "UDP" && val != "TCP" && val != "TLS" || item.Kind == "smsprovider" && val != "HTTPS" {
				return "Select a supported transport."
			}
		case key == "credential":
			if val != "" && !telecomKey.MatchString(val) {
				return "Use a credential reference such as secret:local-trunk or leave it blank."
			}
		case key == "username":
			if val != "" && !telecomUser.MatchString(val) {
				return "Use a SIP username without spaces or a realm."
			}
		case key == "number":
			if !telecomNumber.MatchString(val) {
				return "Use an international phone number including + and country code."
			}
		default:
			if !uuidPattern.MatchString(val) || all[val].Kind != key {
				return "Select a valid " + key + " for this tenant."
			}
		}
		s[key] = val
	}
	return ""
}

func telecomLinks(all map[string]telecomItem) string {
	for _, it := range all {
		s := it.Settings
		for _, key := range strings.Fields(telecomFields[it.Kind]) {
			if _, ref := telecomFields[key]; ref && key != it.Kind && all[s[key]].Kind != key {
				return "This record is still referenced. Update dependent records first."
			}
		}
		switch it.Kind {
		case "did":
			if legacyDID(it) {
				ext := all[s["extension"]]
				if ext.Kind != "extension" || all[s["trunk"]].Settings["domain"] != ext.Settings["domain"] {
					return "A legacy DID still references this extension and SIP domain. Review the mapping first."
				}
			}
		case "callerid":
			if all[s["did"]].Settings["trunk"] != s["trunk"] {
				return "Caller ID must be a DID on the selected trunk."
			}
		}
	}
	return ""
}

func telecomSnapshot(ctx context.Context, tx *sql.Tx, tenant string) ([]telecomItem, error) {
	rows, err := tx.QueryContext(ctx, `WITH refs AS MATERIALIZED (SELECT v2_identity.console_route_pins($1) AS pins)
 SELECT id,kind,name,settings,revision::text,
   kind IN ('did','smsnumber','extension') AND (pins IS NULL OR pins ? id::text),
   kind IN ('did','smsnumber','extension') AND pins IS NULL
 FROM v2_identity.console_telecom CROSS JOIN refs WHERE tenant_id=$1 ORDER BY kind,lower(name)`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := []telecomItem{}
	for rows.Next() {
		var item telecomItem
		var raw []byte
		if err = rows.Scan(&item.ID, &item.Kind, &item.Name, &raw, &item.Revision, &item.RouteBlocked, &item.RouteUnverified); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &item.Settings); err != nil {
			return nil, err
		}
		results = append(results, item)
	}
	return results, rows.Err()
}

func (app *application) consoleTelecomRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/console/inventory", app.telecomInventory)
	mux.HandleFunc("GET /api/console/dial-preview", app.dialPreview)
	mux.HandleFunc("POST /api/console/dial-preview", app.dialPreview)
	mux.HandleFunc("GET /api/console/telecom/{tenant}", app.telecomConfig)
	for _, action := range []string{"save", "delete", "check"} {
		mux.HandleFunc("POST /api/console/telecom/{tenant}/"+action, app.telecomConfig)
	}
}

type telecomInventoryEntry struct {
	TenantID string `json:"tenantId"`
	telecomItem
}

func (app *application) telecomInventory(w http.ResponseWriter, r *http.Request) {
	if _, ok := app.consoleAccess(w, r, "read"); !ok {
		return
	}
	rows, err := app.systemAccounts.db.QueryContext(r.Context(), `SELECT tenant_id::text,id::text,kind,name,
		settings - 'credential' - 'username',revision::text
		FROM v2_identity.console_telecom ORDER BY tenant_id,kind,lower(name),id`)
	if err != nil {
		writeError(w, err)
		return
	}
	defer rows.Close()
	items := []telecomInventoryEntry{}
	for rows.Next() {
		var item telecomInventoryEntry
		var raw []byte
		if err := rows.Scan(&item.TenantID, &item.ID, &item.Kind, &item.Name, &raw, &item.Revision); err != nil {
			writeError(w, err)
			return
		}
		if err := json.Unmarshal(raw, &item.Settings); err != nil {
			writeError(w, err)
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]any{"items": items})
}

const inboundRouteConflict = "Reassign or remove the inbound route using this record in Tenant Admin, then refresh."

func (app *application) telecomConfig(w http.ResponseWriter, r *http.Request) {
	tenant := r.PathValue("tenant")
	action := strings.TrimPrefix(r.URL.Path, "/api/console/telecom/"+tenant+"/")
	perm := "read"
	if r.Method == "POST" && action != "check" {
		perm = "telephony"
	}
	actor, ok := app.consoleAccess(w, r, perm)
	if !ok {
		return
	}
	reject := func(code int, msg string) { write(w, code, map[string]string{"error": msg}) }
	if !uuidPattern.MatchString(tenant) {
		writeError(w, errInput)
		return
	}
	ctx := r.Context()
	tx, err := app.systemAccounts.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true),pg_advisory_xact_lock(hashtextextended($1::text,963634))", tenant); err != nil {
		writeError(w, err)
		return
	}
	var active bool
	err = tx.QueryRowContext(ctx, "SELECT active FROM v2_identity.tenants WHERE id=$1", tenant).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		reject(404, "Tenant unavailable.")
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := telecomSnapshot(ctx, tx, tenant)
	if err != nil {
		writeError(w, err)
		return
	}
	if r.Method != "POST" {
		write(w, 200, map[string]any{"items": items, "active": active})
		return
	}
	if !active {
		reject(409, "Reactivate this tenant before making changes or checking dial plans.")
		return
	}
	all := map[string]telecomItem{}
	for _, item := range items {
		all[item.ID] = item
	}
	if action == "check" {
		var in struct {
			Plan   string `json:"plan"`
			Digits string `json:"digits"`
		}
		if !decode(w, r, &in) {
			return
		}
		p := all[in.Plan]
		write(w, 200, map[string]bool{"allowed": p.Kind == "plan" && telecomAllowed(p.Settings["patterns"], in.Digits)})
		return
	}
	var item telecomItem
	if !decode(w, r, &item) {
		return
	}
	existing, found := all[item.ID]
	create := item.ID == "" && item.Revision == "" && action == "save"
	if !create && (!found || existing.Revision != item.Revision || existing.Kind != item.Kind) {
		reject(409, "The record changed or disappeared. Refresh and try again.")
		return
	}
	// Use the locked snapshot, never the client's copy of the route flags.
	// Each save increments the revision, including a name-only change.
	if existing.RouteUnverified {
		reject(409, "Cannot verify inbound routes. Check Tenant Admin routing and refresh before changing this record.")
		return
	}
	if existing.RouteBlocked {
		reject(409, inboundRouteConflict)
		return
	}
	if legacyDID(existing) {
		reject(409, "This legacy DID has an extension override. Review and remove the override separately before editing or deleting the DID.")
		return
	}
	if action == "delete" {
		delete(all, item.ID)
	} else {
		if msg := validateTelecom(&item, all); msg != "" {
			reject(422, msg)
			return
		}
		all[item.ID] = item
	}
	if action == "save" {
		channel := "Voice"
		if strings.HasPrefix(item.Kind, "sms") {
			channel = "SMS"
		}
		var allowed bool
		var limit int64
		key := "capacity." + item.Kind
		for _, entry := range tenantLimitCatalogue {
			if entry.Key == key {
				limit = entry.Default
				break
			}
		}
		err = tx.QueryRowContext(ctx, `SELECT c.quality IS NULL OR c.channels ? $2::text,
			coalesce((c.limits->>$3::text)::bigint,$4::bigint)
			FROM (SELECT $1::uuid AS tenant_id) t LEFT JOIN v2_identity.console_tenants c USING(tenant_id)`, tenant, channel, key, limit).Scan(&allowed, &limit)
		if err != nil {
			writeError(w, err)
			return
		}
		if !allowed {
			reject(409, channel+" is disabled in tenant settings.")
			return
		}
		if create {
			var count int64
			for _, resource := range items {
				if resource.Kind == item.Kind {
					count++
				}
			}
			if count >= limit {
				reject(409, "The tenant has reached its configured limit for this resource.")
				return
			}
		}
	}
	if msg := telecomLinks(all); msg != "" {
		reject(409, msg)
		return
	}
	raw, err := json.Marshal(item.Settings)
	if err != nil {
		writeError(w, err)
		return
	}
	switch {
	case create:
		action = "create"
		err = tx.QueryRowContext(ctx, "INSERT INTO v2_identity.console_telecom(tenant_id,kind,name,settings) VALUES($1,$2,$3,$4) RETURNING id,revision::text", tenant, item.Kind, item.Name, string(raw)).Scan(&item.ID, &item.Revision)
	case action == "delete":
		err = tx.QueryRowContext(ctx, "DELETE FROM v2_identity.console_telecom WHERE tenant_id=$1 AND id=$2 AND revision=$3::text::bigint RETURNING revision::text", tenant, item.ID, item.Revision).Scan(&item.Revision)
	default:
		action = "update"
		err = tx.QueryRowContext(ctx, "UPDATE v2_identity.console_telecom SET name=$4,settings=$5,revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND revision=$3::text::bigint RETURNING revision::text", tenant, item.ID, item.Revision, item.Name, string(raw)).Scan(&item.Revision)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == "console_telecom_inbound_route" {
		reject(409, inboundRouteConflict)
		return
	}
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		reject(409, "That name, number, domain, extension or trunk caller ID is already in use.")
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		reject(409, "Refresh before editing this record.")
		return
	}
	if err == nil {
		err = consoleAudit(ctx, tx, actor, "telecom."+item.Kind+"."+action, tenant, item.ID+"@"+item.Revision)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]string{"id": item.ID, "revision": item.Revision})
}
