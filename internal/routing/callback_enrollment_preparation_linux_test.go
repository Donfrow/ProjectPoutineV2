//go:build callbackenrollmentqa

package routing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

const enrollmentPrepareSQL = `SELECT outcome FROM v2_voice.pilot_prepare_callback_station_enrollment($1,$2,$3,$4,$5,$6,$7,$8)`
const enrollmentExecutorRole = "v2_callback_enrollment_executor_qa"
const enrollmentSeedPath = "/station-db/enrollment-scope.json"

type enrollmentTransportSeed struct {
	leaf     [32]byte
	password string
}

func TestCallbackEnrollmentPreparationPostgres(t *testing.T) {
	database := os.Getenv("V2_ENROLLMENT_QA_DATABASE")
	if database == "" {
		t.Skip("requires the independent enrollment qualification runner")
	}
	if !regexp.MustCompile(`^ppv2_enrollment_qa_[a-f0-9]{12}$`).MatchString(database) || os.Getenv("PGHOST") != "/station-db" {
		t.Fatal("enrollment qualification needs its own disposable database and Unix socket")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	config, err := pgx.ParseConfig("host=/station-db dbname=" + database + " user=v2_bootstrap sslmode=disable")
	if err != nil || config.Password == "" {
		t.Fatal("missing isolated enrollment bootstrap credential")
	}
	owner := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = owner.Close() })
	var exact bool
	if err := owner.QueryRowContext(ctx, `SELECT current_database()=$1 AND session_user='v2_bootstrap'
		AND to_regclass('v2_voice.callback_sealed_browser_station_install') IS NOT NULL
		AND to_regprocedure('v2_routing.guard_callback_offer_reservation_work()') IS NOT NULL`, database).Scan(&exact); err != nil || !exact {
		t.Fatal("disposable enrollment database lacks the exact routed and sealed shape:", err)
	}
	var sealed bool
	if err := owner.QueryRowContext(ctx, `SELECT NOT rolcanlogin AND rolpassword IS NULL FROM pg_authid WHERE rolname=$1`, enrollmentExecutorRole).Scan(&sealed); err != nil || !sealed {
		t.Fatal("enrollment executor was not created sealed:", err)
	}
	transportSeed := enrollmentSeedConfig(t)
	routingDB := enrollmentScratchLogin(t, ctx, owner, config, "v2_routing", false, "")
	defer routingDB.Close()
	password := ""
	if transportSeed != nil {
		password = transportSeed.password
	}
	executor := enrollmentScratchLogin(t, ctx, owner, config, enrollmentExecutorRole, true, password)
	defer executor.Close()
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := owner.ExecContext(cleanup, `ALTER ROLE v2_callback_enrollment_executor_qa NOLOGIN PASSWORD NULL`); err != nil {
			t.Error("could not reseal the isolated enrollment executor")
		}
	})
	store := New(routingDB)
	if transportSeed != nil {
		_, _, grant := newEnrollmentScratchReservation(t, ctx, owner, store, transportSeed)
		publishEnrollmentSeed(t, grant)
		waitEnrollmentCutoff(t, ctx, grant.deadline)
		return
	}

	t.Run("cancel before preparation", func(t *testing.T) {
		f, s, grant := newEnrollmentScratchReservation(t, ctx, owner, store, nil)
		if receipt, err := store.CancelCallback(ctx, f.tenant, f.agent, grant.attempt, s.fingerprint); err != nil || receipt.State != "cancelled" {
			t.Fatal("ordinary owner cancellation did not win:", err)
		}
		grant.expect(t, ctx, executor, "")
		var count int
		f.scan(t, `SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts WHERE tenant_id=$1`, []any{f.tenant}, &count)
		if count != 0 {
			t.Fatal("cancelled reservation left enrollment authority")
		}
	})

	t.Run("unavailable session and expired reservation", func(t *testing.T) {
		f, s, grant := newEnrollmentScratchReservation(t, ctx, owner, store, nil)
		_ = newCallbackReservationSession(t, f)
		f.exec(t, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, s.fingerprint[:])
		grant.expect(t, ctx, executor, "")
		f.exec(t, `INSERT INTO v2_identity.sessions (tenant_id,token_hash,user_id,expires_at)
			VALUES ($1,$2,$3,clock_timestamp()+interval '1 hour')`, f.tenant, s.fingerprint[:], f.agent)
		waitEnrollmentCutoff(t, ctx, grant.deadline)
		grant.expect(t, ctx, executor, "")
	})

	t.Run("exact single preparation and redacted replay", func(t *testing.T) {
		f, s, grant := newEnrollmentScratchReservation(t, ctx, owner, store, nil)
		invalid := grant
		invalid.leaf = sha256.Sum256([]byte("synthetic witness leaf"))
		invalid.expect(t, ctx, executor, "")
		invalid = grant
		invalid.tenant = "30000000-0000-4000-8000-000000000010"
		invalid.expect(t, ctx, executor, "")
		invalid = grant
		invalid.core = "30000000-0000-4000-8000-000000000011"
		invalid.expect(t, ctx, executor, "")
		var outcome string
		assertEnrollmentSQLState(t, routingDB.QueryRowContext(ctx, enrollmentPrepareSQL, grant.values()...).Scan(&outcome), "42501")
		assertEnrollmentSQLState(t, executor.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts`).Scan(new(int)), "42501")

		tx, err := executor.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		grant.expect(t, ctx, tx, "stored")
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		type result struct {
			outcome string
			err     error
		}
		results := make(chan result, 2)
		for range 2 {
			go func() {
				var reply result
				reply.err = executor.QueryRowContext(ctx, enrollmentPrepareSQL, grant.values()...).Scan(&reply.outcome)
				results <- reply
			}()
		}
		got := map[string]int{}
		for range 2 {
			reply := <-results
			if reply.err != nil {
				t.Fatal("enrollment acquisition race failed:", reply.err)
			}
			got[reply.outcome]++
		}
		if got["stored"] != 1 || got["replayed"] != 1 {
			t.Fatal("enrollment race did not produce exactly one commit and one replay:", got)
		}
		var preserved bool
		f.scan(t, `SELECT (e.interaction_id,e.agent_id,e.session_hash,e.reserved_revision,e.deadline)=
			(r.interaction_id,r.agent_id,r.session_hash,r.offer_revision+1,r.deadline)
			AND e.session_hash=$3 AND (e.request_id,e.station_generation,e.voice_pod,e.switch_core,e.adapter_boot,e.launcher_leaf)=($4,$5,$6,$7,$8,$9)
			AND e.prepared_at<e.deadline AND r.state='reserved'
			FROM v2_voice.callback_enrollment_qa_receipts e JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
			WHERE e.tenant_id=$1 AND e.attempt_id=$2`, []any{f.tenant, grant.attempt, s.fingerprint[:], grant.request,
			grant.generation, grant.pod, grant.core, grant.boot, grant.leaf[:]}, &preserved)
		if !preserved {
			t.Fatal("only the exact existing original Reserve was eligible")
		}
		_, err = owner.ExecContext(ctx, `UPDATE v2_voice.callback_enrollment_qa_receipts SET deadline=deadline WHERE tenant_id=$1`, f.tenant)
		assertEnrollmentSQLState(t, err, "23514")
		invalid = grant
		invalid.request = "30000000-0000-4000-8000-000000000012"
		invalid.expect(t, ctx, executor, "")
		waitEnrollmentCutoff(t, ctx, grant.deadline)
		grant.expect(t, ctx, executor, "replayed")
		f.exec(t, `UPDATE v2_voice.observations SET retired_at=clock_timestamp() WHERE tenant_id=$1 AND binding=$2`, f.tenant, f.binding)
		grant.expect(t, ctx, executor, "")
	})

	t.Run("revoked prior authority", func(t *testing.T) {
		f, _, grant := newEnrollmentScratchReservation(t, ctx, owner, store, nil)
		grant.expect(t, ctx, executor, "stored")
		f.exec(t, `UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE tenant_id=$1`, f.tenant)
		grant.expect(t, ctx, executor, "")
		_, err := owner.ExecContext(ctx, `UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=true WHERE tenant_id=$1`, f.tenant)
		assertEnrollmentSQLState(t, err, "23514")
	})
	if err := owner.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT FROM v2_voice.callback_station_claims)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_intents)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_intents)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_station_links)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs)`).Scan(&exact); err != nil || !exact {
		t.Fatal("receipt preparation affected canonical Station or Browser authority:", err)
	}
}

type enrollmentScratchRequest struct {
	tenant, attempt, request, generation, pod, core, boot string
	leaf                                                  [32]byte
	deadline                                              time.Time
}

func newEnrollmentScratchReservation(t *testing.T, ctx context.Context, owner *sql.DB, store *Store,
	seed *enrollmentTransportSeed) (callbackOfferFixture, callbackReservationSession, enrollmentScratchRequest) {
	t.Helper()
	f := newCallbackOfferFixture(t, ctx, owner, true, true, false)
	enableCallbackReservations(t, f)
	s := newCallbackReservationSession(t, f)
	offer := f.requireOffer(t, f.next(t, store))
	if seed == nil {
		// Shorten the SQL-only test window before the real Reserve call.
		f.exec(t, `UPDATE v2_routing.interactions SET offer_expires_at=clock_timestamp()+interval '4 seconds' WHERE tenant_id=$1 AND id=$2`, f.tenant, f.callback)
	}
	reservation, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, s.request, offer.Revision, s.fingerprint)
	if err != nil || reservation.State != "reserved" {
		t.Fatal("ordinary Reserve did not create exact live enrollment input:", err)
	}
	grant := enrollmentScratchRequest{tenant: f.tenant, attempt: reservation.AttemptID, deadline: reservation.Deadline,
		leaf: sha256.Sum256([]byte("synthetic launcher leaf " + f.tenant))}
	if seed != nil {
		grant.leaf = seed.leaf
	}
	var observation string
	f.scan(t, `SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),id
		FROM v2_voice.observations WHERE (tenant_id,binding)=($1,$2)`, []any{f.tenant, f.binding},
		&grant.request, &grant.generation, &grant.pod, &grant.core, &grant.boot, &observation)
	f.exec(t, `INSERT INTO v2_voice.callback_enrollment_qa_authority(tenant_id,binding,queue_id,observation_id,station_generation,
		voice_pod,switch_core,adapter_boot,launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,not_before,not_after,enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,sha256('synthetic adapter leaf'::bytea),sha256('synthetic claim leaf'::bytea),
		sha256('synthetic witness leaf'::bytea),clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute',true)`,
		f.tenant, f.binding, f.queue, observation, grant.generation, grant.pod, grant.core, grant.boot, grant.leaf[:])
	return f, s, grant
}

