package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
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
	terminalProfileEnv   = "V2_CALLBACK_PHYSICAL_TERMINAL_PROFILE"
	terminalReportDBEnv  = "V2_CALLBACK_PHYSICAL_TERMINAL_REPORT_DB"
	terminalWrapDBEnv    = "V2_CALLBACK_PHYSICAL_TERMINAL_WRAP_DB"
	terminalCAEnv        = "V2_CALLBACK_PHYSICAL_TERMINAL_CLIENT_CA"
	terminalReporterEnv  = "V2_CALLBACK_PHYSICAL_TERMINAL_REPORT_LEAF_SHA256"
	terminalProjectorEnv = "V2_CALLBACK_PHYSICAL_TERMINAL_WRAP_LEAF_SHA256"
	terminalNativePinEnv = "V2_CALLBACK_PHYSICAL_TERMINAL_NATIVE_KEY"
	terminalTenantEnv    = "V2_CALLBACK_PHYSICAL_TERMINAL_TENANT"
	terminalRuntimeEnv   = "V2_CALLBACK_PHYSICAL_TERMINAL_RUNTIME"
	terminalWrapperEnv   = "V2_CALLBACK_PHYSICAL_TERMINAL_WRAPPER_SHA256"
	terminalInputEnv     = "V2_CALLBACK_PHYSICAL_TERMINAL_INPUTS_SHA256"
	localTerminalReport  = "v2_callback_physical_terminal_report_runtime_local"
	localTerminalWrap    = "v2_callback_physical_terminal_wrap_runtime_local"
)

var terminalLocalDSN = regexp.MustCompile(
	`^postgres://(v2_callback_physical_terminal_(report|wrap)_runtime_local):[a-f0-9]{64}@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$`)

type callbackPhysicalTerminalTransport struct {
	report, wrap                *sql.DB
	clientCA                    *x509.Certificate
	reporterLeaf, projectorLeaf [sha256.Size]byte
	scope                       callbackPhysicalEndScope
	nativePin                   string
}

func callbackPhysicalTerminalTransportConfigured() bool {
	for _, name := range []string{terminalProfileEnv, terminalReportDBEnv, terminalWrapDBEnv, terminalCAEnv, terminalReporterEnv,
		terminalProjectorEnv, terminalNativePinEnv, terminalTenantEnv, terminalRuntimeEnv, terminalWrapperEnv, terminalInputEnv} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	return false
}

func callbackTerminalPin(value string) ([sha256.Size]byte, bool) {
	var pin [sha256.Size]byte
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != len(pin) || hex.EncodeToString(raw) != value {
		return pin, false
	}
	copy(pin[:], raw)
	return pin, pin != ([sha256.Size]byte{})
}

func configuredCallbackPhysicalTerminalTransport(ctx context.Context, voiceEnabled bool) (*callbackPhysicalTerminalTransport, error) {
	if !callbackPhysicalTerminalTransportConfigured() {
		return nil, nil
	}
	reporter, reporterOK := callbackTerminalPin(os.Getenv(terminalReporterEnv))
	projector, projectorOK := callbackTerminalPin(os.Getenv(terminalProjectorEnv))
	nativePin := os.Getenv(terminalNativePinEnv)
	_, nativeOK := callbackTerminalPin(nativePin)
	scope := callbackPhysicalEndScope{tenant: os.Getenv(terminalTenantEnv), runtime: os.Getenv(terminalRuntimeEnv)}
	wrapper, inputs := os.Getenv(terminalWrapperEnv), os.Getenv(terminalInputEnv)
	caPath := os.Getenv(terminalCAEnv)
	if !voiceEnabled || os.Getenv(terminalProfileEnv) != "installed-local" || !filepath.IsAbs(caPath) ||
		!reporterOK || !projectorOK || reporter == projector || !nativeOK || !validCallbackPhysicalEndScope(scope) ||
		!callbackPhysicalEndReleaseSHA256.MatchString(wrapper) || !callbackPhysicalEndReleaseSHA256.MatchString(inputs) {
		return nil, errors.New("physical terminal transport requires a complete local profile")
	}
	data, err := os.ReadFile(caPath)
	if err != nil {
		return nil, errors.New("physical terminal client CA is unavailable")
	}
	root, err := parseCallbackPhysicalEndClientCA(data, time.Now())
	if err != nil {
		return nil, errors.New("physical terminal client CA is invalid")
	}
	report, err := openCallbackTerminalRole(ctx, os.Getenv(terminalReportDBEnv), localTerminalReport, wrapper, inputs)
	if err != nil {
		return nil, err
	}
	wrap, err := openCallbackTerminalRole(ctx, os.Getenv(terminalWrapDBEnv), localTerminalWrap, wrapper, inputs)
	if err != nil {
		_ = report.Close()
		return nil, err
	}
	return &callbackPhysicalTerminalTransport{report: report, wrap: wrap, clientCA: root, reporterLeaf: reporter,
		projectorLeaf: projector, scope: scope, nativePin: nativePin}, nil
}

