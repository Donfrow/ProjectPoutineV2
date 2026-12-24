-- Apply after identity, routing, voice and any installed local deferral schema.
-- Router gets only a presence predicate, never a session inventory.
-- In a bootstrap-owned disposable database the function must run with the
-- same unprivileged schema role as in Start-Platform. Sessions already force
-- tenant_scope for every role, including this function's owner.
GRANT USAGE ON SCHEMA v2_identity TO v2_schema_owner;
GRANT SELECT (tenant_id,user_id,token_hash,expires_at) ON v2_identity.sessions TO v2_schema_owner;
GRANT SELECT (id,active) ON v2_identity.tenants TO v2_schema_owner;
CREATE OR REPLACE FUNCTION v2_identity.position_online(wanted uuid, agent uuid, fingerprint bytea)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT wanted=nullif(current_setting('app.current_tenant',true),'')::uuid AND EXISTS(
 SELECT FROM v2_identity.sessions s JOIN v2_identity.tenants t ON t.id=s.tenant_id
 WHERE s.tenant_id=wanted AND s.user_id=agent AND t.active AND s.expires_at>statement_timestamp()
 AND (fingerprint IS NULL OR (octet_length(fingerprint)=32 AND s.token_hash=fingerprint)))
$$;
ALTER FUNCTION v2_identity.position_online(uuid,uuid,bytea) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_identity.position_online(uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.position_online(uuid,uuid,bytea) TO v2_routing;

-- Apply callback_position_due.sql as the due table owner for 3.33 installations.
CREATE OR REPLACE FUNCTION v2_voice.position_due(wanted uuid, task uuid, rev bigint)
RETURNS timestamptz LANGUAGE plpgsql STABLE SECURITY INVOKER SET search_path=pg_catalog AS $$
BEGIN
 IF to_regclass('v2_voice.callback_local_deferral_due') IS NULL THEN RETURN NULL; END IF;
 RETURN (SELECT due_at FROM v2_voice.callback_local_deferral_due
          WHERE tenant_id=wanted AND interaction_id=task AND revision=rev);
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.position_due(uuid,uuid,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.position_due(uuid,uuid,bigint) TO v2_routing;

CREATE INDEX IF NOT EXISTS position_completed ON v2_routing.outbox(tenant_id,occurred_at DESC,interaction_id)
 WHERE event_kind IN ('interaction.completed','interaction.callback_completed');
CREATE INDEX IF NOT EXISTS position_sessions ON v2_identity.sessions(tenant_id,user_id,expires_at);
