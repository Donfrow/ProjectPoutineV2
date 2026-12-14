-- Disposable PostgreSQL pilot. Run the normal V2 schemas first as their
-- migration owner, then run this file as the scratch bootstrap administrator.
DO $pilot_roles$
DECLARE
    role_name text;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback station authority pilot requires a disposable callback database';
    END IF;

    FOREACH role_name IN ARRAY ARRAY['v2_callback_station_executor', 'v2_callback_station_runtime_qa'] LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN role_name='v2_callback_station_executor' THEN 'NOLOGIN' ELSE 'LOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
                OR rolcanlogin<>(role_name='v2_callback_station_runtime_qa')))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
                ON (r.oid=m.roleid OR r.oid=m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback station pilot role privileges';
        END IF;
    END LOOP;
END;
$pilot_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_station_pilot_registry (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    PRIMARY KEY (role_oid, tenant_id, runtime_id),
    FOREIGN KEY (tenant_id, runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id, runtime_id)
);
ALTER TABLE v2_voice.callback_station_pilot_registry OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_station_pilot_registry ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_station_pilot_registry FROM PUBLIC, v2_callback_station_runtime_qa;

DROP POLICY IF EXISTS station_pilot_registry_read ON v2_voice.callback_station_pilot_registry;
CREATE POLICY station_pilot_registry_read ON v2_voice.callback_station_pilot_registry
    FOR SELECT TO v2_callback_station_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS station_pilot_registry_lock ON v2_voice.callback_station_pilot_registry;
CREATE POLICY station_pilot_registry_lock ON v2_voice.callback_station_pilot_registry
    FOR UPDATE TO v2_callback_station_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);

GRANT USAGE ON SCHEMA v2_voice, v2_identity, v2_routing TO v2_callback_station_executor;
GRANT USAGE ON SCHEMA v2_voice TO v2_callback_station_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_station_executor;

GRANT SELECT (role_oid,tenant_id,runtime_id,enabled), UPDATE (enabled)
    ON v2_voice.callback_station_pilot_registry TO v2_callback_station_executor;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,session_hash,state,deadline)
    ON v2_voice.callback_reservations TO v2_callback_station_executor;
GRANT SELECT (tenant_id,id,queue_id,state,assigned_agent_id,revision,callback_source_id,external_id)
    ON v2_routing.interactions TO v2_callback_station_executor;
GRANT SELECT (tenant_id,binding,queue_id,source_task,callback_task,call_id,id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_station_executor;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),
    UPDATE (enabled) ON v2_voice.bindings TO v2_callback_station_executor;
GRANT SELECT (tenant_id,queue_id,agent_id), UPDATE (agent_id) ON v2_routing.queue_members TO v2_callback_station_executor;
GRANT SELECT (tenant_id,id,active,role), UPDATE (active) ON v2_identity.users TO v2_callback_station_executor;
GRANT SELECT (tenant_id,agent_id,available), UPDATE (available) ON v2_routing.agent_state TO v2_callback_station_executor;
GRANT SELECT (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,retired_at,drained_at),
    UPDATE (retired_at) ON v2_voice.callback_station_runtimes TO v2_callback_station_executor;
GRANT SELECT (tenant_id,binding,id,opened_at,retired_at), UPDATE (retired_at)
    ON v2_voice.observations TO v2_callback_station_executor;
GRANT INSERT (tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,deadline,issued_at),
    SELECT (issued_at,deadline) ON v2_voice.callback_station_claims TO v2_callback_station_executor;

