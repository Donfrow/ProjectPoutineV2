package routing_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
)

func TestIntakeRecovery(t *testing.T) {
	if os.Getenv("V2_TASKROUTER_QA") == "" {
		t.Skip("run node deploy/local/Test-TaskRouter.cjs")
	}
	if len(os.Getenv("V2_TASKROUTER_QA")) != 64 || os.Getenv("POSTGRES_DB") != "ppv2_taskrouter_qa" {
		t.Fatal("requires disposable taskrouter QA database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(role string) *sql.DB {
		db, err := sql.Open("pgx", "host=/var/run/postgresql dbname=ppv2_taskrouter_qa user="+role+" sslmode=disable")
		must(err)
		t.Cleanup(func() { db.Close() })
		return db
	}
	owner, work := open("postgres"), open("v2_routing")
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
	run("GRANT INSERT ON v2_routing.outbox TO v2_routing")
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
