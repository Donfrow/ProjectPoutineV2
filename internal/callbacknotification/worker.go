package callbacknotification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	qp "projectpoutinev2/internal/queueposition"
	"projectpoutinev2/internal/workflow"
)

// Worker is a tenant-scoped Workflow actor. Only the position read switches
// to the Router role. No identity or callback variable crosses that boundary.
type Worker struct {
	DB       *sql.DB
	Position func(context.Context, *sql.Tx, qp.Request) (qp.Result, error)
}
type lease struct{ tenant, task, token string }
type execution struct {
	intent Intent
	graph  workflow.Graph
	facts  map[string]any
}
type decision struct {
	hasDefaults bool
	hasWeekly   bool
	references  map[string]bool
	lease
	variables map[string]json.RawMessage
	runs      []execution
	now       time.Time
	binding   string
	digests   map[string]string
}

func (w Worker) begin(ctx context.Context, tenant string) (*sql.Tx, error) {
	if !validID(tenant) || w.DB == nil || w.Position == nil {
		return nil, errors.New("invalid alert worker")
	}
	tx, err := w.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL ROLE v2_callback_alert; SET LOCAL lock_timeout='300ms'; SET LOCAL statement_timeout='2s'; SET LOCAL synchronous_commit=on"); err == nil {
		_, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", tenant)
	}
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func (w Worker) claim(ctx context.Context, tenant string) (lease, error) {
	l := lease{tenant: tenant}
	tx, err := w.begin(ctx, tenant)
	if err != nil {
		return l, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `WITH candidate AS (
 SELECT task_id FROM v2_workflow.alert_watches WHERE tenant_id=$1 AND next_check<=statement_timestamp()
 AND (lease IS NULL OR lease_until<=statement_timestamp())
 ORDER BY next_check,task_id LIMIT 1 FOR UPDATE SKIP LOCKED)
 UPDATE v2_workflow.alert_watches w SET lease=gen_random_uuid(),lease_until=clock_timestamp()+interval '15 seconds'
 FROM candidate c WHERE w.tenant_id=$1 AND w.task_id=c.task_id RETURNING w.task_id,w.lease`, tenant).Scan(&l.task, &l.token)
	if err != nil {
		return l, err
	}
	return l, tx.Commit()
}

// Sweep handles a bounded number of callbacks. A failed attempt retains its
// expiring lease. A committed fire is never run again after an ambiguous crash.
func (w Worker) Sweep(ctx context.Context, tenant string, limit int) (int, error) {
	if limit < 1 || limit > 64 {
		return 0, errors.New("invalid alert batch")
	}
	for i := 0; i < limit; i++ {
		l, err := w.claim(ctx, tenant)
		if errors.Is(err, sql.ErrNoRows) {
			return i, nil
		}
		if err != nil {
			return i, err
		}
		if err := w.process(ctx, l); err != nil {
			return i, err
		}
	}
	return limit, nil
}

