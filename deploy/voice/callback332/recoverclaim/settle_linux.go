package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
)

var workerRoles = []string{
	"v2_callback_browser_link_runtime",
	"v2_callback_station_service_executor",
	"v2_callback_station_witness",
	"v2_callback_park_witness",
	"v2_callback_recipient_eligibility",
	"v2_callback_physical_custody_witness",
	"v2_callback_physical_custody_transfer",
}

var workerVerifier = regexp.MustCompile(`\ASCRAM-SHA-256\$4096:[A-Za-z0-9+/]{22}==\$[A-Za-z0-9+/]{43}=:[A-Za-z0-9+/]{43}=\z`)

type recoveryInput struct {
	Plan      json.RawMessage   `json:"plan"`
	Verifiers map[string]string `json:"verifiers"`
	Native    string            `json:"native"`
	Admission string            `json:"admission,omitempty"`
	target    recoveryTarget
}

func recoverInstalled(ctx context.Context, target recoveryTarget, checkOnly bool) error {
	wire, err := io.ReadAll(io.LimitReader(os.Stdin, 8193))
	if err != nil || len(wire) == 0 || len(wire) > 8192 {
		return errors.New("invalid recovery input")
	}
	defer clear(wire)
	input := recoveryInput{target: target}
	expectedRoles := len(workerRoles)
	if target.sealedPrePark {
		expectedRoles = 0
	}
	if json.Unmarshal(wire, &input) != nil || len(input.Plan) == 0 || len(input.Plan) > 4096 ||
		len(input.Verifiers) != expectedRoles || (checkOnly && input.Native != "") ||
		(!checkOnly && input.Native != target.nativeReceipt()) ||
		(target.admitted && input.Admission != admissionChecked) || (!target.admitted && input.Admission != "") {
		return errors.New("missing exact signed recovery input")
	}
	for _, role := range workerRoles {
		if !target.sealedPrePark && !workerVerifier.MatchString(input.Verifiers[role]) {
			return errors.New("invalid worker verifier")
		}
	}
	defer clear(input.Verifiers)
	cfg, err := pgx.ParseConfig("host=/var/run/postgresql port=5432 user=v2_bootstrap dbname=poutine_v2 sslmode=disable connect_timeout=4")
	if err != nil {
		return err
	}
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	var identity bool
	if err := db.QueryRowContext(ctx, `SELECT current_database()='poutine_v2' AND SESSION_USER='v2_bootstrap'
		AND current_user='v2_bootstrap' AND inet_server_addr() IS NULL
		AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
		AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384`).Scan(&identity); err != nil || !identity {
		return errors.New("unexpected installed PostgreSQL identity")
	}
	if checkOnly {
		if err := readInitialGate(ctx, db, input); err != nil {
			return err
		}
		fmt.Println("STATION_CLAIM_RECOVERY_CHECKED")
		return nil
	}
	stamp, err := settleRecovery(ctx, db, input, nil)
	if err != nil {
		return err
	}
	if target.preparedCustody || target.sealedPrePark {
		err = verifyWorkerDisconnected(ctx, db)
	} else {
		err = closeWorkerSessions(ctx, db)
	}
	if err != nil {
		return err
	}
	fmt.Printf("STATION_CLAIM_SETTLED_AND_SEALED %s\n", stamp.UTC().Format(time.RFC3339Nano))
	return nil
}

