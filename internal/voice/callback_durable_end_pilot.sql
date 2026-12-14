-- Disposable callback End intent and one-shot dispatch claim. Apply after the
-- station authority and terminal settlement pilots in a scratch database.
DO $end_roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback End pilot requires a disposable callback database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_end_owner_executor','v2_callback_end_worker_executor',
        'v2_callback_end_owner_qa','v2_callback_end_worker_qa'] LOOP
        login_role := role_name LIKE '%_qa';
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
                OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_auth_members AS m JOIN pg_roles AS r ON r.oid IN (m.roleid,m.member)
                WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback End pilot role privileges';
        END IF;
    END LOOP;
END;
$end_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_end_owner_pilot_registry (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,agent_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_end_worker_pilot_registry (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    switch_core uuid NOT NULL,
    observation_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,attempt_id,runtime_id,adapter_boot,switch_core,observation_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_end_pilot_intents (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    request_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    pickup_revision bigint NOT NULL CHECK (pickup_revision>0),
    binding_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    switch_core uuid NOT NULL,
    observation_id uuid NOT NULL,
    station_channel uuid NOT NULL,
    recipient_channel uuid NOT NULL,
    bridge_seq bigint NOT NULL CHECK (bridge_seq>0),
    bridge_at timestamptz NOT NULL,
    token_digest bytea NOT NULL CHECK (octet_length(token_digest)=32),
    requested_at timestamptz NOT NULL,
    stop_deadline timestamptz NOT NULL,
    claimed_at timestamptz,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    CHECK (isfinite(bridge_at) AND isfinite(requested_at) AND isfinite(stop_deadline)),
    CHECK (bridge_at<=requested_at AND stop_deadline=requested_at+interval '15 seconds'),
    CHECK (claimed_at>=requested_at AND claimed_at<stop_deadline)
);

DO $end_private$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_end_owner_pilot_registry'::regclass,
        'v2_voice.callback_end_worker_pilot_registry'::regclass,'v2_voice.callback_end_pilot_intents'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_end_owner_qa,v2_callback_end_worker_qa',relation);
    END LOOP;
END;
$end_private$;

DROP POLICY IF EXISTS callback_end_registry_read ON v2_voice.callback_end_owner_pilot_registry;
CREATE POLICY callback_end_registry_read ON v2_voice.callback_end_owner_pilot_registry
    FOR SELECT TO v2_callback_end_owner_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS callback_end_registry_lock ON v2_voice.callback_end_owner_pilot_registry;
CREATE POLICY callback_end_registry_lock ON v2_voice.callback_end_owner_pilot_registry
    FOR UPDATE TO v2_callback_end_owner_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);
DROP POLICY IF EXISTS callback_end_registry_read ON v2_voice.callback_end_worker_pilot_registry;
CREATE POLICY callback_end_registry_read ON v2_voice.callback_end_worker_pilot_registry
    FOR SELECT TO v2_callback_end_worker_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS callback_end_registry_lock ON v2_voice.callback_end_worker_pilot_registry;
CREATE POLICY callback_end_registry_lock ON v2_voice.callback_end_worker_pilot_registry
    FOR UPDATE TO v2_callback_end_worker_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);
DROP POLICY IF EXISTS callback_end_intent_read ON v2_voice.callback_end_pilot_intents;
CREATE POLICY callback_end_intent_read ON v2_voice.callback_end_pilot_intents
    FOR SELECT TO v2_callback_end_owner_executor,v2_callback_end_worker_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS callback_end_intent_insert ON v2_voice.callback_end_pilot_intents;
CREATE POLICY callback_end_intent_insert ON v2_voice.callback_end_pilot_intents FOR INSERT TO v2_callback_end_owner_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND claimed_at IS NULL);
DROP POLICY IF EXISTS callback_end_intent_claim ON v2_voice.callback_end_pilot_intents;
CREATE POLICY callback_end_intent_claim ON v2_voice.callback_end_pilot_intents FOR UPDATE TO v2_callback_end_worker_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND claimed_at IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND claimed_at IS NOT NULL);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_end_owner_executor,v2_callback_end_worker_executor,
    v2_callback_end_owner_qa,v2_callback_end_worker_qa;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;
