-- Add the tenant/runtime fences inside the existing physical callback owners.
-- Apply this module in the reviewed local V2 migration transaction.
DO $owner_preflight$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install
            WHERE (version,wrapper_sha256,inputs_sha256)=(1,
                '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
                '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
        OR EXISTS (
            SELECT FROM (VALUES
                ('v2_voice.pilot_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea)', 'v2_callback_physical_end_definer'),
                ('v2_voice.pilot_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea)', 'v2_callback_physical_completion_definer'),
                ('v2_voice.pilot_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)', 'v2_callback_physical_completion_definer')
            ) AS expected(signature,owner)
            LEFT JOIN pg_catalog.pg_proc AS p ON p.oid=pg_catalog.to_regprocedure(expected.signature)
            WHERE p.oid IS NULL OR p.proowner IS DISTINCT FROM pg_catalog.to_regrole(expected.owner)::oid
                OR NOT p.prosecdef OR pg_catalog.has_function_privilege('v2_routing',p.oid,'EXECUTE')) THEN
        RAISE EXCEPTION 'installed physical Agent actions require the sealed local release';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(332033) THEN
        RAISE EXCEPTION 'callback authority migration is busy' USING ERRCODE='55P03';
    END IF;
END;
$owner_preflight$;

CREATE OR REPLACE FUNCTION v2_voice.installed_dispatch_callback_physical_end(p_tenant uuid,p_runtime uuid,p_agent uuid,
    p_attempt uuid,p_interaction uuid,p_revision bigint,p_request uuid,p_session bytea)
RETURNS TABLE(outcome text,state text,revision bigint,requested_at timestamptz,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $end_owner$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    saved_runtime uuid;
BEGIN
    IF SESSION_USER<>'v2_routing' OR current_setting('transaction_isolation')<>'read committed'
        OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_runtime,zero_uuid),coalesce(p_agent,zero_uuid),
            coalesce(p_attempt,zero_uuid),coalesce(p_interaction,zero_uuid),coalesce(p_request,zero_uuid))
        OR coalesce(p_revision,0)<1 OR octet_length(p_session) IS DISTINCT FROM 32
        OR p_session=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF v2_identity.lock_agent_session(p_tenant,p_agent,p_session) IS NOT TRUE THEN RETURN; END IF;

    SELECT i.runtime_id INTO saved_runtime FROM v2_voice.callback_physical_end_pilot_intents AS i
    WHERE (i.tenant_id,i.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF saved_runtime IS DISTINCT FROM p_runtime THEN RETURN; END IF;
    ELSE
        PERFORM FROM v2_voice.callback_station_claims AS c
        JOIN v2_voice.callback_physical_end_pilot_workers AS w USING (tenant_id,attempt_id,runtime_id)
        WHERE (c.tenant_id,c.attempt_id,c.runtime_id)=(p_tenant,p_attempt,p_runtime)
            AND w.role_oid=to_regrole('v2_callback_physical_end_worker_local')::oid AND w.enabled
            AND clock_timestamp()>=w.not_before AND clock_timestamp()<w.not_after FOR SHARE OF w;
        IF NOT FOUND THEN RETURN; END IF;
    END IF;

    RETURN QUERY SELECT e.* FROM v2_voice.pilot_dispatch_callback_physical_end(
        p_tenant,p_agent,p_attempt,p_interaction,p_revision,p_request,p_session) AS e;
END;
$end_owner$;

CREATE OR REPLACE FUNCTION v2_voice.installed_read_callback_physical_wrap_up(p_tenant uuid,p_runtime uuid,
    p_agent uuid,p_session bytea)
RETURNS TABLE(attempt_id uuid,interaction_id uuid,queue_id uuid,revision bigint,state text,dispositions jsonb)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $wrap_owner$
DECLARE
    candidates uuid[];
BEGIN
    IF SESSION_USER<>'v2_routing' OR p_runtime IS NULL OR p_runtime='00000000-0000-0000-0000-000000000000'::uuid
        OR v2_voice.lock_callback_physical_completion_owner(p_tenant,p_agent,p_session) IS NOT TRUE THEN RETURN; END IF;

    SELECT array_agg(candidate.id) INTO candidates FROM (
        SELECT r.attempt_id AS id
        FROM v2_voice.callback_reservations AS r
        JOIN v2_voice.callback_physical_terminal_pilot_wraps AS w
            ON (w.tenant_id,w.attempt_id,w.interaction_id,w.agent_id)=(r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id)
        JOIN v2_voice.callback_physical_terminal_pilot_receipts AS t
            ON (t.tenant_id,t.attempt_id,t.digest)=(w.tenant_id,w.attempt_id,w.receipt_digest)
        JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)
            =(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id,w.revision)
        WHERE (r.tenant_id,r.agent_id,r.session_hash,t.runtime_id)=(p_tenant,p_agent,p_session,p_runtime)
            AND r.state='connected' AND i.work_kind='callback' AND i.state='callback_wrap_up'
        ORDER BY r.attempt_id LIMIT 2
    ) AS candidate;
    IF cardinality(candidates) IS DISTINCT FROM 1 THEN RETURN; END IF;
    RETURN QUERY SELECT w.* FROM v2_voice.pilot_read_callback_physical_wrap_up(
        p_tenant,p_agent,candidates[1],p_session) AS w WHERE w.state='callback_wrap_up';
