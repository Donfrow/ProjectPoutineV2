package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

const (
	parkProfileEnv = "V2_CALLBACK_PHYSICAL_PARK_PROFILE"
	parkDBEnv      = "V2_CALLBACK_PHYSICAL_PARK_DB"
	parkCAEnv      = "V2_CALLBACK_PHYSICAL_PARK_CA"
	parkLeafEnv    = "V2_CALLBACK_PHYSICAL_PARK_LEAF_SHA256"
	parkTenantEnv  = "V2_CALLBACK_PHYSICAL_PARK_TENANT"
	parkRuntimeEnv = "V2_CALLBACK_PHYSICAL_PARK_RUNTIME"
	parkLocalRole  = "v2_callback_physical_park_proof_runtime_local"
)

var parkLocalDSN = regexp.MustCompile(
	`^postgres://v2_callback_physical_park_proof_runtime_local:[a-f0-9]{64}@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$`)

type callbackPhysicalParkTransport struct {
	db       *sql.DB
	clientCA *x509.Certificate
	leaf     [sha256.Size]byte
	scope    callbackPhysicalEndScope
}

func callbackPhysicalParkTransportConfigured() bool {
	for _, name := range []string{parkProfileEnv, parkDBEnv, parkCAEnv, parkLeafEnv, parkTenantEnv, parkRuntimeEnv} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	return false
}

func configuredCallbackPhysicalParkTransport(ctx context.Context, voiceEnabled bool) (*callbackPhysicalParkTransport, error) {
	if !callbackPhysicalParkTransportConfigured() {
		return nil, nil
	}
	scope := callbackPhysicalEndScope{tenant: os.Getenv(parkTenantEnv), runtime: os.Getenv(parkRuntimeEnv)}
	leaf, pinned := callbackTerminalPin(os.Getenv(parkLeafEnv))
	caPath, dsn := os.Getenv(parkCAEnv), os.Getenv(parkDBEnv)
	if !voiceEnabled || os.Getenv(parkProfileEnv) != "installed-local" || !filepath.IsAbs(caPath) ||
		!pinned || !validCallbackPhysicalEndScope(scope) || !parkLocalDSN.MatchString(dsn) {
		return nil, errors.New("physical callback Park receiver requires its complete local profile")
	}
	data, err := os.ReadFile(caPath)
	if err != nil {
		return nil, errors.New("physical callback Park client CA is unavailable")
	}
	root, err := parseCallbackPhysicalEndClientCA(data, time.Now())
	if err != nil {
		return nil, errors.New("physical callback Park client CA is invalid")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != parkLocalRole || config.Database != "poutine_v2" {
		return nil, errors.New("physical callback Park database profile is invalid")
	}
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(15 * time.Minute)
	tx, err := beginCallbackStationServiceTransaction(ctx, db, parkLocalRole)
	if err != nil {
		_ = db.Close()
		return nil, errors.New("physical callback Park database role did not authenticate")
	}
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT v2_voice.callback_local_park_receiver_ready()
		AND coalesce(has_function_privilege(current_user,to_regprocedure('v2_voice.resolve_callback_physical_park_proof(bytea,uuid,uuid,uuid)'),'EXECUTE'),false)
		AND coalesce(has_function_privilege(current_user,to_regprocedure('v2_voice.pilot_record_callback_physical_park_proof(bytea,bytea,bytea,bytea,bytea,smallint)'),'EXECUTE'),false)`).Scan(&ready)
	_ = tx.Rollback()
	if err != nil || !ready {
		_ = db.Close()
		return nil, errors.New("physical callback Park receiver could not verify its release and procedures")
	}
	return &callbackPhysicalParkTransport{db: db, clientCA: root, leaf: leaf, scope: scope}, nil
}

func (transport *callbackPhysicalParkTransport) addClientCA(roots *x509.CertPool, legacyPEM []byte, dedicated ...*x509.Certificate) error {
	if callbackClientCAUsesLegacyKey(transport.clientCA, legacyPEM) {
		return errors.New("physical callback Park client CA overlaps the legacy voice trust roots")
	}
	for _, root := range dedicated {
		if bytes.Equal(transport.clientCA.RawSubjectPublicKeyInfo, root.RawSubjectPublicKeyInfo) {
			return errors.New("physical callback Park client CA overlaps another dedicated voice trust root")
		}
	}
	roots.AddCert(transport.clientCA)
	return nil
}

func (transport *callbackPhysicalParkTransport) privateClient(state *tls.ConnectionState) (verified, belongs bool) {
	dedicated, other := callbackPrivateClientChains(state, transport.clientCA)
	leaf := callbackStationVerifiedLeaf(state, voicewire.CallbackPhysicalParkProofName)
	belongs = dedicated || leaf != nil
	return dedicated && !other && leaf != nil && !leaf.IsCA && len(leaf.ExtKeyUsage) == 1 &&
		leaf.ExtKeyUsage[0] == x509.ExtKeyUsageClientAuth && len(leaf.UnknownExtKeyUsage) == 0 &&
		sha256.Sum256(leaf.Raw) == transport.leaf, belongs
}

func (transport *callbackPhysicalParkTransport) privateHandler(next http.Handler) http.Handler {
	park := scopedCallbackPhysicalParkProofHandler(transport.db, parkLocalRole, transport.scope)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		boundPath := r.URL.EscapedPath() == voicewire.CallbackPhysicalParkProofPath
		verified, belongs := transport.privateClient(r.TLS)
		if boundPath && verified {
			park.ServeHTTP(w, r)
			return
		}
		if boundPath || belongs {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
