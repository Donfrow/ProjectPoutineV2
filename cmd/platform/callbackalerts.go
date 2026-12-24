package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"projectpoutinev2/internal/callbacknotification"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

// Retention also applies when no alert workflows have been configured.
func runCallbackRetention(ctx context.Context, db *sql.DB) {
	for ctx.Err() == nil {
		batch, cancel := context.WithTimeout(ctx, 5*time.Second)
		var installed bool
		err := db.QueryRowContext(batch, "SELECT to_regnamespace('v2_workflow') IS NOT NULL AND EXISTS(SELECT FROM pg_catalog.pg_proc WHERE pronamespace=to_regnamespace('v2_workflow') AND proname='expire_callback_variables' AND pronargs=0)").Scan(&installed)
		var removed int
		if err == nil && installed {
			err = db.QueryRowContext(batch, "SELECT v2_workflow.expire_callback_variables()").Scan(&removed)
		}
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Print("ERROR callback_variable_expiry_failed")
		}
		delay := time.Minute
		if removed == 128 {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func runCallbackAlerts(ctx context.Context, db *sql.DB) {
	w := callbacknotification.Worker{DB: db, Position: routing.SessionQueuePositionTx}
	var cursor string
	for ctx.Err() == nil {
		scan, cancel := context.WithTimeout(ctx, 3*time.Second)
		tenants, err := callbackDueTenants(scan, db, cursor)
		cancel()
		if err != nil {
			log.Print("callback_due_scan_failed")
		}
		if len(tenants) < 16 {
			cursor = ""
		} else {
			cursor = tenants[len(tenants)-1]
		}
		for _, tenant := range tenants {
			batch, stop := context.WithTimeout(ctx, 5*time.Second)
			_, err := routing.InTenant(batch, db, tenant, func(tx *sql.Tx) (int64, error) {
				return routing.AdmitDueBookings(batch, tx, tenant)
			})
			if err != nil {
				log.Printf("callback_booking_wake_failed tenant=%s", tenant)
			}
			if _, err = w.Sweep(batch, tenant, 8); err != nil {
				log.Printf("callback_alert_batch_failed tenant=%s", tenant)
			}
			stop()
			if ctx.Err() != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
func callbackDueTenants(ctx context.Context, db *sql.DB, cursor string) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT tenant_id FROM v2_workflow.callback_due_tenants(nullif($1,'')::uuid)", cursor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tenants []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		tenants = append(tenants, id)
	}
	return tenants, rows.Err()
}

type callbackAlertHours struct {
	Holidays  []string `json:"holidays,omitempty"`
	Zone      string   `json:"zone"`
	Intervals []struct {
		Day       int    `json:"day"`
		Start     string `json:"start"`
		End       string `json:"end"`
		Overnight bool   `json:"overnight,omitempty"`
	} `json:"intervals"`
}

type callbackAlertRule struct {
	Weekly            *callbackAlertHours `json:"weekly,omitempty"`
	Binding           string              `json:"binding"`
	Trigger           string              `json:"trigger"`
	Threshold         int                 `json:"threshold"`
	Standard          bool                `json:"standard,omitempty"`
	WorkflowVariable  string              `json:"workflowVariable,omitempty"`
	WorkflowThreshold int                 `json:"workflowThreshold,omitempty"`
	CampaignThreshold int                 `json:"campaignThreshold,omitempty"`
	Variable          string              `json:"variable"`
	Continue          bool                `json:"continueAfterPause"`
	Margin            int                 `json:"minutesBeforeClose"`
	Workflow          string              `json:"workflowId"`
	Revision          int64               `json:"revision"`
	Opens             time.Time           `json:"opens"`
	Closes            time.Time           `json:"closes"`
	Enabled           bool                `json:"enabled"`
	Version           int64               `json:"version"`
}

func (a callbackAlertRule) valid() bool {
	limit := 10000
	if a.Trigger == "estimated_wait" {
		limit = 1440
	}
	if !a.Standard {
		limit = 0
	}
	if a.WorkflowThreshold < 0 || a.WorkflowThreshold > limit || a.CampaignThreshold < 0 || a.CampaignThreshold > limit {
		return false
	}
	return (!a.Standard || a.Variable == "") && voicewire.IsUUID(a.Binding) && voicewire.IsUUID(a.Workflow) && a.Revision > 0 && a.Version >= 0 &&
		((a.Trigger == "position" && a.Threshold <= 10000) || (a.Trigger == "estimated_wait" && a.Threshold <= 1440)) && a.Threshold > 0 &&
		a.Margin >= 0 && a.Margin <= 1440 && !a.Opens.IsZero() && a.Opens.Add(time.Duration(a.Margin)*time.Minute).Before(a.Closes)
}
func (app *application) callbackAlertRoutes(m *http.ServeMux) {
	if os.Getenv("V2_CALLBACK_ALERTS") != "true" {
		return
	}
	const path = "/api/admin/callback-alerts"
	m.HandleFunc("GET "+path, app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		w.Header().Set("Cache-Control", "no-store")
		data, err := routing.InTenant(r.Context(), app.routingDB, s.TenantID, func(tx *sql.Tx) (json.RawMessage, error) {
			var out []byte
			err := tx.QueryRowContext(r.Context(), `SELECT jsonb_build_object(
   'bindings',coalesce((SELECT jsonb_agg(jsonb_build_object('binding',binding,'queue',queue_id)) FROM v2_voice.workflow_bindings WHERE tenant_id=$1 AND callback_enabled),'[]'),
   'rules',coalesce((SELECT jsonb_agg(jsonb_build_object('binding',a.binding,'trigger',a.trigger_kind,'threshold',a.threshold,
   'standard',coalesce((to_jsonb(a)->>'use_defaults')::boolean,false),
   'workflowVariable',coalesce(to_jsonb(a)->>'workflow_variable',''),
   'workflowThreshold',coalesce((to_jsonb(a)->>'workflow_threshold')::integer,0),
   'campaignThreshold',coalesce((to_jsonb(a)->>'campaign_threshold')::integer,0),
   'variable',coalesce(a.threshold_variable,''),'continueAfterPause',a.continue_after_pause,'minutesBeforeClose',a.minutes_before_close,
   'workflowId',a.workflow_id,'revision',a.revision, 'enabled',a.enabled,'weekly',to_jsonb(h)->'weekly','opens',h.opens,'closes',h.closes,'version',a.version,
   'incomplete',(SELECT count(*) FROM v2_workflow.alert_fires f WHERE f.tenant_id=a.tenant_id AND f.rule_id=a.id AND f.completed_at IS NULL)))
   FROM v2_workflow.alert_rules a JOIN v2_workflow.alert_hours h ON
    (h.tenant_id,h.id,h.revision)=(a.tenant_id,a.schedule_id,a.schedule_revision) WHERE a.tenant_id=$1),'[]'))`, s.TenantID).Scan(&out)
			return out, err
		})
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, data)
	}))
	m.HandleFunc("POST "+path, mutation(app, "admin", 200, func(r *http.Request, s identity.Session, a callbackAlertRule) (any, error) {
		if a.Standard {
			a.Threshold = 3
			if a.Trigger == "estimated_wait" {
				a.Threshold = 15
			}
		}
		if !a.valid() {
			return nil, errInput
		}
		return routing.InTenant(r.Context(), app.routingDB, s.TenantID, func(tx *sql.Tx) (callbackAlertRule, error) {
			return saveCallbackAlert(r.Context(), tx, s, a)
		})
	}))
}

