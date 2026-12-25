package main

import (
	"fmt"
	"testing"
	"time"
)

// BWP-1/2. Real gateway, worker process, projection and restricted grants.
func testWorkerPool(t *testing.T, f coreFixture) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var id, interaction string
	check(f.db.QueryRowContext(ctx, `INSERT INTO v2_history.events
 (tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
 VALUES($1,gen_random_uuid(),gen_random_uuid(),42,'interaction.completed',clock_timestamp(),decode(repeat('00',32),'hex'),9001)
 RETURNING event_id,interaction_id`, f.tenant).Scan(&id, &interaction))
	defer func() {
		_, err := f.db.ExecContext(ctx, "DELETE FROM v2_history.events WHERE tenant_id=$1 AND event_id=$2", f.tenant, id)
		check(err)
		_, err = f.db.ExecContext(ctx, "DELETE FROM v2_worker.jobs WHERE tenant_id=$1 AND id=$2", f.tenant, id)
		check(err)
	}()
	f.call(f.member, "admin/jobs", "", 403, nil)
	var list workerList
	for deadline := time.Now().Add(8 * time.Second); ; {
		f.call(f.admin, "admin/jobs", "", 200, &list)
		if len(list.Jobs) == 1 && list.Jobs[0].State == "done" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("completion did not reach worker sink")
		}
		time.Sleep(100 * time.Millisecond)
	}
	job := list.Jobs[0]
	if job.ID != id || job.InteractionID != interaction || job.Attempts != 1 {
		t.Fatal("wrong completion identity")
	}
	f.call(f.foreign, "admin/jobs", "", 200, &list)
	if len(list.Jobs) != 0 {
		t.Fatal("worker inspection leaked a different tenant")
	}
	retry := "admin/jobs/" + id + "/retry"
	data := fmt.Sprintf(`{"revision":%d}`, job.Revision)
	f.call(f.foreign, retry, data, 404, nil)
	f.call(f.member, retry, data, 403, nil)
	f.call(f.admin, retry, data, 409, nil)

	// Keep synthetic loss isolated from the live poller. Force expiry after the
	// receiver commits, then require a new delivery attempt with a single effect.
	tx, err := f.db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	exec := func(q string, args ...any) { t.Helper(); _, err := tx.ExecContext(ctx, q, args...); check(err) }
	exec("SELECT set_config('app.current_tenant',$1,true)", f.tenant)
	exec("SET LOCAL ROLE v2_worker_pool")
	exec("SELECT v2_worker.stage()")
	exec("RESET ROLE")
	var count int
	check(tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_worker.jobs WHERE tenant_id=$1 AND id=$2", f.tenant, id).Scan(&count))
	if count != 1 {
		t.Fatal("replayed completion duplicated a job")
	}
	exec("DELETE FROM v2_worker.jobs WHERE tenant_id=$1 AND id=$2", f.tenant, id)
	exec("SET LOCAL ROLE v2_worker_pool")
	exec("SELECT v2_worker.stage()")
	claim := func(n int) {
		t.Helper()
		var got string
		var attempt int
		check(tx.QueryRowContext(ctx, "SELECT job_id,attempt FROM v2_worker.claim(1)").Scan(&got, &attempt))
		if got != id || attempt != n {
			t.Fatalf("expected attempt %d got %d", n, attempt)
		}
	}
	result := func(want bool, q string, args ...any) {
		t.Helper()
		var got bool
		check(tx.QueryRowContext(ctx, q, args...).Scan(&got))
		if got != want {
			t.Fatalf("worker state transition %q returned %t", q, got)
		}
	}
	claim(1)
	result(true, "SELECT v2_worker.receive($1,1)", id)
	// Drop the acknowledgment after the receiver's transaction commits.
	// The still-leased job cannot be claimed by the real poller during
	// the handoff to the replacement transaction.
	check(tx.Commit())
	tx, err = f.db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	exec("SELECT set_config('app.current_tenant',$1,true)", f.tenant)
	forceDue := func() {
		exec("RESET ROLE")
		exec("UPDATE v2_worker.jobs SET due_at=clock_timestamp()-interval '1 second' WHERE tenant_id=$1 AND id=$2", f.tenant, id)
		exec("SET LOCAL ROLE v2_worker_pool")
	}
	forceDue()
	claim(2)
	result(false, "SELECT v2_worker.settle($1,1,'done')", id)
	result(true, "SELECT v2_worker.receive($1,2)", id)
	result(true, "SELECT v2_worker.settle($1,2,'done')", id)
	exec("RESET ROLE")
	check(tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_worker.receipts WHERE tenant_id=$1 AND id=$2", f.tenant, id).Scan(&count))
	if count != 1 {
		t.Fatal("duplicate receiver effects")
	}
	exec("DELETE FROM v2_worker.jobs WHERE tenant_id=$1 AND id=$2", f.tenant, id)
	exec("SET LOCAL ROLE v2_worker_pool")
	exec("SELECT v2_worker.stage()")
	for n := 1; n <= 5; n++ {
		claim(n)
		result(true, "SELECT v2_worker.settle($1,$2,'unconfirmed')", id, n)
		if n < 5 {
			forceDue()
		}
	}
	exec("RESET ROLE")
	var revision int64
	check(tx.QueryRowContext(ctx, "SELECT revision FROM v2_worker.jobs WHERE tenant_id=$1 AND id=$2 AND state='failed'", f.tenant, id).Scan(&revision))
	check(tx.Commit())
	f.call(f.admin, retry, fmt.Sprintf(`{"revision":%d}`, revision-1), 409, nil)
	replay := fmt.Sprintf(`{"revision":%d}`, revision)
	f.call(f.admin, retry, replay, 200, nil)
	f.call(f.admin, retry, replay, 409, nil)
	// INV-5. Exercise the bootstrap-only purge without suspending the test
	// tenant beyond the transaction or removing other services' data.
	tx, err = f.db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	exec("UPDATE v2_identity.tenants SET active=false WHERE id=$1", f.tenant)
	exec("SELECT set_config('app.current_tenant',$1,true)", f.tenant)
	exec("SAVEPOINT retained")
	if _, err := tx.ExecContext(ctx, "SELECT v2_worker.purge_tenant($1)", f.tenant); err == nil {
		t.Fatal("purge erased deduplication with replayable completions")
	}
	exec("ROLLBACK TO SAVEPOINT retained")
	exec("DELETE FROM v2_history.events WHERE tenant_id=$1 AND event_id=$2", f.tenant, id)
	exec("SELECT v2_worker.purge_tenant($1)", f.tenant)
	for _, table := range []string{"jobs", "attempts", "receipts", "replays"} {
		check(tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_worker."+table+" WHERE tenant_id=$1", f.tenant).Scan(&count))
		if count != 0 {
			t.Fatalf("worker purge left tenant data in %s", table)
		}
	}
	check(tx.Rollback())
	t.Log("BWP-1/2 automatic delivery, isolation, replay, lost ACK, stale lease and dead-letter retry passed")
}
