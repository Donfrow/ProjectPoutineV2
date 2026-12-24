package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func requireCallbackNoAnswerApplyCatalog(ctx context.Context, tx *sql.Tx) error {
	var ready bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM pg_catalog.pg_proc p
		WHERE p.oid=pg_catalog.to_regprocedure($1) AND p.prosecdef
		AND p.proowner=pg_catalog.to_regrole('v2_callback_deferral_source_definer')
		AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp', 'lock_timeout=250ms', 'app.current_tenant=']
		AND cardinality(p.proconfig)=3
		AND pg_catalog.has_function_privilege(pg_catalog.to_regrole($2)::oid,p.oid,'EXECUTE')
		AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) acl WHERE acl.grantee<>p.proowner
			AND (acl.grantee<>pg_catalog.to_regrole($2) OR acl.is_grantable)))`,
		callbackNoAnswerApplyProc, callbackNoAnswerLanes[callbackNoAnswerApplyLane].role).Scan(&ready)
	if err != nil || !ready {
		return errors.New("callback no-answer application SQL release is unavailable")
	}
	return nil
}

func (transport *callbackNoAnswerReceiptTransport) applyReceipts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readCallbackStationServiceBody(w, r, voicewire.CallbackNoAnswerApplyPath, 1024)
	if body == nil {
		return
	}
	var input voicewire.CallbackNoAnswerApply
	if json.Unmarshal(body, &input) != nil || !isCanonicalCallbackStationBody(body, &input) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	station, recipient, valid := input.Digests()
	if !valid {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if input.Tenant != transport.scope.tenant || input.Runtime != transport.scope.runtime {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	lane := callbackNoAnswerLanes[callbackNoAnswerApplyLane]
	tx, err := beginCallbackStationServiceTransaction(ctx, transport.dbs[callbackNoAnswerApplyLane], lane.role)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, input.Tenant); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	var receipt voicewire.CallbackNoAnswerApplyReceipt
	var interaction, state sql.NullString
	var count, revision sql.NullInt64
	var due, occurred sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,interaction_id,customer_attempt_count,interaction_state,revision,due_at,occurred_at
		FROM v2_voice.installed_apply_callback_no_answer($1,$2,$3,$4,$5,$6)`,
		transport.leaves[callbackNoAnswerApplyLane][:], input.Tenant, input.Attempt, input.Runtime, station[:], recipient[:]).Scan(
		&receipt.Outcome, &interaction, &count, &state, &revision, &due, &occurred)
	if err == nil && receipt.Outcome == "conflict" && (interaction.Valid || count.Valid || state.Valid || revision.Valid || due.Valid || occurred.Valid) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !callbackStationServiceOutcome(w, receipt.Outcome, err) {
		return
	}
	if due.Valid {
		instant := due.Time.UTC()
		receipt.DueAt = &instant
	}
	receipt.InteractionID, receipt.CustomerAttemptCount, receipt.State, receipt.Revision = interaction.String, count.Int64, state.String, revision.Int64
	receipt.OccurredAt = occurred.Time.UTC()
	if !occurred.Valid || !receipt.Valid() || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, receipt)
}
