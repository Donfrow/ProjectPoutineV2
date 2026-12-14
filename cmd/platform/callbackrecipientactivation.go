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
	recipientActivationProfileEnv = "V2_CALLBACK_RECIPIENT_ACTIVATION_PROFILE"
	recipientActivationCAEnv      = "V2_CALLBACK_RECIPIENT_ACTIVATION_CA"
)

var recipientActivationDSN = regexp.MustCompile(`^postgres://(v2_callback_[a-z_]+):[a-f0-9]{64}@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$`)

var callbackRecipientActivationLanes = [...]struct {
	actor, role, purpose, path, procedure, owner string
}{
	{"CHECKPOINT", callbackParkCheckpointRole, voicewire.CallbackStationParkWitnessName, voicewire.CallbackStationParkCheckpointPath,
		callbackParkCheckpointProc, "v2_callback_recipient_eligibility_definer"},
	{"ELIGIBILITY", callbackRecipientEligibilityRole, voicewire.CallbackRecipientEligibilityName, voicewire.CallbackRecipientEligibilityPath,
		callbackRecipientEligibilityProc, "v2_callback_recipient_eligibility_definer"},
	{"CUSTODY_WITNESS", callbackPhysicalCustodyWitnessRole, voicewire.CallbackPhysicalCustodyWitnessName, voicewire.CallbackCustodyAttestationPath,
		callbackCustodyWitnessProc, "v2_callback_custody_definer"},
	{"PHYSICAL_TRANSFER", callbackPhysicalTransferRole, voicewire.CallbackPhysicalCustodyTransferName, voicewire.CallbackPhysicalCustodyTransferPath,
		callbackPhysicalTransferProc, "v2_callback_custody_definer"},
}

type callbackRecipientActivation struct {
	clientCA *x509.Certificate
	scope    callbackPhysicalEndScope
	pins     [len(callbackRecipientActivationLanes)][sha256.Size]byte
	dbs      [len(callbackRecipientActivationLanes)]*sql.DB
}

func recipientActivationActorEnv(actor, suffix string) string {
	return "V2_CALLBACK_RECIPIENT_ACTIVATION_" + actor + "_" + suffix
}

func callbackRecipientActivationConfigured() bool {
	if os.Getenv(recipientActivationProfileEnv) != "" || os.Getenv(recipientActivationCAEnv) != "" {
		return true
	}
	for _, lane := range callbackRecipientActivationLanes {
		if os.Getenv(recipientActivationActorEnv(lane.actor, "DB")) != "" ||
			os.Getenv(recipientActivationActorEnv(lane.actor, "LEAF_SHA256")) != "" {
			return true
		}
	}
	return false
}

func legacyCallbackRecipientConfigured() bool {
	return callbackRecipientEligibilityConfigured() || callbackCustodyTransferConfigured() ||
		callbackPhysicalCustodyWitnessConfigured() || callbackPhysicalCustodyTransferConfigured()
}

