package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const (
	callbackManualDeferralPath = "/api/agent/voice/callback/call-later"
	callbackManualDeferralRole = "v2_callback_manual_deferral_runtime_qa"
)

type callbackManualDeferralRequest struct {
	PolicyRevision *int64 `json:"policyRevision,omitempty"`
	ReasonID       string `json:"reasonId,omitempty"`
	ReasonCode     string `json:"reasonCode,omitempty"`
	FreeText       string `json:"freeText,omitempty"`
	Note           string `json:"note,omitempty"`
	DelayMinutes   *int   `json:"delayMinutes,omitempty"`
	AttemptID      string `json:"attemptId"`
	InteractionID  string `json:"interactionId"`
	WrapRevision   int64  `json:"wrapRevision"`
	RequestID      string `json:"requestId"`
}

type callbackManualDeferralResponse struct {
	Outcome      string    `json:"outcome"`
	AttemptCount int64     `json:"attemptCount"`
	DueAt        time.Time `json:"dueAt"`
	Revision     int64     `json:"revision"`
	OccurredAt   time.Time `json:"occurredAt"`
}

func (app *application) callbackManualDeferralHandler(db *sql.DB) http.Handler {
	return app.authorized("agent", func(w http.ResponseWriter, r *http.Request, owner identity.Session) {
		w.Header().Set("Cache-Control", "no-store")
		if app.system || r.URL.EscapedPath() != callbackManualDeferralPath || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Host != app.host || r.Header.Get("Origin") != app.origin || len(r.Header.Values("Origin")) != 1 {
			writeError(w, errAccess)
			return
		}
		var input callbackManualDeferralRequest
		if !decodeBounded(w, r, &input, 1024) {
			return
		}
		if !voicewire.IsUUID(input.AttemptID) || !voicewire.IsUUID(input.InteractionID) || !voicewire.IsUUID(input.RequestID) ||
			input.WrapRevision <= 0 || input.WrapRevision == 1<<63-1 || input.hasOptions() || input.PolicyRevision != nil {
			writeError(w, errInput)
			return
		}
		if db == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		applyCallbackManualDeferral(w, r, owner, db, input)
	})
}

func applyCallbackManualDeferral(w http.ResponseWriter, r *http.Request, owner identity.Session, db *sql.DB, input callbackManualDeferralRequest) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, db, callbackManualDeferralRole)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	var response callbackManualDeferralResponse
	var count, revision sql.NullInt64
	var due, occurred sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,attempt_count,due_at,revision,occurred_at
		FROM v2_voice.pilot_apply_callback_manual_deferral($1,$2,$3,$4,$5,$6,$7,$8)`, owner.TenantID, owner.UserID,
		input.AttemptID, input.InteractionID, input.WrapRevision, fingerprint[:], input.RequestID, "customer_requested").
		Scan(&response.Outcome, &count, &due, &revision, &occurred)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, routing.ErrNotFound)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if response.Outcome == "conflict" || response.Outcome == "exhausted" {
		if count.Valid || revision.Valid || due.Valid || occurred.Valid {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if response.Outcome == "exhausted" {
			write(w, http.StatusConflict, map[string]string{"error": "the callback has reached its attempt limit"})
			return
		}
		writeError(w, routing.ErrConflict)
		return
	}
	dueAt, occurredAt := due.Time.UTC(), occurred.Time.UTC()
	if (response.Outcome != "stored" && response.Outcome != "replayed") || !count.Valid || count.Int64 <= 0 ||
		!revision.Valid || revision.Int64 != input.WrapRevision+1 || !due.Valid || !occurred.Valid ||
		!validCallbackStationServiceTime(dueAt) || !validCallbackStationServiceTime(occurredAt) || !dueAt.After(occurredAt) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	response.AttemptCount, response.Revision = count.Int64, revision.Int64
	response.DueAt, response.OccurredAt = dueAt, occurredAt
	write(w, http.StatusOK, response)
}
