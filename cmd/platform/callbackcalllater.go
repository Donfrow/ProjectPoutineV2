package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const callbackCallLaterEnv = "V2_CALLBACK_CALL_LATER_ENABLED"

type callbackCallLaterOptions struct {
	PolicyRevision *int64        `json:"policyRevision,omitempty"`
	Reasons        []pauseChoice `json:"reasons"`
	AllowNote      bool          `json:"allowNote,omitempty"`
	AllowText      bool          `json:"allowFreeText,omitempty"`
	AllowTime      bool          `json:"allowCustomTime,omitempty"`
	DelayMinutes   int           `json:"delayMinutes"`
	AttemptNumber  int           `json:"attemptNumber"`
	MaxAttempts    int           `json:"maxAttempts"`
}

type callbackCallLaterReceipt struct {
	Outcome       string    `json:"outcome"`
	InteractionID string    `json:"interactionId"`
	Revision      int64     `json:"revision"`
	DeferredAt    time.Time `json:"deferredAt"`
	DueAt         time.Time `json:"dueAt"`
}

func (app *application) configureCallbackCallLater(ctx context.Context) error {
	switch os.Getenv(callbackCallLaterEnv) {
	case "", "false":
		return nil
	case "true":
	default:
		return errors.New("invalid callback Call Later configuration")
	}
	private := app.callbackBrowserLink != nil && app.privateCallbackFor(app.callbackBrowserLink.tenant)
	if app.system || !private && (app.callbackPhysicalOwner == nil || !app.callbackPhysicalCompletionAvailable(app.callbackPhysicalOwner.tenant)) {
		return errors.New("callback Call Later requires the installed physical callback owner")
	}
	tx, err := beginCallbackStationServiceTransaction(ctx, app.routingDB, "v2_routing")
	if err != nil {
		return errors.New("callback Call Later routing role is unavailable")
	}
	defer tx.Rollback()
	var ready bool
	read, apply := "v2_voice.installed_read_callback_call_later_options(uuid,uuid,uuid,uuid,uuid,bigint,bytea)", "v2_voice.installed_apply_callback_call_later(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid)"
	if private {
		read, apply = "v2_voice.read_private_pause(uuid,uuid,uuid,uuid,uuid,bigint,bytea)", "v2_voice.apply_private_pause(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,bytea,text,uuid,text,text,integer)"
		if app.callbackBrowserLink.connectedV2() {
			read, apply = "v2_voice.read_connected_pause_v2(uuid,uuid,uuid,uuid,uuid,bigint,bytea)", "v2_voice.apply_connected_pause_v2(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,bytea,text,uuid,text,text,integer)"
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT count(*) = 2 FROM (VALUES
		($1::text),($2::text)
		) AS expected(signature)
		JOIN pg_catalog.pg_proc p ON p.oid=pg_catalog.to_regprocedure(expected.signature)
		WHERE p.prosecdef AND p.proowner = pg_catalog.to_regrole('v2_callback_deferral_source_definer')
		AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp', 'lock_timeout=250ms', 'app.current_tenant=']
		AND cardinality(p.proconfig)=3 AND pg_catalog.has_function_privilege(current_user,p.oid,'EXECUTE')
		AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) acl
			WHERE acl.grantee<>p.proowner AND (acl.grantee<>pg_catalog.to_regrole('v2_routing') OR acl.is_grantable))`, read, apply).Scan(&ready)
	if err != nil || !ready {
		return errors.New("callback Call Later SQL release is unavailable")
	}
	app.callbackCallLaterEnabled = true
	return nil
}

func (app *application) readCallbackCallLaterOptions(r *http.Request, owner identity.Session, wrap *callbackPhysicalWrapView) *callbackCallLaterOptions {
	ctx, cancel := context.WithTimeout(r.Context(), 600*time.Millisecond)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, app.routingDB, "v2_routing")
	if err != nil {
		return nil
	}
	defer tx.Rollback()
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	var options callbackCallLaterOptions
	private := app.privateCallbackFor(owner.TenantID)
	var runtime, query string
	if private {
		if app.callbackBrowserLink.activation == nil {
			return nil
		}
		runtime = app.callbackBrowserLink.activation.runtime
		query = `SELECT delay_minutes,attempt_number,max_attempts FROM v2_voice.read_private_pause($1,$2,$3,$4,$5,$6,$7)`
		if app.callbackBrowserLink.connectedV2() {
			query = `SELECT delay_minutes,attempt_number,max_attempts FROM v2_voice.read_connected_pause_v2($1,$2,$3,$4,$5,$6,$7)`
		}
	} else if app.callbackPhysicalOwner != nil {
		runtime = app.callbackPhysicalOwner.runtime
		query = `SELECT delay_minutes,attempt_number,max_attempts FROM v2_voice.installed_read_callback_call_later_options($1,$2,$3,$4,$5,$6,$7)`
	} else {
		return nil
	}
	if _, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", owner.TenantID); err != nil {
		return nil
	}
	err = tx.QueryRowContext(ctx, query,
		owner.TenantID, runtime, owner.UserID, wrap.AttemptID, wrap.InteractionID, wrap.Revision, fingerprint[:]).Scan(
		&options.DelayMinutes, &options.AttemptNumber, &options.MaxAttempts)
	if err == nil {
		var installed bool
		_, installed, err = loadPauseOptions(ctx, tx, owner, wrap.InteractionID, &options)
		if private && !installed {
			return nil
		}
		if !private {
			options.PolicyRevision = nil
		}
	}
	if err != nil || options.DelayMinutes < 1 || options.DelayMinutes > 10080 || options.AttemptNumber < 1 ||
		options.MaxAttempts > 100 || options.AttemptNumber >= options.MaxAttempts || tx.Commit() != nil {
		return nil
	}
	return &options
}

func (app *application) requestCallbackCallLater(w http.ResponseWriter, r *http.Request, owner identity.Session) {
	w.Header().Set("Cache-Control", "no-store")
	private := app.privateCallbackFor(owner.TenantID)
	if !app.callbackCallLaterEnabled || (!private && app.callbackPhysicalOwner == nil) ||
		!app.callbackPhysicalCompletionAvailable(owner.TenantID) || r.URL.EscapedPath() != callbackManualDeferralPath ||
		r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.NotFound(w, r)
		return
	}
	if r.Host != app.host || r.Header.Get("Origin") != app.origin || len(r.Header.Values("Origin")) != 1 {
		writeError(w, errAccess)
		return
	}
	var input callbackManualDeferralRequest
	if !decodeBounded(w, r, &input, 8192) {
		return
	}
	if !voicewire.IsUUID(input.AttemptID) || !voicewire.IsUUID(input.InteractionID) || !voicewire.IsUUID(input.RequestID) ||
		input.WrapRevision < 4 || input.WrapRevision > 1<<63-3 || (input.DelayMinutes != nil && (*input.DelayMinutes < 1 || *input.DelayMinutes > 10080)) {
		writeError(w, errInput)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, app.routingDB, "v2_routing")
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	// The deferred reservation check runs as the original routing login at COMMIT.
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, owner.TenantID); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	var outcome string
	var interaction sql.NullString
	var revision sql.NullInt64
	var deferred, due sql.NullTime
	if private {
		app.applyPrivatePause(ctx, w, tx, owner, input, fingerprint)
		return
	}
	if input.PolicyRevision != nil {
		writeError(w, errInput)
		return
	}
	if input.DelayMinutes != nil {
		if _, err = tx.ExecContext(ctx, "SELECT set_config('app.callback_delay_minutes',$1::int::text,true)", *input.DelayMinutes); err != nil {
			writeError(w, err)
			return
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT outcome,interaction_id,revision,deferred_at,due_at
		FROM v2_voice.installed_apply_callback_call_later($1,$2,$3,$4,$5,$6,$7,$8)`,
		owner.TenantID, app.callbackPhysicalOwner.runtime, owner.UserID, input.AttemptID, input.InteractionID,
		input.WrapRevision, fingerprint[:], input.RequestID).Scan(&outcome, &interaction, &revision, &deferred, &due)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, routing.ErrNotFound)
		return
	}
	var state interface{ SQLState() string }
	if input.DelayMinutes != nil && errors.As(err, &state) && state.SQLState() == "42501" {
		writeError(w, errAccess)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !interaction.Valid && !revision.Valid && !deferred.Valid && !due.Valid {
		switch outcome {
		case "denied":
			writeError(w, routing.ErrNotFound)
			return
		case "conflict":
			writeError(w, routing.ErrConflict)
			return
		case "exhausted":
			write(w, http.StatusConflict, map[string]string{"error": "the callback has reached its attempt limit"})
			return
		}
	}
	deferredAt, dueAt := deferred.Time.UTC(), due.Time.UTC()
	if outcome == "stored" || outcome == "replayed" {
		if err = savePause(ctx, tx, owner, input, outcome, deferredAt, dueAt); err != nil {
			writeError(w, err)
			return
		}
	}
	if (outcome != "stored" && outcome != "replayed") || !interaction.Valid || interaction.String != input.InteractionID ||
		!revision.Valid || revision.Int64 != input.WrapRevision+1 || !deferred.Valid || !due.Valid ||
		!validCallbackStationServiceTime(deferredAt) || !validCallbackStationServiceTime(dueAt) || !dueAt.After(deferredAt) || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, callbackCallLaterReceipt{Outcome: outcome, InteractionID: interaction.String,
		Revision: revision.Int64, DeferredAt: deferredAt, DueAt: dueAt})
}
func (i callbackManualDeferralRequest) hasOptions() bool {
	return i.ReasonCode != "" || i.ReasonID != "" || i.Note != "" || i.FreeText != "" || i.DelayMinutes != nil
}
func loadPauseOptions(ctx context.Context, tx *sql.Tx, s identity.Session, id string, o *callbackCallLaterOptions) (string, bool, error) {
	var installed bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regclass('v2_routing.callback_policy') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return "", false, err
	}
	var q string
	if err := tx.QueryRowContext(ctx, "SELECT queue_id FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2 AND work_kind='callback'", s.TenantID, id).Scan(&q); err != nil {
		return "", true, err
	}
	p, err := readPausePolicy(ctx, tx, s.TenantID)
	if err != nil {
		return "", true, err
	}
	p.options(q, s.UserID, o)
	o.PolicyRevision = &p.Revision
	return q, true, nil
}
func (i callbackManualDeferralRequest) reason(o callbackCallLaterOptions) (string, string, error) {
	if i.ReasonCode == "callback_unreachable" || i.ReasonCode == "callback_platform_fault" || i.DelayMinutes != nil && !o.AllowTime || i.Note != "" && !o.AllowNote || i.FreeText != "" && !o.AllowText {
		return "", "", errAccess
	}
	if i.Note != "" && !validPauseText(i.Note, 1000, true) {
		return "", "", errInput
	}
	if len(o.Reasons) == 0 {
		if i.FreeText != "" || i.ReasonID != "" {
			return "", "", errInput
		}
		switch i.ReasonCode {
		case "":
			return "legacy", "customer_requested", nil
		case "customer_requested", "no_answer", "voicemail", "other":
			return "legacy", i.ReasonCode, nil
		}
	} else if i.ReasonCode == "" {
		if i.ReasonID == "" && validPauseText(i.FreeText, 200, false) {
			return "free_text", i.FreeText, nil
		}
		if i.FreeText == "" {
			for _, r := range o.Reasons {
				if i.ReasonID == r.ID {
					return "registry", r.Name, nil
				}
			}
		}
	}
	return "", "", errInput
}

