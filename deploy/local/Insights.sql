-- C9, INV-3, TOP-2. Run as bootstrap after routing, history and WorkerPool.
-- Readers never receive task subjects, contact fields, job payloads or grants
-- to read agent identities from the directory. Provision passwords separately.
BEGIN;
SET LOCAL search_path=pg_catalog;
SET LOCAL lock_timeout='3s';
SELECT pg_advisory_xact_lock(38210,7417);
DO $roles$
DECLARE reader text;
BEGIN
 FOREACH reader IN ARRAY ARRAY['v2_queue_insights','v2_delivery_health','v2_worker_health'] LOOP
   IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname=reader) THEN
     EXECUTE format('CREATE ROLE %I LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS',reader);
   END IF;
   IF NOT EXISTS(SELECT FROM pg_roles r WHERE r.rolname=reader AND r.rolcanlogin
      AND NOT (rolsuper OR rolinherit OR rolcreatedb OR rolcreaterole OR rolbypassrls OR rolreplication)
      AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid))) THEN
     RAISE EXCEPTION 'Unsafe insights reader';
   END IF;
   EXECUTE format('GRANT CONNECT ON DATABASE %I TO %I',current_database(),reader);
   EXECUTE format('ALTER ROLE %I IN DATABASE %I SET default_transaction_read_only=on',reader,current_database());
 END LOOP;
END;
$roles$;

SET LOCAL ROLE v2_schema_owner;
GRANT USAGE ON SCHEMA v2_routing TO v2_queue_insights,v2_delivery_health;
GRANT USAGE ON SCHEMA v2_history TO v2_delivery_health;
GRANT USAGE ON SCHEMA v2_worker TO v2_worker_health;

GRANT SELECT(tenant_id,id,queue_id,state,enqueued_at,assigned_agent_id,voice_deadline,work_kind)
 ON v2_routing.interactions TO v2_queue_insights;
GRANT SELECT(tenant_id,agent_id,slot_enabled) ON v2_routing.queue_members TO v2_queue_insights;
GRANT SELECT(tenant_id,agent_id,digital_max) ON v2_routing.agent_state TO v2_queue_insights;
GRANT SELECT(tenant_id,event_id,delivered_at,received_at,history_required,history_sequence)
 ON v2_routing.intake_outbox TO v2_delivery_health;
GRANT SELECT(tenant_id,id,occurred_at) ON v2_routing.outbox TO v2_delivery_health;
GRANT SELECT(tenant_id,event_id) ON v2_history.delivery,v2_history.events TO v2_delivery_health;
GRANT SELECT(tenant_id,id,state,due_at) ON v2_worker.jobs TO v2_worker_health;

-- Explicit SELECT policies are needed even on tables where the owner alone
-- previously had a permissive policy. Pin a restrictive tenant fence as well.
DO $policies$
DECLARE row_spec record;
BEGIN
 FOR row_spec IN SELECT * FROM (VALUES
  ('v2_routing.interactions','v2_queue_insights'),
  ('v2_routing.queue_members','v2_queue_insights'),
  ('v2_routing.agent_state','v2_queue_insights'),
  ('v2_routing.intake_outbox','v2_delivery_health'),
  ('v2_routing.outbox','v2_delivery_health'),
  ('v2_history.delivery','v2_delivery_health'),
  ('v2_history.events','v2_delivery_health'),
  ('v2_worker.jobs','v2_worker_health')
 ) x(rel,reader) LOOP
   IF NOT EXISTS(SELECT FROM pg_class c WHERE c.oid=row_spec.rel::regclass
         AND c.relowner='v2_schema_owner'::regrole AND c.relrowsecurity AND c.relforcerowsecurity) THEN
     RAISE EXCEPTION 'Insights require forced tenant row security';
   END IF;
   EXECUTE format('DROP POLICY IF EXISTS insights_read ON %s',row_spec.rel);
   EXECUTE format('DROP POLICY IF EXISTS insights_scope ON %s',row_spec.rel);
   EXECUTE format('CREATE POLICY insights_read ON %s FOR SELECT TO %I
       USING(tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',row_spec.rel,row_spec.reader);
   EXECUTE format('CREATE POLICY insights_scope ON %s AS RESTRICTIVE FOR SELECT TO %I
       USING(tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',row_spec.rel,row_spec.reader);
 END LOOP;
END;
$policies$;

-- Snapshot inputs are ordered before the bound, even on a large tenant.
CREATE INDEX IF NOT EXISTS insight_open_work ON v2_routing.interactions(tenant_id,enqueued_at,id)
 WHERE state IN ('pending','offered','connecting','active','wrap_up','callback_waiting',
                 'callback_offered','callback_reserved','callback_active','callback_wrap_up');
CREATE INDEX IF NOT EXISTS insight_member_slots ON v2_routing.queue_members(tenant_id,agent_id) WHERE slot_enabled;
CREATE INDEX IF NOT EXISTS insight_intake_handoff ON v2_routing.intake_outbox(tenant_id,received_at,event_id)
 WHERE delivered_at IS NULL;
CREATE INDEX IF NOT EXISTS insight_intake_publication ON v2_routing.intake_outbox(tenant_id,received_at,event_id)
 WHERE history_required;
CREATE INDEX IF NOT EXISTS insight_worker_due ON v2_worker.jobs(tenant_id,due_at,id) WHERE state<>'done';
COMMIT;
