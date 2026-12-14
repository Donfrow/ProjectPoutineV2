package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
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
	callbackPhysicalEndWorkerDBEnv = "V2_CALLBACK_PHYSICAL_END_WORKER_DB"
	callbackPhysicalEndClientCAEnv = "V2_CALLBACK_PHYSICAL_END_CLIENT_CA"
	callbackPhysicalEndProfileEnv  = "V2_CALLBACK_PHYSICAL_END_PROFILE"
	callbackPhysicalEndTenantEnv   = "V2_CALLBACK_PHYSICAL_END_TENANT"
	callbackPhysicalEndRuntimeEnv  = "V2_CALLBACK_PHYSICAL_END_RUNTIME"
	callbackPhysicalEndWrapperEnv  = "V2_CALLBACK_PHYSICAL_END_WRAPPER_SHA256"
	callbackPhysicalEndInputsEnv   = "V2_CALLBACK_PHYSICAL_END_INPUTS_SHA256"
	callbackPhysicalEndLocalRole   = "v2_callback_physical_end_worker_local"
)

var callbackPhysicalEndScratchDB = regexp.MustCompile(`^ppv2_offer_qa_[a-z0-9_]+$`)
var callbackPhysicalEndLocalDSN = regexp.MustCompile(
	`^postgres://v2_callback_physical_end_worker_local:[a-f0-9]{64}@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$`)
var callbackPhysicalEndReleaseSHA256 = regexp.MustCompile(`^[a-f0-9]{64}$`)

type callbackPhysicalEndScope struct {
	tenant, runtime string
}

func (scope callbackPhysicalEndScope) allows(tenant, runtime string) bool {
	return scope == (callbackPhysicalEndScope{}) || (tenant == scope.tenant && runtime == scope.runtime)
}

type callbackPhysicalEndTransport struct {
	db       *sql.DB
	clientCA *x509.Certificate
	role     string
	scope    callbackPhysicalEndScope
}

func callbackPhysicalEndTransportConfigured() bool {
	return os.Getenv(callbackPhysicalEndWorkerDBEnv) != "" || os.Getenv(callbackPhysicalEndClientCAEnv) != "" ||
		os.Getenv(callbackPhysicalEndProfileEnv) != "" || os.Getenv(callbackPhysicalEndTenantEnv) != "" ||
		os.Getenv(callbackPhysicalEndRuntimeEnv) != "" || os.Getenv(callbackPhysicalEndWrapperEnv) != "" ||
		os.Getenv(callbackPhysicalEndInputsEnv) != ""
}