END;
$wrap_owner$;

CREATE OR REPLACE FUNCTION v2_voice.installed_complete_callback_physical_wrap_up(p_tenant uuid,p_runtime uuid,
    p_agent uuid,p_attempt uuid,p_interaction uuid,p_revision bigint,p_session bytea,p_request uuid,p_disposition text)
RETURNS TABLE(outcome text,interaction_id uuid,revision bigint,completed_at timestamptz,disposition_id text,disposition_label text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $complete_owner$
BEGIN
    IF SESSION_USER<>'v2_routing' OR p_runtime IS NULL OR p_runtime='00000000-0000-0000-0000-000000000000'::uuid
        OR v2_voice.lock_callback_physical_completion_owner(p_tenant,p_agent,p_session) IS NOT TRUE THEN RETURN; END IF;
    IF NOT EXISTS (
        SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps AS w
        JOIN v2_voice.callback_physical_terminal_pilot_receipts AS t
            ON (t.tenant_id,t.attempt_id,t.digest)=(w.tenant_id,w.attempt_id,w.receipt_digest)
        WHERE (w.tenant_id,w.attempt_id,w.interaction_id,w.agent_id,t.runtime_id)
            =(p_tenant,p_attempt,p_interaction,p_agent,p_runtime)) THEN RETURN; END IF;

    RETURN QUERY SELECT c.* FROM v2_voice.pilot_complete_callback_physical_wrap_up(
        p_tenant,p_agent,p_attempt,p_interaction,p_revision,p_session,p_request,p_disposition) AS c;
END;
$complete_owner$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_end_definer,v2_callback_physical_completion_definer;
ALTER FUNCTION v2_voice.installed_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,uuid,bigint,uuid,bytea)
    OWNER TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.installed_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea)
    OWNER TO v2_callback_physical_completion_definer;
ALTER FUNCTION v2_voice.installed_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)
    OWNER TO v2_callback_physical_completion_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_end_definer,v2_callback_physical_completion_definer;
REVOKE ALL ON FUNCTION v2_voice.installed_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.installed_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea),
    v2_voice.installed_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,text) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.installed_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.installed_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea),
    v2_voice.installed_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,text) TO v2_routing;

DO $owner_readback$
BEGIN
    IF EXISTS (
        SELECT FROM (VALUES
            ('v2_voice.installed_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,uuid,bigint,uuid,bytea)', 'v2_callback_physical_end_definer'),
            ('v2_voice.installed_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea)', 'v2_callback_physical_completion_definer'),
            ('v2_voice.installed_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)', 'v2_callback_physical_completion_definer')
        ) AS expected(signature,owner)
        LEFT JOIN pg_catalog.pg_proc AS p ON p.oid=pg_catalog.to_regprocedure(expected.signature)
        WHERE p.oid IS NULL OR p.proowner IS DISTINCT FROM pg_catalog.to_regrole(expected.owner)::oid
            OR NOT p.prosecdef OR p.provolatile<>'v'
            OR p.proconfig IS DISTINCT FROM ARRAY['search_path=pg_catalog, pg_temp','lock_timeout=250ms','app.current_tenant=']
            OR NOT pg_catalog.has_function_privilege('v2_routing',p.oid,'EXECUTE')
            OR EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) AS access
                WHERE access.grantee NOT IN (p.proowner,'v2_routing'::regrole::oid)
                    OR (access.grantee='v2_routing'::regrole::oid AND access.is_grantable))) THEN
        RAISE EXCEPTION 'installed physical Agent action ACL or configuration differs from the scoped release';
    END IF;
END;
$owner_readback$;
