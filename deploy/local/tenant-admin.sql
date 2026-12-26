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

-- DPL-3. Identity receives only the tenant's dialing rules, never setup
-- credentials, routing or staff profiles. The gateway gets a typed decision.
DROP POLICY IF EXISTS dial_scope ON v2_tenantadmin.setup;
CREATE POLICY dial_scope ON v2_tenantadmin.setup FOR SELECT TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE OR REPLACE FUNCTION v2_identity.dial_inputs(t uuid, fingerprint bytea, subject uuid)
RETURNS TABLE(agent uuid, station uuid, entitled boolean, revision bigint, rules jsonb)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='500ms' AS $$
BEGIN
 IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
    OR octet_length(fingerprint) IS DISTINCT FROM 32 THEN RETURN; END IF;
 -- Re-evaluate expiry after any wait for logout. subject=NULL always
 -- denotes the caller, and only an Admin can name a different user.
 PERFORM FROM v2_identity.sessions s WHERE s.tenant_id=t AND s.token_hash=fingerprint FOR KEY SHARE;
 IF NOT FOUND THEN RETURN; END IF;
 RETURN QUERY
 SELECT u.id, a.id, (c.quality IS NULL OR c.channels ? 'Voice') AND NOT coalesce(c.archived,false),
        coalesce(greatest(d.revision,(d.config->>'EditRevision')::bigint),0),
        coalesce(d.config->'Dialing','null'::jsonb)
 FROM v2_identity.sessions s
 JOIN v2_identity.tenants tenant ON tenant.id=s.tenant_id AND tenant.active
 JOIN v2_identity.users actor ON actor.tenant_id=t AND actor.id=s.user_id AND actor.active
 JOIN v2_identity.users u ON u.tenant_id=t AND u.id=coalesce(subject,actor.id) AND u.active AND u.role='agent'
 JOIN v2_identity.agent_stations a ON a.tenant_id=t AND a.user_id=u.id
 LEFT JOIN v2_identity.console_tenants c ON c.tenant_id=t
 LEFT JOIN v2_tenantadmin.setup d ON d.tenant_id=t
 WHERE s.tenant_id=t AND s.token_hash=fingerprint AND s.expires_at>clock_timestamp()
  AND ((subject IS NULL AND actor.role='agent') OR (subject IS NOT NULL AND actor.role='admin'));
END $$;
REVOKE ALL ON FUNCTION v2_identity.dial_inputs(uuid,bytea,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.dial_inputs(uuid,bytea,uuid) TO v2_identity;

-- VOX-3. Only the reservation creator can submit. No destination, session
-- credential or switch configuration is kept in the operational record.
CREATE TABLE IF NOT EXISTS v2_identity.manual_calls (
 tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id) ON DELETE CASCADE,
 user_id uuid NOT NULL, operation_id uuid NOT NULL, station_id uuid NOT NULL,
 lease_id uuid NOT NULL, route_id uuid NOT NULL, policy_revision bigint NOT NULL,
 request_mac bytea NOT NULL CHECK(octet_length(request_mac)=32),
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','submitted','rejected')),
 setup_leg uuid, created_at timestamptz NOT NULL DEFAULT clock_timestamp(), settled_at timestamptz,
 PRIMARY KEY(tenant_id,user_id,operation_id),
 CHECK((state='submitted')=(setup_leg IS NOT NULL)),
 CHECK((state='pending')=(settled_at IS NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS manual_station_pending ON v2_identity.manual_calls(tenant_id,station_id)
 WHERE state='pending';
ALTER TABLE v2_identity.manual_calls ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.manual_calls FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS manual_scope ON v2_identity.manual_calls;
CREATE POLICY manual_scope ON v2_identity.manual_calls TO v2_identity,v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_identity.manual_calls FROM PUBLIC;
GRANT SELECT,INSERT,UPDATE(state,setup_leg,settled_at) ON v2_identity.manual_calls TO v2_identity;
CREATE OR REPLACE FUNCTION v2_identity.fence_manual_call() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='500ms' AS $$
DECLARE prev text:=current_setting('app.current_tenant',true);
BEGIN
 PERFORM set_config('app.current_tenant',OLD.tenant_id::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(OLD.tenant_id::text,963634));
 IF EXISTS (SELECT FROM v2_identity.manual_calls WHERE tenant_id=OLD.tenant_id
            AND station_id=OLD.id AND state IN ('pending','submitted')) THEN
   RAISE EXCEPTION 'Reconcile the pending or submitted manual call before retiring this station' USING ERRCODE='23514';
 END IF;
 PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_identity.fence_manual_call() FROM PUBLIC;
DROP TRIGGER IF EXISTS fence_manual_call ON v2_identity.agent_stations;
CREATE TRIGGER fence_manual_call BEFORE DELETE OR UPDATE OF id,tenant_id,user_id ON v2_identity.agent_stations
 FOR EACH ROW EXECUTE FUNCTION v2_identity.fence_manual_call();
COMMIT;