func configuredCallbackPhysicalEndTransport(ctx context.Context, voiceEnabled bool) (*callbackPhysicalEndTransport, error) {
	dsn, caPath := os.Getenv(callbackPhysicalEndWorkerDBEnv), os.Getenv(callbackPhysicalEndClientCAEnv)
	if !callbackPhysicalEndTransportConfigured() {
		return nil, nil
	}
	if !voiceEnabled || dsn == "" || !filepath.IsAbs(caPath) {
		return nil, errors.New("physical callback End transport requires voice ingress, a worker database login and its client CA")
	}
	scope := callbackPhysicalEndScope{tenant: os.Getenv(callbackPhysicalEndTenantEnv), runtime: os.Getenv(callbackPhysicalEndRuntimeEnv)}
	wrapperSHA, inputsSHA := os.Getenv(callbackPhysicalEndWrapperEnv), os.Getenv(callbackPhysicalEndInputsEnv)
	profile := os.Getenv(callbackPhysicalEndProfileEnv)
	role, err := selectCallbackPhysicalEndProfile(profile, dsn, scope, wrapperSHA, inputsSHA)
	if err != nil {
		return nil, err
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != role ||
		(role == callbackPhysicalEndWorkerRole && !callbackPhysicalEndScratchDB.MatchString(config.Database)) ||
		(role == callbackPhysicalEndLocalRole && config.Database != "poutine_v2") {
		return nil, errors.New("physical callback End worker database does not match its profile")
	}
	data, err := os.ReadFile(caPath)
	if err != nil {
		return nil, errors.New("physical callback End client CA is unavailable")
	}
	root, err := parseCallbackPhysicalEndClientCA(data, time.Now())
	if err != nil {
		return nil, err
	}
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(15 * time.Minute)
	tx, err := beginCallbackStationServiceTransaction(ctx, db, role)
	if err != nil {
		_ = db.Close()
		return nil, errors.New("physical callback End transport could not authenticate its worker database")
	}
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT current_database()=$1 AND
		bool_and(has_function_privilege(to_regprocedure(proc),'EXECUTE') IS TRUE)
		FROM unnest(ARRAY['v2_voice.pilot_next_callback_physical_end(bytea,uuid,uuid,uuid)',
		'v2_voice.pilot_claim_callback_physical_end(bytea,uuid,uuid,uuid,uuid)',
		'v2_voice.pilot_claim_callback_physical_connected_end(bytea,uuid,uuid,uuid,uuid)']) AS procedures(proc)`, config.Database).Scan(&ready)
	if err == nil && ready && role == callbackPhysicalEndLocalRole {
		err = tx.QueryRowContext(ctx, `SELECT v2_voice.callback_local_end_receiver_ready($1,$2)`, wrapperSHA, inputsSHA).Scan(&ready)
	}
	_ = tx.Rollback()
	if err != nil || !ready {
		_ = db.Close()
		return nil, errors.New("physical callback End worker database did not verify its procedures and release profile")
	}
	return &callbackPhysicalEndTransport{db: db, clientCA: root, role: role, scope: scope}, nil
}

func selectCallbackPhysicalEndProfile(profile, dsn string, scope callbackPhysicalEndScope, wrapper, inputs string) (string, error) {
	switch profile {
	case "":
		if scope == (callbackPhysicalEndScope{}) && wrapper == "" && inputs == "" {
			return callbackPhysicalEndWorkerRole, nil
		}
	case "installed-local":
		if callbackPhysicalEndLocalDSN.MatchString(dsn) && validCallbackPhysicalEndScope(scope) &&
			callbackPhysicalEndReleaseSHA256.MatchString(wrapper) && callbackPhysicalEndReleaseSHA256.MatchString(inputs) {
			return callbackPhysicalEndLocalRole, nil
		}
	}
	return "", errors.New("physical callback End transport profile is invalid")
}

func validCallbackPhysicalEndScope(scope callbackPhysicalEndScope) bool {
	const zero = "00000000-0000-0000-0000-000000000000"
	return scope.tenant != zero && scope.runtime != zero && voicewire.IsUUID(scope.tenant) && voicewire.IsUUID(scope.runtime)
}

func parseCallbackPhysicalEndClientCA(data []byte, now time.Time) (*x509.Certificate, error) {
	invalid := errors.New("physical callback End client CA must be a single current root certificate")
	data = bytes.TrimSpace(data)
	block, rest := pem.Decode(data)
	if !bytes.HasPrefix(data, []byte("-----BEGIN CERTIFICATE-----")) || block == nil || block.Type != "CERTIFICATE" ||
		len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, invalid
	}
	root, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !root.BasicConstraintsValid || !root.IsCA || root.KeyUsage&x509.KeyUsageCertSign == 0 ||
		!bytes.Equal(root.RawIssuer, root.RawSubject) || root.CheckSignatureFrom(root) != nil ||
		now.Before(root.NotBefore) || !now.Before(root.NotAfter) {
		return nil, invalid
	}
	return root, nil
}

func (transport *callbackPhysicalEndTransport) addClientCA(roots *x509.CertPool, legacyPEM []byte) error {
	if callbackClientCAUsesLegacyKey(transport.clientCA, legacyPEM) {
		return errors.New("physical callback End client CA must differ from the existing voice trust roots")
	}
	roots.AddCert(transport.clientCA)
	return nil
}

func callbackClientCAUsesLegacyKey(root *x509.Certificate, legacyPEM []byte) bool {
	for len(legacyPEM) != 0 {
		block, rest := pem.Decode(legacyPEM)
		if block == nil {
			break
		}
		legacyPEM = rest
		if block.Type == "CERTIFICATE" {
			legacy, err := x509.ParseCertificate(block.Bytes)
			if err == nil && bytes.Equal(legacy.RawSubjectPublicKeyInfo, root.RawSubjectPublicKeyInfo) {
				return true
			}
		}
	}
	return false
}

// The TLS verifier validates signatures and usage first. Bind the resulting
// chain to the End-only CA and forbid mixed trust if the leaf has multiple paths.
func (transport *callbackPhysicalEndTransport) clientChains(state *tls.ConnectionState) (end, legacy bool) {
	return callbackPrivateClientChains(state, transport.clientCA)
}

func callbackPrivateClientChains(state *tls.ConnectionState, root *x509.Certificate) (dedicated, other bool) {
	if state == nil {
		return false, false
	}
	for _, chain := range state.VerifiedChains {
		if len(chain) != 0 && chain[len(chain)-1] != nil && bytes.Equal(chain[len(chain)-1].Raw, root.Raw) {
			dedicated = true
		} else {
			other = true
		}
	}
	return dedicated, other
}

func callbackPhysicalEndLeaf(state *tls.ConnectionState) *x509.Certificate {
	leaf := callbackStationVerifiedLeaf(state, voicewire.CallbackPhysicalEndWorkerName)
	if leaf == nil || leaf.IsCA || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(leaf.UnknownExtKeyUsage) != 0 {
		return nil
	}
	return leaf
}

func (transport *callbackPhysicalEndTransport) privateHandler(next http.Handler) http.Handler {
	role := transport.role
	if role == "" {
		role = callbackPhysicalEndWorkerRole
	}
	dispatch := callbackPhysicalEndDispatchHandler(transport.db, role, transport.scope)
	classic := callbackPhysicalEndClaimHandler(transport.db, role, transport.scope)
	connected := callbackPhysicalConnectedEndClaimHandler(transport.db, role, transport.scope)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var handler http.Handler
		switch r.URL.EscapedPath() {
		case voicewire.CallbackPhysicalEndDispatchPath:
			handler = dispatch
		case voicewire.CallbackPhysicalEndClaimPath:
			handler = classic
		case voicewire.CallbackPhysicalConnectedEndClaimPath:
			handler = connected
		}
		end, legacy := transport.clientChains(r.TLS)
		worker := callbackPhysicalEndLeaf(r.TLS) != nil
		if handler != nil && end && !legacy && worker {
			handler.ServeHTTP(w, r)
			return
		}
		if end || worker || handler != nil {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
