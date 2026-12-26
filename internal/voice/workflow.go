package voice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
	_ "time/tzdata"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

// routePublishedVoice evaluates only the publication captured by the operator's
// binding. It records the terminal result in the same transaction as admission.
func routePublishedVoice(ctx context.Context, tx *sql.Tx, b binding, call string, deadline time.Time, media, browser bool, proof *voicewire.Event) (bool, error) {
	var snapshot []byte
	var digest, status string
	var pinned, effectsEnabled, voicemailEnabled, callbackEnabled, mixed bool
	var customerZone, businessZone string
	var now time.Time
	err := tx.QueryRowContext(ctx, `SELECT p.binding IS NOT NULL,p.snapshot,coalesce(p.digest,''),coalesce(r.status,''),
		coalesce(p.effects_enabled,false),coalesce(p.voicemail_enabled,false),coalesce(p.callback_enabled,false),
		coalesce((to_jsonb(b)->>'local_mixed_ivr')::boolean,false),
		coalesce(p.booking_customer_zone,''),coalesce(p.booking_business_zone,''),clock_timestamp()
		FROM v2_voice.bindings b
		LEFT JOIN v2_voice.workflow_bindings p ON b.tenant_id=p.tenant_id AND b.generation=p.binding AND b.queue_id=p.queue_id
		LEFT JOIN v2_voice.workflow_runs r ON r.tenant_id=p.tenant_id AND r.binding=p.binding AND r.call_id=$3
		WHERE b.tenant_id=$1 AND b.generation=$2 AND b.queue_id=$4`, b.tenant, b.id, call, b.queue).
		Scan(&pinned, &snapshot, &digest, &status, &effectsEnabled, &voicemailEnabled, &callbackEnabled, &mixed, &customerZone, &businessZone, &now)
	if err != nil || (status != "" && status != "running") {
		return true, err
	}
	if !pinned {
		// Missing mixed publication must never bypass the IVR into a queue.
		return mixed, nil
	}
	var live bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_voice.calls c
		JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
		JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
		WHERE c.tenant_id=$1 AND c.binding=$2 AND c.id=$3 AND c.visit=1 AND c.state='parked'
		  AND c.interaction_id IS NULL AND c.switched_end_at IS NULL AND o.retired_at IS NULL
		  AND b.enabled AND c.deadline=$4 AND c.deadline>clock_timestamp()+interval '250 milliseconds')`,
		b.tenant, b.id, call, deadline).Scan(&live)
	if err != nil || !live {
		return true, err
	}

	status = "evaluation_error"
	trace := []workflow.Visit{}
	var graph workflow.Graph
	if json.Unmarshal(snapshot, &graph) == nil && graph.Channel == "voice" {
		// Do not run even the live queue arm of a mixed publication unless
		// this generation explicitly opted in. A private recipient is never
		// interchangeable with the local fixture, including after restart.
		if workflow.MixedVoice(graph) != mixed ||
			mixed && (!effectsEnabled || !callbackEnabled || !voicemailEnabled || b.privateCallback) {
			return true, saveWorkflowRun(ctx, tx, b, call, status, trace)
		}
		if mixed {
			for _, target := range workflow.VoiceQueueTargets(graph) {
				if target.QueueID != b.queue {
					return true, saveWorkflowRun(ctx, tx, b, call, "queue_unavailable", trace)
				}
			}
		}
		validate := workflow.ValidateSynthetic
		var outcomes map[string]workflow.VoiceOutcome
		if effectsEnabled {
			validate = workflow.ValidateVoiceGraph
			var waiting, expired bool
			outcomes, waiting, expired, err = readWorkflowEffects(ctx, tx, b, call)
			if err != nil || waiting {
				return true, err
			}
			if expired {
				_, err := tx.ExecContext(ctx, `UPDATE v2_voice.workflow_runs SET status='evaluation_error'
					WHERE tenant_id=$1 AND call_id=$2 AND status='running'`, b.tenant, call)
				return true, err
			}
		}
		evaluate := workflow.Preview
		if len(validate(graph)) != 0 {
			if !callbackEnabled || !effectsEnabled || len(workflow.ValidateBookedVoiceGraph(graph)) != 0 {
				return true, saveWorkflowRun(ctx, tx, b, call, status, trace)
			}
			// An unknown configured customer zone must never fall back to business time.
			zone := businessZone
			if customerZone != "" {
				zone = customerZone
			}
			var loc *time.Location
			if zone != "" && zone != "Local" {
				loc, _ = time.LoadLocation(zone)
			}
			evaluate = func(ctx context.Context, input workflow.PreviewInput) workflow.PreviewResult {
				return workflow.PlanBookedVoice(ctx, input, workflow.CallbackBookingPreviewPolicy{Now: now, BusinessZone: loc})
			}
		}
		at := deadline.Add(-voicewire.ParkLimit).UTC()
		preview := workflow.PreviewInput{Graph: graph, ExpectedDigest: digest,
			VoiceReceivedAt: &at, VoiceEffects: effectsEnabled, VoiceOutcomes: outcomes}
		result := evaluate(ctx, preview)
		if result.Status == workflow.CallbackPlanned {
			if !callbackEnabled || proof == nil || result.CallbackQueueID != b.queue {
				return true, saveWorkflowRun(ctx, tx, b, call, status, result.Trace)
			}
			converted, err := convertWorkflowCallback(ctx, tx, b, call, *proof, result)
			if err != nil {
				return true, err
			}
			if converted {
				return true, saveWorkflowRun(ctx, tx, b, call, "callback_queued", result.Trace)
			}
			preview.CallbackFailed = true
			result = evaluate(ctx, preview)
		}
		if result.Trace != nil {
			trace = result.Trace
		}
		switch result.Status {
		case workflow.VoiceEffectPending:
			if result.PendingVoiceEffect != nil && len(outcomes) < workflow.MaxVoiceEffectsPerPath {
				effect := result.PendingVoiceEffect
				if effect.Kind == workflow.VoiceVoicemail && !voicemailEnabled {
					return true, saveWorkflowRun(ctx, tx, b, call, "evaluation_error", trace)
				}
				if effect.QueueID != "" && effect.QueueID != b.queue {
					return true, saveWorkflowRun(ctx, tx, b, call, "queue_unavailable", trace)
				}
				if effect.CallbackQueueID != "" && (!callbackEnabled || effect.CallbackQueueID != b.queue) {
					return true, saveWorkflowRun(ctx, tx, b, call, "queue_unavailable", trace)
				}
				if err := saveWorkflowRun(ctx, tx, b, call, "running", trace); err != nil {
					return true, err
				}
				insert, err := tx.ExecContext(ctx, `WITH limits AS (SELECT clock_timestamp() AS now)
					INSERT INTO v2_voice.workflow_effects (tenant_id,call_id,node_id,kind,deadline,resume_at,two_choices,target_queue_id,callback_queue_id)
					SELECT $1,$2,$3,$4,least($5::timestamptz-interval '500 milliseconds',now+$6::bigint*interval '1 millisecond'),
					  CASE WHEN $7::bigint>0 THEN now+$7::bigint*interval '1 millisecond' END,$8,NULLIF($9,'')::uuid,NULLIF($10,'')::uuid FROM limits
					WHERE now + ($7::bigint+650)*interval '1 millisecond' < $5::timestamptz`, b.tenant, call,
					effect.NodeID, effect.Kind, deadline, effect.Timeout.Milliseconds(), effect.Delay.Milliseconds(), effect.TwoChoices, effect.QueueID, effect.CallbackQueueID)
				if err != nil {
					return true, err
				}
				count, err := insert.RowsAffected()
				if err != nil {
					return true, err
				}
				if count == 1 {
					if effect.CallbackQueueID != "" {
						// Until the failure path attaches this exact task to the call,
						// the Router's native-call predicate keeps it out of matching.
						_, err = routing.EnqueueVoice(ctx, tx, b.tenant, b.queue, call, deadline, media, browser)
					}
					return true, err
				}
				return true, saveWorkflowRun(ctx, tx, b, call, "evaluation_error", trace)
			}
		case "completed":
			status = "declined"
		case workflow.EnqueuePlanned:
			status = "queue_unavailable"
			if result.EnqueueQueueID == b.queue {
				item, err := routing.EnqueueVoice(ctx, tx, b.tenant, b.queue, call, deadline, media, browser)
				if err != nil {
					return true, err
				}
				if item.State != "pending" {
					return true, saveWorkflowRun(ctx, tx, b, call, status, trace)
				}
				if err := attachVoiceInteraction(ctx, tx, b, call, item.ID); err != nil {
					return true, err
				}
				status = "enqueued"
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	return true, saveWorkflowRun(ctx, tx, b, call, status, trace)
}

func saveWorkflowRun(ctx context.Context, tx *sql.Tx, b binding, call, status string, trace []workflow.Visit) error {
	wireTrace, err := json.Marshal(trace)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO v2_voice.workflow_runs (tenant_id,call_id,binding,status,trace)
		VALUES ($1,$2,$3,$4,$5::jsonb) ON CONFLICT (tenant_id,call_id) DO UPDATE SET status=excluded.status,trace=excluded.trace
		WHERE workflow_runs.status='running' AND workflow_runs.binding=excluded.binding`, b.tenant, call, b.id, status, string(wireTrace))
	return err
}

