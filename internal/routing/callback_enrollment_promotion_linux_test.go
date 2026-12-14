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

const (
	enrollmentPromotionLookup = `SELECT attempt_id FROM v2_voice.pilot_lookup_callback_station_enrollment($1,$2,$3,$4,$5,$6)`
	enrollmentPromotionApply  = `SELECT outcome FROM v2_voice.pilot_promote_callback_station_enrollment($1,$2,$3,$4,$5,$6,$7,$8)`
	enrollmentPromotionBind   = `SELECT runtime_id,deadline FROM v2_voice.bind_callback_browser_station_link($1,$2,$3,$4,$5,$6,$7,1)`
	enrollmentBrowserControl  = "v2_callback_browser_link_control"
	enrollmentBrowserRuntime  = "v2_callback_browser_link_runtime"
)

type promotionCaller interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type enrollmentPromotionFixture struct {
	callbackOfferFixture
	enrollmentScratchRequest
	session                           callbackReservationSession
	runtime, native, adapter, browser string
	revision                          int64
	digest                            [32]byte
}

func TestCallbackEnrollmentPromotionPostgres(t *testing.T) {
	database := os.Getenv("V2_ENROLLMENT_QA_DATABASE")
	if database == "" {
		t.Skip("requires the independent promotion qualification runner")
	}
	if !regexp.MustCompile(`^ppv2_enrollment_qa_[a-f0-9]{12}$`).MatchString(database) || os.Getenv("PGHOST") != "/station-db" {
		t.Fatal("promotion qualification needs its own disposable database and Unix socket")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 43*time.Second)
	defer cancel()
	config, err := pgx.ParseConfig("host=/station-db dbname=" + database + " user=v2_bootstrap sslmode=disable")
	if err != nil || config.Password == "" {
		t.Fatal("missing isolated promotion bootstrap credential")
	}
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	var exact bool
	if err := owner.QueryRowContext(ctx, `SELECT current_database()=$1 AND session_user='v2_bootstrap'
		AND to_regclass('v2_voice.callback_sealed_browser_station_install') IS NOT NULL
		AND to_regclass('v2_voice.callback_enrollment_qa_promotions') IS NOT NULL`, database).Scan(&exact); err != nil || !exact {
		t.Fatal("disposable promotion database lacks the exact routed and sealed shape:", err)
	}
	checkPromotionRoles(t, ctx, owner)
	router := enrollmentScratchLogin(t, ctx, owner, config, "v2_routing", false, "")
	defer router.Close()
	executor := enrollmentScratchLogin(t, ctx, owner, config, enrollmentExecutorRole, true, "")
	control := enrollmentScratchLogin(t, ctx, owner, config, enrollmentBrowserControl, true, "")
	runtime := enrollmentScratchLogin(t, ctx, owner, config, enrollmentBrowserRuntime, true, "")
	defer func() {
		_ = executor.Close()
		_ = control.Close()
		_ = runtime.Close()
		cleanup, stop := context.WithTimeout(context.Background(), 4*time.Second)
		defer stop()
		if _, err := owner.ExecContext(cleanup, `ALTER ROLE v2_callback_enrollment_executor_qa NOLOGIN PASSWORD NULL;
			ALTER ROLE v2_callback_browser_link_control NOLOGIN PASSWORD NULL;
			ALTER ROLE v2_callback_browser_link_runtime NOLOGIN PASSWORD NULL`); err != nil {
			t.Error("could not reseal the isolated promotion logins:", err)
		}
		checkPromotionRoles(t, cleanup, owner)
	}()
	store := New(router).WithPromotedCallbackBrowserIntents()

	t.Run("one exact attempt and immutable replay", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		assertEnrollmentSQLState(t, router.QueryRowContext(ctx, enrollmentPromotionApply, f.values()...).Scan(new(string)), "42501")
		assertEnrollmentSQLState(t, executor.QueryRowContext(ctx,
			`SELECT count(*) FROM v2_voice.callback_enrollment_qa_source_plans`).Scan(new(int)), "42501")
		f.lookup(t, ctx, executor, f.attempt)
		wrong := f
		wrong.leaf = sha256.Sum256([]byte("different launcher"))
		wrong.lookup(t, ctx, executor, "")
		wrong.apply(t, ctx, executor, "")
		wrong = f
		wrong.enrollmentScratchRequest.tenant = "30000000-0000-4000-8000-000000000010"
		wrong.lookup(t, ctx, executor, "")
		wrong.apply(t, ctx, executor, "")
		wrong = f
		wrong.enrollmentScratchRequest.request = f.native
		wrong.apply(t, ctx, executor, "")

		tx, err := executor.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		f.apply(t, ctx, tx, "promoted")
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		f.assertEffects(t, 0, false, false)
		type result struct {
			outcome string
			err     error
		}
		replies := make(chan result, 2)
		for range 2 {
			go func() {
				var reply result
				reply.err = executor.QueryRowContext(ctx, enrollmentPromotionApply, f.values()...).Scan(&reply.outcome)
				replies <- reply
			}()
		}
		counts := map[string]int{}
		for range 2 {
			reply := <-replies
			if reply.err != nil {
				t.Fatal("concurrent promotion failed:", reply.err)
			}
			counts[reply.outcome]++
		}
		if counts["promoted"] != 1 || counts["replayed"] != 1 {
			t.Fatal("concurrent promotion did not return one commit and one inert replay:", counts)
		}
		f.assertEffects(t, 1, true, false)
		f.browserStart(t, ctx, store, "stored")
		f.browserStart(t, ctx, store, "replayed")
		f.bind(t, ctx, control, true)
		f.bind(t, ctx, control, false)
		leaf := sha256.Sum256([]byte("synthetic adapter leaf"))
		lease := sha256.Sum256([]byte("synthetic checkout lease"))
		assertEnrollmentSQLState(t, runtime.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.callback_browser_station_link(
			$1,$2,$3,$4,$5,$6,$7,$8,1,'checkout',$9,NULL)`, leaf[:], f.callbackOfferFixture.tenant, f.attempt, f.runtime,
			f.browser, f.revision, f.adapter, f.boot, lease[:]).Scan(new(string)), "23514")
		f.assertEffects(t, 1, true, true)
		f.revoke(t, ctx, owner)
		f.lookup(t, ctx, executor, "")
		f.apply(t, ctx, executor, "replayed")
		f.browserStart(t, ctx, store, "")
		f.assertEffects(t, 1, false, true)
	})

	t.Run("revocation before promotion prevents persistence", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		f.revoke(t, ctx, owner)
		f.apply(t, ctx, executor, "")
		f.assertEffects(t, 0, false, false)
	})

	t.Run("revocation between browser Start and bind fences the link", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		f.apply(t, ctx, executor, "promoted")
		f.browserStart(t, ctx, store, "stored")
		f.revoke(t, ctx, owner)
		f.bind(t, ctx, control, false)
		f.assertEffects(t, 1, false, false)
	})

	t.Run("original signed-in session required for promotion", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		_ = newCallbackReservationSession(t, f.callbackOfferFixture)
		f.exec(t, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`,
			f.callbackOfferFixture.tenant, f.session.fingerprint[:])
		f.apply(t, ctx, executor, "")
		f.assertEffects(t, 0, false, false)
	})

	t.Run("ordinary owner cancellation prevents promotion", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		if result, err := store.CancelCallback(ctx, f.callbackOfferFixture.tenant, f.agent, f.attempt, f.session.fingerprint); err != nil || result.State != "cancelled" {
			t.Fatal("ordinary owner cancellation failed:", err)
		}
		f.lookup(t, ctx, executor, "")
		f.apply(t, ctx, executor, "")
		f.assertEffects(t, 0, false, false)
	})

	t.Run("retired observation cannot Start or bind", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		f.apply(t, ctx, executor, "promoted")
		f.browserStart(t, ctx, store, "stored")
		f.exec(t, `UPDATE v2_voice.observations SET retired_at=clock_timestamp() WHERE tenant_id=$1 AND binding=$2`,
			f.callbackOfferFixture.tenant, f.binding)
		f.browserStart(t, ctx, store, "")
		f.bind(t, ctx, control, false)
		f.assertEffects(t, 1, true, false)
	})

	t.Run("revocation serializes with uncommitted promotion", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		tx, err := executor.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		f.apply(t, ctx, tx, "promoted")
		blocked := make(chan error, 1)
		go func() {
			_, err := owner.ExecContext(ctx, `UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE tenant_id=$1`, f.callbackOfferFixture.tenant)
			blocked <- err
		}()
		select {
		case err := <-blocked:
			t.Fatal("revocation bypassed the open promotion transaction:", err)
		case <-time.After(40 * time.Millisecond):
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-blocked; err != nil {
			t.Fatal("serialized revocation failed:", err)
		}
		f.bind(t, ctx, control, false)
		f.assertEffects(t, 1, false, false)
	})

	t.Run("expired original cutoff cannot be extended", func(t *testing.T) {
		f := newPromotionFixture(t, ctx, owner, store, executor)
		waitEnrollmentCutoff(t, ctx, f.deadline)
		f.apply(t, ctx, executor, "")
		f.assertEffects(t, 0, false, false)
	})

	var safe bool
	if err := owner.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_station_links WHERE checkout_at IS NOT NULL OR ready_at IS NOT NULL)`).Scan(&safe); err != nil || !safe {
		t.Fatal("promotion issued native or media authority:", err)
	}
}

func checkPromotionRoles(t *testing.T, ctx context.Context, owner *sql.DB) {
	t.Helper()
	var exact bool
	if err := owner.QueryRowContext(ctx, `SELECT count(*)=5 AND bool_and(NOT rolcanlogin AND rolpassword IS NULL
		AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))
		FROM pg_authid WHERE rolname IN ('v2_callback_enrollment_executor_qa','v2_callback_browser_link_control',
			'v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness')`).Scan(&exact); err != nil || !exact {
		t.Error("promotion did not preserve sealed actor roles:", err)
	}
}

func newPromotionFixture(t *testing.T, ctx context.Context, owner *sql.DB, store *Store, executor *sql.DB) enrollmentPromotionFixture {
	return newPromotionFixtureAtEpoch(t, ctx, owner, store, executor, 1)
}

func newPromotionFixtureAtEpoch(t *testing.T, ctx context.Context, owner *sql.DB, store *Store, executor *sql.DB, epoch int) enrollmentPromotionFixture {
	t.Helper()
	f := enrollmentPromotionFixture{callbackOfferFixture: newCallbackOfferFixture(t, ctx, owner, true, true, false)}
	enableCallbackReservations(t, f.callbackOfferFixture)
	f.session = newCallbackReservationSession(t, f.callbackOfferFixture)
	offer := f.requireOffer(t, f.next(t, store))
	f.revision = offer.Revision + 1
	f.enrollmentScratchRequest.tenant = f.callbackOfferFixture.tenant
	f.leaf = sha256.Sum256([]byte("synthetic promotion launcher " + f.callbackOfferFixture.tenant))
	f.digest = sha256.Sum256([]byte("synthetic original Browser SDP"))
	var observation string
	f.scan(t, `SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),
		gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),id FROM v2_voice.observations
		WHERE (tenant_id,binding)=($1,$2)`, []any{f.callbackOfferFixture.tenant, f.binding},
		&f.enrollmentScratchRequest.request, &f.generation, &f.pod, &f.core, &f.boot, &f.runtime, &f.native, &f.adapter, &f.browser, &observation)
	f.exec(t, `INSERT INTO v2_voice.callback_enrollment_qa_authority(tenant_id,binding,queue_id,observation_id,station_generation,
		voice_pod,switch_core,adapter_boot,launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,not_before,not_after,enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,sha256('synthetic adapter leaf'::bytea),sha256('synthetic claim leaf'::bytea),
		sha256('synthetic witness leaf'::bytea),clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute',true)`,
		f.callbackOfferFixture.tenant, f.binding, f.queue, observation, f.generation, f.pod, f.core, f.boot, f.leaf[:])
	f.exec(t, `INSERT INTO v2_voice.callback_enrollment_qa_source_plans(tenant_id,station_generation,interaction_id,agent_id,
		reserve_request_id,prepare_request_id,runtime_id,native_request_id,adapter_grant_id,token_digest,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,sha256('synthetic source token'::bytea),clock_timestamp()-interval '1 second',
		clock_timestamp()+interval '1 minute')`, f.callbackOfferFixture.tenant, f.generation, f.callback, f.agent,
		f.session.request, f.enrollmentScratchRequest.request, f.runtime, f.native, f.adapter)
	f.exec(t, `INSERT INTO v2_voice.callback_browser_link_epochs(tenant_id,epoch) VALUES ($1,$2)`, f.callbackOfferFixture.tenant, epoch)
	f.lookup(t, ctx, executor, "")
	reservation, err := store.ReserveCallback(ctx, f.callbackOfferFixture.tenant, f.agent, f.callback, f.session.request, offer.Revision, f.session.fingerprint)
	if err != nil || reservation.State != "reserved" {
		t.Fatal("ordinary Reserve did not produce a live attempt:", err)
	}
	f.attempt, f.deadline = reservation.AttemptID, reservation.Deadline
	f.enrollmentScratchRequest.expect(t, ctx, executor, "stored")
	return f
}

