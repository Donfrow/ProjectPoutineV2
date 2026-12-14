package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	callbackPlatformFaultReportRole = "v2_callback_platform_fault_report_runtime_qa"
	callbackPlatformFaultApplyRole  = "v2_callback_platform_fault_apply_runtime_qa"
)

func newCallbackPlatformFaultHandler(report, apply *sql.DB) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var purpose, role string
		var db *sql.DB
		var handle func(http.ResponseWriter, *http.Request, *sql.Tx, [32]byte)
		switch r.URL.Path {
		case voicewire.CallbackPlatformFaultReportPath:
			purpose, role, db, handle = voicewire.CallbackPlatformFaultReportName, callbackPlatformFaultReportRole, report, recordCallbackPlatformFault
		case voicewire.CallbackPlatformFaultApplyPath:
			purpose, role, db, handle = voicewire.CallbackPlatformFaultApplyName, callbackPlatformFaultApplyRole, apply, applyCallbackPlatformFault
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		leaf := callbackStationVerifiedLeaf(r.TLS, purpose)
		if leaf == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if db == nil || report == apply {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		tx, err := beginCallbackStationServiceTransaction(ctx, db, role)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		handle(w, r.WithContext(ctx), tx, sha256.Sum256(leaf.Raw))
	})
}

func recordCallbackPlatformFault(w http.ResponseWriter, r *http.Request, tx *sql.Tx, fingerprint [32]byte) {
	var input voicewire.CallbackPlatformFaultReport
	body := readCallbackStationServiceRequest(w, r, voicewire.CallbackPlatformFaultReportPath, &input)
	if body == nil {
		return
	}
	if !input.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var output voicewire.CallbackPlatformFaultReceipt
	var digest []byte
	var recorded sql.NullTime
	expected := sha256.Sum256(body)
	err := tx.QueryRowContext(r.Context(), `SELECT outcome,digest,recorded_at
		FROM v2_voice.pilot_record_callback_platform_fault($1,$2,$3)`, fingerprint[:], body, expected[:]).
		Scan(&output.Outcome, &digest, &recorded)
	if !callbackStationServiceOutcome(w, output.Outcome, err) {
		return
	}
	output.Digest = hex.EncodeToString(digest)
	instant := recorded.Time.UTC()
	if output.Digest != hex.EncodeToString(expected[:]) || !recorded.Valid || !validCallbackStationServiceTime(instant) ||
		instant.Before(input.ObservedAt) || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	output.RecordedAt = &instant
	write(w, http.StatusOK, output)
}

func applyCallbackPlatformFault(w http.ResponseWriter, r *http.Request, tx *sql.Tx, fingerprint [32]byte) {
	var input voicewire.CallbackPlatformFaultApply
	if readCallbackStationServiceRequest(w, r, voicewire.CallbackPlatformFaultApplyPath, &input) == nil {
		return
	}
	digest, ok := input.DigestBytes()
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var output voicewire.CallbackPlatformFaultOutcome
	var count, revision sql.NullInt64
	var state sql.NullString
	var due, occurred sql.NullTime
	err := tx.QueryRowContext(r.Context(), `SELECT outcome,platform_fault_count,interaction_state,revision,due_at,occurred_at
		FROM v2_voice.pilot_apply_callback_platform_fault($1,$2,$3,$4)`, fingerprint[:], input.Tenant, input.Attempt, digest[:]).
		Scan(&output.Outcome, &count, &state, &revision, &due, &occurred)
	if !callbackStationServiceOutcome(w, output.Outcome, err) {
		return
	}
	output.FaultCount, output.State, output.Revision = count.Int64, state.String, revision.Int64
	if due.Valid {
		instant := due.Time.UTC()
		output.DueAt = &instant
	}
	if occurred.Valid {
		instant := occurred.Time.UTC()
		output.OccurredAt = &instant
	}
	if !count.Valid || !state.Valid || !revision.Valid || !output.Valid() || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, output)
}
