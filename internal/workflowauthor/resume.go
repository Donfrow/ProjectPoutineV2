package workflowauthor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"projectpoutinev2/internal/workflow"
)

// Rehearse opens, recovers or advances one actor's synthetic run. A competing
// writer sees the winner's receipt before deciding whether a response is a
// retry. Re-evaluation is pure and never invokes the switch or task router.
func (s *Store) Rehearse(ctx context.Context, tenant, actor, id, request string, start *RehearsalInput, step *RehearsalStep, prompt bool) (Rehearsal, error) {
	if !runUUID.MatchString(request) || !runUUID.MatchString(id) || (start != nil && (start.RequestID != request || step != nil || prompt)) || (step != nil && prompt) {
		return Rehearsal{}, ErrInput
	}
	return tenantTx(ctx, s.db, tenant, false, func(tx *sql.Tx) (Rehearsal, error) {
		var run Rehearsal
		if err := rehearsalAccess(ctx, tx, actor); err != nil {
			return run, err
		}
		// Bound storage per tenant, including two different workflows starting together.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,98325))`, tenant); err != nil {
			return run, err
		}
		var encoded, decision []byte
		var owner string
		var revision int64
		read := func() error {
			return tx.QueryRowContext(ctx, `SELECT workflow_id,actor_id,revision,inputs,decision,audio_digest
                FROM v2_workflow.rehearsals WHERE tenant_id=$1 AND request_id=$2`, tenant, request).
				Scan(&run.WorkflowID, &owner, &revision, &encoded, &decision, &run.PromptDigest)
		}
		err := read()
		if errors.Is(err, sql.ErrNoRows) && start != nil {
			if err = admitRehearsal(ctx, tx, tenant, actor, id, *start); err != nil {
				return run, err
			}
			err = read()
		}
		if errors.Is(err, sql.ErrNoRows) {
			return run, ErrNotFound
		}
		if err != nil {
			return run, err
		}
		if owner != actor || id != run.WorkflowID {
			return run, ErrNotFound
		}
		if err = json.Unmarshal(encoded, &run.RehearsalInput); err != nil {
			return run, err
		}
		if err = json.Unmarshal(decision, &run.Decision); err != nil {
			return run, err
		}
		if revision != run.ExpectedActive || request != run.RequestID || run.Decision.Version != run.ScheduleVersion || (start != nil && *start != run.RehearsalInput) {
			return run, ErrConflict
		}
		rev, err := loadRevision(ctx, tx, tenant, id, revision)
		if err != nil {
			return run, err
		}
		if start != nil && !workflow.Rehearsable(rev.Graph) {
			return run, ErrInput
		}
		outcomes := map[string]workflow.VoiceOutcome{}
		rows, err := tx.QueryContext(ctx, `SELECT sequence,node_id,outcome FROM v2_workflow.rehearsal_steps WHERE tenant_id=$1 AND request_id=$2 ORDER BY sequence`, tenant, request)
		if err != nil {
			return run, err
		}
		defer rows.Close()
		for rows.Next() {
			var prior RehearsalStep
			if err := rows.Scan(&prior.Sequence, &prior.NodeID, &prior.Outcome); err != nil {
				return run, err
			}
			if prior.Sequence != len(outcomes)+1 {
				return run, ErrConflict
			}
			if prior.Outcome == workflow.VoiceReviewed {
				prior.PromptDigest = run.PromptDigest
			}
			if step != nil && step.Sequence == prior.Sequence {
				if *step != prior {
					return run, ErrConflict
				}
				step = nil
			}
			outcomes[prior.NodeID] = prior.Outcome
		}
		if err := rows.Err(); err != nil {
			return run, err
		}
		if err := run.resolve(ctx, rev, outcomes); err != nil {
			return run, err
		}
		if prompt {
			if run.Status != "prompt_review" {
				return run, ErrConflict
			}
			err := tx.QueryRowContext(ctx, `SELECT audio FROM v2_workflow.rehearsals WHERE tenant_id=$1 AND request_id=$2`, tenant, request).Scan(&run.Audio)
			if err != nil {
				return run, err
			}
			if digest(run.Audio) != run.PromptDigest {
				return run, ErrConflict
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO v2_workflow.rehearsal_cues(tenant_id,request_id)
				VALUES($1,$2) ON CONFLICT DO NOTHING`, tenant, request); err != nil {
				return run, err
			}
		}
		if step == nil {
			return run, nil
		}
		if run.Sequence == 0 || step.Sequence != run.Sequence || step.NodeID != run.NodeID {
			return run, ErrConflict
		}
		if !slices.Contains(run.Choices, step.Outcome) {
			return run, ErrInput
		}
		expected := ""
		if run.Status == "prompt_review" {
			var fetched bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_workflow.rehearsal_cues
				WHERE tenant_id=$1 AND request_id=$2)`, tenant, request).Scan(&fetched); err != nil {
				return run, err
			}
			if !fetched {
				return run, ErrConflict
			}
			expected = run.PromptDigest
		}
		if step.PromptDigest != expected {
			return run, ErrConflict
		}
		outcomes[step.NodeID] = step.Outcome
		if err := run.resolve(ctx, rev, outcomes); err != nil {
			return run, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_workflow.rehearsal_steps(tenant_id,request_id,sequence,node_id,outcome)
            VALUES($1,$2,$3,$4,$5)`, tenant, request, step.Sequence, step.NodeID, step.Outcome)
		return run, err
	})
}