func configuredCallbackRecipientActivation(ctx context.Context, link *callbackBrowserLinkService,
	station *callbackStationService) (*callbackRecipientActivation, error) {
	if !callbackRecipientActivationConfigured() {
		return nil, nil
	}
	caPath := os.Getenv(recipientActivationCAEnv)
	if os.Getenv(recipientActivationProfileEnv) != "installed-local" || legacyCallbackRecipientConfigured() ||
		link == nil || link.control == nil || link.activation == nil || station == nil || station.activation == nil ||
		station.browserLink != link || !filepath.IsAbs(caPath) {
		return nil, errors.New("callback recipient activation requires its complete installed-local Browser and Station profile")
	}
	activation := &callbackRecipientActivation{
		scope: callbackPhysicalEndScope{tenant: link.tenant, runtime: link.activation.runtime},
	}
	if !validCallbackPhysicalEndScope(activation.scope) ||
		!station.activation.allowsScope(activation.scope.tenant, activation.scope.runtime) {
		return nil, errors.New("callback recipient activation requires the exact Browser and Station scope")
	}
	usedPins := map[[sha256.Size]byte]bool{
		link.activation.leaf: true, station.activation.claimLeaf: true, station.activation.witnessLeaf: true,
	}
	usedPasswords := make(map[string]bool)
	for _, env := range []string{callbackBrowserBindingDBEnv, browserActivationDBEnv, stationActivationClaimDBEnv, stationActivationWitnessDBEnv} {
		config, err := pgx.ParseConfig(os.Getenv(env))
		if err != nil || config.Password == "" {
			return nil, errors.New("callback recipient activation requires scoped upstream credentials")
		}
		usedPasswords[config.Password] = true
	}
	var configs [len(callbackRecipientActivationLanes)]*pgx.ConnConfig
	for index, lane := range callbackRecipientActivationLanes {
		pin, valid := callbackTerminalPin(os.Getenv(recipientActivationActorEnv(lane.actor, "LEAF_SHA256")))
		if !valid || usedPins[pin] {
			return nil, errors.New("callback recipient activation requires a distinct pinned leaf for each purpose")
		}
		usedPins[pin] = true
		activation.pins[index] = pin
		config, err := parseRecipientActivationDSN(os.Getenv(recipientActivationActorEnv(lane.actor, "DB")), lane.role)
		if err != nil || usedPasswords[config.Password] {
			return nil, errors.New("callback recipient activation requires a distinct local credential for each purpose")
		}
		usedPasswords[config.Password] = true
		configs[index] = config
	}
	pem, err := os.ReadFile(caPath)
	if err != nil {
		return nil, errors.New("callback recipient activation client CA is unavailable")
	}
	activation.clientCA, err = parseCallbackPhysicalEndClientCA(pem, time.Now())
	if err != nil {
		return nil, errors.New("callback recipient activation client CA is invalid")
	}
	if !callbackRecipientActivationReady(ctx, link.control) {
		return nil, errors.New("callback recipient activation database procedures did not pass readiness")
	}
	for index, config := range configs {
		pool := stdlib.OpenDB(*config)
		pool.SetMaxOpenConns(2)
		pool.SetMaxIdleConns(1)
		pool.SetConnMaxLifetime(15 * time.Minute)
		activation.dbs[index] = pool
	}
	return activation, nil
}

func parseRecipientActivationDSN(dsn, role string) (*pgx.ConnConfig, error) {
	if match := recipientActivationDSN.FindStringSubmatch(dsn); len(match) != 2 || match[1] != role {
		return nil, errors.New("invalid callback recipient activation database profile")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != role || config.Database != "poutine_v2" {
		return nil, errors.New("invalid callback recipient activation database role")
	}
	return config, nil
}

// Only the already authenticated Browser control role reads the static catalog.
// Runtime pools first connect when an authenticated, scoped request arrives.
func callbackRecipientActivationReady(ctx context.Context, control *sql.DB) bool {
	tx, err := beginCallbackStationServiceTransaction(ctx, control, callbackBrowserLinkControlRole)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	var roles, procedures, owners []string
	for _, lane := range callbackRecipientActivationLanes {
		roles, procedures, owners = append(roles, lane.role), append(procedures, lane.procedure), append(owners, lane.owner)
	}
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT current_database()='poutine_v2' AND $5::int=(
		SELECT count(*) FROM unnest($1::text[],$2::text[],$3::text[]) AS authority(role_name,own_procedure,owner_name)
		JOIN pg_catalog.pg_roles r ON r.rolname=authority.role_name
		JOIN pg_catalog.pg_proc p ON p.oid=pg_catalog.to_regprocedure(authority.own_procedure)
		WHERE p.prosecdef AND p.proowner=pg_catalog.to_regrole(authority.owner_name)
		AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp','lock_timeout=250ms','app.current_tenant=']
		AND pg_catalog.has_function_privilege(r.oid,p.oid,'EXECUTE')
		AND pg_catalog.to_regprocedure($4::text) IS NOT NULL
		AND NOT EXISTS (SELECT FROM unnest(array_append($2::text[],$4::text)) AS other(signature)
			WHERE other.signature<>authority.own_procedure
			AND pg_catalog.has_function_privilege(r.oid,pg_catalog.to_regprocedure(other.signature),'EXECUTE'))
		AND NOT (r.rolcanlogin OR r.rolinherit OR r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
		AND NOT pg_catalog.has_schema_privilege(r.oid,'v2_voice','CREATE')
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members m WHERE r.oid IN (m.member,m.roleid))
		AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) a WHERE a.grantee=0)
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
			WHERE n.nspname='v2_voice' AND c.relkind IN ('r','p','v','m','f')
			AND (pg_catalog.has_table_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
				OR pg_catalog.has_any_column_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES'))))`,
		roles, procedures, owners, callbackCustodyTransferProc, len(callbackRecipientActivationLanes)).Scan(&ready)
	return err == nil && ready
}

