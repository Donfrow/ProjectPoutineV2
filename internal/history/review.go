package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"

	"projectpoutinev2/internal/quality"
	"projectpoutinev2/internal/recordingevidence"
)

// ProjectCurrentReview refreshes the current owner snapshot, including a
// reopen after submission. A missing or unauthorized owner is not zero data.
func ProjectCurrentReview(ctx context.Context, tx *sql.Tx, owner *quality.RecordingReviews, req recordingevidence.Request, evaluator, card string) error {
	if owner == nil {
		return quality.ErrNotFound
	}
	seg, review, err := owner.Projection(req, evaluator, card)
	if err != nil {
		return err
	}
	return ProjectReview(ctx, tx, seg, review)
}

// ProjectReview accepts only the recording and evaluation owners' matching
// snapshots under a tenant-scoped projector transaction. No notes or media.
func ProjectReview(ctx context.Context, tx *sql.Tx, s recordingevidence.Segment, r quality.RecordingReview) error {
	if tx == nil || s.Scope != r.Scope || r.QueueID != s.OriginalQueueID || r.AgentID != s.AgentID || s.EndedAt.IsZero() || r.Submitted == r.SubmittedAt.IsZero() || (r.Submitted && r.SubmittedAt.Before(s.EndedAt)) || r.Revision <= 0 {
		return errors.New("invalid recording review")
	}
	// Serialize the first binding using unique indexes, even when two
	// evaluators concurrently project different revisions of this leg.
	s.AcceptedAt, s.StartedAt, s.EndedAt = s.AcceptedAt.UTC(), s.StartedAt.UTC(), s.EndedAt.UTC()
	canonical, err := json.Marshal(s)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(canonical)
	key := []any{s.TenantID, s.TaskID, s.LegID, s.SegmentID, digest[:]}
	if _, err = tx.ExecContext(ctx, `INSERT INTO v2_history.review_segments
	 (tenant_id,task_id,leg_id,segment_id,binding) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, key...); err != nil {
		return err
	}
	var bound bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_history.review_segments
	 WHERE tenant_id=$1 AND task_id=$2 AND leg_id=$3 AND segment_id=$4 AND binding=$5)`, key...).Scan(&bound); err != nil {
		return err
	}
	if !bound {
		return errors.New("conflicting segment identity")
	}
	var at, score any
	if r.Submitted {
		at = r.SubmittedAt
		score = r.Score
	}
	args := []any{s.TenantID, s.TaskID, s.LegID, s.SegmentID, r.EvaluatorID, r.CardID, r.Revision, s.EndedAt, at, score}
	result, err := tx.ExecContext(ctx, `INSERT INTO v2_history.review_facts
 (tenant_id,task_id,leg_id,segment_id,evaluator_id,card_id,revision,recorded_at,submitted_at,score)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 1 {
		return err
	}
	var same bool
	err = tx.QueryRowContext(ctx, `SELECT recorded_at=$8 AND submitted_at IS NOT DISTINCT FROM $9 AND score IS NOT DISTINCT FROM $10
 FROM v2_history.review_facts WHERE tenant_id=$1 AND task_id=$2 AND leg_id=$3 AND segment_id=$4 AND evaluator_id=$5 AND card_id=$6 AND revision=$7`, args...).Scan(&same)
	if err != nil {
		return err
	}
	if !same {
		return errors.New("conflicting recording revision")
	}
	return nil
}
