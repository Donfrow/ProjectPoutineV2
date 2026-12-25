package main

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"
)

// TOP-5, INV-3. These fixtures run only inside the disposable core-services
// namespace. The same agent belongs to two queues and occupies one slot.
func testInsights(t *testing.T, f coreFixture) {
	t.Helper()
	ctx := t.Context()
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := f.db.ExecContext(ctx, q, args...)
		coreCheck(t, err)
	}
	var queue string
	coreCheck(t, f.db.QueryRowContext(ctx, `INSERT INTO v2_routing.queues(tenant_id,name)
  VALUES($1,'Additional synthetic queue') RETURNING id`, f.tenant).Scan(&queue))
	defer exec("DELETE FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2", f.tenant, queue)
	exec(`INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id)
  SELECT tenant_id,$3,agent_id FROM v2_routing.queue_members WHERE tenant_id=$1 AND queue_id=$2`, f.tenant, f.queue, queue)
	defer exec("DELETE FROM v2_routing.queue_members WHERE tenant_id=$1 AND queue_id=$2", f.tenant, queue)
	exec(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,assigned_agent_id,state,external_id,subject)
  SELECT tenant_id,queue_id,agent_id,'active','insights-busy','Synthetic subject'
  FROM v2_routing.queue_members WHERE tenant_id=$1 AND queue_id=$2`, f.tenant, queue)
	defer exec("DELETE FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$2", f.tenant, queue)
	// Hold the pending receipt until after this check. The published receipt
	// lacks a projection and the old receipt lies outside the reporting window.
	exec(`INSERT INTO v2_routing.intake_outbox(tenant_id,queue_id,external_id,subject,history_required,
       history_sequence,received_at,dispatch_after,delivered_at) VALUES
  ($1,$2,'insights-pending','Synthetic private',true,NULL,now()-interval '1 minute',now()+interval '1 hour',NULL),
  ($1,$2,'insights-published','Synthetic private',true,200,now(),NULL,now()),
  ($1,$2,'insights-old','Synthetic private',true,201,now()-interval '2 hours',NULL,now())`, f.tenant, queue)
	defer exec("DELETE FROM v2_routing.intake_outbox WHERE tenant_id=$1 AND queue_id=$2", f.tenant, queue)
	exec(`INSERT INTO v2_worker.jobs(tenant_id,id,interaction_id,kind,state,due_at)
   SELECT $1,gen_random_uuid(),$2,'interaction.completed',v,now()+interval '1 hour'
   FROM unnest(ARRAY['queued','retry','processing','failed','done']) v`, f.tenant, f.task)
	defer exec("DELETE FROM v2_worker.jobs WHERE tenant_id=$1 AND interaction_id=$2", f.tenant, f.task)

	var services map[string]bool
	f.call(f.admin, "admin/services", "", 200, &services)
	for _, tc := range []struct {
		mode, table, forbidden string
		expected               map[string]float64
	}{
		{"queue-insights", "v2_routing.interactions", "subject", map[string]float64{"queuesWithWork": 2, "pending": 1, "active": 1, "digitalCeiling": 1, "occupiedSlots": 1}},
		{"delivery-health", "v2_routing.intake_outbox", "external_id", map[string]float64{"eventsChecked": 4, "pendingIntake": 1, "awaitingPublication": 1, "awaitingProjection": 1}},
		{"worker-health", "v2_worker.jobs", "reason", map[string]float64{"queued": 1, "retry": 1, "dueNow": 0, "leased": 1, "expiredLeases": 0, "failed": 1}},
	} {
		mode := tc.mode
		if !services[mode] {
			t.Fatalf("missing %s service discovery", mode)
		}
		path := "admin/" + mode
		f.call(f.member, path, "", 403, nil)
		f.call(f.boss, path, "", 403, nil)
		f.call(f.admin, path+"?tenant="+f.other, "", 422, nil)
		for _, cookie := range []string{f.admin, f.foreign} {
			var raw json.RawMessage
			f.call(cookie, path, "", 200, &raw)
			var data map[string]any
			coreCheck(t, json.Unmarshal(raw, &data))
			stamp, ok := data["observedAt"].(string)
			if !ok || data["truncated"] != false {
				t.Fatalf("%s missing snapshot metadata", mode)
			}
			_, err := time.Parse(time.RFC3339Nano, stamp)
			coreCheck(t, err)
			for key, want := range tc.expected {
				if cookie == f.foreign {
					want = 0
				}
				if data[key] != want {
					t.Fatalf("%s %s got %v want %v", mode, key, data[key], want)
				}
			}
			for key, value := range data {
				if key == "observedAt" || key == "truncated" || value == nil {
					continue
				}
				if n, ok := value.(float64); !ok || n < 0 {
					t.Fatalf("%s non-metric field %s", mode, key)
				}
			}
		}
		// Use the real role directly. The tenant filter above is not enough
		// to establish that RLS hides the populated tenant for unfenced reads.
		db, err := sql.Open("pgx", coreFixtureDSN+coreRoles[mode])
		coreCheck(t, err)
		defer db.Close()
		err = tenantTx(ctx, db, f.other, func(tx *sql.Tx) error {
			var visible bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT tenant_id FROM "+tc.table+" WHERE tenant_id=$1)", f.tenant).Scan(&visible); err != nil {
				return err
			}
			if visible {
				t.Fatalf("%s crossed tenants", mode)
			}
			return nil
		})
		coreCheck(t, err)
		if _, err := db.ExecContext(ctx, "SELECT "+tc.forbidden+" FROM "+tc.table); err == nil {
			t.Fatalf("%s read forbidden column", mode)
		}
	}
	// Existing pooled connections must stop serving snapshots after an
	// accidental extra grant and resume only when the grant is withdrawn.
	exec("GRANT SELECT(reason) ON v2_worker.jobs TO v2_worker_health")
	f.call(f.admin, "admin/worker-health", "", 503, nil)
	f.call(f.admin, "admin/queue-insights", "", 200, nil)
	exec("REVOKE SELECT(reason) ON v2_worker.jobs FROM v2_worker_health")
	f.call(f.admin, "admin/worker-health", "", 200, nil)
	t.Log("INV-3 ACD-6 EVT-3 BWP-1 diagnostics, capacity deduplication, isolation, observation windows and permission drift passed")
}