func openCallbackTerminalRole(ctx context.Context, dsn, role, wrapper, inputs string) (*sql.DB, error) {
	matches := terminalLocalDSN.FindStringSubmatch(dsn)
	if len(matches) == 0 || matches[1] != role {
		return nil, errors.New("physical terminal database does not match the exact purpose role")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != role || config.Database != "poutine_v2" {
		return nil, errors.New("physical terminal database profile is invalid")
	}
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(15 * time.Minute)
	tx, err := beginCallbackStationServiceTransaction(ctx, db, role)
	if err != nil {
		_ = db.Close()
		return nil, errors.New("physical terminal database role did not authenticate")
	}
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT current_database()='poutine_v2' AND
		v2_voice.callback_local_terminal_receiver_ready($1,$2)`, wrapper, inputs).Scan(&ready)
	_ = tx.Rollback()
	if err != nil || !ready {
		_ = db.Close()
		return nil, errors.New("physical terminal database did not verify its release and purpose")
	}
	return db, nil
}

func (transport *callbackPhysicalTerminalTransport) addClientCA(roots *x509.CertPool, legacyPEM []byte, end *callbackPhysicalEndTransport) error {
	if callbackClientCAUsesLegacyKey(transport.clientCA, legacyPEM) ||
		(end != nil && bytes.Equal(transport.clientCA.RawSubjectPublicKeyInfo, end.clientCA.RawSubjectPublicKeyInfo)) {
		return errors.New("physical terminal client CA must differ from the existing voice and End trust roots")
	}
	roots.AddCert(transport.clientCA)
	return nil
}

func callbackTerminalLeafPurpose(state *tls.ConnectionState) (string, *x509.Certificate) {
	for _, purpose := range []string{callbackPhysicalTerminalReportName, callbackPhysicalTerminalWrapName} {
		if leaf := callbackStationVerifiedLeaf(state, purpose); leaf != nil {
			return purpose, leaf
		}
	}
	return "", nil
}

func (transport *callbackPhysicalTerminalTransport) clientPath(state *tls.ConnectionState) (path string, belongs bool) {
	dedicated, other := callbackPrivateClientChains(state, transport.clientCA)
	purpose, leaf := callbackTerminalLeafPurpose(state)
	belongs = dedicated || purpose != ""
	if !dedicated || other || leaf == nil || leaf.IsCA || len(leaf.ExtKeyUsage) != 1 ||
		leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(leaf.UnknownExtKeyUsage) != 0 {
		return "", belongs
	}
	pin := sha256.Sum256(leaf.Raw)
	switch {
	case purpose == callbackPhysicalTerminalReportName && pin == transport.reporterLeaf:
		return callbackPhysicalTerminalReportPath, true
	case purpose == callbackPhysicalTerminalWrapName && pin == transport.projectorLeaf:
		return callbackPhysicalTerminalWrapPath, true
	default:
		return "", belongs
	}
}

func (transport *callbackPhysicalTerminalTransport) privateHandler(next http.Handler) http.Handler {
	terminal := callbackPhysicalTerminalHandler(transport.report, transport.wrap, localTerminalReport, localTerminalWrap,
		transport.scope, transport.nativePin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		allowed, belongs := transport.clientPath(r.TLS)
		if allowed != "" && path == allowed {
			terminal.ServeHTTP(w, r)
			return
		}
		if belongs || path == callbackPhysicalTerminalReportPath || path == callbackPhysicalTerminalWrapPath {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
