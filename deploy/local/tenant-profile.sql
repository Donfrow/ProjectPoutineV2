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
ALTER TABLE v2_tenantadmin.profile_history ADD COLUMN IF NOT EXISTS field text NOT NULL DEFAULT 'display'
 CHECK (field IN ('display','login'));
ALTER TABLE v2_tenantadmin.profile_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_tenantadmin.profile_history FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS profile_scope ON v2_tenantadmin.profile_history;
CREATE POLICY profile_scope ON v2_tenantadmin.profile_history TO v2_tenant_admin
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
   AND actor=nullif(current_setting('app.profile_actor',true),'')::uuid AND staff_id<>actor AND field='display');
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

-- SEC-1. Login changes have a narrower, audited path. The setup role
-- can read current IDs, but cannot write or recycle alias rows directly.
DROP POLICY IF EXISTS alias_directory ON v2_identity.login_aliases;
CREATE POLICY alias_directory ON v2_identity.login_aliases FOR SELECT TO v2_tenant_admin
 USING (is_current AND tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_identity.login_aliases FROM v2_tenant_admin;
GRANT SELECT ON v2_identity.login_aliases TO v2_tenant_admin;
DROP POLICY IF EXISTS alias_insert ON v2_identity.login_aliases;
CREATE POLICY alias_insert ON v2_identity.login_aliases FOR INSERT TO v2_schema_owner
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS alias_update ON v2_identity.login_aliases;
CREATE POLICY alias_update ON v2_identity.login_aliases FOR UPDATE TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS profile_actor_scope ON v2_tenantadmin.setup;
CREATE POLICY profile_actor_scope ON v2_tenantadmin.setup FOR SELECT TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS profile_owner_scope ON v2_tenantadmin.profile_history;
CREATE POLICY profile_owner_scope ON v2_tenantadmin.profile_history TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
   AND staff_id<>actor AND field='login');

CREATE OR REPLACE FUNCTION v2_identity.set_staff_login(t uuid,subject uuid,fingerprint bytea,
 prior text,wanted text,expected bigint) RETURNS text
 LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $login$
DECLARE editor uuid; owner_id uuid; reserved uuid;
BEGIN
 IF t IS NULL OR t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
    OR octet_length(fingerprint) IS DISTINCT FROM 32 THEN RETURN 'denied'; END IF;
 IF wanted IS NULL OR wanted COLLATE "C" !~ '^[a-z][a-z0-9._-]{2,63}$' OR prior IS NULL OR wanted=prior
    OR expected IS NULL OR expected<0 THEN RETURN 'invalid'; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 PERFORM FROM v2_identity.sessions s WHERE s.tenant_id=t AND s.token_hash=fingerprint FOR KEY SHARE;
 IF NOT FOUND THEN RETURN 'denied'; END IF;
 SELECT s.user_id INTO editor FROM v2_identity.sessions s
 JOIN v2_identity.users u ON u.tenant_id=t AND u.id=s.user_id AND u.active AND u.role='admin'
 JOIN v2_identity.tenants n ON n.id=t AND n.active
 WHERE s.tenant_id=t AND s.token_hash=fingerprint AND s.expires_at>clock_timestamp();
 IF editor IS NULL OR NOT EXISTS (SELECT FROM v2_identity.users u WHERE u.tenant_id=t
    AND u.id=subject AND u.active AND u.role IN ('agent','supervisor','reporting','quality')) THEN
    RETURN 'denied';
 END IF;
 -- Either the sole active administrator or the explicitly pinned owner.
 SELECT d.owner_id INTO owner_id FROM v2_tenantadmin.setup d WHERE d.tenant_id=t;
 IF owner_id IS DISTINCT FROM editor AND EXISTS (SELECT FROM v2_identity.users u
    WHERE u.tenant_id=t AND u.active AND u.role='admin' AND u.id<>editor) THEN RETURN 'denied'; END IF;
 IF expected<>coalesce((SELECT max(h.revision) FROM v2_tenantadmin.profile_history h
      WHERE h.tenant_id=t AND h.staff_id=subject),0)
    OR prior<>coalesce((SELECT a.login_id FROM v2_identity.login_aliases a
      WHERE a.tenant_id=t AND a.user_id=subject AND a.is_current),'') THEN RETURN 'stale'; END IF;
 SELECT user_id INTO reserved FROM v2_identity.login_aliases WHERE tenant_id=t AND login_id=wanted;
 IF reserved IS NOT NULL AND reserved<>subject THEN RETURN 'reserved'; END IF;
 UPDATE v2_identity.login_aliases SET is_current=false WHERE tenant_id=t AND user_id=subject AND is_current;
 IF reserved IS NULL THEN
   INSERT INTO v2_identity.login_aliases(tenant_id,user_id,login_id,is_current) VALUES(t,subject,wanted,true);
 ELSE
   UPDATE v2_identity.login_aliases SET is_current=true WHERE tenant_id=t AND user_id=subject AND login_id=wanted;
 END IF;
 INSERT INTO v2_tenantadmin.profile_history(tenant_id,staff_id,actor,revision,field)
 VALUES(t,subject,editor,expected+1,'login');
 RETURN 'ok';
END $login$;
REVOKE ALL ON FUNCTION v2_identity.set_staff_login(uuid,uuid,bytea,text,text,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.set_staff_login(uuid,uuid,bytea,text,text,bigint) TO v2_tenant_admin;
COMMIT;
