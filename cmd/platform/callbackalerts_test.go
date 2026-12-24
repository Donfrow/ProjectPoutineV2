package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

func TestInstalledCallbackAlertRules(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated routing fixtures")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Fatal("unexpected database")
	}
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var s identity.Session
	var a callbackAlertRule
	err = db.QueryRowContext(ctx, `SELECT r.tenant_id,r.binding,r.workflow_id,r.revision,r.version,v.author_id
 FROM v2_workflow.alert_rules r JOIN v2_workflow.revisions v ON (v.tenant_id,v.workflow_id,v.number)=(r.tenant_id,r.workflow_id,r.revision)
 WHERE r.trigger_kind='position' LIMIT 1`).Scan(&s.TenantID, &a.Binding, &a.Workflow, &a.Revision, &a.Version, &s.UserID)
	if err != nil {
		t.Fatal(err)
	}
	pool := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET SESSION AUTHORIZATION v2_routing")
		return err
	}))
	defer pool.Close()
	if _, err := callbackDueTenants(ctx, pool, ""); err != nil {
		t.Fatal(err)
	}
	a.Trigger = "position"
	a.Threshold = 3
	a.Opens = time.Now().UTC()
	a.Closes = a.Opens.Add(time.Hour)
	if !a.valid() {
		t.Fatal("valid rule rejected")
	}
	save := func() (callbackAlertRule, error) {
		return routing.InTenant(ctx, pool, s.TenantID, func(tx *sql.Tx) (callbackAlertRule, error) { return saveCallbackAlert(ctx, tx, s, a) })
	}
	updated, err := save()
	if err != nil || updated.Version != a.Version+1 {
		t.Fatal("update", err)
	}
	if _, err = save(); !errors.Is(err, routing.ErrConflict) {
		t.Fatal("stale version", err)
	}
	var weeklyInstalled bool
	if err := db.QueryRowContext(ctx, `SELECT to_regprocedure('v2_workflow.validate_alert_weekly(jsonb)') IS NOT NULL`).Scan(&weeklyInstalled); err != nil {
		t.Fatal(err)
	}
	if weeklyInstalled {
		a.Version = updated.Version
		if err := json.Unmarshal([]byte(`{"zone":"America/Toronto","intervals":[{"day":2,"start":"09:00","end":"17:00"}]}`), &a.Weekly); err != nil {
			t.Fatal(err)
		}
		a.Weekly.Intervals = append(a.Weekly.Intervals, a.Weekly.Intervals[0])
		if _, err := save(); !errors.Is(err, errInput) {
			t.Fatal("overlap accepted", err)
		}
		a.Weekly.Intervals = a.Weekly.Intervals[:1]
		if _, err := save(); err != nil {
			t.Fatal("weekly schedule", err)
		}
		var zone string
		if err := db.QueryRowContext(ctx, `SELECT h.weekly->>'zone' FROM v2_workflow.alert_rules r JOIN v2_workflow.alert_hours h ON (h.tenant_id,h.id,h.revision)=(r.tenant_id,r.schedule_id,r.schedule_revision) WHERE r.tenant_id=$1 AND r.binding=$2 AND r.trigger_kind='position'`, s.TenantID, a.Binding).Scan(&zone); err != nil || zone != "America/Toronto" {
			t.Fatal("weekly round trip", zone, err)
		}
	}
	// Simulate a stale watch for the routing fixture's completed task.
	// The installed loop must remove it without replaying the alert.
	var task string
	if err = db.QueryRowContext(ctx, `INSERT INTO v2_workflow.alert_watches(tenant_id,task_id)
        SELECT tenant_id,callback_task FROM v2_voice.callback_requests WHERE tenant_id=$1 RETURNING task_id`, s.TenantID).Scan(&task); err != nil {
		t.Fatal(err)
	}
	loop, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); runCallbackAlerts(loop, pool) }()
	defer func() { stop(); <-done }()
	for {
		var checked bool
		err = db.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM v2_workflow.alert_watches
			WHERE tenant_id=$1 AND task_id=$2)`, s.TenantID, task).Scan(&checked)
		if err != nil {
			t.Fatal("worker cleanup", err)
		}
		if checked {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	stop()
	a.Version++
	if err = db.QueryRow("SELECT gen_random_uuid()").Scan(&s.TenantID); err != nil {
		t.Fatal(err)
	}
	if _, err = save(); err == nil {
		t.Fatal("foreign rule accepted")
	}
	a.Margin = 60
	if a.valid() {
		t.Fatal("empty opening window")
	}
}
