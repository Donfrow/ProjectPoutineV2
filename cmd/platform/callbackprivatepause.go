package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

// Policy revisions are append-only. Serialize validation with publication,
// including the case where this queue still uses the original defaults.
func lockPausePolicy(ctx context.Context, tx *sql.Tx, tenant string) error {
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,963635))", tenant)
	return err
}

func privatePauseFields(i callbackManualDeferralRequest, o callbackCallLaterOptions) (any, any, any, error) {
	if i.PolicyRevision == nil || o.PolicyRevision == nil || *i.PolicyRevision != *o.PolicyRevision {
		return nil, nil, nil, routing.ErrConflict
	}
	kind, label, err := i.reason(o)
	if err != nil {
		return nil, nil, nil, err
	}
	var id any
	if kind == "registry" {
		id = i.ReasonID
	}
	return kind, id, label, nil
}

func (app *application) applyPrivatePause(ctx context.Context, w http.ResponseWriter, tx *sql.Tx, s identity.Session, i callbackManualDeferralRequest, fp [32]byte) {
	link := app.callbackBrowserLink
	if link == nil || link.activation == nil || !app.privateCallbackFor(s.TenantID) {
		writeError(w, routing.ErrNotFound)
		return
	}
	if err := lockPausePolicy(ctx, tx, s.TenantID); err != nil {
		writeError(w, err)
		return
	}
	var o callbackCallLaterOptions
	_, installed, err := loadPauseOptions(ctx, tx, s, i.InteractionID, &o)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, routing.ErrNotFound)
		return
	}
	if err != nil || !installed {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	kind, id, label, invalid := privatePauseFields(i, o)
	raw, err := json.Marshal(i)
	if err != nil {
		writeError(w, errInput)
		return
	}
	digest := sha256.Sum256(raw)
	// A changed policy may reject a new request but cannot invalidate a
	// matching committed receipt. NULL kind is replay-only in the procedure.
	var result callbackCallLaterReceipt
	var target sql.NullString
	var revision sql.NullInt64
	var deferred, due sql.NullTime
	query := `SELECT outcome,interaction_id,revision,deferred_at,due_at FROM v2_voice.apply_private_pause($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`
	if link.connectedV2() {
		query = `SELECT outcome,interaction_id,revision,deferred_at,due_at FROM v2_voice.apply_connected_pause_v2($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`
	}
	err = tx.QueryRowContext(ctx, query,
		s.TenantID, link.activation.runtime, s.UserID, i.AttemptID, i.InteractionID, i.WrapRevision, fp[:], i.RequestID, digest[:], kind, id, label, i.Note, i.DelayMinutes).Scan(&result.Outcome, &target, &revision, &deferred, &due)
	if invalid != nil && (err != nil || result.Outcome != "replayed" && result.Outcome != "pending") {
		writeError(w, invalid)
		return
	}
	if errors.Is(err, sql.ErrNoRows) || result.Outcome == "denied" {
		writeError(w, routing.ErrNotFound)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	switch result.Outcome {
	case "pending":
		if target.Valid || revision.Valid || deferred.Valid || due.Valid || tx.Commit() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		write(w, http.StatusAccepted, map[string]any{"outcome": "pending", "interactionId": i.InteractionID, "requestId": i.RequestID})
		return
	case "conflict":
		writeError(w, routing.ErrConflict)
		return
	case "exhausted":
		write(w, http.StatusConflict, map[string]string{"error": "the callback has reached its attempt limit"})
		return
	case "stored", "replayed":
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	start, end := deferred.Time.UTC(), due.Time.UTC()
	if !target.Valid || target.String != i.InteractionID || !revision.Valid ||
		(revision.Int64 != i.WrapRevision+1 && (result.Outcome != "replayed" || revision.Int64 != i.WrapRevision+2)) ||
		!deferred.Valid || !due.Valid || !validCallbackStationServiceTime(start) || !validCallbackStationServiceTime(end) || !end.After(start) ||
		i.DelayMinutes != nil && end.Sub(start) != time.Duration(*i.DelayMinutes)*time.Minute || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	result.InteractionID, result.Revision, result.DeferredAt, result.DueAt = target.String, revision.Int64, start, end
	write(w, http.StatusOK, result)
}
