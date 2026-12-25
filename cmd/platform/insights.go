package main

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"projectpoutinev2/internal/identity"
)

// INV-3. The readiness check uses the same closed list of readable columns
// and role-specific tenant policies as the deployed reader. An accidental
// grant or a missing tenant policy makes a snapshot unavailable, never empty.
func insightCheck(mode string) string {
	var relations string
	switch mode {
	case "queue-insights":
		relations = `
 ('v2_routing.interactions','tenant_id id queue_id state enqueued_at assigned_agent_id voice_deadline work_kind'),
 ('v2_routing.queue_members','tenant_id agent_id slot_enabled'),
 ('v2_routing.agent_state','tenant_id agent_id digital_max')`
	case "delivery-health":
		relations = `
 ('v2_routing.intake_outbox','tenant_id event_id delivered_at received_at history_required history_sequence'),
 ('v2_routing.outbox','tenant_id id occurred_at'),
 ('v2_history.delivery','tenant_id event_id'),
 ('v2_history.events','tenant_id event_id')`
	case "worker-health":
		relations = `('v2_worker.jobs','tenant_id id state due_at')`
	default:
		panic("unknown insights profile")
	}
	return `current_setting('transaction_read_only')='on' AND (
 WITH required(rel,fields) AS (VALUES ` + relations + `)
 SELECT NOT EXISTS (
   SELECT FROM required q JOIN pg_class c ON c.oid=q.rel::regclass
    WHERE c.relowner<>'v2_schema_owner'::regrole OR NOT c.relforcerowsecurity OR NOT row_security_active(c.oid)
      OR NOT has_schema_privilege(c.relnamespace,'USAGE') OR has_schema_privilege(c.relnamespace,'CREATE')
      OR EXISTS (SELECT FROM unnest(string_to_array(q.fields,' ')) f WHERE NOT has_column_privilege(c.oid,f,'SELECT'))
      OR (SELECT count(*) FROM pg_policy p WHERE p.polrelid=c.oid AND p.polcmd='r'
           AND p.polroles=ARRAY[r.oid] AND ((p.polpermissive AND p.polname='insights_read')
                    OR (NOT p.polpermissive AND p.polname='insights_scope')))<>2
 ) AND NOT EXISTS (
   SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
   LEFT JOIN required q ON c.oid=q.rel::regclass
   WHERE left(n.nspname,3)='v2_' AND c.relkind IN ('r','p','v','m','f')
   AND (has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER')
     OR has_any_column_privilege(c.oid,'INSERT,UPDATE,REFERENCES')
     OR (has_any_column_privilege(c.oid,'SELECT') AND (q.rel IS NULL OR EXISTS (
       SELECT FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
       AND a.attname<>ALL(string_to_array(q.fields,' ')) AND has_column_privilege(c.oid,a.attnum,'SELECT')))))
 ))`
}

// ACD-6, CAP-1. Every enabled member contributes a single digital ceiling
// regardless of queue count. Include busy agents whose membership changed.
// Never advertise configured ceilings or exclusive holds as free slots.
const queueInsights = `
 WITH open_items AS MATERIALIZED (
  SELECT queue_id,state,enqueued_at,assigned_agent_id,voice_deadline,work_kind
    FROM v2_routing.interactions WHERE tenant_id=$2
     AND state IN ('pending','offered','connecting','active','wrap_up','callback_waiting',
                   'callback_offered','callback_reserved','callback_active','callback_wrap_up')
    ORDER BY enqueued_at,id LIMIT 2001
 ), work AS MATERIALIZED (SELECT * FROM open_items LIMIT 2000),
 members AS MATERIALIZED (
  SELECT DISTINCT agent_id FROM v2_routing.queue_members WHERE tenant_id=$2 AND slot_enabled
    ORDER BY agent_id LIMIT 2001
 ), agents AS (
  (SELECT agent_id FROM members LIMIT 2000)
  UNION SELECT assigned_agent_id FROM work WHERE assigned_agent_id IS NOT NULL
 )
 SELECT statement_timestamp() AS "observedAt",
  (SELECT count(*)>2000 FROM members) OR (SELECT count(*)>2000 FROM open_items) AS truncated,
  count(DISTINCT queue_id) AS "queuesWithWork",
  count(*) FILTER (WHERE state='pending') AS pending,
  count(*) FILTER (WHERE state='callback_waiting') AS "callbacksWaiting",
  count(*) FILTER (WHERE state IN ('offered','callback_offered')) AS offered,
  count(*) FILTER (WHERE state IN ('connecting','callback_reserved')) AS connecting,
  count(*) FILTER (WHERE state IN ('active','callback_active')) AS active,
  count(*) FILTER (WHERE state IN ('wrap_up','callback_wrap_up')) AS "wrapUp",
  floor(extract(epoch FROM statement_timestamp()-min(enqueued_at) FILTER (WHERE state='pending'))) AS "oldestPendingSeconds",
  count(assigned_agent_id) AS "occupiedSlots",
  count(*) FILTER (WHERE assigned_agent_id IS NOT NULL AND (voice_deadline IS NOT NULL OR work_kind<>'standard')) AS "exclusiveAssignments",
  (SELECT coalesce(sum(coalesce(s.digital_max,1)),0) FROM agents a
    LEFT JOIN v2_routing.agent_state s ON s.tenant_id=$2 AND s.agent_id=a.agent_id) AS "digitalCeiling"
 FROM work`

