-- DPL-2. Install after tenant-admin.sql. Retiring a user must also discard
-- optional dial grants, even if that same identity is later reactivated.
BEGIN;
SET LOCAL lock_timeout='3s';
SET LOCAL ROLE v2_schema_owner;
DROP POLICY IF EXISTS dial_cleanup_read ON v2_tenantadmin.setup;
CREATE POLICY dial_cleanup_read ON v2_tenantadmin.setup FOR SELECT TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS dial_cleanup_edit ON v2_tenantadmin.setup;
CREATE POLICY dial_cleanup_edit ON v2_tenantadmin.setup FOR UPDATE TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS dial_cleanup_audit ON v2_tenantadmin.audit;
CREATE POLICY dial_cleanup_audit ON v2_tenantadmin.audit FOR INSERT TO v2_schema_owner
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
   AND section='workspace' AND actor='00000000-0000-0000-0000-000000000000');

CREATE OR REPLACE FUNCTION v2_tenantadmin.remove_dial_grants() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE
 previous text:=current_setting('app.current_tenant',true);
 uid text:=OLD.id::text;
 original jsonb;
 updated jsonb;
 policy jsonb;
 revised jsonb;
 edit bigint;
BEGIN
 IF TG_OP='UPDATE' AND NEW.active AND (OLD.role<>'agent' OR NEW.role='agent') THEN RETURN NULL; END IF;
 PERFORM set_config('app.current_tenant',OLD.tenant_id::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(OLD.tenant_id::text,963634));
 SELECT config,greatest(revision,(config->>'EditRevision')::bigint)+1
 INTO original,edit FROM v2_tenantadmin.setup WHERE tenant_id=OLD.tenant_id FOR UPDATE;
 updated:=original;
 -- Release only the assignment. An operator-owned extension may be reused.
 IF jsonb_typeof(original#>'{People,Extensions}')='array' THEN
  updated:=jsonb_set(updated,'{People,Extensions}',coalesce((
   SELECT jsonb_agg(link ORDER BY i) FROM jsonb_array_elements(original#>'{People,Extensions}')
    WITH ORDINALITY AS links(link,i) WHERE link->>'UserID' IS DISTINCT FROM uid
  ),'[]'::jsonb));
 END IF;
 -- Retain each skill and its queue requirements, even when now unstaffed.
 -- The pinned inbound view checks the queue set, never these individual IDs.
 IF jsonb_typeof(original#>'{People,Skills}')='array' THEN
  updated:=jsonb_set(updated,'{People,Skills}',coalesce((
   SELECT jsonb_agg(CASE WHEN sk->'Members' ? uid THEN jsonb_set(sk,'{Members}',(sk->'Members')-uid) ELSE sk END ORDER BY i)
   FROM jsonb_array_elements(original#>'{People,Skills}') WITH ORDINALITY AS skills(sk,i)
  ),'[]'::jsonb));
 END IF;
 policy:=original->'Dialing';
 revised:=policy;
 IF jsonb_typeof(policy->'Plans')='array' THEN
  revised:=jsonb_set(revised,'{Plans}',coalesce((
   SELECT jsonb_agg(CASE WHEN p->'Users' ? uid THEN jsonb_set(p,'{Users}',(p->'Users')-uid) ELSE p END ORDER BY i)
   FROM jsonb_array_elements(policy->'Plans') WITH ORDINALITY AS plans(p,i)
  ),'[]'::jsonb));
 END IF;
 IF jsonb_typeof(policy->'Memberships')='array' THEN
  revised:=jsonb_set(revised,'{Memberships}',coalesce((
   SELECT jsonb_agg(CASE WHEN g->'Members' ? uid THEN jsonb_set(g,'{Members}',(g->'Members')-uid) ELSE g END ORDER BY i)
   FROM jsonb_array_elements(policy->'Memberships') WITH ORDINALITY AS groups(g,i)
  ),'[]'::jsonb));
 END IF;
 IF revised IS DISTINCT FROM policy THEN
  updated:=jsonb_set(updated,'{Dialing}',revised);
 END IF;
 IF updated IS DISTINCT FROM original THEN
  UPDATE v2_tenantadmin.setup SET config=updated||jsonb_build_object('EditRevision',edit)
   WHERE tenant_id=OLD.tenant_id;
  IF NOT FOUND THEN RAISE EXCEPTION 'dial policy cleanup unavailable'; END IF;
  -- The nil UUID represents automated workspace cleanup. The corresponding
  -- lifecycle event identifies the administrator who removed the workspace.
  INSERT INTO v2_tenantadmin.audit(tenant_id,revision,actor,section)
   VALUES(OLD.tenant_id,edit,'00000000-0000-0000-0000-000000000000','workspace');
 END IF;
 PERFORM set_config('app.current_tenant',coalesce(previous,''),true);
 RETURN NULL;
END;
$$;
REVOKE ALL ON FUNCTION v2_tenantadmin.remove_dial_grants() FROM PUBLIC;
DROP TRIGGER IF EXISTS remove_dial_grants ON v2_identity.users;
CREATE TRIGGER remove_dial_grants AFTER UPDATE OF active,role OR DELETE ON v2_identity.users
 FOR EACH ROW EXECUTE FUNCTION v2_tenantadmin.remove_dial_grants();
COMMIT;