func readInitialGate(ctx context.Context, db *sql.DB, input recoveryInput) error {
	if input.target.admitted && input.Admission != admissionChecked {
		return errors.New("missing exact native admission verification")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := protectSQLLogging(ctx, tx); err != nil {
		return err
	}
	gate, ok := strings.CutSuffix(gateForTarget(input.target), "FOR UPDATE OF a,l,v,c,i,r,pe,pc,w,agent\n")
	if !ok {
		return errors.New("the claim recovery locking clause changed")
	}
	var stamp sql.NullTime
	var replay bool
	pinsJSON, err := json.Marshal(input.target.pins)
	if err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, gate, string(input.Plan), string(pinsJSON)).Scan(&stamp, &replay); err != nil {
		return err
	}
	if input.target.recipientLeg != "" {
		if err := verifyTransferredLineage(ctx, tx, input.target); err != nil {
			return err
		}
	}
	if err := verifyWorkerRoles(ctx, tx, input.Verifiers, replay || input.target.sealedPrePark); err != nil {
		return err
	}
	if err := verifyWorkerDisconnected(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func protectSQLLogging(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SET LOCAL log_statement='none';
		SET LOCAL log_min_error_statement='panic'; SET LOCAL log_error_verbosity='terse';
		SET LOCAL log_min_duration_statement=-1; SET LOCAL log_min_duration_sample=-1;
		SET LOCAL log_transaction_sample_rate=0; SET LOCAL statement_timeout='5s'; SET LOCAL lock_timeout='250ms'; SET LOCAL TIME ZONE 'UTC'`)
	return err
}

func settleRecovery(ctx context.Context, db *sql.DB, input recoveryInput, beforeCommit func() error) (time.Time, error) {
	if input.target.admitted && input.Admission != admissionChecked {
		return time.Time{}, errors.New("missing exact native admission verification")
	}
	pins := input.target.pins
	pinsJSON, err := json.Marshal(pins)
	if err != nil {
		return time.Time{}, err
	}
	tenant, attempt := pins["tenant"], pins["attempt"]
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback()
	if err := protectSQLLogging(ctx, tx); err != nil {
		return time.Time{}, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(963634)`); err != nil {
		return time.Time{}, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true),
		pg_advisory_xact_lock(hashtextextended(($1::uuid)::text,963634))`, tenant); err != nil {
		return time.Time{}, err
	}
	var stamp sql.NullTime
	var replay bool
	if err = tx.QueryRowContext(ctx, gateForTarget(input.target), string(input.Plan), string(pinsJSON)).Scan(&stamp, &replay); err != nil {
		return time.Time{}, err
	}
	if input.target.recipientLeg != "" {
		if err := verifyTransferredLineage(ctx, tx, input.target); err != nil {
			return time.Time{}, err
		}
	}
	if err = verifyWorkerRoles(ctx, tx, input.Verifiers, replay || input.target.sealedPrePark); err != nil {
		return time.Time{}, err
	}
	if input.target.preparedCustody || input.target.sealedPrePark {
		if err = verifyWorkerDisconnected(ctx, tx); err != nil {
			return time.Time{}, err
		}
	}
	if !replay {
		stamp.Time, err = closeExactAuthority(ctx, tx, pins, input.target.sealedPrePark)
		if err != nil {
			return time.Time{}, err
		}
	}
	var token [32]byte
	if n, err := hex.Decode(token[:], []byte(pins["tokenDigest"])); err != nil || n != len(token) {
		return time.Time{}, errors.New("invalid pinned claim digest")
	}
	proof := routing.CallbackStationProof{Kind: "runtime-drained", TokenDigest: token, At: stamp.Time,
		Scope: routing.CallbackStationScope{RuntimeID: pins["runtime"], AdapterBoot: pins["boot"], SwitchCore: pins["core"], ObservationID: pins["observation"]}}
	settle := routing.SettleCallbackStationRuntimeDrainInTx
	if input.target.recipientLeg != "" && !input.target.preparedCustody {
		settle = routing.SettleExpiredUnbridgedCallbackTransferInTx
	}
	if input.target.bridgedFixture {
		settle = routing.SettleExpiredBridgedLocalFixtureInTx
	}
	if input.target.reciprocalFixture {
		settle = routing.SettleExpiredReciprocalFixtureInTx
	}
	claim, err := settle(ctx, tx, tenant, attempt, proof)
	if err != nil || claim.SettlementKind != proof.Kind || claim.StationLeg != "" || claim.SettledAt == nil ||
		claim.EvidenceAt == nil || !claim.EvidenceAt.Equal(stamp.Time) {
		return time.Time{}, errors.New("the exact runtime-drained settlement failed")
	}
	if !replay {
		if err = sealExactWorkers(ctx, tx, pins, input.target.sealedPrePark); err != nil {
			return time.Time{}, err
		}
	}
	if err = verifyWorkerRoles(ctx, tx, nil, true); err != nil {
		return time.Time{}, err
	}
	if input.target.preparedCustody {
		if _, err = tx.ExecContext(ctx, `SELECT pg_stat_clear_snapshot()`); err != nil {
			return time.Time{}, err
		}
		if err = verifyWorkerDisconnected(ctx, tx); err != nil {
			return time.Time{}, err
		}
	}
	var released bool
	if err = tx.QueryRowContext(ctx, releaseGateSQL, tenant, attempt).Scan(&released); err != nil || !released {
		return time.Time{}, errors.New("the expired callback release is inconsistent")
	}
	if input.target.recipientLeg != "" {
		if err := verifyTransferredLineage(ctx, tx, input.target); err != nil {
			return time.Time{}, err
		}
	}
	if beforeCommit != nil {
		if err = beforeCommit(); err != nil {
			return time.Time{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return time.Time{}, err
	}
	return stamp.Time, nil
}

func verifyWorkerRoles(ctx context.Context, tx *sql.Tx, verifiers map[string]string, sealed bool) error {
	for _, role := range workerRoles {
		var actual bool
		err := tx.QueryRowContext(ctx, `SELECT NOT (rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)
			AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE pg_authid.oid IN (m.roleid,m.member))
			AND CASE WHEN $2 THEN NOT rolcanlogin AND rolpassword IS NULL
			         ELSE rolcanlogin AND rolpassword=$3 END
			FROM pg_authid WHERE rolname=$1`, role, sealed, verifiers[role]).Scan(&actual)
		if err != nil || !actual {
			return errors.New("the scoped worker catalog does not match the exact signed recovery")
		}
	}
	return nil
}

func closeExactAuthority(ctx context.Context, tx *sql.Tx, pins map[string]string, alreadySealed bool) (time.Time, error) {
	var stamp time.Time
	row := tx.QueryRowContext(ctx, `UPDATE v2_voice.callback_station_runtimes
		SET retired_at=statement_timestamp(),drained_at=statement_timestamp()
		WHERE (tenant_id,runtime_id)=($1,$2) AND retired_at IS NULL AND drained_at IS NULL RETURNING drained_at`, pins["tenant"], pins["runtime"])
	if err := row.Scan(&stamp); err != nil {
		return time.Time{}, err
	}
	if alreadySealed {
		return stamp, nil
	}
	if err := updateExact(ctx, tx, `UPDATE v2_voice.callback_enrollment_qa_authority
		SET enabled=false WHERE (tenant_id,station_generation)=($1,$2) AND enabled`, pins["tenant"], pins["generation"]); err != nil {
		return time.Time{}, err
	}
	return stamp, nil
}

func sealExactWorkers(ctx context.Context, tx *sql.Tx, pins map[string]string, alreadySealed bool) error {
	tenant, attempt, runtime := pins["tenant"], pins["attempt"], pins["runtime"]
	for _, table := range []string{"callback_station_service_intents", "callback_recipient_eligibility_preparations", "callback_custody_preparations"} {
		if err := updateExact(ctx, tx, "UPDATE v2_voice."+table+" SET enabled=false WHERE (tenant_id,attempt_id,runtime_id)=($1,$2,$3) AND enabled",
			tenant, attempt, runtime); err != nil {
			return err
		}
	}
	if err := updateExact(ctx, tx, `UPDATE v2_voice.callback_station_service_grants SET enabled=false
		WHERE (tenant_id,attempt_id,runtime_id)=($1,$2,$3) AND purpose='witness' AND enabled AND clock_timestamp()>=not_after`,
		tenant, attempt, runtime); err != nil {
		return err
	}
	if alreadySealed {
		return nil
	}
	for _, role := range workerRoles {
		if _, err := tx.ExecContext(ctx, "ALTER ROLE "+role+" NOLOGIN PASSWORD NULL"); err != nil {
			return err
		}
	}
	return nil
}

func updateExact(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		return errors.New("the exact recovery mutation did not touch one row")
	}
	return nil
}

func closeWorkerSessions(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `SELECT pg_terminate_backend(pid,1000) FROM pg_stat_activity
		WHERE datname='poutine_v2' AND usename=ANY($1::text[])`, workerRoles); err != nil {
		return err
	}
	return verifyWorkerDisconnected(ctx, db)
}

func verifyWorkerDisconnected(ctx context.Context, reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	var disconnected bool
	if err := reader.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename=ANY($1::text[]))`,
		workerRoles).Scan(&disconnected); err != nil || !disconnected {
		return errors.New("the exact expired workers are not disconnected")
	}
	return nil
}
