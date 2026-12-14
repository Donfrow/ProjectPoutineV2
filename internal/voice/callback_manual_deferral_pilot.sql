-- Disposable signed-in manual Call Later. Install after the verified due pilot.
DO $roles$
DECLARE
    name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'manual callback deferral requires a disposable callback database';
    END IF;
    FOREACH name IN ARRAY ARRAY['v2_callback_manual_deferral_runtime_qa','v2_callback_manual_deferral_executor'] LOOP
        login_role := name='v2_callback_manual_deferral_runtime_qa';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name AND
                (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r ON r.oid IN (m.roleid,m.member)
                WHERE r.rolname=name) THEN RAISE EXCEPTION 'unexpected manual callback deferral role privileges'; END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_manual_deferral_pilot_registry (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_manual_deferral_pilot_queue_policy (
    tenant_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    effective_reason_ids uuid[] NOT NULL,
    PRIMARY KEY (tenant_id,queue_id),
    FOREIGN KEY (tenant_id,queue_id) REFERENCES v2_routing.queues(tenant_id,id)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_manual_deferral_pilot_episodes (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    source_task uuid NOT NULL,
    queue_id uuid NOT NULL,
    binding uuid NOT NULL,
    agent_id uuid NOT NULL,
    session_hash bytea NOT NULL CHECK (octet_length(session_hash)=32),
    request_id uuid NOT NULL,
    original_enqueued_at timestamptz NOT NULL CHECK (isfinite(original_enqueued_at)),
    from_revision bigint NOT NULL CHECK (from_revision BETWEEN 4 AND 9223372036854775805),
    revision bigint NOT NULL CHECK (revision-1=from_revision),
    attempt_count integer NOT NULL CHECK (attempt_count>0),
    deferral_minutes integer NOT NULL CHECK (deferral_minutes BETWEEN 1 AND 10080),
    max_attempts integer NOT NULL CHECK (max_attempts BETWEEN 1 AND 10 AND attempt_count<max_attempts),
    reason_code text NOT NULL CHECK (reason_code='customer_requested'),
    reason_label text NOT NULL CHECK (reason_label='Customer Requested'),
    reason_kind text NOT NULL CHECK (reason_kind='legacy'),
    bridge_at timestamptz NOT NULL,
    station_terminal_seq bigint NOT NULL CHECK (station_terminal_seq>0),
    recipient_terminal_seq bigint NOT NULL CHECK (recipient_terminal_seq>0 AND recipient_terminal_seq<>station_terminal_seq),
    wrap_at timestamptz NOT NULL,
    applied_at timestamptz NOT NULL,
    due_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,interaction_id,attempt_count),
    UNIQUE (tenant_id,agent_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_voice.callback_no_answer_apply_pilot_policy(tenant_id,interaction_id),
    CHECK (isfinite(bridge_at) AND isfinite(wrap_at) AND isfinite(applied_at) AND isfinite(due_at)
        AND bridge_at<=wrap_at AND wrap_at<=applied_at AND due_at=applied_at+make_interval(mins=>deferral_minutes))
);

DO $source$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_voice.callback_deferral_pilot_sources'::regclass
        AND conname='callback_deferral_manual_source_fk') THEN
        ALTER TABLE v2_voice.callback_deferral_pilot_sources ADD CONSTRAINT callback_deferral_manual_source_fk
            FOREIGN KEY (tenant_id,manual_attempt) REFERENCES v2_voice.callback_manual_deferral_pilot_episodes(tenant_id,attempt_id);
    END IF;
END;
$source$;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_manual_deferral_runtime_qa,v2_callback_manual_deferral_executor;
GRANT USAGE ON SCHEMA v2_routing,v2_identity TO v2_callback_manual_deferral_executor;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea),
    v2_voice.pilot_read_callback_terminal_receipts(uuid,uuid,timestamptz),v2_voice.enqueue_callback_deferral_pilot(uuid,uuid,uuid)
    TO v2_callback_manual_deferral_executor;

