package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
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
	callbackNoAnswerProfileEnv = "V2_CALLBACK_NO_ANSWER_RECEIPT_PROFILE"
	callbackNoAnswerCAEnv      = "V2_CALLBACK_NO_ANSWER_RECEIPT_CLIENT_CA"
	callbackNoAnswerProc       = "v2_voice.installed_record_callback_no_answer(bytea,uuid,uuid,uuid,text,bytea)"
	callbackNoAnswerApplyEnv   = "V2_CALLBACK_NO_ANSWER_APPLY_ENABLED"
	callbackNoAnswerApplyProc  = "v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea)"
	callbackNoAnswerApplyLane  = 2
)

var callbackNoAnswerLanes = [...]struct {
	actor, kind, role, purpose, path string
}{
	{"STATION", "station", "v2_callback_no_answer_station_report", voicewire.CallbackNoAnswerStationName, voicewire.CallbackNoAnswerStationPath},
	{"RECIPIENT", "recipient", "v2_callback_no_answer_recipient_report", voicewire.CallbackNoAnswerRecipientName, voicewire.CallbackNoAnswerRecipientPath},
	{"APPLY", "apply", "v2_callback_no_answer_apply", voicewire.CallbackNoAnswerApplyName, voicewire.CallbackNoAnswerApplyPath},
}

var callbackNoAnswerDSN = regexp.MustCompile(`^postgres://(v2_callback_no_answer_(?:(?:station|recipient)_report|apply)):[a-f0-9]{64}@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$`)

type callbackNoAnswerReceiptTransport struct {
	clientCA *x509.Certificate
	scope    callbackPhysicalEndScope
	leaves   [len(callbackNoAnswerLanes)][sha256.Size]byte
	dbs      [len(callbackNoAnswerLanes)]*sql.DB
	apply    bool
}

func (transport *callbackNoAnswerReceiptTransport) close() {
	for _, db := range transport.dbs {
		if db != nil {
			_ = db.Close()
		}
	}
}

func callbackNoAnswerEnv(actor, suffix string) string {
	return "V2_CALLBACK_NO_ANSWER_RECEIPT_" + actor + "_" + suffix
}

func callbackNoAnswerReceiptConfigured() bool {
	if os.Getenv(callbackNoAnswerProfileEnv) != "" || os.Getenv(callbackNoAnswerCAEnv) != "" || os.Getenv(callbackNoAnswerApplyEnv) != "" {
		return true
	}
	for _, lane := range callbackNoAnswerLanes {
		if os.Getenv(callbackNoAnswerEnv(lane.actor, "DB")) != "" || os.Getenv(callbackNoAnswerEnv(lane.actor, "LEAF_SHA256")) != "" {
			return true
		}
	}
	return false
}

func (app *application) configureCallbackNoAnswerReceipts(ctx context.Context) error {
	if !callbackNoAnswerReceiptConfigured() {
		return nil
	}
	caPath := os.Getenv(callbackNoAnswerCAEnv)
	if app.system || app.voice == nil || app.routingDB == nil || app.callbackPhysicalOwner == nil ||
		!validCallbackPhysicalEndScope(*app.callbackPhysicalOwner) || os.Getenv(callbackNoAnswerProfileEnv) != "installed-local" || !filepath.IsAbs(caPath) {
		return errors.New("callback no-answer receipts require the complete installed physical voice profile")
	}
	data, err := os.ReadFile(caPath)
	if err != nil {
		return errors.New("callback no-answer client CA is unavailable")
	}
	clientCA, err := parseCallbackPhysicalEndClientCA(data, time.Now())
	if err != nil {
		return errors.New("callback no-answer client CA is invalid")
	}
	transport := &callbackNoAnswerReceiptTransport{clientCA: clientCA, scope: *app.callbackPhysicalOwner}
	switch os.Getenv(callbackNoAnswerApplyEnv) {
	case "", "false":
	case "true":
		transport.apply = true
	default:
		return errors.New("invalid callback no-answer application configuration")
	}
	var configurations [len(callbackNoAnswerLanes)]*pgx.ConnConfig
	var seenPins = make(map[[sha256.Size]byte]bool, len(callbackNoAnswerLanes))
	var seenPasswords = make(map[string]bool, len(callbackNoAnswerLanes))
	for index, lane := range callbackNoAnswerLanes {
		dsn, leaf := os.Getenv(callbackNoAnswerEnv(lane.actor, "DB")), os.Getenv(callbackNoAnswerEnv(lane.actor, "LEAF_SHA256"))
		if index == callbackNoAnswerApplyLane && !transport.apply {
			if dsn != "" || leaf != "" {
				return errors.New("disabled callback no-answer applier received credentials")
			}
			continue
		}
		pin, valid := callbackTerminalPin(leaf)
		if !valid || seenPins[pin] {
			return errors.New("callback no-answer witnesses require distinct exact leaf pins")
		}
		seenPins[pin] = true
		transport.leaves[index] = pin
		if matches := callbackNoAnswerDSN.FindStringSubmatch(dsn); len(matches) != 2 || matches[1] != lane.role {
			return errors.New("callback no-answer database does not match the exact witness role")
		}
		config, err := pgx.ParseConfig(dsn)
		if err != nil || seenPasswords[config.Password] {
			return errors.New("callback no-answer witnesses require distinct database credentials")
		}
		configurations[index] = config
		seenPasswords[config.Password] = true
	}
	if err := requireCallbackNoAnswerReceiptCatalog(ctx, app.routingDB, transport.apply); err != nil {
		return err
	}
	for index, config := range configurations {
		if config == nil {
			continue
		}
		db := stdlib.OpenDB(*config)
		db.SetMaxOpenConns(2)
		db.SetMaxIdleConns(1)
		db.SetConnMaxLifetime(15 * time.Minute)
		transport.dbs[index] = db
	}
	// The protected actors can remain sealed during readiness probes. Their
	// pools live and close with the transport, independently of required DBs.
	app.callbackNoAnswerReceipts = transport
	return nil
}

