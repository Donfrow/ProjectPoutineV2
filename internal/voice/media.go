package voice

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

// Answer reserves the fixed lab station for the current offer and Agent.
// Only the challenge digest crosses the persistence boundary.
func (s *Store) Answer(ctx context.Context, tenant, agent, interaction string, revision int64, codeDigest string) error {
	_, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		const query = `SELECT c.id,c.binding,c.queue_id,i.assigned_agent_id,
			b.enabled AND b.media_enabled AND c.state='parked' AND c.deadline>clock_timestamp()
				AND c.core_uuid IS NOT NULL AND c.caller_leg IS NOT NULL,
			m.agent_id,m.offered_revision,m.code_digest
			FROM v2_voice.calls c
			JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
			JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
			LEFT JOIN v2_voice.media_attempts m ON m.tenant_id=c.tenant_id AND m.call_id=c.id
			WHERE c.tenant_id=$1 AND c.interaction_id=$2`
		var call, generation, queue string
		var eligible bool
		var owner, previousAgent, previousDigest sql.NullString
		var previousRevision sql.NullInt64
		err := tx.QueryRowContext(ctx, query, tenant, interaction).
			Scan(&call, &generation, &queue, &owner, &eligible, &previousAgent, &previousRevision, &previousDigest)
		if errors.Is(err, sql.ErrNoRows) {
			return struct{}{}, routing.ErrNotFound
		}
		if err != nil {
			return struct{}{}, err
		}
		if previousAgent.Valid && previousAgent.String == agent && previousRevision.Int64 == revision &&
			previousDigest.String == codeDigest {
			return struct{}{}, nil
		}
		if !owner.Valid || owner.String != agent {
			return struct{}{}, routing.ErrNotFound
		}
		if !eligible || previousAgent.Valid {
			return struct{}{}, routing.ErrConflict
		}
		if err := routing.RequestVoiceConnect(ctx, tx, tenant, agent, interaction, revision); err != nil {
			return struct{}{}, err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.media_attempts
			(tenant_id,binding,queue_id,call_id,agent_id,offered_revision,code_digest)
			VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`,
			tenant, generation, queue, call, agent, revision, codeDigest)
		if err != nil {
			return struct{}{}, err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return struct{}{}, routing.ErrConflict
		}
		return struct{}{}, err
	})
	return err
}

func (s *Store) Claim(ctx context.Context, claim voicewire.Claim) (voicewire.BridgeCommand, error) {
	b, err := s.resolveBinding(ctx, claim.Binding)
	if err != nil {
		return voicewire.BridgeCommand{}, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (voicewire.BridgeCommand, error) {
		var command voicewire.BridgeCommand
		err := tx.QueryRowContext(ctx, `UPDATE v2_voice.media_attempts m
			SET dispatched_at=clock_timestamp(),
			    dispatch_deadline=least(c.deadline,m.station_deadline)-interval '500 milliseconds'
			FROM v2_voice.calls c
			JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
			JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
			JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
			JOIN v2_identity.users u ON u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id
			WHERE m.tenant_id=$1 AND m.binding=$2 AND m.call_id=c.id AND c.tenant_id=m.tenant_id
			  AND c.binding=m.binding AND c.observation=$3 AND c.core_uuid=$4
			  AND o.retired_at IS NULL AND b.enabled AND b.media_enabled AND c.state='parked'
			  AND i.state='connecting' AND i.assigned_agent_id=m.agent_id AND i.revision=m.offered_revision+1
			  AND u.active AND u.role='agent'
			  AND m.finished_at IS NULL AND m.dispatched_at IS NULL AND m.station_leg IS NOT NULL
			  AND least(c.deadline,m.station_deadline)>clock_timestamp()+interval '500 milliseconds'
			RETURNING m.id,c.observation,c.core_uuid,c.caller_leg,m.station_leg,m.dispatch_deadline`,
			b.tenant, b.id, claim.Observation, claim.Core).
			Scan(&command.Attempt, &command.Observation, &command.Core, &command.Caller, &command.Station, &command.Deadline)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return command, err
	})
}

func bindStation(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event, now time.Time) (string, error) {
	end := event
	end.Kind, end.TokenDigest = "station_end", ""
	deadline := event.At.Add(voicewire.StationParkLimit)
	if !deadline.After(now) {
		return "stale", nil
	}
	if deadline.After(now.Add(voicewire.StationParkLimit)) {
		deadline = now.Add(voicewire.StationParkLimit)
	}
	result, err := tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts m
		SET station_leg=$5,station_deadline=$6
		FROM v2_voice.calls c JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
		WHERE m.tenant_id=$1 AND m.binding=$2 AND m.call_id=c.id AND c.tenant_id=m.tenant_id
		  AND c.binding=m.binding AND b.media_enabled AND c.observation=$3 AND c.core_uuid=$4
		  AND c.state='parked' AND c.deadline>clock_timestamp() AND c.caller_leg<>$5
		  AND m.finished_at IS NULL AND m.station_leg IS NULL AND m.code_digest=$7
		  AND m.requested_at <= $8::timestamptz + interval '2 seconds'
		  AND NOT EXISTS (SELECT FROM v2_voice.receipts r WHERE r.tenant_id=$1 AND r.binding=$2 AND r.event_id=$9)
		  AND NOT EXISTS (SELECT FROM v2_voice.media_attempts previous WHERE previous.tenant_id=$1
		                  AND previous.binding=$2 AND previous.station_leg=$5)`,
		b.tenant, b.id, event.Observation, event.Core, event.Leg, deadline, event.TokenDigest, event.At, end.ID())
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if n != 1 {
		return "retired", err
	}
	return "accepted", err
}