func enrollmentSeedConfig(t *testing.T) *enrollmentTransportSeed {
	t.Helper()
	path := os.Getenv("V2_ENROLLMENT_QA_SEED_FILE")
	leaf := os.Getenv("V2_ENROLLMENT_QA_LAUNCHER_SHA256")
	password := os.Getenv("V2_ENROLLMENT_QA_EXECUTOR_PASSWORD")
	if path == "" && leaf == "" && password == "" {
		return nil
	}
	format := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if path != enrollmentSeedPath || !format.MatchString(leaf) || !format.MatchString(password) {
		t.Fatal("invalid disposable enrollment seed file or credential configuration")
	}
	digest, err := hex.DecodeString(leaf)
	if err != nil || [32]byte(digest) == ([32]byte{}) {
		t.Fatal("invalid disposable enrollment client fingerprint")
	}
	return &enrollmentTransportSeed{leaf: [32]byte(digest), password: password}
}

func publishEnrollmentSeed(t *testing.T, grant enrollmentScratchRequest) {
	t.Helper()
	scope := struct {
		Tenant      string `json:"tenant"`
		Attempt     string `json:"attempt"`
		Request     string `json:"request"`
		Generation  string `json:"generation"`
		Pod         string `json:"pod"`
		Core        string `json:"core"`
		AdapterBoot string `json:"adapterBoot"`
	}{grant.tenant, grant.attempt, grant.request, grant.generation, grant.pod, grant.core, grant.boot}
	stage, err := os.CreateTemp("/station-db", ".enrollment-scope-")
	if err != nil {
		t.Fatal("could not create the disposable enrollment scope file")
	}
	defer os.Remove(stage.Name())
	writeErr := json.NewEncoder(stage).Encode(scope)
	closeErr := stage.Close()
	if writeErr != nil || closeErr != nil || os.Link(stage.Name(), enrollmentSeedPath) != nil {
		t.Fatal("could not publish the fresh disposable enrollment scope file")
	}
	t.Log("disposable enrollment scope ready")
}

