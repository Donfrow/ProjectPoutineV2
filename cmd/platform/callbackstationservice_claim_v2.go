package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	callbackStationServiceClaimV2Path       = voicewire.CallbackStationClaimV2Path
	callbackStationServiceClaimV2Proc       = "v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid)"
	callbackStationServiceLinkedClaimV2Proc = "v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea)"
	callbackStationServiceClaimV2Select     = `SELECT outcome,tenant_id,attempt_id,runtime_id,request_id,binding,queue_id,switch_core,
		adapter_boot,observation_id,token_digest,issued_at,deadline FROM `
)

type callbackStationServiceClaimV2Response = voicewire.CallbackStationClaimV2Response

type callbackStationServiceClaimV2Record struct {
	outcome                           string
	tenant, attempt, runtime, request sql.NullString
	binding, queue, core, adapter     sql.NullString
	observation                       sql.NullString
	tokenDigest                       []byte
	issuedAt, deadline                sql.NullTime
}

func (service *callbackStationService) claimV2(w http.ResponseWriter, r *http.Request, fingerprint [32]byte) {
	var input callbackStationServiceClaim
	if readCallbackStationServiceRequest(w, r, callbackStationServiceClaimV2Path, &input) == nil {
		return
	}
	if !input.valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if service.activation != nil && !service.activation.allowsScope(input.Tenant, input.Runtime) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	statement := callbackStationServiceClaimV2Select + `v2_voice.claim_callback_station_service_v2($1,$2,$3,$4,$5)`
	args := []any{fingerprint[:], input.Tenant, input.Attempt, input.Runtime, input.Request}
	var readinessCutoff time.Time
	var browserEpoch int64
	var browserProof [32]byte
	if service.browserLink != nil {
		if epoch, proof, readyUntil, ok := service.browserLink.claimProof(ctx, input); ok {
			readyUntil = readyUntil.UTC()
			if epoch <= 0 || proof == ([32]byte{}) || !validCallbackStationServiceTime(readyUntil) || !readyUntil.After(time.Now()) {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			readinessCutoff = readyUntil
			browserEpoch, browserProof = epoch, proof
			statement = callbackStationServiceClaimV2Select + `v2_voice.claim_callback_station_service_v2($1,$2,$3,$4,$5,$6,$7)`
			if service.browserLink.privateClaim != ([32]byte{}) {
				if service.activation == nil || service.browserLink.privateClaim != fingerprint {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				statement = callbackStationServiceClaimV2Select + `v2_voice.claim_private_station_v2($1,$2,$3,$4,$5,$6,$7)`
			}
			args = append(args, epoch, proof[:])
		}
	}
	if service.activation != nil && readinessCutoff.IsZero() {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	tx, err := beginCallbackStationServiceTransaction(ctx, service.claimDB, callbackStationServiceExecutor)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	record, err := readCallbackStationClaimV2(ctx, tx, statement, args)
	if !readinessCutoff.IsZero() && callbackStationClaimLockUnavailable(err) {
		// An acknowledged rollback is required before repeating any guarded SQL.
		// A commit error below is deliberately outside this path.
		if tx.Rollback() != nil || ctx.Err() != nil || !readinessCutoff.After(time.Now()) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		retryCtx, stopRetry := context.WithDeadline(ctx, readinessCutoff)
		defer stopRetry()
		epoch, proof, limit, ok := service.browserLink.claimProof(retryCtx, input)
		if !ok || epoch != browserEpoch || proof != browserProof || !limit.Equal(readinessCutoff) || retryCtx.Err() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		tx, err = beginCallbackStationServiceTransaction(retryCtx, service.claimDB, callbackStationServiceExecutor)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		record, err = readCallbackStationClaimV2(retryCtx, tx, statement, args)
	}
	if !callbackStationServiceOutcome(w, record.outcome, err) {
		return
	}
	result, ok := record.response(input)
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if result.Outcome == "stored" && !readinessCutoff.IsZero() {
		if !readinessCutoff.After(*result.IssuedAt) || readinessCutoff.After(*result.Deadline) ||
			readinessCutoff.Sub(*result.IssuedAt) > voicewire.CallbackStationBrowserReadyLimit {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		result.BrowserReadyUntil = &readinessCutoff
	}
	executable := func() bool {
		now := time.Now()
		return result.Deadline == nil ||
			(result.Deadline.After(now) && (result.BrowserReadyUntil == nil || result.BrowserReadyUntil.After(now)))
	}
	if !executable() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !executable() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}

func readCallbackStationClaimV2(ctx context.Context, tx *sql.Tx, statement string, args []any) (callbackStationServiceClaimV2Record, error) {
	var record callbackStationServiceClaimV2Record
	err := tx.QueryRowContext(ctx, statement, args...).
		Scan(&record.outcome, &record.tenant, &record.attempt, &record.runtime, &record.request, &record.binding, &record.queue,
			&record.core, &record.adapter, &record.observation, &record.tokenDigest, &record.issuedAt, &record.deadline)
	return record, err
}

func callbackStationClaimLockUnavailable(err error) bool {
	var state interface{ SQLState() string }
	return errors.As(err, &state) && state.SQLState() == "55P03"
}

func (record callbackStationServiceClaimV2Record) response(input callbackStationServiceClaim) (callbackStationServiceClaimV2Response, bool) {
	ids := [...]sql.NullString{
		record.tenant, record.attempt, record.runtime, record.request, record.binding, record.queue,
		record.core, record.adapter, record.observation,
	}
	if record.outcome == "replayed" {
		if record.tokenDigest != nil || record.issuedAt.Valid || record.deadline.Valid {
			return callbackStationServiceClaimV2Response{}, false
		}
		for _, id := range ids {
			if id.Valid {
				return callbackStationServiceClaimV2Response{}, false
			}
		}
		return callbackStationServiceClaimV2Response{Outcome: record.outcome}, true
	}
	if record.outcome != "stored" || record.tenant.String != input.Tenant || record.attempt.String != input.Attempt ||
		record.runtime.String != input.Runtime || record.request.String != input.Request {
		return callbackStationServiceClaimV2Response{}, false
	}
	for _, id := range ids {
		if !id.Valid || !voicewire.IsUUID(id.String) {
			return callbackStationServiceClaimV2Response{}, false
		}
	}
	var zeroDigest [sha256.Size]byte
	issuedAt, deadline := record.issuedAt.Time.UTC(), record.deadline.Time.UTC()
	if len(record.tokenDigest) != sha256.Size || bytes.Equal(record.tokenDigest, zeroDigest[:]) ||
		!record.issuedAt.Valid || !record.deadline.Valid || !validCallbackStationServiceTime(issuedAt) ||
		!validCallbackStationServiceTime(deadline) || !issuedAt.Before(deadline) {
		return callbackStationServiceClaimV2Response{}, false
	}
	return callbackStationServiceClaimV2Response{
		Outcome: record.outcome, Tenant: record.tenant.String, Attempt: record.attempt.String,
		Runtime: record.runtime.String, Request: record.request.String, Binding: record.binding.String, Queue: record.queue.String,
		SwitchCore: record.core.String, AdapterBoot: record.adapter.String, ObservationID: record.observation.String,
		TokenDigest: hex.EncodeToString(record.tokenDigest), IssuedAt: &issuedAt, Deadline: &deadline,
	}, true
}
