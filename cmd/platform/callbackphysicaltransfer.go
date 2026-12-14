package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/voicewire"
)

const (
	callbackPhysicalTransferEnabledEnv = "VOICE_CALLBACK_PHYSICAL_CUSTODY_TRANSFER_ENABLED"
	callbackPhysicalTransferDSNEnv     = "VOICE_CALLBACK_PHYSICAL_CUSTODY_TRANSFER_DSN"
	callbackPhysicalTransferRole       = "v2_callback_physical_custody_transfer"
	callbackPhysicalTransferProc       = "v2_voice.transfer_callback_custody_physical(bytea,uuid,uuid,uuid,uuid,uuid,bytea,uuid,bytea)"
)

func callbackPhysicalCustodyTransferConfigured() bool {
	return os.Getenv(callbackPhysicalTransferEnabledEnv) != "" || os.Getenv(callbackPhysicalTransferDSNEnv) != ""
}

func configuredCallbackPhysicalCustodyTransferService(ctx context.Context, witness *callbackCustodyTransferService) (*callbackCustodyTransferService, error) {
	dsn := os.Getenv(callbackPhysicalTransferDSNEnv)
	switch os.Getenv(callbackPhysicalTransferEnabledEnv) {
	case "", "false":
		if dsn != "" {
			return nil, errors.New("disabled physical custody transfer received database credentials")
		}
		return nil, nil
	case "true":
		if witness == nil || witness.physicalWitness == nil || dsn == "" {
			return nil, errors.New("physical custody transfer requires its own login and a configured physical witness")
		}
	default:
		return nil, errors.New("invalid physical custody transfer configuration")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, errors.New("invalid physical custody transfer database configuration")
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(15 * time.Minute)
	authority, err := newCallbackPhysicalCustodyTransferService(ctx, db)
	if err != nil {
		_ = db.Close()
	}
	return authority, err
}

func newCallbackPhysicalCustodyTransferService(ctx context.Context, db *sql.DB) (*callbackCustodyTransferService, error) {
	if db == nil {
		return nil, errors.New("physical custody transfer requires its own database pool")
	}
	if err := requireCallbackStationDatabaseAuthority(ctx, db, callbackPhysicalTransferRole, callbackPhysicalTransferProc); err != nil {
		return nil, err
	}
	return &callbackCustodyTransferService{physicalTransfer: db}, nil
}

func (service *callbackCustodyTransferService) transferPhysicalCustody(w http.ResponseWriter, r *http.Request, leaf [sha256.Size]byte) {
	var input voicewire.CallbackPhysicalTransferRequest
	if readCallbackStationServiceRequest(w, r, voicewire.CallbackPhysicalCustodyTransferPath, &input) == nil {
		return
	}
	digest, proof, valid := input.Proofs()
	if !valid {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !service.scope.allows(input.Tenant, input.Runtime) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	protected := service.scope.tenant != "" && service.scope.runtime != ""
	begin := func() (*sql.Tx, error) {
		tx, err := beginCallbackStationServiceTransaction(ctx, service.physicalTransfer, callbackPhysicalTransferRole)
		if err != nil || !protected {
			return tx, err
		}
		if _, err := tx.ExecContext(ctx, `SET LOCAL join_collapse_limit = 1`); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		return tx, nil
	}
	tx, err := begin()
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var result voicewire.CallbackPhysicalTransferResponse
	var tenant, attempt, runtime, request, eligibility, core, boot, station, recipient, nonce sql.NullString
	var custodyDigest, readinessDigest []byte
	var original, cutoff sql.NullTime
	transfer := func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT outcome,tenant_id,attempt_id,runtime_id,request_id,eligibility_id,switch_core,adapter_boot,
			station_leg,recipient_leg,custody_digest,readiness_nonce,readiness_digest,original_deadline,execute_until
			FROM v2_voice.transfer_callback_custody_physical($1,$2,$3,$4,$5,$6,$7,$8,$9)`, leaf[:], input.Tenant, input.Attempt,
			input.Runtime, input.Request, input.EligibilityID, digest[:], input.ReadinessNonce, proof[:]).Scan(&result.Outcome, &tenant, &attempt,
			&runtime, &request, &eligibility, &core, &boot, &station, &recipient, &custodyDigest, &nonce, &readinessDigest, &original, &cutoff)
	}
	err = transfer(tx)
	if protected && physicalCustodyInitialAdvisoryTimeout(err) && ctx.Err() == nil {
		// The first statement stopped at the tenant lock. Only a confirmed
		// rollback permits the same request to run every check again.
		if tx.Rollback() != nil || ctx.Err() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		tx, err = begin()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		err = transfer(tx)
	}
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	for _, value := range []sql.NullString{tenant, attempt, runtime, request, eligibility, core, boot, station, recipient, nonce} {
		if value.Valid != (result.Outcome == "stored") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	if result.Outcome == "stored" {
		if !original.Valid || !cutoff.Valid || !time.Now().Before(cutoff.Time) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		originalUTC, cutoffUTC := original.Time.UTC(), cutoff.Time.UTC()
		result.Tenant, result.Attempt, result.Runtime, result.Request, result.EligibilityID = tenant.String, attempt.String, runtime.String, request.String, eligibility.String
		result.SwitchCore, result.AdapterBoot, result.Station, result.Recipient = core.String, boot.String, station.String, recipient.String
		result.CustodyDigest, result.ReadinessNonce, result.ReadinessDigest = hex.EncodeToString(custodyDigest), nonce.String, hex.EncodeToString(readinessDigest)
		result.OriginalDeadline, result.ExecuteUntil = &originalUTC, &cutoffUTC
		if !result.Matches(input) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	} else if original.Valid || cutoff.Valid || len(custodyDigest) != 0 || len(readinessDigest) != 0 {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil || result.ExecuteUntil != nil && !time.Now().Before(*result.ExecuteUntil) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}

func physicalCustodyInitialAdvisoryTimeout(err error) bool {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "55P03" {
		return false
	}
	const firstLock = `SQL statement "SELECT pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634))"` + "\n" +
		"PL/pgSQL function v2_voice.lock_callback_custody_preparation(bytea,uuid,uuid,uuid) line 22 at PERFORM\n"
	const transferCall = "PL/pgSQL function " + callbackPhysicalTransferProc + " line 20 at SQL statement"
	return strings.HasPrefix(pg.Where, firstLock) && strings.HasSuffix(pg.Where, transferCall)
}