GRANT USAGE ON SCHEMA v2_identity TO v2_callback_end_owner_executor;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_end_owner_executor;
GRANT SELECT, UPDATE (enabled) ON v2_voice.callback_end_owner_pilot_registry TO v2_callback_end_owner_executor;
GRANT SELECT, UPDATE (enabled) ON v2_voice.callback_end_worker_pilot_registry TO v2_callback_end_worker_executor;
GRANT SELECT, INSERT (tenant_id,attempt_id,request_id,interaction_id,agent_id,pickup_revision,binding_id,
    runtime_id,adapter_boot,switch_core,observation_id,station_channel,recipient_channel,bridge_seq,bridge_at,
    token_digest,requested_at,stop_deadline) ON v2_voice.callback_end_pilot_intents TO v2_callback_end_owner_executor;
GRANT SELECT, UPDATE (claimed_at) ON v2_voice.callback_end_pilot_intents TO v2_callback_end_worker_executor;
GRANT SELECT (tenant_id,attempt_id,session_hash) ON v2_voice.callback_reservations TO v2_callback_end_owner_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,interaction_id,agent_id,offer_revision,state)
    ON v2_voice.callback_reservations TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline,settled_at)
    ON v2_voice.callback_station_claims TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,bridge_seq,bridge_at,station_terminal_seq,
    recipient_terminal_seq,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,kind) ON v2_voice.callback_receipt_pilot_inbox
    TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;
GRANT SELECT (tenant_id,id,queue_id,work_kind,state,revision,assigned_agent_id) ON v2_routing.interactions
    TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;
GRANT SELECT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox
    TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;
GRANT SELECT (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,retired_at,drained_at),
    UPDATE (retired_at) ON v2_voice.callback_station_runtimes TO v2_callback_end_worker_executor;
GRANT SELECT (tenant_id,binding,queue_id,id,opened_at,retired_at), UPDATE (retired_at)
    ON v2_voice.observations TO v2_callback_end_worker_executor;

DO $end_reads$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_receipt_pilot_inbox'::regclass,'v2_voice.callback_station_claims'::regclass,
        'v2_voice.callback_joined_attempts'::regclass,'v2_voice.callback_reservations'::regclass,
        'v2_voice.callback_station_runtimes'::regclass,'v2_voice.observations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_end_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_end_pilot_read ON %s FOR SELECT
            TO v2_callback_end_owner_executor,v2_callback_end_worker_executor
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
    END LOOP;
END;
$end_reads$;
DROP POLICY IF EXISTS callback_end_runtime_lock ON v2_voice.callback_station_runtimes;
CREATE POLICY callback_end_runtime_lock ON v2_voice.callback_station_runtimes FOR UPDATE TO v2_callback_end_worker_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS callback_end_observation_lock ON v2_voice.observations;
CREATE POLICY callback_end_observation_lock ON v2_voice.observations FOR UPDATE TO v2_callback_end_worker_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);

-- The two function owners see the same joined lineage and terminal inhibits.
-- The view executes with their existing RLS and narrow column grants.
CREATE OR REPLACE VIEW v2_voice.callback_end_pilot_scope WITH (security_invoker=true) AS
SELECT c.tenant_id,c.attempt_id,r.interaction_id,r.agent_id,r.offer_revision+2 AS pickup_revision,
    c.binding,c.queue_id,c.runtime_id,c.adapter_boot,c.switch_core,c.observation_id,c.token_digest,
    j.station_leg,j.recipient_leg,j.bridge_seq,j.bridge_at,i.state AS work_state,i.revision AS work_revision,
    r.state AS reservation_state,c.settled_at,j.finalized_at,j.final_outcome,
    (j.station_terminal_seq IS NOT NULL OR j.recipient_terminal_seq IS NOT NULL OR EXISTS (
        SELECT FROM v2_voice.callback_receipt_pilot_inbox AS terminal
        WHERE terminal.tenant_id=c.tenant_id AND terminal.attempt_id=c.attempt_id
          AND terminal.switch_core=c.switch_core AND terminal.kind IN ('station_terminal','recipient_terminal','recipient_no_answer')
    )) AS has_terminal
