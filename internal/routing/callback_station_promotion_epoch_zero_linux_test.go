//go:build callbackenrollmentqa

package routing

import (
	"context"
	"database/sql"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const stationOperatorMarker = `INSERT INTO v2_voice.callback_local_station_operator_plans
	(tenant_id,station_generation,plan_digest) VALUES ($1,$2,sha256('synthetic operator marker'::bytea))`

func TestCallbackStationPromotionEpochZeroPostgres(t *testing.T) {
	system := os.Getenv("V2_EPOCH_ZERO_QA_SYSTEM")
	if system == "" {
		t.Skip("requires the independent installed-catalog epoch-zero runner")
	}
	if !regexp.MustCompile(`^[1-9][0-9]{9,19}$`).MatchString(system) || os.Getenv("PGHOST") != "/station-db" {
		t.Fatal("qualification requires its own PostgreSQL system and Unix socket")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	config, err := pgx.ParseConfig("host=/station-db dbname=poutine_v2 user=v2_bootstrap sslmode=disable")
	if err != nil || config.Password == "" {
		t.Fatal("missing disposable bootstrap credential")
	}
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	var exact bool
	if err := owner.QueryRowContext(ctx, `SELECT system_identifier::text=$1 AND session_user='v2_bootstrap'
		AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions)
		FROM pg_control_system()`, system).Scan(&exact); err != nil || !exact {
		t.Fatal("qualification did not open an empty independent ledger:", err)
	}
	router := enrollmentScratchLogin(t, ctx, owner, config, "v2_routing", false, "")
	defer router.Close()
	executor := enrollmentScratchLogin(t, ctx, owner, config, "v2_callback_enrollment_executor_local", true, "")
	defer executor.Close()
	store := New(router).WithPromotedCallbackBrowserIntents()

	var unsignedTenant, unsignedGeneration string
	t.Run("unsigned epoch zero", func(t *testing.T) {
		unsigned := newPromotionFixtureAtEpoch(t, ctx, owner, store, executor, 0)
		unsignedTenant, unsignedGeneration = unsigned.callbackOfferFixture.tenant, unsigned.generation
		unsigned.apply(t, ctx, executor, "")
		unsigned.assertEffects(t, 0, false, false)
		unsigned.browserStart(t, ctx, store, "")
	})

	t.Run("signed epoch zero and original Browser Start", func(t *testing.T) {
		signed := newPromotionFixtureAtEpoch(t, ctx, owner, store, executor, 0)
		assertEnrollmentSQLState(t, executor.QueryRowContext(ctx,
			`SELECT count(tenant_id) FROM v2_voice.callback_local_station_operator_plans`).Scan(new(int)), "42501")
		assertEnrollmentSQLState(t, router.QueryRowContext(ctx,
			`SELECT count(tenant_id) FROM v2_voice.callback_local_station_operator_plans`).Scan(new(int)), "42501")
		_, err := executor.ExecContext(ctx, stationOperatorMarker, signed.callbackOfferFixture.tenant, signed.generation)
		assertEnrollmentSQLState(t, err, "42501")
		signed.exec(t, stationOperatorMarker, signed.callbackOfferFixture.tenant, signed.generation)
		wrong := signed
		wrong.generation = unsignedGeneration
		wrong.apply(t, ctx, executor, "")
		wrong.assertEffects(t, 0, false, false)
		assertMarkerTenantScope(t, ctx, owner, signed.callbackOfferFixture.tenant, unsignedTenant)
		signed.apply(t, ctx, executor, "promoted")
		signed.apply(t, ctx, executor, "replayed")
		signed.assertEffects(t, 1, true, false)
		signed.browserStart(t, ctx, store, "stored")
		signed.browserStart(t, ctx, store, "replayed")
		signed.scan(t, `SELECT epoch=0 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
			AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims)
			AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_station_links WHERE bound_epoch IS NOT NULL
				OR checkout_at IS NOT NULL OR ready_at IS NOT NULL)
			FROM v2_voice.callback_browser_link_epochs WHERE tenant_id=$1`, []any{signed.callbackOfferFixture.tenant}, &exact)
		if !exact {
			t.Fatal("promotion or ordinary Start extended the epoch or issued native, binding, or media authority")
		}
	})

	t.Run("ordinary positive epoch unchanged", func(t *testing.T) {
		ordinary := newPromotionFixtureAtEpoch(t, ctx, owner, store, executor, 1)
		ordinary.apply(t, ctx, executor, "promoted")
		ordinary.assertEffects(t, 1, true, false)
	})
}

func assertMarkerTenantScope(t *testing.T, ctx context.Context, owner *sql.DB, signed, unsigned string) {
	t.Helper()
	tx, err := owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SET LOCAL ROLE v2_callback_enrollment_definer`); err != nil {
		t.Fatal(err)
	}
	for scope, want := range map[string]int{"": 0, unsigned: 0, signed: 1} {
		if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, scope); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(tenant_id) FROM v2_voice.callback_local_station_operator_plans`).Scan(&count); err != nil || count != want {
			t.Fatalf("unexpected scoped marker count %d, wanted %d: %v", count, want, err)
		}
	}
	assertEnrollmentSQLState(t, tx.QueryRowContext(ctx,
		`SELECT count(plan_digest) FROM v2_voice.callback_local_station_operator_plans`).Scan(new(int)), "42501")
}