DO $tables$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_manual_deferral_pilot_registry'::regclass,
        'v2_voice.callback_manual_deferral_pilot_queue_policy'::regclass,'v2_voice.callback_manual_deferral_pilot_episodes'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_manual_deferral_runtime_qa',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_manual_deferral_executor',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_manual_deferral_pilot_queue_policy'::regclass,
        'v2_voice.callback_manual_deferral_pilot_episodes'::regclass,'v2_voice.callback_deferral_pilot_sources'::regclass,
        'v2_voice.callback_no_answer_apply_pilot_consumptions'::regclass,'v2_voice.callback_no_answer_apply_pilot_policy'::regclass,
        'v2_voice.callback_receipt_pilot_inbox'::regclass,'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.callback_requests'::regclass,'v2_voice.bindings'::regclass,
        'v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass,'v2_routing.agent_state'::regclass,'v2_routing.queue_members'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS manual_deferral_read ON %s',relation);
        EXECUTE format('CREATE POLICY manual_deferral_read ON %s FOR SELECT TO v2_callback_manual_deferral_executor USING (%s)',relation,tenant_scope);
    END LOOP;
END;
$tables$;

DROP TRIGGER IF EXISTS preserve_manual_deferral_episodes ON v2_voice.callback_manual_deferral_pilot_episodes;
CREATE TRIGGER preserve_manual_deferral_episodes BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_manual_deferral_pilot_episodes FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_deferral_transitions();

GRANT UPDATE (enabled) ON v2_voice.callback_manual_deferral_pilot_registry TO v2_callback_manual_deferral_executor;
DROP POLICY IF EXISTS manual_deferral_registry_read ON v2_voice.callback_manual_deferral_pilot_registry;
CREATE POLICY manual_deferral_registry_read ON v2_voice.callback_manual_deferral_pilot_registry FOR SELECT
    TO v2_callback_manual_deferral_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS manual_deferral_registry_lock ON v2_voice.callback_manual_deferral_pilot_registry;
CREATE POLICY manual_deferral_registry_lock ON v2_voice.callback_manual_deferral_pilot_registry FOR UPDATE
    TO v2_callback_manual_deferral_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);

GRANT INSERT ON v2_voice.callback_manual_deferral_pilot_episodes TO v2_callback_manual_deferral_executor;
DROP POLICY IF EXISTS manual_deferral_episode_insert ON v2_voice.callback_manual_deferral_pilot_episodes;
CREATE POLICY manual_deferral_episode_insert ON v2_voice.callback_manual_deferral_pilot_episodes FOR INSERT
    TO v2_callback_manual_deferral_executor WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT SELECT ON v2_voice.callback_deferral_pilot_sources,v2_voice.callback_no_answer_apply_pilot_consumptions,
    v2_voice.callback_no_answer_apply_pilot_policy TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body,stored_at)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline,
    settled_at,settlement_kind,station_leg,evidence_at) ON v2_voice.callback_station_claims TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
    station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,attempt_id,interaction_id,agent_id,queue_id,binding,offer_revision,session_hash,state),UPDATE (state)
    ON v2_voice.callback_reservations TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,id,queue_id,binding,source_task,callback_task,call_id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),UPDATE (enabled)
    ON v2_voice.bindings TO v2_callback_manual_deferral_executor;
GRANT UPDATE (effective_reason_ids) ON v2_voice.callback_manual_deferral_pilot_queue_policy TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,id,queue_id,external_id,state,work_kind,callback_source_id,enqueued_at,revision,assigned_agent_id,offer_expires_at),
    UPDATE (state,revision,assigned_agent_id) ON v2_routing.interactions TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,agent_id,available),UPDATE (idle_since) ON v2_routing.agent_state TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,queue_id,agent_id) ON v2_routing.queue_members TO v2_callback_manual_deferral_executor;
GRANT SELECT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at),
    INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_manual_deferral_executor;

