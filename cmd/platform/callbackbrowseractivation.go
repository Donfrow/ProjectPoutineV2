package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

const (
	browserActivationProfileEnv = "V2_CALLBACK_BROWSER_ACTIVATION_PROFILE"
	browserActivationDBEnv      = "V2_CALLBACK_BROWSER_ACTIVATION_DB"
	browserActivationRuntimeEnv = "V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME"
	browserActivationLeafEnv    = "V2_CALLBACK_BROWSER_ACTIVATION_LEAF_SHA256"
	browserActivationCAEnv      = "V2_CALLBACK_BROWSER_ACTIVATION_CLIENT_CA"
	browserActivationProcedure  = "v2_voice.pilot_activate_callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid)"
	browserLegacyProcedure      = "v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)"
)

var browserActivationDSN = regexp.MustCompile("^postgres://v2_callback_browser_link_runtime:[a-f0-9]{64}@postgres\\.projectpoutine-v2\\.svc\\.cluster\\.local:5432/poutine_v2\\?sslmode=disable$")

type callbackBrowserActivation struct {
	runtime  string
	leaf     [sha256.Size]byte
	clientCA *x509.Certificate
}

func callbackBrowserActivationConfigured() bool {
	return os.Getenv(browserActivationProfileEnv) != "" || os.Getenv(browserActivationDBEnv) != "" ||
		os.Getenv(browserActivationRuntimeEnv) != "" || os.Getenv(browserActivationLeafEnv) != "" || os.Getenv(browserActivationCAEnv) != ""
}

func configuredCallbackBrowserActivation(ctx context.Context, control *sql.DB, controlConfig *pgx.ConnConfig) (*callbackBrowserActivation, *sql.DB, error) {
	if !callbackBrowserActivationConfigured() {
		return nil, nil, nil
	}
	dsn := os.Getenv(browserActivationDBEnv)
	runtime := os.Getenv(browserActivationRuntimeEnv)
	leaf, pinned := callbackTerminalPin(os.Getenv(browserActivationLeafEnv))
	if os.Getenv(browserActivationProfileEnv) != "installed-local" || !browserActivationDSN.MatchString(dsn) ||
		!voicewire.IsUUID(runtime) || runtime == "00000000-0000-0000-0000-000000000000" || !pinned {
		return nil, nil, errors.New("callback Browser activation requires its complete installed-local profile")
	}
	clientCA, err := loadCallbackStationClientCA(os.Getenv(browserActivationCAEnv))
	if err != nil {
		return nil, nil, fmt.Errorf("callback Browser activation: %w", err)
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != callbackBrowserLinkRuntimeRole || config.Database != "poutine_v2" || config.Password == controlConfig.Password {
		return nil, nil, errors.New("callback Browser activation requires a separate runtime credential")
	}

	// The operator seals the runtime role until arm. Verify its catalog grants
	// using the control login, leaving the runtime pool unopened until use.
	tx, err := beginCallbackStationServiceTransaction(ctx, control, callbackBrowserLinkControlRole)
	if err != nil {
		return nil, nil, errors.New("callback Browser activation control database did not authenticate")
	}
	defer tx.Rollback()
	var ready bool
	err = tx.QueryRowContext(ctx, "SELECT current_database()='poutine_v2' AND EXISTS ("+
		"SELECT FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_roles r ON r.rolname=$1 "+
		"WHERE p.oid=pg_catalog.to_regprocedure($2) AND p.prosecdef "+
		"AND p.proowner='v2_callback_browser_link_definer'::regrole "+
		"AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp','lock_timeout=250ms','app.current_tenant='] "+
		"AND pg_catalog.has_function_privilege(r.oid,p.oid,'EXECUTE') "+
		"AND NOT pg_catalog.has_function_privilege(r.oid,pg_catalog.to_regprocedure($3),'EXECUTE') "+
		"AND NOT (r.rolcanlogin OR r.rolinherit OR r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls) "+
		"AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members m WHERE r.oid IN (m.member,m.roleid)) "+
		"AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) a WHERE a.grantee=0))",
		callbackBrowserLinkRuntimeRole, browserActivationProcedure, browserLegacyProcedure).Scan(&ready)
	if err != nil || !ready {
		return nil, nil, errors.New("callback Browser activation database facade did not pass readiness")
	}
	pool := stdlib.OpenDB(*config)
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(1)
	pool.SetConnMaxLifetime(15 * time.Minute)
	return &callbackBrowserActivation{runtime: runtime, leaf: leaf, clientCA: clientCA}, pool, nil
}

func (activation *callbackBrowserActivation) verifyAdapter(state *tls.ConnectionState) bool {
	allowed, _ := activation.privateClient(state)
	return allowed
}

func (activation *callbackBrowserActivation) privateClient(state *tls.ConnectionState) (allowed, belongs bool) {
	leaf := callbackStationVerifiedLeaf(state, voicewire.CallbackBrowserLinkAdapterName)
	pinned := leaf != nil && !leaf.IsCA && len(leaf.ExtKeyUsage) == 1 && leaf.ExtKeyUsage[0] == x509.ExtKeyUsageClientAuth &&
		len(leaf.UnknownExtKeyUsage) == 0 && sha256.Sum256(leaf.Raw) == activation.leaf
	if activation.clientCA == nil {
		return pinned, leaf != nil
	}
	dedicated, other := callbackPrivateClientChains(state, activation.clientCA)
	return pinned && dedicated && !other, dedicated || leaf != nil
}
