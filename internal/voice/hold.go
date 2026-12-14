package voice

import (
	"context"
	"database/sql"
	"errors"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

type HoldStatus struct {
	State     string `json:"state"`
	RequestID string `json:"requestId,omitempty"`
}

const holdSource = ` FROM v2_voice.calls c
 JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
 JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
 JOIN v2_voice.media_attempts m ON m.tenant_id=c.tenant_id AND m.call_id=c.id AND m.visit=c.visit
 JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
 JOIN v2_identity.users u ON u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id
 LEFT JOIN v2_voice.hold_requests h ON h.tenant_id=m.tenant_id AND h.attempt_id=m.id AND h.resolution IS NULL
 WHERE c.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id=$3 AND i.state='active' AND i.revision=$4
   AND c.state='bridged' AND c.media_deadline>clock_timestamp() AND o.retired_at IS NULL
   AND b.enabled AND b.hold_enabled AND m.agent_id=$3 AND m.confirmed_at IS NOT NULL AND m.finished_at IS NULL
   AND m.end_request_id IS NULL AND NOT i.voice_end_pending AND u.active AND u.role='agent'
   AND NOT EXISTS (SELECT FROM v2_voice.transfers t WHERE t.tenant_id=c.tenant_id AND t.call_id=c.id AND t.finished_at IS NULL)`

func readHold(ctx context.Context, tx *sql.Tx, tenant, agent, interaction string, revision int64) (HoldStatus, string, error) {
	var status HoldStatus
	var attempt string
	_, err := tx.ExecContext(ctx, `UPDATE v2_voice.hold_requests SET resolution='expired'
		WHERE tenant_id=$1 AND interaction_id=$2 AND agent_id=$3 AND revision=$4
		AND resolution IS NULL AND claimed_at IS NULL AND requested_at+interval '3 seconds'<=clock_timestamp()`,
		tenant, interaction, agent, revision)
	if err != nil {
		return status, attempt, err
	}
	err = tx.QueryRowContext(ctx, `SELECT m.id,coalesce(h.request_id::text,''),
		CASE WHEN h.desired THEN 'holding' WHEN h.desired=false THEN 'resuming' WHEN m.held THEN 'held' ELSE 'active' END`+
		holdSource, tenant, interaction, agent, revision).Scan(&attempt, &status.RequestID, &status.State)
	if errors.Is(err, sql.ErrNoRows) {
		err = routing.ErrNotFound
	}
	return status, attempt, err
}

func (s *Store) HoldStatus(ctx context.Context, tenant, agent, interaction string, revision int64) (HoldStatus, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (HoldStatus, error) {
		status, _, err := readHold(ctx, tx, tenant, agent, interaction, revision)
		return status, err
	})
}

func (s *Store) RequestHold(ctx context.Context, tenant, agent, interaction string, revision int64, request string, held bool) (HoldStatus, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (HoldStatus, error) {
		status, attempt, err := readHold(ctx, tx, tenant, agent, interaction, revision)
		if err != nil {
			return HoldStatus{}, err
		}
		var current bool
		err = tx.QueryRowContext(ctx, `SELECT attempt_id=$3::uuid AND interaction_id=$4::uuid AND agent_id=$5::uuid
			AND revision=$6 AND desired=$7 FROM v2_voice.hold_requests WHERE tenant_id=$1 AND request_id=$2`,
			tenant, request, attempt, interaction, agent, revision, held).Scan(&current)
		if err == nil && current {
			return status, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return HoldStatus{}, err
		}
		if err == nil || status.RequestID != "" || held == (status.State == "held") {
			return HoldStatus{}, routing.ErrConflict
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_voice.hold_requests
			(tenant_id,request_id,attempt_id,interaction_id,agent_id,revision,desired) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			tenant, request, attempt, interaction, agent, revision, held)
		status.RequestID = request
		status.State = "resuming"
		if held {
			status.State = "holding"
		}
		return status, err
	})
}

