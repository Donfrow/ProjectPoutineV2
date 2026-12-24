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
	_, err := s.answer(ctx, tenant, agent, interaction, revision, codeDigest, nil)
	return err
}

type answerGrant struct {
	binding        string
	deadline       time.Time
	nativeDeadline *time.Time
}

func (s *Store) AnswerBrowser(ctx context.Context, tenant, agent, interaction string, revision int64, codeDigest string, session [32]byte) (string, time.Time, *time.Time, error) {
	grant, err := s.answer(ctx, tenant, agent, interaction, revision, codeDigest, &session)
	return grant.binding, grant.deadline, grant.nativeDeadline, err
}

func (s *Store) answer(ctx context.Context, tenant, agent, interaction string, revision int64, codeDigest string, session *[32]byte) (answerGrant, error) {
	browser := session != nil
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (answerGrant, error) {
		const query = `SELECT c.id,c.binding,c.queue_id,i.assigned_agent_id,
			b.enabled AND b.media_enabled AND b.browser_enabled=$3 AND c.state='parked' AND c.deadline>clock_timestamp()
				AND c.core_uuid IS NOT NULL AND c.caller_leg IS NOT NULL AND o.retired_at IS NULL,
			m.agent_id,m.offered_revision,m.code_digest,c.deadline,c.media_deadline,
			coalesce(b.enabled AND b.media_enabled AND NOT b.browser_enabled AND NOT i.voice_end_pending
			  AND m.finished_at IS NULL AND m.station_ended_at IS NULL AND o.retired_at IS NULL
			  AND ((c.state='parked' AND i.state='connecting' AND i.revision=m.offered_revision+1 AND c.deadline>clock_timestamp())
			       OR (c.state='bridged' AND i.state='active' AND i.revision=m.offered_revision+2 AND c.media_deadline>clock_timestamp())),false)
			FROM v2_voice.calls c
			JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
			JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
			JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
			LEFT JOIN v2_voice.media_attempts m ON m.tenant_id=c.tenant_id AND m.call_id=c.id AND m.visit=c.visit
			WHERE c.tenant_id=$1 AND c.interaction_id=$2`
		var call, queue string
		var eligible, replayable bool
		var owner, previousAgent, previousDigest sql.NullString
		var previousRevision sql.NullInt64
		var grant answerGrant
		err := tx.QueryRowContext(ctx, query, tenant, interaction, browser).
			Scan(&call, &grant.binding, &queue, &owner, &eligible, &previousAgent, &previousRevision, &previousDigest, &grant.deadline, &grant.nativeDeadline, &replayable)
		if errors.Is(err, sql.ErrNoRows) {
			return answerGrant{}, routing.ErrNotFound
		}
		if err != nil {
			return answerGrant{}, err
		}
		if previousAgent.Valid && previousAgent.String == agent && previousRevision.Int64 == revision &&
			previousDigest.String == codeDigest {
			if browser || !replayable || !owner.Valid || owner.String != agent {
				return answerGrant{}, routing.ErrConflict
			}
			return grant, nil
		}
		if !owner.Valid || owner.String != agent {
			return answerGrant{}, routing.ErrNotFound
		}
		if !eligible || previousAgent.Valid {
			return answerGrant{}, routing.ErrConflict
		}
		if browser {
			if err := routing.RequireAgentSession(ctx, tx, tenant, agent, *session); err != nil {
				return answerGrant{}, err
			}
		}
		if err := routing.RequestVoiceConnect(ctx, tx, tenant, agent, interaction, revision); err != nil {
			return answerGrant{}, err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.media_attempts
			(tenant_id,binding,queue_id,call_id,agent_id,offered_revision,code_digest,visit)
			SELECT $1,$2,$3,c.id,$5,$6,$7,c.visit FROM v2_voice.calls c WHERE c.tenant_id=$1 AND c.id=$4
			ON CONFLICT DO NOTHING`,
			tenant, grant.binding, queue, call, agent, revision, codeDigest)
		if err != nil {
			return answerGrant{}, err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return answerGrant{}, routing.ErrConflict
		}
		return grant, err
	})
}

// BrowserGrant checks the exact committed attempt without exposing SDP or session credentials.
func (s *Store) BrowserGrant(ctx context.Context, tenant, agent, interaction, digest string, session [32]byte) (string, time.Time, error) {
	type grant struct {
		binding  string
		deadline time.Time
	}
	result, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (grant, error) {
		var current grant
		err := tx.QueryRowContext(ctx, `SELECT c.binding,CASE WHEN c.state='parked' THEN c.deadline ELSE c.media_deadline END
			FROM v2_voice.calls c
			JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
			JOIN v2_voice.observations o ON o.id=c.observation AND o.binding=c.binding AND o.tenant_id=c.tenant_id
			JOIN v2_voice.media_attempts m ON m.call_id=c.id AND m.binding=c.binding AND m.tenant_id=c.tenant_id AND m.visit=c.visit
			JOIN v2_routing.interactions i ON i.id=c.interaction_id AND i.tenant_id=c.tenant_id
			WHERE c.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id=$3 AND m.agent_id=$3 AND m.code_digest=$4
			  AND b.enabled AND b.browser_enabled AND o.retired_at IS NULL AND m.finished_at IS NULL AND m.station_ended_at IS NULL
			  AND ((c.state='parked' AND i.state='connecting') OR (c.state='bridged' AND i.state='active'))
			  AND (CASE WHEN c.state='parked' THEN c.deadline ELSE c.media_deadline END)>clock_timestamp()`, tenant, interaction, agent, digest).
			Scan(&current.binding, &current.deadline)
		if errors.Is(err, sql.ErrNoRows) {
			err = routing.ErrNotFound
		}
		if err != nil {
			return grant{}, err
		}
		return current, routing.RequireAgentSession(ctx, tx, tenant, agent, session)
	})
	return result.binding, result.deadline, err
}

type BrowserRecoveryGrant struct {
	Binding  string
	Deadline time.Time
	Revision int64
	Ending   bool
}

// BrowserRecovery checks the original native bridge and returns its existing deadline.
func (s *Store) BrowserRecovery(ctx context.Context, tenant, agent, interaction, digest string, session [32]byte) (BrowserRecoveryGrant, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (BrowserRecoveryGrant, error) {
		var grant BrowserRecoveryGrant
		err := tx.QueryRowContext(ctx, `SELECT c.binding,c.media_deadline,i.revision,
			i.voice_end_pending OR m.end_request_id IS NOT NULL OR m.held OR EXISTS (
			  SELECT FROM v2_voice.hold_requests h WHERE h.tenant_id=m.tenant_id AND h.attempt_id=m.id AND h.resolution IS NULL) OR EXISTS (
			  SELECT FROM v2_voice.transfers t WHERE t.tenant_id=c.tenant_id AND t.call_id=c.id AND t.finished_at IS NULL)
			FROM v2_voice.calls c
			JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
			JOIN v2_voice.observations o ON o.id=c.observation AND o.binding=c.binding AND o.tenant_id=c.tenant_id
			JOIN v2_voice.media_attempts m ON m.call_id=c.id AND m.binding=c.binding AND m.tenant_id=c.tenant_id AND m.visit=c.visit
			JOIN v2_routing.interactions i ON i.id=c.interaction_id AND i.tenant_id=c.tenant_id
			WHERE c.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id=$3 AND m.agent_id=$3 AND m.code_digest=$4
			  AND b.enabled AND b.media_enabled AND b.browser_enabled AND o.retired_at IS NULL AND m.finished_at IS NULL
			  AND c.state='bridged' AND i.state='active' AND i.voice_browser_media AND m.confirmed_at IS NOT NULL
			  AND c.core_uuid IS NOT NULL AND c.caller_leg IS NOT NULL AND m.station_leg IS NOT NULL
			  AND c.media_deadline>clock_timestamp()`, tenant, interaction, agent, digest).
			Scan(&grant.Binding, &grant.Deadline, &grant.Revision, &grant.Ending)
		if errors.Is(err, sql.ErrNoRows) {
			err = routing.ErrNotFound
		}
		if err != nil {
			return BrowserRecoveryGrant{}, err
		}
		return grant, routing.RequireAgentSession(ctx, tx, tenant, agent, session)
	})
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
			LEFT JOIN v2_voice.transfers x ON x.tenant_id=c.tenant_id AND x.call_id=c.id AND x.target_id=i.id
			WHERE m.tenant_id=$1 AND m.binding=$2 AND m.call_id=c.id AND c.tenant_id=m.tenant_id
			  AND m.visit=c.visit
			  AND c.binding=m.binding AND c.observation=$3 AND c.core_uuid=$4
			  AND o.retired_at IS NULL AND b.enabled AND b.media_enabled AND c.state='parked'
			  AND i.state='connecting' AND i.assigned_agent_id=m.agent_id AND i.revision=m.offered_revision+1
			  AND u.active AND u.role='agent'
			  AND m.finished_at IS NULL AND m.dispatched_at IS NULL AND m.station_leg IS NOT NULL AND m.station_ended_at IS NULL
			  AND least(c.deadline,m.station_deadline)>clock_timestamp()+interval '500 milliseconds'
			RETURNING m.id,c.observation,c.core_uuid,c.caller_leg,m.station_leg,m.dispatch_deadline,
			  coalesce(x.request_id::text,''),c.media_deadline`,
			b.tenant, b.id, claim.Observation, claim.Core).
			Scan(&command.Attempt, &command.Observation, &command.Core, &command.Caller, &command.Station, &command.Deadline,
				&command.Transfer, &command.NativeDeadline)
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
	if ok, err := receiveMonitorStation(ctx, tx, b, event); ok || err != nil {
		return "accepted", err
	}
	if ok, err := receiveReturnStation(ctx, tx, b, event, deadline); ok || err != nil {
		return "accepted", err
	}
	result, err := tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts m
		SET station_leg=$5,station_deadline=$6
		FROM v2_voice.calls c JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
		WHERE m.tenant_id=$1 AND m.binding=$2 AND m.call_id=c.id AND c.tenant_id=m.tenant_id
		  AND c.binding=m.binding AND m.visit=c.visit AND b.media_enabled AND c.observation=$3 AND c.core_uuid=$4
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
		JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
		JOIN v2_identity.users u ON u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id
		LEFT JOIN v2_voice.transfers x ON x.tenant_id=c.tenant_id AND x.call_id=c.id AND x.target_id=i.id
		WHERE m.tenant_id=$1 AND m.binding=$2 AND m.call_id=c.id AND c.tenant_id=m.tenant_id
		  AND m.visit=c.visit AND coalesce(x.request_id::text,'')=$8
		  AND c.binding=m.binding AND c.observation=$3 AND c.core_uuid=$4 AND c.caller_leg=$5
		  AND c.state='parked' AND c.interaction_id IS NOT NULL AND m.station_leg=$6
		  AND m.finished_at IS NULL AND m.confirmed_at IS NULL AND m.dispatched_at IS NOT NULL AND m.station_ended_at IS NULL
		  AND i.state='connecting' AND i.assigned_agent_id=m.agent_id AND i.revision=m.offered_revision+1
		  AND u.active AND u.role='agent'
		  AND $7 >= m.dispatched_at-interval '2 seconds' AND $7 <= m.dispatch_deadline
		  AND least(c.deadline,m.station_deadline)+interval '1 second'>clock_timestamp()
		RETURNING c.id,c.interaction_id`,
		b.tenant, b.id, event.Observation, event.Core, event.Leg, event.Peer, event.At, event.Transfer).Scan(&call, &interaction)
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
		SET state='bridged',media_deadline=coalesce(media_deadline,deadline+($3::double precision * interval '1 second'))
		WHERE tenant_id=$1 AND id=$2`, b.tenant, call, int((voicewire.MediaLimit-voicewire.ParkLimit)/time.Second))
	return "accepted", err
}

