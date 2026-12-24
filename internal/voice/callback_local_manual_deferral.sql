-- Installed signed-in Call Later for a verified V6 physical Wrap-up.
-- Install after callback_local_deferral.sql in the same isolated release qualification.
DO $manual_prerequisite$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_install WHERE version=1)
        OR to_regprocedure('v2_voice.callback_physical_completion_scope(uuid,uuid,uuid,bytea)') IS NULL THEN
        RAISE EXCEPTION 'installed Call Later requires the physical owner and deferral catalogs';
    END IF;
END;
$manual_prerequisite$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_manual_deferral_receipts (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    session_hash bytea NOT NULL CHECK (octet_length(session_hash)=32),
    request_id uuid NOT NULL,
    wrap_revision bigint NOT NULL CHECK (wrap_revision BETWEEN 4 AND 9223372036854775805),
    wrap_receipt_digest bytea NOT NULL CHECK (octet_length(wrap_receipt_digest)=32),
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_local_deferral_episodes(tenant_id,attempt_id)
);
ALTER TABLE v2_voice.callback_local_manual_deferral_receipts ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_local_manual_deferral_receipts FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_local_manual_deferral_receipts FROM PUBLIC;
GRANT SELECT,INSERT ON v2_voice.callback_local_manual_deferral_receipts TO v2_callback_deferral_source_definer;
DROP POLICY IF EXISTS installed_manual_deferral_receipt ON v2_voice.callback_local_manual_deferral_receipts;
CREATE POLICY installed_manual_deferral_receipt ON v2_voice.callback_local_manual_deferral_receipts TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP TRIGGER IF EXISTS preserve_local_manual_deferral_receipts ON v2_voice.callback_local_manual_deferral_receipts;
CREATE TRIGGER preserve_local_manual_deferral_receipts BEFORE UPDATE OR DELETE ON v2_voice.callback_local_manual_deferral_receipts
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_local_callback_deferral_history();
DROP TRIGGER IF EXISTS preserve_local_manual_deferral_truncate ON v2_voice.callback_local_manual_deferral_receipts;
CREATE TRIGGER preserve_local_manual_deferral_truncate BEFORE TRUNCATE ON v2_voice.callback_local_manual_deferral_receipts
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_local_callback_deferral_history();

GRANT USAGE ON SCHEMA v2_identity TO v2_callback_deferral_source_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_deferral_source_definer;
GRANT SELECT (session_hash) ON v2_voice.callback_reservations TO v2_callback_deferral_source_definer;
GRANT UPDATE (state) ON v2_voice.callback_reservations TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
    ON v2_voice.bindings TO v2_callback_deferral_source_definer;
GRANT UPDATE (enabled) ON v2_voice.bindings TO v2_callback_deferral_source_definer;
GRANT UPDATE (state,assigned_agent_id,revision) ON v2_routing.interactions TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,agent_id,available,idle_since),UPDATE (idle_since) ON v2_routing.agent_state TO v2_callback_deferral_source_definer;
GRANT INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_deferral_source_definer;

DROP POLICY IF EXISTS installed_manual_deferral_reservation ON v2_voice.callback_reservations;
CREATE POLICY installed_manual_deferral_reservation ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='connected')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='manual_deferred');
DROP POLICY IF EXISTS installed_manual_deferral_interaction ON v2_routing.interactions;
CREATE POLICY installed_manual_deferral_interaction ON v2_routing.interactions FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_wrap_up')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_deferred');
DROP POLICY IF EXISTS installed_manual_deferral_agent ON v2_routing.agent_state;
CREATE POLICY installed_manual_deferral_agent ON v2_routing.agent_state TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS installed_manual_deferral_binding_lock ON v2_voice.bindings;
CREATE POLICY installed_manual_deferral_binding_lock ON v2_voice.bindings FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS installed_manual_deferral_event ON v2_routing.outbox;
CREATE POLICY installed_manual_deferral_event ON v2_routing.outbox FOR INSERT TO v2_callback_deferral_source_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND agent_id IS NOT NULL
        AND event_kind='interaction.callback_deferred');

