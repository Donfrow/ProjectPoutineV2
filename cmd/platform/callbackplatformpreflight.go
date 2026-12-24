package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	callbackPlatformPreflightEnv  = "V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED"
	callbackPlatformPreflightProc = "v2_voice.installed_record_apply_callback_preflight_fault(bytea,uuid,uuid,uuid,uuid,uuid,timestamptz,bytea,bigint,bytea)"
)

func (app *application) configureCallbackPlatformPreflight(ctx context.Context) error {
	switch os.Getenv(callbackPlatformPreflightEnv) {
	case "", "false":
		return nil
	case "true":
	default:
		return errors.New("invalid callback platform preflight configuration")
	}
	service := app.callbackStation
	if app.system || app.routingDB == nil || app.voice == nil || app.callbackPhysicalOwner == nil || service == nil || service.claimDB == nil ||
		service.activation == nil || service.activation.clientCA == nil || service.browserLink == nil ||
		!service.activation.allowsScope(app.callbackPhysicalOwner.tenant, app.callbackPhysicalOwner.runtime) {
		return errors.New("callback platform preflight requires the installed physical station claim and browser authorities")
	}
	// The attempt-scoped Executor login stays sealed until the operator
	// opens a specific attempt. Startup needs only a catalog read.
	tx, err := beginCallbackStationServiceTransaction(ctx, app.routingDB, "v2_routing")
	if err != nil {
		return errors.New("callback platform preflight catalog connection is unavailable")
	}
	defer tx.Rollback()
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM pg_catalog.pg_proc p
		WHERE p.oid=pg_catalog.to_regprocedure($1) AND p.prosecdef
		AND p.proowner=pg_catalog.to_regrole('v2_callback_deferral_source_definer')
		AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp', 'lock_timeout=250ms', 'app.current_tenant=']
		AND cardinality(p.proconfig)=3 AND pg_catalog.has_function_privilege('v2_callback_station_service_executor',p.oid,'EXECUTE')
		AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) acl
			WHERE acl.grantee<>p.proowner AND (acl.grantee<>'v2_callback_station_service_executor'::regrole OR acl.is_grantable)))`,
		callbackPlatformPreflightProc).Scan(&ready)
	if err != nil || !ready {
		return errors.New("callback platform preflight SQL release is unavailable")
	}
	service.platformPreflight = true
	return nil
}

func (service *callbackStationService) reportPlatformPreflight(w http.ResponseWriter, r *http.Request, leaf [32]byte) {
	var input voicewire.CallbackPlatformPreflightReport
	body := readCallbackStationServiceRequest(w, r, voicewire.CallbackPlatformPreflightPath, &input)
	if body == nil {
		return
	}
	if !input.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !service.platformPreflight || service.activation == nil || service.browserLink == nil ||
		!service.activation.allowsScope(input.Tenant, input.Runtime) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	proofScope := callbackStationServiceClaim{Tenant: input.Tenant, Attempt: input.Attempt, Runtime: input.Runtime, Request: input.Request}
	var browserEpoch any
	var browserProof []byte
	var cancelReady context.CancelFunc
	if epoch, proof, readyUntil, ok := service.browserLink.claimProof(ctx, proofScope); ok {
		if epoch <= 0 || proof == ([32]byte{}) || !validCallbackStationServiceTime(readyUntil.UTC()) || !readyUntil.After(time.Now()) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		browserEpoch, browserProof = epoch, proof[:]
		ctx, cancelReady = context.WithDeadline(ctx, readyUntil)
		defer cancelReady()
	}
	// Only the SQL replay path may return a receipt without a current Browser proof.
	tx, err := beginCallbackStationServiceTransaction(ctx, service.claimDB, callbackStationServiceExecutor)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, input.Tenant); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	var result voicewire.CallbackPlatformFaultOutcome
	var count, revision sql.NullInt64
	var state sql.NullString
	var due, occurred sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,platform_fault_count,interaction_state,revision,due_at,occurred_at
		FROM v2_voice.installed_record_apply_callback_preflight_fault($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		leaf[:], input.Tenant, input.Attempt, input.Runtime, input.Request, input.SwitchCore, input.ObservedAt, body,
		browserEpoch, browserProof).Scan(&result.Outcome, &count, &state, &revision, &due, &occurred)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if result.Outcome == "conflict" && !count.Valid && !state.Valid && !revision.Valid && !due.Valid && !occurred.Valid {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if due.Valid {
		instant := due.Time.UTC()
		result.DueAt = &instant
	}
	if occurred.Valid {
		instant := occurred.Time.UTC()
		result.OccurredAt = &instant
	}
	result.FaultCount, result.State, result.Revision = count.Int64, state.String, revision.Int64
	if !result.Valid() || result.OccurredAt.Before(input.ObservedAt) || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}
