package main

import (
	"context"
	"database/sql"
	"net/http"
	"time"
)

func consoleRole(role string) bool {
	switch role {
	case "owner", "tenants", "telephony", "auditor":
		return true
	}
	return false
}
func consoleAllowed(role, capability string) bool {
	if !consoleRole(role) {
		return false
	}
	switch capability {
	case "read":
		return true
	case "accounts":
		return role == "owner"
	case "tenants", "telephony":
		return role == "owner" || role == capability
	}
	return false
}
func (app *application) consoleAccess(w http.ResponseWriter, r *http.Request, permission string) (string, bool) {
	a, ok := app.requireSystemAccount(w, r, false)
	if !ok {
		return "", false
	}
	if !consoleAllowed(a.Role, permission) {
		writeError(w, errAccess)
		return "", false
	}
	return a.Username, true
}

func consoleAudit(ctx context.Context, tx *sql.Tx, actor, action, tenantID, target string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO v2_identity.console_audit(actor,action,tenant_id,target) VALUES($1,$2,nullif($3,'')::uuid,$4)`, actor, action, tenantID, target)
	return err
}

func (app *application) consoleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", serveAsset("console.html", "text/html; charset=utf-8"))
	for _, name := range []string{"console", "consoletenants", "consolehealth", "consoletelecom", "consoleswitch", "consoleusers", "consolestations"} {
		mux.HandleFunc("GET /assets/"+name+".js", serveAsset(name+".js", "text/javascript; charset=utf-8"))
	}
	mux.HandleFunc("GET /assets/console.css", serveAsset("console.css", "text/css; charset=utf-8"))
	mux.HandleFunc("POST /api/console/access", app.updateConsoleAccess)
	mux.HandleFunc("GET /api/console/activity/{kind}", app.consoleActivity)
	mux.HandleFunc("GET /api/console/summary", app.consoleSummary)
	app.consoleTenantRoutes(mux)
	mux.HandleFunc("POST /api/console/tenants/{id}/health", app.consoleHealth)
	mux.HandleFunc("GET /api/console/tenants/{tenant}/stations", app.consoleStations)
	mux.HandleFunc("POST /api/console/tenants/{tenant}/stations/{station}/release", app.consoleStations)
	app.consoleTelecomRoutes(mux)
	app.consoleSwitchRoutes(mux)
}

func (app *application) updateConsoleAccess(w http.ResponseWriter, r *http.Request) {
	actor, ok := app.consoleAccess(w, r, "accounts")
	if !ok {
		return
	}
	var in struct {
		Username string `json:"username"`
		Role     string `json:"role"`
		Enabled  *bool  `json:"enabled"`
		Version  string `json:"version"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !systemName.MatchString(in.Username) || !consoleRole(in.Role) || in.Enabled == nil || in.Version == "" || in.Username == actor {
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
	// Serialize owner changes and recheck the actor to avoid reciprocal lockouts.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(8732547321)"); err != nil {
		writeError(w, err)
		return
	}
	res, err := tx.ExecContext(ctx, `UPDATE v2_identity.system_accounts SET access_role=$1,enabled=$2,revision=revision+1
 WHERE username=$3 AND (revision+profile_revision)::text=$4 AND EXISTS(SELECT FROM v2_identity.system_accounts WHERE username=$5 AND enabled AND access_role='owner' AND NOT must_change)`, in.Role, *in.Enabled, in.Username, in.Version, actor)
	if err != nil {
		writeError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		write(w, 409, map[string]string{"error": "Access changed. Refresh and try again."})
		return
	}
	action := "account.enabled."
	if !*in.Enabled {
		action = "account.disabled."
	}
	if err = consoleAudit(ctx, tx, actor, action+in.Role, "", in.Username); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]bool{"updated": true})
}

func (app *application) consoleSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := app.consoleAccess(w, r, "read"); !ok {
		return
	}
	var total, active, accounts int
	err := app.systemAccounts.db.QueryRowContext(r.Context(), `SELECT count(*),count(*) FILTER(WHERE active),
 (SELECT count(*) FROM v2_identity.system_accounts WHERE enabled) FROM v2_identity.tenants`).Scan(&total, &active, &accounts)
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]any{"tenants": total, "active": active, "accounts": accounts, "checkedAt": time.Now().UTC()})
}

func (app *application) consoleActivity(w http.ResponseWriter, r *http.Request) {
	account, ok := app.requireSystemAccount(w, r, false)
	if !ok {
		return
	}
	if !consoleAllowed(account.Role, "read") {
		writeError(w, errAccess)
		return
	}
	db := app.systemAccounts.db
	kind := r.PathValue("kind")
	tenant := r.URL.Query().Get("tenant")
	if tenant != "" && !uuidPattern.MatchString(tenant) {
		writeError(w, errInput)
		return
	}
	var rows *sql.Rows
	var err error
	switch kind {
	case "audit":
		rows, err = db.QueryContext(r.Context(), `SELECT a.occurred_at,coalesce(t.slug,''),a.actor,a.action,a.target
 FROM v2_identity.console_audit a LEFT JOIN v2_identity.tenants t ON t.id=a.tenant_id
 WHERE ($1='' OR a.tenant_id=nullif($1,'')::uuid) AND ($2 OR a.action NOT LIKE 'health.%')
 ORDER BY a.id DESC LIMIT 200`, tenant, canInspectHealth(account.Role))
	case "calls", "events", "failures":
		rows, err = db.QueryContext(r.Context(), `SELECT at_time,tenant,item,status,'' FROM v2_identity.console_activity($1,nullif($2,'')::uuid) ORDER BY at_time DESC LIMIT 200`, kind, tenant)
	default:
		writeError(w, errInput)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	defer rows.Close()
	entries := make([][]any, 0)
	for rows.Next() {
		var at time.Time
		var slug, item, status, target string
		if err = rows.Scan(&at, &slug, &item, &status, &target); err != nil {
			writeError(w, err)
			return
		}
		entries = append(entries, []any{at, slug, item, status, target})
	}
	if err = rows.Err(); err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]any{"entries": entries})
}