-- Reuse the exact physical proof checks used by ordinary Complete. Only the
-- deferral owner can call this helper. It cannot write any native evidence.
CREATE OR REPLACE FUNCTION v2_voice.installed_callback_manual_deferral_proof(p_tenant uuid,p_runtime uuid,p_agent uuid,
    p_attempt uuid,p_interaction uuid,p_session bytea)
RETURNS TABLE(queue_id uuid,wrap_revision bigint,work_state text,receipt_digest bytea)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $proof$
BEGIN
    IF SESSION_USER<>'v2_routing' OR p_runtime IS NULL
        OR NOT v2_voice.lock_callback_physical_completion_owner(p_tenant,p_agent,p_session) THEN RETURN; END IF;
    RETURN QUERY SELECT s.original_queue,s.wrap_revision,s.work_state,s.receipt_digest
    FROM v2_voice.callback_physical_completion_scope(p_tenant,p_agent,p_attempt,p_session) AS s
    JOIN v2_voice.callback_physical_terminal_pilot_receipts AS r ON (r.tenant_id,r.attempt_id,r.digest,r.runtime_id)
        =(p_tenant,p_attempt,s.receipt_digest,p_runtime)
    WHERE s.linked_interaction=p_interaction;
END;
$proof$;

CREATE OR REPLACE FUNCTION v2_voice.installed_callback_manual_deferral_replay_proof(p_tenant uuid,p_runtime uuid,p_agent uuid,
    p_attempt uuid,p_interaction uuid,p_revision bigint,p_receipt bytea,p_session bytea) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $replay_proof$
BEGIN
    IF SESSION_USER<>'v2_routing' OR NOT v2_voice.lock_callback_physical_completion_owner(p_tenant,p_agent,p_session) THEN
        RETURN false;
    END IF;
    RETURN EXISTS (
        SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps AS w
        JOIN v2_voice.callback_physical_terminal_pilot_receipts AS r
            ON (r.tenant_id,r.attempt_id,r.digest)=(w.tenant_id,w.attempt_id,w.receipt_digest)
        WHERE (w.tenant_id,w.attempt_id,w.interaction_id,w.agent_id,w.revision,w.receipt_digest,r.runtime_id)
            =(p_tenant,p_attempt,p_interaction,p_agent,p_revision,p_receipt,p_runtime)
            AND sha256(r.canonical_body)=r.digest
    );
END;
$replay_proof$;

CREATE OR REPLACE FUNCTION v2_voice.installed_callback_manual_deferral_policy(p_tenant uuid,p_attempt uuid,p_interaction uuid,
    p_queue uuid) RETURNS TABLE(delay_minutes integer,attempt_number integer,max_attempts integer)
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $policy$
BEGIN
    RETURN QUERY SELECT p.customer_minutes,
        (SELECT coalesce(max(e.attempt_count),0)+1 FROM v2_voice.callback_local_deferral_episodes AS e
         WHERE (e.tenant_id,e.interaction_id)=(p_tenant,p_interaction) AND e.source_kind IN ('manual','no_answer')),
        p.max_customer_attempts
    FROM v2_voice.callback_reservations AS r
    JOIN v2_voice.callback_local_deferral_policy AS p ON (p.tenant_id,p.queue_id,p.binding)=(r.tenant_id,r.queue_id,r.binding)
    JOIN v2_voice.bindings AS b ON (b.tenant_id,b.queue_id,b.generation)=(r.tenant_id,r.queue_id,r.binding)
    WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id)=(p_tenant,p_attempt,p_interaction,p_queue)
        AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
    FOR SHARE OF b;
END;
$policy$;

CREATE OR REPLACE FUNCTION v2_voice.installed_read_callback_call_later_options(p_tenant uuid,p_runtime uuid,p_agent uuid,
    p_attempt uuid,p_interaction uuid,p_revision bigint,p_session bytea)