FROM v2_voice.callback_station_claims AS c
JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
    AND i.assigned_agent_id=r.agent_id AND i.work_kind='callback'
WHERE c.binding=r.binding AND c.queue_id=r.queue_id AND j.bridge_seq IS NOT NULL AND j.bridge_at<c.deadline
  AND (SELECT count(*) FROM v2_routing.outbox AS pickup
       WHERE pickup.tenant_id=c.tenant_id AND pickup.interaction_id=r.interaction_id AND pickup.event_kind='interaction.callback_bridged')=1
  AND EXISTS (SELECT FROM v2_routing.outbox AS pickup WHERE pickup.tenant_id=c.tenant_id AND pickup.interaction_id=r.interaction_id
      AND pickup.event_kind='interaction.callback_bridged' AND pickup.agent_id=r.agent_id
      AND pickup.revision=r.offer_revision+2 AND pickup.occurred_at=j.bridge_at);
ALTER VIEW v2_voice.callback_end_pilot_scope OWNER TO v2_schema_owner;
REVOKE ALL ON v2_voice.callback_end_pilot_scope FROM PUBLIC,v2_routing,v2_callback_end_owner_qa,v2_callback_end_worker_qa;
GRANT SELECT ON v2_voice.callback_end_pilot_scope TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;

CREATE OR REPLACE FUNCTION v2_voice.pilot_request_callback_end(p_tenant uuid,p_agent uuid,p_attempt uuid,
    p_interaction uuid,p_pickup_revision bigint,p_request uuid,p_session_hash bytea)
