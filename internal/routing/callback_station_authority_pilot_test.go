package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const callbackStationPilotLogin = "v2_callback_station_runtime_qa"

const callbackStationPilotClaimSQL = `SELECT issued_at,deadline FROM v2_voice.pilot_claim_callback_station(
	$1::uuid,$2::uuid,$3::uuid,$4::bytea,$5::uuid,$6::uuid,$7::uuid,$8::uuid,$9::bytea)`

type callbackStationPilotClaim struct {
	issuedAt time.Time
	deadline time.Time
}

type callbackStationPilotQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func TestCallbackStationAuthorityPilotPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_STATION_AUTHORITY_PILOT") != "1" {
		t.Skip("requires the disposable station runtime authority pilot")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil {
		t.Fatal("could not parse the disposable pilot DSN")
	}
	pilotPassword := os.Getenv("V2_CALLBACK_STATION_AUTHORITY_PASSWORD")
	if config.User != "station_qa" || pilotPassword == "" || pilotPassword == config.Password {
		t.Fatal("pilot requires the disposable administrator and a distinct runtime database password")
	}
	delete(config.RuntimeParams, "role")
	adminProbe := config.Copy()
	adminProbe.Password = pilotPassword
	probe, err := pgx.ConnectConfig(ctx, adminProbe)
	if err == nil {
		_ = probe.Close(ctx)
		t.Fatal("runtime database password authenticated as the disposable administrator")
	}
	var denied *pgconn.PgError
	if !errors.As(err, &denied) || denied.Code != "28P01" {
		t.Fatal("administrator login did not return the expected invalid-password denial")
	}
	config.User = callbackStationPilotLogin
	config.Password = pilotPassword
	runtime := openCallbackStationPilotLogin(t, ctx, config)

	t.Run("exact authenticated login, original scope and one claim", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		registerCallbackStationPilot(t, f)
		assertCallbackPilotDMLDenied(t, ctx, runtime)
		assertCallbackStationPilotLegacyDenied(t, ctx, owner, router, f)

		wrongScopes := []CallbackStationScope{f.scope, f.scope, f.scope, f.scope}
		wrongScopes[0].RuntimeID = f.sibling.request
		wrongScopes[1].AdapterBoot = f.sibling.request
		wrongScopes[2].SwitchCore = f.sibling.request
		wrongScopes[3].ObservationID = f.sibling.request
		for _, candidate := range wrongScopes {
			assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, candidate, f.digest[:])
		}
		assertCallbackPilotDenied(t, runtime, f, f.sibling.request, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.sibling.request, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.sibling.request, f.owner.fingerprint, f.scope, f.digest[:])
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.sibling.fingerprint, f.scope, f.digest[:])
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:31])
		zero := [32]byte{}
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, zero[:])
		assertCallbackPilotCount(t, f, 0)

		receipt, err := invokeCallbackStationPilot(runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		assertCallbackPilotReceipt(t, f, receipt, err)
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		changed := sha256.Sum256([]byte("different synthetic station token"))
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, changed[:])
		assertCallbackPilotCount(t, f, 1)
		f.assertCapacityHeld(t)
	})

	t.Run("caller GUC and temp or schema shadow cannot alter authority", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		registerCallbackStationPilot(t, f)
		f.exec(t, `CREATE SCHEMA v2_callback_station_pilot_shadow`)
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, err := owner.ExecContext(cleanup, `DROP SCHEMA v2_callback_station_pilot_shadow CASCADE`); err != nil {
				t.Errorf("remove disposable pilot shadow schema: %v", err)
			}
		})
		f.exec(t, `GRANT USAGE ON SCHEMA v2_callback_station_pilot_shadow TO v2_callback_station_runtime_qa`)
		f.exec(t, `CREATE FUNCTION v2_callback_station_pilot_shadow.clock_timestamp() RETURNS timestamptz
			LANGUAGE SQL AS $$ SELECT TIMESTAMPTZ '2000-01-01 00:00:00+00' $$`)
		tx, err := runtime.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		temp, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = temp.Exec(ctx, `CREATE TEMP TABLE callback_station_runtimes (trap boolean) ON COMMIT DROP`)
		if err == nil {
			if err := temp.Commit(ctx); err != nil {
				t.Fatal(err)
			}
		} else {
			if rollbackErr := temp.Rollback(ctx); rollbackErr != nil {
				t.Fatal(rollbackErr)
			}
			assertCallbackPilotPrivilegeFailure(t, "temporary shadow table", err)
		}
		if _, err := tx.Exec(ctx, `SET LOCAL search_path TO v2_callback_station_pilot_shadow,pg_temp,pg_catalog`); err != nil {
			t.Fatal(err)
		}
		const wrongGUC = "untrusted-non-uuid"
		if _, err := tx.Exec(ctx, `SELECT pg_catalog.set_config('app.current_tenant',$1,true)`, wrongGUC); err != nil {
			t.Fatal(err)
		}
		var shadow time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&shadow); err != nil || shadow.Year() != 2000 {
			t.Fatalf("caller search path did not exercise the shadow function: %v, %v", shadow, err)
		}
		assertCallbackPilotDenied(t, tx, f, f.sibling.request, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		receipt, err := invokeCallbackStationPilot(tx, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		if err != nil {
			t.Fatalf("exact authorized function did not survive hostile caller state: %v", err)
		}
		var restored string
		if err := tx.QueryRow(ctx, `SELECT pg_catalog.current_setting('app.current_tenant',true)`).Scan(&restored); err != nil || restored != wrongGUC {
			t.Fatalf("function left caller tenant state changed: %q, %v", restored, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		assertCallbackPilotReceipt(t, f, receipt, nil)
		assertCallbackPilotCount(t, f, 1)
	})

	for _, scenario := range []string{"cancelled", "logged out", "expired", "revoked registry", "retired runtime"} {
		t.Run(scenario+" cannot issue", func(t *testing.T) {
			ttl := time.Duration(0)
			if scenario == "expired" {
				ttl = 500 * time.Millisecond
			}
			f := newCallbackStationFixture(t, ctx, owner, router, ttl)
			registerCallbackStationPilot(t, f)
			switch scenario {
			case "cancelled":
				cancelled, err := router.CancelCallback(ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint)
				if err != nil || cancelled.State != "cancelled" {
					t.Fatalf("fixture did not cancel original reservation: %+v, %v", cancelled, err)
				}
			case "logged out":
				f.exec(t, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
			case "expired":
				waitCallbackPilotDeadline(t, f)
			case "revoked registry":
				f.exec(t, `UPDATE v2_voice.callback_station_pilot_registry SET enabled=false
					WHERE tenant_id=$1 AND runtime_id=$2`, f.tenant, f.scope.RuntimeID)
			case "retired runtime":
				f.exec(t, `UPDATE v2_voice.callback_station_runtimes SET retired_at=clock_timestamp()
					WHERE tenant_id=$1 AND runtime_id=$2`, f.tenant, f.scope.RuntimeID)
			}
			assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
			assertCallbackPilotCount(t, f, 0)
		})
	}

	t.Run("concurrent exact claims authorize one durable row", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		registerCallbackStationPilot(t, f)
		other := openCallbackStationPilotLogin(t, ctx, config)
		type attempt struct {
			receipt callbackStationPilotClaim
			err     error
		}
		start := make(chan struct{})
		results := make(chan attempt, 2)
		for _, client := range []*pgx.Conn{runtime, other} {
			go func(client *pgx.Conn) {
				<-start
				receipt, err := invokeCallbackStationPilot(client, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
				results <- attempt{receipt: receipt, err: err}
			}(client)
		}
		close(start)
		var allowed int
		for range 2 {
			select {
			case result := <-results:
				if !errors.Is(result.err, pgx.ErrNoRows) {
					assertCallbackPilotReceipt(t, f, result.receipt, result.err)
					allowed++
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if allowed != 1 {
			t.Fatalf("concurrent Pilot claim granted %d callers, want one", allowed)
		}
		assertCallbackPilotCount(t, f, 1)
		f.assertCapacityHeld(t)
	})

	t.Run("concurrent registry revocation leaves no claim", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		registerCallbackStationPilot(t, f)
		revocation, err := owner.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer revocation.Rollback()
		if _, err := revocation.ExecContext(ctx, `UPDATE v2_voice.callback_station_pilot_registry SET enabled=false
			WHERE tenant_id=$1 AND runtime_id=$2`, f.tenant, f.scope.RuntimeID); err != nil {
			t.Fatal(err)
		}
		// The old registry row remains visible to a preliminary read but the
		// authorization must wait for its lock and fail closed on timeout.
		claimCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		blocked := f
		blocked.ctx = claimCtx
		assertCallbackPilotDenied(t, runtime, blocked, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		if err := revocation.Commit(); err != nil {
			t.Fatal(err)
		}
		assertCallbackPilotDenied(t, runtime, f, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest[:])
		assertCallbackPilotCount(t, f, 0)
	})
}

func openCallbackStationPilotLogin(t *testing.T, ctx context.Context, config *pgx.ConnConfig) *pgx.Conn {
	t.Helper()
	conn, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal("could not open the actual pilot runtime database login")
	}
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	})
	var login, effective, database string
	var elevated bool
	if err := conn.QueryRow(ctx, `SELECT session_user,current_user,current_database(),
		(SELECT rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls FROM pg_catalog.pg_roles WHERE rolname=session_user)`).
		Scan(&login, &effective, &database, &elevated); err != nil || login != callbackStationPilotLogin ||
		effective != login || database != config.Database || elevated {
		t.Fatalf("disposable runtime did not authenticate as the exact least-privileged login: %v", err)
	}
	return conn
}

func registerCallbackStationPilot(t *testing.T, f callbackStationFixture) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_station_pilot_registry (role_oid,tenant_id,runtime_id,enabled)
		SELECT oid,$1,$2,true FROM pg_catalog.pg_roles WHERE rolname=$3`, f.tenant, f.scope.RuntimeID, callbackStationPilotLogin)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := f.db.ExecContext(cleanup, `DELETE FROM v2_voice.callback_station_pilot_registry
			WHERE tenant_id=$1 AND runtime_id=$2`, f.tenant, f.scope.RuntimeID); err != nil {
			t.Errorf("remove disposable pilot registry binding: %v", err)
		}
	})
}

func invokeCallbackStationPilot(db callbackStationPilotQuery, f callbackStationFixture, tenant, agent, attempt string,
	session [32]byte, scope CallbackStationScope, digest []byte) (callbackStationPilotClaim, error) {
	var receipt callbackStationPilotClaim
	err := db.QueryRow(f.ctx, callbackStationPilotClaimSQL, tenant, agent, attempt, session[:], scope.RuntimeID,
		scope.AdapterBoot, scope.SwitchCore, scope.ObservationID, digest).Scan(&receipt.issuedAt, &receipt.deadline)
	return receipt, err
}

func assertCallbackPilotDenied(t *testing.T, db callbackStationPilotQuery, f callbackStationFixture, tenant, agent, attempt string,
	session [32]byte, scope CallbackStationScope, digest []byte) {
	t.Helper()
	receipt, err := invokeCallbackStationPilot(db, f, tenant, agent, attempt, session, scope, digest)
	if !errors.Is(err, pgx.ErrNoRows) || !receipt.issuedAt.IsZero() || !receipt.deadline.IsZero() {
		t.Fatalf("pilot denial revealed a row or database error: issued=%t deadline=%t err=%v",
			!receipt.issuedAt.IsZero(), !receipt.deadline.IsZero(), err)
	}
}

func assertCallbackPilotReceipt(t *testing.T, f callbackStationFixture, receipt callbackStationPilotClaim, err error) {
	t.Helper()
	if err != nil || receipt.issuedAt.IsZero() || !receipt.issuedAt.Before(receipt.deadline) || !receipt.deadline.Equal(f.reservation.Deadline) {
		t.Fatalf("pilot did not issue under the original deadline: issued=%v deadline=%v want=%v, err=%v",
			receipt.issuedAt, receipt.deadline, f.reservation.Deadline, err)
	}
	var scope CallbackStationScope
	var digest []byte
	var issued, deadline time.Time
	var stop, settlement sql.NullString
	f.scan(t, `SELECT runtime_id,adapter_boot,switch_core,observation_id,token_digest,issued_at,deadline,stop_reason,settlement_kind
		FROM v2_voice.callback_station_claims WHERE tenant_id=$1 AND attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID}, &scope.RuntimeID, &scope.AdapterBoot, &scope.SwitchCore, &scope.ObservationID,
		&digest, &issued, &deadline, &stop, &settlement)
	if scope != f.scope || !bytes.Equal(digest, f.digest[:]) || !issued.Equal(receipt.issuedAt) ||
		!deadline.Equal(receipt.deadline) || stop.Valid || settlement.Valid {
		t.Fatal("pilot receipt did not match the exact durable station claim")
	}
}