func requireCallbackNoAnswerReceiptCatalog(ctx context.Context, catalog *sql.DB, apply bool) error {
	tx, err := beginCallbackStationServiceTransaction(ctx, catalog, "v2_routing")
	if err != nil {
		return errors.New("callback no-answer catalog connection is unavailable")
	}
	defer tx.Rollback()
	var ready bool
	stationRole, recipientRole := callbackNoAnswerLanes[0].role, callbackNoAnswerLanes[1].role
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM pg_catalog.pg_proc p
		WHERE p.oid=pg_catalog.to_regprocedure($1) AND p.prosecdef
		AND p.proowner=pg_catalog.to_regrole('v2_callback_no_answer_receipt_definer')
		AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp', 'lock_timeout=250ms', 'app.current_tenant=']
		AND cardinality(p.proconfig)=3
		AND pg_catalog.has_function_privilege(pg_catalog.to_regrole($2)::oid,p.oid,'EXECUTE')
		AND pg_catalog.has_function_privilege(pg_catalog.to_regrole($3)::oid,p.oid,'EXECUTE')
		AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) acl WHERE acl.grantee<>p.proowner
			AND (acl.grantee NOT IN (pg_catalog.to_regrole($2),pg_catalog.to_regrole($3)) OR acl.is_grantable)))`,
		callbackNoAnswerProc, stationRole, recipientRole).Scan(&ready)
	if err != nil || !ready {
		return errors.New("callback no-answer receipt SQL release is unavailable")
	}
	if apply {
		if err := requireCallbackNoAnswerApplyCatalog(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

func (transport *callbackNoAnswerReceiptTransport) clientLane(state *tls.ConnectionState) (int, bool) {
	dedicated, other := callbackPrivateClientChains(state, transport.clientCA)
	for index, lane := range callbackNoAnswerLanes {
		leaf := callbackStationVerifiedLeaf(state, lane.purpose)
		if leaf == nil {
			continue
		}
		if (index != callbackNoAnswerApplyLane || transport.apply) && dedicated && !other && stationActivationPinnedLeaf(state, lane.purpose, transport.leaves[index]) {
			return index, true
		}
		return -1, true
	}
	return -1, dedicated
}

func (transport *callbackNoAnswerReceiptTransport) privateHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		index, belongs := transport.clientLane(r.TLS)
		if index >= 0 && callbackNoAnswerLanes[index].path == path {
			w.Header().Set("Cache-Control", "no-store")
			if index == callbackNoAnswerApplyLane {
				transport.applyReceipts(w, r)
			} else {
				transport.report(w, r, index)
			}
			return
		}
		if belongs || path == voicewire.CallbackNoAnswerStationPath || path == voicewire.CallbackNoAnswerRecipientPath || path == voicewire.CallbackNoAnswerApplyPath {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (transport *callbackNoAnswerReceiptTransport) report(w http.ResponseWriter, r *http.Request, index int) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	lane := callbackNoAnswerLanes[index]
	body := readCallbackStationServiceBody(w, r, lane.path, 2048)
	if body == nil {
		return
	}
	// The wire structs flatten their shared scope. Exact re-encoding rejects
	// additional, duplicate and aliased fields in the bounded original bytes.
	var scope voicewire.CallbackNoAnswerScope
	var valid bool
	if lane.kind == "station" {
		var input voicewire.CallbackNoAnswerStation
		valid = json.Unmarshal(body, &input) == nil && input.Valid() && isCanonicalCallbackStationBody(body, &input)
		scope = input.CallbackNoAnswerScope
	} else {
		var input voicewire.CallbackNoAnswerRecipient
		valid = json.Unmarshal(body, &input) == nil && input.Valid() && isCanonicalCallbackStationBody(body, &input)
		scope = input.CallbackNoAnswerScope
	}
	if !valid {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if scope.Tenant != transport.scope.tenant || scope.Runtime != transport.scope.runtime {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, transport.dbs[index], lane.role)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var receipt voicewire.CallbackNoAnswerReceipt
	var digest []byte
	var recorded sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,digest,recorded_at FROM v2_voice.installed_record_callback_no_answer($1,$2,$3,$4,$5,$6)`,
		transport.leaves[index][:], scope.Tenant, scope.Attempt, scope.Runtime, lane.kind, body).Scan(&receipt.Outcome, &digest, &recorded)
	if err == nil && receipt.Outcome == "conflict" && (digest != nil || recorded.Valid) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !callbackStationServiceOutcome(w, receipt.Outcome, err) {
		return
	}
	receipt.Digest, receipt.RecordedAt = hex.EncodeToString(digest), recorded.Time.UTC()
	if !recorded.Valid || !receipt.Matches(body) || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, receipt)
}