// An advisory lock alone cannot detect a change committed after our
// repeatable-read snapshot began. FOR SHARE also fences that interval.
func (l lease) lockTask(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE v2_routing"); err != nil {
		return err
	}
	var locked bool
	if err := tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,963634))", l.tenant).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return errors.New("tenant busy")
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT i.id FROM v2_routing.interactions i
 JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task)=(i.tenant_id,i.id)
 JOIN v2_voice.bindings b ON (b.tenant_id,b.generation)=(q.tenant_id,q.binding)
 WHERE i.tenant_id=$1 AND i.id=$2 FOR SHARE OF i,q,b`, l.tenant, l.task).Scan(&id)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "SET LOCAL ROLE v2_callback_alert")
	return err
}

func (w Worker) process(ctx context.Context, l lease) error {
	d := decision{lease: l, digests: map[string]string{}}
	tx, err := w.begin(ctx, l.tenant)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = l.lockTask(ctx, tx); err != nil {
		return err
	}
	var version int64
	var state, binding string
	var scope = Scope{TenantID: l.tenant, TaskID: l.task}
	var terminal, ready bool
	err = tx.QueryRowContext(ctx, `SELECT i.revision,i.state,q.id,q.queue_id,q.binding,
 q.booking_cancelled_at IS NOT NULL OR i.state IN ('callback_completed','callback_cancelled','callback_exhausted','callback_platform_exhausted'),
 q.inbound_ended_at IS NOT NULL AND q.variables_saved AND (q.booked_for IS NULL OR q.booking_admitted_at IS NOT NULL)
 AND b.enabled AND b.local_callback_offers
 FROM v2_workflow.alert_watches w JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task)=(w.tenant_id,w.task_id)
 JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(q.tenant_id,q.binding,q.queue_id)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id)=(w.tenant_id,w.task_id,q.queue_id)
 WHERE w.tenant_id=$1 AND w.task_id=$2 AND w.lease=$3 AND w.lease_until>clock_timestamp() FOR UPDATE OF w`, l.tenant, l.task, l.token).
		Scan(&version, &state, &scope.ConversionID, &scope.QueueID, &binding, &terminal, &ready)
	if err != nil {
		return err
	}
	if terminal {
		if _, err = tx.ExecContext(ctx, "DELETE FROM v2_workflow.alert_watches WHERE tenant_id=$1 AND task_id=$2 AND lease=$3", l.tenant, l.task, l.token); err != nil {
			return err
		}
		return tx.Commit()
	}
	delay := 30
	if ready && state == "callback_waiting" {
		if _, err = tx.ExecContext(ctx, "SET LOCAL ROLE v2_routing"); err != nil {
			return err
		}
		d.binding = binding
		pos, e := w.Position(ctx, tx, qp.Request{TenantID: l.tenant, QueueID: scope.QueueID, TaskID: l.task, IncludeWait: true})
		if e != nil {
			return e
		}
		if _, err = tx.ExecContext(ctx, "SET LOCAL ROLE v2_callback_alert"); err != nil {
			return err
		}
		if pos.State == qp.Pending {
			if pos.Position <= 10 {
				delay = 5
			}
			if err = d.evaluate(ctx, tx, scope, binding, version, pos); err != nil {
				return err
			}
		}
	}
	// The sandbox is bounded and pure. Never add outbound effects here:
	// an interrupted transaction may re-evaluate after lease expiry.
	var failed error
	for _, run := range d.runs {
		if _, err = tx.ExecContext(ctx, "SAVEPOINT alert_rule"); err != nil {
			return err
		}
		if e := d.fire(ctx, tx, run); e != nil {
			failed = errors.Join(failed, e)
			if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT alert_rule"); err != nil {
				return errors.Join(failed, err)
			}
		}
		if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT alert_rule"); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE v2_workflow.alert_watches SET next_check=clock_timestamp()+make_interval(secs=>$4),
 lease=NULL,lease_until=NULL WHERE tenant_id=$1 AND task_id=$2 AND lease=$3`, l.tenant, l.task, l.token, delay)
	if err != nil {
		return err
	}
	return errors.Join(failed, tx.Commit())
}

