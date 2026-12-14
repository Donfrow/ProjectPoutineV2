package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/voicewire"
)

var callbackPhysicalPickupAmbiguity = regexp.MustCompile(`^column reference "[a-z_]+" is ambiguous$`)
var callbackPhysicalPickupSQLState = regexp.MustCompile(`\A[0-9A-Z]{5}\z`)

const (
	callbackPhysicalPickupNativeRole    = "v2_callback_pickup_native_witness_qa"
	callbackPhysicalPickupStationRole   = "v2_callback_pickup_station_media_qa"
	callbackPhysicalPickupRecipientRole = "v2_callback_pickup_recipient_media_qa"
	callbackPhysicalPickupProjectRole   = "v2_callback_pickup_physical_runtime_qa"
)

func newCallbackPhysicalPickupHandler(native, station, recipient, project *sql.DB) http.Handler {
	return callbackPhysicalPickupHandler(native, station, recipient, project, [4]string{
		callbackPhysicalPickupNativeRole, callbackPhysicalPickupStationRole,
		callbackPhysicalPickupRecipientRole, callbackPhysicalPickupProjectRole,
	})
}

func callbackPhysicalPickupHandler(native, station, recipient, project *sql.DB, roles [4]string) http.Handler {
	lanes := []struct {
		purpose, role, path string
		db                  *sql.DB
	}{
		{voicewire.CallbackPhysicalPickupNativeName, roles[0], voicewire.CallbackPhysicalPickupEvidencePath, native},
		{voicewire.CallbackPhysicalPickupStationName, roles[1], voicewire.CallbackPhysicalPickupEvidencePath, station},
		{voicewire.CallbackPhysicalPickupRecipientName, roles[2], voicewire.CallbackPhysicalPickupEvidencePath, recipient},
		{voicewire.CallbackPhysicalPickupProjectName, roles[3], voicewire.CallbackPhysicalPickupProjectPath, project},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		for _, lane := range lanes {
			if r.URL.Path != lane.path || lane.db == nil {
				continue
			}
			leaf := callbackStationVerifiedLeaf(r.TLS, lane.purpose)
			if leaf == nil {
				continue
			}
			serveCallbackPhysicalPickup(w, r, lane.db, lane.role, lane.purpose, callbackPhysicalEndScope{}, sha256.Sum256(leaf.Raw))
			return
		}
		w.WriteHeader(http.StatusForbidden)
	})
}

func serveCallbackPhysicalPickup(w http.ResponseWriter, r *http.Request, db *sql.DB, role, purpose string,
	scope callbackPhysicalEndScope, fingerprint [sha256.Size]byte) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var evidence voicewire.CallbackPhysicalPickupEvidence
	var projection voicewire.CallbackPhysicalPickupRequest
	var body []byte
	var tenant, runtime string
	if purpose == voicewire.CallbackPhysicalPickupProjectName {
		if readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalPickupProjectPath, &projection) == nil {
			return
		}
		if !projection.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		tenant, runtime = projection.Tenant, projection.Runtime
	} else {
		body = readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalPickupEvidencePath, &evidence)
		if body == nil {
			return
		}
		if !evidence.Valid() || evidence.Purpose() != purpose {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		tenant, runtime = evidence.Tenant, evidence.Runtime
	}
	if !scope.allows(tenant, runtime) {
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
		log.Printf("physical pickup %s database transaction could not start", role)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	if scope.tenant != "" && scope.runtime != "" {
		// The installed paths enter the tenant lock after this setting. Their
		// nested owner and Park checks follow the selective joins written in SQL.
		if _, err := tx.ExecContext(ctx, `SET LOCAL join_collapse_limit = 1`); err != nil {
			log.Print("physical pickup protected transaction could not set its join limit")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	if purpose == voicewire.CallbackPhysicalPickupProjectName {
		projectCallbackPhysicalPickup(w, ctx, tx, fingerprint, projection)
		return
	}
	recordCallbackPhysicalPickupEvidence(w, ctx, tx, fingerprint, evidence, body)
}

func recordCallbackPhysicalPickupEvidence(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, fingerprint [32]byte,
	input voicewire.CallbackPhysicalPickupEvidence, body []byte) {
	var output voicewire.CallbackPhysicalPickupEvidenceAck
	var digest []byte
	var recorded sql.NullTime
	expected := sha256.Sum256(body)
	err := tx.QueryRowContext(ctx, `SELECT outcome,digest,recorded_at
		FROM v2_voice.pilot_record_callback_physical_pickup_evidence($1,$2,$3)`, fingerprint[:], body, expected[:]).
		Scan(&output.Outcome, &digest, &recorded)
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		log.Printf("physical pickup %s database operation failed with SQLSTATE %s", input.Kind, postgres.Code)
		if postgres.Code == "42702" && callbackPhysicalPickupAmbiguity.MatchString(postgres.Message) {
			log.Printf("physical pickup %s: %s", input.Kind, postgres.Message)
		}
	}
	if !callbackStationServiceOutcome(w, output.Outcome, err) {
		return
	}
	instant := recorded.Time.UTC()
	output.Digest = hex.EncodeToString(digest)
	if !recorded.Valid || output.Digest != hex.EncodeToString(expected[:]) || !validCallbackStationServiceTime(instant) ||
		instant.Before(input.ObservedAt) {
		log.Printf("physical pickup %s database receipt failed exact verification", input.Kind)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		log.Printf("physical pickup %s database commit failed", input.Kind)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	output.RecordedAt = &instant
	write(w, http.StatusOK, output)
}

func projectCallbackPhysicalPickup(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, fingerprint [32]byte,
	input voicewire.CallbackPhysicalPickupRequest) {
	var result voicewire.CallbackPhysicalPickupResult
	err := tx.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.pilot_project_callback_physical_pickup($1,$2,$3,$4,$5)`,
		fingerprint[:], input.Tenant, input.Attempt, input.Runtime, input.GrantID).Scan(&result.Outcome)
	var postgres *pgconn.PgError
	switch {
	case errors.Is(err, sql.ErrNoRows):
		log.Print("physical pickup projection found no authorized row")
	case ctx.Err() != nil:
		log.Print("physical pickup projection context ended")
	case errors.As(err, &postgres) && callbackPhysicalPickupSQLState.MatchString(postgres.Code):
		log.Printf("physical pickup projection failed with SQLSTATE %s", postgres.Code)
	case err != nil:
		log.Print("physical pickup projection database outcome unconfirmed")
	}
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	if tx.Commit() != nil {
		log.Print("physical pickup projection commit unconfirmed")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}