-- These relations already enforce tenant RLS. The pilot receives only its
-- specific read/lock policies and an insert policy for the one claim table.
DO $pilot_policies$
DECLARE
    rel regclass;
    tenant_predicate constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'', true), '''')::uuid';
BEGIN
    FOREACH rel IN ARRAY ARRAY['v2_voice.callback_reservations'::regclass,'v2_voice.callback_requests'::regclass,
        'v2_voice.bindings'::regclass,'v2_identity.users'::regclass,'v2_voice.callback_station_runtimes'::regclass,
        'v2_voice.observations'::regclass,'v2_voice.callback_station_claims'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS station_pilot_read ON %s', rel);
        EXECUTE format('CREATE POLICY station_pilot_read ON %s FOR SELECT TO v2_callback_station_executor USING (%s)',
                       rel, tenant_predicate);
    END LOOP;

    -- PostgreSQL requires UPDATE privilege for FOR SHARE. Keep that column
    -- grant on the NOLOGIN executor and use RLS to deny actual row changes.
    FOREACH rel IN ARRAY ARRAY['v2_voice.bindings'::regclass,'v2_routing.queue_members'::regclass,
        'v2_identity.users'::regclass,'v2_routing.agent_state'::regclass,'v2_voice.callback_station_runtimes'::regclass,
        'v2_voice.observations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS station_pilot_lock ON %s', rel);
        EXECUTE format('CREATE POLICY station_pilot_lock ON %s FOR UPDATE TO v2_callback_station_executor USING (%s) WITH CHECK (false)',
                       rel, tenant_predicate);
        EXECUTE format('DROP POLICY IF EXISTS station_pilot_no_updates ON %s', rel);
        EXECUTE format('CREATE POLICY station_pilot_no_updates ON %s AS RESTRICTIVE FOR UPDATE TO v2_callback_station_executor USING (%s) WITH CHECK (false)',
                       rel, tenant_predicate);
    END LOOP;
END;
$pilot_policies$;

DROP POLICY IF EXISTS station_pilot_insert ON v2_voice.callback_station_claims;
CREATE POLICY station_pilot_insert ON v2_voice.callback_station_claims FOR INSERT TO v2_callback_station_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE OR REPLACE FUNCTION v2_voice.pilot_claim_callback_station(
    p_tenant uuid, p_agent uuid, p_attempt uuid, p_session bytea,
    p_runtime uuid, p_adapter uuid, p_core uuid, p_observation uuid, p_digest bytea
) RETURNS TABLE (issued_at timestamptz, deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $pilot_claim$
DECLARE
    caller_oid oid;
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    zero_digest constant bytea := decode(repeat('00',32),'hex');
BEGIN
    IF SESSION_USER<>'v2_callback_station_runtime_qa'
       OR coalesce(p_tenant,zero_uuid)=zero_uuid OR coalesce(p_agent,zero_uuid)=zero_uuid
       OR coalesce(p_attempt,zero_uuid)=zero_uuid OR coalesce(p_runtime,zero_uuid)=zero_uuid
       OR coalesce(p_adapter,zero_uuid)=zero_uuid OR coalesce(p_core,zero_uuid)=zero_uuid
       OR coalesce(p_observation,zero_uuid)=zero_uuid
       OR octet_length(p_session) IS DISTINCT FROM 32 OR p_session=zero_digest
       OR octet_length(p_digest) IS DISTINCT FROM 32 OR p_digest=zero_digest THEN
        RETURN;
    END IF;

    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_station_pilot_registry AS registry
        WHERE registry.role_oid=caller_oid AND registry.tenant_id=p_tenant AND registry.runtime_id=p_runtime AND registry.enabled) THEN
        RETURN;
    END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM FROM v2_voice.callback_station_pilot_registry AS registry
        WHERE registry.role_oid=caller_oid AND registry.tenant_id=p_tenant AND registry.runtime_id=p_runtime AND registry.enabled
        FOR SHARE OF registry;
    IF NOT FOUND THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RETURN; END IF;

    RETURN QUERY
    WITH eligible AS MATERIALIZED (
        SELECT r.tenant_id,r.attempt_id,r.binding,r.queue_id,r.deadline,v.runtime_id,v.adapter_boot,v.switch_core,v.observation_id
        FROM v2_voice.callback_reservations AS r
        JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
        JOIN v2_voice.callback_requests AS q ON q.tenant_id=r.tenant_id AND q.callback_task=r.interaction_id
            AND q.binding=r.binding AND q.queue_id=r.queue_id AND q.source_task=i.callback_source_id
        JOIN v2_routing.interactions AS source ON source.tenant_id=q.tenant_id AND source.id=q.source_task
            AND source.queue_id=q.queue_id AND source.state='callback_converted' AND source.external_id='voice:' || q.call_id::text
        JOIN v2_voice.bindings AS b ON b.tenant_id=r.tenant_id AND b.generation=r.binding AND b.queue_id=r.queue_id
        JOIN v2_routing.queue_members AS m ON m.tenant_id=r.tenant_id AND m.queue_id=r.queue_id AND m.agent_id=r.agent_id
        JOIN v2_identity.users AS u ON u.tenant_id=r.tenant_id AND u.id=r.agent_id
        JOIN v2_routing.agent_state AS a ON a.tenant_id=r.tenant_id AND a.agent_id=r.agent_id
        JOIN v2_voice.callback_station_runtimes AS v ON v.tenant_id=r.tenant_id AND v.binding=r.binding AND v.queue_id=r.queue_id
        JOIN v2_voice.observations AS o ON o.tenant_id=v.tenant_id AND o.binding=v.binding AND o.id=v.observation_id
        WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.agent_id=p_agent AND r.session_hash=p_session AND r.state='reserved'
          AND i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id AND i.revision=r.offer_revision+1
          AND i.external_id='callback:' || q.id::text AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
          AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
          AND u.active AND u.role='agent' AND a.available
          AND v.runtime_id=p_runtime AND v.adapter_boot=p_adapter AND v.switch_core=p_core AND v.observation_id=p_observation
          AND v.retired_at IS NULL AND v.drained_at IS NULL AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
          AND (SELECT count(*) FROM (
              SELECT 1 FROM v2_voice.callback_station_runtimes AS previous
              WHERE previous.tenant_id=r.tenant_id AND previous.binding=r.binding LIMIT 9
          ) AS bounded)<=8
        FOR SHARE OF b,m,u,a,v,o
    ), issued AS MATERIALIZED (
        SELECT eligible.*,clock_timestamp() AS issued_at FROM eligible
        WHERE v2_identity.lock_agent_session(p_tenant,p_agent,p_session)
    )
    INSERT INTO v2_voice.callback_station_claims AS claim
        (tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,deadline,issued_at)
    SELECT issued.tenant_id,issued.attempt_id,issued.runtime_id,issued.binding,issued.queue_id,issued.adapter_boot,
           issued.switch_core,issued.observation_id,p_digest,issued.deadline,issued.issued_at
    FROM issued WHERE issued.issued_at<issued.deadline
    ON CONFLICT DO NOTHING
    RETURNING claim.issued_at,claim.deadline;
EXCEPTION WHEN lock_not_available THEN
    RETURN;
END;
$pilot_claim$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_station_executor;
ALTER FUNCTION v2_voice.pilot_claim_callback_station(uuid,uuid,uuid,bytea,uuid,uuid,uuid,uuid,bytea)
    OWNER TO v2_callback_station_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_station_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_claim_callback_station(uuid,uuid,uuid,bytea,uuid,uuid,uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_claim_callback_station(uuid,uuid,uuid,bytea,uuid,uuid,uuid,uuid,bytea)
    TO v2_callback_station_runtime_qa;
