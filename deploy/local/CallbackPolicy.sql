-- Append-only configuration history and private Call Later facts.
BEGIN;
SET LOCAL lock_timeout='2s';
SET LOCAL ROLE v2_schema_owner;
CREATE TABLE IF NOT EXISTS v2_routing.callback_policy(
 tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
 revision bigint NOT NULL CHECK(revision>0),
 actor_id uuid NOT NULL,
 saved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 policy jsonb NOT NULL CHECK(jsonb_typeof(policy)='object' AND (policy->>'revision')::bigint=revision),
 PRIMARY KEY(tenant_id,revision),
 FOREIGN KEY(tenant_id,actor_id) REFERENCES v2_identity.users(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS v2_routing.callback_pauses(
 tenant_id uuid NOT NULL, interaction_id uuid NOT NULL, queue_id uuid NOT NULL, revision bigint NOT NULL,
 reason_kind text NOT NULL CHECK(reason_kind IN ('legacy','registry','free_text','system')),
 reason_id uuid, reason_label text NOT NULL CHECK(length(reason_label) BETWEEN 1 AND 200),
 note text NOT NULL DEFAULT '' CHECK(length(note)<=1000), request_hash bytea,
 deferred_at timestamptz NOT NULL, due_at timestamptz NOT NULL CHECK(due_at>deferred_at),
 PRIMARY KEY(tenant_id,interaction_id,revision),
 FOREIGN KEY(tenant_id,interaction_id) REFERENCES v2_routing.interactions(tenant_id,id),
 FOREIGN KEY(tenant_id,queue_id) REFERENCES v2_routing.queues(tenant_id,id),
 CHECK((reason_kind='registry')=(reason_id IS NOT NULL))
);
ALTER TABLE v2_routing.callback_policy ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_routing.callback_policy FORCE ROW LEVEL SECURITY;
ALTER TABLE v2_routing.callback_pauses ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_routing.callback_pauses FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS callback_policy_tenant ON v2_routing.callback_policy;
CREATE POLICY callback_policy_tenant ON v2_routing.callback_policy TO v2_routing
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS callback_pause_tenant ON v2_routing.callback_pauses;
CREATE POLICY callback_pause_tenant ON v2_routing.callback_pauses TO v2_routing
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS callback_pause_scope ON v2_routing.callback_pauses;
CREATE POLICY callback_pause_scope ON v2_routing.callback_pauses FOR SELECT TO v2_ops_supervisor
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND EXISTS (
 SELECT FROM v2_operations.supervisor_queues g WHERE g.tenant_id=callback_pauses.tenant_id AND g.queue_id=callback_pauses.queue_id));
REVOKE ALL ON v2_routing.callback_policy,v2_routing.callback_pauses FROM PUBLIC;
GRANT SELECT,INSERT ON v2_routing.callback_policy,v2_routing.callback_pauses TO v2_routing;
GRANT SELECT ON v2_routing.callback_pauses TO v2_ops_supervisor;
DROP POLICY IF EXISTS callback_pause_system ON v2_routing.callback_pauses;
CREATE POLICY callback_pause_system ON v2_routing.callback_pauses FOR INSERT TO v2_schema_owner
 WITH CHECK(reason_kind='system' AND note='' AND request_hash IS NULL);
CREATE OR REPLACE FUNCTION v2_routing.record_system_pause() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 INSERT INTO v2_routing.callback_pauses(tenant_id,interaction_id,queue_id,revision,reason_kind,reason_label,deferred_at,due_at)
 VALUES(NEW.tenant_id,NEW.interaction_id,NEW.queue_id,NEW.deferred_revision,'system',
 CASE WHEN NEW.source_kind='platform_fault' THEN 'Platform fault' ELSE 'Customer did not answer' END,
 NEW.occurred_at,NEW.due_at);
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_routing.record_system_pause() FROM PUBLIC;
RESET ROLE;
DROP TRIGGER IF EXISTS record_system_pause ON v2_voice.callback_local_deferral_episodes;
CREATE TRIGGER record_system_pause AFTER INSERT ON v2_voice.callback_local_deferral_episodes
 FOR EACH ROW WHEN (NEW.source_kind IN ('no_answer','platform_fault'))
 EXECUTE FUNCTION v2_routing.record_system_pause();
-- Only extend the reviewed append body. Keep the function's existing identity and ACL.
DO $migration$
DECLARE
 f regprocedure:=to_regprocedure('v2_voice.append_installed_callback_deferral(uuid,uuid,uuid,bigint,text,uuid,timestamptz)');
 b text; ddl text; original text; original_acl aclitem[];
 anchor constant text:='    scheduled_due := p_occurred_at+make_interval(mins=>delay_minutes);';
 extension text:=$delay$    IF p_source_kind='manual' AND nullif(current_setting('app.callback_delay_minutes',true),'') IS NOT NULL THEN
        delay_minutes:=current_setting('app.callback_delay_minutes')::integer;
        IF delay_minutes NOT BETWEEN 1 AND 10080 OR NOT EXISTS (
            SELECT FROM (SELECT policy FROM v2_routing.callback_policy WHERE tenant_id=p_tenant ORDER BY revision DESC LIMIT 1) c,
            LATERAL jsonb_array_elements(c.policy->'queues') q
            WHERE q->>'queueId'=scope.queue_id::text AND q->>'allowCustomTime'='true'
            AND c.policy->'customTimeAgents' ? scope.agent_id::text
        ) THEN RAISE insufficient_privilege; END IF;
    END IF;
$delay$;
BEGIN
 IF f IS NULL THEN RETURN; END IF;
 SELECT replace(prosrc,chr(13),''),replace(pg_get_functiondef(oid),chr(13),''),proacl INTO STRICT b,ddl,original_acl
 FROM pg_proc WHERE oid=f AND proowner='v2_callback_deferral_source_definer'::regrole AND NOT prosecdef;
 extension:=replace(extension,chr(13),'');
 original:=replace(b,extension||anchor,anchor);
 IF md5(original)<>'424b1ea5c5b8a66915a2e6b1bdc686c8' THEN RAISE EXCEPTION 'unrecognized callback append definition'; END IF;
 GRANT SELECT ON v2_routing.callback_policy TO v2_callback_deferral_source_definer;
 DROP POLICY IF EXISTS callback_policy_delay ON v2_routing.callback_policy;
 CREATE POLICY callback_policy_delay ON v2_routing.callback_policy FOR SELECT TO v2_callback_deferral_source_definer
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
 IF b=original THEN
  EXECUTE replace(ddl,anchor,extension||anchor);
 END IF;
 IF NOT EXISTS(SELECT FROM pg_proc WHERE oid=f AND proowner='v2_callback_deferral_source_definer'::regrole
  AND proacl IS NOT DISTINCT FROM original_acl AND replace(prosrc,chr(13),'')=replace(original,anchor,extension||anchor)) THEN
  RAISE EXCEPTION 'callback append migration did not preserve its owner and grants';
 END IF;
 
END;
$migration$;
COMMIT;
