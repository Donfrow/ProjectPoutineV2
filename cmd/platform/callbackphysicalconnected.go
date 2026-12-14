package main

import (
	"context"
	"crypto/ed25519"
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

const callbackPhysicalConnectedBrokerRole = "v2_callback_connected_broker_qa"

func newCallbackPhysicalConnectedBrokerHandler(db *sql.DB, browser *callbackBrowserLinkService) http.Handler {
	return callbackPhysicalConnectedBrokerHandler(db, browser, callbackPhysicalConnectedBrokerRole)
}

func callbackPhysicalConnectedBrokerHandler(db *sql.DB, browser *callbackBrowserLinkService, role string) http.Handler {
	return scopedCallbackPhysicalConnectedBrokerHandler(db, browser, role, callbackPhysicalEndScope{})
}

func scopedCallbackPhysicalConnectedBrokerHandler(db *sql.DB, browser *callbackBrowserLinkService, role string, scope callbackPhysicalEndScope) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalConnectedBrokerName)
		if leaf == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		fingerprint := sha256.Sum256(leaf.Raw)
		switch r.URL.EscapedPath() {
		case voicewire.CallbackPhysicalConnectedClaimPath:
			serveCallbackPhysicalConnectedClaim(w, r, db, role, scope, fingerprint)
		case voicewire.CallbackPhysicalConnectedConfirmPath:
			serveCallbackPhysicalConnectedConfirm(w, r, db, browser, role, scope, fingerprint)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func serveCallbackPhysicalConnectedClaim(w http.ResponseWriter, r *http.Request, db *sql.DB, role string, scope callbackPhysicalEndScope, fingerprint [32]byte) {
	var input voicewire.CallbackPhysicalConnectedClaimRequest
	if readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalConnectedClaimPath, &input) == nil {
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
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, db, role)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	result, err := readCallbackPhysicalConnectedClaim(ctx, tx, input, fingerprint)
	logCallbackPhysicalConnectedDBError("claim", err)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	if result.SetupUntil != nil && !time.Now().Before(*result.SetupUntil) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if result.SetupUntil != nil && !time.Now().Before(*result.SetupUntil) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	write(w, http.StatusOK, result)
}

func readCallbackPhysicalConnectedClaim(ctx context.Context, tx *sql.Tx, input voicewire.CallbackPhysicalConnectedClaimRequest,
	fingerprint [32]byte) (voicewire.CallbackPhysicalConnectedClaimResponse, error) {
	var result voicewire.CallbackPhysicalConnectedClaimResponse
	var core, boot, capability, station, recipient, grant, lease, digest sql.NullString
	var bridge, setup, connected sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT outcome,core,boot,capability,station,recipient,bridge_grant,bridge_commit,lease,scope_digest,setup_until,connected_until
		FROM v2_voice.pilot_claim_callback_physical_connected($1,$2,$3,$4,$5)`, fingerprint[:],
		input.Tenant, input.Attempt, input.Runtime, input.Request).Scan(&result.Outcome, &core, &boot, &capability,
		&station, &recipient, &grant, &bridge, &lease, &digest, &setup, &connected)
	if err != nil {
		return result, err
	}
	if result.Outcome == "stored" && bridge.Valid && setup.Valid && connected.Valid {
		result.Tenant, result.Attempt, result.Runtime, result.Request = input.Tenant, input.Attempt, input.Runtime, input.Request
		result.SwitchCore, result.AdapterBoot, result.CapabilityDigest = core.String, boot.String, capability.String
		result.Station, result.Recipient, result.BridgeGrant = station.String, recipient.String, grant.String
		result.LeaseID, result.ScopeDigest = lease.String, digest.String
		commitUTC, setupUTC, connectedUTC := bridge.Time.UTC(), setup.Time.UTC(), connected.Time.UTC()
		result.BridgeCommit, result.SetupUntil, result.ConnectedUntil = &commitUTC, &setupUTC, &connectedUTC
	} else if core.Valid || boot.Valid || capability.Valid || station.Valid || recipient.Valid || grant.Valid ||
		bridge.Valid || lease.Valid || digest.Valid || setup.Valid || connected.Valid {
		return result, errors.New("connected media claim returned an unexpected scope")
	}
	if !result.ValidFor(input) {
		return result, errors.New("connected media claim returned invalid authority")
	}
	return result, nil
}

func serveCallbackPhysicalConnectedConfirm(w http.ResponseWriter, r *http.Request, db *sql.DB,
	browser *callbackBrowserLinkService, role string, serviceScope callbackPhysicalEndScope, fingerprint [32]byte) {
	var input voicewire.CallbackPhysicalConnectedConfirmation
	if readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalConnectedConfirmPath, &input) == nil {
		return
	}
	if !input.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !serviceScope.allows(input.Tenant, input.Runtime) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, db, role)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var public []byte
	err = tx.QueryRowContext(ctx, `SELECT v2_voice.pilot_callback_connected_broker_key($1,$2,$3,$4,$5)`, fingerprint[:],
		input.Tenant, input.Attempt, input.Runtime, input.Request).Scan(&public)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !input.Verify(ed25519.PublicKey(public)) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	digestText := input.Digest()
	digest, _ := hex.DecodeString(digestText)
	scope, _ := hex.DecodeString(input.ScopeDigest)
	result := voicewire.CallbackPhysicalConnectedConfirmationAck{Digest: digestText}
	err = tx.QueryRowContext(ctx, `SELECT outcome,recorded_at FROM v2_voice.pilot_confirm_callback_physical_connected($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		fingerprint[:], input.Tenant, input.Attempt, input.Runtime, input.Request, input.LeaseID,
		scope, input.AcknowledgedAt, digest).Scan(&result.Outcome, &result.RecordedAt)
	logCallbackPhysicalConnectedDBError("confirmation", err)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	result.RecordedAt = result.RecordedAt.UTC()
	if !result.Matches(input) || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if result.Outcome == "stored" {
		browser.noteConnectedConfirmation(input)
	}
	write(w, http.StatusOK, result)
}

func logCallbackPhysicalConnectedDBError(operation string, err error) {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		log.Printf("physical connected media %s failed with SQLSTATE %s", operation, postgres.Code)
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("physical connected media %s did not return an exact database result", operation)
	}
}