RETURNS TABLE(delay_minutes integer,attempt_number integer,max_attempts integer)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $options$
DECLARE proof record;
BEGIN
    IF SESSION_USER<>'v2_routing' OR coalesce(p_revision,0) NOT BETWEEN 4 AND 9223372036854775805 THEN RETURN; END IF;
    SELECT s.* INTO proof FROM v2_voice.installed_callback_manual_deferral_proof(p_tenant,p_runtime,p_agent,p_attempt,p_interaction,p_session) AS s;
    IF NOT FOUND OR proof.work_state<>'callback_wrap_up' OR proof.wrap_revision<>p_revision THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    RETURN QUERY SELECT p.* FROM v2_voice.installed_callback_manual_deferral_policy(p_tenant,p_attempt,p_interaction,proof.queue_id) AS p;
END;
$options$;

CREATE OR REPLACE FUNCTION v2_voice.installed_apply_callback_call_later(p_tenant uuid,p_runtime uuid,p_agent uuid,p_attempt uuid,
    p_interaction uuid,p_revision bigint,p_session bytea,p_request uuid)
RETURNS TABLE(outcome text,interaction_id uuid,revision bigint,deferred_at timestamptz,due_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $manual$
DECLARE
    proof record;
    policy record;
    saved record;
    schedule record;
    instant timestamptz;
BEGIN
    IF SESSION_USER<>'v2_routing' OR current_setting('transaction_isolation')<>'read committed'
        OR p_tenant IS NULL OR p_runtime IS NULL OR p_agent IS NULL OR p_attempt IS NULL OR p_interaction IS NULL
        OR p_request IS NULL OR p_request='00000000-0000-0000-0000-000000000000'::uuid
        OR coalesce(p_revision,0) NOT BETWEEN 4 AND 9223372036854775805 OR octet_length(p_session) IS DISTINCT FROM 32 THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RETURN; END IF;

    SELECT m.runtime_id,m.interaction_id,m.agent_id,m.session_hash,m.request_id,m.wrap_revision,m.wrap_receipt_digest,
        e.deferred_revision,e.occurred_at,e.due_at INTO saved
    FROM v2_voice.callback_local_manual_deferral_receipts AS m
    JOIN v2_voice.callback_local_deferral_episodes AS e ON (e.tenant_id,e.attempt_id,e.interaction_id,e.agent_id,e.source_kind,e.source_key)
        =(m.tenant_id,m.attempt_id,m.interaction_id,m.agent_id,'manual',m.request_id)
    WHERE (m.tenant_id,m.attempt_id)=(p_tenant,p_attempt) AND e.deferred_revision=m.wrap_revision+1
        AND EXISTS (SELECT FROM v2_routing.outbox AS o
            WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(e.tenant_id,e.interaction_id,e.deferred_revision,'interaction.callback_deferred',e.agent_id,e.occurred_at));
    IF FOUND THEN
        IF (saved.agent_id,saved.session_hash) IS DISTINCT FROM (p_agent,p_session)
            OR NOT v2_voice.installed_callback_manual_deferral_replay_proof(p_tenant,saved.runtime_id,p_agent,
                p_attempt,saved.interaction_id,saved.wrap_revision,saved.wrap_receipt_digest,p_session) THEN RETURN; END IF;
        IF (saved.interaction_id,saved.wrap_revision,saved.request_id)=(p_interaction,p_revision,p_request) THEN
            RETURN QUERY SELECT 'replayed'::text,p_interaction,saved.deferred_revision,saved.occurred_at,saved.due_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    SELECT s.* INTO proof FROM v2_voice.installed_callback_manual_deferral_proof(p_tenant,p_runtime,p_agent,p_attempt,p_interaction,p_session) AS s;
    IF NOT FOUND THEN RETURN; END IF;
    IF proof.work_state<>'callback_wrap_up' OR proof.wrap_revision<>p_revision
        OR EXISTS (SELECT FROM v2_voice.callback_local_manual_deferral_receipts AS m WHERE (m.tenant_id,m.request_id)=(p_tenant,p_request)) THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;
    SELECT p.* INTO policy FROM v2_voice.installed_callback_manual_deferral_policy(p_tenant,p_attempt,p_interaction,proof.queue_id) AS p;
    IF NOT FOUND THEN RETURN; END IF;
    IF policy.attempt_number>=policy.max_attempts THEN
        RETURN QUERY SELECT 'exhausted'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;

    PERFORM set_config('synchronous_commit','on',true);
    instant := clock_timestamp();
    BEGIN
        UPDATE v2_routing.interactions AS i SET state='callback_deferred',assigned_agent_id=NULL,revision=p_revision+1
        WHERE (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.work_kind,i.state,i.revision)
            =(p_tenant,p_interaction,proof.queue_id,p_agent,'callback','callback_wrap_up',p_revision);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1033'; END IF;
        UPDATE v2_voice.callback_reservations AS r SET state='manual_deferred'
        WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.agent_id,r.session_hash,r.state)
            =(p_tenant,p_attempt,p_interaction,proof.queue_id,p_agent,p_session,'connected');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1033'; END IF;
        UPDATE v2_routing.agent_state AS a SET idle_since=CASE WHEN a.available THEN instant ELSE a.idle_since END
        WHERE (a.tenant_id,a.agent_id)=(p_tenant,p_agent);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1033'; END IF;
        INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,p_interaction,p_revision+1,'interaction.callback_deferred',p_agent,instant);
        SELECT q.* INTO schedule FROM v2_voice.append_installed_callback_deferral(p_tenant,p_attempt,p_interaction,p_revision+1,
            'manual',p_request,instant) AS q;
        IF NOT FOUND OR schedule.attempt_count<>policy.attempt_number THEN RAISE SQLSTATE 'P1033'; END IF;
        INSERT INTO v2_voice.callback_local_manual_deferral_receipts(tenant_id,attempt_id,interaction_id,runtime_id,agent_id,
            session_hash,request_id,wrap_revision,wrap_receipt_digest)
        VALUES (p_tenant,p_attempt,p_interaction,p_runtime,p_agent,p_session,p_request,p_revision,proof.receipt_digest);
        IF clock_timestamp()<instant OR NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RAISE SQLSTATE 'P1033'; END IF;
    EXCEPTION WHEN unique_violation OR SQLSTATE 'P1033' THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,p_interaction,p_revision+1,instant,schedule.due_at;
