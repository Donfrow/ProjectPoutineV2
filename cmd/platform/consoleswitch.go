package main

import (
	"database/sql"
	"net/http"
	"time"
)

func (app *application) consoleSwitchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/system/switch/{tenant}", app.consoleSwitch)
	mux.HandleFunc("POST /api/system/switch/{tenant}", app.consoleSwitch)
}

func (app *application) consoleSwitch(w http.ResponseWriter, r *http.Request) {
	mutating := r.Method == "POST"
	permission := "read"
	if mutating {
		permission = "telephony"
	}
	actor, ok := app.consoleAccess(w, r, permission)
	if !ok {
		return
	}
	t := r.PathValue("tenant")
	if !uuidPattern.MatchString(t) {
		writeError(w, errInput)
		return
	}
	var input struct {
		Digest  string `json:"digest"`
		Attempt string `json:"attempt"`
	}
	if mutating && !decode(w, r, &input) {
		return
	}
	ctx := r.Context()
	tx, err := app.systemAccounts.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, err)
		return
	}
	defer tx.Rollback()
	// Only the optional development installation creates this heartbeat.
	var installed, online bool
	err = tx.QueryRowContext(ctx, "SELECT to_regclass('v2_identity.console_verifier') IS NOT NULL").Scan(&installed)
	if err == nil && installed {
		err = tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT FROM v2_identity.console_verifier WHERE seen > now() - interval '90 seconds')").Scan(&online)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if !online {
		switchUnavailable(w, mutating)
		return
	}
	if mutating {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1::text,963634))", t); err != nil {
			writeError(w, err)
			return
		}
	}
	var digest, attempt, status, applied, desired string
	var active bool
	var count int
	var verified, changed sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT c.digest,c.active,jsonb_array_length(c.resources),coalesce(s.attempt,0)::text,coalesce(s.status,'idle'),coalesce(s.applied,''),coalesce(s.desired,''),s.verified_at,s.changed_at
 FROM v2_identity.console_switch_config c LEFT JOIN v2_identity.console_switch s USING(tenant_id) WHERE c.tenant_id=$1`, t).Scan(&digest, &active, &count, &attempt, &status, &applied, &desired, &verified, &changed)
	if err == sql.ErrNoRows {
		writeError(w, errInput)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	running := status == "testing" && time.Since(changed.Time) < 2*time.Minute
	pending := status == "queued" && digest == desired
	if mutating {
		if !active || running || pending || digest != input.Digest || attempt != input.Attempt {
			write(w, 409, map[string]string{"error": "Switch configuration unavailable, busy or changed. Refresh before retrying."})
			return
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO v2_identity.console_switch AS s(tenant_id,desired,status) VALUES ($1,$2,'queued')
 ON CONFLICT(tenant_id) DO UPDATE SET desired=excluded.desired,attempt=s.attempt+1,status='queued',changed_at=now()
 WHERE s.status=$3 AND s.attempt::text=$4
 RETURNING attempt::text`, t, digest, status, attempt).Scan(&attempt)
		if err == sql.ErrNoRows {
			write(w, 409, map[string]string{"error": "Switch verification changed. Refresh before retrying."})
			return
		}
		if err == nil {
			err = consoleAudit(ctx, tx, actor, "switch.queue", t, digest)
		}
		if err != nil {
			writeError(w, err)
			return
		}
		desired = digest
		status = "queued"
		pending = true
	}
	if err = tx.Commit(); err != nil {
		writeError(w, err)
		return
	}
	when := ""
	if verified.Valid {
		when = verified.Time.UTC().Format(time.RFC3339)
	}
	write(w, 200, map[string]any{"digest": digest, "desired": desired, "attempt": attempt, "applied": applied, "status": status, "verified": when, "resources": count, "available": active && !running && !pending})
}

func switchUnavailable(w http.ResponseWriter, mutating bool) {
	if mutating {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "Optional switch verification is offline."})
		return
	}
	write(w, http.StatusOK, map[string]any{"status": "offline", "available": false})
}
