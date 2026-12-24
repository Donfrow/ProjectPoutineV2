package voice

import (
	"context"
	"database/sql"
	"errors"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

// End records Agent intent. It leaves the reservation active while the
// switch owns the terminal outcome.
func (s *Store) End(ctx context.Context, tenant, agent, interaction string, revision int64, request string) error {
	return s.EndWithSurvey(ctx, tenant, agent, interaction, revision, request, false)
}

func (s *Store) EndWithSurvey(ctx context.Context, tenant, agent, interaction string, revision int64, request string, consent bool) error {
	_, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		var attempt, owner string
		var prior sql.NullString
		var priorRevision sql.NullInt64
		var eligible, requested, configured bool
		err := tx.QueryRowContext(ctx, `SELECT m.id,m.agent_id,m.end_request_id,m.end_source_revision,m.survey_consent,b.survey_reviewer IS NOT NULL AND NOT m.held AND c.media_deadline>clock_timestamp()+interval '18 seconds',
			c.state='bridged' AND c.media_deadline>clock_timestamp() AND m.confirmed_at IS NOT NULL
				AND m.finished_at IS NULL AND b.enabled AND b.media_enabled
				AND NOT EXISTS (SELECT FROM v2_voice.transfers t WHERE t.tenant_id=c.tenant_id AND t.call_id=c.id AND t.finished_at IS NULL)
			FROM v2_voice.media_attempts m
			JOIN v2_voice.calls c ON c.tenant_id=m.tenant_id AND c.binding=m.binding AND c.id=m.call_id
			JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
			WHERE m.tenant_id=$1 AND c.interaction_id=$2 AND m.visit=c.visit`, tenant, interaction).
			Scan(&attempt, &owner, &prior, &priorRevision, &requested, &configured, &eligible)
		if errors.Is(err, sql.ErrNoRows) {
			return struct{}{}, routing.ErrNotFound
		}
		if err != nil {
			return struct{}{}, err
		}
		if owner != agent {
			return struct{}{}, routing.ErrNotFound
		}
		if prior.Valid && prior.String == request && priorRevision.Int64 == revision && consent == requested {
			return struct{}{}, nil
		}
		if prior.Valid || !eligible || consent && !configured {
			return struct{}{}, routing.ErrConflict
		}
		if err := routing.RequestVoiceEnd(ctx, tx, tenant, agent, interaction, revision); err != nil {
			return struct{}{}, err
		}
		result, err := tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts m
			SET end_request_id=$3,end_requested_at=clock_timestamp(),end_source_revision=$4,survey_consent=$5
			WHERE m.tenant_id=$1 AND m.id=$2 AND NOT EXISTS (
				SELECT FROM v2_voice.media_attempts other WHERE other.tenant_id=$1 AND other.end_request_id=$3
			)`, tenant, attempt, request, revision, consent)
		if err != nil {
			return struct{}{}, err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return struct{}{}, routing.ErrConflict
		}
		if err != nil {
			return struct{}{}, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE v2_voice.hold_requests SET resolution='superseded'
			WHERE tenant_id=$1 AND attempt_id=$2 AND resolution IS NULL`, tenant, attempt)
		return struct{}{}, err
	})
	return err
}

func (s *Store) ClaimEnd(ctx context.Context, claim voicewire.Claim) (voicewire.EndCommand, error) {
	b, err := s.resolveBinding(ctx, claim.Binding)
	if err != nil {
		return voicewire.EndCommand{}, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (voicewire.EndCommand, error) {
		var command voicewire.EndCommand
		err := tx.QueryRowContext(ctx, `UPDATE v2_voice.media_attempts m SET end_dispatched_at=clock_timestamp(),
			survey_version=CASE WHEN m.survey_consent AND NOT m.held AND b.survey_reviewer IS NOT NULL AND c.media_deadline>clock_timestamp()+interval '15 seconds' THEN 1 END
			FROM v2_voice.calls c
			JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
			JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
			JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
			JOIN v2_identity.users u ON u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id
			LEFT JOIN v2_voice.transfers t ON t.tenant_id=c.tenant_id AND t.call_id=c.id AND t.target_id=i.id
			WHERE m.tenant_id=$1 AND m.binding=$2 AND m.call_id=c.id AND c.tenant_id=m.tenant_id
			  AND m.visit=c.visit
			  AND c.binding=m.binding AND c.observation=$3 AND c.core_uuid=$4
			  AND o.retired_at IS NULL AND b.enabled AND b.media_enabled AND c.state='bridged'
			  AND i.state='active' AND i.assigned_agent_id=m.agent_id AND i.revision=m.end_source_revision+1
			  AND u.active AND u.role='agent'
			  AND m.finished_at IS NULL AND m.confirmed_at IS NOT NULL
			  AND m.end_request_id IS NOT NULL AND m.end_dispatched_at IS NULL
			  AND least(c.media_deadline,m.end_requested_at+interval '3 seconds')>clock_timestamp()
			RETURNING m.id,c.observation,c.core_uuid,c.caller_leg,m.station_leg,
			  least(c.media_deadline,m.end_requested_at+interval '3 seconds'),m.end_request_id,
			  coalesce(t.request_id::text,''),c.media_deadline,m.survey_version IS NOT NULL`,
			b.tenant, b.id, claim.Observation, claim.Core).
			Scan(&command.Attempt, &command.Observation, &command.Core, &command.Caller, &command.Station,
				&command.Deadline, &command.Request, &command.Transfer, &command.NativeDeadline, &command.Survey)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return command, err
	})
}