func (s *Store) ClaimHold(ctx context.Context, claim voicewire.Claim) (voicewire.HoldCommand, error) {
	b, err := s.resolveBinding(ctx, claim.Binding)
	if err != nil {
		return voicewire.HoldCommand{}, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (voicewire.HoldCommand, error) {
		var command voicewire.HoldCommand
		err := tx.QueryRowContext(ctx, `UPDATE v2_voice.hold_requests h SET claimed_at=clock_timestamp(),
			claim_deadline=least(c.media_deadline,h.requested_at+interval '3 seconds')
			FROM v2_voice.calls c
			JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
			JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
			JOIN v2_voice.media_attempts m ON m.tenant_id=c.tenant_id AND m.call_id=c.id AND m.visit=c.visit
			JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
			JOIN v2_identity.users u ON u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id
			LEFT JOIN v2_voice.transfers t ON t.tenant_id=c.tenant_id AND t.call_id=c.id AND t.target_id=i.id
			WHERE h.tenant_id=$1 AND h.tenant_id=c.tenant_id AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4
			  AND h.attempt_id=m.id AND h.interaction_id=i.id AND i.revision=h.revision AND i.assigned_agent_id=h.agent_id
			  AND h.claimed_at IS NULL AND h.resolution IS NULL AND h.desired<>m.held
			  AND c.state='bridged' AND i.state='active' AND b.enabled AND b.hold_enabled AND o.retired_at IS NULL
			  AND least(c.media_deadline,h.requested_at+interval '3 seconds')>clock_timestamp()
			  AND m.finished_at IS NULL AND m.confirmed_at IS NOT NULL AND m.end_request_id IS NULL AND NOT i.voice_end_pending
			  AND u.active AND u.role='agent'
			RETURNING m.id,c.observation,c.core_uuid,c.caller_leg,m.station_leg,h.claim_deadline,h.request_id,h.desired,
			  coalesce(t.request_id::text,''),c.media_deadline`, b.tenant, b.id, claim.Observation, claim.Core).
			Scan(&command.Attempt, &command.Observation, &command.Core, &command.Caller, &command.Station,
				&command.Deadline, &command.Request, &command.Held, &command.Transfer, &command.NativeDeadline)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return command, err
	})
}

func confirmHold(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) (string, error) {
	held := event.Kind == "held"
	var attempt string
	err := tx.QueryRowContext(ctx, `UPDATE v2_voice.hold_requests h SET resolution='confirmed'
		FROM v2_voice.calls c
		JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
		JOIN v2_voice.media_attempts m ON m.tenant_id=c.tenant_id AND m.call_id=c.id AND m.visit=c.visit
		JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
		JOIN v2_identity.users u ON u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id
		WHERE h.tenant_id=$1 AND c.tenant_id=h.tenant_id AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4
		  AND c.caller_leg=$5 AND m.station_leg=$6 AND h.request_id=$7 AND h.attempt_id=m.id AND h.desired=$8
		  AND h.resolution IS NULL AND $9::timestamptz BETWEEN h.claimed_at-interval '100 milliseconds' AND h.claim_deadline
		  AND c.state='bridged' AND c.media_deadline>clock_timestamp() AND b.enabled AND b.hold_enabled
		  AND m.confirmed_at IS NOT NULL AND m.finished_at IS NULL AND m.end_request_id IS NULL
		  AND i.id=h.interaction_id AND i.revision=h.revision AND i.assigned_agent_id=h.agent_id AND i.state='active'
		  AND NOT i.voice_end_pending AND u.active AND u.role='agent' RETURNING m.id`,
		b.tenant, b.id, event.Observation, event.Core, event.Leg, event.Peer, event.Hold, held, event.At).Scan(&attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return "retired", nil
	}
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts SET held=$3 WHERE tenant_id=$1 AND id=$2`, b.tenant, attempt, held)
	return "accepted", err
}
