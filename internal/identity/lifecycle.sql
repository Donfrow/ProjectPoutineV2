-- Disposable 3.50 identity extension. Install after routing. Mutating functions
-- are capability-specific and run with a fixed catalog search path.
CREATE TABLE IF NOT EXISTS v2_identity.lifecycle_deny(
 tenant_id uuid NOT NULL, user_id uuid NOT NULL,
 removed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,user_id)
);
CREATE TABLE IF NOT EXISTS v2_identity.lifecycle_events(
 tenant_id uuid NOT NULL, revision bigint NOT NULL CHECK(revision>0),
 actor text NOT NULL, action text NOT NULL, target uuid,
 occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,revision)
);
DO $ddl$
DECLARE n text;
BEGIN
 FOREACH n IN ARRAY ARRAY['lifecycle_events','lifecycle_deny'] LOOP
  EXECUTE format('ALTER TABLE v2_identity.%I ENABLE ROW LEVEL SECURITY',n);
  EXECUTE format('ALTER TABLE v2_identity.%I FORCE ROW LEVEL SECURITY',n);
  EXECUTE format('DROP POLICY IF EXISTS lifecycle_scope ON v2_identity.%I',n);
  EXECUTE format('CREATE POLICY lifecycle_scope ON v2_identity.%I TO v2_schema_owner USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',n);
 END LOOP;
END;
$ddl$;
DROP POLICY IF EXISTS lifecycle_disable ON v2_identity.users;
CREATE POLICY lifecycle_disable ON v2_identity.users FOR UPDATE TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (NOT active);

CREATE OR REPLACE FUNCTION v2_identity.fence_removed_user() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE prev text:=current_setting('app.current_tenant',true);
BEGIN
 PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
 IF NEW.active AND EXISTS(SELECT FROM v2_identity.lifecycle_deny WHERE tenant_id=NEW.tenant_id AND user_id=NEW.id)
 THEN RAISE EXCEPTION 'workspace removed'; END IF;
 PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
 RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.fence_removed_user() FROM PUBLIC;
DROP TRIGGER IF EXISTS fence_removed_user ON v2_identity.users;
CREATE TRIGGER fence_removed_user BEFORE INSERT OR UPDATE OF active ON v2_identity.users
 FOR EACH ROW EXECUTE FUNCTION v2_identity.fence_removed_user();

-- An admission can have passed authentication before suspension and then
-- waited behind lifecycle_step. Recheck under the same tenant lock even for
-- internal worker admissions which have no browser session.
CREATE OR REPLACE FUNCTION v2_identity.fence_suspended_admission() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE prev text:=current_setting('app.current_tenant',true);
BEGIN
 PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text,963634));
 IF NOT EXISTS(SELECT FROM v2_identity.tenants WHERE id=NEW.tenant_id AND active)
 THEN RAISE EXCEPTION 'routing admission unavailable'; END IF;
 PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
 RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.fence_suspended_admission() FROM PUBLIC;
DROP TRIGGER IF EXISTS fence_suspended_admission ON v2_routing.interactions;
CREATE TRIGGER fence_suspended_admission BEFORE INSERT ON v2_routing.interactions
 FOR EACH ROW EXECUTE FUNCTION v2_identity.fence_suspended_admission();

-- No account can be granted by replay. Retain tombstones independently of
-- expired-session cleanup. Resolve the current Admin inside the write fence.
CREATE OR REPLACE FUNCTION v2_identity.remove_workspace(t uuid, fingerprint bytea, who uuid, workspace text)
 RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE actor_id uuid;
