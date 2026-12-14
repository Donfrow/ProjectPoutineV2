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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

const (
	connectedActivationProfileEnv = "V2_CALLBACK_CONNECTED_ACTIVATION_PROFILE"
	connectedActivationDBEnv      = "V2_CALLBACK_CONNECTED_ACTIVATION_BROKER_DB"
	connectedActivationCAEnv      = "V2_CALLBACK_CONNECTED_ACTIVATION_BROKER_CA"
	connectedActivationLeafEnv    = "V2_CALLBACK_CONNECTED_ACTIVATION_BROKER_LEAF_SHA256"
	connectedBrokerLocalRole      = "v2_callback_connected_broker_local"
)

type callbackPhysicalConnectedTransport struct {
	db       *sql.DB
	browser  *callbackBrowserLinkService
	clientCA *x509.Certificate
	scope    callbackPhysicalEndScope
	leaf     [sha256.Size]byte
}

func callbackPhysicalConnectedTransportConfigured() bool {
	return os.Getenv(connectedActivationProfileEnv) != "" || os.Getenv(connectedActivationDBEnv) != "" ||
		os.Getenv(connectedActivationCAEnv) != "" || os.Getenv(connectedActivationLeafEnv) != ""
}

func configuredCallbackPhysicalConnectedTransport(ctx context.Context, browser *callbackBrowserLinkService,
	station *callbackStationService, delivery *callbackPhysicalDeliveryTransport) (*callbackPhysicalConnectedTransport, error) {
	if !callbackPhysicalConnectedTransportConfigured() {
		return nil, nil
	}
	caPath := os.Getenv(connectedActivationCAEnv)
	leaf, pinned := callbackTerminalPin(os.Getenv(connectedActivationLeafEnv))
	if os.Getenv(connectedActivationProfileEnv) != "installed-local" || !filepath.IsAbs(caPath) || !pinned ||
		!connectedBrokerMatchesActivation(browser, station, delivery, leaf) {
		return nil, errors.New("physical callback connected broker requires matching installed-local Browser, Station and delivery profiles")
	}
	dsn := os.Getenv(connectedActivationDBEnv)
	if match := deliveryLocalDSN.FindStringSubmatch(dsn); len(match) == 0 || match[1] != connectedBrokerLocalRole {
		return nil, errors.New("physical callback connected broker database does not match its exact purpose role")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != connectedBrokerLocalRole || config.Database != "poutine_v2" || !connectedBrokerUniquePassword(config.Password) {
		return nil, errors.New("physical callback connected broker requires its distinct database credential")
	}
	pem, err := os.ReadFile(caPath)
	if err != nil {
		return nil, errors.New("physical callback connected broker client CA is unavailable")
	}
	root, err := parseCallbackPhysicalEndClientCA(pem, time.Now())
	if err != nil {
		return nil, errors.New("physical callback connected broker client CA is invalid")
	}
	// The control login can inspect the catalog without opening the worker role.
	if !callbackConnectedBrokerCatalogReady(ctx, browser.control) {
		return nil, errors.New("physical callback connected broker database did not verify its exact procedures and authority")
	}
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(15 * time.Minute)
	return &callbackPhysicalConnectedTransport{db: db, browser: browser, clientCA: root, scope: delivery.scope, leaf: leaf}, nil
}

func connectedBrokerMatchesActivation(browser *callbackBrowserLinkService, station *callbackStationService,
	delivery *callbackPhysicalDeliveryTransport, leaf [sha256.Size]byte) bool {
	if browser == nil || browser.control == nil || browser.activation == nil || station == nil || station.activation == nil ||
		station.browserLink != browser || delivery == nil || !validCallbackPhysicalEndScope(delivery.scope) ||
		!browser.activeFor(delivery.scope.tenant) || browser.activation.runtime != delivery.scope.runtime ||
		station.activation.tenant != delivery.scope.tenant || station.activation.runtime != delivery.scope.runtime ||
		leaf == browser.activation.leaf || leaf == station.activation.claimLeaf || leaf == station.activation.witnessLeaf {
		return false
	}
	for _, physicalLeaf := range delivery.pins {
		if leaf == physicalLeaf {
			return false
		}
	}
	return true
}

func connectedBrokerUniquePassword(password string) bool {
	others := []string{browserActivationDBEnv, callbackBrowserLinkControlDSNEnv, stationActivationClaimDBEnv, stationActivationWitnessDBEnv,
		callbackPhysicalEndWorkerDBEnv, terminalReportDBEnv, terminalWrapDBEnv, enrollmentDBEnv, parkDBEnv}
	for _, lane := range callbackPhysicalDeliveryLanes {
		others = append(others, deliveryActorEnv(lane.actor, "DB"))
	}
	for _, lane := range callbackRecipientActivationLanes {
		others = append(others, recipientActivationActorEnv(lane.actor, "DB"))
	}
	for _, name := range others {
		if dsn := os.Getenv(name); dsn != "" {
			if config, err := pgx.ParseConfig(dsn); err == nil && config.Password == password {
				return false
			}
		}
	}
	return true
}

func callbackConnectedBrokerCatalogReady(ctx context.Context, control *sql.DB) bool {
	tx, err := beginCallbackStationServiceTransaction(ctx, control, callbackBrowserLinkControlRole)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT current_database()='poutine_v2' AND 3=(
		SELECT count(*) FROM (VALUES
			('v2_voice.pilot_callback_connected_broker_key(bytea,uuid,uuid,uuid,uuid)',false),
			('v2_voice.pilot_claim_callback_physical_connected(bytea,uuid,uuid,uuid,uuid)',true),
			('v2_voice.pilot_confirm_callback_physical_connected(bytea,uuid,uuid,uuid,uuid,uuid,bytea,timestamptz,bytea)',true)
		) AS spec(signature,bounded)
		JOIN pg_catalog.pg_proc p ON p.oid=pg_catalog.to_regprocedure(spec.signature)
		JOIN pg_catalog.pg_roles r ON r.rolname=$1
		WHERE p.prosecdef AND p.proowner=pg_catalog.to_regrole('v2_callback_connected_broker_definer')
		AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp','app.current_tenant=']
		AND cardinality(p.proconfig)=CASE WHEN spec.bounded THEN 3 ELSE 2 END
		AND (NOT spec.bounded OR p.proconfig @> ARRAY['lock_timeout=175ms'])
		AND pg_catalog.has_function_privilege(r.oid,p.oid,'EXECUTE')
		AND NOT pg_catalog.has_schema_privilege(r.oid,'v2_voice','CREATE')
		AND NOT (r.rolinherit OR r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members m WHERE r.oid IN (m.member,m.roleid))
		AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a
			WHERE a.grantee=0 OR (a.grantee=r.oid AND a.is_grantable))
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
			WHERE n.nspname='v2_voice' AND c.relkind IN ('r','p','v','m','f')
			AND (pg_catalog.has_table_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
			OR pg_catalog.has_any_column_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES'))))`, connectedBrokerLocalRole).Scan(&ready)
	return err == nil && ready
}

func (transport *callbackPhysicalConnectedTransport) addClientCA(roots *x509.CertPool, legacyPEM []byte, dedicated ...*x509.Certificate) error {
	if callbackClientCAUsesLegacyKey(transport.clientCA, legacyPEM) {
		return errors.New("physical callback connected broker CA overlaps the legacy voice trust roots")
	}
	for _, root := range dedicated {
		if bytes.Equal(transport.clientCA.RawSubjectPublicKeyInfo, root.RawSubjectPublicKeyInfo) {
			return errors.New("physical callback connected broker CA overlaps another dedicated voice trust root")
		}
	}
	roots.AddCert(transport.clientCA)
	return nil
}

func (transport *callbackPhysicalConnectedTransport) privateClient(state *tls.ConnectionState) (allowed, belongs bool) {
	dedicated, other := callbackPrivateClientChains(state, transport.clientCA)
	leaf := callbackStationVerifiedLeaf(state, voicewire.CallbackPhysicalConnectedBrokerName)
	return dedicated && !other && leaf != nil && !leaf.IsCA && len(leaf.ExtKeyUsage) == 1 &&
		leaf.ExtKeyUsage[0] == x509.ExtKeyUsageClientAuth && len(leaf.UnknownExtKeyUsage) == 0 &&
		sha256.Sum256(leaf.Raw) == transport.leaf, dedicated || leaf != nil
}

func (transport *callbackPhysicalConnectedTransport) privateHandler(next http.Handler) http.Handler {
	broker := scopedCallbackPhysicalConnectedBrokerHandler(transport.db, transport.browser, connectedBrokerLocalRole, transport.scope)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		validPath := path == voicewire.CallbackPhysicalConnectedClaimPath || path == voicewire.CallbackPhysicalConnectedConfirmPath
		allowed, belongs := transport.privateClient(r.TLS)
		if validPath && allowed {
			broker.ServeHTTP(w, r)
			return
		}
		if validPath || belongs {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