func (activation *callbackRecipientActivation) close() {
	for _, db := range activation.dbs {
		_ = db.Close()
	}
}

func (activation *callbackRecipientActivation) addClientCA(roots *x509.CertPool, legacyPEM []byte, dedicated ...*x509.Certificate) error {
	if callbackClientCAUsesLegacyKey(activation.clientCA, legacyPEM) {
		return errors.New("callback recipient activation client CA overlaps the legacy voice trust roots")
	}
	for _, root := range dedicated {
		if root != nil && bytes.Equal(activation.clientCA.RawSubjectPublicKeyInfo, root.RawSubjectPublicKeyInfo) {
			return errors.New("callback recipient activation client CA overlaps another dedicated voice trust root")
		}
	}
	roots.AddCert(activation.clientCA)
	return nil
}

func (activation *callbackRecipientActivation) clientLane(state *tls.ConnectionState) (int, bool) {
	dedicated, other := callbackPrivateClientChains(state, activation.clientCA)
	for index, lane := range callbackRecipientActivationLanes {
		leaf := callbackStationVerifiedLeaf(state, lane.purpose)
		if leaf == nil {
			continue
		}
		if dedicated && !other && !leaf.IsCA && len(leaf.ExtKeyUsage) == 1 &&
			leaf.ExtKeyUsage[0] == x509.ExtKeyUsageClientAuth && len(leaf.UnknownExtKeyUsage) == 0 &&
			sha256.Sum256(leaf.Raw) == activation.pins[index] {
			return index, true
		}
		return -1, true
	}
	return -1, dedicated
}

func (activation *callbackRecipientActivation) privateHandler(next http.Handler) http.Handler {
	eligibility := &callbackRecipientEligibilityService{
		checkpointDB: activation.dbs[0], eligibilityDB: activation.dbs[1], scope: activation.scope,
	}
	custody := &callbackCustodyTransferService{physicalTransfer: activation.dbs[3], scope: activation.scope}
	handlers := [...]func(http.ResponseWriter, *http.Request, [sha256.Size]byte){
		eligibility.checkpoint,
		eligibility.eligibility,
		func(w http.ResponseWriter, r *http.Request, leaf [sha256.Size]byte) {
			attestScopedCallbackCustody(w, r, leaf, activation.dbs[2], callbackPhysicalCustodyWitnessRole, activation.scope)
		},
		custody.transferPhysicalCustody,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index, belongs := activation.clientLane(r.TLS)
		if index >= 0 && r.URL.EscapedPath() == callbackRecipientActivationLanes[index].path {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			handlers[index](w, r, activation.pins[index])
			return
		}
		switch r.URL.Path {
		case voicewire.CallbackStationParkCheckpointPath, voicewire.CallbackRecipientEligibilityPath,
			voicewire.CallbackCustodyAttestationPath, voicewire.CallbackPhysicalCustodyTransferPath,
			voicewire.CallbackCustodyTransferPath:
			belongs = true
		}
		if belongs {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
