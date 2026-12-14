package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/voicewire"
)

func newCallbackPhysicalConnectedEndClaimHandler(db *sql.DB) http.Handler {
	return callbackPhysicalConnectedEndClaimHandler(db, callbackPhysicalEndWorkerRole, callbackPhysicalEndScope{})
}

func callbackPhysicalConnectedEndClaimHandler(db *sql.DB, role string, scope callbackPhysicalEndScope) http.Handler {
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
		var input voicewire.CallbackPhysicalEndClaimRequest
		if readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalConnectedEndClaimPath, &input) == nil {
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
			log.Print("physical callback connected End worker database transaction could not start")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		result, err := claimCallbackPhysicalConnectedEnd(ctx, tx, sha256.Sum256(leaf.Raw), input)
		var postgres *pgconn.PgError
		if errors.As(err, &postgres) {
			log.Printf("physical callback connected End worker claim failed with SQLSTATE %s", postgres.Code)
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			log.Print("physical callback connected End worker did not obtain an exact database claim result")
		}
		if !callbackStationServiceOutcome(w, result.Outcome, err) {
			return
		}
		if !connectedEndClaimCurrent(result, time.Now()) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if tx.Commit() != nil {
			log.Print("physical callback connected End worker database commit failed")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if !connectedEndClaimCurrent(result, time.Now()) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		write(w, http.StatusOK, result)
	})
}

func connectedEndClaimCurrent(result voicewire.CallbackPhysicalConnectedEndClaimResponse, sample time.Time) bool {
	return result.Outcome == "replayed" || (result.Outcome == "stored" && result.RequestedAt != nil && result.Deadline != nil &&
		!sample.Before(*result.RequestedAt) && sample.Before(*result.Deadline))
}

func claimCallbackPhysicalConnectedEnd(ctx context.Context, tx *sql.Tx, fingerprint [32]byte,
	input voicewire.CallbackPhysicalEndClaimRequest) (voicewire.CallbackPhysicalConnectedEndClaimResponse, error) {
	var result voicewire.CallbackPhysicalConnectedEndClaimResponse
	var tenant, attempt, runtime, request, grant, core, boot, station, recipient, lease sql.NullString
	var digest, scopeDigest []byte
	var sequence sql.NullInt64
	var bridge, requested, deadline, setup, connected sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT outcome,tenant_id,attempt_id,runtime_id,request_id,bridge_grant_id,switch_core,
		adapter_boot,station_leg,recipient_leg,token_digest,bridge_sequence,bridge_commit_at,requested_at,deadline,
		connected_lease_id,connected_scope_digest,setup_until,connected_until
		FROM v2_voice.pilot_claim_callback_physical_connected_end($1,$2,$3,$4,$5)`,
		fingerprint[:], input.Tenant, input.Attempt, input.Runtime, input.Request).
		Scan(&result.Outcome, &tenant, &attempt, &runtime, &request, &grant, &core, &boot, &station, &recipient,
			&digest, &sequence, &bridge, &requested, &deadline, &lease, &scopeDigest, &setup, &connected)
	if err != nil {
		return result, err
	}
	present := 0
	for _, field := range []sql.NullString{tenant, attempt, runtime, request, grant, core, boot, station, recipient, lease} {
		if field.Valid {
			present++
		}
	}
	switch result.Outcome {
	case "replayed":
		if present == 0 && digest == nil && scopeDigest == nil && !sequence.Valid && !bridge.Valid &&
			!requested.Valid && !deadline.Valid && !setup.Valid && !connected.Valid {
			return result, nil
		}
	case "stored":
		if present == 10 && len(digest) == sha256.Size && len(scopeDigest) == sha256.Size && sequence.Valid &&
			bridge.Valid && requested.Valid && deadline.Valid && setup.Valid && connected.Valid {
			result.Tenant, result.Attempt, result.Runtime, result.Request = tenant.String, attempt.String, runtime.String, request.String
			result.BridgeGrantID, result.SwitchCore, result.AdapterBoot = grant.String, core.String, boot.String
			result.Station, result.Recipient = station.String, recipient.String
			result.TokenDigest, result.BridgeSequence = hex.EncodeToString(digest), sequence.Int64
			bridgeAt, requestedAt, cutoff := bridge.Time.UTC(), requested.Time.UTC(), deadline.Time.UTC()
			result.BridgeCommitAt, result.RequestedAt, result.Deadline = &bridgeAt, &requestedAt, &cutoff
			setupUntil, connectedUntil := setup.Time.UTC(), connected.Time.UTC()
			result.ConnectedLeaseID, result.ConnectedScopeDigest = lease.String, hex.EncodeToString(scopeDigest)
			result.SetupUntil, result.ConnectedUntil = &setupUntil, &connectedUntil
			if result.Matches(input) {
				return result, nil
			}
		}
	}
	return voicewire.CallbackPhysicalConnectedEndClaimResponse{}, errors.New("invalid physical callback connected End claim result")
}
