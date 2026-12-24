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
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const (
	callbackPhysicalEndPath       = "/api/agent/voice/callback/end"
	callbackPhysicalEndWorkerRole = "v2_callback_physical_end_worker_qa"
)

type callbackPhysicalEndRequest struct {
	AttemptID      string `json:"attemptId"`
	InteractionID  string `json:"interactionId"`
	PickupRevision int64  `json:"pickupRevision"`
	RequestID      string `json:"requestId"`
}

type callbackPhysicalEndResponse struct {
	Outcome     string     `json:"outcome"`
	State       string     `json:"state,omitempty"`
	Revision    int64      `json:"revision,omitempty"`
	RequestedAt *time.Time `json:"requestedAt,omitempty"`
	Deadline    *time.Time `json:"deadline,omitempty"`
}

func (app *application) callbackPhysicalEndAvailable(tenant string) bool {
	link := app.callbackBrowserLink
	return (app.callbackPhysicalEndEnabled || app.callbackPhysicalConnectedEndEnabled) && app.callbackBrowserPendingAvailable() &&
		app.routingDB != nil && link != nil && link.physicalPickup && link.activeFor(tenant) &&
		(app.callbackPhysicalOwner == nil || app.callbackPhysicalOwner.tenant == tenant)
}

func (app *application) requestCallbackPhysicalEnd(w http.ResponseWriter, r *http.Request, owner identity.Session) {
	w.Header().Set("Cache-Control", "no-store")
	if !app.callbackPhysicalEndAvailable(owner.TenantID) || r.URL.EscapedPath() != callbackPhysicalEndPath ||
		r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.NotFound(w, r)
		return
	}
	if r.Host != app.host || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != app.origin {
		writeError(w, errAccess)
		return
	}
	var input callbackPhysicalEndRequest
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	if !voicewire.IsUUID(input.AttemptID) || !voicewire.IsUUID(input.InteractionID) ||
		!voicewire.IsUUID(input.RequestID) || input.PickupRevision < 1 {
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
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	var result callbackPhysicalEndResponse
	var state sql.NullString
	var revision sql.NullInt64
	var requested, deadline sql.NullTime
	query := `SELECT outcome,state,revision,requested_at,deadline
		FROM v2_voice.pilot_request_callback_physical_end($1,$2,$3,$4,$5,$6,$7)`
	if app.callbackPhysicalConnectedEndEnabled {
		query = `SELECT outcome,state,revision,requested_at,deadline
		FROM v2_voice.pilot_dispatch_callback_physical_end($1,$2,$3,$4,$5,$6,$7)`
	}
	args := []any{owner.TenantID, owner.UserID, input.AttemptID, input.InteractionID, input.PickupRevision, input.RequestID, fingerprint[:]}
	if app.privateCallbackFor(owner.TenantID) {
		query = "SELECT outcome,state,revision,requested_at,deadline FROM v2_voice.request_private_end($1,$2,$3,$4,$5,$6,$7)"
		if app.callbackBrowserLink.connectedV2() {
			query = "SELECT outcome,state,revision,requested_at,deadline FROM v2_voice.request_connected_end_v2($1,$2,$3,$4,$5,$6,$7)"
		}
	} else if app.callbackPhysicalOwner != nil {
		query = `SELECT outcome,state,revision,requested_at,deadline
		FROM v2_voice.installed_dispatch_callback_physical_end($1,$8,$2,$3,$4,$5,$6,$7)`
		args = append(args, app.callbackPhysicalOwner.runtime)
	}
	err = tx.QueryRowContext(ctx, query, args...).Scan(&result.Outcome, &state, &revision, &requested, &deadline)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, routing.ErrNotFound)
		return
	}
	if err != nil || !result.accept(input, state, revision, requested, deadline) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if result.Outcome == "conflict" {
		writeError(w, routing.ErrConflict)
		return
	}
	if tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}