BEGIN
 IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN RETURN false; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 SELECT u.id INTO actor_id FROM v2_identity.sessions s JOIN v2_identity.users u ON u.tenant_id=s.tenant_id AND u.id=s.user_id
 JOIN v2_identity.tenants a ON a.id=s.tenant_id AND a.active WHERE s.tenant_id=t AND s.token_hash=fingerprint
 AND u.role='admin' AND u.active AND s.expires_at>clock_timestamp() FOR UPDATE OF s;
 IF actor_id IS NULL OR workspace NOT IN ('agent','reporting','quality','supervisor') THEN RETURN false; END IF;
 IF EXISTS (SELECT FROM v2_routing.interactions WHERE tenant_id=t AND assigned_agent_id=who AND state NOT IN
 ('completed','abandoned','voice_timed_out','interrupted','transferred','callback_converted','callback_completed')) THEN RETURN false; END IF;
 UPDATE v2_identity.users SET active=false WHERE tenant_id=t AND id=who AND active AND role=workspace;
 IF NOT FOUND THEN RETURN false; END IF;
 INSERT INTO v2_identity.lifecycle_deny(tenant_id,user_id) VALUES(t,who);
 -- User deactivation denies all sessions immediately. Physical cleanup
 -- remains page bounded even if this user has many browser sessions.
 DELETE FROM v2_identity.sessions WHERE tenant_id=t AND token_hash IN
 (SELECT token_hash FROM v2_identity.sessions WHERE tenant_id=t AND user_id=who
  ORDER BY expires_at,token_hash LIMIT 100);
 INSERT INTO v2_identity.lifecycle_events(tenant_id,revision,actor,action,target)
 SELECT t,coalesce(max(revision),0)+1,actor_id::text,'remove_workspace',who FROM v2_identity.lifecycle_events WHERE tenant_id=t;
 RETURN true;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.remove_workspace(uuid,bytea,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.remove_workspace(uuid,bytea,uuid,text) TO v2_identity;

-- Each successful operator action consumes exactly one revision. A suspended
-- tenant remains sealed until every stale session has been purged in pages.
CREATE OR REPLACE FUNCTION v2_identity.lifecycle_step(t uuid, expected bigint, op text)
 RETURNS TABLE(revision_out bigint,removed integer) LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE enabled boolean; version_now bigint;
BEGIN
 IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN RETURN; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 SELECT active INTO enabled FROM v2_identity.tenants WHERE id=t FOR UPDATE;
 IF NOT FOUND THEN RETURN; END IF;
 SELECT coalesce(max(revision),0) INTO version_now FROM v2_identity.lifecycle_events WHERE tenant_id=t;
 IF expected IS DISTINCT FROM version_now THEN RETURN; END IF;
 removed:=0;
 IF op='suspend' AND enabled THEN
  IF EXISTS(SELECT FROM v2_routing.intake_outbox WHERE tenant_id=t AND delivered_at IS NULL) THEN RETURN; END IF;
  IF EXISTS(SELECT FROM v2_routing.interactions WHERE tenant_id=t AND state NOT IN
  ('completed','abandoned','voice_timed_out','interrupted','transferred','callback_converted','callback_completed')) THEN RETURN; END IF;
  UPDATE v2_identity.tenants SET active=false WHERE id=t;
 ELSIF op='purge_sessions' THEN
  DELETE FROM v2_identity.sessions WHERE tenant_id=t AND token_hash IN (
   SELECT token_hash FROM v2_identity.sessions s WHERE tenant_id=t AND (NOT enabled OR expires_at<=clock_timestamp()
    OR EXISTS (SELECT FROM v2_identity.lifecycle_deny d WHERE d.tenant_id=t AND d.user_id=s.user_id))
   ORDER BY expires_at,token_hash LIMIT 100);
  GET DIAGNOSTICS removed=ROW_COUNT;
 ELSIF op='reactivate' AND NOT enabled AND NOT EXISTS(SELECT FROM v2_identity.sessions WHERE tenant_id=t) THEN
  UPDATE v2_identity.tenants SET active=true WHERE id=t;
 ELSE RETURN;
 END IF;
 revision_out:=version_now+1;
 INSERT INTO v2_identity.lifecycle_events(tenant_id,revision,actor,action) VALUES(t,revision_out,'local-operator',op);
 RETURN NEXT;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.lifecycle_step(uuid,bigint,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.lifecycle_step(uuid,bigint,text) TO v2_operator;
