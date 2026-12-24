package voice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

// ConfigurePrivateCallbacks is startup-only. An explicitly commissioned binding
// must never fall back to a test recipient when its service is offline.
func (s *Store) ConfigurePrivateCallbacks(generation string) error {
	if generation != "" && !voicewire.IsUUID(generation) {
		return errors.New("invalid private callback binding")
	}
	s.privateCallbackBinding = generation
	return nil
}

func convertWorkflowCallback(ctx context.Context, tx *sql.Tx, b binding, call string, event voicewire.Event, result workflow.PreviewResult) (bool, error) {
	var confirmed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_voice.workflow_effects e
		JOIN v2_voice.calls c ON c.tenant_id=e.tenant_id AND c.id=e.call_id
		WHERE e.tenant_id=$1 AND c.binding=$2 AND e.call_id=$3 AND e.operation=$4
		  AND e.callback_queue_id=$5 AND e.node_id=$6 AND e.kind='menu' AND e.outcome='chosen'
		  AND c.state='parked' AND c.switched_end_at IS NULL AND c.interaction_id IS NULL
		  AND c.observation=$7 AND c.core_uuid=$8 AND c.caller_leg=$9
		  AND $10 BETWEEN e.activated_at AND e.deadline AND c.deadline>clock_timestamp())`,
		b.tenant, b.id, call, event.Workflow, b.queue, result.CallbackMenuNodeID,
		event.Observation, event.Core, event.Leg, event.At).Scan(&confirmed)
	if err != nil || !confirmed {
		return false, err
	}
	kind := "local_fixture"
	if b.privateCallback {
		var enabled bool
		if err := tx.QueryRowContext(ctx, "SELECT v2_voice.callback_return_ready($1,$2,$3,$4)", b.tenant, b.id, b.queue, call).Scan(&enabled); err != nil || !enabled {
			return false, err
		}
		kind = "private_sip"
	}
	source, callback, err := routing.ConvertQueueCallback(ctx, tx, b.tenant, b.queue, call, event.Workflow)
	if errors.Is(err, routing.ErrConflict) || errors.Is(err, routing.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO v2_voice.callback_requests
		(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,booked_for)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$10,$8,$9)`,
		b.tenant, event.Workflow, call, b.id, b.queue, source.ID, callback.ID, event.At, result.CallbackBookedFor, kind)
	if err != nil {
		return false, err
	}
	return true, saveCallbackVariables(ctx, tx, b.tenant, event.Workflow, callback.ID, result.CallbackVariables)
}

