-- Profile writes have their own revision stream. Changing a display name
-- must never invalidate an operator's inbound route.
BEGIN;
SET LOCAL lock_timeout='3s';
SET LOCAL ROLE v2_schema_owner;
CREATE TABLE IF NOT EXISTS v2_tenantadmin.profile_history (
 tenant_id uuid REFERENCES v2_identity.tenants ON DELETE CASCADE,
 staff_id uuid NOT NULL, revision bigint NOT NULL CHECK (revision > 0),
 actor uuid NOT NULL, at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY (tenant_id,staff_id,revision)
);
CREATE INDEX IF NOT EXISTS recent_profiles ON v2_tenantadmin.profile_history (tenant_id,at DESC);
ALTER TABLE v2_tenantadmin.profile_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_tenantadmin.profile_history FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS profile_scope ON v2_tenantadmin.profile_history;
CREATE POLICY profile_scope ON v2_tenantadmin.profile_history TO v2_tenant_admin
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
   AND actor=nullif(current_setting('app.profile_actor',true),'')::uuid AND staff_id<>actor);
GRANT SELECT,INSERT ON v2_tenantadmin.profile_history TO v2_tenant_admin;

-- The setup role may never update a login, role, credential or status.
DROP POLICY IF EXISTS staff_display_name ON v2_identity.users;
CREATE POLICY staff_display_name ON v2_identity.users FOR UPDATE TO v2_tenant_admin
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
   AND active AND role IN ('agent','supervisor','reporting','quality')
   AND id<>nullif(current_setting('app.profile_actor',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
   AND active AND role IN ('agent','supervisor','reporting','quality')
   AND id<>nullif(current_setting('app.profile_actor',true),'')::uuid);
GRANT UPDATE(display_name) ON v2_identity.users TO v2_tenant_admin;
COMMIT;
