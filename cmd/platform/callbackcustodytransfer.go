package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	callbackCustodyTransferEnabledEnv = "VOICE_CALLBACK_CUSTODY_TRANSFER_ENABLED"
	callbackCustodyWitnessDSNEnv      = "VOICE_CALLBACK_CUSTODY_WITNESS_DSN"
	callbackCustodyTransferDSNEnv     = "VOICE_CALLBACK_CUSTODY_TRANSFER_DSN"
	callbackCustodyWitnessRole        = "v2_callback_custody_witness"
	callbackCustodyTransferRole       = "v2_callback_custody_transfer"
	callbackCustodyWitnessProc        = "v2_voice.record_callback_custody_attestation(bytea,bytea,bytea)"
	callbackCustodyTransferProc       = "v2_voice.transfer_callback_custody(bytea,uuid,uuid,uuid,uuid,uuid,bytea)"
)

type callbackCustodyTransferService struct {
	witness, transfer, physicalWitness, physicalTransfer *sql.DB
	scope                                                callbackPhysicalEndScope
}

func callbackCustodyTransferConfigured() bool {
	return os.Getenv(callbackCustodyTransferEnabledEnv) != "" || os.Getenv(callbackCustodyWitnessDSNEnv) != "" ||
		os.Getenv(callbackCustodyTransferDSNEnv) != ""
}

func newConfiguredCallbackCustodyTransferService(ctx context.Context, voiceEnabled bool, eligibility *callbackRecipientEligibilityService) (*callbackCustodyTransferService, error) {
	witnessDSN, transferDSN := os.Getenv(callbackCustodyWitnessDSNEnv), os.Getenv(callbackCustodyTransferDSNEnv)
	switch os.Getenv(callbackCustodyTransferEnabledEnv) {
	case "", "false":
		if witnessDSN != "" || transferDSN != "" {
			return nil, errors.New("disabled callback custody transfer received database credentials")
		}
		return nil, nil
	case "true":
		if !voiceEnabled || eligibility == nil || witnessDSN == "" || transferDSN == "" || witnessDSN == transferDSN {
			return nil, errors.New("callback custody transfer requires private recipient eligibility and separate database logins")
		}
	default:
		return nil, errors.New("invalid callback custody transfer configuration")
	}
	witness, err := sql.Open("pgx", witnessDSN)
	if err != nil {
		return nil, errors.New("invalid callback custody witness database configuration")
	}
	transfer, err := sql.Open("pgx", transferDSN)
	if err != nil {
		_ = witness.Close()
		return nil, errors.New("invalid callback custody transfer database configuration")
	}
	for _, pool := range []*sql.DB{witness, transfer} {
		pool.SetMaxOpenConns(4)
		pool.SetMaxIdleConns(2)
		pool.SetConnMaxLifetime(15 * time.Minute)
	}
	service, err := newCallbackCustodyTransferService(ctx, witness, transfer)
	if err != nil {
		_ = witness.Close()
		_ = transfer.Close()
	}
	return service, err
}

func newCallbackCustodyTransferService(ctx context.Context, witness, transfer *sql.DB) (*callbackCustodyTransferService, error) {
	if witness == nil || transfer == nil || witness == transfer {
		return nil, errors.New("callback custody transfer requires separate database pools")
	}
	if err := requireCallbackStationDatabaseAuthority(ctx, witness, callbackCustodyWitnessRole, callbackCustodyWitnessProc); err != nil {
		return nil, err
	}
	if err := requireCallbackStationDatabaseAuthority(ctx, transfer, callbackCustodyTransferRole, callbackCustodyTransferProc); err != nil {
		return nil, err
	}
	return &callbackCustodyTransferService{witness: witness, transfer: transfer}, nil
}

func (service *callbackCustodyTransferService) Close() error {
	var errs []error
	for _, db := range []*sql.DB{service.witness, service.transfer, service.physicalWitness, service.physicalTransfer} {
		if db != nil {
			errs = append(errs, db.Close())
		}
	}
	return errors.Join(errs...)
}

func (service *callbackCustodyTransferService) privateHandler(fallback http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var purpose string
		var handle func(http.ResponseWriter, *http.Request, [sha256.Size]byte)
		switch r.URL.Path {
		case voicewire.CallbackCustodyAttestationPath:
			db, role := service.witness, callbackCustodyWitnessRole
			purpose = voicewire.CallbackCustodyWitnessName
			if service.physicalWitness != nil && callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalCustodyWitnessName) != nil {
				db, role, purpose = service.physicalWitness, callbackPhysicalCustodyWitnessRole, voicewire.CallbackPhysicalCustodyWitnessName
			}
			if db != nil {
				handle = func(w http.ResponseWriter, r *http.Request, leaf [sha256.Size]byte) {
					attestCallbackCustody(w, r, leaf, db, role)
				}
			}
		case voicewire.CallbackCustodyTransferPath:
			if service.transfer != nil {
				purpose, handle = voicewire.CallbackCustodyTransferName, service.transferCustody
			}
		case voicewire.CallbackPhysicalCustodyTransferPath:
			if service.physicalTransfer != nil {
				purpose, handle = voicewire.CallbackPhysicalCustodyTransferName, service.transferPhysicalCustody
			}
		default:
			fallback.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		leaf := callbackStationVerifiedLeaf(r.TLS, purpose)
		if handle == nil || leaf == nil {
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

func attestCallbackCustody(w http.ResponseWriter, r *http.Request, leaf [sha256.Size]byte, db *sql.DB, role string) {
	attestScopedCallbackCustody(w, r, leaf, db, role, callbackPhysicalEndScope{})
}

func attestScopedCallbackCustody(w http.ResponseWriter, r *http.Request, leaf [sha256.Size]byte, db *sql.DB, role string, scope callbackPhysicalEndScope) {
	var input voicewire.CallbackCustodyAttestation
	body := readCallbackStationServiceRequest(w, r, voicewire.CallbackCustodyAttestationPath, &input)
	if body == nil {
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
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var result voicewire.CallbackCustodyAttestationResponse
	var digest []byte
	var recorded sql.NullTime
	expected := sha256.Sum256(body)
	err = tx.QueryRowContext(ctx, `SELECT outcome,digest,recorded_at FROM
		v2_voice.record_callback_custody_attestation($1,$2,$3)`, leaf[:], body, expected[:]).
		Scan(&result.Outcome, &digest, &recorded)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	recordedAt := recorded.Time.UTC()
	if !recorded.Valid || !validCallbackStationServiceTime(recordedAt) || recordedAt.Before(input.BoundAt) ||
		!recordedAt.Before(input.BoundAt.Add(voicewire.CallbackCustodyAttestationTTL)) || !bytes.Equal(expected[:], digest) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	result.Digest, result.RecordedAt = hex.EncodeToString(digest), &recordedAt
	write(w, http.StatusOK, result)
}

func (service *callbackCustodyTransferService) transferCustody(w http.ResponseWriter, r *http.Request, leaf [sha256.Size]byte) {
	var input voicewire.CallbackCustodyTransferRequest
	if readCallbackStationServiceRequest(w, r, voicewire.CallbackCustodyTransferPath, &input) == nil {
		return
	}
	digest, ok := input.Digest()
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, service.transfer, callbackCustodyTransferRole)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var result voicewire.CallbackCustodyTransferResponse
	err = tx.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.transfer_callback_custody($1,$2,$3,$4,$5,$6,$7)`,
		leaf[:], input.Tenant, input.Attempt, input.Runtime, input.Request, input.EligibilityID, digest[:]).Scan(&result.Outcome)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}