// INT-4/5, EVT-3. Router handoff, relay acknowledgement and projection
// are independent. A projection can arrive before its relay mark is committed.
const deliveryHealth = `
 WITH handoffs AS MATERIALIZED (
  SELECT received_at FROM v2_routing.intake_outbox WHERE tenant_id=$2 AND delivered_at IS NULL
    ORDER BY received_at,event_id LIMIT 2001
 ), receipts AS MATERIALIZED (
  SELECT event_id,history_sequence IS NOT NULL AS published FROM v2_routing.intake_outbox
   WHERE tenant_id=$2 AND history_required AND received_at>=statement_timestamp()-interval '1 hour'
    AND received_at<=statement_timestamp() ORDER BY received_at DESC,event_id DESC LIMIT 2001
 ), routed AS MATERIALIZED (
  SELECT id FROM v2_routing.outbox WHERE tenant_id=$2 AND occurred_at>=statement_timestamp()-interval '1 hour'
    AND occurred_at<=statement_timestamp() ORDER BY occurred_at DESC,id DESC LIMIT 2001
 ), sample AS (
  (SELECT event_id,published FROM receipts LIMIT 2000)
  UNION ALL
  SELECT o.id,d.event_id IS NOT NULL FROM (SELECT id FROM routed LIMIT 2000) o
    LEFT JOIN v2_history.delivery d ON d.tenant_id=$2 AND d.event_id=o.id
 )
 SELECT statement_timestamp() AS "observedAt",
  (SELECT count(*)>2000 FROM handoffs) OR (SELECT count(*)>2000 FROM receipts)
      OR (SELECT count(*)>2000 FROM routed) AS truncated,
  (SELECT least(count(*),2000) FROM handoffs) AS "pendingIntake",
  (SELECT floor(extract(epoch FROM statement_timestamp()-min(received_at))) FROM handoffs) AS "oldestHandoffSeconds",
  count(*) AS "eventsChecked",
  count(*) FILTER (WHERE NOT published) AS "awaitingPublication",
  count(*) FILTER (WHERE published AND e.event_id IS NULL) AS "awaitingProjection"
 FROM sample s LEFT JOIN v2_history.events e ON e.tenant_id=$2 AND e.event_id=s.event_id`

// BWP-1/2. A processing job remains in-flight until its lease expires.
// Opening the panel never stages, claims or retries work.
const workerHealth = `
 WITH unfinished AS MATERIALIZED (
  SELECT state,due_at FROM v2_worker.jobs WHERE tenant_id=$2 AND state<>'done'
    ORDER BY due_at,id LIMIT 2001
 )
 SELECT statement_timestamp() AS "observedAt", (SELECT count(*)>2000 FROM unfinished) AS truncated,
  count(*) FILTER (WHERE state='queued') AS queued,
  count(*) FILTER (WHERE state='retry') AS retry,
  count(*) FILTER (WHERE state IN ('queued','retry') AND due_at<=statement_timestamp()) AS "dueNow",
  count(*) FILTER (WHERE state='processing' AND due_at>statement_timestamp()) AS leased,
  count(*) FILTER (WHERE state='processing' AND due_at<=statement_timestamp()) AS "expiredLeases",
  count(*) FILTER (WHERE state='failed') AS failed
 FROM (SELECT * FROM unfinished LIMIT 2000) jobs`

func insightRoutesFor(mode string) func(*application, coreBinder) {
	query := map[string]string{"queue-insights": queueInsights, "delivery-health": deliveryHealth, "worker-health": workerHealth}[mode]
	if query == "" {
		panic("unknown insights profile")
	}
	return func(app *application, bind coreBinder) {
		// Recheck policy and grant integrity in the same statement snapshot as
		// the aggregate. The only SQL fragments are compiled profile constants.
		statement := "SELECT to_jsonb(snapshot) FROM (" + query + `) snapshot WHERE EXISTS (
 SELECT FROM pg_roles r WHERE r.rolname=current_user AND current_user=$1::name AND current_user=session_user
 AND r.rolcanlogin AND NOT (r.rolsuper OR r.rolinherit OR r.rolreplication OR r.rolcreatedb OR r.rolcreaterole OR r.rolbypassrls)
 AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid))
 AND ` + insightCheck(mode) + ")"
		bind(mode, "GET /api/admin/"+mode, "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
			if r.URL.RawQuery != "" || r.URL.ForceQuery {
				writeError(w, errInput)
				return
			}
			var result json.RawMessage
			err := tenantTx(r.Context(), app.coreDB, s.TenantID, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(r.Context(), "SET LOCAL statement_timeout='2s'"); err != nil {
					return err
				}
				return tx.QueryRowContext(r.Context(), statement, coreRoles[mode], s.TenantID).Scan(&result)
			})
			if err != nil {
				writeError(w, errCoreDB)
				return
			}
			write(w, http.StatusOK, result)
		})
	}
}
