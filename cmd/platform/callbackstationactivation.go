package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

const (
	stationActivationProfileEnv     = "V2_CALLBACK_STATION_ACTIVATION_PROFILE"
	stationActivationClaimDBEnv     = "V2_CALLBACK_STATION_ACTIVATION_CLAIM_DB"
	stationActivationWitnessDBEnv   = "V2_CALLBACK_STATION_ACTIVATION_WITNESS_DB"
	stationActivationClaimLeafEnv   = "V2_CALLBACK_STATION_ACTIVATION_CLAIM_LEAF_SHA256"
	stationActivationWitnessLeafEnv = "V2_CALLBACK_STATION_ACTIVATION_WITNESS_LEAF_SHA256"
	stationActivationCAEnv          = "V2_CALLBACK_STATION_ACTIVATION_CLIENT_CA"
)

var stationActivationDSN = regexp.MustCompile(`^postgres://(v2_callback_station_service_executor|v2_callback_station_witness):[a-f0-9]{64}@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$`)

type callbackStationActivation struct {
	tenant, runtime        string
	claimLeaf, witnessLeaf [sha256.Size]byte
	clientCA               *x509.Certificate
}

func callbackStationActivationConfigured() bool {
	return os.Getenv(stationActivationProfileEnv) != "" || os.Getenv(stationActivationClaimDBEnv) != "" ||
		os.Getenv(stationActivationWitnessDBEnv) != "" || os.Getenv(stationActivationClaimLeafEnv) != "" ||
		os.Getenv(stationActivationWitnessLeafEnv) != "" || os.Getenv(stationActivationCAEnv) != ""
}

func configuredCallbackStationActivation(ctx context.Context, link *callbackBrowserLinkService) (*callbackStationService, error) {
	if !callbackStationActivationConfigured() {
		return nil, nil
	}
	claimLeaf, claimPinned := callbackTerminalPin(os.Getenv(stationActivationClaimLeafEnv))
	witnessLeaf, witnessPinned := callbackTerminalPin(os.Getenv(stationActivationWitnessLeafEnv))
	if os.Getenv(stationActivationProfileEnv) != "installed-local" || callbackStationServiceConfigured() ||
		link == nil || link.control == nil || link.activation == nil || !claimPinned || !witnessPinned ||
		claimLeaf == witnessLeaf || claimLeaf == link.activation.leaf || witnessLeaf == link.activation.leaf {
		return nil, errors.New("callback Station activation requires its complete installed-local Browser profile")
	}
	clientCA, err := loadCallbackStationClientCA(os.Getenv(stationActivationCAEnv))
	if err != nil {
		return nil, fmt.Errorf("callback Station activation: %w", err)
	}
	claim, errClaim := parseStationActivationDSN(os.Getenv(stationActivationClaimDBEnv), callbackStationServiceExecutor)
	witness, errWitness := parseStationActivationDSN(os.Getenv(stationActivationWitnessDBEnv), callbackStationServiceWitness)
	if errClaim != nil || errWitness != nil || claim.Password == witness.Password {
		return nil, errors.New("callback Station activation requires separate scoped database credentials")
	}

	// Use the Browser control login to inspect the sealed role catalogs. The
	// executor and witness pools open no connections until after provisioning.
	tx, err := beginCallbackStationServiceTransaction(ctx, link.control, callbackBrowserLinkControlRole)
	if err != nil {
		return nil, errors.New("callback Station activation control database did not authenticate")
	}
	defer tx.Rollback()
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT current_database()='poutine_v2' AND 2=(
		SELECT count(*) FROM (VALUES ($1::text,$2::text,$3::text,$4::text),($5::text,$6::text,$7::text,$8::text))
			authority(role_name,own_procedure,other_procedure,owner_name)
		JOIN pg_catalog.pg_roles r ON r.rolname=authority.role_name
		JOIN pg_catalog.pg_proc p ON p.oid=pg_catalog.to_regprocedure(authority.own_procedure)
		WHERE p.prosecdef AND p.proowner=pg_catalog.to_regrole(authority.owner_name)
		AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp','lock_timeout=250ms','app.current_tenant=']
		AND pg_catalog.has_function_privilege(r.oid,p.oid,'EXECUTE')
		AND NOT pg_catalog.has_function_privilege(r.oid,pg_catalog.to_regprocedure(authority.other_procedure),'EXECUTE')
		AND NOT (r.rolcanlogin OR r.rolinherit OR r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
		AND NOT pg_catalog.has_schema_privilege(r.oid,'v2_voice','CREATE')
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members m WHERE r.oid IN (m.member,m.roleid))
		AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) a WHERE a.grantee=0)
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
			WHERE n.nspname='v2_voice' AND c.relkind IN ('r','p','v','m','f')
			AND (pg_catalog.has_table_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
				OR pg_catalog.has_any_column_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES'))))`,
		callbackStationServiceExecutor, callbackStationServiceLinkedClaimV2Proc, callbackStationServicePairProc, "v2_callback_station_service_claim_definer",
		callbackStationServiceWitness, callbackStationServicePairProc, callbackStationServiceLinkedClaimV2Proc, "v2_callback_station_service_evidence_definer").Scan(&ready)
	if err != nil || !ready {
		return nil, errors.New("callback Station activation database procedures did not pass readiness")
	}
	claimDB, witnessDB := stdlib.OpenDB(*claim), stdlib.OpenDB(*witness)
	for _, pool := range []*sql.DB{claimDB, witnessDB} {
		pool.SetMaxOpenConns(2)
		pool.SetMaxIdleConns(1)
		pool.SetConnMaxLifetime(15 * time.Minute)
	}
	return &callbackStationService{
		claimDB: claimDB, evidenceDB: witnessDB, browserLink: link,
		activation: &callbackStationActivation{tenant: link.tenant, runtime: link.activation.runtime,
			claimLeaf: claimLeaf, witnessLeaf: witnessLeaf, clientCA: clientCA},
	}, nil
}