func (d *decision) evaluate(ctx context.Context, tx *sql.Tx, s Scope, binding string, version int64, pos qp.Result) error {
	var raw []byte
	var installed bool
	if err := tx.QueryRowContext(ctx, `SELECT variables,to_regclass('v2_voice.callback_local_deferral_transitions') IS NOT NULL,
 to_regprocedure('v2_workflow.expire_callback_variables()') IS NOT NULL,
 EXISTS(SELECT FROM pg_attribute WHERE attrelid='v2_workflow.alert_hours'::regclass AND attname='weekly' AND NOT attisdropped)
 FROM v2_workflow.callback_variables WHERE tenant_id=$1 AND task_id=$2 FOR UPDATE`, s.TenantID, s.TaskID).Scan(&raw, &installed, &d.hasDefaults, &d.hasWeekly); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &d.variables); err != nil {
		return err
	}
	window := EvidenceWindow{AsOf: pos.SnapshotAt, ExpiresAt: pos.SnapshotAt.Add(MaxEvidenceAge)}
	waiting := WaitingSnapshot{Scope: s, Window: window, State: Waiting, Version: version, Complete: true, Actual: true}
	var deferred int64
	if installed {
		err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE e.source_kind='manual'),
 coalesce((array_agg(e.attempt_id::text ORDER BY e.deferred_revision DESC) FILTER(WHERE e.source_kind='manual'))[1],''),
 count(*) FILTER(WHERE e.source_kind<>'platform_fault')
 FROM v2_voice.callback_local_deferral_transitions t JOIN v2_voice.callback_local_deferral_episodes e
 USING(tenant_id,interaction_id,deferred_revision,due_at) WHERE t.tenant_id=$1 AND t.interaction_id=$2
 AND t.action='resume' AND t.deferred_revision<$3 AND t.occurred_at<=transaction_timestamp()`, s.TenantID, s.TaskID, version).
			Scan(&waiting.CustomerEpisode, &waiting.CustomerResumeID, &deferred)
		if err != nil {
			return err
		}
	}
	m := Metrics{Scope: s, Window: window, WaitingVersion: version, Actual: true, Position: pos.Position}
	var attempt, maxAttempts, minutes int64
	var reasonID, reasonName, reasonKind string
	if installed && d.hasDefaults {
		err := tx.QueryRowContext(ctx, `SELECT p.max_customer_attempts,coalesce(e.attempt_count,0)+1,
 coalesce(e.scheduled_seconds/60,0),coalesce(a.reason_id::text,''),coalesce(a.reason_kind,''),
 CASE WHEN a.reason_kind='free_text' THEN '' ELSE coalesce(a.reason_label,'') END
 FROM v2_voice.callback_local_deferral_policy p
 LEFT JOIN LATERAL (
 SELECT x.attempt_count,x.scheduled_seconds,x.deferred_revision
 FROM v2_voice.callback_local_deferral_episodes x
 JOIN v2_voice.callback_local_deferral_transitions t USING(tenant_id,interaction_id,deferred_revision,due_at)
 WHERE x.tenant_id=$1 AND x.interaction_id=$2 AND x.source_kind<>'platform_fault'
 AND t.action='resume' AND t.deferred_revision<$3 AND t.occurred_at<=transaction_timestamp()
 ORDER BY x.deferred_revision DESC LIMIT 1) e ON true
 LEFT JOIN v2_workflow.callback_alert_reasons a ON a.tenant_id=$1 AND a.interaction_id=$2 AND a.revision=e.deferred_revision
 WHERE p.tenant_id=$1 AND p.binding=$4 AND p.queue_id=$5`, s.TenantID, s.TaskID, version, binding, s.QueueID).
			Scan(&maxAttempts, &attempt, &minutes, &reasonID, &reasonKind, &reasonName)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if pos.Wait != nil && pos.Wait.Available {
		m.WaitAvailable = true
		m.WaitMicros = pos.Wait.Micros
	}
	rules, graphs, sources, err := d.rules(ctx, tx, waiting, binding)
	if err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&d.now); err != nil {
		return err
	}
	d.now = d.now.UTC()
	for _, intent := range Eligible(waiting, m, rules, nil, d.now) {
		f := intent.Fence
		facts := map[string]any{"system.qcb_alert_trigger": "position", "system.qcb_position": int64(m.Position),
			"system.qcb_alert_threshold": int64(f.Threshold), "system.qcb_alert_threshold_source": sources[f.RuleID],
			"system.qcb_episode": deferred, "system.qcb_deferred": deferred > 0, "system.qcb_defer_count": deferred}
		if maxAttempts > 0 {
			facts["system.qcb_attempt"] = attempt
			facts["system.qcb_max_attempts"] = maxAttempts
			facts["system.qcb_last_defer_minutes"] = minutes
			facts["system.qcb_last_defer_reason_id"] = reasonID
			facts["system.qcb_last_defer_reason_kind"] = reasonKind
			facts["system.qcb_last_defer_reason_name"] = reasonName
		}
		if f.Trigger == EstimatedWait {
			facts["system.qcb_alert_trigger"] = "ewt"
		}
		if m.WaitAvailable {
			facts["system.qcb_ewt_seconds"] = pos.Wait.Seconds
			facts["system.qcb_ewt_minutes"] = (m.WaitMicros + 59999999) / 60000000
		}
		for _, r := range rules {
			if r.ID == f.RuleID {
				facts["system.qcb_minutes_until_close"] = int64(r.Hours.ClosesAt.Sub(d.now) / time.Minute)
			}
		}
		d.runs = append(d.runs, execution{intent, graphs[f.RuleID], facts})
	}
	return nil
}

// Existing marks, even legacy incomplete ones, are spent. Only a new
// insert can execute, and the delta and completion commit with that insert.
func (d decision) fire(ctx context.Context, tx *sql.Tx, run execution) error {
	intent := run.intent
	f := intent.Fence
	if err := d.lockPolicy(ctx, tx, f); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO v2_workflow.alert_fires(tenant_id,task_id,rule_id,episode,threshold,intent,waiting_revision)
 SELECT tenant_id,task_id,$4,$5,$6,$7,$8 FROM v2_workflow.alert_watches
 WHERE tenant_id=$1 AND task_id=$2 AND lease=$3 AND clock_timestamp()<least(lease_until,$9)
 ON CONFLICT DO NOTHING`, d.tenant, d.task, d.token, f.RuleID, f.Episode, f.Threshold, intent.ID, f.WaitingVersion, intent.ValidUntil)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return nil
	}

	delta, err := workflow.RunCallbackAlert(ctx, run.graph, d.variables, run.facts, d.now)
	if err != nil {
		return err
	}
	return d.finish(ctx, tx, intent, delta)
}
