package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/voicewire"
)

func newCallbackPhysicalEndDispatchHandler(db *sql.DB) http.Handler {
	return callbackPhysicalEndDispatchHandler(db, callbackPhysicalEndWorkerRole, callbackPhysicalEndScope{})
}

func callbackPhysicalEndDispatchHandler(db *sql.DB, role string, scope callbackPhysicalEndScope) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalEndWorkerName)
		if db == nil || leaf == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var input voicewire.CallbackPhysicalEndDispatchRequest
		if readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalEndDispatchPath, &input) == nil {
			return
		}
		if !input.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !scope.allows(input.Tenant, input.Runtime) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		tx, err := beginCallbackStationServiceTransaction(ctx, db, role)
		if err != nil {
			log.Print("physical callback End dispatch database transaction could not start")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		var work voicewire.CallbackPhysicalEndDispatchWork
		fingerprint := sha256.Sum256(leaf.Raw)
		after := sql.NullString{String: input.After, Valid: input.After != ""}
		err = tx.QueryRowContext(ctx, `SELECT tenant_id,runtime_id,attempt_id,request_id,phase,deadline
			FROM v2_voice.pilot_next_callback_physical_end($1,$2,$3,$4)`,
			fingerprint[:], input.Tenant, input.Runtime, after).
			Scan(&work.Tenant, &work.Runtime, &work.Attempt, &work.Request, &work.Phase, &work.Deadline)
		var result voicewire.CallbackPhysicalEndDispatchResponse
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			var postgres *pgconn.PgError
			if errors.As(err, &postgres) {
				log.Printf("physical callback End dispatch failed with SQLSTATE %s", postgres.Code)
			} else {
				log.Print("physical callback End dispatch did not obtain a database result")
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		default:
			work.Deadline = work.Deadline.UTC()
			if !work.Matches(input) {
				log.Print("physical callback End dispatch did not obtain exact work")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			result.Work = &work
		}
		if tx.Commit() != nil {
			log.Print("physical callback End dispatch database commit failed")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if result.Work != nil && !time.Now().Before(result.Work.Deadline) {
			result.Work = nil
		}
		write(w, http.StatusOK, result)
	})
}