func attachVoiceInteraction(ctx context.Context, tx *sql.Tx, b binding, call, interaction string) error {
	result, err := tx.ExecContext(ctx, `UPDATE v2_voice.calls SET interaction_id=$4
		WHERE tenant_id=$1 AND binding=$2 AND id=$3 AND interaction_id IS NULL`, b.tenant, b.id, call, interaction)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errors.Join(err, routing.ErrConflict)
	}
	return nil
}

type WorkflowRun struct {
	CallID    string           `json:"callId"`
	Revision  int64            `json:"revision"`
	Digest    string           `json:"digest"`
	Status    string           `json:"status"`
	Trace     []workflow.Visit `json:"trace"`
	CreatedAt time.Time        `json:"createdAt"`
}

func (s *Store) WorkflowRuns(ctx context.Context, tenant, workflowID string) ([]WorkflowRun, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]WorkflowRun, error) {
		rows, err := tx.QueryContext(ctx, `SELECT r.call_id,p.revision,p.digest,r.status,r.trace,r.created_at
			FROM v2_voice.workflow_runs r JOIN v2_voice.workflow_bindings p ON p.tenant_id=r.tenant_id AND p.binding=r.binding
			WHERE r.tenant_id=$1 AND p.workflow_id=$2 ORDER BY r.created_at DESC,r.call_id DESC LIMIT 50`, tenant, workflowID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		runs := []WorkflowRun{}
		for rows.Next() {
			var run WorkflowRun
			var trace []byte
			if err := rows.Scan(&run.CallID, &run.Revision, &run.Digest, &run.Status, &trace, &run.CreatedAt); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(trace, &run.Trace); err != nil {
				return nil, err
			}
			run.CreatedAt = run.CreatedAt.UTC()
			runs = append(runs, run)
		}
		return runs, rows.Err()
	})
}