RETURNS TABLE (request_id uuid,requested_at timestamptz,stop_deadline timestamptz,outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $end_request$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_window record;
    scope record;
    intent record;
    sampled_now timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_end_owner_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_agent,zero_uuid),coalesce(p_attempt,zero_uuid),
           coalesce(p_interaction,zero_uuid),coalesce(p_request,zero_uuid))
       OR coalesce(p_pickup_revision,0)<1 OR octet_length(p_session_hash) IS DISTINCT FROM 32
       OR p_session_hash=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_end_owner_pilot_registry AS auth
        WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.agent_id=p_agent AND auth.attempt_id=p_attempt
          AND auth.enabled AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO grant_window FROM v2_voice.callback_end_owner_pilot_registry AS auth
    WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.agent_id=p_agent AND auth.attempt_id=p_attempt
      AND auth.enabled FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_window.not_before OR sampled_now>=grant_window.not_after THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session_hash) THEN RETURN; END IF;
    SELECT lineage.* INTO scope FROM v2_voice.callback_end_pilot_scope AS lineage
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    WHERE lineage.tenant_id=p_tenant AND lineage.attempt_id=p_attempt AND lineage.agent_id=p_agent
      AND lineage.interaction_id=p_interaction AND lineage.pickup_revision=p_pickup_revision AND r.session_hash=p_session_hash;
    IF NOT FOUND THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_window.not_before OR sampled_now>=grant_window.not_after OR scope.bridge_at>sampled_now
       OR NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session_hash) THEN RETURN; END IF;

    SELECT saved.* INTO intent FROM v2_voice.callback_end_pilot_intents AS saved
    WHERE saved.tenant_id=p_tenant AND saved.attempt_id=p_attempt;
    IF FOUND THEN
        IF (intent.request_id,intent.interaction_id,intent.agent_id,intent.pickup_revision,intent.binding_id,intent.runtime_id,
                intent.adapter_boot,intent.switch_core,intent.observation_id,intent.station_channel,intent.recipient_channel,
                intent.bridge_seq,intent.bridge_at,intent.token_digest) IS NOT DISTINCT FROM
           (p_request,p_interaction,p_agent,p_pickup_revision,scope.binding,scope.runtime_id,
                scope.adapter_boot,scope.switch_core,scope.observation_id,scope.station_leg,scope.recipient_leg,
                scope.bridge_seq,scope.bridge_at,scope.token_digest)
           AND ((scope.work_state='callback_active' AND scope.work_revision=p_pickup_revision
                 AND scope.reservation_state='connected' AND scope.finalized_at IS NULL) OR
                (scope.work_state='callback_wrap_up' AND scope.work_revision=p_pickup_revision+1
                 AND scope.reservation_state='connected' AND scope.final_outcome='bridged') OR
                (scope.work_state='callback_completed' AND scope.work_revision=p_pickup_revision+2
                 AND scope.reservation_state='completed' AND scope.final_outcome='bridged')) THEN
            RETURN QUERY SELECT intent.request_id,intent.requested_at,intent.stop_deadline,'replayed'::text;
        END IF;
        RETURN;
    END IF;

    IF scope.work_state<>'callback_active' OR scope.work_revision<>p_pickup_revision OR scope.reservation_state<>'connected'
       OR scope.has_terminal OR scope.finalized_at IS NOT NULL OR scope.settled_at IS NOT NULL THEN RETURN; END IF;
    INSERT INTO v2_voice.callback_end_pilot_intents (tenant_id,attempt_id,request_id,interaction_id,agent_id,pickup_revision,
        binding_id,runtime_id,adapter_boot,switch_core,observation_id,station_channel,recipient_channel,bridge_seq,bridge_at,
        token_digest,requested_at,stop_deadline)
    VALUES (p_tenant,p_attempt,p_request,p_interaction,p_agent,p_pickup_revision,scope.binding,scope.runtime_id,scope.adapter_boot,
        scope.switch_core,scope.observation_id,scope.station_leg,scope.recipient_leg,scope.bridge_seq,scope.bridge_at,
        scope.token_digest,sampled_now,sampled_now+interval '15 seconds')
    ON CONFLICT DO NOTHING;
    IF FOUND THEN
        RETURN QUERY SELECT p_request,sampled_now,sampled_now+interval '15 seconds','stored'::text;
    END IF;
END;
$end_request$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_claim_callback_end(p_tenant uuid,p_attempt uuid,p_request uuid,
    p_runtime uuid,p_adapter uuid,p_core uuid,p_observation uuid)
