-- Owner-only recovery on the separate system origin. Install after console,
-- Interaction Log and Worker Pool. Never expose session hashes or job content.
BEGIN;
SET LOCAL ROLE v2_schema_owner;
SET LOCAL search_path=pg_catalog;
CREATE OR REPLACE FUNCTION v2_identity.console_services(
 t uuid, who text, account_revision bigint, operation text, target_id uuid, expected bigint
) RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $svc$
DECLARE prior text:=current_setting('app.current_tenant',true); result jsonb;
BEGIN
 IF t IS NULL OR operation IS NULL OR target_id IS NULL AND operation<>'inspect' THEN RETURN NULL; END IF;
 PERFORM FROM v2_identity.system_accounts WHERE username=who AND enabled AND NOT must_change
  AND revision=account_revision AND access_role='owner' FOR SHARE;
 IF NOT FOUND THEN RETURN NULL; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM pg_advisory_xact_lock_shared(hashtextextended(t::text,963634));
 PERFORM FROM v2_identity.tenants WHERE id=t AND active FOR SHARE;
 IF NOT FOUND THEN RETURN NULL; END IF;
 IF operation='retry' THEN
   UPDATE v2_worker.jobs SET state='queued',cycle=0,reason='',due_at=clock_timestamp(),
    updated_at=clock_timestamp(),revision=revision+1
    WHERE tenant_id=t AND id=target_id AND revision=expected AND state='failed';
   IF NOT FOUND THEN RETURN NULL; END IF;
 ELSIF operation IN ('grant','revoke') THEN
   PERFORM FROM v2_identity.users WHERE tenant_id=t AND id=target_id
    AND (operation='revoke' OR (role='admin' AND active)) FOR UPDATE;
   IF NOT FOUND OR (operation='grant')=EXISTS(SELECT FROM v2_interaction_log.readers
        WHERE tenant_id=t AND user_id=target_id) THEN RETURN NULL; END IF;
   PERFORM v2_interaction_log.set_access(t,target_id,operation='grant');
 ELSIF operation<>'inspect' THEN RETURN NULL;
 END IF;
 INSERT INTO v2_identity.console_audit(actor,action,tenant_id,target)
 VALUES(who,'services.'||operation,t,coalesce(target_id::text,'')||coalesce('/'||expected::text,''));
 SELECT jsonb_build_object(
   'waiting',(SELECT count(*) FROM v2_worker.jobs WHERE tenant_id=t AND state IN ('queued','processing','retry')),
   'failed',(SELECT count(*) FROM v2_worker.jobs WHERE tenant_id=t AND state='failed'),
   'jobs',coalesce((SELECT jsonb_agg(j) FROM (SELECT id,revision,attempts,reason FROM v2_worker.jobs
      WHERE tenant_id=t AND state='failed' ORDER BY updated_at,id LIMIT 50) j),'[]'),
   'admins',coalesce((SELECT jsonb_agg(a) FROM (SELECT u.id, u.active AND u.role='admin' AS active,
         r.user_id IS NOT NULL AS allowed FROM v2_identity.users u LEFT JOIN v2_interaction_log.readers r
         ON u.tenant_id=r.tenant_id AND u.id=r.user_id WHERE u.tenant_id=t AND
         ((u.active AND u.role='admin') OR r.user_id IS NOT NULL)
         ORDER BY (r.user_id IS NOT NULL) DESC,u.id LIMIT 101) a),'[]')
 ) INTO result;
 PERFORM set_config('app.current_tenant',coalesce(prior,''),true);
 RETURN result;
END;
$svc$;
REVOKE ALL ON FUNCTION v2_identity.console_services(uuid,text,bigint,text,uuid,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.console_services(uuid,text,bigint,text,uuid,bigint) TO v2_operator;
COMMIT;