DROP POLICY IF EXISTS manual_deferral_reservation_transition ON v2_voice.callback_reservations;
CREATE POLICY manual_deferral_reservation_transition ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_manual_deferral_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='connected')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='manual_deferred');
DROP POLICY IF EXISTS manual_deferral_work_transition ON v2_routing.interactions;
CREATE POLICY manual_deferral_work_transition ON v2_routing.interactions FOR UPDATE TO v2_callback_manual_deferral_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_wrap_up')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback'
        AND state='callback_deferred' AND assigned_agent_id IS NULL AND offer_expires_at IS NULL);
DROP POLICY IF EXISTS manual_deferral_agent_idle ON v2_routing.agent_state;
CREATE POLICY manual_deferral_agent_idle ON v2_routing.agent_state FOR UPDATE TO v2_callback_manual_deferral_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND available)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND available);
DROP POLICY IF EXISTS manual_deferral_outbox_write ON v2_routing.outbox;
CREATE POLICY manual_deferral_outbox_write ON v2_routing.outbox FOR INSERT TO v2_callback_manual_deferral_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND event_kind='interaction.callback_deferred' AND agent_id IS NOT NULL);
DROP POLICY IF EXISTS manual_deferral_binding_lock ON v2_voice.bindings;
CREATE POLICY manual_deferral_binding_lock ON v2_voice.bindings FOR UPDATE TO v2_callback_manual_deferral_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS manual_deferral_queue_policy_lock ON v2_voice.callback_manual_deferral_pilot_queue_policy;
CREATE POLICY manual_deferral_queue_policy_lock ON v2_voice.callback_manual_deferral_pilot_queue_policy FOR UPDATE TO v2_callback_manual_deferral_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);

GRANT SELECT (tenant_id,attempt_id,interaction_id,deferred_revision,revision,action,occurred_at)
    ON v2_voice.callback_deferral_pilot_transitions TO v2_callback_manual_deferral_executor;
DROP POLICY IF EXISTS manual_deferral_due_history_read ON v2_voice.callback_deferral_pilot_transitions;
CREATE POLICY manual_deferral_due_history_read ON v2_voice.callback_deferral_pilot_transitions FOR SELECT
    TO v2_callback_manual_deferral_executor USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE OR REPLACE FUNCTION v2_voice.callback_manual_deferral_history_closed(
    p_tenant uuid,p_attempt uuid,p_interaction uuid,p_agent uuid,p_wrap_revision bigint
) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $history$
    SELECT EXISTS (
        SELECT FROM v2_voice.callback_manual_deferral_pilot_episodes AS h
        JOIN v2_voice.callback_deferral_pilot_sources AS s USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
        WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
          AND (h.tenant_id,h.attempt_id,h.interaction_id,h.agent_id,h.from_revision)=(p_tenant,p_attempt,p_interaction,p_agent,p_wrap_revision)
          AND s.source_kind='manual' AND r.state='manual_deferred'
          AND (h.interaction_id,h.agent_id,h.queue_id,h.binding,h.session_hash,h.from_revision)
              =(r.interaction_id,r.agent_id,r.queue_id,r.binding,r.session_hash,r.offer_revision+3)
          AND (h.bridge_at,h.station_terminal_seq,h.recipient_terminal_seq)=(j.bridge_at,j.station_terminal_seq,j.recipient_terminal_seq)
          AND j.final_outcome='bridged' AND j.finalized_at<=h.applied_at
          AND EXISTS (SELECT FROM v2_routing.outbox AS e WHERE
              (e.tenant_id,e.interaction_id,e.agent_id,e.revision,e.event_kind,e.occurred_at)
              =(p_tenant,p_interaction,p_agent,h.from_revision-1,'interaction.callback_bridged',h.bridge_at))
          AND EXISTS (SELECT FROM v2_routing.outbox AS e WHERE
              (e.tenant_id,e.interaction_id,e.agent_id,e.revision,e.event_kind,e.occurred_at)
              =(p_tenant,p_interaction,p_agent,h.from_revision,'interaction.callback_wrap_up',h.wrap_at))
          AND EXISTS (SELECT FROM v2_routing.outbox AS e WHERE
              (e.tenant_id,e.interaction_id,e.agent_id,e.revision,e.event_kind,e.occurred_at)
              =(p_tenant,p_interaction,p_agent,h.revision,'interaction.callback_deferred',h.applied_at)))
