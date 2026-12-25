package routing_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
)

func intakeQA(t *testing.T, role string) *sql.DB {
	t.Helper()
	if os.Getenv("V2_TASKROUTER_QA") == "" {
		t.Skip("run node deploy/local/Test-TaskRouter.cjs")
	}
	if len(os.Getenv("V2_TASKROUTER_QA")) != 64 || os.Getenv("POSTGRES_DB") != "ppv2_taskrouter_qa" {
		t.Fatal("requires disposable taskrouter QA database")
	}
	db, err := sql.Open("pgx", "host=/var/run/postgresql dbname=ppv2_taskrouter_qa user="+role+" sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var bypass bool
	err = db.QueryRowContext(t.Context(), `SELECT rolsuper OR rolbypassrls FROM pg_roles
 WHERE rolname=current_user AND rolname=$1`, role).Scan(&bypass)
	if err != nil || bypass != (role == "postgres") {
		t.Fatalf("unexpected database identity for %s: %v", role, err)
	}
	return db
}

func TestIntakeRecovery(t *testing.T) {
	owner, work := intakeQA(t, "postgres"), intakeQA(t, "v2_routing")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store := routing.New(work)
	run := func(query string, args ...any) {
		t.Helper()
		_, err := owner.ExecContext(ctx, query, args...)
		must(err)
	}
	var tenant, other, queue string
	must(owner.QueryRowContext(ctx, "SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid()").Scan(&tenant, &other, &queue))
	run(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest)
 VALUES($1,'intake-qa','QA',decode('00','hex')),($2,'intake-other','Other',decode('00','hex'))`, tenant, other)
	run(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES($1,$2,'QA')`, tenant, queue)
	for _, key := range []string{"chat:123", "VOICE:123", "sms:123", "callback:123", "mailbox:123", "voicemail:123", "customapi:123", "whatsapp:123"} {
		if _, err := store.CreateTask(ctx, tenant, queue, key, "Synthetic"); !errors.Is(err, routing.ErrConflict) {
			t.Fatal("reserved intake key accepted")
		}
	}
	if _, err := store.CreateTask(ctx, other, queue, "test", "Synthetic"); !errors.Is(err, routing.ErrNotFound) {
		t.Fatal("foreign queue accepted")
	}

	// Interrupt only the downstream outbox insert, after the live task insert.
	run("REVOKE INSERT ON v2_routing.outbox FROM v2_routing")
	first, err := store.CreateTask(ctx, tenant, queue, "test", "Synthetic")
	must(err)
	if first.State != "received" || first.ID == "" || first.EventID == "" {
		t.Fatalf("missing receipt %+v", first)
	}
	var backoff bool
	must(owner.QueryRowContext(ctx, `SELECT dispatch_after>=received_at+interval '30 seconds'
 AND NOT EXISTS(SELECT FROM v2_routing.interactions WHERE tenant_id=$1)
 FROM v2_routing.intake_outbox WHERE tenant_id=$1 AND id=$2`, tenant, first.ID).Scan(&backoff))
	if !backoff {
		t.Fatal("missing retry delay or partial task survived")
	}
	run("GRANT INSERT(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_routing")
	retry, err := store.CreateTask(ctx, tenant, queue, "test", "Synthetic")
	must(err)
	if retry.ID != first.ID || retry.EventID != first.EventID || retry.State != "received" {
		t.Fatal("replay bypassed retry delay")
	}
	if _, err := store.CreateTask(ctx, tenant, queue, "test", "Different"); !errors.Is(err, routing.ErrConflict) {
		t.Fatal("conflicting duplicate accepted")
	}
	if _, err := store.Intake(ctx, other, first.ID); !errors.Is(err, routing.ErrNotFound) {
		t.Fatal("cross-tenant receipt exposed")
	}
	visible, err := routing.InTenant(ctx, work, other, func(tx *sql.Tx) (bool, error) {
		var visible bool
		err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM v2_routing.intake_outbox WHERE id=$1)", first.ID).Scan(&visible)
		return visible, err
	})
	must(err)
	if visible {
		t.Fatal("receipt escaped RLS")
	}
	suspend := func(id string) bool {
		changed, err := routing.InTenant(ctx, owner, id, func(tx *sql.Tx) (bool, error) {
			if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE v2_operator"); err != nil {
				return false, err
			}
			var changed bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_identity.lifecycle_step($1,0,'suspend'))`, id).Scan(&changed)
			return changed, err
		})
		must(err)
		return changed
	}
	if suspend(tenant) || !suspend(other) {
		t.Fatal("pending receipt suspension guard failed")
	}
	if _, err := store.Enqueue(ctx, tenant, queue, "test", "Synthetic"); err == nil {
		t.Fatal("legacy writer bypassed reserved receipt")
	}
	second, err := store.CreateTask(ctx, tenant, queue, "second", "Next")
	must(err)
	if second.State != "received" {
		t.Fatal("new receipt overtook backoff")
	}
	unrelated, err := store.CreateQueue(ctx, tenant, "Unblocked")
	must(err)
	otherTask, err := store.CreateTask(ctx, tenant, unrelated.ID, "unrelated", "Other queue")
	must(err)
	if otherTask.State != "pending" {
		t.Fatal("backoff blocked an unrelated queue")
	}

	// Simulate elapsed wall time, then run independent relays with no client retry.
	run(`UPDATE v2_routing.intake_outbox SET dispatch_after=clock_timestamp() WHERE tenant_id=$1 AND delivered_at IS NULL`, tenant)
	workers, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { stop(); wg.Wait() }()
	for range 2 {
		wg.Go(func() { routing.New(work).RelayIntake(workers) })
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		receipt, err := store.Intake(ctx, tenant, second.ID)
		must(err)
		if receipt.State == "pending" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("relays did not recover")
		}
		time.Sleep(30 * time.Millisecond)
	}
	stop()
	wg.Wait()
	var ordered bool
	must(owner.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1)=3 AND
 (SELECT enqueued_at FROM v2_routing.interactions WHERE id=$2)<(SELECT enqueued_at FROM v2_routing.interactions WHERE id=$3)`, tenant, first.ID, second.ID).Scan(&ordered))
	if !ordered {
		t.Fatal("duplicate or reordered delivery")
	}

	legacy, err := store.Enqueue(ctx, tenant, queue, "legacy", "Earlier")
	must(err)
	prior, err := store.CreateTask(ctx, tenant, queue, "legacy", "Earlier")
	must(err)
	if prior.ID != legacy.ID || prior.State != "pending" {
		t.Fatal("legacy ID changed")
	}
	type response struct {
		receipt routing.IntakeReceipt
		err     error
	}
	results := make(chan response, 8)
	for range 8 {
		go func() {
			receipt, err := store.CreateTask(ctx, tenant, queue, "parallel", "Duplicate")
			results <- response{receipt, err}
		}()
	}
	var initial routing.IntakeReceipt
	for i := range 8 {
		res := <-results
		must(res.err)
		if i == 0 {
			initial = res.receipt
		}
		if res.receipt.ID != initial.ID || res.receipt.EventID != initial.EventID {
			t.Fatal("concurrent duplicate split identity")
		}
	}
	final, err := store.CreateTask(ctx, tenant, queue, "parallel", "Duplicate")
	must(err)
	if final.ID != initial.ID || final.State != "pending" {
		t.Fatal("concurrent receipt did not converge")
	}
	t.Log("durable intake, atomic retry, duplicate prevention, lifecycle and tenant isolation passed")
}

