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

const callbackPhysicalBridgeGrantRole = "v2_callback_physical_bridge_grant_runtime_qa"

func newCallbackPhysicalBridgeGrantHandler(db *sql.DB) http.Handler {
	return callbackPhysicalBridgeGrantHandler(db, callbackPhysicalBridgeGrantRole)
}

func callbackPhysicalBridgeGrantHandler(db *sql.DB, role string) http.Handler {
	return scopedCallbackPhysicalBridgeGrantHandler(db, role, callbackPhysicalEndScope{})
}

func scopedCallbackPhysicalBridgeGrantHandler(db *sql.DB, role string, scope callbackPhysicalEndScope) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalBridgeGrantName)
		if leaf == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		issueCallbackPhysicalBridgeGrant(w, r, db, role, scope, sha256.Sum256(leaf.Raw))
	})
}

func issueCallbackPhysicalBridgeGrant(w http.ResponseWriter, r *http.Request, db *sql.DB, role string,
	scope callbackPhysicalEndScope, fingerprint [sha256.Size]byte) {
	var input voicewire.CallbackPhysicalBridgeGrantRequest
	if readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalBridgeGrantPath, &input) == nil {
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
	if db == nil {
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

	proof, _ := hex.DecodeString(input.ProofDigest)
	anchor, _ := hex.DecodeString(input.AnchorDigest)
	v4, _ := hex.DecodeString(input.V4GrantDigest)
	envelope, _ := hex.DecodeString(input.EnvelopeDigest)
	var response voicewire.CallbackPhysicalBridgeGrantResponse
	var ids [9]sql.NullString
	var digests [4][]byte
	var original, cutoff sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,grant_id,tenant_id,attempt_id,runtime_id,request_id,switch_core,adapter_boot,
		station_leg,recipient_leg,proof_digest,anchor_digest,v4_grant_digest,envelope_digest,original_deadline,execute_until
		FROM v2_voice.pilot_issue_callback_physical_bridge_grant($1,$2,$3,$4,$5,$6,$7,$8,$9)`, fingerprint[:],
		input.Tenant, input.Attempt, input.Runtime, input.Request, proof, anchor, v4, envelope).
		Scan(&response.Outcome, &ids[0], &ids[1], &ids[2], &ids[3], &ids[4], &ids[5], &ids[6], &ids[7], &ids[8],
			&digests[0], &digests[1], &digests[2], &digests[3], &original, &cutoff)
	if !callbackStationServiceOutcome(w, response.Outcome, err) {
		return
	}
	stored := response.Outcome == "stored"
	for _, value := range ids {
		if value.Valid != stored {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	for _, digest := range digests {
		if (stored && len(digest) != sha256.Size) || (!stored && digest != nil) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	if original.Valid != stored || cutoff.Valid != stored {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if stored {
		response.GrantID, response.Tenant, response.Attempt = ids[0].String, ids[1].String, ids[2].String
		response.Runtime, response.Request, response.SwitchCore, response.AdapterBoot = ids[3].String, ids[4].String, ids[5].String, ids[6].String
		response.Station, response.Recipient = ids[7].String, ids[8].String
		response.ProofDigest, response.AnchorDigest = hex.EncodeToString(digests[0]), hex.EncodeToString(digests[1])
		response.V4GrantDigest, response.EnvelopeDigest = hex.EncodeToString(digests[2]), hex.EncodeToString(digests[3])
		originalUTC, cutoffUTC := original.Time.UTC(), cutoff.Time.UTC()
		response.OriginalDeadline, response.ExecuteUntil = &originalUTC, &cutoffUTC
		if !response.Matches(input) || !time.Now().Before(cutoffUTC) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	if err := tx.Commit(); err != nil || (stored && !time.Now().Before(*response.ExecuteUntil)) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, response)
}