$history$;

-- Existing projectors still reject extra lifecycle events. An earlier event
-- only ceases to be a conflict if a closed manual episode explains it exactly.
CREATE OR REPLACE FUNCTION v2_voice.callback_manual_deferral_unexplained_events(
    p_tenant uuid,p_interaction uuid,p_before_revision bigint,p_kind text
) RETURNS bigint LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $events$
    SELECT count(*) FROM (
        SELECT 1 FROM v2_routing.outbox AS o
        WHERE (o.tenant_id,o.interaction_id,o.event_kind)=(p_tenant,p_interaction,p_kind)
          AND p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
          AND NOT EXISTS (SELECT FROM v2_voice.callback_manual_deferral_pilot_episodes AS h
              WHERE (h.tenant_id,h.interaction_id,h.agent_id)=(o.tenant_id,o.interaction_id,o.agent_id)
                AND h.revision<p_before_revision
                AND ((o.event_kind='interaction.callback_bridged' AND (o.revision,o.occurred_at)=(h.from_revision-1,h.bridge_at))
                    OR (o.event_kind='interaction.callback_wrap_up' AND (o.revision,o.occurred_at)=(h.from_revision,h.wrap_at)))
                AND v2_voice.callback_manual_deferral_history_closed(h.tenant_id,h.attempt_id,h.interaction_id,h.agent_id,h.from_revision))
        LIMIT 2
    ) AS conflicts
$events$;

-- Both charging roles call this under the original tenant lock. A prior
-- charge must be contiguous and have its exact, already resumed due episode.
CREATE OR REPLACE FUNCTION v2_voice.callback_manual_deferral_budget(p_tenant uuid,p_interaction uuid,p_source uuid,
    p_enqueued_at timestamptz,p_max integer,p_minutes integer,p_revision bigint)
RETURNS TABLE(previous_count integer,highest_count integer,history_matches boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $budget$
    WITH charges AS (
        SELECT a.tenant_id,a.attempt_id,a.interaction_id,a.source_task,a.original_enqueued_at,a.attempt_count,
            a.max_attempts,a.deferral_minutes,a.revision,a.interaction_state='callback_deferred' AS valid
        FROM v2_voice.callback_no_answer_apply_pilot_consumptions AS a WHERE (a.tenant_id,a.interaction_id)=(p_tenant,p_interaction)
        UNION ALL
        SELECT h.tenant_id,h.attempt_id,h.interaction_id,h.source_task,h.original_enqueued_at,h.attempt_count,
            h.max_attempts,h.deferral_minutes,h.revision,
            v2_voice.callback_manual_deferral_history_closed(h.tenant_id,h.attempt_id,h.interaction_id,h.agent_id,h.from_revision)
        FROM v2_voice.callback_manual_deferral_pilot_episodes AS h WHERE (h.tenant_id,h.interaction_id)=(p_tenant,p_interaction)
    ), ordered AS (
        SELECT c.*,row_number() OVER (ORDER BY c.attempt_count) AS ordinal
        FROM charges AS c WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
    )
    SELECT count(*)::integer,coalesce(max(c.attempt_count),0),coalesce(bool_and(c.valid AND c.ordinal=c.attempt_count
        AND (c.source_task,c.original_enqueued_at,c.max_attempts,c.deferral_minutes)=(p_source,p_enqueued_at,p_max,p_minutes)
        AND c.revision<p_revision AND EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_transitions AS h
            JOIN v2_routing.outbox AS o ON (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)
                =(h.tenant_id,h.interaction_id,h.revision,'interaction.callback_resumed',h.occurred_at)
            WHERE (h.tenant_id,h.attempt_id,h.interaction_id,h.deferred_revision,h.action)
                =(c.tenant_id,c.attempt_id,c.interaction_id,c.revision,'resume') AND h.revision<p_revision AND o.agent_id IS NULL)),true)
    FROM ordered AS c