END;
$manual$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_deferral_source_definer,v2_callback_physical_completion_definer;
ALTER FUNCTION v2_voice.installed_callback_manual_deferral_proof(uuid,uuid,uuid,uuid,uuid,bytea)
    OWNER TO v2_callback_physical_completion_definer;
ALTER FUNCTION v2_voice.installed_callback_manual_deferral_replay_proof(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bytea)
    OWNER TO v2_callback_physical_completion_definer;
ALTER FUNCTION v2_voice.installed_callback_manual_deferral_policy(uuid,uuid,uuid,uuid) OWNER TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.installed_read_callback_call_later_options(uuid,uuid,uuid,uuid,uuid,bigint,bytea)
    OWNER TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.installed_apply_callback_call_later(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid)
    OWNER TO v2_callback_deferral_source_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_deferral_source_definer,v2_callback_physical_completion_definer;
REVOKE ALL ON FUNCTION v2_voice.installed_callback_manual_deferral_proof(uuid,uuid,uuid,uuid,uuid,bytea),
    v2_voice.installed_callback_manual_deferral_replay_proof(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bytea),
    v2_voice.installed_callback_manual_deferral_policy(uuid,uuid,uuid,uuid),
    v2_voice.installed_read_callback_call_later_options(uuid,uuid,uuid,uuid,uuid,bigint,bytea),
    v2_voice.installed_apply_callback_call_later(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.installed_callback_manual_deferral_proof(uuid,uuid,uuid,uuid,uuid,bytea),
    v2_voice.installed_callback_manual_deferral_replay_proof(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bytea)
    TO v2_callback_deferral_source_definer;
GRANT EXECUTE ON FUNCTION v2_voice.installed_read_callback_call_later_options(uuid,uuid,uuid,uuid,uuid,bigint,bytea),
    v2_voice.installed_apply_callback_call_later(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid) TO v2_routing;
