package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	callbackStationServiceEnabledEnv   = "VOICE_CALLBACK_STATION_SERVICE_ENABLED"
	callbackStationServiceClaimDBEnv   = "VOICE_CALLBACK_STATION_CLAIM_DB"
	callbackStationServiceWitnessDBEnv = "VOICE_CALLBACK_STATION_WITNESS_DB"

	callbackStationServiceClaimPath    = "/internal/voice/v1/callback-station/claim"
	callbackStationServiceEvidencePath = "/internal/voice/v1/callback-station/evidence"
	callbackStationServiceExecutorName = "callback-station-executor.projectpoutine-v2.internal"
	callbackStationServiceWitnessName  = "callback-station-witness.projectpoutine-v2.internal"
	callbackStationServiceExecutor     = "v2_callback_station_service_executor"
	callbackStationServiceWitness      = "v2_callback_station_witness"
	callbackStationServiceClaimProc    = "v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid)"
	callbackStationServiceEvidenceProc = "v2_voice.record_callback_station_evidence(bytea,uuid,uuid,uuid,text,uuid,bigint,timestamptz,bytea)"
)

type callbackStationService struct {
	claimDB, evidenceDB *sql.DB
	browserLink         *callbackBrowserLinkService
	activation          *callbackStationActivation
	platformPreflight   bool
}

type callbackStationServiceClaim struct {
	Tenant  string `json:"tenant"`
	Attempt string `json:"attempt"`
	Runtime string `json:"runtime"`
	Request string `json:"request"`
}

func (input callbackStationServiceClaim) valid() bool {
	return voicewire.IsUUID(input.Tenant) && voicewire.IsUUID(input.Attempt) && voicewire.IsUUID(input.Runtime) && voicewire.IsUUID(input.Request)
}

type callbackStationServiceEvidence struct {
	Tenant   string    `json:"tenant"`
	Attempt  string    `json:"attempt"`
	Runtime  string    `json:"runtime"`
	Kind     string    `json:"kind"`
	Leg      string    `json:"leg"`
	Sequence int64     `json:"sequence"`
	RawAt    time.Time `json:"rawAt"`
}

type callbackStationServiceClaimResponse struct {
	Outcome  string     `json:"outcome"`
	Deadline *time.Time `json:"deadline,omitempty"`
}

type callbackStationServiceEvidenceResponse struct {
	Outcome    string    `json:"outcome"`
	Digest     string    `json:"digest"`
	RecordedAt time.Time `json:"recordedAt"`
}

func callbackStationServiceConfigured() bool {
	return os.Getenv(callbackStationServiceEnabledEnv) != "" || os.Getenv(callbackStationServiceClaimDBEnv) != "" ||
		os.Getenv(callbackStationServiceWitnessDBEnv) != ""
}

func configuredCallbackStationService(ctx context.Context, voiceEnabled bool) (*callbackStationService, error) {
	enabled, claimDSN, evidenceDSN := os.Getenv(callbackStationServiceEnabledEnv),
		os.Getenv(callbackStationServiceClaimDBEnv), os.Getenv(callbackStationServiceWitnessDBEnv)
	switch enabled {
	case "", "false":
		if claimDSN != "" || evidenceDSN != "" {
			return nil, errors.New("disabled private callback station service received database credentials")
		}
		return nil, nil
	case "true":
		if !voiceEnabled || claimDSN == "" || evidenceDSN == "" || claimDSN == evidenceDSN {
			return nil, errors.New("private callback station service requires voice ingress and separate database logins")
		}
	default:
		return nil, errors.New("invalid private callback station service configuration")
	}
	claimDB, err := sql.Open("pgx", claimDSN)
	if err != nil {
		return nil, errors.New("invalid private callback station claim database configuration")
	}
	evidenceDB, err := sql.Open("pgx", evidenceDSN)
	if err != nil {
		_ = claimDB.Close()
		return nil, errors.New("invalid private callback station witness database configuration")
	}
	for _, pool := range []*sql.DB{claimDB, evidenceDB} {
		pool.SetMaxOpenConns(4)
		pool.SetMaxIdleConns(2)
		pool.SetConnMaxLifetime(15 * time.Minute)
	}
	service, err := newCallbackStationService(ctx, claimDB, evidenceDB)
	if err != nil {
		_ = claimDB.Close()
		_ = evidenceDB.Close()
		return nil, err
	}
	return service, nil
}