$budget$;

CREATE OR REPLACE FUNCTION v2_voice.callback_manual_deferral_pilot_current(p_tenant uuid,p_interaction uuid,p_attempt uuid)
RETURNS SETOF v2_voice.callback_deferral_pilot_outstanding
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $exact$
    SELECT h.tenant_id,h.interaction_id,h.revision,h.due_at,h.attempt_id,h.source_task,h.queue_id,h.binding,h.original_enqueued_at
    FROM v2_voice.callback_manual_deferral_pilot_episodes AS h
    JOIN v2_voice.callback_no_answer_apply_pilot_policy AS p USING (tenant_id,interaction_id)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id)=(h.tenant_id,h.interaction_id,h.queue_id,h.source_task)
    JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.callback_task,q.source_task,q.queue_id,q.binding)
        =(h.tenant_id,h.interaction_id,h.source_task,h.queue_id,h.binding)
    JOIN v2_routing.interactions AS src ON (src.tenant_id,src.id,src.queue_id)=(h.tenant_id,h.source_task,h.queue_id)
    WHERE (h.tenant_id,h.interaction_id,h.attempt_id)=(p_tenant,p_interaction,p_attempt)
      AND (h.deferral_minutes,h.max_attempts)=(p.deferral_minutes,p.max_attempts)
      AND i.state='callback_deferred' AND i.work_kind='callback' AND i.revision=h.revision AND i.assigned_agent_id IS NULL
      AND i.offer_expires_at IS NULL AND i.enqueued_at=h.original_enqueued_at AND i.external_id='callback:' || q.id::text
      AND src.state='callback_converted' AND src.work_kind='standard' AND src.external_id='voice:' || q.call_id::text
      AND src.enqueued_at=h.original_enqueued_at AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
      AND v2_voice.callback_manual_deferral_history_closed(h.tenant_id,h.attempt_id,h.interaction_id,h.agent_id,h.from_revision)
$exact$;

CREATE OR REPLACE FUNCTION v2_voice.callback_manual_deferral_pilot_schedule(p_tenant uuid,p_attempt uuid)
RETURNS TABLE(interval_seconds bigint,attempt_count integer)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $schedule$
    SELECT h.deferral_minutes::bigint*60,h.attempt_count FROM v2_voice.callback_manual_deferral_pilot_episodes AS h
    WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid AND (h.tenant_id,h.attempt_id)=(p_tenant,p_attempt)
      AND h.due_at=h.applied_at+make_interval(mins=>h.deferral_minutes)
$schedule$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_apply_callback_manual_deferral(p_tenant uuid,p_agent uuid,p_attempt uuid,p_interaction uuid,
    p_wrap_revision bigint,p_session bytea,p_request uuid,p_reason text)
