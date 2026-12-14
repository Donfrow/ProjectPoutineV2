package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const (
	callbackPhysicalTerminalReportName = "callback-physical-terminal-reporter.projectpoutine-v2.internal"
	callbackPhysicalTerminalWrapName   = "callback-physical-terminal-wrap.projectpoutine-v2.internal"
	callbackPhysicalTerminalReportPath = "/internal/voice/v1/callback-recipient/physical-terminal-pair"
	callbackPhysicalTerminalWrapPath   = "/internal/voice/v1/callback-recipient/physical-wrap-up"
	callbackPhysicalTerminalReportRole = "v2_callback_physical_terminal_report_runtime_qa"
	callbackPhysicalTerminalWrapRole   = "v2_callback_physical_terminal_wrap_runtime_qa"
)

type callbackPhysicalTerminalReceipt struct {
	Outcome    string    `json:"outcome"`
	Digest     string    `json:"digest"`
	RecordedAt time.Time `json:"recordedAt"`
}

type callbackPhysicalTerminalWrap struct {
	Tenant  string `json:"tenant"`
	Attempt string `json:"attempt"`
	Runtime string `json:"runtime"`
	GrantID string `json:"grantId"`
	Digest  string `json:"digest"`
}

func newCallbackPhysicalTerminalHandler(report, wrap *sql.DB) http.Handler {
	return callbackPhysicalTerminalHandler(report, wrap, callbackPhysicalTerminalReportRole, callbackPhysicalTerminalWrapRole,
		callbackPhysicalEndScope{}, "")
}

func callbackPhysicalTerminalHandler(report, wrap *sql.DB, reportRole, wrapRole string,
	scope callbackPhysicalEndScope, nativePin string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		purpose, role, db := callbackPhysicalTerminalReportName, reportRole, report
		path := r.URL.EscapedPath()
		switch path {
		case callbackPhysicalTerminalReportPath:
		case callbackPhysicalTerminalWrapPath:
			purpose, role, db = callbackPhysicalTerminalWrapName, wrapRole, wrap
		default:
			http.NotFound(w, r)
			return
		}
		leaf := callbackStationVerifiedLeaf(r.TLS, purpose)
		if db == nil || leaf == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var state stationrelay.PhysicalTerminalCustodyV6State
		var input callbackPhysicalTerminalWrap
		var body, digest []byte
		if path == callbackPhysicalTerminalReportPath {
			body = readBoundedCallbackStationServiceRequest(w, r, callbackPhysicalTerminalReportPath, &state, 12<<10)
			if body == nil {
				return
			}
			native := state.Anchor.Bridge
			if state.Version != 6 || !native.Valid() || state.Disputed || state.Station == nil || state.Recipient == nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !scope.allows(native.Tenant, native.Runtime) || (nativePin != "" && !state.Complete(nativePin)) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		} else {
			if readCallbackStationServiceRequest(w, r, callbackPhysicalTerminalWrapPath, &input) == nil {
				return
			}
			var err error
			digest, err = hex.DecodeString(input.Digest)
			if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != input.Digest ||
				!voicewire.IsUUID(input.Tenant) || !voicewire.IsUUID(input.Attempt) ||
				!voicewire.IsUUID(input.Runtime) || !voicewire.IsUUID(input.GrantID) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !scope.allows(input.Tenant, input.Runtime) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		tx, err := beginCallbackStationServiceTransaction(ctx, db, role)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		fingerprint := sha256.Sum256(leaf.Raw)
		if path == callbackPhysicalTerminalReportPath {
			recordCallbackPhysicalTerminals(w, ctx, tx, fingerprint, state, body, nativePin)
		} else {
			projectCallbackPhysicalWrap(w, ctx, tx, fingerprint, input, digest)
		}
	})
}

func recordCallbackPhysicalTerminals(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, leaf [sha256.Size]byte,
	state stationrelay.PhysicalTerminalCustodyV6State, body []byte, nativePin string) {
	native := state.Anchor.Bridge
	var pin []byte
	err := tx.QueryRowContext(ctx, `SELECT native_public_key
		FROM v2_voice.resolve_callback_physical_terminal_signer($1,$2,$3,$4)`,
		leaf[:], native.Tenant, native.Attempt, native.Runtime).Scan(&pin)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	encodedPin := hex.EncodeToString(pin)
	if len(pin) != ed25519.PublicKeySize || (nativePin != "" && encodedPin != nativePin) || !state.Complete(encodedPin) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	expected := sha256.Sum256(body)
	var result callbackPhysicalTerminalReceipt
	var digest []byte
	var recorded sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT outcome,digest,recorded_at
		FROM v2_voice.pilot_record_callback_physical_terminal_pair($1,$2,$3)`, leaf[:], body, expected[:]).
		Scan(&result.Outcome, &digest, &recorded)
	logCallbackPhysicalTerminalDatabaseError("intake", err)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	result.Digest, result.RecordedAt = hex.EncodeToString(digest), recorded.Time.UTC()
	if !recorded.Valid || result.Digest != hex.EncodeToString(expected[:]) || !validCallbackStationServiceTime(result.RecordedAt) ||
		result.RecordedAt.Before(state.Station.Receipt.ObservedAt) ||
		result.RecordedAt.Before(state.Recipient.Receipt.ObservedAt) || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}

func projectCallbackPhysicalWrap(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, leaf [sha256.Size]byte,
	input callbackPhysicalTerminalWrap, digest []byte) {
	var result struct {
		Outcome string `json:"outcome"`
	}
	err := tx.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.pilot_project_callback_physical_wrap_up($1,$2,$3,$4,$5,$6)`,
		leaf[:], input.Tenant, input.Attempt, input.Runtime, input.GrantID, digest).Scan(&result.Outcome)
	logCallbackPhysicalTerminalDatabaseError("Wrap projection", err)
	if !callbackStationServiceOutcome(w, result.Outcome, err) {
		return
	}
	if tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, result)
}

func logCallbackPhysicalTerminalDatabaseError(phase string, err error) {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		log.Printf("physical callback terminal %s failed with SQLSTATE %s", phase, postgres.Code)
	}
}
