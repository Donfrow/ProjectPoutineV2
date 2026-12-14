//go:build callbackstationqa

package routing_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/routing"
)

const (
	deferralScanRole   = "v2_callback_deferral_scan_runtime_qa"
	deferralMutateRole = "v2_callback_deferral_mutate_runtime_qa"
	deferralCancelRole = "v2_callback_deferral_cancel_runtime_qa"
	deferralApplySQL   = `SELECT outcome,interaction_state,revision,occurred_at
		FROM v2_voice.pilot_apply_callback_deferral($1,$2,$3,$4,$5)`
)

func TestCallbackDeferralPostgresRedis(t *testing.T) {
	if os.Getenv("V2_CALLBACK_DEFERRAL") != "1" {
		t.Skip("requires the disposable callback due queue and Redis ACL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
	defer cancel()
	address, password := os.Getenv("V2_CALLBACK_DEFERRAL_REDIS_ADDR"), os.Getenv("V2_CALLBACK_DEFERRAL_REDIS_PASSWORD")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || password == "" {
		t.Fatal("expected the isolated Redis matcher on IPv4 loopback")
	}
	matcher := redismatch.New(address, password)
	t.Cleanup(func() { _ = matcher.Close() })
	fixture := routing.SeedCallbackDeferralFixture(t, ctx)
	grantDeferralFixture(t, ctx, fixture)
	store := routing.NewWithMatcher(fixture.RouterDB, matcher)
	assertDeferralBackfill(t, ctx, fixture)
	assertDeferralInvalidKey(t, ctx, fixture)

	var due time.Time
	if err := fixture.Owner.QueryRowContext(ctx, `SELECT due_at FROM v2_voice.callback_deferral_pilot_outstanding
		WHERE tenant_id=$1 AND interaction_id=$2 AND revision=$3`, fixture.Tenant, fixture.Task, fixture.DeferredRevision).Scan(&due); err != nil || !due.Equal(fixture.DueAt) || due.Sub(fixture.DeferredAt) != time.Minute {
		t.Fatalf("expected the original no-answer due slot with the full policy delay: %v", err)
	}
	before := newDeferralSweeper(t, ctx)
	result, err := before.SweepOnce(ctx, routing.CallbackDeferralCursor{}, 16)
	if err != nil || result.Stored != 0 || result.Scanned != 0 {
		t.Fatalf("pre-due sweep exposed work: %+v, %v", result, err)
	}
	next, err := store.Next(ctx, fixture.Tenant, fixture.Agent)
	if err != nil || next.Work == nil || next.Work.ID != fixture.Ordinary || next.CallbackOffer != nil {
		t.Fatalf("real Redis matched the deferred callback before due time: %+v, %v", next, err)
	}
	if _, err := store.Transition(ctx, fixture.Tenant, fixture.Agent, fixture.Ordinary, "decline", next.Work.Revision); err != nil {
		t.Fatal(err)
	}
	waitForDatabaseDue(t, ctx, fixture.Owner, due)
	assertDeferralScanAfterEqualTime(t, ctx, fixture)
	assertDeferralSaturation(t, ctx, fixture)
	assertDeferralSweepRace(t, ctx, fixture)
	var state, source string
	var revision int64
	var enqueued, resumedAt time.Time
	var dueCount, events, scheduled int
	if err := fixture.Owner.QueryRowContext(ctx, `SELECT i.state,i.callback_source_id::text,i.revision,i.enqueued_at,
		(SELECT count(*) FROM v2_voice.callback_deferral_pilot_outstanding d WHERE d.tenant_id=i.tenant_id AND d.interaction_id=i.id),
		(SELECT count(*) FROM v2_routing.outbox e WHERE e.tenant_id=i.tenant_id AND e.interaction_id=i.id
		AND e.event_kind='interaction.callback_resumed' AND e.revision=i.revision),
		(SELECT r.scheduled_seconds FROM v2_voice.callback_deferral_pilot_transitions r
		 WHERE r.tenant_id=i.tenant_id AND r.interaction_id=i.id AND r.revision=i.revision),
		(SELECT r.occurred_at FROM v2_voice.callback_deferral_pilot_transitions r
		 WHERE r.tenant_id=i.tenant_id AND r.interaction_id=i.id AND r.revision=i.revision)
		FROM v2_routing.interactions i WHERE i.tenant_id=$1 AND i.id=$2`, fixture.Tenant, fixture.Task).
		Scan(&state, &source, &revision, &enqueued, &dueCount, &events, &scheduled, &resumedAt); err != nil || state != "callback_waiting" ||
		source != fixture.Source || revision != fixture.DeferredRevision+1 || !enqueued.Equal(fixture.OriginalRank) || dueCount != 0 || events != 1 || scheduled != 60 {
		t.Fatalf("resume did not preserve the exact original rank and produce one event: state=%s revision=%d due=%d events=%d err=%v",
			state, revision, dueCount, events, err)
	}
	if _, err := store.SetAvailable(ctx, fixture.Tenant, fixture.Agent, true); err != nil {
		t.Fatal(err)
	}
	next, err = store.Next(ctx, fixture.Tenant, fixture.Agent)
	if err != nil || next.CallbackOffer == nil || next.CallbackOffer.ID != fixture.Task || next.Work != nil {
		t.Fatalf("real Redis missed the resumed callback's original source-ID ordering: %+v, %v", next, err)
	}
	mutator := openDeferralLogin(t, deferralMutateRole, "V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD")
	canceller := openDeferralLogin(t, deferralCancelRole, "V2_CALLBACK_DEFERRAL_CANCEL_PASSWORD")
	assertDeferralApply(t, ctx, mutator, fixture, "resume", "replayed", "callback_waiting", resumedAt)
	assertDeferralApply(t, ctx, canceller, fixture, "cancel", "conflict", "", time.Time{})
	fixture.CheckOriginalReplay(t)
	after, err := store.Next(ctx, fixture.Tenant, fixture.Agent)
	if err != nil || after.CallbackOffer == nil || after.CallbackOffer.ID != next.CallbackOffer.ID ||
		after.CallbackOffer.Revision != next.CallbackOffer.Revision {
		t.Fatalf("historical replay or stale cancellation changed the newer Redis offer: %+v, %v", after, err)
	}
}

func assertDeferralBackfill(t *testing.T, ctx context.Context, fixture routing.CallbackDeferralFixture) {
	t.Helper()
	var migration string
	if err := fixture.Owner.QueryRowContext(ctx, `SELECT pg_catalog.pg_read_file('/qa-db/callback-deferral.sql',0,65537)`).Scan(&migration); err != nil ||
		len(migration) == 0 || len(migration) > 65536 {
		t.Fatalf("read staged disposable deferral migration: %v", err)
	}
	tx, err := fixture.Owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `DELETE FROM v2_voice.callback_deferral_pilot_outstanding WHERE tenant_id=$1 AND interaction_id=$2`,
		fixture.Tenant, fixture.Task)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := result.RowsAffected()
	if err != nil || deleted != 1 {
		t.Fatalf("expected one authenticated outstanding row to exercise migration backfill: %d, %v", deleted, err)
	}
	for pass := 1; pass <= 2; pass++ {
		if _, err := tx.ExecContext(ctx, migration); err != nil {
			t.Fatalf("deferral migration after existing authenticated consume, pass %d: %v", pass, err)
		}
		var revision int64
		var due, rank time.Time
		var source, queue string
		if err := tx.QueryRowContext(ctx, `SELECT revision,due_at,original_enqueued_at,source_task::text,queue_id::text
			FROM v2_voice.callback_deferral_pilot_outstanding WHERE tenant_id=$1 AND interaction_id=$2`,
			fixture.Tenant, fixture.Task).Scan(&revision, &due, &rank, &source, &queue); err != nil ||
			revision != fixture.DeferredRevision || !due.Equal(fixture.DueAt) || !rank.Equal(fixture.OriginalRank) ||
			source != fixture.Source || queue != fixture.Queue {
			t.Fatalf("migration pass %d did not restore the exact authenticated due slot: %v", pass, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func assertDeferralInvalidKey(t *testing.T, ctx context.Context, fixture routing.CallbackDeferralFixture) {
	t.Helper()
	_, err := fixture.Owner.ExecContext(ctx, `UPDATE v2_voice.callback_deferral_pilot_outstanding
		SET revision=9223372036854775807 WHERE tenant_id=$1 AND interaction_id=$2`, fixture.Tenant, fixture.Task)
	var postgresError *pgconn.PgError
	if !errors.As(err, &postgresError) || postgresError.Code != "23514" ||
		postgresError.ConstraintName != "callback_deferral_pilot_outstanding_key" {
		t.Fatalf("invalid indexed revision did not hit its exact database constraint: %v", err)
	}
}

func assertDeferralScanAfterEqualTime(t *testing.T, ctx context.Context, fixture routing.CallbackDeferralFixture) {
	t.Helper()
	scanner := openDeferralLogin(t, deferralScanRole, "V2_CALLBACK_DEFERRAL_SCAN_PASSWORD")
	var next routing.CallbackDeferralCursor
	if err := scanner.QueryRowContext(ctx, `SELECT due_at,tenant_id::text,interaction_id::text,revision
		FROM v2_voice.pilot_scan_callback_deferrals(1,$1,$2,$3,$4)`, fixture.DueAt, fixture.Tenant, fixture.Source, fixture.DeferredRevision).
		Scan(&next.DueAt, &next.TenantID, &next.InteractionID, &next.Revision); err != nil || next.TenantID != fixture.Tenant ||
		next.InteractionID != fixture.Task || next.Revision != fixture.DeferredRevision || !next.DueAt.Equal(fixture.DueAt) {
		t.Fatalf("bounded real scan did not return the later complete equal-time key: %+v, %v", next, err)
	}
	var count int
	if err := scanner.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.pilot_scan_callback_deferrals(1,$1,$2,$3,$4)`,
		next.DueAt, next.TenantID, next.InteractionID, next.Revision).Scan(&count); err != nil || count != 0 {
		t.Fatalf("exact complete key did not advance past the due row: %d, %v", count, err)
	}
}

type deferralApplyQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func assertDeferralApply(t *testing.T, ctx context.Context, db deferralApplyQuerier, fixture routing.CallbackDeferralFixture,
	action, wantOutcome, wantState string, wantAt time.Time) {
	t.Helper()
	var outcome string
	var state sql.NullString
	var revision sql.NullInt64
	var at sql.NullTime
	err := db.QueryRowContext(ctx, deferralApplySQL, fixture.Tenant, fixture.Task, fixture.DeferredRevision, fixture.DueAt, action).
		Scan(&outcome, &state, &revision, &at)
	if err != nil || outcome != wantOutcome {
		t.Fatalf("deferral %s returned %q, want %q: %v", action, outcome, wantOutcome, err)
	}
	if wantOutcome == "conflict" {
		if state.Valid || revision.Valid || at.Valid {
			t.Fatalf("conflicting %s disclosed a result: %+v, %+v, %+v", action, state, revision, at)
		}
		return
	}
	if !state.Valid || state.String != wantState || !revision.Valid || revision.Int64 != fixture.DeferredRevision+1 ||
		!at.Valid || at.Time.Before(fixture.DueAt) || (!wantAt.IsZero() && !at.Time.Equal(wantAt)) {
		t.Fatalf("deferral %s changed expected historical state/revision/time: %+v, %+v, %+v", action, state, revision, at)
	}
}

func assertDeferralRollback(t *testing.T, ctx context.Context, fixture routing.CallbackDeferralFixture) {
	t.Helper()
	mutator := openDeferralLogin(t, deferralMutateRole, "V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD")
	tx, err := mutator.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	assertDeferralApply(t, ctx, tx, fixture, "resume", "stored", "callback_waiting", time.Time{})
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var due, receipts, events int
	if err := fixture.Owner.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM v2_voice.callback_deferral_pilot_outstanding WHERE tenant_id=$1 AND interaction_id=$2 AND revision=$3),
		(SELECT count(*) FROM v2_voice.callback_deferral_pilot_transitions WHERE tenant_id=$1 AND interaction_id=$2),
		(SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2 AND event_kind='interaction.callback_resumed')`,
		fixture.Tenant, fixture.Task, fixture.DeferredRevision).Scan(&due, &receipts, &events); err != nil || due != 1 || receipts != 0 || events != 0 {
		t.Fatalf("uncommitted resume changed durable due/receipt/outbox: %d, %d, %d, %v", due, receipts, events, err)
	}
}

func assertDeferralSaturation(t *testing.T, ctx context.Context, fixture routing.CallbackDeferralFixture) {
	t.Helper()
	conn, err := fixture.Owner.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `CREATE TEMP TABLE deferral_capacity_fixture (
		id integer PRIMARY KEY, tenant uuid, queue uuid, binding uuid, observation uuid,
		request uuid, call uuid, source uuid, task uuid, core uuid, leg uuid
	)`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(cleanup, `DROP TABLE pg_temp.deferral_capacity_fixture`); err != nil {
			t.Errorf("drop disposable capacity fixture keys: %v", err)
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO pg_temp.deferral_capacity_fixture
		SELECT n,r.tenant_id,r.queue_id,r.binding,c.observation,
			gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid()
		FROM v2_voice.callback_requests r JOIN v2_voice.calls c ON (c.tenant_id,c.id)=(r.tenant_id,r.call_id)
			CROSS JOIN generate_series(1,1000) n
		WHERE (r.tenant_id,r.callback_task)=($1,$2)`, fixture.Tenant, fixture.Task)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := result.RowsAffected(); err != nil || count != 1000 {
		t.Fatalf("seed 1000 scoped callback capacity keys: %d, %v", count, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.calls
		(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
		SELECT tenant,binding,queue,call,observation,'parked',clock_timestamp()+interval '1 minute',core,leg
		FROM pg_temp.deferral_capacity_fixture;
		INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,voice_deadline)
		SELECT f.tenant,f.queue,f.source,'voice:'||f.call::text,'Local voice call','callback_converted',c.deadline
		FROM pg_temp.deferral_capacity_fixture f JOIN v2_voice.calls c ON (c.tenant_id,c.id)=(f.tenant,f.call);
		UPDATE v2_voice.calls c SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',
			switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup'
		FROM pg_temp.deferral_capacity_fixture f WHERE (c.tenant_id,c.id)=(f.tenant,f.call);
		INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id)
		SELECT tenant,queue,task,'callback:'||request::text,'Local queue callback','callback_waiting','callback',source
		FROM pg_temp.deferral_capacity_fixture;
		INSERT INTO v2_voice.callback_requests (tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
		SELECT f.tenant,f.request,f.call,f.binding,f.queue,f.source,f.task,'local_fixture',
			c.switched_end_at-interval '1 second',c.switched_end_at FROM pg_temp.deferral_capacity_fixture f
			JOIN v2_voice.calls c ON (c.tenant_id,c.id)=(f.tenant,f.call)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	cleanup := func(ctx context.Context, first, last int) error {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, query := range []string{
			`DELETE FROM v2_voice.callback_requests r USING pg_temp.deferral_capacity_fixture f
				WHERE f.id BETWEEN $1 AND $2 AND (r.tenant_id,r.id)=(f.tenant,f.request)`,
			`DELETE FROM v2_routing.interactions i USING pg_temp.deferral_capacity_fixture f
				WHERE f.id BETWEEN $1 AND $2 AND (i.tenant_id,i.id)=(f.tenant,f.task)`,
			`DELETE FROM v2_routing.interactions i USING pg_temp.deferral_capacity_fixture f
				WHERE f.id BETWEEN $1 AND $2 AND (i.tenant_id,i.id)=(f.tenant,f.source)`,
			`DELETE FROM v2_voice.calls c USING pg_temp.deferral_capacity_fixture f
				WHERE f.id BETWEEN $1 AND $2 AND (c.tenant_id,c.id)=(f.tenant,f.call)`,
		} {
			if _, err := tx.ExecContext(ctx, query, first, last); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cleanup(cleanupCtx, 1, 1000); err != nil {
			t.Errorf("delete only disposable capacity callbacks: %v", err)
		}
	}()
	mutator := openDeferralLogin(t, deferralMutateRole, "V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD")
	var outcome string
	err = mutator.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.pilot_apply_callback_deferral($1,$2,$3,$4,'resume')`,
		fixture.Tenant, fixture.Task, fixture.DeferredRevision, fixture.DueAt).Scan(&outcome)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("resume must preserve its exact due slot when all 1000 dormant slots are full: %q, %v", outcome, err)
	}
	if err := cleanup(ctx, 1000, 1000); err != nil {
		t.Fatal(err)
	}
	// The same exact attempt can apply when a single capacity slot is free.
	assertDeferralRollback(t, ctx, fixture)
}

func TestCallbackDeferralCancellationPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_DEFERRAL") != "1" {
		t.Skip("requires the disposable callback due queue")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	fixture := routing.SeedCallbackDeferralFixture(t, ctx)
	grantDeferralFixture(t, ctx, fixture)
	mutator := openDeferralLogin(t, deferralMutateRole, "V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD")
	canceller := openDeferralLogin(t, deferralCancelRole, "V2_CALLBACK_DEFERRAL_CANCEL_PASSWORD")
	apply := func(db *sql.DB, action string) (outcome, state string, revision sql.NullInt64, occurred sql.NullTime, err error) {
		t.Helper()
		var nullableState sql.NullString
		err = db.QueryRowContext(ctx, deferralApplySQL, fixture.Tenant, fixture.Task, fixture.DeferredRevision, fixture.DueAt, action).
			Scan(&outcome, &nullableState, &revision, &occurred)
		return outcome, nullableState.String, revision, occurred, err
	}
	if _, _, _, _, err := apply(mutator, "cancel"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("resumption login could exercise cancellation authority: %v", err)
	}
	if _, _, _, _, err := apply(canceller, "resume"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cancellation login could exercise resumption authority: %v", err)
	}
	outcome, state, revision, occurred, err := apply(canceller, "cancel")
	if err != nil || outcome != "stored" || state != "callback_cancelled" || !revision.Valid || revision.Int64 != fixture.DeferredRevision+1 ||
		!occurred.Valid || !occurred.Time.Before(fixture.DueAt) {
		t.Fatalf("exact early cancellation did not resolve the outstanding deferral: %s %s %+v %+v %v", outcome, state, revision, occurred, err)
	}
	retry, stateAgain, revisionAgain, occurredAgain, err := apply(canceller, "cancel")
	if err != nil || retry != "replayed" || stateAgain != state || revisionAgain != revision ||
		!occurredAgain.Valid || !occurredAgain.Time.Equal(occurred.Time) {
		t.Fatalf("cancellation replay changed the first receipt: %s %s %+v %+v %v", retry, stateAgain, revisionAgain, occurredAgain, err)
	}
	conflict, conflictState, conflictRevision, conflictAt, err := apply(mutator, "resume")
	if err != nil || conflict != "conflict" || conflictState != "" || conflictRevision.Valid || conflictAt.Valid {
		t.Fatalf("old due candidate could bypass the cancellation: %s %s %+v %+v %v", conflict, conflictState, conflictRevision, conflictAt, err)
	}
	var counts, events, scheduled int
	if err := fixture.Owner.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM v2_voice.callback_deferral_pilot_outstanding WHERE tenant_id=$1 AND interaction_id=$2),
		(SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2 AND revision=$3 AND event_kind='interaction.callback_deferred_cancelled'),
		(SELECT scheduled_seconds FROM v2_voice.callback_deferral_pilot_transitions WHERE tenant_id=$1 AND interaction_id=$2 AND revision=$3)`,
		fixture.Tenant, fixture.Task, revision.Int64).Scan(&counts, &events, &scheduled); err != nil || counts != 0 || events != 1 || scheduled != 0 {
		t.Fatalf("cancellation must clear the due row and append exactly one event: due=%d events=%d err=%v", counts, events, err)
	}
	fixture.CheckOriginalReplay(t)
	if _, err := fixture.Owner.ExecContext(ctx, `UPDATE v2_voice.callback_deferral_pilot_task_grants
		SET enabled=false WHERE role_oid=$1::regrole::oid AND tenant_id=$2 AND interaction_id=$3 AND purpose='cancel'`,
		deferralCancelRole, fixture.Tenant, fixture.Task); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := apply(canceller, "cancel"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("revoked task authority still disclosed the historical resolution: %v", err)
	}
}

func grantDeferralFixture(t *testing.T, ctx context.Context, fixture routing.CallbackDeferralFixture) {
	t.Helper()
	if _, err := fixture.Owner.ExecContext(ctx, `INSERT INTO v2_voice.callback_deferral_pilot_registry
		(role_oid,tenant_id,purpose,enabled,not_before,not_after)
		SELECT role_name::regrole::oid,$1,purpose,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '4 minutes'
		FROM (VALUES ($2::text,'scan'),($3::text,'resume'),($4::text,'cancel')) AS grant_spec(role_name,purpose)`,
		fixture.Tenant, deferralScanRole, deferralMutateRole, deferralCancelRole); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.Owner.ExecContext(ctx, `INSERT INTO v2_voice.callback_deferral_pilot_task_grants
		(role_oid,tenant_id,interaction_id,purpose,enabled,not_before,not_after)
		SELECT role_name::regrole::oid,$1,$2,purpose,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '4 minutes'
		FROM (VALUES ($3::text,'resume'),($4::text,'cancel')) AS grant_spec(role_name,purpose)`,
		fixture.Tenant, fixture.Task, deferralMutateRole, deferralCancelRole); err != nil {
		t.Fatal(err)
	}
}

func openDeferralLogin(t *testing.T, role, passwordEnv string) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	password := os.Getenv(passwordEnv)
	if err != nil || config.User != "station_qa" || !strings.HasPrefix(config.Database, "ppv2_offer_qa_") ||
		password == "" || password == config.Password {
		t.Fatal("expected independent credentials for the disposable deferral database")
	}
	config.User, config.Password = role, password
	delete(config.RuntimeParams, "role")
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newDeferralSweeper(t *testing.T, ctx context.Context) *routing.CallbackDeferralSweeper {
	t.Helper()
	scanner := openDeferralLogin(t, deferralScanRole, "V2_CALLBACK_DEFERRAL_SCAN_PASSWORD")
	mutator := openDeferralLogin(t, deferralMutateRole, "V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD")
	sweeper, err := routing.NewCallbackDeferralSweeper(ctx, scanner, mutator)
	if err != nil {
		t.Fatal(err)
	}
	return sweeper
}

func waitForDatabaseDue(t *testing.T, ctx context.Context, db *sql.DB, due time.Time) {
	t.Helper()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		var reached bool
		if err := db.QueryRowContext(ctx, `SELECT clock_timestamp()>=$1::timestamptz`, due).Scan(&reached); err != nil {
			t.Fatal(err)
		}
		if reached {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("original database due time did not arrive", ctx.Err())
		case <-tick.C:
		}
	}
}

func TestCallbackDeferralSweepChild(t *testing.T) {
	if os.Getenv("V2_CALLBACK_DEFERRAL_CHILD") != "1" {
		t.Skip("qualification starts this worker as a separate process")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
	defer cancel()
	sweeper := newDeferralSweeper(t, ctx)
	barrier := os.Getenv("V2_CALLBACK_DEFERRAL_BARRIER")
	worker := os.Getenv("V2_CALLBACK_DEFERRAL_WORKER")
	if !filepath.IsAbs(barrier) || (worker != "0" && worker != "1") {
		t.Fatal("missing worker start barrier")
	}
	if err := os.WriteFile(filepath.Join(barrier, "ready-"+worker), []byte(worker), 0600); err != nil {
		t.Fatal(err)
	}
	waitDeferralFile(t, ctx, filepath.Join(barrier, "start"))
	result, err := sweeper.SweepOnce(ctx, routing.CallbackDeferralCursor{}, 16)
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("isolated sweep failed: %+v, %v", result, err)
	}
	if result.Stored == 1 && result.Replayed == 0 {
		// SweepOnce returned after its database commit. Lose the process before
		// it can send any outcome to the test supervisor.
		os.Exit(67)
	}
	fmt.Printf("CALLBACK_DEFERRAL_SWEEP %d %d\n", result.Stored, result.Replayed)
}

func assertDeferralSweepRace(t *testing.T, ctx context.Context, fixture routing.CallbackDeferralFixture) {
	t.Helper()
	tx, err := fixture.Owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var pid int
	if err := tx.QueryRowContext(ctx, `SELECT pg_backend_pid() FROM
		pg_advisory_xact_lock(hashtextextended($1::uuid::text,963634))`, fixture.Tenant).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	type child struct {
		command *exec.Cmd
		output  bytes.Buffer
	}
	workers := make([]child, 2)
	directory := t.TempDir()
	for i := range workers {
		worker := &workers[i]
		worker.command = exec.CommandContext(ctx, os.Args[0], "-test.run", "^TestCallbackDeferralSweepChild$", "-test.v")
		worker.command.Env = append(os.Environ(), "V2_CALLBACK_DEFERRAL_CHILD=1",
			"V2_CALLBACK_DEFERRAL_BARRIER="+directory, fmt.Sprintf("V2_CALLBACK_DEFERRAL_WORKER=%d", i))
		worker.command.Stdout, worker.command.Stderr = &worker.output, &worker.output
		if err := worker.command.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = worker.command.Process.Kill(); _ = worker.command.Wait() }()
	}
	barrier, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for i := range workers {
		waitDeferralFile(t, barrier, filepath.Join(directory, fmt.Sprintf("ready-%d", i)))
	}
	if err := os.WriteFile(filepath.Join(directory, "start"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var blocked int
		err := fixture.Owner.QueryRowContext(barrier, `SELECT count(*) FROM pg_stat_activity a WHERE a.usename=$1
			AND (a.wait_event_type,a.wait_event)=('Lock','advisory') AND
			($2::int=ANY(pg_blocking_pids(a.pid)) OR EXISTS (
				SELECT FROM pg_stat_activity earlier WHERE earlier.pid=ANY(pg_blocking_pids(a.pid))
					AND $2::int=ANY(pg_blocking_pids(earlier.pid))))`, deferralMutateRole, pid).Scan(&blocked)
		if err != nil {
			t.Fatalf("both workers did not reach the locked due row: %v", err)
		}
		if blocked == len(workers) {
			break
		}
		select {
		case <-barrier.Done():
			t.Fatal("both workers did not reach the locked due row")
		case <-tick.C:
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var lost, replayed int
	for i := range workers {
		worker := &workers[i]
		if err := worker.command.Wait(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() == 67 && !strings.Contains(worker.output.String(), "CALLBACK_DEFERRAL_SWEEP") {
				lost++
				continue
			}
			t.Fatalf("isolated sweeper %d: %v\n%s", i, err, worker.output.String())
		}
		var childStored, childReplay int
		match := false
		for _, line := range strings.Split(worker.output.String(), "\n") {
			if _, err := fmt.Sscanf(line, "CALLBACK_DEFERRAL_SWEEP %d %d", &childStored, &childReplay); err == nil {
				match = true
				break
			}
		}
		if !match || childStored != 0 {
			t.Fatal("isolated sweeper did not report a replay-only outcome")
		}
		replayed += childReplay
	}
	if lost != 1 || replayed != 1 {
		t.Fatalf("concurrent sweep lost %d committed responses and replayed %d outcomes, want one each", lost, replayed)
	}
}

func waitDeferralFile(t *testing.T, ctx context.Context, name string) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(name); err == nil {
			return
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("isolated worker barrier expired", ctx.Err())
		case <-tick.C:
		}
	}
}