func assertCallbackPilotCount(t *testing.T, f callbackStationFixture, want int) {
	t.Helper()
	var count int
	f.scan(t, `SELECT count(*) FROM v2_voice.callback_station_claims WHERE tenant_id=$1 AND attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID}, &count)
	if count != want {
		t.Fatalf("pilot created %d durable claims, want %d", count, want)
	}
}

func assertCallbackPilotDMLDenied(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	for _, query := range []string{
		`SELECT runtime_id FROM v2_voice.callback_station_runtimes LIMIT 0`,
		`SELECT token_digest FROM v2_voice.callback_station_claims LIMIT 0`,
		`SELECT * FROM v2_voice.callback_station_pilot_registry LIMIT 0`,
		`SELECT * FROM v2_voice.callback_joined_attempts LIMIT 0`,
		`SELECT token_hash FROM v2_identity.sessions LIMIT 0`,
		`UPDATE v2_voice.callback_station_pilot_registry SET enabled=true WHERE false`,
		`UPDATE v2_voice.callback_station_claims SET settled_at=clock_timestamp() WHERE false`,
		`INSERT INTO v2_voice.callback_station_claims (tenant_id,attempt_id) SELECT NULL,NULL WHERE false`,
		`SET ROLE v2_routing`,
		`SET ROLE v2_callback_station_executor`,
		`SET ROLE v2_schema_owner`,
		`SET SESSION AUTHORIZATION v2_schema_owner`,
	} {
		_, err := conn.Exec(ctx, query)
		assertCallbackPilotPrivilegeFailure(t, query, err)
	}
}

func assertCallbackStationPilotLegacyDenied(t *testing.T, ctx context.Context, owner *sql.DB, router *Store, f callbackStationFixture) {
	t.Helper()
	_, err := router.db.ExecContext(ctx, callbackStationPilotClaimSQL, f.tenant, f.agent, f.reservation.AttemptID,
		f.owner.fingerprint[:], f.scope.RuntimeID, f.scope.AdapterBoot, f.scope.SwitchCore, f.scope.ObservationID, f.digest[:])
	assertCallbackPilotPrivilegeFailure(t, "ordinary routing role pilot execute", err)
	f.assertClaimDenied(t, router, f.owner.fingerprint, f.scope, f.digest)

	// The maintenance connection can SET ROLE. It cannot acquire the pilot's
	// authenticated session identity merely by doing so.
	tx, err := owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE "+callbackStationPilotLogin); err != nil {
		t.Fatal(err)
	}
	var issued, deadline time.Time
	err = tx.QueryRowContext(ctx, callbackStationPilotClaimSQL, f.tenant, f.agent, f.reservation.AttemptID,
		f.owner.fingerprint[:], f.scope.RuntimeID, f.scope.AdapterBoot, f.scope.SwitchCore, f.scope.ObservationID, f.digest[:]).
		Scan(&issued, &deadline)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("assumed role could impersonate the actual runtime login: %v", err)
	}
}

func assertCallbackPilotPrivilegeFailure(t *testing.T, action string, err error) {
	t.Helper()
	var postgres *pgconn.PgError
	if !errors.As(err, &postgres) || postgres.Code != "42501" {
		t.Fatalf("pilot database did not refuse %s: %v", action, err)
	}
}

func waitCallbackPilotDeadline(t *testing.T, f callbackStationFixture) {
	t.Helper()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		var elapsed bool
		f.scan(t, `SELECT clock_timestamp()>=$1`, []any{f.reservation.Deadline}, &elapsed)
		if elapsed {
			return
		}
		select {
		case <-ticker.C:
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		}
	}
}
