-- Optional local DID admission. Install as v2_bootstrap after tenant-admin.sql
-- and the base voice schema. Legacy generations keep all three columns NULL.
BEGIN;
SET LOCAL lock_timeout='3s';
SET LOCAL ROLE v2_schema_owner;
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS tenant_did_id uuid;
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS tenant_setup_revision bigint
    CONSTRAINT inbound_setup_pair CHECK ((tenant_setup_revision IS NULL AND tenant_did_id IS NULL)
      OR (tenant_setup_revision IS NOT NULL AND tenant_setup_revision > 0 AND tenant_did_id IS NOT NULL));
ALTER TABLE v2_voice.calls ADD COLUMN IF NOT EXISTS tenant_decision text
    CHECK (tenant_decision IN ('deny','queue','workflow'));

-- The definer owns the schemas but still observes FORCE RLS. The routing
-- service receives no direct access to the directory or setup tables.
DO $$
DECLARE t text;
BEGIN
 FOREACH t IN ARRAY ARRAY['v2_tenantadmin.setup','v2_voice.workflow_bindings','v2_workflow.workflows'] LOOP
  EXECUTE format('DROP POLICY IF EXISTS inbound_settings_scope ON %s',t);
  EXECUTE format('CREATE POLICY inbound_settings_scope ON %s FOR SELECT TO v2_schema_owner
   USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',t);
 END LOOP;
END $$;

CREATE OR REPLACE FUNCTION v2_voice.inbound_settings(request_tenant uuid, request_binding uuid)
RETURNS TABLE(routing jsonb)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp
AS $$
 WITH authorized AS (
   SELECT s.config->'Routing' AS routing, b.tenant_did_id, b.queue_id,
          d.revision AS did_revision, p.workflow_id, p.revision AS workflow_revision
   FROM v2_voice.bindings b
   JOIN v2_identity.tenants t ON t.id=b.tenant_id AND t.active
   JOIN v2_tenantadmin.setup s ON s.tenant_id=b.tenant_id AND s.revision=b.tenant_setup_revision
   JOIN v2_tenantadmin.resources d ON d.id=b.tenant_did_id AND d.kind='did'
   LEFT JOIN v2_voice.workflow_bindings p ON p.tenant_id=b.tenant_id AND p.binding=b.generation
   LEFT JOIN v2_workflow.workflows w ON w.tenant_id=b.tenant_id AND w.id=p.workflow_id
   WHERE b.tenant_id=request_tenant AND b.generation=request_binding AND b.enabled
     AND b.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
     AND NOT b.local_callback_offers AND NOT b.local_callback_reservations
     AND b.transfer_agent_id IS NULL AND b.transfer_queue_id IS NULL
     AND (p.binding IS NULL OR (NOT p.callback_enabled AND p.queue_id=b.queue_id
          AND w.active=p.revision AND w.channel='voice' AND w.role='standard'))
     AND NOT EXISTS (
       SELECT FROM jsonb_array_elements(nullif(s.config#>'{People,Skills}','null')) skill
       WHERE skill->'Queues' ? b.queue_id::text
     )
 ), candidates AS (
   SELECT a.*, r.item, count(*) OVER () AS matches
   FROM authorized a
   CROSS JOIN LATERAL jsonb_array_elements(nullif(a.routing->'Routes','null')) r(item)
   WHERE r.item->>'ResourceID'=a.tenant_did_id::text
 )
 SELECT c.routing FROM candidates c
 WHERE c.matches=1 AND c.item->>'Revision'=c.did_revision::text
   AND (SELECT bool_and(CASE target->>'Kind'
       WHEN '' THEN target->>'ID'='' AND target->>'Revision'=''
       WHEN 'queue' THEN target->>'ID'=c.queue_id::text AND target->>'Revision'=''
       WHEN 'workflow' THEN c.workflow_id IS NOT NULL AND target->>'ID'=c.workflow_id::text
            AND target->>'Revision'=c.workflow_revision::text
       ELSE false END IS TRUE)
       AND bool_or(target->>'Kind'<>'')
       AND (bool_or(target->>'Kind'='workflow')=(c.workflow_id IS NOT NULL))
       FROM (VALUES (c.item->'Open'),(c.item->'Closed')) endpoints(target))
$$;
REVOKE ALL ON FUNCTION v2_voice.inbound_settings(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.inbound_settings(uuid,uuid) TO v2_routing;

-- An older platform must never treat a managed generation as a legacy route.
CREATE OR REPLACE FUNCTION v2_voice.guard_inbound_admission()
RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
 IF EXISTS (SELECT FROM v2_voice.bindings b WHERE b.generation=NEW.binding
             AND b.tenant_id=NEW.tenant_id AND b.tenant_did_id IS NOT NULL) THEN
   RAISE EXCEPTION 'Managed voice inlet requires a tenant admission decision';
 END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_voice.guard_inbound_admission() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_inbound_admission ON v2_voice.calls;
CREATE TRIGGER guard_inbound_admission BEFORE INSERT ON v2_voice.calls
 FOR EACH ROW WHEN (NEW.state='parked' AND NEW.tenant_decision IS NULL)
 EXECUTE FUNCTION v2_voice.guard_inbound_admission();
COMMIT;
