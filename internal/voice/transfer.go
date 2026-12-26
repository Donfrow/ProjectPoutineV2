package voice

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

type TransferTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type TransferStatus struct {
	ID        string `json:"id"`
	RequestID string `json:"requestId"`
	State     string `json:"state"`
	QueueName string `json:"queueName"`
}

const transferSource = `
	FROM v2_voice.calls c
	JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
	JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
	JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
	JOIN v2_voice.media_attempts m ON m.tenant_id=c.tenant_id AND m.call_id=c.id AND m.visit=c.visit
	JOIN v2_routing.queues q ON q.tenant_id=c.tenant_id AND q.id=b.transfer_queue_id
	JOIN v2_identity.users u ON u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id
	WHERE c.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id=$3 AND i.revision=$4 AND i.state='active'
	  AND c.state='bridged' AND c.visit=1 AND c.media_deadline>clock_timestamp()+interval '2 seconds'
	  AND o.retired_at IS NULL AND b.enabled AND b.media_enabled AND b.transfer_agent_id=$3
	  AND m.agent_id=$3 AND m.confirmed_at IS NOT NULL AND m.finished_at IS NULL
	  AND m.end_request_id IS NULL AND NOT i.voice_end_pending AND u.active AND u.role='agent'
	  AND NOT m.held AND NOT EXISTS(SELECT FROM v2_voice.hold_requests h
	    WHERE h.tenant_id=m.tenant_id AND h.attempt_id=m.id AND h.resolution IS NULL)
	  AND NOT EXISTS (SELECT FROM v2_voice.transfers t WHERE t.tenant_id=c.tenant_id AND t.call_id=c.id)`

func (s *Store) TransferTarget(ctx context.Context, tenant, agent, interaction string, revision int64) (TransferTarget, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (TransferTarget, error) {
		var target TransferTarget
		err := tx.QueryRowContext(ctx, "SELECT q.id,q.name"+transferSource, tenant, interaction, agent, revision).Scan(&target.ID, &target.Name)
		if errors.Is(err, sql.ErrNoRows) {
			err = routing.ErrNotFound
		}
		return target, err
	})
}

func transferStatus(ctx context.Context, tx *sql.Tx, tenant, agent, interaction string) (TransferStatus, string, int64, error) {
	var result TransferStatus
	var queue string
	var revision int64
	err := tx.QueryRowContext(ctx, `SELECT t.source_id,t.request_id,t.target_queue_id,q.name,t.source_revision,
		CASE WHEN t.target_id IS NOT NULL THEN 'transferred' WHEN t.finished_at IS NOT NULL THEN 'interrupted' ELSE 'pending' END
		FROM v2_voice.transfers t JOIN v2_routing.queues q ON q.tenant_id=t.tenant_id AND q.id=t.target_queue_id
		WHERE t.tenant_id=$1 AND t.source_id=$2 AND t.agent_id=$3`, tenant, interaction, agent).
		Scan(&result.ID, &result.RequestID, &queue, &result.QueueName, &revision, &result.State)
	if errors.Is(err, sql.ErrNoRows) {
		err = routing.ErrNotFound
	}
	return result, queue, revision, err
}

func (s *Store) TransferStatus(ctx context.Context, tenant, agent, interaction string) (TransferStatus, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (TransferStatus, error) {
		status, _, _, err := transferStatus(ctx, tx, tenant, agent, interaction)
		return status, err
	})
}

func (s *Store) RequestTransfer(ctx context.Context, tenant, agent, source string, revision int64, queue, request string) (TransferStatus, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (TransferStatus, error) {
		prior, priorQueue, priorRev, err := transferStatus(ctx, tx, tenant, agent, source)
		if err == nil {
			if prior.RequestID != request || priorQueue != queue || priorRev != revision {
				return TransferStatus{}, routing.ErrConflict
			}
			return prior, nil
		}
		if !errors.Is(err, routing.ErrNotFound) {
			return TransferStatus{}, err
		}
		var call, attempt string
		var target TransferTarget
		err = tx.QueryRowContext(ctx, "SELECT c.id,m.id,q.id,q.name"+transferSource, tenant, source, agent, revision).
			Scan(&call, &attempt, &target.ID, &target.Name)
		if errors.Is(err, sql.ErrNoRows) {
			return TransferStatus{}, routing.ErrNotFound
		}
		if err != nil {
			return TransferStatus{}, err
		}
		if target.ID != queue {
			return TransferStatus{}, routing.ErrNotFound
		}
		row, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.transfers
			(tenant_id,call_id,request_id,source_id,source_revision,agent_id,attempt_id,target_queue_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, tenant, call, request, source, revision, agent, attempt, queue)
		if err != nil {
			return TransferStatus{}, err
		}
		if n, err := row.RowsAffected(); err != nil || n != 1 {
			return TransferStatus{}, routing.ErrConflict
		}
		return TransferStatus{ID: source, RequestID: request, State: "pending", QueueName: target.Name}, nil
	})
}

const transferClaimDeadline = `least(t.requested_at+interval '3 seconds',c.media_deadline)`

// Only a command that never left the service can release the End and Hold
// fences on timeout. A claimed transfer still needs native settlement.
func expireUnclaimedTransfers(ctx context.Context, tx *sql.Tx, b binding) error {
	_, err := tx.ExecContext(ctx, `UPDATE v2_voice.transfers t SET finished_at=clock_timestamp()
		FROM v2_voice.calls c
		WHERE t.tenant_id=$1 AND c.tenant_id=t.tenant_id AND c.id=t.call_id AND c.binding=$2
		  AND t.claimed_at IS NULL AND t.finished_at IS NULL AND `+transferClaimDeadline+`<=clock_timestamp()`,
		b.tenant, b.id)
	return err
}