func (f enrollmentPromotionFixture) lookup(t *testing.T, ctx context.Context, caller promotionCaller, want string) {
	t.Helper()
	var result string
	err := caller.QueryRowContext(ctx, enrollmentPromotionLookup, f.leaf[:], f.enrollmentScratchRequest.tenant,
		f.generation, f.pod, f.core, f.boot).Scan(&result)
	checkPromotionOutcome(t, result, err, want)
}

func (f enrollmentPromotionFixture) apply(t *testing.T, ctx context.Context, caller promotionCaller, want string) {
	t.Helper()
	var result string
	err := caller.QueryRowContext(ctx, enrollmentPromotionApply, f.values()...).Scan(&result)
	checkPromotionOutcome(t, result, err, want)
}

func checkPromotionOutcome(t *testing.T, result string, err error, want string) {
	t.Helper()
	if want == "" && errors.Is(err, sql.ErrNoRows) {
		return
	}
	if want == "" || err != nil || result != want {
		t.Fatalf("promotion result %q, error %v, expected %q", result, err, want)
	}
}

func (f enrollmentPromotionFixture) browserStart(t *testing.T, ctx context.Context, store *Store, want string) {
	t.Helper()
	request := CallbackBrowserRequest{InteractionID: f.callback, AttemptID: f.attempt, RequestID: f.browser, Revision: f.revision}
	got, err := store.StartCallbackBrowser(ctx, f.callbackOfferFixture.tenant, f.agent, request, f.digest, f.session.fingerprint)
	if want == "" && errors.Is(err, ErrNotFound) {
		return
	}
	if want == "" || err != nil || got.Fresh != (want == "stored") || got.InteractionID != request.InteractionID ||
		got.AttemptID != request.AttemptID || got.RequestID != request.RequestID || got.Revision != request.Revision ||
		!got.Deadline.Equal(f.deadline) {
		t.Fatalf("Browser Start did not preserve expected eligibility and original cutoff: %v", err)
	}
}