func configuredCallbackStationServices(ctx context.Context, voiceEnabled, pendingEnabled bool) (*callbackStationService, *callbackBrowserLinkService, error) {
	station, err := configuredCallbackStationService(ctx, voiceEnabled)
	if err != nil {
		return nil, nil, err
	}
	closeStation := func() {
		if station != nil {
			_ = station.claimDB.Close()
			_ = station.evidenceDB.Close()
		}
	}
	// Validate both sides before the link constructor advances its durable epoch.
	linkEnabled := os.Getenv(callbackBrowserLinkEnabledEnv) == "true"
	if linkEnabled {
		if err := station.requireCallbackBrowserLinkAuthority(ctx); err != nil {
			closeStation()
			return nil, nil, err
		}
	}
	link, err := newConfiguredCallbackBrowserLinkService(ctx, voiceEnabled, pendingEnabled)
	if err != nil {
		closeStation()
		return nil, nil, err
	}
	if link != nil {
		if !linkEnabled {
			_ = link.Close()
			closeStation()
			return nil, nil, errors.New("private callback browser link was not enabled")
		}
		station.browserLink = link
	}
	return station, link, nil
}

func newCallbackStationService(ctx context.Context, claimDB, evidenceDB *sql.DB) (*callbackStationService, error) {
	if claimDB == nil || evidenceDB == nil || claimDB == evidenceDB {
		return nil, errors.New("private callback station service requires separate database pools")
	}
	for _, authority := range []struct {
		pool       *sql.DB
		role, proc string
	}{
		{claimDB, callbackStationServiceExecutor, callbackStationServiceClaimProc},
		{claimDB, callbackStationServiceExecutor, callbackStationServiceClaimV2Proc},
		{evidenceDB, callbackStationServiceWitness, callbackStationServiceEvidenceProc},
		{evidenceDB, callbackStationServiceWitness, callbackStationServicePairProc},
	} {
		if err := requireCallbackStationDatabaseAuthority(ctx, authority.pool, authority.role, authority.proc); err != nil {
			return nil, err
		}
	}
	return &callbackStationService{claimDB: claimDB, evidenceDB: evidenceDB}, nil
}

func requireCallbackStationDatabaseAuthority(ctx context.Context, pool *sql.DB, role, proc string) error {
	var exact, permitted bool
	if err := pool.QueryRowContext(ctx, `SELECT session_user::text=$1 AND current_user::text=$1,
		coalesce(pg_catalog.has_function_privilege(current_user, pg_catalog.to_regprocedure($2)::oid, 'EXECUTE'), false)`, role, proc).
		Scan(&exact, &permitted); err != nil || !exact || !permitted {
		return errors.New("private callback station service database authority is unavailable")
	}
	return nil
}

func (service *callbackStationService) attachCallbackBrowserLink(ctx context.Context, link *callbackBrowserLinkService) error {
	if link == nil {
		return errors.New("private callback browser link requires its station claim authority")
	}
	if err := service.requireCallbackBrowserLinkAuthority(ctx); err != nil {
		return err
	}
	service.browserLink = link
	return nil
}

func (service *callbackStationService) requireCallbackBrowserLinkAuthority(ctx context.Context) error {
	if service == nil || service.claimDB == nil || service.browserLink != nil {
		return errors.New("private callback browser link requires its station claim authority")
	}
	return requireCallbackStationDatabaseAuthority(ctx, service.claimDB, callbackStationServiceExecutor, callbackStationServiceLinkedClaimV2Proc)
}