func (grant enrollmentScratchRequest) values() []any {
	return []any{grant.leaf[:], grant.tenant, grant.attempt, grant.request, grant.generation, grant.pod, grant.core, grant.boot}
}

func (grant enrollmentScratchRequest) expect(t *testing.T, ctx context.Context, caller interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, want string) {
	t.Helper()
	var actual string
	err := caller.QueryRowContext(ctx, enrollmentPrepareSQL, grant.values()...).Scan(&actual)
	if want == "" && errors.Is(err, sql.ErrNoRows) {
		return
	}
	if want == "" || err != nil || actual != want {
		t.Fatalf("enrollment got outcome %q, error %v, want %q", actual, err, want)
	}
}

func waitEnrollmentCutoff(t *testing.T, ctx context.Context, deadline time.Time) {
	t.Helper()
	timer := time.NewTimer(time.Until(deadline) + 15*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func enrollmentScratchLogin(t *testing.T, ctx context.Context, owner *sql.DB, source *pgx.ConnConfig, role string, unseal bool, password string) *sql.DB {
	t.Helper()
	if password == "" {
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			t.Fatal(err)
		}
		password = hex.EncodeToString(secret[:])
	}
	login := ""
	if unseal {
		login = "LOGIN "
	}
	if _, err := owner.ExecContext(ctx, fmt.Sprintf("ALTER ROLE %s %sPASSWORD '%s'", pgx.Identifier{role}.Sanitize(), login, password)); err != nil {
		t.Fatal("could not provision the isolated qualification login")
	}
	config := source.Copy()
	config.User, config.Password = role, password
	db := stdlib.OpenDB(*config)
	var exact bool
	if err := db.QueryRowContext(ctx, `SELECT session_user::text=$1 AND current_user::text=$1`, role).Scan(&exact); err != nil || !exact {
		_ = db.Close()
		t.Fatal("qualification connection did not use its own PostgreSQL login")
	}
	return db
}

func assertEnrollmentSQLState(t *testing.T, err error, want string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != want {
		t.Fatalf("expected enrollment SQLSTATE %s, got %v", want, err)
	}
}