func parseStationActivationDSN(dsn, role string) (*pgx.ConnConfig, error) {
	if !stationActivationDSN.MatchString(dsn) {
		return nil, errors.New("invalid Station activation database profile")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != role || config.Database != "poutine_v2" {
		return nil, errors.New("invalid Station activation database role")
	}
	return config, nil
}

func (activation *callbackStationActivation) verifyStationTLS(state tls.ConnectionState) (allowed, belongs bool) {
	var dedicated, other bool
	if activation.clientCA != nil {
		dedicated, other = callbackPrivateClientChains(&state, activation.clientCA)
	}
	if len(state.PeerCertificates) == 0 || state.PeerCertificates[0] == nil {
		return false, dedicated
	}
	validChain := activation.clientCA == nil || dedicated && !other
	for _, name := range state.PeerCertificates[0].DNSNames {
		switch name {
		case callbackStationServiceExecutorName:
			return validChain && stationActivationPinnedLeaf(&state, name, activation.claimLeaf), true
		case callbackStationServiceWitnessName:
			return validChain && stationActivationPinnedLeaf(&state, name, activation.witnessLeaf), true
		}
	}
	return false, dedicated
}

func stationActivationPinnedLeaf(state *tls.ConnectionState, purpose string, pin [sha256.Size]byte) bool {
	leaf := callbackStationVerifiedLeaf(state, purpose)
	return leaf != nil && !leaf.IsCA && len(leaf.ExtKeyUsage) == 1 && leaf.ExtKeyUsage[0] == x509.ExtKeyUsageClientAuth &&
		len(leaf.UnknownExtKeyUsage) == 0 && sha256.Sum256(leaf.Raw) == pin
}

func (activation *callbackStationActivation) privateHandler(service *callbackStationService, fallback http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var purpose string
		var pin [sha256.Size]byte
		var handle func(http.ResponseWriter, *http.Request, [sha256.Size]byte)
		switch r.URL.Path {
		case privatePlanPath:
			purpose, pin, handle = callbackStationServiceExecutorName, activation.claimLeaf, service.privatePlan
		case callbackStationServiceClaimV2Path:
			purpose, pin, handle = callbackStationServiceExecutorName, activation.claimLeaf, service.claimV2
		case voicewire.CallbackPlatformPreflightPath:
			if !service.platformPreflight {
				w.Header().Set("Cache-Control", "no-store")
				http.NotFound(w, r)
				return
			}
			purpose, pin, handle = callbackStationServiceExecutorName, activation.claimLeaf, service.reportPlatformPreflight
		case callbackStationServicePairPath:
			purpose, pin, handle = callbackStationServiceWitnessName, activation.witnessLeaf, service.evidencePair
		case callbackStationServiceClaimPath, callbackStationServiceEvidencePath:
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		default:
			if r.TLS != nil {
				if _, belongs := activation.verifyStationTLS(*r.TLS); belongs {
					w.Header().Set("Cache-Control", "no-store")
					w.WriteHeader(http.StatusForbidden)
					return
				}
			}
			fallback.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		dedicated, other := true, false
		if activation.clientCA != nil {
			dedicated, other = callbackPrivateClientChains(r.TLS, activation.clientCA)
		}
		if !dedicated || other || !stationActivationPinnedLeaf(r.TLS, purpose, pin) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		handle(w, r, pin)
	})
}

func (activation *callbackStationActivation) allowsScope(tenant, runtime string) bool {
	return tenant == activation.tenant && runtime == activation.runtime
}
