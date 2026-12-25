package routing

import (
	"context"
	"database/sql"
	"errors"
	"time"

	qp "projectpoutinev2/internal/queueposition"
)

// QueuePositionTx shares the caller's tenant-fenced snapshot with the alert decision.
// The projection is ephemeral. Never use it to make a routing decision.
func QueuePositionTx(ctx context.Context, tx *sql.Tx, request qp.Request) (qp.Result, error) {
	return queuePositionTx(ctx, tx, request, false)
}

// SessionQueuePositionTx excludes idle agents whose receiving session is stale.
func SessionQueuePositionTx(ctx context.Context, tx *sql.Tx, request qp.Request) (qp.Result, error) {
	return queuePositionTx(ctx, tx, request, true)
}

func queuePositionTx(ctx context.Context, tx *sql.Tx, request qp.Request, requireLease bool) (qp.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	unavailable := qp.Result{State: qp.NotReady}
	var snap qp.Snapshot
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT current_setting('transaction_isolation') IN ('repeatable read','serializable')
 AND current_setting('app.current_tenant',true)=$1, transaction_timestamp()`, request.TenantID).Scan(&ok, &snap.AsOf)
	if err != nil || !ok {
		return unavailable, err
	}
	snap.AsOf = snap.AsOf.UTC()
	snap.TenantID = request.TenantID
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.queue_id,i.enqueued_at,coalesce(i.callback_source_id::text,''),`+taskChannel+`,
 CASE WHEN i.work_kind='standard' THEN 'live' ELSE i.work_kind END,
 CASE WHEN i.state='callback_deferred' THEN 'deferred' WHEN `+matchableWork+` THEN 'pending'
 WHEN i.state IN ('offered','callback_offered','callback_reserved') AND (i.offer_expires_at IS NULL OR i.offer_expires_at>clock_timestamp()) THEN 'reserved'
 ELSE 'not_waiting' END,
 CASE WHEN i.state='callback_deferred' THEN v2_voice.position_due(i.tenant_id,i.id,i.revision) END, `+overflowReady+`
 FROM v2_routing.interactions i JOIN v2_routing.queues q ON q.tenant_id=i.tenant_id AND q.id=i.queue_id
 WHERE i.tenant_id=$1 AND (i.id=$2 OR
   (i.state IN ('pending','callback_waiting','callback_deferred') AND NOT EXISTS (
      SELECT FROM v2_voice.callback_requests q WHERE q.tenant_id=i.tenant_id AND q.callback_task=i.id AND q.booking_cancelled_at IS NOT NULL)))
 LIMIT $3`, request.TenantID, request.TaskID, qp.MaxTasks+1)
	if err != nil {
		return unavailable, err
	}
	defer rows.Close()
	var channel string
	overflowReadyByTask := make([]bool, 0)
	for rows.Next() {
		var task qp.Task
		var due sql.NullTime
		var overflow bool
		if err = rows.Scan(&task.ID, &task.QueueID, &task.EnqueuedAt, &task.CallbackSourceID, &task.Channel, &task.Kind, &task.State, &due, &overflow); err != nil {
			return unavailable, err
		}
		if len(snap.Tasks) >= qp.MaxTasks {
			return unavailable, nil
		}
		task.EnqueuedAt = task.EnqueuedAt.UTC()
		if due.Valid {
			task.DeferredUntil = due.Time.UTC()
		}
		if task.ID == request.TaskID && task.QueueID == request.QueueID {
			channel = task.Channel
		}
		snap.Tasks = append(snap.Tasks, task)
		overflowReadyByTask = append(overflowReadyByTask, overflow)
	}
	if err = rows.Err(); err != nil || channel == "" {
		return unavailable, err
	}
	lease := "true"
	if requireLease {
		lease = "v2_identity.routing_session(m.agent_id,false)"
	}
	online, err := tx.QueryContext(ctx, `SELECT m.queue_id,m.agent_id,coalesce(a.available,false),m.reserve_agent,
 coalesce(a.digital_max,1),capacity.occupied,capacity.exclusive_work,capacity.wrapping,`+lease+`,
 CASE WHEN $3::text IN ('voice','voicemail') THEN true ELSE (policy.limits->$3->>'ready')::boolean END,
 CASE WHEN $3::text IN ('voice','voicemail') THEN 1 ELSE (policy.limits->$3->>'max')::integer END,
 cardinality(array_positions(capacity.channels,$3::text))
 FROM v2_routing.queue_members m
 JOIN v2_routing.queues q ON q.tenant_id=m.tenant_id AND q.id=m.queue_id
 JOIN v2_identity.users u ON u.tenant_id=m.tenant_id AND u.id=m.agent_id AND u.active AND u.role='agent'
 LEFT JOIN v2_routing.agent_state a ON a.tenant_id=m.tenant_id AND a.agent_id=m.agent_id
 CROSS JOIN LATERAL (SELECT coalesce(a.channel_limits,v2_routing.default_channel_limits()) AS limits) policy
 `+occupancyJoin+`
 WHERE m.tenant_id=$1 AND `+membershipReady+` AND v2_identity.position_online(m.tenant_id,m.agent_id,NULL)
 ORDER BY m.queue_id,m.agent_id LIMIT $2`, request.TenantID, maxMembershipCandidates+1, channel)
	if err != nil {
		return unavailable, err
	}
	defer online.Close()
	agents := map[string][]string{}
	for count := 0; online.Next(); count++ {
		if count >= maxMembershipCandidates {
			return unavailable, nil
		}
		var queue, id string
		var available, reserve, exclusive, wrapping, leased, ready bool
		var ceiling, occupied, channelMax, channelUsed int64
		if err = online.Scan(&queue, &id, &available, &reserve, &ceiling, &occupied, &exclusive, &wrapping, &leased, &ready, &channelMax, &channelUsed); err != nil {
			return unavailable, err
		}
		if occupied == 0 && !leased {
			continue
		}
		// ACD-6, QPW-2. All six digital channels exist for each member.
		// Readiness and occupancy affect wait estimates only.
		agents[queue] = append(agents[queue], id)
		if !reserve {
			agents[queue+primaryOnly] = append(agents[queue+primaryOnly], id)
		}
		// Wait estimates count serving slots only for the target's eligible set.
		if queue == request.QueueID {
			if channel == "voice" || channel == "voicemail" {
				ceiling = 1
			}
			slot := qp.ServingSlots{AgentID: id, Channel: channel, State: qp.NotServing, Max: min(ceiling, channelMax), Ready: ready}
			if wrapping {
				slot.State = qp.WrapUp
			} else if available {
				slot.State = qp.Available
			}
			if ready && available && leased && !exclusive {
				slot.Free = max(0, min(ceiling-occupied, channelMax-channelUsed))
			}
			snap.Slots = append(snap.Slots, slot)
		}
	}
	if err = online.Err(); err != nil {
		return unavailable, err
	}
	for i := range snap.Tasks {
		task := &snap.Tasks[i]
		key := task.QueueID
		if !overflowReadyByTask[i] {
			key += primaryOnly
		}
		task.EligibleAgents = agents[key]
		if task.EligibleAgents == nil {
			task.EligibleAgents = []string{}
		}
	}
	if request.IncludeWait {
		samples, err := tx.QueryContext(ctx, `SELECT i.id,a.occurred_at,c.occurred_at FROM v2_routing.outbox c
 JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id AND i.revision=c.revision
 JOIN LATERAL (SELECT occurred_at FROM v2_routing.outbox WHERE tenant_id=c.tenant_id AND interaction_id=i.id
 AND revision<c.revision AND agent_id=c.agent_id AND event_kind IN ('offer.accepted','interaction.voice_bridged','interaction.callback_bridged')
 ORDER BY revision DESC LIMIT 1) a ON true
 WHERE c.tenant_id=$1 AND i.queue_id=$2 AND (`+taskChannel+`)=$3 AND i.state IN ('completed','callback_completed')
 AND c.event_kind IN ('interaction.completed','interaction.callback_completed')
 AND c.occurred_at BETWEEN transaction_timestamp()-interval '2 hours' AND transaction_timestamp()
 AND c.occurred_at>a.occurred_at AND c.occurred_at-a.occurred_at<=interval '4 hours'
 ORDER BY c.occurred_at DESC,i.id LIMIT $4`, request.TenantID, request.QueueID, channel, qp.MaxLiveSamples)
		if err != nil {
			return unavailable, err
		}
		defer samples.Close()
		for samples.Next() {
			s := qp.HandleSample{QueueID: request.QueueID, Channel: channel}
			if err = samples.Scan(&s.TaskID, &s.AcceptedAt, &s.CompletedAt); err != nil {
				return unavailable, err
			}
			s.AcceptedAt = s.AcceptedAt.UTC()
			s.CompletedAt = s.CompletedAt.UTC()
			snap.Samples = append(snap.Samples, s)
		}
		if err = samples.Err(); err != nil {
			return unavailable, err
		}
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return unavailable, err
	}
	snap.Complete = true
	return qp.Evaluate(snap, request, now.UTC()), nil
}