// Called before committing the sealed procedure. Rejecting an option rolls back
// the reservation, due index, event and pause together. An exact replay never
// depends on later edits to a registry label or grant.
func savePause(ctx context.Context, tx *sql.Tx, s identity.Session, i callbackManualDeferralRequest, outcome string, start, due time.Time) error {
	var o callbackCallLaterOptions
	q, installed, err := loadPauseOptions(ctx, tx, s, i.InteractionID, &o)
	if err != nil {
		return err
	}
	if !installed {
		if i.hasOptions() {
			return errAccess
		}
		return nil
	}
	raw, err := json.Marshal(i)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(raw)
	if outcome == "replayed" {
		var previous []byte
		err := tx.QueryRowContext(ctx, "SELECT request_hash FROM v2_routing.callback_pauses WHERE tenant_id=$1 AND interaction_id=$2 AND revision=$3", s.TenantID, i.InteractionID, i.WrapRevision+1).Scan(&previous)
		if errors.Is(err, sql.ErrNoRows) {
			if i.hasOptions() {
				return routing.ErrConflict
			}
			return nil
		}
		if err != nil {
			return err
		}
		if !bytes.Equal(previous, hash[:]) {
			return routing.ErrConflict
		}
		return nil
	}
	kind, label, err := i.reason(o)
	if err != nil {
		return err
	}
	if i.DelayMinutes != nil && due.Sub(start) != time.Duration(*i.DelayMinutes)*time.Minute {
		return routing.ErrConflict
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO v2_routing.callback_pauses(tenant_id,interaction_id,queue_id,revision,reason_kind,reason_id,reason_label,note,request_hash,deferred_at,due_at) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9,$10,$11)", s.TenantID, i.InteractionID, q, i.WrapRevision+1, kind, i.ReasonID, label, i.Note, hash[:], start, due)
	return err
}