func (f enrollmentPromotionFixture) bind(t *testing.T, ctx context.Context, db *sql.DB, want bool) {
	t.Helper()
	var runtime string
	var deadline time.Time
	err := db.QueryRowContext(ctx, enrollmentPromotionBind, f.callbackOfferFixture.tenant, f.agent, f.attempt, f.callback,
		f.browser, f.revision, f.session.fingerprint[:]).Scan(&runtime, &deadline)
	if !want && errors.Is(err, sql.ErrNoRows) {
		return
	}
	if !want || err != nil || runtime != f.runtime || !deadline.Equal(f.deadline) {
		t.Fatalf("Browser bind did not preserve expected eligibility and original cutoff: %v", err)
	}
}

func (f enrollmentPromotionFixture) revoke(t *testing.T, ctx context.Context, owner *sql.DB) {
	t.Helper()
	result, err := owner.ExecContext(ctx, `UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE tenant_id=$1`, f.callbackOfferFixture.tenant)
	if err != nil {
		t.Fatal("could not revoke exact promotion authority:", err)
	}
	if rows, err := result.RowsAffected(); rows != 1 || err != nil {
		t.Fatal("revocation did not fence exactly one authority")
	}
}

func (f enrollmentPromotionFixture) assertEffects(t *testing.T, want int, enabled, bound bool) {
	t.Helper()
	var count int
	var scope bool
	f.scan(t, `SELECT count(*),coalesce(bool_and(p.runtime_id=$3 AND p.deadline=$4 AND p.promoted_at<p.deadline
		AND l.enabled=$5 AND (l.bound_epoch IS NOT NULL)=$6 AND l.not_after=p.deadline AND l.checkout_at IS NULL),false)
		FROM v2_voice.callback_enrollment_qa_promotions p
		JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
		JOIN v2_voice.callback_station_runtimes r USING (tenant_id,runtime_id)
		JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
		WHERE (p.tenant_id,p.attempt_id)=($1,$2)`, []any{f.callbackOfferFixture.tenant, f.attempt, f.runtime, f.deadline, enabled, bound}, &count, &scope)
	if count != want || (want == 1 && !scope) {
		t.Fatalf("expected %d exact scoped promotion effects (enabled %t, bound %t), got %d, exact %t", want, enabled, bound, count, scope)
	}
	f.scan(t, `SELECT
		(SELECT count(*) FROM v2_voice.callback_enrollment_qa_promotions WHERE (tenant_id,attempt_id)=($1,$2))=$4
		AND (SELECT count(*) FROM v2_voice.callback_station_runtimes WHERE (tenant_id,runtime_id)=($1,$3))=$4
		AND (SELECT count(*) FROM v2_voice.callback_station_service_intents WHERE (tenant_id,attempt_id)=($1,$2))=$4
		AND (SELECT count(*) FROM v2_voice.callback_browser_station_links WHERE (tenant_id,attempt_id)=($1,$2))=$4`,
		[]any{f.callbackOfferFixture.tenant, f.attempt, f.runtime, want}, &scope)
	if !scope {
		t.Fatal("promotion left partial, missing or duplicate canonical effects")
	}
}
