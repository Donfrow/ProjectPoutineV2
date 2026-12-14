//go:build callbackenrollmentqa

package routing

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const releasedEnrollmentExecutor = "v2_callback_enrollment_executor_local"

func TestCallbackBrowserBindingReleasePostgres(t *testing.T) {
	system := os.Getenv("V2_BROWSER_BINDING_RELEASE_QA_SYSTEM_ID")
	if system == "" {
		t.Skip("requires the independent sealed Browser binding qualification runner")
	}
	if !regexp.MustCompile(`^[1-9][0-9]{9,19}$`).MatchString(system) ||
		system == "7714077369538420775" || os.Getenv("PGHOST") != "/station-db" {
		t.Fatal("requires the exact independent PostgreSQL server and Unix socket")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 53*time.Second)
	defer cancel()
	config, err := pgx.ParseConfig("host=/station-db dbname=poutine_v2 user=v2_bootstrap sslmode=disable")
	if err != nil || config.Password == "" {
		t.Fatal("missing independent PostgreSQL bootstrap credential")
	}
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	var exact bool
	err = owner.QueryRowContext(ctx, `SELECT session_user='v2_bootstrap' AND current_database()='poutine_v2'
		AND (SELECT system_identifier::text FROM pg_control_system())=$1
		AND (SELECT count(*) FROM v2_voice.callback_sealed_browser_binding_install)=1`, system).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("release qualification lacks the exact independent sealed Browser schema:", err)
	}
	router := enrollmentScratchLogin(t, ctx, owner, config, "v2_routing", false, "")
	defer router.Close()
	executor := enrollmentScratchLogin(t, ctx, owner, config, releasedEnrollmentExecutor, true, "")
	control := enrollmentScratchLogin(t, ctx, owner, config, enrollmentBrowserControl, true, "")
	runtime := enrollmentScratchLogin(t, ctx, owner, config, enrollmentBrowserRuntime, true, "")
	defer func() {
		_ = runtime.Close()
		_ = control.Close()
		_ = executor.Close()
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := owner.ExecContext(cleanup, `ALTER ROLE v2_callback_browser_link_runtime NOLOGIN PASSWORD NULL;
			ALTER ROLE v2_callback_browser_link_control NOLOGIN PASSWORD NULL;
			ALTER ROLE v2_callback_enrollment_executor_local NOLOGIN PASSWORD NULL;
			ALTER ROLE v2_routing PASSWORD NULL;`); err != nil {
			t.Error("could not reseal independent Browser qualification actors:", err)
		}
	}()
	store := New(router).WithPromotedCallbackBrowserIntents()

	t.Run("ordinary reservation without a prearm cannot Start", func(t *testing.T) {
		f := newCallbackOfferFixture(t, ctx, owner, true, true, false)
		enableCallbackReservations(t, f)
		session := newCallbackReservationSession(t, f)
		offer := f.requireOffer(t, f.next(t, store))
		reservation, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, session.request, offer.Revision, session.fingerprint)
		if err != nil || reservation.State != "reserved" {
			t.Fatal("ordinary Reserve did not create a live attempt:", err)
		}
		var request string
		f.scan(t, "SELECT gen_random_uuid()", nil, &request)
		assertReleasedBrowserDenied(t, ctx, router, f.tenant, f.tenant, f.agent, session.fingerprint,
			CallbackBrowserRequest{AttemptID: reservation.AttemptID, InteractionID: f.callback, RequestID: request, Revision: offer.Revision + 1})
	})

	t.Run("exact routing Start and control bind without media authority", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		f.apply(t, ctx, executor, "promoted")
		tenant := f.callbackOfferFixture.tenant
		request := CallbackBrowserRequest{AttemptID: f.attempt, InteractionID: f.callback, RequestID: f.browser, Revision: f.revision}
		otherSession := newCallbackReservationSession(t, f.callbackOfferFixture)
		assertReleasedBrowserDenied(t, ctx, router, tenant, f.pod, f.agent, f.session.fingerprint, request)
		assertReleasedBrowserDenied(t, ctx, router, tenant, tenant, f.pod, f.session.fingerprint, request)
		assertReleasedBrowserDenied(t, ctx, router, tenant, tenant, f.agent, otherSession.fingerprint, request)

		f.browserStart(t, ctx, store, "stored")
		f.browserStart(t, ctx, store, "replayed")
		changed := sha256.Sum256([]byte("changed Browser offer"))
		if _, err := store.StartCallbackBrowser(ctx, tenant, f.agent, request, changed, f.session.fingerprint); !errors.Is(err, ErrConflict) {
			t.Fatal("conflicting exact request did not preserve the original offer:", err)
		}
		f.bind(t, ctx, control, true)
		f.bind(t, ctx, control, false)
		f.assertEffects(t, 1, true, true)

		assertEnrollmentSQLState(t, router.QueryRowContext(ctx, `SELECT result FROM v2_voice.callback_browser_intent(
			'start-fresh',$1,$2,$3,$4,$5,$6,$7,$8)`, tenant, f.agent, f.attempt,
			f.session.fingerprint[:], f.callback, f.revision, f.browser, f.digest[:]).Scan(new(string)), "42501")
		assertEnrollmentSQLState(t, router.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_enrollment_qa_authority`).Scan(new(int)), "42501")
		assertEnrollmentSQLState(t, router.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_browser_station_links`).Scan(new(int)), "42501")
		for _, action := range []string{"checkout", "answer", "ready"} {
			assertEnrollmentSQLState(t, runtime.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.callback_browser_station_link(
				NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,$1,NULL,NULL)`, action).Scan(new(string)), "42501")
		}
	})

	t.Run("another enabled binding cannot authorize the original attempt", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		f.apply(t, ctx, executor, "promoted")
		tenant := f.callbackOfferFixture.tenant
		f.exec(t, `UPDATE v2_voice.bindings SET enabled=false,drained=true,disabled_at=clock_timestamp()
			WHERE (tenant_id,generation)=($1,$2)`, tenant, f.binding)
		var replacement string
		f.scan(t, `INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
			VALUES ($1,$2,gen_random_uuid(),true,true,true,true,true) RETURNING generation`, []any{tenant, f.queue}, &replacement)
		t.Cleanup(func() {
			f.exec(t, `UPDATE v2_voice.bindings SET enabled=false,drained=true,disabled_at=clock_timestamp()
				WHERE (tenant_id,generation)=($1,$2)`, tenant, replacement)
		})
		f.browserStart(t, ctx, store, "")
		f.bind(t, ctx, control, false)
	})

	t.Run("revoked prearm cannot Start or bind", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		f.apply(t, ctx, executor, "promoted")
		f.revoke(t, ctx, owner)
		f.browserStart(t, ctx, store, "")
		f.bind(t, ctx, control, false)
		f.assertEffects(t, 1, false, false)
	})

	t.Run("expired original reservation cannot Start or bind", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		f.apply(t, ctx, executor, "promoted")
		waitEnrollmentCutoff(t, ctx, f.deadline)
		f.browserStart(t, ctx, store, "")
		f.bind(t, ctx, control, false)
		f.assertEffects(t, 1, true, false)
	})
}

func assertReleasedBrowserDenied(t *testing.T, ctx context.Context, db *sql.DB, databaseTenant, argumentTenant, agent string,
	session [32]byte, request CallbackBrowserRequest) {
	t.Helper()
	digest := sha256.Sum256([]byte("original Browser reservation offer"))
	allowed, err := InTenant(ctx, db, databaseTenant, func(tx *sql.Tx) (bool, error) {
		var allowed bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.pilot_callback_browser_intent(
			'start-fresh',$1,$2,$3,$4,$5,$6,$7,$8))`, argumentTenant, agent, request.AttemptID, session[:],
			request.InteractionID, request.Revision, request.RequestID, digest[:]).Scan(&allowed)
		return allowed, err
	})
	if err != nil || allowed {
		t.Fatal("the challenged routing session did not receive a clean refusal:", err)
	}
}