func (s *Store) position(ctx context.Context, tenant string, resolve func(*sql.Tx) (qp.Request, error)) (qp.Result, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return qp.Result{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, tenant); err != nil {
		return qp.Result{}, err
	}
	req, err := resolve(tx)
	if errors.Is(err, sql.ErrNoRows) {
		return qp.Result{}, ErrNotFound
	}
	if err != nil {
		return qp.Result{}, err
	}
	req.TenantID = tenant
	req.IncludeWait = true
	return queuePositionTx(ctx, tx, req, s.requireSession)
}

func (s *Store) AgentPosition(ctx context.Context, tenant, agent, task string, session [32]byte) (qp.Result, error) {
	if !uuidPattern.MatchString(task) {
		return qp.Result{}, ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	return s.position(ctx, tenant, func(tx *sql.Tx) (qp.Request, error) {
		var req qp.Request
		err := tx.QueryRowContext(ctx, `SELECT i.queue_id,i.id FROM v2_routing.interactions i JOIN v2_routing.queue_members m USING(tenant_id,queue_id)
 JOIN v2_identity.users u ON u.tenant_id=m.tenant_id AND u.id=m.agent_id AND u.active AND u.role='agent'
 WHERE i.tenant_id=$1 AND i.id=$2 AND m.agent_id=$3 AND v2_identity.position_online(m.tenant_id,m.agent_id,$4)
 AND (i.assigned_agent_id IS NULL OR i.assigned_agent_id=m.agent_id)`, tenant, task, agent, session[:]).Scan(&req.QueueID, &req.TaskID)
		return req, err
	})
}

type PositionLeg struct {
	Binding     string `json:"binding"`
	Observation string `json:"observation"`
	Core        string `json:"core"`
	Leg         string `json:"leg"`
}

func (s *Store) IVRPosition(ctx context.Context, leg PositionLeg) (qp.Result, error) {
	for _, id := range []string{leg.Binding, leg.Observation, leg.Core, leg.Leg} {
		if !uuidPattern.MatchString(id) {
			return qp.Result{}, ErrNotFound
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	var tenant string
	err := s.db.QueryRowContext(ctx, "SELECT tenant_id FROM v2_voice.bindings WHERE generation=$1 AND enabled", leg.Binding).Scan(&tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return qp.Result{}, ErrNotFound
	}
	if err != nil {
		return qp.Result{}, err
	}
	return s.position(ctx, tenant, func(tx *sql.Tx) (qp.Request, error) {
		var req qp.Request
		err := tx.QueryRowContext(ctx, `SELECT i.queue_id,i.id FROM v2_voice.calls c
 JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding AND b.enabled
 JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation AND o.retired_at IS NULL
 JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id AND i.queue_id=coalesce(c.routed_queue_id,c.queue_id)
 WHERE c.tenant_id=$1 AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4 AND c.caller_leg=$5
 AND c.state='parked' AND c.switched_end_at IS NULL AND c.deadline>clock_timestamp() AND i.voice_deadline=c.deadline
 AND coalesce(i.voice_call_id,substring(i.external_id FROM 7)::uuid)=c.id`, tenant, leg.Binding, leg.Observation, leg.Core, leg.Leg).Scan(&req.QueueID, &req.TaskID)
		return req, err
	})
}
