package history_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/routing"
)

// INT-4, INT-5, EVT-3: interrupt publication without blocking Router handoff.
func TestIntakeHistoryRelay(t *testing.T) {
	if os.Getenv("V2_TASKROUTER_QA") == "" {
		t.Skip("requires the disposable task router fixture")
	}
	if len(os.Getenv("V2_TASKROUTER_QA")) != 64 || os.Getenv("POSTGRES_DB") != "ppv2_taskrouter_qa" {
		t.Fatal("unexpected database fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(role string) *sql.DB {
		t.Helper()
		db, err := sql.Open("pgx", "host=/var/run/postgresql dbname=ppv2_taskrouter_qa user="+role+" sslmode=disable")
		check(err)
		t.Cleanup(func() { db.Close() })
		var scoped bool
		check(db.QueryRowContext(ctx, `SELECT current_user=$1 AND NOT rolsuper AND NOT rolbypassrls
			FROM pg_roles WHERE rolname=current_user`, role).Scan(&scoped))
		if role != "postgres" && !scoped {
			t.Fatal("unsafe history test role")
		}
		return db
	}
	owner, work := open("postgres"), open("v2_routing")
	sender, projector := open("v2_event_relay"), open("v2_event_projector")
	store := routing.New(work)
	var tenant string
	check(owner.QueryRowContext(ctx, `INSERT INTO v2_identity.tenants(slug,name,provision_digest)
		VALUES ('history-relay-qa','QA',decode('00','hex')) RETURNING id`).Scan(&tenant))
	q, err := store.CreateQueue(ctx, tenant, "Test")
	check(err)

	// The POST process has committed its receipt, then died before handoff.
	receipt, err := routing.InTenant(ctx, work, tenant, func(tx *sql.Tx) (history.Event, error) {
		e := history.Event{TenantID: tenant, Version: 1, Kind: "task.received"}
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_routing.intake_outbox
			(tenant_id,queue_id,external_id,subject,history_required)
			VALUES ($1,$2,'sensitive-key','sensitive-title',true)
			RETURNING id,event_id,received_at`, tenant, q.ID).Scan(&e.InteractionID, &e.EventID, &e.OccurredAt)
		e.OccurredAt = e.OccurredAt.UTC()
		return e, err
	})
	check(err)
	payload, err := json.Marshal(receipt)
	check(err)
	never := func(context.Context, history.Event) (int64, error) {
		t.Fatal("unexpected extra publication")
		return 0, nil
	}
	lost := errors.New("lost receipt acknowledgment")
	ok, err := history.RelayOne(ctx, sender, tenant, func(ctx context.Context, event history.Event) (int64, error) {
		if event != receipt || event.Subject() != "tenant."+tenant+".routing.task.received" || bytes.Contains(payload, []byte("sensitive")) {
			t.Fatal("receipt identity, timestamp, subject or redaction changed")
		}
		if busy, err := history.RelayOne(ctx, sender, tenant, never); err != nil || busy {
			t.Fatal("competing publisher crossed the relay fence", err)
		}
		// A stalled broker cannot hold the intake row or Router fence.
		routed, err := store.CreateTask(ctx, tenant, q.ID, "sensitive-key", "sensitive-title")
		check(err)
		if routed.ID != receipt.InteractionID || routed.State != "pending" {
			t.Fatal("publication blocked concurrent handoff")
		}
		// Simulate clock skew. The predecessor must be enforced independently of time.
		_, err = owner.ExecContext(ctx, `UPDATE v2_routing.outbox SET occurred_at=$3
			WHERE tenant_id=$1 AND interaction_id=$2`, tenant, routed.ID, receipt.OccurredAt.Add(-time.Hour))
		check(err)
		check(history.Project(ctx, projector, event.Subject(), payload, 101))
		return 0, lost
	})
	if ok || !errors.Is(err, lost) {
		t.Fatal("ambiguous publication was not retried", err)
	}

	// A new stream sequence simulates redelivery outside the broker dedup window.
	deliver := func(id, kind string, seq int64) {
		t.Helper()
		ok, err := history.RelayOne(ctx, sender, tenant, func(ctx context.Context, event history.Event) (int64, error) {
			if event.InteractionID != id || event.Kind != kind || (kind == "task.received" && event != receipt) {
				t.Fatal("unstable identity or out-of-order delivery")
			}
			b, err := json.Marshal(event)
			check(err)
			return seq, history.Project(ctx, projector, event.Subject(), b, seq)
		})
		check(err)
		if !ok {
			t.Fatalf("missing %s", kind)
		}
	}
	deliver(receipt.InteractionID, "task.received", 102)
	deliver(receipt.InteractionID, "interaction.enqueued", 103)
	var sequence int64
	check(owner.QueryRowContext(ctx, `SELECT history_sequence FROM v2_routing.intake_outbox
		WHERE tenant_id=$1 AND event_id=$2`, tenant, receipt.EventID).Scan(&sequence))
	if sequence != 102 {
		t.Fatal("wrong receipt acknowledgement recorded")
	}
	events, err := history.Read(ctx, work, tenant)
	check(err)
	if len(events) != 2 || events[0].EventID != receipt.EventID || events[1].Revision != 1 {
		t.Fatal("receipt replay changed chronology")
	}
	for i, invalid := range [][]byte{
		bytes.Replace(payload, []byte(`"revision":0,`), nil, 1),
		bytes.Replace(payload, []byte(`"revision":0`), []byte(`"revision":null`), 1),
		bytes.Replace(payload, []byte(`"revision":0`), []byte(`"revision":1`), 1),
	} {
		check(history.Project(ctx, projector, receipt.Subject(), invalid, int64(104+i)))
	}
	conflict := receipt
	conflict.OccurredAt = conflict.OccurredAt.Add(time.Second)
	changed, err := json.Marshal(conflict)
	check(err)
	check(history.Project(ctx, projector, receipt.Subject(), changed, 107))
	check(history.Project(ctx, projector, "tenant."+tenant+".task.received", payload, 108))
	var valid bool
	check(owner.QueryRowContext(ctx, `SELECT count(*)=5 AND count(*) FILTER (WHERE reason='invalid_envelope')=4
		AND bool_and((stream_sequence=107) = (reason='conflicting_identity'))
		FROM v2_history.quarantine WHERE stream_sequence BETWEEN 101 AND 108`).Scan(&valid))
	if !valid {
		t.Fatal("replay, malformed envelopes or conflicts misclassified")
	}
	legacy, err := store.Enqueue(ctx, tenant, q.ID, "prior", "Legacy")
	check(err)
	_, err = store.CreateTask(ctx, tenant, q.ID, "prior", "Legacy")
	check(err)
	fresh, err := store.CreateTask(ctx, tenant, q.ID, "fresh", "New")
	check(err)
	// An older eligible lifecycle head wins over unrelated new receipts.
	deliver(legacy.ID, "interaction.enqueued", 109)
	// Simulate a concurrent repair committing the marker during a publish.
	// PostgreSQL returns zero affected rows to the stale writer under RLS.
	ok, err = history.RelayOne(ctx, sender, tenant, func(ctx context.Context, event history.Event) (int64, error) {
		if event.EventID != fresh.EventID || event.Kind != "task.received" {
			t.Fatal("expected the new receipt")
		}
		b, err := json.Marshal(event)
		check(err)
		check(history.Project(ctx, projector, event.Subject(), b, 110))
		_, err = owner.ExecContext(ctx, `UPDATE v2_routing.intake_outbox SET history_sequence=110
			WHERE tenant_id=$1 AND event_id=$2`, tenant, fresh.EventID)
		check(err)
		return 111, nil
	})
	if ok || err == nil {
		t.Fatal("stale marker write reported success")
	}
	deliver(fresh.ID, "interaction.enqueued", 112)
	if ok, err := history.RelayOne(ctx, sender, tenant, never); ok || err != nil {
		t.Fatal("unexpected residual work", err)
	}
}