func saveCallbackAlert(ctx context.Context, tx *sql.Tx, s identity.Session, a callbackAlertRule) (callbackAlertRule, error) {
	var snapshot []byte
	var digest string
	var graph workflow.Graph
	if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE v2_callback_alert"); err != nil {
		return a, err
	}
	err := tx.QueryRowContext(ctx, `SELECT v.snapshot,v.digest FROM v2_workflow.workflows w JOIN v2_workflow.revisions v
 ON (v.tenant_id,v.workflow_id,v.number)=(w.tenant_id,w.id,w.active)
 WHERE w.tenant_id=$1 AND w.id=$2 AND w.active=$3 AND w.channel='digital' AND w.role='callbackAlert'`, s.TenantID, a.Workflow, a.Revision).Scan(&snapshot, &digest)
	sum := sha256.Sum256(snapshot)
	if err != nil || hex.EncodeToString(sum[:]) != digest || json.Unmarshal(snapshot, &graph) != nil || len(workflow.ValidateCallbackAlert(graph)) != 0 {
		return a, errInput
	}
	schedule := workflow.CallbackAlertSchedule(graph)
	if _, err = tx.ExecContext(ctx, "SET LOCAL ROLE v2_routing"); err != nil {
		return a, err
	}
	var version int64
	err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT version FROM v2_workflow.alert_rules WHERE tenant_id=$1 AND binding=$2 AND trigger_kind=$3),0)
 FROM v2_voice.workflow_bindings WHERE tenant_id=$1 AND binding=$2 AND callback_enabled`, s.TenantID, a.Binding, a.Trigger).Scan(&version)
	if err != nil || version != a.Version {
		return a, routing.ErrConflict
	}
	var hours int64
	fields, value := "", ""
	args := []any{s.TenantID, schedule, a.Opens, a.Closes}
	if a.Weekly != nil {
		var available, valid bool
		if err := tx.QueryRowContext(ctx, `SELECT to_regprocedure('v2_workflow.validate_alert_weekly(jsonb)') IS NOT NULL`).Scan(&available); err != nil {
			return a, err
		}
		if !available {
			return a, errInput
		}
		raw, err := json.Marshal(a.Weekly)
		if err != nil {
			return a, errInput
		}
		if err = tx.QueryRowContext(ctx, `SELECT v2_workflow.validate_alert_weekly($1::jsonb)`, string(raw)).Scan(&valid); err != nil {
			return a, err
		}
		if !valid {
			return a, errInput
		}
		fields, value = ",weekly", ",$5::jsonb"
		args = append(args, string(raw))
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO v2_workflow.alert_hours(tenant_id,id,revision,opens,closes,enabled`+fields+`)
 SELECT $1::uuid,$2::uuid,coalesce(max(revision),0)+1,$3,$4,true`+value+` FROM v2_workflow.alert_hours WHERE tenant_id=$1 AND id=$2 RETURNING revision`, args...).Scan(&hours)
	if err != nil {
		return a, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO v2_workflow.alert_rules AS x(tenant_id,binding,trigger_kind,threshold,threshold_variable,continue_after_pause,minutes_before_close,workflow_id,revision,schedule_id,schedule_revision,enabled,edited_by,edited_at)
 VALUES($1,$2,$3,$4,nullif($5,''),$6,$7,$8,$9,$10,$11,$12,$13,clock_timestamp())
 ON CONFLICT(tenant_id,binding,trigger_kind) DO UPDATE SET threshold=excluded.threshold,threshold_variable=excluded.threshold_variable,
 continue_after_pause=excluded.continue_after_pause,minutes_before_close=excluded.minutes_before_close,workflow_id=excluded.workflow_id,
 revision=excluded.revision,schedule_id=excluded.schedule_id,schedule_revision=excluded.schedule_revision,enabled=excluded.enabled,
 version=x.version+1,edited_by=excluded.edited_by,edited_at=excluded.edited_at WHERE x.version=$14 RETURNING version`,
		s.TenantID, a.Binding, a.Trigger, a.Threshold, a.Variable, a.Continue, a.Margin, a.Workflow, a.Revision, schedule, hours, a.Enabled, s.UserID, a.Version).Scan(&a.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return a, routing.ErrConflict
	}
	if err != nil {
		return a, errInput
	}
	var installed bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM pg_catalog.pg_attribute WHERE attrelid='v2_workflow.alert_rules'::regclass AND attname='use_defaults' AND NOT attisdropped)").Scan(&installed); err != nil {
		return a, err
	}
	if installed {
		_, err = tx.ExecContext(ctx, `UPDATE v2_workflow.alert_rules SET use_defaults=$4,workflow_variable=nullif($6,''),
 workflow_threshold=nullif($7::integer,0),campaign_threshold=nullif($8::integer,0)
 WHERE tenant_id=$1 AND binding=$2 AND trigger_kind=$3 AND version=$5`, s.TenantID, a.Binding, a.Trigger, a.Standard, a.Version, a.WorkflowVariable, a.WorkflowThreshold, a.CampaignThreshold)
		if err != nil {
			return a, errInput
		}
	} else if a.Standard || a.WorkflowVariable != "" {
		return a, errInput
	}
	return a, err
}
