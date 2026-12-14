package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	localEnrollmentRole       = "v2_callback_enrollment_executor_local"
	enrollmentProfileEnv      = "V2_CALLBACK_ENROLLMENT_PROFILE"
	enrollmentDBEnv           = "V2_CALLBACK_ENROLLMENT_DB"
	enrollmentCAEnv           = "V2_CALLBACK_ENROLLMENT_CLIENT_CA"
	enrollmentLeafEnv         = "V2_CALLBACK_ENROLLMENT_LEAF_SHA256"
	enrollmentTenantEnv       = "V2_CALLBACK_ENROLLMENT_TENANT"
	enrollmentGenerationEnv   = "V2_CALLBACK_ENROLLMENT_GENERATION"
	enrollmentWrapperEnv      = "V2_CALLBACK_ENROLLMENT_WRAPPER_SHA256"
	enrollmentPreparationEnv  = "V2_CALLBACK_ENROLLMENT_PREPARATION_SHA256"
	enrollmentPromotionEnv    = "V2_CALLBACK_ENROLLMENT_PROMOTION_SHA256"
	enrollmentPromotePathsEnv = "V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS"
)

var enrollmentLocalDSN = regexp.MustCompile(
	`^postgres://v2_callback_enrollment_executor_local:[a-f0-9]{64}@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$`)

func callbackStationEnrollmentConfigured() bool {
	for _, name := range []string{enrollmentProfileEnv, enrollmentDBEnv, enrollmentCAEnv, enrollmentLeafEnv,
		enrollmentTenantEnv, enrollmentGenerationEnv, enrollmentWrapperEnv, enrollmentPreparationEnv,
		enrollmentPromotionEnv, enrollmentPromotePathsEnv} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	return false
}

func configuredCallbackStationEnrollment(ctx context.Context, voiceEnabled bool) (*callbackStationEnrollmentTransport, error) {
	if !callbackStationEnrollmentConfigured() {
		return nil, nil
	}
	scope := callbackPhysicalEndScope{tenant: os.Getenv(enrollmentTenantEnv), runtime: os.Getenv(enrollmentGenerationEnv)}
	pin, pinned := callbackTerminalPin(os.Getenv(enrollmentLeafEnv))
	wrapper, prep, promotion := os.Getenv(enrollmentWrapperEnv), os.Getenv(enrollmentPreparationEnv), os.Getenv(enrollmentPromotionEnv)
	paths, caPath, dsn := os.Getenv(enrollmentPromotePathsEnv), os.Getenv(enrollmentCAEnv), os.Getenv(enrollmentDBEnv)
	if !voiceEnabled || os.Getenv(enrollmentProfileEnv) != "installed-local" || !filepath.IsAbs(caPath) ||
		!pinned || !validCallbackPhysicalEndScope(scope) || !enrollmentLocalDSN.MatchString(dsn) ||
		!callbackPhysicalEndReleaseSHA256.MatchString(wrapper) || !callbackPhysicalEndReleaseSHA256.MatchString(prep) ||
		!callbackPhysicalEndReleaseSHA256.MatchString(promotion) || (paths != "" && paths != "true") {
		return nil, errors.New("callback Station enrollment requires a complete installed local profile")
	}
	data, err := os.ReadFile(caPath)
	if err != nil {
		return nil, errors.New("callback Station enrollment client CA is unavailable")
	}
	root, err := parseCallbackPhysicalEndClientCA(data, time.Now())
	if err != nil {
		return nil, errors.New("callback Station enrollment client CA is invalid")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != localEnrollmentRole || config.Database != "poutine_v2" {
		return nil, errors.New("callback Station enrollment database profile is invalid")
	}
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(15 * time.Minute)
	tx, err := beginCallbackStationServiceTransaction(ctx, db, localEnrollmentRole)
	if err != nil {
		_ = db.Close()
		return nil, errors.New("callback Station enrollment database role did not authenticate")
	}
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT v2_voice.callback_local_enrollment_receiver_ready($1,$2,$3)`, wrapper, prep, promotion).Scan(&ready)
	_ = tx.Rollback()
	if err != nil || !ready {
		_ = db.Close()
		return nil, errors.New("callback Station enrollment database did not verify its release")
	}
	return &callbackStationEnrollmentTransport{db: db, clientCA: root, leaf: pin, tenant: scope.tenant,
		generation: scope.runtime, role: localEnrollmentRole, allowPromotion: paths == "true"}, nil
}

func (transport *callbackStationEnrollmentTransport) addInstalledClientCA(roots *x509.CertPool, legacyPEM []byte, dedicated ...*x509.Certificate) error {
	if callbackClientCAUsesLegacyKey(transport.clientCA, legacyPEM) {
		return errors.New("callback Station enrollment client CA must differ from the legacy trust roots")
	}
	for _, root := range dedicated {
		if bytes.Equal(transport.clientCA.RawSubjectPublicKeyInfo, root.RawSubjectPublicKeyInfo) {
			return errors.New("callback Station enrollment client CA must differ from other dedicated trust roots")
		}
	}
	roots.AddCert(transport.clientCA)
	return nil
}

func (transport *callbackStationEnrollmentTransport) matchesClient(state *tls.ConnectionState) bool {
	trusted, _ := callbackPrivateClientChains(state, transport.clientCA)
	return trusted || callbackStationVerifiedLeaf(state, callbackStationEnrollmentName) != nil
}

func (transport *callbackStationEnrollmentTransport) privateHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case callbackStationEnrollmentPath, callbackStationEnrollmentLookupPath, callbackStationEnrollmentPromotePath:
			transport.ServeHTTP(w, r)
		default:
			if transport.matchesClient(r.TLS) {
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		}
	})
}
