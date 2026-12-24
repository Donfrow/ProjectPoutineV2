package voice

import (
	"context"
	"database/sql"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"time"
)

// The station can release the agent before the caller terminal arrives.
// Keep the outcome on the pinned attempt, independent of active capacity.
func settleSurvey(ctx context.Context, tx *sql.Tx, b binding, e voicewire.Event) error {
	if e.Kind != "end" || !e.Valid() {
		return nil
	}
	result := e.Survey
	if result == "" {
		result = "failed"
	}
	_, err := tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts m SET
 survey_result=CASE WHEN $6::timestamptz>m.end_dispatched_at+interval '10 minutes' THEN 'timeout' ELSE $7 END,
 survey_finished_at=$6 FROM v2_voice.calls c
 WHERE c.tenant_id=$1 AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4 AND c.caller_leg=$5
 AND c.id=m.call_id AND c.visit=m.visit AND m.binding=c.binding AND m.tenant_id=c.tenant_id
 AND m.survey_version=1 AND m.survey_result IS NULL AND m.end_dispatched_at<=$6
 AND clock_timestamp()<m.end_dispatched_at+interval '15 minutes'`, b.tenant, b.id, e.Observation, e.Core, e.Leg, e.At, result)
	return err
}

func (s *Store) SurveyAvailable(ctx context.Context, tenant, agent, id string) bool {
	ok, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (bool, error) {
		var enabled bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_voice.calls c
 JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
 JOIN v2_voice.media_attempts m ON m.call_id=c.id AND m.tenant_id=c.tenant_id AND m.visit=c.visit
 WHERE c.tenant_id=$1 AND m.agent_id=$2 AND c.interaction_id=$3 AND c.state='bridged'
 AND b.enabled AND b.media_enabled AND b.survey_reviewer IS NOT NULL AND NOT m.held AND m.finished_at IS NULL
 AND c.media_deadline>clock_timestamp()+interval '18 seconds')`, tenant, agent, id).Scan(&enabled)
		return enabled, err
	})
	return err == nil && ok
}

type SurveyReview struct {
	Interaction string    `json:"interaction"`
	At          time.Time `json:"at"`
	Outcome     string    `json:"outcome"`
}

// A negative resolution answer places this interaction in the review list
// exactly once. Timeouts and abandoned calls never count as responses.
func (s *Store) SurveyReviews(ctx context.Context, tenant, user string) ([]SurveyReview, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]SurveyReview, error) {
		rows, err := tx.QueryContext(ctx, `SELECT c.interaction_id,m.survey_finished_at,
 CASE m.survey_result WHEN '1' THEN 'Resolved' WHEN '2' THEN
 CASE WHEN m.survey_reviewed_at IS NULL THEN 'Needs review' ELSE 'Reviewed' END ELSE m.survey_result END
 FROM v2_voice.bindings b JOIN v2_identity.users u ON u.tenant_id=b.tenant_id AND u.id=b.survey_reviewer
 JOIN v2_voice.media_attempts m ON m.tenant_id=b.tenant_id AND m.binding=b.generation
 JOIN v2_voice.calls c ON c.tenant_id=m.tenant_id AND c.id=m.call_id AND c.visit=m.visit
 WHERE b.tenant_id=$1 AND u.id=$2 AND u.active AND u.role='quality' AND m.survey_result IS NOT NULL
 ORDER BY (m.survey_result='2' AND m.survey_reviewed_at IS NULL) DESC,m.survey_finished_at DESC,m.id LIMIT 50`, tenant, user)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []SurveyReview{}
		for rows.Next() {
			var r SurveyReview
			if err = rows.Scan(&r.Interaction, &r.At, &r.Outcome); err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, rows.Err()
	})
}

func (s *Store) ReviewSurvey(ctx context.Context, tenant, user, interaction string) error {
	_, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		r, err := tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts m SET survey_reviewed_at=clock_timestamp(),survey_reviewed_by=$2
 FROM v2_voice.calls c JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
 JOIN v2_identity.users u ON u.tenant_id=b.tenant_id AND u.id=b.survey_reviewer
 WHERE c.tenant_id=$1 AND u.id=$2 AND u.active AND u.role='quality' AND c.interaction_id=$3
 AND m.tenant_id=c.tenant_id AND m.visit=c.visit AND m.call_id=c.id AND m.survey_version=1
 AND m.survey_result='2' AND m.survey_reviewed_at IS NULL`, tenant, user, interaction)
		if err != nil {
			return struct{}{}, err
		}
		if n, e := r.RowsAffected(); e != nil || n != 1 {
			return struct{}{}, routing.ErrNotFound
		}
		return struct{}{}, nil
	})
	return err
}
