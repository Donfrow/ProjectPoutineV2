-- REP-2, HRP-5, INV-3/5. Apply as bootstrap after Identity, lifecycle,
-- History and operations/history_grants.sql. Exclude both unlogged relations
-- from logical backups. Fresh exports are required after database recovery.
BEGIN;
SET LOCAL search_path=pg_catalog;
SET LOCAL lock_timeout='5s';
SET LOCAL statement_timeout='30s';
-- D-19. Serialize bootstrap and upgrades with the reporting grant migration.
SELECT pg_advisory_xact_lock(38210,6145);
DO $$
BEGIN
 IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_report_export') THEN
  CREATE ROLE v2_report_export LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION;
 END IF;
 IF NOT EXISTS (SELECT FROM pg_roles r WHERE rolname='v2_report_export' AND rolcanlogin
     AND NOT (rolsuper OR rolinherit OR rolcreatedb OR rolcreaterole OR rolbypassrls OR rolreplication)
     AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid))) THEN
  RAISE EXCEPTION 'Unsafe reporting export login';
 END IF;
 EXECUTE format('GRANT CONNECT ON DATABASE %I TO v2_report_export',current_database());
END;
$$;
CREATE SCHEMA IF NOT EXISTS v2_exports AUTHORIZATION v2_schema_owner;
SET LOCAL ROLE v2_schema_owner;
REVOKE ALL ON SCHEMA v2_exports FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_exports,v2_history,v2_routing TO v2_report_export;
-- Separate policies survive reapplication of the embedded reporting grants.
DROP POLICY IF EXISTS export_history_read ON v2_history.events;
CREATE POLICY export_history_read ON v2_history.events FOR SELECT TO v2_report_export
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS export_reviews ON v2_history.review_facts;
CREATE POLICY export_reviews ON v2_history.review_facts FOR SELECT TO v2_report_export
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT SELECT (tenant_id,interaction_id,revision,kind,occurred_at,received_at) ON v2_history.events TO v2_report_export;
GRANT SELECT (tenant_id,task_id,leg_id,segment_id,evaluator_id,card_id,revision,recorded_at,submitted_at,score)
 ON v2_history.review_facts TO v2_report_export;
GRANT SELECT (tenant_id,id,queue_id,work_kind) ON v2_routing.interactions TO v2_report_export;
GRANT SELECT (tenant_id,id,name) ON v2_routing.queues TO v2_report_export;

-- Only bounded admission and expiry functions require cross-tenant metadata.
-- Deleting a session also deletes its slot, which removes the associated CSV.
CREATE UNLOGGED TABLE IF NOT EXISTS v2_exports.slots (
 tenant_id uuid NOT NULL, session_hash bytea NOT NULL CHECK(octet_length(session_hash)=32),
 expires_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id,session_hash),
 FOREIGN KEY (tenant_id,session_hash) REFERENCES v2_identity.sessions(tenant_id,token_hash) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS export_expiry ON v2_exports.slots(expires_at);
