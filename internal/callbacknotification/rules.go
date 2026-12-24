package callbacknotification

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"

	"projectpoutinev2/internal/workflow"
)

// A variable is a source, not a cap on a literal. The first threshold spent
// before a customer pause is the restart point when continuation is off.
func (r *Rule) variableThreshold(raw json.RawMessage, first int) bool {
	var value int
	if json.Unmarshal(raw, &value) != nil || !r.Trigger.validThreshold(value) {
		return false
	}
	r.CurrentThreshold, r.OriginalThreshold = value, value
	if first > 0 && !r.ContinueAfterPause {
		r.OriginalThreshold = first
	}
	return true
}

func (d *decision) rules(ctx context.Context, tx *sql.Tx, waiting WaitingSnapshot, binding string) ([]Rule, map[string]workflow.Graph, map[string]string, error) {
	// Older installations have only literals and variable thresholds.
	defaults := "false,0,0,'',false"
	approved := "(w.id,w.active)=(r.workflow_id,r.revision)"
	d.references = map[string]bool{}
	if d.hasDefaults {
		defaults = `r.use_defaults,coalesce(r.workflow_threshold,r.campaign_threshold,cv.remembered_position),
 coalesce(r.workflow_threshold,r.campaign_threshold,cv.remembered_wait),
 CASE WHEN r.workflow_threshold IS NOT NULL THEN 'workflow' WHEN r.campaign_threshold IS NOT NULL THEN 'campaign' ELSE cv.defaults_source END,
 coalesce(cv.variables ? r.workflow_variable,false)`
		approved = `CASE WHEN cv.variables ? r.workflow_variable THEN w.id::text=cv.variables->>r.workflow_variable
 ELSE (w.id,w.active)=(r.workflow_id,r.revision) END`
	}
	hours, resolve := "h.opens,h.closes,h.enabled", ""
	args := []any{d.tenant, binding, d.task, waiting.CustomerEpisode}
	if d.hasWeekly {
		hours = "coalesce(active.span[1],h.opens),coalesce(active.span[2],h.closes),h.enabled AND active.span IS NOT NULL"
		resolve = " CROSS JOIN LATERAL v2_workflow.callback_alert_window(h.weekly,$5,h.opens,h.closes) AS active(span)"
		args = append(args, waiting.Window.AsOf)
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.trigger_kind,r.threshold,coalesce(r.threshold_variable,''),r.continue_after_pause,
 r.minutes_before_close,w.id,w.active,r.schedule_id,r.schedule_revision,`+hours+`,v.snapshot,v.digest,
 coalesce((SELECT min(f.threshold) FROM v2_workflow.alert_fires f WHERE (f.tenant_id,f.task_id,f.rule_id,f.episode)=
 (r.tenant_id,$3,r.id,$4)),0),
 coalesce((SELECT f.lowest FROM v2_workflow.alert_thresholds f WHERE (f.tenant_id,f.task_id,f.rule_id)=
 (r.tenant_id,$3,r.id) AND f.episode<$4 ORDER BY episode DESC LIMIT 1),0),
 coalesce((SELECT f.threshold FROM v2_workflow.alert_fires f WHERE (f.tenant_id,f.task_id,f.rule_id)=
 (r.tenant_id,$3,r.id) AND f.episode<$4 ORDER BY f.episode,f.threshold DESC LIMIT 1),0),`+defaults+`
 FROM v2_workflow.alert_rules r
 JOIN v2_workflow.callback_variables cv ON (cv.tenant_id,cv.task_id)=(r.tenant_id,$3)
 JOIN v2_workflow.workflows w ON w.tenant_id=r.tenant_id AND `+approved+`
 JOIN v2_workflow.revisions v ON (v.tenant_id,v.workflow_id,v.number)=(w.tenant_id,w.id,w.active)
 JOIN v2_workflow.alert_hours h ON (h.tenant_id,h.id,h.revision)=(r.tenant_id,r.schedule_id,r.schedule_revision)`+resolve+`
 WHERE r.tenant_id=$1 AND r.binding=$2 AND w.channel='digital' AND w.role='callbackAlert'
 AND r.enabled`,
		args...)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	var rules []Rule
	graphs := map[string]workflow.Graph{}
	sources := map[string]string{}
	for rows.Next() {
		var r Rule
		var raw []byte
		var variable, digest string
		var fired, prior, first int
		var scheduleEnabled bool
		var standard, reference bool
		var position, minutes int
		var source string
		if err = rows.Scan(&r.ID, &r.Trigger, &r.OriginalThreshold, &variable, &r.ContinueAfterPause, &r.MinutesBeforeClose,
			&r.WorkflowID, &r.WorkflowRevision, &r.Workflow.ScheduleID, &r.Workflow.ScheduleRevision, &r.Hours.OpenedAt, &r.Hours.ClosesAt,
			&scheduleEnabled, &raw, &digest, &fired, &prior, &first, &standard, &position, &minutes, &source, &reference); err != nil {
			return nil, nil, nil, err
		}
		hash := sha256.Sum256(raw)
		var graph workflow.Graph
		if hex.EncodeToString(hash[:]) != digest || json.Unmarshal(raw, &graph) != nil || graph.Revision != "r"+strconv.FormatInt(r.WorkflowRevision, 10) ||
			len(workflow.ValidateCallbackAlert(graph)) != 0 || workflow.CallbackAlertSchedule(graph) != r.Workflow.ScheduleID {
			continue
		}
		r.Workflow.TenantID = d.tenant
		r.Workflow.ID, r.Workflow.Revision, r.Workflow.Channel, r.Workflow.Role, r.Workflow.Approved = r.WorkflowID, r.WorkflowRevision, graph.Channel, graph.Role, true
		r.Hours.TenantID, r.Hours.ScheduleID, r.Hours.Revision = d.tenant, r.Workflow.ScheduleID, r.Workflow.ScheduleRevision
		r.Hours.Window, r.Hours.Complete = waiting.Window, true
		r.Hours.Open = scheduleEnabled && !waiting.Window.AsOf.Before(r.Hours.OpenedAt) && waiting.Window.AsOf.Before(r.Hours.ClosesAt)
		r.Hours.OpenedAt, r.Hours.ClosesAt = r.Hours.OpenedAt.UTC(), r.Hours.ClosesAt.UTC()
		r.Version = 1
		sources[r.ID] = "literal"
		if standard {
			if variable != "" {
				continue
			}
			r.OriginalThreshold = position
			if r.Trigger == EstimatedWait {
				r.OriginalThreshold = minutes
			}
			sources[r.ID] = source
		}
		r.CurrentThreshold = r.OriginalThreshold
		if variable != "" {
			if !r.variableThreshold(d.variables[variable], first) {
				continue
			}
			sources[r.ID] = "variable"
		}
		// A lowered literal may now be below every mark for this episode.
		// Preserve the durable marks, but only pass applicable marks to Eligible.
		if fired > r.OriginalThreshold {
			fired = 0
		}
		effective := min(r.CurrentThreshold, r.OriginalThreshold)
		if fired > 0 {
			effective = min(effective, fired)
		}
		if prior > 0 && r.ContinueAfterPause {
			effective = min(effective, prior)
		}
		if waiting.CustomerEpisode > 0 && !r.ContinueAfterPause && fired == 0 {
			effective = r.OriginalThreshold
			r.CurrentThreshold = effective
		}
		r.Watermark = Watermark{Scope: waiting.Scope, RuleID: r.ID, Trigger: r.Trigger, PolicyVersion: r.Version,
			Episode: waiting.CustomerEpisode, ResumeID: waiting.CustomerResumeID, OriginalThreshold: r.OriginalThreshold,
			EffectiveThreshold: effective, FiredThreshold: fired}
		graphs[r.ID] = graph
		d.digests[r.ID] = digest
		d.references[r.ID] = reference
		rules = append(rules, r)
	}
	if err = rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	for i := range rules {
		r := &rules[i]
		err = tx.QueryRowContext(ctx, `INSERT INTO v2_workflow.alert_thresholds AS t(tenant_id,task_id,rule_id,episode,lowest)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT(tenant_id,task_id,rule_id,episode)
		DO UPDATE SET lowest=least(t.lowest,excluded.lowest) RETURNING lowest`, d.tenant, d.task, r.ID, waiting.CustomerEpisode, r.Watermark.EffectiveThreshold).Scan(&r.Watermark.EffectiveThreshold)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	return rules, graphs, sources, nil
}

func (d decision) lockPolicy(ctx context.Context, tx *sql.Tx, f Fence) error {
	var ok bool
	args := []any{d.tenant, f.RuleID, f.WorkflowID, f.WorkflowRevision, f.ScheduleID, f.ScheduleRevision, d.digests[f.RuleID], d.binding}
	query := `SELECT coalesce(v2_workflow.lock_alert_policy($1,$2,$3,$4,$5,$6,$7,$8),false)`
	if d.references[f.RuleID] {
		query = `SELECT coalesce(v2_workflow.lock_alert_reference($1,$9,$2,$3,$4,$5,$6,$7,$8),false)`
		args = append(args, d.task)
	}
	err := tx.QueryRowContext(ctx, query, args...).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("alert approval changed")
	}
	return nil
}

// The lease and waiting revision must still be current. A rule may change
// only its own delta. Other variables, including opaque secure markers, survive.
func (d decision) finish(ctx context.Context, tx *sql.Tx, intent Intent, delta map[string]json.RawMessage) error {
	raw, err := json.Marshal(delta)
	if err != nil {
		return err
	}
	var ok bool
	err = tx.QueryRowContext(ctx, `SELECT true FROM v2_workflow.alert_watches w
 JOIN v2_routing.interactions i ON i.tenant_id=w.tenant_id AND i.id=w.task_id
 JOIN v2_voice.bindings b ON b.tenant_id=w.tenant_id AND b.generation=$6 AND b.enabled AND b.local_callback_offers
 WHERE w.tenant_id=$1 AND w.task_id=$2 AND w.lease=$3 AND least(w.lease_until,$5)>clock_timestamp()
 AND i.state='callback_waiting' AND i.revision=$4 FOR UPDATE OF w`, d.tenant, d.task, d.token, intent.Fence.WaitingVersion, intent.ValidUntil, d.binding).Scan(&ok)
	if err != nil {
		return err
	}
	var remaining int
	err = tx.QueryRowContext(ctx, `UPDATE v2_workflow.alert_fires SET completed_at=clock_timestamp()
 WHERE tenant_id=$1 AND task_id=$2 AND intent=$3 AND completed_at IS NULL
 RETURNING 1`, d.tenant, d.task, intent.ID).Scan(&remaining)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE v2_workflow.callback_variables v SET variables=v.variables || $3::jsonb
 WHERE tenant_id=$1 AND task_id=$2 AND NOT EXISTS(
 SELECT FROM jsonb_object_keys($3::jsonb) k WHERE k ~ '^(system[._]|schedule[.])' OR jsonb_typeof(v.variables->k)='object')`, d.tenant, d.task, string(raw))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("alert delta rejected")
	}
	return nil
}