RETURNS TABLE(outcome text,attempt_count integer,due_at timestamptz,revision bigint,occurred_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $apply$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_from timestamptz;
    grant_until timestamptz;
    native record;
    scope record;
    budget record;
    saved v2_voice.callback_manual_deferral_pilot_episodes%ROWTYPE;
    sampled_now timestamptz;
    next_due timestamptz;
    next_count integer;
    wrap_time timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_manual_deferral_runtime_qa' OR current_setting('transaction_isolation')<>'read committed'
        OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_agent,zero_uuid),coalesce(p_attempt,zero_uuid),
            coalesce(p_interaction,zero_uuid),coalesce(p_request,zero_uuid))
        OR coalesce(p_wrap_revision,0) NOT BETWEEN 4 AND 9223372036854775805
        OR coalesce(octet_length(p_session),0)<>32 OR p_reason IS DISTINCT FROM 'customer_requested' THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_manual_deferral_pilot_registry AS g
        WHERE (g.role_oid,g.tenant_id,g.attempt_id)=(caller_oid,p_tenant,p_attempt) AND g.enabled
            AND clock_timestamp()>=g.not_before AND clock_timestamp()<g.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT g.not_before,g.not_after INTO grant_from,grant_until FROM v2_voice.callback_manual_deferral_pilot_registry AS g
    WHERE (g.role_oid,g.tenant_id,g.attempt_id)=(caller_oid,p_tenant,p_attempt) AND g.enabled FOR SHARE OF g;
    IF NOT FOUND OR clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RETURN; END IF;

    SELECT h.* INTO saved FROM v2_voice.callback_manual_deferral_pilot_episodes AS h
    WHERE (h.tenant_id,h.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF (saved.agent_id,saved.session_hash) IS DISTINCT FROM (p_agent,p_session)
            OR NOT v2_voice.callback_manual_deferral_history_closed(p_tenant,p_attempt,saved.interaction_id,p_agent,saved.from_revision)
            OR clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN RETURN; END IF;
        IF (saved.request_id,saved.interaction_id,saved.from_revision,saved.reason_code)=(p_request,p_interaction,p_wrap_revision,p_reason) THEN
            RETURN QUERY SELECT 'replayed'::text,saved.attempt_count,saved.due_at,saved.revision,saved.applied_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::integer,NULL::timestamptz,NULL::bigint,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    SELECT r.queue_id,r.binding,r.offer_revision,q.source_task,i.enqueued_at,p.max_attempts,p.deferral_minutes,
        c.settled_at,c.settlement_kind,c.station_leg AS settled_leg,c.evidence_at,
        j.station_leg,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,j.recipient_terminal_seq,j.recipient_terminal_at,j.finalized_at
    INTO scope
    FROM v2_voice.callback_reservations AS r
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
    JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.binding,i.callback_source_id)
    JOIN v2_routing.interactions AS src ON (src.tenant_id,src.id,src.queue_id)=(r.tenant_id,q.source_task,r.queue_id)
    JOIN v2_voice.callback_no_answer_apply_pilot_policy AS p ON (p.tenant_id,p.interaction_id)=(r.tenant_id,r.interaction_id)
    JOIN v2_voice.callback_manual_deferral_pilot_queue_policy AS qp ON (qp.tenant_id,qp.queue_id)=(r.tenant_id,r.queue_id)
    JOIN v2_voice.bindings AS b ON (b.tenant_id,b.generation,b.queue_id)=(r.tenant_id,r.binding,r.queue_id)
    JOIN v2_routing.agent_state AS a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
    JOIN v2_routing.queue_members AS m ON (m.tenant_id,m.queue_id,m.agent_id)=(r.tenant_id,r.queue_id,r.agent_id)
    WHERE (r.tenant_id,r.attempt_id,r.agent_id,r.interaction_id,r.session_hash)=(p_tenant,p_attempt,p_agent,p_interaction,p_session)
        AND r.state='connected' AND i.state='callback_wrap_up' AND i.work_kind='callback' AND i.offer_expires_at IS NULL
        AND i.revision=p_wrap_revision AND r.offer_revision=p_wrap_revision-3 AND a.available
        AND (c.binding,c.queue_id)=(r.binding,r.queue_id) AND j.final_outcome='bridged' AND j.finalized_at IS NOT NULL
        AND qp.effective_reason_ids=ARRAY[]::uuid[]
        AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
        AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL AND i.external_id='callback:' || q.id::text
        AND src.state='callback_converted' AND src.work_kind='standard' AND src.external_id='voice:' || q.call_id::text
        AND src.enqueued_at=i.enqueued_at AND isfinite(i.enqueued_at)
    FOR SHARE OF b,qp;
    IF NOT FOUND THEN RETURN; END IF;
    IF EXISTS (SELECT FROM v2_voice.callback_manual_deferral_pilot_episodes AS h
        WHERE (h.tenant_id,h.agent_id,h.request_id)=(p_tenant,p_agent,p_request)) THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::integer,NULL::timestamptz,NULL::bigint,NULL::timestamptz;
        RETURN;
    END IF;

    sampled_now := clock_timestamp();
    SELECT n.* INTO native FROM v2_voice.pilot_read_callback_terminal_receipts(p_tenant,p_attempt,sampled_now) AS n;
    IF NOT FOUND OR (scope.station_terminal_seq,scope.station_terminal_at,scope.recipient_terminal_seq,scope.recipient_terminal_at)
        IS DISTINCT FROM (native.native_station_seq,native.native_station_at,native.native_recipient_seq,native.native_recipient_at)
        OR scope.settlement_kind IS DISTINCT FROM 'station-terminal' OR scope.settled_leg IS DISTINCT FROM scope.station_leg
        OR scope.evidence_at IS DISTINCT FROM native.native_station_at OR scope.settled_at IS NULL THEN RETURN; END IF;
    wrap_time := greatest(native.native_station_at,native.native_recipient_at);
    IF scope.settled_at<wrap_time OR scope.finalized_at<wrap_time OR greatest(scope.settled_at,scope.finalized_at)>sampled_now OR
        v2_voice.callback_manual_deferral_unexplained_events(p_tenant,p_interaction,scope.offer_revision,'interaction.callback_bridged')<>1 OR
        v2_voice.callback_manual_deferral_unexplained_events(p_tenant,p_interaction,scope.offer_revision,'interaction.callback_wrap_up')<>1 OR
        v2_voice.callback_manual_deferral_unexplained_events(p_tenant,p_interaction,scope.offer_revision,'interaction.callback_completed')<>0 OR
        NOT EXISTS (SELECT FROM v2_routing.outbox AS e WHERE
            (e.tenant_id,e.interaction_id,e.agent_id,e.revision,e.event_kind,e.occurred_at)
            =(p_tenant,p_interaction,p_agent,p_wrap_revision-1,'interaction.callback_bridged',scope.bridge_at)) OR
        NOT EXISTS (SELECT FROM v2_routing.outbox AS e WHERE
            (e.tenant_id,e.interaction_id,e.agent_id,e.revision,e.event_kind,e.occurred_at)
            =(p_tenant,p_interaction,p_agent,p_wrap_revision,'interaction.callback_wrap_up',wrap_time)) OR
        EXISTS (SELECT FROM v2_routing.outbox AS e WHERE (e.tenant_id,e.interaction_id)=(p_tenant,p_interaction) AND e.revision>p_wrap_revision)
        THEN RETURN; END IF;
    SELECT h.* INTO budget FROM v2_voice.callback_manual_deferral_budget(p_tenant,p_interaction,scope.source_task,scope.enqueued_at,
        scope.max_attempts,scope.deferral_minutes,p_wrap_revision) AS h;
    IF NOT FOUND OR NOT budget.history_matches OR budget.previous_count<>budget.highest_count THEN RETURN; END IF;
    next_count := budget.previous_count+1;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until OR sampled_now<wrap_time THEN RETURN; END IF;
    IF next_count>=scope.max_attempts THEN
        RETURN QUERY SELECT 'exhausted'::text,NULL::integer,NULL::timestamptz,NULL::bigint,NULL::timestamptz;
        RETURN;
    END IF;
    next_due := sampled_now+make_interval(mins=>scope.deferral_minutes);
    BEGIN
        UPDATE v2_voice.callback_reservations AS r SET state='manual_deferred'
        WHERE (r.tenant_id,r.attempt_id,r.agent_id,r.interaction_id,r.session_hash,r.state)
            =(p_tenant,p_attempt,p_agent,p_interaction,p_session,'connected');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        UPDATE v2_routing.interactions AS i SET state='callback_deferred',assigned_agent_id=NULL,revision=p_wrap_revision+1
        WHERE (i.tenant_id,i.id,i.revision,i.assigned_agent_id,i.state)=(p_tenant,p_interaction,p_wrap_revision,p_agent,'callback_wrap_up');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        UPDATE v2_routing.agent_state AS a SET idle_since=sampled_now WHERE (a.tenant_id,a.agent_id)=(p_tenant,p_agent) AND a.available;
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        INSERT INTO v2_voice.callback_manual_deferral_pilot_episodes(tenant_id,attempt_id,interaction_id,source_task,queue_id,binding,agent_id,
            session_hash,request_id,original_enqueued_at,from_revision,revision,attempt_count,deferral_minutes,max_attempts,reason_code,
            reason_label,reason_kind,bridge_at,station_terminal_seq,recipient_terminal_seq,wrap_at,applied_at,due_at)
        VALUES (p_tenant,p_attempt,p_interaction,scope.source_task,scope.queue_id,scope.binding,p_agent,p_session,p_request,scope.enqueued_at,
            p_wrap_revision,p_wrap_revision+1,next_count,scope.deferral_minutes,scope.max_attempts,p_reason,'Customer Requested','legacy',
            scope.bridge_at,native.native_station_seq,native.native_recipient_seq,wrap_time,sampled_now,next_due);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,p_interaction,p_wrap_revision+1,'interaction.callback_deferred',p_agent,sampled_now);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        PERFORM v2_voice.enqueue_callback_deferral_pilot(p_tenant,p_interaction,p_attempt);
        IF clock_timestamp()<sampled_now OR clock_timestamp()>=grant_until OR NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN
            RAISE SQLSTATE 'P1011';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1011' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,next_count,next_due,p_wrap_revision+1,sampled_now;
