//go:build connectorlab && workbench

package main

import (
	"context"
	"database/sql"

	"projectpoutinev2/internal/routing"
)

// Synthetic outcomes live only in the single-tenant Workbench. They never
// create native claims, SIP receipts, or evidence for a physical installation.
const benchJournal = `CREATE TABLE IF NOT EXISTS v2_voice.bench_callback_steps(
 tenant_id uuid NOT NULL, task uuid NOT NULL, revision bigint NOT NULL,
 action text NOT NULL, agent uuid NOT NULL, at_time timestamptz NOT NULL DEFAULT clock_timestamp(),
 due timestamptz, PRIMARY KEY(tenant_id, task, revision),
 FOREIGN KEY (tenant_id,task) REFERENCES v2_routing.interactions(tenant_id,id))`

const benchResume = `WITH ready AS (
 SELECT i.id FROM v2_routing.interactions i JOIN v2_voice.bench_callback_steps s
 ON (s.tenant_id,s.task,s.revision)=(i.tenant_id,i.id,i.revision)
 WHERE i.tenant_id=$1 AND i.state='callback_deferred' AND s.due<=statement_timestamp()
 ORDER BY s.due,i.id LIMIT 64 FOR UPDATE OF i SKIP LOCKED
) UPDATE v2_routing.interactions i SET state='callback_waiting',revision=i.revision+1
FROM ready WHERE i.tenant_id=$1 AND i.id=ready.id`

func benchLife(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, tenant, task string) (benchDelivery, error) {
	var d benchDelivery
	err := db.QueryRowContext(ctx, `SELECT i.state,i.revision,i.enqueued_at,coalesce(s.action,''),s.due,
 (SELECT count(*) FROM v2_voice.bench_callback_steps WHERE tenant_id=i.tenant_id AND task=i.id AND action IN ('noanswer','later','unanswered')),
 (SELECT count(*) FROM v2_voice.bench_callback_steps WHERE tenant_id=i.tenant_id AND task=i.id AND action='fault')
 FROM v2_routing.interactions i LEFT JOIN v2_voice.bench_callback_steps s ON
 (s.tenant_id,s.task,s.revision)=(i.tenant_id,i.id,i.revision)
 WHERE i.tenant_id=$1 AND i.id=$2`, tenant, task).Scan(&d.State, &d.Revision, &d.RankTime, &d.Outcome, &d.Due, &d.Attempts, &d.Faults)
	return d, err
}

func benchTransition(ctx context.Context, db *sql.DB, t labTenant, id, action string, revision int64) (benchDelivery, error) {
	return routing.InTenant(ctx, db, t.ID, func(tx *sql.Tx) (benchDelivery, error) {
		var zero benchDelivery
		w := cbWriter{ctx: ctx, tx: tx}
		task := w.id(`SELECT q.callback_task FROM v2_voice.callback_requests q
    JOIN v2_voice.bindings b ON b.tenant_id=q.tenant_id AND b.generation=q.binding AND b.queue_id=q.queue_id
    JOIN v2_routing.queue_members m ON m.tenant_id=q.tenant_id AND m.queue_id=q.queue_id
    WHERE q.tenant_id=$1 AND q.id=$2 AND q.booking_admitted_at IS NOT NULL AND q.booking_cancelled_at IS NULL
    AND b.enabled AND b.local_callback_offers AND q.recipient_kind='local_fixture' AND m.agent_id=$3`, t.ID, id, t.Station)
		if w.err != nil {
			return zero, w.err
		}
		d, err := benchLife(ctx, tx, t.ID, task)
		if err != nil {
			return zero, err
		}
		if d.Revision == revision+1 && d.Outcome == action {
			return d, nil
		}
		state, delay := d.transition(action)
		if d.Revision != revision || state == "" {
			return zero, cbInvalid
		}
		w.id(`UPDATE v2_routing.interactions SET state=$5,revision=revision+1,offer_expires_at=NULL,
     assigned_agent_id=CASE WHEN $5 IN ('callback_exhausted','callback_platform_exhausted','callback_deferred') THEN NULL ELSE assigned_agent_id END
     WHERE tenant_id=$1 AND id=$2 AND assigned_agent_id=$3 AND revision=$4 AND work_kind='callback'
     AND (offer_expires_at IS NULL OR offer_expires_at>clock_timestamp()) RETURNING id`, t.ID, task, t.Station, revision, state)
		w.exec(`INSERT INTO v2_voice.bench_callback_steps(tenant_id,task,revision,agent,action,due)
    VALUES($1,$2,$3,$4,$5,clock_timestamp()+nullif($6::int,0)*interval '1 second')`, t.ID, task, revision+1, t.Station, action, delay)
		if w.err != nil {
			return zero, w.err
		}
		return benchLife(ctx, tx, t.ID, task)
	})
}
