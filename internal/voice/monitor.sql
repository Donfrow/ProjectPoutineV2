-- Install after voice and operations. Any scope replacement revokes the old grants.
CREATE TABLE IF NOT EXISTS v2_voice.monitor_grants (
 tenant_id uuid NOT NULL, supervisor_id uuid NOT NULL, queue_id uuid NOT NULL,
 id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
 mode text NOT NULL CHECK(mode IN ('listen','coach','barge')),
 PRIMARY KEY(tenant_id,supervisor_id,queue_id,mode),
 FOREIGN KEY(tenant_id,supervisor_id,queue_id) REFERENCES v2_operations.supervisor_queues ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS v2_voice.monitor_audit (
 tenant_id uuid NOT NULL, supervisor_id uuid NOT NULL, queue_id uuid NOT NULL,
 attempt uuid NOT NULL, grant_id uuid NOT NULL, mode text NOT NULL CHECK(mode IN ('listen','coach','barge')),
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 station uuid UNIQUE, digest text UNIQUE NOT NULL CHECK(length(digest)=64),
 claimed_at timestamptz, stopped_at timestamptz,
 UNIQUE(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS v2_voice.monitor_sessions (
 tenant_id uuid NOT NULL, id uuid PRIMARY KEY, token_hash bytea NOT NULL,
 FOREIGN KEY(tenant_id,id) REFERENCES v2_voice.monitor_audit(tenant_id,id) ON DELETE CASCADE,
 FOREIGN KEY(tenant_id,token_hash) REFERENCES v2_identity.sessions ON DELETE CASCADE
);
DO $monitor$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['monitor_grants','monitor_audit','monitor_sessions'] LOOP
 EXECUTE format('ALTER TABLE v2_voice.%I ENABLE ROW LEVEL SECURITY',rel);
 EXECUTE format('ALTER TABLE v2_voice.%I FORCE ROW LEVEL SECURITY',rel);
 EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_voice.%I',rel);
 EXECUTE format('CREATE POLICY tenant_scope ON v2_voice.%I TO v2_routing USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
END
$monitor$;
GRANT SELECT,INSERT,DELETE ON v2_voice.monitor_grants TO v2_routing;
GRANT UPDATE(survey_reviewer) ON v2_voice.bindings TO v2_routing;
GRANT SELECT,INSERT ON v2_voice.monitor_sessions,v2_voice.monitor_audit TO v2_routing;
GRANT UPDATE (station,claimed_at,stopped_at) ON v2_voice.monitor_audit TO v2_routing;
CREATE OR REPLACE FUNCTION v2_voice.monitor_session_live(t uuid, actor uuid, token bytea)
RETURNS boolean LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT EXISTS(SELECT FROM v2_identity.sessions s WHERE s.tenant_id=t
 AND t=nullif(current_setting('app.current_tenant',true),'')::uuid AND s.user_id=actor
 AND s.token_hash=token AND s.expires_at>clock_timestamp())
$$;
REVOKE ALL ON FUNCTION v2_voice.monitor_session_live(uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.monitor_session_live(uuid,uuid,bytea) TO v2_routing;
