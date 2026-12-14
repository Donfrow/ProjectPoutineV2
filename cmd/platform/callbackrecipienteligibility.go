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
	callbackRecipientEligibilityEnabledEnv = "VOICE_CALLBACK_RECIPIENT_ELIGIBILITY_ENABLED"
	callbackParkCheckpointDBEnv            = "VOICE_CALLBACK_PARK_CHECKPOINT_DB"
	callbackRecipientEligibilityDBEnv      = "VOICE_CALLBACK_RECIPIENT_ELIGIBILITY_DB"
	callbackParkCheckpointRole             = "v2_callback_park_witness"
	callbackRecipientEligibilityRole       = "v2_callback_recipient_eligibility"
	callbackParkCheckpointProc             = "v2_voice.record_callback_station_park_checkpoint(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,timestamptz,timestamptz,timestamptz,bytea)"
	callbackRecipientEligibilityProc       = "v2_voice.issue_callback_recipient_eligibility(bytea,uuid,uuid,uuid,uuid,uuid,bytea)"
)

type callbackRecipientEligibilityService struct {
	checkpointDB, eligibilityDB *sql.DB
	scope                       callbackPhysicalEndScope
}

func callbackRecipientEligibilityConfigured() bool {
	return os.Getenv(callbackRecipientEligibilityEnabledEnv) != "" || os.Getenv(callbackParkCheckpointDBEnv) != "" ||
		os.Getenv(callbackRecipientEligibilityDBEnv) != ""
}

func configuredCallbackRecipientEligibilityService(ctx context.Context, linkedVoiceEnabled bool) (*callbackRecipientEligibilityService, error) {
	enabled := os.Getenv(callbackRecipientEligibilityEnabledEnv)
	checkpointDSN, eligibilityDSN := os.Getenv(callbackParkCheckpointDBEnv), os.Getenv(callbackRecipientEligibilityDBEnv)
	switch enabled {
	case "", "false":
		if checkpointDSN != "" || eligibilityDSN != "" {
			return nil, errors.New("disabled callback recipient eligibility received database credentials")
		}
		return nil, nil
	case "true":
		if !linkedVoiceEnabled || checkpointDSN == "" || eligibilityDSN == "" || checkpointDSN == eligibilityDSN {
			return nil, errors.New("callback recipient eligibility requires linked private voice and separate database logins")
		}
	default:
		return nil, errors.New("invalid callback recipient eligibility configuration")
	}
	cp, err := sql.Open("pgx", checkpointDSN)
	if err != nil {
		return nil, errors.New("invalid Park checkpoint database configuration")
	}
	el, err := sql.Open("pgx", eligibilityDSN)
	if err != nil {
		_ = cp.Close()
		return nil, errors.New("invalid callback recipient eligibility database configuration")
	}
	for _, pool := range []*sql.DB{cp, el} {
		pool.SetMaxOpenConns(4)
		pool.SetMaxIdleConns(2)
		pool.SetConnMaxLifetime(15 * time.Minute)
	}
	service, err := newCallbackRecipientEligibilityService(ctx, cp, el)
	if err != nil {
		_ = cp.Close()
		_ = el.Close()
	}
	return service, err
}

func newCallbackRecipientEligibilityService(ctx context.Context, checkpointDB, eligibilityDB *sql.DB) (*callbackRecipientEligibilityService, error) {
	if checkpointDB == nil || eligibilityDB == nil || checkpointDB == eligibilityDB {
		return nil, errors.New("callback recipient eligibility requires separate database pools")
	}
	if err := requireCallbackStationDatabaseAuthority(ctx, checkpointDB, callbackParkCheckpointRole, callbackParkCheckpointProc); err != nil {
		return nil, err
	}
	if err := requireCallbackStationDatabaseAuthority(ctx, eligibilityDB, callbackRecipientEligibilityRole, callbackRecipientEligibilityProc); err != nil {
		return nil, err
	}
	return &callbackRecipientEligibilityService{checkpointDB: checkpointDB, eligibilityDB: eligibilityDB}, nil
}

func (service *callbackRecipientEligibilityService) Close() error {
	return errors.Join(service.checkpointDB.Close(), service.eligibilityDB.Close())
}

func (service *callbackRecipientEligibilityService) privateHandler(fallback http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var purpose string
		var handle func(http.ResponseWriter, *http.Request, [sha256.Size]byte)
		switch r.URL.Path {
		case voicewire.CallbackStationParkCheckpointPath:
			purpose, handle = voicewire.CallbackStationParkWitnessName, service.checkpoint
		case voicewire.CallbackRecipientEligibilityPath:
			purpose, handle = voicewire.CallbackRecipientEligibilityName, service.eligibility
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

func (service *callbackRecipientEligibilityService) checkpoint(w http.ResponseWriter, r *http.Request, leaf [sha256.Size]byte) {
	var input voicewire.CallbackStationParkCheckpoint
	body := readCallbackStationServiceRequest(w, r, voicewire.CallbackStationParkCheckpointPath, &input)
	if body == nil {
		return
	}
	if !input.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !service.scope.allows(input.Tenant, input.Runtime) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, service.checkpointDB, callbackParkCheckpointRole)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var result voicewire.CallbackStationParkCheckpointResponse
	var digest []byte
	var recorded sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,digest,recorded_at FROM
		v2_voice.record_callback_station_park_checkpoint($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		leaf[:], input.Tenant, input.Attempt, input.Runtime, input.SwitchCore, input.AdapterBoot, input.ObservationID,
		input.Challenge, input.Leg, input.Sequence, input.RawAt, input.CommitAt, input.ObservedAt, body).
		Scan(&result.Outcome, &digest, &recorded)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	expected := sha256.Sum256(body)
	recordedAt := recorded.Time.UTC()
	if !bytes.Equal(expected[:], digest) || !recorded.Valid || !validCallbackStationServiceTime(recordedAt) || recordedAt.Before(input.ObservedAt) {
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

func (service *callbackRecipientEligibilityService) eligibility(w http.ResponseWriter, r *http.Request, leaf [sha256.Size]byte) {
	var input voicewire.CallbackRecipientEligibilityRequest
	if readCallbackStationServiceRequest(w, r, voicewire.CallbackRecipientEligibilityPath, &input) == nil {
		return
	}
	digest, ok := input.CheckpointDigest()
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !service.scope.allows(input.Tenant, input.Runtime) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, service.eligibilityDB, callbackRecipientEligibilityRole)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var result voicewire.CallbackRecipientEligibilityResponse
	var id sql.NullString
	var expires sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,eligibility_id,expires_at FROM
		v2_voice.issue_callback_recipient_eligibility($1,$2,$3,$4,$5,$6,$7)`,
		leaf[:], input.Tenant, input.Attempt, input.Runtime, input.Request, input.Recipient, digest[:]).
		Scan(&result.Outcome, &id, &expires)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	if result.Outcome == "stored" {
		expiresAt := expires.Time.UTC()
		if !id.Valid || !voicewire.IsUUID(id.String) || !expires.Valid || !validCallbackStationServiceTime(expiresAt) || !expiresAt.After(time.Now()) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		result.EligibilityID, result.ExpiresAt = id.String, &expiresAt
	} else if id.Valid || expires.Valid {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if result.ExpiresAt != nil && !result.ExpiresAt.After(time.Now()) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}