func endStation(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) error {
	// Once a transfer is claimed, a standalone station terminal cannot tell
	// whether the original caller survived. Wait for paired switch evidence,
	// a caller terminal, or the original native cutoff.
	var call, state string
	err := tx.QueryRowContext(ctx, `SELECT c.id,c.state FROM v2_voice.media_attempts m
		JOIN v2_voice.calls c ON c.tenant_id=m.tenant_id AND c.id=m.call_id AND c.binding=m.binding
		WHERE m.tenant_id=$1 AND m.binding=$2 AND c.observation=$3 AND c.core_uuid=$4 AND m.station_leg=$5
		  AND m.visit=c.visit AND m.finished_at IS NULL AND $6::timestamptz>=m.station_deadline-($7::double precision * interval '1 second')
		  AND NOT EXISTS (SELECT FROM v2_voice.transfers t WHERE t.tenant_id=m.tenant_id AND t.attempt_id=m.id
		    AND t.finished_at IS NULL AND t.claimed_at IS NOT NULL)`,
		b.tenant, b.id, event.Observation, event.Core, event.Leg, event.At, voicewire.StationParkLimit.Seconds()).Scan(&call, &state)
	if errors.Is(err, sql.ErrNoRows) {
		// The event receipt still fences a reordered park on this station leg.
		return nil
	}
	if err != nil {
		return err
	}
	if state == "bridged" {
		return closeCall(ctx, tx, b, event.Observation, call, "unknown_hangup")
	}
	// The station is dead immediately. Allow one bounded interval for a caller
	// end captured earlier by the same switch to determine the terminal reason.
	_, err = tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts m
		SET station_ended_at=$4,station_settle_at=least(clock_timestamp()+interval '1 second',`+nativeBridgeCutoff+`)
		FROM v2_voice.calls c
		WHERE m.tenant_id=$1 AND m.binding=$2 AND m.call_id=$3 AND m.station_ended_at IS NULL
		  AND c.tenant_id=m.tenant_id AND c.binding=m.binding AND c.id=m.call_id
		  AND `+nativeBridgeCutoff+`>clock_timestamp()`, b.tenant, b.id, call, event.At)
	return err
}
