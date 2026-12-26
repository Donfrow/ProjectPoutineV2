package voice

import (
	"context"
	"database/sql"
	"errors"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

// Both admission and evaluation must leave the original native receipt window
// open. A finalized voicemail upload has more time to arrive than a menu fact.
const workflowReceiptCutoff = `e.deadline + CASE WHEN e.kind='voicemail'
	THEN interval '1250 milliseconds' ELSE interval '750 milliseconds' END`

func readWorkflowEffects(ctx context.Context, tx *sql.Tx, b binding, call string) (map[string]workflow.VoiceOutcome, bool, bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT node_id,CASE WHEN resume_at IS NULL OR resume_at<=clock_timestamp() THEN outcome END,
		`+workflowReceiptCutoff+`<=clock_timestamp()
		FROM v2_voice.workflow_effects e WHERE tenant_id=$1 AND call_id=$2`, b.tenant, call)
	if err != nil {
		return nil, false, false, err
	}
	defer rows.Close()
	result := make(map[string]workflow.VoiceOutcome)
	for rows.Next() {
		var node string
		var outcome sql.NullString
		var expired bool
		if err := rows.Scan(&node, &outcome, &expired); err != nil {
			return nil, false, false, err
		}
		if !outcome.Valid {
			return nil, !expired, expired, nil
		}
		result[node] = workflow.VoiceOutcome(outcome.String)
	}
	return result, false, false, rows.Err()
}

func (s *Store) ClaimWorkflowEffect(ctx context.Context, claim voicewire.Claim) (voicewire.WorkflowCommand, error) {
	b, err := s.resolveBinding(ctx, claim.Binding)
	if err != nil {
		return voicewire.WorkflowCommand{}, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (voicewire.WorkflowCommand, error) {
		if command, err := claimCallbackRelease(ctx, tx, b, claim); err != nil || command.Operation != "" {
			return command, err
		}
		var command voicewire.WorkflowCommand
		err := tx.QueryRowContext(ctx, `WITH next AS (
			SELECT e.operation,c.observation,c.core_uuid,c.caller_leg FROM v2_voice.workflow_effects e
			JOIN v2_voice.workflow_runs r ON r.tenant_id=e.tenant_id AND r.call_id=e.call_id
			JOIN v2_voice.calls c ON c.tenant_id=r.tenant_id AND c.id=r.call_id AND c.binding=r.binding
			JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
			JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
			WHERE e.tenant_id=$1 AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4
			  AND r.status='running' AND c.state='parked' AND c.visit=1 AND c.switched_end_at IS NULL AND c.interaction_id IS NULL
			  AND b.enabled AND o.retired_at IS NULL AND e.outcome IS NULL AND e.claimed_at IS NULL
			  AND (e.kind<>'voicemail' OR (SELECT count(*) FROM v2_voice.voicemail_assets a WHERE a.tenant_id=e.tenant_id
			      AND a.purged_at IS NULL AND a.expires_at>clock_timestamp())<$5)
			  AND e.deadline>clock_timestamp()+CASE e.kind WHEN 'audio' THEN interval '1100 milliseconds'
			    WHEN 'musicOnHold' THEN interval '2500 milliseconds' WHEN 'voicemail' THEN interval '3600 milliseconds'
			    ELSE interval '500 milliseconds' END
			ORDER BY e.created_at,e.operation LIMIT 1
		) UPDATE v2_voice.workflow_effects e SET claimed_at=clock_timestamp() FROM next n
		WHERE e.tenant_id=$1 AND e.operation=n.operation AND e.claimed_at IS NULL
			  RETURNING e.operation,n.observation,n.core_uuid,n.caller_leg,e.kind,e.deadline,e.two_choices`, b.tenant, b.id, claim.Observation, claim.Core, voicemailQuota).
			Scan(&command.Operation, &command.Observation, &command.Core, &command.Caller, &command.Kind, &command.Deadline, &command.TwoChoices)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return command, err
	})
}

func confirmWorkflowEffect(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) (string, error) {
	if event.Kind == "workflow_armed" {
		result, err := tx.ExecContext(ctx, `UPDATE v2_voice.workflow_effects e SET activated_at=$7
			FROM v2_voice.workflow_runs r JOIN v2_voice.calls c ON c.tenant_id=r.tenant_id AND c.id=r.call_id AND c.binding=r.binding
			WHERE e.tenant_id=$1 AND r.tenant_id=e.tenant_id AND r.call_id=e.call_id AND c.binding=$2 AND c.observation=$3
			  AND c.core_uuid=$4 AND c.caller_leg=$5 AND e.operation=$6 AND e.kind='menu' AND r.status='running'
			  AND c.state='parked' AND c.visit=1 AND c.switched_end_at IS NULL AND c.interaction_id IS NULL
			  AND e.outcome IS NULL AND e.activated_at IS NULL AND $7::timestamptz BETWEEN e.claimed_at AND e.deadline
			  AND e.deadline>clock_timestamp()`, b.tenant, b.id, event.Observation, event.Core, event.Leg, event.Workflow, event.At)
		return workflowEffectReceipt(result, err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE v2_voice.workflow_effects e SET outcome=$7
		FROM v2_voice.workflow_runs r JOIN v2_voice.calls c ON c.tenant_id=r.tenant_id AND c.id=r.call_id AND c.binding=r.binding
		WHERE e.tenant_id=$1 AND r.tenant_id=e.tenant_id AND r.call_id=e.call_id AND c.binding=$2 AND c.observation=$3
		  AND c.core_uuid=$4 AND c.caller_leg=$5 AND e.operation=$6 AND e.outcome IS NULL AND r.status='running'
		  AND c.state='parked' AND c.visit=1 AND c.switched_end_at IS NULL AND c.interaction_id IS NULL
		  AND clock_timestamp()<least(e.deadline+interval '750 milliseconds',c.deadline)
		  AND $8::timestamptz>=e.claimed_at-interval '100 milliseconds'
		  AND ((e.kind='audio' AND $7='played' AND $8<=e.deadline) OR
		       (e.kind='musicOnHold' AND $7='elapsed' AND $8 BETWEEN e.claimed_at+interval '1900 milliseconds' AND e.deadline) OR
		       (e.kind='menu' AND $8::timestamptz>=e.activated_at AND
		         ((($7 IN ('chosen','invalid') OR (e.two_choices AND $7='alternative')) AND $8<=e.deadline) OR
		          ($7='no_input' AND $8 BETWEEN e.deadline AND least(e.deadline+interval '750 milliseconds',c.deadline)))))`,
		b.tenant, b.id, event.Observation, event.Core, event.Leg, event.Workflow, event.Reason, event.At)
	outcome, err := workflowEffectReceipt(result, err)
	if err == nil && outcome == "accepted" && event.Reason == "chosen" {
		err = applyWorkflowCallbackConfirmation(ctx, tx, b, event)
	}
	return outcome, err
}

func workflowEffectReceipt(result sql.Result, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return "retired", err
	}
	return "accepted", nil
}