END;
$apply$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_manual_deferral_executor;
DO $functions$
DECLARE
    fn regprocedure;
BEGIN
    FOREACH fn IN ARRAY ARRAY['v2_voice.callback_manual_deferral_history_closed(uuid,uuid,uuid,uuid,bigint)'::regprocedure,
        'v2_voice.callback_manual_deferral_unexplained_events(uuid,uuid,bigint,text)'::regprocedure,
        'v2_voice.callback_manual_deferral_budget(uuid,uuid,uuid,timestamptz,integer,integer,bigint)'::regprocedure,
        'v2_voice.callback_manual_deferral_pilot_current(uuid,uuid,uuid)'::regprocedure,
        'v2_voice.callback_manual_deferral_pilot_schedule(uuid,uuid)'::regprocedure,
        'v2_voice.pilot_apply_callback_manual_deferral(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)'::regprocedure] LOOP
        EXECUTE format('ALTER FUNCTION %s OWNER TO v2_callback_manual_deferral_executor',fn);
        EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC',fn);
    END LOOP;
END;
$functions$;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_manual_deferral_executor;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_apply_callback_manual_deferral(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)
    TO v2_callback_manual_deferral_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.callback_manual_deferral_history_closed(uuid,uuid,uuid,uuid,bigint)
    TO v2_callback_pickup_executor,v2_callback_settle_executor;
GRANT EXECUTE ON FUNCTION v2_voice.callback_manual_deferral_unexplained_events(uuid,uuid,bigint,text)
    TO v2_callback_pickup_executor,v2_callback_settle_executor,v2_callback_no_answer_executor,v2_callback_no_answer_apply_executor;
GRANT EXECUTE ON FUNCTION v2_voice.callback_manual_deferral_budget(uuid,uuid,uuid,timestamptz,integer,integer,bigint)
    TO v2_callback_no_answer_apply_executor;
GRANT EXECUTE ON FUNCTION v2_voice.callback_manual_deferral_pilot_current(uuid,uuid,uuid),
    v2_voice.callback_manual_deferral_pilot_schedule(uuid,uuid) TO v2_callback_deferral_mutate_executor;
