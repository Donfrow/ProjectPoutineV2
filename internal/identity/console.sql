-- Only the system service has access to operator accounts and console history.
ALTER TABLE v2_identity.system_accounts
 ADD COLUMN IF NOT EXISTS access_role text NOT NULL DEFAULT 'owner'
 CHECK(access_role IN ('owner','tenants','telephony','auditor')),
 ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true,
 ADD COLUMN IF NOT EXISTS first_name text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS last_name text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS profile_revision bigint NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX IF NOT EXISTS system_accounts_email_unique
 ON v2_identity.system_accounts(lower(email)) WHERE email <> '';
GRANT INSERT(first_name,last_name,email), UPDATE(first_name,last_name,email,profile_revision)
 ON v2_identity.system_accounts TO v2_operator;
GRANT INSERT(access_role),UPDATE(access_role,enabled) ON v2_identity.system_accounts TO v2_operator;

CREATE TABLE IF NOT EXISTS v2_identity.console_audit(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 actor text NOT NULL, action text NOT NULL, tenant_id uuid, target text NOT NULL
);
REVOKE ALL ON v2_identity.console_audit FROM PUBLIC;
GRANT SELECT, INSERT(actor,action,tenant_id,target) ON v2_identity.console_audit TO v2_operator;

DO $$ BEGIN
 IF to_regclass('v2_history.events') IS NOT NULL AND NOT EXISTS (
   SELECT FROM pg_policies WHERE schemaname='v2_history' AND tablename='events' AND policyname='console_history_scope'
 ) THEN
   CREATE POLICY console_history_scope ON v2_history.events FOR SELECT TO v2_schema_owner
   USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
 END IF;
END $$;
-- Run scoped reads under the schema owner's row policies. Expose no
-- contact data, message content, caller identifiers, recordings or credentials.
CREATE OR REPLACE FUNCTION v2_identity.console_activity(kind text, selected uuid)
RETURNS TABLE(at_time timestamptz, tenant text, item text, status text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog
AS $$
DECLARE t record; prev text:=current_setting('app.current_tenant',true);
BEGIN
 IF kind='failures' THEN
   RETURN QUERY SELECT q.received_at,''::text,q.stream_sequence::text,q.reason::text
     FROM v2_history.quarantine q ORDER BY q.received_at DESC LIMIT 200;
   RETURN;
 END IF;
 IF kind NOT IN ('events','calls') THEN RETURN; END IF;
 FOR t IN SELECT id,slug FROM v2_identity.tenants WHERE selected IS NULL OR id=selected LOOP
   PERFORM set_config('app.current_tenant',t.id::text,true);
   IF kind='calls' THEN
    RETURN QUERY SELECT i.enqueued_at,t.slug::text,i.id::text,i.state::text
      FROM v2_routing.interactions i WHERE i.tenant_id=t.id AND i.voice_call_id IS NOT NULL
      AND i.state IN ('pending','offered','connecting','active','callback_ringing','callback_active','callback_connected')
      ORDER BY i.enqueued_at DESC LIMIT 200;
   ELSE
    RETURN QUERY SELECT e.occurred_at,t.slug::text,e.interaction_id::text,e.kind::text
      FROM v2_history.events e WHERE e.tenant_id=t.id ORDER BY e.occurred_at DESC LIMIT 200;
   END IF;
 END LOOP;
 PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
END $$;
REVOKE ALL ON FUNCTION v2_identity.console_activity(text,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.console_activity(text,uuid) TO v2_operator;