// INT-4, EVT-3, INV-3: test the actual roles after both migrations. Only the
// relay can mark a fresh receipt, and the marker cannot be cleared or replaced.
func TestIntakeHistoryGrants(t *testing.T) {
	ctx := t.Context()
	owner, work := intakeQA(t, "postgres"), intakeQA(t, "v2_routing")
	relay, projector := intakeQA(t, "v2_event_relay"), intakeQA(t, "v2_event_projector")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var tenant, other string
	must(owner.QueryRowContext(ctx, "SELECT gen_random_uuid(),gen_random_uuid()").Scan(&tenant, &other))
	_, err := owner.ExecContext(ctx, `INSERT INTO v2_identity.tenants(id,slug,name,provision_digest)
 VALUES($1,'history-grants','QA',decode('00','hex')),($2,'history-foreign','QA',decode('00','hex'))`, tenant, other)
	must(err)
	store := routing.New(work)
	queue, err := store.CreateQueue(ctx, tenant, "History")
	must(err)
	legacy, err := store.Enqueue(ctx, tenant, queue.ID, "legacy", "Existing")
	must(err)
	adopted, err := store.CreateTask(ctx, tenant, queue.ID, "legacy", "Existing")
	must(err)
	// The old writer omits the publication flag. A retry after upgrade must
	// still hand off this receipt without synthesizing a new observation.
	priorID, err := routing.InTenant(ctx, work, tenant, func(tx *sql.Tx) (string, error) {
		var id string
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_routing.intake_outbox(tenant_id,queue_id,external_id,subject)
 VALUES($1,$2,'prior','Earlier') RETURNING event_id`, tenant, queue.ID).Scan(&id)
		return id, err
	})
	must(err)
	prior, err := store.CreateTask(ctx, tenant, queue.ID, "prior", "Earlier")
	must(err)
	if prior.EventID != priorID || prior.State != "pending" {
		t.Fatal("pre-upgrade receipt did not retain its identity and drain")
	}
	fresh, err := store.CreateTask(ctx, tenant, queue.ID, "private-key", "Private subject")
	must(err)
	replay, err := store.CreateTask(ctx, tenant, queue.ID, "private-key", "Private subject")
	must(err)
	if legacy.ID != adopted.ID || fresh.State != "pending" || fresh.EventID != replay.EventID {
		t.Fatal("intake identity changed")
	}

	// Always roll back probes, including simulated ACKs, so real workers can
	// later recover every delivery from this same disposable database.
	probe := func(db *sql.DB, scope string) *sql.Tx {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		must(err)
		t.Cleanup(func() { tx.Rollback() })
		_, err = tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, scope)
		must(err)
		return tx
	}
	denied := func(db *sql.DB, code, query string, args ...any) {
		t.Helper()
		tx := probe(db, tenant)
		defer tx.Rollback()
		_, err := tx.ExecContext(ctx, query, args...)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("expected SQLSTATE %s for %s, got %v", code, query, err)
		}
	}
	const mark = `UPDATE v2_routing.intake_outbox SET history_sequence=$1 WHERE event_id=$2`
	denied(owner, "23514", mark, 1, adopted.EventID)
	denied(owner, "23514", mark, 0, fresh.EventID)
	denied(work, "42501", mark, 1, fresh.EventID)
	denied(work, "42501", `INSERT INTO v2_routing.intake_outbox(tenant_id,queue_id,external_id,subject,history_required,history_sequence)
 VALUES($1,$2,'preset','QA',true,1)`, tenant, queue.ID)
	denied(work, "42501", `INSERT INTO v2_routing.intake_outbox(tenant_id,queue_id,external_id,subject,event_id)
 VALUES($1,$2,'spoof','QA',gen_random_uuid())`, tenant, queue.ID)
	denied(work, "42501", `UPDATE v2_routing.intake_outbox SET history_required=false`)
	// The broker deduplicates across the entire stream. A lifecycle producer
	// must not be able to reuse the ID assigned to a receipt.
	denied(work, "42501", `INSERT INTO v2_routing.outbox(tenant_id,id,interaction_id,revision,event_kind)
 VALUES($1,$2,$3,2,'offer.created')`, tenant, fresh.EventID, fresh.ID)
	const spoof = `INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind) VALUES($1,$2,$3,$4)`
	denied(work, "23514", spoof, tenant, fresh.ID, 0, "interaction.enqueued")
	denied(work, "23514", spoof, tenant, fresh.ID, 2, "task.received")
	denied(projector, "42501", "SELECT event_id FROM v2_routing.intake_outbox")
	denied(relay, "42501", "SELECT subject FROM v2_routing.intake_outbox")
	denied(relay, "42501", "SELECT external_id FROM v2_routing.intake_outbox")
	denied(relay, "42501", "UPDATE v2_routing.intake_outbox SET dispatch_after=now()")
	denied(relay, "42501", mark, nil, fresh.EventID)
	denied(relay, "42501", mark, 0, fresh.EventID)

	check := func(tx *sql.Tx, sequence any, event string, want int64) {
		t.Helper()
		res, err := tx.ExecContext(ctx, mark, sequence, event)
		must(err)
		rows, err := res.RowsAffected()
		must(err)
		if rows != want {
			t.Fatalf("marker update affected %d rows, expected %d", rows, want)
		}
	}
	foreign := probe(relay, other)
	var visible bool
	must(foreign.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_routing.intake_outbox WHERE id=$1)`, fresh.ID).Scan(&visible))
	if visible {
		t.Fatal("relay read a foreign receipt")
	}
	check(foreign, 1, fresh.EventID, 0)
	must(foreign.Rollback())
	local := probe(relay, tenant)
	check(local, 1, adopted.EventID, 0)
	check(local, 1, fresh.EventID, 1)
	check(local, 2, fresh.EventID, 0)
	check(local, nil, fresh.EventID, 0)
	must(local.Rollback())
	var eligible bool
	must(owner.QueryRowContext(ctx, `SELECT count(*)=3 AND bool_and(history_required=(event_id=$2) AND history_sequence IS NULL)
 FROM v2_routing.intake_outbox WHERE tenant_id=$1`, tenant, fresh.EventID).Scan(&eligible))
	if !eligible {
		t.Fatal("unexpected receipt opt-in or marker survived rollback")
	}
}
