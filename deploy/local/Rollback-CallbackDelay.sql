BEGIN;
SET LOCAL lock_timeout='2s';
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
 
 IF b<>original THEN
  EXECUTE replace(ddl,extension||anchor,anchor);
 END IF;
 IF NOT EXISTS(SELECT FROM pg_proc WHERE oid=f AND proowner='v2_callback_deferral_source_definer'::regrole
  AND proacl IS NOT DISTINCT FROM original_acl AND replace(prosrc,chr(13),'')=original) THEN
  RAISE EXCEPTION 'callback append migration did not preserve its owner and grants';
 END IF;
 DROP POLICY IF EXISTS callback_policy_delay ON v2_routing.callback_policy;
 REVOKE SELECT ON v2_routing.callback_policy FROM v2_callback_deferral_source_definer;
END;
$migration$;
COMMIT;