func (service *callbackStationService) privateHandler(fallback http.Handler) http.Handler {
	if service.activation != nil {
		return service.activation.privateHandler(service, fallback)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var purpose string
		var handle func(http.ResponseWriter, *http.Request, [32]byte)
		switch r.URL.Path {
		case callbackStationServiceClaimPath:
			purpose, handle = callbackStationServiceExecutorName, service.claim
		case callbackStationServiceClaimV2Path:
			purpose, handle = callbackStationServiceExecutorName, service.claimV2
		case callbackStationServiceEvidencePath:
			purpose, handle = callbackStationServiceWitnessName, service.evidence
		case callbackStationServicePairPath:
			purpose, handle = callbackStationServiceWitnessName, service.evidencePair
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

func callbackStationVerifiedLeaf(state *tls.ConnectionState, purpose string) *x509.Certificate {
	if state == nil || len(state.PeerCertificates) == 0 || len(state.VerifiedChains) == 0 {
		return nil
	}
	leaf := state.PeerCertificates[0]
	if leaf == nil || len(leaf.Raw) == 0 || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != purpose ||
		len(leaf.IPAddresses) != 0 || len(leaf.EmailAddresses) != 0 || len(leaf.URIs) != 0 {
		return nil
	}
	for _, chain := range state.VerifiedChains {
		if len(chain) != 0 && chain[0] != nil && bytes.Equal(chain[0].Raw, leaf.Raw) {
			return leaf
		}
	}
	return nil
}

func readCallbackStationServiceRequest(w http.ResponseWriter, r *http.Request, path string, destination any) []byte {
	return readBoundedCallbackStationServiceRequest(w, r, path, destination, 2048)
}

func readBoundedCallbackStationServiceRequest(w http.ResponseWriter, r *http.Request, path string, destination any, limit int64) []byte {
	body := readCallbackStationServiceBody(w, r, path, limit)
	if body == nil {
		return nil
	}
	if !wirejson.Decode(body, destination) || !isCanonicalCallbackStationBody(body, destination) {
		w.WriteHeader(http.StatusBadRequest)
		return nil
	}
	return body
}

func readCallbackStationServiceBody(w http.ResponseWriter, r *http.Request, path string, limit int64) []byte {
	if (r.Host != voicewire.ServerName && r.Host != voicewire.ServerName+":9443") || r.URL.EscapedPath() != path ||
		r.URL.RawQuery != "" || r.URL.ForceQuery {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Encoding") != "" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return nil
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return nil
	}
	return body
}

func isCanonicalCallbackStationBody(body []byte, destination any) bool {
	canonical, err := json.Marshal(destination)
	return err == nil && bytes.Equal(body, canonical)
}

func (service *callbackStationService) claim(w http.ResponseWriter, r *http.Request, fingerprint [32]byte) {
	var input callbackStationServiceClaim
	if readCallbackStationServiceRequest(w, r, callbackStationServiceClaimPath, &input) == nil {
		return
	}
	if !input.valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, service.claimDB, callbackStationServiceExecutor)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var result callbackStationServiceClaimResponse
	var deadline sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,deadline FROM v2_voice.claim_callback_station_service($1,$2,$3,$4,$5)`,
		fingerprint[:], input.Tenant, input.Attempt, input.Runtime, input.Request).Scan(&result.Outcome, &deadline)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	if result.Outcome == "stored" {
		if !deadline.Valid || deadline.Time.UnixMicro() <= 0 || !deadline.Time.After(time.Now()) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		instant := deadline.Time.UTC()
		result.Deadline = &instant
	} else if deadline.Valid {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if result.Deadline != nil && !result.Deadline.After(time.Now()) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}

func (service *callbackStationService) evidence(w http.ResponseWriter, r *http.Request, fingerprint [32]byte) {
	var input callbackStationServiceEvidence
	body := readCallbackStationServiceRequest(w, r, callbackStationServiceEvidencePath, &input)
	if body == nil {
		return
	}
	if !voicewire.IsUUID(input.Tenant) || !voicewire.IsUUID(input.Attempt) || !voicewire.IsUUID(input.Runtime) || !voicewire.IsUUID(input.Leg) ||
		(input.Kind != "station_park" && input.Kind != "station_terminal") || input.Sequence <= 0 || !validCallbackStationServiceTime(input.RawAt) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	service.recordEvidence(w, r, body,
		`SELECT outcome,digest,recorded_at FROM v2_voice.record_callback_station_evidence($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		fingerprint[:], input.Tenant, input.Attempt, input.Runtime, input.Kind, input.Leg, input.Sequence, input.RawAt, body)
}

func validCallbackStationServiceTime(instant time.Time) bool {
	return instant.UnixMicro() > 0 && instant.Year() <= 9999 && instant == instant.UTC().Truncate(time.Microsecond)
}

func (service *callbackStationService) recordEvidence(w http.ResponseWriter, r *http.Request, body []byte, statement string, args ...any) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, service.evidenceDB, callbackStationServiceWitness)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var result callbackStationServiceEvidenceResponse
	var digest []byte
	var recorded sql.NullTime
	err = tx.QueryRowContext(ctx, statement, args...).Scan(&result.Outcome, &digest, &recorded)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	expected := sha256.Sum256(body)
	if !bytes.Equal(expected[:], digest) || !recorded.Valid || recorded.Time.UnixMicro() <= 0 {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := tx.Commit(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	result.Digest, result.RecordedAt = hex.EncodeToString(digest), recorded.Time.UTC()
	write(w, http.StatusOK, result)
}

func callbackStationServiceOutcome(w http.ResponseWriter, outcome string, err error) bool {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusForbidden)
	case err != nil:
		w.WriteHeader(http.StatusServiceUnavailable)
	case outcome == "conflict":
		w.WriteHeader(http.StatusConflict)
	case outcome == "stored" || outcome == "replayed":
		return true
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	return false
}

func beginCallbackStationServiceTransaction(ctx context.Context, db *sql.DB, role string) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	var exact bool
	if err := tx.QueryRowContext(ctx, `SELECT session_user::text=$1 AND current_user::text=$1`, role).Scan(&exact); err != nil || !exact {
		_ = tx.Rollback()
		return nil, errors.New("private callback station transaction has the wrong database authority")
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL synchronous_commit=on`); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}
