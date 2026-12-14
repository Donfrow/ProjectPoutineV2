//go:build linux && callbackstationqa

package routing_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/routing"
)

const deferralWorkerControl = "/callback-deferral-coordination/input"

func TestCallbackDeferralWorkerPostgresRedis(t *testing.T) {
	if os.Getenv("V2_CALLBACK_DEFERRAL_REAL_WORKER_QA") != "1" {
		t.Skip("requires three actual isolated deferral worker processes")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 125*time.Second)
	defer cancel()
	redisPassword := os.Getenv("V2_CALLBACK_DEFERRAL_REDIS_PASSWORD")
	if os.Getenv("V2_CALLBACK_DEFERRAL_REDIS_ADDR") != "127.0.0.1:6389" || redisPassword == "" {
		t.Fatal("real deferral worker verification requires the isolated Redis matcher")
	}
	matcher := redismatch.New("127.0.0.1:6389", redisPassword)
	t.Cleanup(func() { _ = matcher.Close() })
	seed := func(t *testing.T) routing.CallbackDeferralFixture {
		t.Helper()
		fixture := routing.SeedCallbackDeferralFixture(t, ctx)
		grantDeferralFixture(t, ctx, fixture)
		if fixture.DueAt.Sub(fixture.DeferredAt) != time.Minute {
			t.Fatal("worker fixture shortened the original deferral interval")
		}
		return fixture
	}
	var head, cancelled routing.CallbackDeferralFixture
	if !t.Run("RetiredHead", func(t *testing.T) { head = seed(t) }) {
		return
	}
	canceller := openDeferralLogin(t, deferralCancelRole, "V2_CALLBACK_DEFERRAL_CANCEL_PASSWORD")
	mutator := openDeferralLogin(t, deferralMutateRole, "V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD")
	var cancelledAt time.Time
	if !t.Run("EarlyCancellation", func(t *testing.T) {
		cancelled = seed(t)
		var outcome, state string
		var revision int64
		if err := canceller.QueryRowContext(ctx, deferralApplySQL, cancelled.Tenant, cancelled.Task, cancelled.DeferredRevision,
			cancelled.DueAt, "cancel").Scan(&outcome, &state, &revision, &cancelledAt); err != nil || outcome != "stored" ||
			state != "callback_cancelled" || revision != cancelled.DeferredRevision+1 || !cancelledAt.Before(cancelled.DueAt) {
			t.Fatalf("real early cancellation did not preserve its prior due receipt: %v", err)
		}
	}) {
		return
	}
	// Each completed child disables its own binding. The database continues to
	// enforce that only the final fixture can have a live voice binding.
	main := seed(t)
	if !head.DueAt.Before(cancelled.DueAt) || !cancelled.DueAt.Before(main.DueAt) ||
		head.Tenant == main.Tenant || head.Tenant == cancelled.Tenant || main.Tenant == cancelled.Tenant {
		t.Fatal("worker did not get three genuine independent deferrals with ordered due keys")
	}
	store := routing.NewWithMatcher(main.RouterDB, matcher)
	before, err := store.Next(ctx, main.Tenant, main.Agent)
	if err != nil || before.Work == nil || before.Work.ID != main.Ordinary || before.CallbackOffer != nil {
		t.Fatalf("real Redis matched the deferred callback before its due time: %v", err)
	}
	if _, err := store.Transition(ctx, main.Tenant, main.Agent, main.Ordinary, "decline", before.Work.Revision); err != nil {
		t.Fatal(err)
	}
	key := main.Tenant
	fmt.Printf("CALLBACK_DEFERRAL_REAL_READY %s\n", key)
	waitDeferralWorkerControl(t, ctx, "before-killed", key)
	for _, fixture := range []routing.CallbackDeferralFixture{head, main} {
		var held bool
		err := main.Owner.QueryRowContext(ctx, `SELECT clock_timestamp()<d.due_at AND d.due_at=$4 AND d.revision=$3
			AND i.state='callback_deferred' AND i.revision=d.revision AND i.enqueued_at=$5
			AND NOT EXISTS(SELECT FROM v2_voice.callback_deferral_pilot_transitions h WHERE (h.tenant_id,h.interaction_id)=($1,$2))
			FROM v2_voice.callback_deferral_pilot_outstanding d JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(d.tenant_id,d.interaction_id)
			WHERE (d.tenant_id,d.interaction_id)=($1,$2)`, fixture.Tenant, fixture.Task, fixture.DeferredRevision, fixture.DueAt,
			fixture.OriginalRank).Scan(&held)
		if err != nil || !held {
			t.Fatalf("first process termination did not leave the still pre-due row unchanged: %v", err)
		}
	}
	fmt.Printf("CALLBACK_DEFERRAL_REAL_BEFORE_DUE_VERIFIED %s\n", key)
	waitForDatabaseDue(t, ctx, main.Owner, main.DueAt)
	fence, err := main.Owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fence.Rollback()
	var blocker int
	if err := fence.QueryRowContext(ctx, `SELECT pg_backend_pid() FROM
		pg_advisory_xact_lock(hashtextextended($1::uuid::text,963634))`, head.Tenant).Scan(&blocker); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("CALLBACK_DEFERRAL_REAL_DUE %s\n", key)
	awaitDeferralWorkerState(t, ctx, "the running worker to encounter the independently locked head", func() (bool, error) {
		var blocked bool
		err := main.Owner.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE usename=$1
			AND (wait_event_type,wait_event)=('Lock','advisory') AND $2::int=ANY(pg_blocking_pids(pid)))`, deferralMutateRole, blocker).Scan(&blocked)
		return blocked, err
	})
	mainTime := awaitDeferralWorkerResume(t, ctx, main)
	var stillHead bool
	if err := main.Owner.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_voice.callback_deferral_pilot_outstanding
		WHERE (tenant_id,interaction_id,revision,due_at)=($1,$2,$3,$4))`, head.Tenant, head.Task, head.DeferredRevision,
		head.DueAt).Scan(&stillHead); err != nil || !stillHead {
		t.Fatalf("blocked original head was removed before the later key committed: %v", err)
	}
	fmt.Printf("CALLBACK_DEFERRAL_REAL_COMMITTED %s\n", key)
	waitDeferralWorkerControl(t, ctx, "committed-killed", key)
	if err := fence.Commit(); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("CALLBACK_DEFERRAL_REAL_RESTART %s\n", key)
	waitDeferralWorkerControl(t, ctx, "restarted-swept", key)
	observed, err := countDeferralWorkerHead(ctx, main.Owner, head)
	if err != nil || observed != 1 {
		t.Fatalf("the third process altered the retired original head, count=%d: %v", observed, err)
	}
	if afterRestart := awaitDeferralWorkerResume(t, ctx, main); !afterRestart.Equal(mainTime) {
		t.Fatal("the fresh worker duplicated or moved the prior committed resume")
	}
	if _, err := store.SetAvailable(ctx, main.Tenant, main.Agent, true); err != nil {
		t.Fatal(err)
	}
	next, err := store.Next(ctx, main.Tenant, main.Agent)
	if err != nil || next.CallbackOffer == nil || next.CallbackOffer.ID != main.Task || next.Work != nil {
		t.Fatalf("the real Redis matcher did not select the resumed original queue rank: %v", err)
	}
	assertDeferralApply(t, ctx, mutator, main, "resume", "replayed", "callback_waiting", mainTime)
	assertDeferralApply(t, ctx, canceller, main, "cancel", "conflict", "", time.Time{})
	assertDeferralApply(t, ctx, mutator, cancelled, "resume", "conflict", "", time.Time{})
	main.CheckOriginalReplay(t)
	after, err := store.Next(ctx, main.Tenant, main.Agent)
	if err != nil || after.CallbackOffer == nil || after.CallbackOffer.ID != next.CallbackOffer.ID ||
		after.CallbackOffer.Revision != next.CallbackOffer.Revision {
		t.Fatalf("historical operations changed the newer real Redis offer: %v", err)
	}
	var exactCancellation bool
	if err := main.Owner.QueryRowContext(ctx, `SELECT i.state='callback_cancelled' AND i.revision=$3 AND i.enqueued_at=$4
		AND (SELECT count(*) FROM v2_voice.callback_deferral_pilot_transitions h WHERE (h.tenant_id,h.interaction_id)=(i.tenant_id,i.id))=1
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.occurred_at,o.event_kind)
			=(i.tenant_id,i.id,i.revision,$5,'interaction.callback_deferred_cancelled'))=1
		AND NOT EXISTS(SELECT FROM v2_voice.callback_deferral_pilot_outstanding d WHERE (d.tenant_id,d.interaction_id)=(i.tenant_id,i.id))
		FROM v2_routing.interactions i WHERE (i.tenant_id,i.id)=($1,$2)`, cancelled.Tenant, cancelled.Task, cancelled.DeferredRevision+1,
		cancelled.OriginalRank, cancelledAt).Scan(&exactCancellation); err != nil || !exactCancellation {
		t.Fatalf("worker restart changed the exact committed early cancellation: %v", err)
	}
	fmt.Printf("CALLBACK_DEFERRAL_REAL_WORKER_VERIFIED %s\n", key)
}

