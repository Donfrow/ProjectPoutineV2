package workflowauthor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"projectpoutinev2/internal/schedule"
	"projectpoutinev2/internal/workflow"
)

type RehearsalInput struct {
	RequestID       string `json:"requestId"`
	ExpectedActive  int64  `json:"expectedActive"`
	At              string `json:"at"`
	ScheduleID      string `json:"scheduleId"`
	ScheduleVersion int64  `json:"scheduleVersion"`
	PromptID        string `json:"promptId"`
	PromptVersion   int64  `json:"promptVersion"`
}

type RehearsalStep struct {
	Sequence     int                   `json:"sequence"`
	NodeID       string                `json:"nodeId"`
	Outcome      workflow.VoiceOutcome `json:"outcome"`
	PromptDigest string                `json:"promptDigest,omitempty"`
}

type Rehearsal struct {
	RehearsalInput
	WorkflowID   string                  `json:"workflowId"`
	Decision     schedule.Result         `json:"decision"`
	PromptDigest string                  `json:"promptDigest"`
	Status       string                  `json:"status"`
	Trace        []workflow.Visit        `json:"trace"`
	Sequence     int                     `json:"sequence,omitempty"`
	NodeID       string                  `json:"nodeId,omitempty"`
	Choices      []workflow.VoiceOutcome `json:"choices,omitempty"`
	QueueID      string                  `json:"queueId,omitempty"`
	Audio        []byte                  `json:"-"`
}

type RehearsalRef struct {
	WorkflowID string `json:"workflowId"`
	RequestID  string `json:"requestId"`
	Name       string `json:"name"`
	Revision   int64  `json:"revision"`
}
type RehearsalLibrary struct {
	Workflows []RehearsalRef `json:"workflows"`
	Saved     []RehearsalRef `json:"saved"`
	Full      bool           `json:"full"`
}

func rehearsalAccess(ctx context.Context, tx *sql.Tx, actor string) error {
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT v2_workflow.rehearsal_access($1)`, actor).Scan(&active); err != nil {
		return err
	}
	if !active {
		return ErrNotFound
	}
	return nil
}

func (s *Store) Rehearsals(ctx context.Context, tenant, actor string) (RehearsalLibrary, error) {
	return tenantTx(ctx, s.db, tenant, false, func(tx *sql.Tx) (RehearsalLibrary, error) {
		out := RehearsalLibrary{Workflows: []RehearsalRef{}, Saved: []RehearsalRef{}}
		if err := rehearsalAccess(ctx, tx, actor); err != nil {
			return out, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT w.id,w.name,w.active,r.snapshot,r.digest FROM v2_workflow.workflows w
            JOIN v2_workflow.revisions r ON (r.tenant_id,r.workflow_id,r.number)=(w.tenant_id,w.id,w.active)
            WHERE w.tenant_id=$1 AND w.channel='voice' AND w.role='standard' ORDER BY lower(w.name),w.id LIMIT 100`, tenant)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		for rows.Next() {
			var ref RehearsalRef
			var snapshot []byte
			var hash string
			if err := rows.Scan(&ref.WorkflowID, &ref.Name, &ref.Revision, &snapshot, &hash); err != nil {
				return out, err
			}
			var graph workflow.Graph
			if digest(snapshot) == hash && json.Unmarshal(snapshot, &graph) == nil && workflow.Rehearsable(graph) {
				out.Workflows = append(out.Workflows, ref)
			}
		}
		if err := rows.Err(); err != nil {
			return out, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) >= $2 FROM v2_workflow.rehearsals WHERE tenant_id=$1`, tenant, maxWorkflowRuns).Scan(&out.Full); err != nil {
			return out, err
		}
		saved, err := tx.QueryContext(ctx, `SELECT w.id,w.name,r.request_id,r.revision FROM v2_workflow.rehearsals r
            JOIN v2_workflow.workflows w ON (w.tenant_id,w.id)=(r.tenant_id,r.workflow_id)
            WHERE r.tenant_id=$1 AND r.actor_id=$2 ORDER BY r.created_at DESC LIMIT 100`, tenant, actor)
		if err != nil {
			return out, err
		}
		defer saved.Close()
		for saved.Next() {
			var ref RehearsalRef
			if err := saved.Scan(&ref.WorkflowID, &ref.Name, &ref.RequestID, &ref.Revision); err != nil {
				return out, err
			}
			out.Saved = append(out.Saved, ref)
		}
		return out, saved.Err()
	})
}

func admitRehearsal(ctx context.Context, tx *sql.Tx, tenant, actor, id string, in RehearsalInput) error {
	at, err := schedule.ParseInstant(in.At)
	if err != nil || in.ScheduleVersion < 1 || in.PromptVersion < 1 || !runUUID.MatchString(in.ScheduleID) || !runUUID.MatchString(in.PromptID) || in.ExpectedActive < 1 {
		return ErrInput
	}
	summary, err := findSummary(ctx, tx, tenant, id, true)
	if err != nil {
		return err
	}
	if summary.Active != in.ExpectedActive {
		return ErrConflict
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_workflow.rehearsals WHERE tenant_id=$1`, tenant).Scan(&count); err != nil {
		return err
	}
	if count >= maxWorkflowRuns {
		return ErrLimit
	}
	var calendar, audio []byte
	var cv, av int64
	err = tx.QueryRowContext(ctx, `SELECT * FROM v2_workflow.rehearsal_inputs($1,$2,$3)`, actor, in.ScheduleID, in.PromptID).Scan(&calendar, &cv, &audio, &av)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if cv != in.ScheduleVersion || av != in.PromptVersion {
		return ErrConflict
	}
	var definition schedule.Definition
	if err := json.Unmarshal(calendar, &definition); err != nil {
		return err
	}
	definition.ID, definition.Version = in.ScheduleID, cv
	decision, err := definition.Evaluate(at)
	if err != nil {
		return ErrInput
	}
	inputs, err := json.Marshal(in)
	if err != nil {
		return err
	}
	result, err := json.Marshal(decision)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO v2_workflow.rehearsals
      (tenant_id,request_id,workflow_id,revision,actor_id,inputs,calendar,decision,audio)
      VALUES($1,$2,$3,$4,$5,$6::jsonb,$7::jsonb,$8::jsonb,$9)`, tenant, in.RequestID, id, summary.Active, actor, inputs, calendar, result, audio)
	return err
}

func (r *Rehearsal) resolve(ctx context.Context, rev Revision, outcomes map[string]workflow.VoiceOutcome) error {
	result := workflow.Rehearse(ctx, rev.Graph, rev.Digest, r.Decision.Open, outcomes)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.Trace, r.Status, r.QueueID = result.Trace, result.Status, result.EnqueueQueueID
	r.Choices, r.NodeID, r.Sequence = nil, "", 0
	switch result.Status {
	case workflow.VoiceEffectPending:
		effect := result.PendingVoiceEffect
		r.NodeID, r.Sequence = effect.NodeID, len(outcomes)+1
		if effect.Kind == workflow.VoiceAudio {
			r.Status = "prompt_review"
			r.Choices = []workflow.VoiceOutcome{workflow.VoiceReviewed}
		} else {
			r.Status = "menu_choice"
			r.Choices = []workflow.VoiceOutcome{workflow.VoiceChosen, workflow.VoiceNoInput, workflow.VoiceInvalid}
			if effect.TwoChoices {
				r.Choices = append(r.Choices, workflow.VoiceAlternative)
			}
		}
	case workflow.EnqueuePlanned, "completed":
	default:
		return ErrInput
	}
	return nil
}