func saveCallbackVariables(ctx context.Context, tx *sql.Tx, tenant, request, task string, variables map[string]json.RawMessage) error {
	if variables == nil {
		variables = make(map[string]json.RawMessage)
	}
	encoded, err := workflow.EncodeCallbackVariables(variables)
	if _, err := tx.ExecContext(ctx, `SAVEPOINT callback_variables`); err != nil {
		return err
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_workflow.callback_variables (tenant_id,task_id,variables)
			VALUES ($1,$2,$3::jsonb)`, tenant, task, string(encoded))
	}
	if err != nil {
		// Neither the source values nor PostgreSQL detail belong in diagnostics.
		log.Printf("ERROR callback_variables_save_failed tenant=%s task=%s request=%s", tenant, task, request)
		if _, err := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT callback_variables`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v2_voice.callback_requests SET variables_saved=false
			WHERE tenant_id=$1 AND id=$2`, tenant, request); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `RELEASE SAVEPOINT callback_variables`)
	return err
}

func applyWorkflowCallbackConfirmation(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) error {
	var deadline time.Time
	var media, browser bool
	err := tx.QueryRowContext(ctx, `SELECT c.deadline,b.media_enabled,b.browser_enabled FROM v2_voice.workflow_effects e
		JOIN v2_voice.calls c ON c.tenant_id=e.tenant_id AND c.id=e.call_id
		JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
		WHERE e.tenant_id=$1 AND c.binding=$2 AND c.id=$3 AND e.operation=$4 AND e.callback_queue_id=$5`,
		b.tenant, b.id, event.CallID(), event.Workflow, b.queue).Scan(&deadline, &media, &browser)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = routePublishedVoice(ctx, tx, b, event.CallID(), deadline, media, browser, &event)
	return err
}

func claimCallbackRelease(ctx context.Context, tx *sql.Tx, b binding, claim voicewire.Claim) (voicewire.WorkflowCommand, error) {
	var command voicewire.WorkflowCommand
	err := tx.QueryRowContext(ctx, `WITH next AS (
		SELECT q.id,c.observation,c.core_uuid,c.caller_leg,c.deadline
		FROM v2_voice.callback_requests q
		JOIN v2_voice.calls c ON c.tenant_id=q.tenant_id AND c.id=q.call_id AND c.binding=q.binding
		JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
		JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
		JOIN v2_voice.workflow_runs r ON r.tenant_id=c.tenant_id AND r.call_id=c.id AND r.binding=c.binding
		WHERE q.tenant_id=$1 AND q.binding=$2 AND c.observation=$3 AND c.core_uuid=$4 AND q.queue_id=$5
		  AND b.enabled AND o.retired_at IS NULL AND q.release_claimed_at IS NULL AND r.status='callback_queued'
		  AND c.visit=1 AND c.state='parked' AND c.interaction_id IS NULL AND c.switched_end_at IS NULL
		  AND c.deadline>clock_timestamp()+interval '250 milliseconds'
		ORDER BY q.confirmed_at,q.id LIMIT 1
	) UPDATE v2_voice.callback_requests q SET release_claimed_at=clock_timestamp() FROM next n
	WHERE q.tenant_id=$1 AND q.id=n.id AND q.release_claimed_at IS NULL
	RETURNING q.release_operation,n.observation,n.core_uuid,n.caller_leg,n.deadline,q.id`,
		b.tenant, b.id, claim.Observation, claim.Core, b.queue).
		Scan(&command.Operation, &command.Observation, &command.Core, &command.Caller, &command.Deadline, &command.PriorOperation)
	if errors.Is(err, sql.ErrNoRows) {
		return voicewire.WorkflowCommand{}, nil
	}
	command.Kind = voicewire.WorkflowCallbackRelease
	return command, err
}

// recordCallbackInboundEnd keeps the first accepted native terminal fact after
// the source call and its delivery receipts have been pruned.
func recordCallbackInboundEnd(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) error {
	_, err := tx.ExecContext(ctx, `UPDATE v2_voice.callback_requests q SET inbound_ended_at=$8
		FROM v2_voice.calls c
		JOIN v2_voice.workflow_runs r ON r.tenant_id=c.tenant_id AND r.call_id=c.id AND r.binding=c.binding
		JOIN v2_routing.interactions source ON source.tenant_id=c.tenant_id AND source.queue_id=c.queue_id
		  AND source.external_id='voice:' || c.id::text AND source.state='callback_converted'
		JOIN v2_routing.interactions child ON child.tenant_id=source.tenant_id AND child.queue_id=source.queue_id
		  AND child.callback_source_id=source.id AND child.work_kind='callback' AND child.state='callback_waiting'
		WHERE q.tenant_id=$1 AND q.binding=$2 AND q.queue_id=$3 AND q.call_id=$4 AND q.inbound_ended_at IS NULL
		  AND c.tenant_id=q.tenant_id AND c.binding=q.binding AND c.queue_id=q.queue_id AND c.id=q.call_id
		  AND c.observation=$5 AND c.core_uuid=$6 AND c.caller_leg=$7 AND c.visit=1 AND c.interaction_id IS NULL
		  AND c.state='closed' AND c.switched_end_at=$8 AND c.switched_end_reason=$9 AND q.confirmed_at<=$8
		  AND r.status='callback_queued' AND source.id=q.source_task AND child.id=q.callback_task
		  AND child.external_id='callback:' || q.id::text`,
		b.tenant, b.id, b.queue, event.CallID(), event.Observation, event.Core, event.Leg, event.At, event.Reason)
	return err
}