func countDeferralWorkerHead(ctx context.Context, db *sql.DB, head routing.CallbackDeferralFixture) (int, error) {
	var count int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_deferral_pilot_outstanding d
		JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(d.tenant_id,d.binding,d.queue_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.revision)=(d.tenant_id,d.interaction_id,d.revision)
		WHERE (d.tenant_id,d.interaction_id,d.revision,d.due_at,i.state,i.enqueued_at)=($1,$2,$3,$4,'callback_deferred',$5)
		AND NOT b.enabled AND NOT EXISTS(SELECT FROM v2_voice.callback_deferral_pilot_transitions h
			WHERE (h.tenant_id,h.interaction_id)=(d.tenant_id,d.interaction_id))`, head.Tenant, head.Task, head.DeferredRevision,
		head.DueAt, head.OriginalRank).Scan(&count)
	return count, err
}

func waitDeferralWorkerControl(t *testing.T, ctx context.Context, name, key string) {
	t.Helper()
	var waitCancel context.CancelFunc
	ctx, waitCancel = context.WithTimeout(ctx, 12*time.Second)
	defer waitCancel()
	path := filepath.Join(deferralWorkerControl, name)
	waitDeferralFile(t, ctx, path)
	if content, err := os.ReadFile(path); err != nil || string(content) != key {
		t.Fatal("process termination barrier did not match this disposable qualification")
	}
}

func awaitDeferralWorkerResume(t *testing.T, ctx context.Context, fixture routing.CallbackDeferralFixture) time.Time {
	t.Helper()
	var resumed time.Time
	awaitDeferralWorkerState(t, ctx, "one exact committed resume and preserved rank", func() (bool, error) {
		var exact bool
		err := fixture.Owner.QueryRowContext(ctx, `SELECT h.occurred_at,h.due_at=$4 AND h.scheduled_seconds=60
			AND i.revision=$3::bigint+1 AND (i.state,h.interaction_state)=('callback_waiting','callback_waiting')
			AND i.enqueued_at=$5 AND h.original_enqueued_at=$5
			AND i.callback_source_id=$6 AND h.source_task=$6 AND i.queue_id=$7 AND h.occurred_at>=h.due_at
			AND (SELECT count(*) FROM v2_voice.callback_deferral_pilot_transitions x WHERE (x.tenant_id,x.interaction_id)=(i.tenant_id,i.id))=1
			AND (SELECT count(*) FROM v2_routing.outbox e WHERE (e.tenant_id,e.interaction_id,e.revision,e.occurred_at,e.event_kind)
				=(i.tenant_id,i.id,i.revision,h.occurred_at,'interaction.callback_resumed'))=1
			AND (SELECT count(*) FROM v2_routing.outbox e WHERE (e.tenant_id,e.interaction_id,e.event_kind)
				=(i.tenant_id,i.id,'interaction.callback_resumed'))=1
			AND NOT EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_outstanding d WHERE (d.tenant_id,d.interaction_id)=(i.tenant_id,i.id))
			FROM v2_routing.interactions i JOIN v2_voice.callback_deferral_pilot_transitions h
			ON (h.tenant_id,h.interaction_id,h.revision)=(i.tenant_id,i.id,i.revision)
			WHERE (i.tenant_id,i.id,h.deferred_revision,h.action)=($1,$2,$3,'resume')`, fixture.Tenant, fixture.Task,
			fixture.DeferredRevision, fixture.DueAt, fixture.OriginalRank, fixture.Source, fixture.Queue).Scan(&resumed, &exact)
		if err == sql.ErrNoRows {
			return false, nil
		}
		return exact, err
	})
	return resumed
}

func awaitDeferralWorkerState(t *testing.T, ctx context.Context, stage string, check func() (bool, error)) {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		ok, err := check()
		if err != nil || ok {
			if err != nil {
				t.Fatalf("could not verify %s: %v", stage, err)
			}
			return
		}
		select {
		case <-deadline.Done():
			t.Fatalf("did not observe %s: %v", stage, deadline.Err())
		case <-tick.C:
		}
	}
}