CREATE UNLOGGED TABLE IF NOT EXISTS v2_exports.snapshots (
 tenant_id uuid NOT NULL, session_hash bytea NOT NULL, user_id uuid NOT NULL,
 ticket_hash bytea NOT NULL CHECK(octet_length(ticket_hash)=32),
 payload bytea NOT NULL CHECK(octet_length(payload) BETWEEN 1 AND 262144),
 PRIMARY KEY (tenant_id,session_hash),
 FOREIGN KEY (tenant_id,session_hash) REFERENCES v2_exports.slots ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS v2_exports.audit (
 tenant_id uuid NOT NULL, user_id uuid NOT NULL, action text NOT NULL CHECK(action IN ('issue','claim')),
 occurred_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS export_audit_time ON v2_exports.audit(tenant_id,occurred_at);
REVOKE ALL ON ALL TABLES IN SCHEMA v2_exports FROM PUBLIC,v2_report_export;
ALTER TABLE v2_exports.slots ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_exports.slots FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS slot_maintenance ON v2_exports.slots;
CREATE POLICY slot_maintenance ON v2_exports.slots TO v2_schema_owner
 USING (true) WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
ALTER TABLE v2_exports.snapshots ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_exports.snapshots FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_exports.snapshots;
CREATE POLICY tenant_scope ON v2_exports.snapshots TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
ALTER TABLE v2_exports.audit ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_exports.audit FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_exports.audit;
CREATE POLICY tenant_scope ON v2_exports.audit TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

-- Recheck the session after report generation. Locks order issue and claim
-- against each other, suspension, role changes, logout and session deletion.
CREATE OR REPLACE FUNCTION v2_exports.lock_session(fingerprint bytea, actor uuid)
 RETURNS timestamptz LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE
 tenant uuid:=nullif(current_setting('app.current_tenant',true),'')::uuid;
 deadline timestamptz;
BEGIN
 PERFORM FROM v2_identity.tenants WHERE id=tenant AND active FOR SHARE;
 IF NOT FOUND THEN RETURN NULL; END IF;
 PERFORM FROM v2_identity.users WHERE tenant_id=tenant AND id=actor AND active AND role='reporting' FOR SHARE;
 IF NOT FOUND THEN RETURN NULL; END IF;
 SELECT expires_at INTO deadline FROM v2_identity.sessions
  WHERE tenant_id=tenant AND token_hash=fingerprint AND user_id=actor FOR NO KEY UPDATE;
 RETURN deadline;
END;
$$;

CREATE OR REPLACE FUNCTION v2_exports.sweep()
 RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog AS $$
 WITH expired AS (
  SELECT tenant_id,session_hash FROM v2_exports.slots WHERE expires_at<=statement_timestamp()
  ORDER BY expires_at LIMIT 64 FOR UPDATE SKIP LOCKED
 )
 DELETE FROM v2_exports.slots s USING expired e WHERE s.tenant_id=e.tenant_id AND s.session_hash=e.session_hash
$$;

CREATE OR REPLACE FUNCTION v2_exports.issue(fingerprint bytea, actor uuid, digest bytea, csv bytea)
 RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='1s' AS $$
DECLARE
 tenant uuid:=nullif(current_setting('app.current_tenant',true),'')::uuid;
 deadline timestamptz:=v2_exports.lock_session(fingerprint,actor);
BEGIN
 IF deadline IS NULL OR deadline<=clock_timestamp() THEN RETURN 'denied'; END IF;
 -- Validate before a constraint error could include a rejected row in logs.
 IF octet_length(fingerprint) IS DISTINCT FROM 32 OR octet_length(digest) IS DISTINCT FROM 32
    OR csv IS NULL OR octet_length(csv) NOT BETWEEN 1 AND 262144 THEN
  RAISE EXCEPTION 'Invalid report snapshot';
 END IF;
 -- Admission must see the previous issuer's commit after acquiring this lock.
 -- Serialize only the final short admission transaction, never report queries.
 IF current_setting('transaction_isolation')<>'read committed' THEN
  RAISE EXCEPTION 'Export admission requires read committed';
 END IF;
 PERFORM pg_advisory_xact_lock(38210,6146);
 PERFORM v2_exports.sweep();
 IF (SELECT count(*)>=64 OR count(*) FILTER(WHERE tenant_id=tenant)>=8
     FROM v2_exports.slots WHERE (tenant_id,session_hash)<>(tenant,fingerprint)) THEN
  RETURN 'capacity';
 END IF;
 DELETE FROM v2_exports.slots WHERE tenant_id=tenant AND session_hash=fingerprint;
 IF deadline<=clock_timestamp() THEN RETURN 'denied'; END IF;
 INSERT INTO v2_exports.slots(tenant_id,session_hash,expires_at)
  VALUES(tenant,fingerprint,least(deadline,clock_timestamp()+interval '60 seconds'));
 INSERT INTO v2_exports.snapshots(tenant_id,session_hash,user_id,ticket_hash,payload)
  VALUES(tenant,fingerprint,actor,digest,csv);
 INSERT INTO v2_exports.audit(tenant_id,user_id,action) VALUES(tenant,actor,'issue');
 RETURN 'issued';
END;
$$;

CREATE OR REPLACE FUNCTION v2_exports.claim(fingerprint bytea, actor uuid, digest bytea,
 OUT authorized boolean, OUT csv bytea)
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='1s' AS $$
DECLARE
 tenant uuid:=nullif(current_setting('app.current_tenant',true),'')::uuid;
 deadline timestamptz:=v2_exports.lock_session(fingerprint,actor);
BEGIN
 authorized:=deadline IS NOT NULL AND deadline>clock_timestamp();
 IF NOT authorized THEN RETURN; END IF;
 DELETE FROM v2_exports.slots s USING v2_exports.snapshots x
  WHERE s.tenant_id=tenant AND s.session_hash=fingerprint AND s.expires_at>clock_timestamp()
   AND x.tenant_id=s.tenant_id AND x.session_hash=s.session_hash
   AND x.user_id=actor AND x.ticket_hash=digest
  RETURNING x.payload INTO csv;
 IF FOUND THEN
  INSERT INTO v2_exports.audit(tenant_id,user_id,action) VALUES(tenant,actor,'claim');
 END IF;
END;
$$;

CREATE OR REPLACE FUNCTION v2_exports.purge_tenant(wanted uuid)
 RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF wanted IS NULL OR wanted IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
  RAISE EXCEPTION 'Tenant scope required for report purge';
 END IF;
 PERFORM FROM v2_identity.tenants WHERE id=wanted AND NOT active FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'Suspend the tenant before purging reports'; END IF;
 DELETE FROM v2_exports.slots WHERE tenant_id=wanted;
 DELETE FROM v2_exports.audit WHERE tenant_id=wanted;
END;
$$;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA v2_exports FROM PUBLIC,v2_report_export;
GRANT EXECUTE ON FUNCTION v2_exports.issue(bytea,uuid,bytea,bytea),v2_exports.claim(bytea,uuid,bytea),v2_exports.sweep()
 TO v2_report_export;
COMMIT;