func (s *Store) ClaimTransfer(ctx context.Context, claim voicewire.Claim) (voicewire.TransferCommand, error) {
	b, err := s.resolveBinding(ctx, claim.Binding)
	if err != nil {
		return voicewire.TransferCommand{}, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (voicewire.TransferCommand, error) {
		var cmd voicewire.TransferCommand
		err := tx.QueryRowContext(ctx, `UPDATE v2_voice.transfers t SET claimed_at=clock_timestamp(),
		    dispatch_deadline=`+transferClaimDeadline+`
		    FROM v2_voice.calls c
		    JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
		    JOIN v2_voice.media_attempts m ON m.tenant_id=c.tenant_id AND m.call_id=c.id AND m.visit=c.visit
		    JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
		    JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
		    JOIN v2_identity.users u ON u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id
		    WHERE t.tenant_id=$1 AND c.tenant_id=t.tenant_id AND c.id=t.call_id
		      AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4 AND o.retired_at IS NULL
		      AND b.enabled AND b.media_enabled AND b.transfer_agent_id=t.agent_id AND b.transfer_queue_id=t.target_queue_id
		      AND c.visit=1 AND c.state='bridged' AND c.media_deadline>clock_timestamp()
		      AND m.id=t.attempt_id AND m.finished_at IS NULL AND m.confirmed_at IS NOT NULL AND m.end_request_id IS NULL
		      AND i.id=t.source_id AND i.state='active' AND i.assigned_agent_id=t.agent_id AND i.revision=t.source_revision
		      AND NOT i.voice_end_pending AND u.active AND u.role='agent'
		      AND t.claimed_at IS NULL AND t.finished_at IS NULL AND `+transferClaimDeadline+`>clock_timestamp()
		    RETURNING m.id,c.observation,c.core_uuid,c.caller_leg,m.station_leg,t.dispatch_deadline,t.request_id,c.media_deadline`,
			b.tenant, b.id, claim.Observation, claim.Core).Scan(&cmd.Attempt, &cmd.Observation, &cmd.Core,
			&cmd.Caller, &cmd.Station, &cmd.Deadline, &cmd.Request, &cmd.NativeDeadline)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return cmd, err
	})
}

func releaseTransfer(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event, now time.Time) (string, error) {
	var id, source, agent, queue, attempt string
	var revision int64
	var hard time.Time
	var browser bool
	err := tx.QueryRowContext(ctx, `SELECT c.id,t.source_id,t.source_revision,t.agent_id,t.target_queue_id,t.attempt_id,c.media_deadline,b.browser_enabled
		FROM v2_voice.transfers t
		JOIN v2_voice.calls c ON c.tenant_id=t.tenant_id AND c.id=t.call_id
		JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
		JOIN v2_voice.media_attempts m ON m.tenant_id=t.tenant_id AND m.id=t.attempt_id AND m.call_id=c.id AND m.visit=c.visit
		JOIN v2_routing.queues q ON q.tenant_id=t.tenant_id AND q.id=t.target_queue_id
		JOIN v2_identity.users u ON u.tenant_id=t.tenant_id AND u.id=t.agent_id
		WHERE t.tenant_id=$1 AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4 AND c.caller_leg=$5 AND m.station_leg=$6
		  AND t.request_id=$8 AND c.visit=1 AND c.state='bridged' AND c.interaction_id=t.source_id
		  AND $7::timestamptz>=t.claimed_at AND $7::timestamptz<=t.dispatch_deadline AND t.finished_at IS NULL AND m.finished_at IS NULL
		  AND b.enabled AND b.media_enabled AND b.transfer_agent_id=t.agent_id AND b.transfer_queue_id=q.id
		  AND u.active AND u.role='agent'`, b.tenant, b.id, event.Observation, event.Core, event.Leg, event.Peer, event.At, event.Transfer).
		Scan(&id, &source, &revision, &agent, &queue, &attempt, &hard, &browser)
	if errors.Is(err, sql.ErrNoRows) {
		return "retired", nil
	}
	if err != nil {
		return "", err
	}
	deadline := event.At.Add(voicewire.StationParkLimit)
	if hard.Before(deadline) {
		deadline = hard
	}
	if !deadline.After(now.Add(250 * time.Millisecond)) {
		return "stale", nil
	}
	if err := routing.TransferVoiceSource(ctx, tx, b.tenant, source, agent, revision); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts SET finished_at=clock_timestamp()
		WHERE tenant_id=$1 AND id=$2`, b.tenant, attempt); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE v2_voice.calls SET state='parked',visit=2,deadline=$3,routed_queue_id=$4
		WHERE tenant_id=$1 AND id=$2`, b.tenant, id, deadline, queue); err != nil {
		return "", err
	}
	target, err := routing.EnqueueVoiceTransfer(ctx, tx, b.tenant, queue, id, source, deadline, browser)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE v2_voice.calls SET interaction_id=$3 WHERE tenant_id=$1 AND id=$2`,
		b.tenant, id, target.ID); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `UPDATE v2_voice.transfers SET target_id=$3,finished_at=clock_timestamp() WHERE tenant_id=$1 AND call_id=$2`,
		b.tenant, id, target.ID)
	return "accepted", err
}