RETURNS TABLE (request_id uuid,binding_id uuid,station_channel uuid,recipient_channel uuid,bridge_seq bigint,
    stop_deadline timestamptz,claimed_at timestamptz,token_digest bytea)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $end_claim$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_window record;
    intent record;
    sampled_now timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_end_worker_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),coalesce(p_request,zero_uuid),
           coalesce(p_runtime,zero_uuid),coalesce(p_adapter,zero_uuid),coalesce(p_core,zero_uuid),coalesce(p_observation,zero_uuid))
       THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_end_worker_pilot_registry AS auth
        WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.runtime_id=p_runtime
          AND auth.adapter_boot=p_adapter AND auth.switch_core=p_core AND auth.observation_id=p_observation
          AND auth.enabled AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO grant_window FROM v2_voice.callback_end_worker_pilot_registry AS auth
    WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.runtime_id=p_runtime
      AND auth.adapter_boot=p_adapter AND auth.switch_core=p_core AND auth.observation_id=p_observation
      AND auth.enabled FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_window.not_before OR sampled_now>=grant_window.not_after THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT saved.* INTO intent FROM v2_voice.callback_end_pilot_intents AS saved
    JOIN v2_voice.callback_end_pilot_scope AS scope USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_runtimes AS runtime ON runtime.tenant_id=scope.tenant_id
      AND runtime.runtime_id=scope.runtime_id AND runtime.binding=scope.binding AND runtime.queue_id=scope.queue_id
      AND runtime.adapter_boot=scope.adapter_boot AND runtime.switch_core=scope.switch_core AND runtime.observation_id=scope.observation_id
    JOIN v2_voice.observations AS observation ON observation.tenant_id=runtime.tenant_id
      AND observation.binding=runtime.binding AND observation.queue_id=runtime.queue_id AND observation.id=runtime.observation_id
    WHERE saved.tenant_id=p_tenant AND saved.attempt_id=p_attempt AND saved.request_id=p_request
      AND (saved.runtime_id,saved.adapter_boot,saved.switch_core,saved.observation_id)=(p_runtime,p_adapter,p_core,p_observation)
      AND saved.claimed_at IS NULL AND scope.work_state='callback_active' AND scope.work_revision=saved.pickup_revision
      AND scope.reservation_state='connected' AND scope.settled_at IS NULL AND scope.finalized_at IS NULL AND NOT scope.has_terminal
      AND runtime.retired_at IS NULL AND runtime.drained_at IS NULL
      AND observation.opened_at IS NOT NULL AND observation.opened_at<=saved.requested_at AND observation.retired_at IS NULL
      AND (saved.interaction_id,saved.agent_id,saved.pickup_revision,saved.binding_id,saved.runtime_id,saved.adapter_boot,
           saved.switch_core,saved.observation_id,saved.station_channel,saved.recipient_channel,saved.bridge_seq,saved.bridge_at,saved.token_digest)
        = (scope.interaction_id,scope.agent_id,scope.pickup_revision,scope.binding,scope.runtime_id,scope.adapter_boot,
           scope.switch_core,scope.observation_id,scope.station_leg,scope.recipient_leg,scope.bridge_seq,scope.bridge_at,scope.token_digest)
    FOR UPDATE OF saved FOR SHARE OF runtime,observation;
    IF NOT FOUND THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_window.not_before OR sampled_now>=grant_window.not_after
       OR sampled_now<intent.requested_at OR sampled_now>=intent.stop_deadline THEN RETURN; END IF;

    -- Consume authority once. A caller must receive a successful commit
    -- before it can issue a command. An ambiguous response never permits a
    -- second claim, and a claim alone proves nothing about either terminal.
    UPDATE v2_voice.callback_end_pilot_intents AS saved SET claimed_at=sampled_now
    WHERE saved.tenant_id=p_tenant AND saved.attempt_id=p_attempt AND saved.request_id=p_request AND saved.claimed_at IS NULL;
    IF FOUND THEN
        RETURN QUERY SELECT intent.request_id,intent.binding_id,intent.station_channel,intent.recipient_channel,intent.bridge_seq,
            intent.stop_deadline,sampled_now,intent.token_digest;
    END IF;
END;
$end_claim$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_end_owner_executor,v2_callback_end_worker_executor;
ALTER FUNCTION v2_voice.pilot_request_callback_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) OWNER TO v2_callback_end_owner_executor;
ALTER FUNCTION v2_voice.pilot_claim_callback_end(uuid,uuid,uuid,uuid,uuid,uuid,uuid) OWNER TO v2_callback_end_worker_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_end_owner_executor,v2_callback_end_worker_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_request_callback_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea)
    FROM PUBLIC,v2_routing,v2_callback_end_worker_qa;
REVOKE ALL ON FUNCTION v2_voice.pilot_claim_callback_end(uuid,uuid,uuid,uuid,uuid,uuid,uuid)
    FROM PUBLIC,v2_routing,v2_callback_end_owner_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_request_callback_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) TO v2_callback_end_owner_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_claim_callback_end(uuid,uuid,uuid,uuid,uuid,uuid,uuid) TO v2_callback_end_worker_qa;
