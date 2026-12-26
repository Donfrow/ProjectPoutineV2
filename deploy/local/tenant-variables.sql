-- VKD-1/4, INV-3. Tenant Admin and Workflow expose only the data needed
-- to check declarations and preview the saved draft. No session grants.
BEGIN;
SET LOCAL lock_timeout='3s';
SET LOCAL ROLE v2_schema_owner;
DO $scope$
DECLARE t regclass;
BEGIN
 FOREACH t IN ARRAY ARRAY['v2_tenantadmin.setup'::regclass,'v2_workflow.workflows'::regclass,'v2_workflow.revisions'::regclass] LOOP
  IF NOT EXISTS (SELECT FROM pg_class WHERE oid=t AND relrowsecurity AND relforcerowsecurity) THEN
   RAISE EXCEPTION 'Variable dependencies require forced row security';
  END IF;
  EXECUTE format('DROP POLICY IF EXISTS variable_scope ON %s',t);
  EXECUTE format('CREATE POLICY variable_scope ON %s FOR SELECT TO v2_schema_owner USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',t);
 END LOOP;
END $scope$;

-- Missing visibility is a dependency failure, never evidence of no use.
CREATE OR REPLACE FUNCTION v2_workflow.require_variable_scope()
RETURNS void LANGUAGE plpgsql STABLE SET search_path=pg_catalog AS $check$
BEGIN
 IF current_user <> 'v2_schema_owner' OR 3 <> (
   SELECT count(*) FROM pg_class c JOIN pg_policy p ON p.polrelid=c.oid
   WHERE c.oid IN ('v2_tenantadmin.setup'::regclass,'v2_workflow.workflows'::regclass,'v2_workflow.revisions'::regclass)
    AND row_security_active(c.oid) AND c.relforcerowsecurity AND p.polname='variable_scope'
    AND p.polcmd='r' AND p.polpermissive AND p.polroles=ARRAY['v2_schema_owner'::regrole::oid]
    AND pg_get_expr(p.polqual,p.polrelid) =
     '(tenant_id = (NULLIF(current_setting(''app.current_tenant''::text, true), ''''::text))::uuid)'
 ) THEN RAISE EXCEPTION 'Check variable scope policies' USING ERRCODE='42501'; END IF;
END $check$;
REVOKE ALL ON FUNCTION v2_workflow.require_variable_scope() FROM PUBLIC;

CREATE OR REPLACE FUNCTION v2_workflow.variable_kinds_v1()
RETURNS TABLE (name text,kind text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $types$
BEGIN
 PERFORM v2_workflow.require_variable_scope();
 RETURN QUERY
 SELECT x->>'Name',x->>'Kind'
 FROM v2_tenantadmin.setup s CROSS JOIN LATERAL
 jsonb_array_elements(nullif(s.config->'Variables','null'::jsonb)) x
 WHERE s.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid;
END
$types$;
REVOKE ALL ON FUNCTION v2_workflow.variable_kinds_v1() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.variable_kinds_v1() TO v2_workflow;

CREATE OR REPLACE FUNCTION v2_workflow.variable_graphs_v1(requested uuid)
RETURNS TABLE (workflow_id uuid,name text,revision bigint,active boolean,head boolean,digest text,snapshot bytea)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $graphs$
BEGIN
 PERFORM v2_workflow.require_variable_scope();
 RETURN QUERY
 SELECT w.id,w.name,n.number,n.number=w.active,n.number=w.head,r.digest,r.snapshot
 FROM v2_workflow.workflows w
 CROSS JOIN LATERAL (SELECT w.head AS number UNION SELECT w.active WHERE w.active>0) n
 LEFT JOIN v2_workflow.revisions r ON r.tenant_id=w.tenant_id AND r.workflow_id=w.id AND r.number=n.number
 WHERE w.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
 AND (requested IS NULL OR w.id=requested AND n.number=w.head)
 ORDER BY w.id,n.number DESC LIMIT 201;
END
$graphs$;
REVOKE ALL ON FUNCTION v2_workflow.variable_graphs_v1(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.variable_graphs_v1(uuid) TO v2_tenant_admin;
COMMIT;
