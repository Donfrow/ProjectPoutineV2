-- Run as v2_bootstrap after creating the dedicated v2_tenant_admin login.
BEGIN;
SET LOCAL lock_timeout='3s';
SET LOCAL ROLE v2_schema_owner;
CREATE SCHEMA IF NOT EXISTS v2_tenantadmin;
CREATE TABLE IF NOT EXISTS v2_tenantadmin.setup(
 tenant_id uuid PRIMARY KEY REFERENCES v2_identity.tenants ON DELETE CASCADE,
 owner_id uuid NOT NULL, revision bigint NOT NULL, config jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS v2_tenantadmin.audit(
 tenant_id uuid REFERENCES v2_identity.tenants ON DELETE CASCADE,
 revision bigint, actor uuid NOT NULL, section text NOT NULL, at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,revision)
);
ALTER TABLE v2_tenantadmin.setup ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_tenantadmin.setup FORCE ROW LEVEL SECURITY;
ALTER TABLE v2_tenantadmin.audit ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_tenantadmin.audit FORCE ROW LEVEL SECURITY;
DO $$
DECLARE t text;
BEGIN
 FOREACH t IN ARRAY ARRAY['v2_tenantadmin.setup','v2_tenantadmin.audit','v2_identity.sessions','v2_identity.users','v2_workflow.workflows'] LOOP
  EXECUTE format('DROP POLICY IF EXISTS setup_scope ON %s',t);
  EXECUTE format('CREATE POLICY setup_scope ON %s FOR %s TO v2_tenant_admin USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',t,case when t like 'v2_tenantadmin.%' then 'ALL' else 'SELECT' end);
 END LOOP;
END $$;
CREATE OR REPLACE VIEW v2_tenantadmin.resources WITH (security_barrier=true) AS
SELECT r.id,r.kind,r.name,coalesce(r.settings->>'number',r.settings->>'extension','') AS number,
 coalesce(d.settings->>'domain','') AS domain,r.revision
FROM v2_identity.console_telecom r
LEFT JOIN v2_identity.console_telecom t ON t.tenant_id=r.tenant_id AND t.kind='trunk' AND t.id::text=r.settings->>'trunk'
LEFT JOIN v2_identity.console_telecom d ON d.tenant_id=r.tenant_id AND d.kind='domain' AND d.id::text=coalesce(t.settings->>'domain',r.settings->>'domain')
WHERE r.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
AND (r.kind IN ('smsnumber','extension') OR (r.kind='did' AND NOT r.settings ? 'extension'));
GRANT USAGE ON SCHEMA v2_tenantadmin,v2_identity,v2_routing,v2_workflow TO v2_tenant_admin;
GRANT SELECT ON v2_tenantadmin.resources TO v2_tenant_admin;
GRANT SELECT,INSERT,UPDATE ON v2_tenantadmin.setup TO v2_tenant_admin;
GRANT SELECT,INSERT ON v2_tenantadmin.audit TO v2_tenant_admin;
GRANT SELECT(tenant_id,user_id,token_hash,expires_at) ON v2_identity.sessions TO v2_tenant_admin;
GRANT SELECT(id,name,slug,active) ON v2_identity.tenants TO v2_tenant_admin;
GRANT SELECT(tenant_id,id,email,role,display_name,active) ON v2_identity.users TO v2_tenant_admin;
GRANT SELECT(tenant_id,id,name,active,role,channel) ON v2_workflow.workflows TO v2_tenant_admin;
GRANT SELECT(tenant_id,id,name) ON v2_routing.queues TO v2_tenant_admin;
GRANT SELECT(tenant_id,queue_id,agent_id) ON v2_routing.queue_members TO v2_tenant_admin;
COMMIT;