func bridgeProof(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) (string, error) {
	var call, interaction string
	err := tx.QueryRowContext(ctx, `UPDATE v2_voice.media_attempts m SET confirmed_at=$7
		FROM v2_voice.calls c
		WHERE m.tenant_id=$1 AND m.binding=$2 AND m.call_id=c.id AND c.tenant_id=m.tenant_id
		  AND c.binding=m.binding AND c.observation=$3 AND c.core_uuid=$4 AND c.caller_leg=$5
		  AND c.state='parked' AND c.interaction_id IS NOT NULL AND m.station_leg=$6
		  AND m.finished_at IS NULL AND m.confirmed_at IS NULL AND m.dispatched_at IS NOT NULL
		  AND $7 >= m.dispatched_at-interval '2 seconds' AND $7 <= m.dispatch_deadline
		RETURNING c.id,c.interaction_id`,
		b.tenant, b.id, event.Observation, event.Core, event.Leg, event.Peer, event.At).Scan(&call, &interaction)
	if errors.Is(err, sql.ErrNoRows) {
		return "retired", nil
	}
	if err != nil {
		return "", err
	}
	if err := routing.ConfirmVoiceBridge(ctx, tx, b.tenant, interaction); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `UPDATE v2_voice.calls
		SET state='bridged',media_deadline=deadline+($3::double precision * interval '1 second')
		WHERE tenant_id=$1 AND id=$2`, b.tenant, call, int((voicewire.MediaLimit-voicewire.ParkLimit)/time.Second))
	return "accepted", err
}

func endStation(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) error {
	var call, state string
	err := tx.QueryRowContext(ctx, `SELECT c.id,c.state FROM v2_voice.media_attempts m
		JOIN v2_voice.calls c ON c.tenant_id=m.tenant_id AND c.id=m.call_id AND c.binding=m.binding
		WHERE m.tenant_id=$1 AND m.binding=$2 AND c.observation=$3 AND c.core_uuid=$4 AND m.station_leg=$5
		  AND m.finished_at IS NULL`, b.tenant, b.id, event.Observation, event.Core, event.Leg).Scan(&call, &state)
	if errors.Is(err, sql.ErrNoRows) {
		// The event receipt still fences a reordered park on this station leg.
		return nil
	}
	if err != nil {
		return err
	}
	outcome := "connection_failed"
	if state == "bridged" {
		outcome = "unknown_hangup"
	}
	return closeCall(ctx, tx, b, event.Observation, call, outcome)
}
