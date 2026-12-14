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
	callbackBridgePilotProofRole = "v2_callback_bridge_proof_runtime_qa"
	callbackBridgePilotGrantRole = "v2_callback_bridge_grant_runtime_qa"
	callbackBridgePilotProofProc = "v2_voice.pilot_record_callback_bridge_proof(bytea,bytea,bytea)"
	callbackBridgePilotGrantProc = "v2_voice.pilot_consume_callback_bridge_grant(bytea,uuid,uuid,uuid,uuid,bytea)"
)

type callbackBridgePilotService struct {
	proofDB *sql.DB
	grantDB *sql.DB
}

func newCallbackBridgePilotService(ctx context.Context, proofDB, grantDB *sql.DB) (*callbackBridgePilotService, error) {
	if proofDB == nil || grantDB == nil || proofDB == grantDB {
		return nil, errors.New("callback bridge pilot requires separate proof and grant database pools")
	}
	if err := requireCallbackStationDatabaseAuthority(ctx, proofDB, callbackBridgePilotProofRole, callbackBridgePilotProofProc); err != nil {
		return nil, err
	}
	if err := requireCallbackStationDatabaseAuthority(ctx, grantDB, callbackBridgePilotGrantRole, callbackBridgePilotGrantProc); err != nil {
		return nil, err
	}
	return &callbackBridgePilotService{proofDB: proofDB, grantDB: grantDB}, nil
}

func (service *callbackBridgePilotService) privateHandler(fallback http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var purpose string
		var handle func(http.ResponseWriter, *http.Request, [sha256.Size]byte)
		switch r.URL.Path {
		case voicewire.CallbackBridgePilotProofPath:
			purpose, handle = voicewire.CallbackBridgePilotProofName, service.recordProof
		case voicewire.CallbackBridgePilotGrantPath:
			purpose, handle = voicewire.CallbackBridgePilotGrantName, service.consumeGrant
		default:
			fallback.ServeHTTP(w, r)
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
		handle(w, r, sha256.Sum256(leaf.Raw))
	})
}

func (service *callbackBridgePilotService) recordProof(w http.ResponseWriter, r *http.Request, fingerprint [sha256.Size]byte) {
	var proof voicewire.CallbackBridgePilotProof
	body := readCallbackStationServiceRequest(w, r, voicewire.CallbackBridgePilotProofPath, &proof)
	if body == nil {
		return
	}
	if !proof.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, service.proofDB, callbackBridgePilotProofRole)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()

	expected := sha256.Sum256(body)
	var response voicewire.CallbackBridgePilotProofResponse
	var digest []byte
	var recorded sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,digest,recorded_at FROM v2_voice.pilot_record_callback_bridge_proof($1,$2,$3)`,
		fingerprint[:], body, expected[:]).Scan(&response.Outcome, &digest, &recorded)
	if !callbackStationServiceOutcome(w, response.Outcome, err) {
		return
	}
	recordedAt := recorded.Time.UTC()
	if !recorded.Valid || !validCallbackStationServiceTime(recordedAt) || recordedAt.Before(proof.ObservedAt) || !bytes.Equal(digest, expected[:]) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	response.Digest, response.RecordedAt = hex.EncodeToString(digest), &recordedAt
	write(w, http.StatusOK, response)
}

func (service *callbackBridgePilotService) consumeGrant(w http.ResponseWriter, r *http.Request, fingerprint [sha256.Size]byte) {
	var input voicewire.CallbackBridgePilotGrantRequest
	if readCallbackStationServiceRequest(w, r, voicewire.CallbackBridgePilotGrantPath, &input) == nil {
		return
	}
	expected, valid := input.Digest()
	if !valid {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, service.grantDB, callbackBridgePilotGrantRole)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()

	var response voicewire.CallbackBridgePilotGrantResponse
	var id, tenant, attempt, runtime, request, core, boot, station, recipient sql.NullString
	var digest sql.Null[[]byte]
	var original, cutoff sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,grant_id,tenant_id,attempt_id,runtime_id,request_id,switch_core,adapter_boot,
		station_leg,recipient_leg,proof_digest,original_deadline,execute_until
		FROM v2_voice.pilot_consume_callback_bridge_grant($1,$2,$3,$4,$5,$6)`, fingerprint[:], input.Tenant,
		input.Attempt, input.Runtime, input.Request, expected[:]).Scan(&response.Outcome, &id, &tenant, &attempt, &runtime, &request,
		&core, &boot, &station, &recipient, &digest, &original, &cutoff)
	if !callbackStationServiceOutcome(w, response.Outcome, err) {
		return
	}
	stored := response.Outcome == "stored"
	for _, value := range []sql.NullString{id, tenant, attempt, runtime, request, core, boot, station, recipient} {
		if value.Valid != stored {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	if digest.Valid != stored || original.Valid != stored || cutoff.Valid != stored {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if stored {
		originalUTC, cutoffUTC := original.Time.UTC(), cutoff.Time.UTC()
		response.GrantID, response.Tenant, response.Attempt = id.String, tenant.String, attempt.String
		response.Runtime, response.Request, response.SwitchCore, response.AdapterBoot = runtime.String, request.String, core.String, boot.String
		response.Station, response.Recipient = station.String, recipient.String
		response.ProofDigest = hex.EncodeToString(digest.V)
		response.OriginalDeadline, response.ExecuteUntil = &originalUTC, &cutoffUTC
		if !response.Matches(input) || !time.Now().Before(cutoffUTC) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	if err := tx.Commit(); err != nil || stored && !time.Now().Before(*response.ExecuteUntil) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, response)
}
