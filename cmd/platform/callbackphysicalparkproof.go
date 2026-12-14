package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const callbackPhysicalParkProofRole = "v2_callback_physical_park_proof_runtime_qa"

func newCallbackPhysicalParkProofHandler(db *sql.DB) http.Handler {
	return callbackPhysicalParkProofHandler(db, callbackPhysicalParkProofRole)
}

func callbackPhysicalParkProofHandler(db *sql.DB, role string) http.Handler {
	return scopedCallbackPhysicalParkProofHandler(db, role, callbackPhysicalEndScope{})
}

func scopedCallbackPhysicalParkProofHandler(db *sql.DB, role string, scope callbackPhysicalEndScope) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalParkProofName)
		if leaf == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		recordCallbackPhysicalParkProof(w, r, db, role, scope, sha256.Sum256(leaf.Raw))
	})
}

func recordCallbackPhysicalParkProof(w http.ResponseWriter, r *http.Request, db *sql.DB, role string,
	scope callbackPhysicalEndScope, fingerprint [sha256.Size]byte) {
	var envelope voicewire.CallbackPhysicalParkProofEnvelope
	body := readBoundedCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalParkProofPath, &envelope,
		voicewire.MaxCallbackPhysicalParkProofBytes)
	if body == nil {
		return
	}
	if !envelope.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	anchor := envelope.Proof.StationPark
	if !scope.allows(anchor.Tenant, anchor.Runtime) {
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

	var version int16
	var key, grantDigest []byte
	err = tx.QueryRowContext(ctx, `SELECT proof_version,native_public_key,grant_digest
		FROM v2_voice.resolve_callback_physical_park_proof($1,$2,$3,$4)`, fingerprint[:], anchor.Tenant,
		anchor.Attempt, anchor.Runtime).Scan(&version, &key, &grantDigest)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if int(version) != envelope.Version || len(key) != ed25519.PublicKeySize || len(grantDigest) != sha256.Size ||
		hex.EncodeToString(grantDigest) != envelope.V4GrantDigest || !envelope.VerifyPublicKey(hex.EncodeToString(key)) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	envelopeDigest := sha256.Sum256(body)
	var response voicewire.CallbackPhysicalParkProofResponse
	var digest []byte
	var recorded sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,digest,recorded_at
		FROM v2_voice.pilot_record_callback_physical_park_proof($1,$2,$3,$4,$5,$6)`, fingerprint[:], body,
		envelopeDigest[:], grantDigest, key, version).Scan(&response.Outcome, &digest, &recorded)
	if !callbackStationServiceOutcome(w, response.Outcome, err) {
		return
	}
	recordedAt := recorded.Time.UTC()
	if !recorded.Valid || !validCallbackStationServiceTime(recordedAt) || recordedAt.Before(envelope.Proof.ObservedAt) ||
		!recordedAt.Before(envelope.Proof.AdmissionScope.OriginalDeadline) || hex.EncodeToString(digest) != envelope.ProofDigest {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	response.Digest, response.RecordedAt = envelope.ProofDigest, &recordedAt
	write(w, http.StatusOK, response)
}