func (result *callbackPhysicalEndResponse) accept(input callbackPhysicalEndRequest, state sql.NullString, revision sql.NullInt64, requested, deadline sql.NullTime) bool {
	switch result.Outcome {
	case "replayed", "conflict":
		return !state.Valid && !revision.Valid && !requested.Valid && !deadline.Valid
	case "stored":
		start, cutoff := requested.Time.UTC(), deadline.Time.UTC()
		if !state.Valid || state.String != "end_requested" || !revision.Valid || revision.Int64 != input.PickupRevision ||
			!requested.Valid || !deadline.Valid || !validCallbackStationServiceTime(start) ||
			!validCallbackStationServiceTime(cutoff) || !cutoff.After(start) || cutoff.Sub(start) > 15*time.Second {
			return false
		}
		result.State, result.Revision = state.String, revision.Int64
		result.RequestedAt, result.Deadline = &start, &cutoff
		return true
	default:
		return false
	}
}

func newCallbackPhysicalEndClaimHandler(db *sql.DB) http.Handler {
	return callbackPhysicalEndClaimHandler(db, callbackPhysicalEndWorkerRole, callbackPhysicalEndScope{})
}

func callbackPhysicalEndClaimHandler(db *sql.DB, role string, scope callbackPhysicalEndScope) http.Handler {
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
		if readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalEndClaimPath, &input) == nil {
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
			log.Printf("physical callback End worker database transaction could not start")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		fingerprint := sha256.Sum256(leaf.Raw)
		result, err := claimCallbackPhysicalEnd(ctx, tx, fingerprint, input)
		var postgres *pgconn.PgError
		if errors.As(err, &postgres) {
			log.Printf("physical callback End worker claim failed with SQLSTATE %s", postgres.Code)
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			log.Printf("physical callback End worker did not obtain an exact database claim result")
		}
		if !callbackStationServiceOutcome(w, result.Outcome, err) {
			return
		}
		if result.Outcome == "stored" && !time.Now().Before(*result.Deadline) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if tx.Commit() != nil {
			log.Printf("physical callback End worker database commit failed")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if result.Outcome == "stored" && !time.Now().Before(*result.Deadline) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		write(w, http.StatusOK, result)
	})
}

func claimCallbackPhysicalEnd(ctx context.Context, tx *sql.Tx, fingerprint [32]byte, input voicewire.CallbackPhysicalEndClaimRequest) (voicewire.CallbackPhysicalEndClaimResponse, error) {
	var result voicewire.CallbackPhysicalEndClaimResponse
	var tenant, attempt, runtime, request, grant, core, boot, station, recipient sql.NullString
	var digest []byte
	var sequence sql.NullInt64
	var bridge, requested, deadline sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT outcome,tenant_id,attempt_id,runtime_id,request_id,bridge_grant_id,switch_core,
		adapter_boot,station_leg,recipient_leg,token_digest,bridge_sequence,bridge_commit_at,requested_at,deadline
		FROM v2_voice.pilot_claim_callback_physical_end($1,$2,$3,$4,$5)`,
		fingerprint[:], input.Tenant, input.Attempt, input.Runtime, input.Request).
		Scan(&result.Outcome, &tenant, &attempt, &runtime, &request, &grant, &core, &boot, &station,
			&recipient, &digest, &sequence, &bridge, &requested, &deadline)
	if err != nil {
		return result, err
	}
	present := 0
	for _, field := range []sql.NullString{tenant, attempt, runtime, request, grant, core, boot, station, recipient} {
		if field.Valid {
			present++
		}
	}
	switch result.Outcome {
	case "replayed", "conflict":
		if present == 0 && digest == nil && !sequence.Valid && !bridge.Valid && !requested.Valid && !deadline.Valid {
			return result, nil
		}
	case "stored":
		if present == 9 && len(digest) == sha256.Size && sequence.Valid && bridge.Valid && requested.Valid && deadline.Valid {
			result.Tenant, result.Attempt, result.Runtime, result.Request = tenant.String, attempt.String, runtime.String, request.String
			result.BridgeGrantID, result.SwitchCore, result.AdapterBoot = grant.String, core.String, boot.String
			result.Station, result.Recipient, result.TokenDigest, result.BridgeSequence = station.String, recipient.String, hex.EncodeToString(digest), sequence.Int64
			bridgeAt, requestedAt, cutoff := bridge.Time.UTC(), requested.Time.UTC(), deadline.Time.UTC()
			result.BridgeCommitAt, result.RequestedAt, result.Deadline = &bridgeAt, &requestedAt, &cutoff
			if result.Matches(input) {
				return result, nil
			}
		}
	}
	return voicewire.CallbackPhysicalEndClaimResponse{}, errors.New("invalid physical callback End claim result")
}
