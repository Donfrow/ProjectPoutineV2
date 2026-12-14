-- Disposable callback pickup projection. Apply after the V2 schemas and
-- receipt ingress pilot, as the scratch bootstrap administrator.
DO $pickup_roles$
DECLARE
    role_name text;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback pickup pilot requires a disposable callback database';
    END IF;

    FOREACH role_name IN ARRAY ARRAY['v2_callback_pickup_executor','v2_callback_pickup_runtime_qa'] LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN role_name='v2_callback_pickup_executor' THEN 'NOLOGIN' ELSE 'LOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
                OR rolcanlogin<>(role_name='v2_callback_pickup_runtime_qa')))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
                ON (r.oid=m.roleid OR r.oid=m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback pickup pilot role privileges';
        END IF;
    END LOOP;
END;
$pickup_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_pickup_pilot_registry (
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
ALTER TABLE v2_voice.callback_pickup_pilot_registry OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_pickup_pilot_registry ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_pickup_pilot_registry FROM PUBLIC,v2_routing,v2_callback_pickup_runtime_qa;

DROP POLICY IF EXISTS pickup_pilot_registry_read ON v2_voice.callback_pickup_pilot_registry;
CREATE POLICY pickup_pilot_registry_read ON v2_voice.callback_pickup_pilot_registry
    FOR SELECT TO v2_callback_pickup_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS pickup_pilot_registry_lock ON v2_voice.callback_pickup_pilot_registry;
CREATE POLICY pickup_pilot_registry_lock ON v2_voice.callback_pickup_pilot_registry
    FOR UPDATE TO v2_callback_pickup_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_pickup_runtime_qa,v2_callback_pickup_executor;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_pickup_executor;
-- The executor alone needs this column grant for the revocation row lock.
GRANT SELECT (role_oid,tenant_id,attempt_id,enabled,not_before,not_after), UPDATE (enabled)
    ON v2_voice.callback_pickup_pilot_registry TO v2_callback_pickup_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_pickup_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline,settled_at)
    ON v2_voice.callback_station_claims TO v2_callback_pickup_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,bridge_claimed_at,bridge_seq,bridge_at,
              station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at),
    UPDATE (bridge_seq,bridge_at) ON v2_voice.callback_joined_attempts TO v2_callback_pickup_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,interaction_id,agent_id,offer_revision,state), UPDATE (state)
    ON v2_voice.callback_reservations TO v2_callback_pickup_executor;
GRANT SELECT (tenant_id,id,queue_id,work_kind,state,revision,assigned_agent_id), UPDATE (state,revision)
    ON v2_routing.interactions TO v2_callback_pickup_executor;
GRANT SELECT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at),
    INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
    ON v2_routing.outbox TO v2_callback_pickup_executor;

DO $pickup_read_policies$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_receipt_pilot_inbox'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS pickup_pilot_read ON %s', relation);
        EXECUTE format('CREATE POLICY pickup_pilot_read ON %s FOR SELECT TO v2_callback_pickup_executor
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)', relation);
    END LOOP;
END;
$pickup_read_policies$;

DROP POLICY IF EXISTS pickup_pilot_join_update ON v2_voice.callback_joined_attempts;
CREATE POLICY pickup_pilot_join_update ON v2_voice.callback_joined_attempts FOR UPDATE TO v2_callback_pickup_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND bridge_seq IS NULL AND finalized_at IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND bridge_seq IS NOT NULL AND finalized_at IS NULL);
DROP POLICY IF EXISTS pickup_pilot_reservation_update ON v2_voice.callback_reservations;
CREATE POLICY pickup_pilot_reservation_update ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_pickup_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='connected');
-- Routing has a permissive tenant policy already. Add restrictive policies so
-- its general permission cannot widen these callback transition grants.
DROP POLICY IF EXISTS pickup_pilot_work_update ON v2_routing.interactions;
CREATE POLICY pickup_pilot_work_update ON v2_routing.interactions AS RESTRICTIVE FOR UPDATE TO v2_callback_pickup_executor
    USING (work_kind='callback' AND state='callback_reserved') WITH CHECK (work_kind='callback' AND state='callback_active');
DROP POLICY IF EXISTS pickup_pilot_outbox_insert ON v2_routing.outbox;
CREATE POLICY pickup_pilot_outbox_insert ON v2_routing.outbox AS RESTRICTIVE FOR INSERT TO v2_callback_pickup_executor
    WITH CHECK (event_kind='interaction.callback_bridged');

CREATE OR REPLACE FUNCTION v2_voice.pilot_project_callback_pickup(p_tenant uuid, p_attempt uuid)
RETURNS TABLE (native_seq bigint, occurred_at timestamptz, revision bigint, outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $pickup_projection$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    authorized_from timestamptz;
    authorized_until timestamptz;
    sampled_now timestamptz;
    proof record;
    payload jsonb;
    expected_scope json;
    expected_payload json;
    canonical_times text[];
    native_bridge_at timestamptz;
    pickup_revision bigint;
    pickup_count bigint;
    manual_history boolean := false;
BEGIN
    IF SESSION_USER<>'v2_callback_pickup_runtime_qa' OR coalesce(p_tenant,zero_uuid)=zero_uuid
       OR coalesce(p_attempt,zero_uuid)=zero_uuid THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_pickup_pilot_registry AS auth
        WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.enabled
          AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO authorized_from,authorized_until
    FROM v2_voice.callback_pickup_pilot_registry AS auth
    WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.enabled
    FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT b.sequence AS bridge_sequence,b.digest AS bridge_digest,b.canonical_body,
           c.binding,c.runtime_id,c.adapter_boot,c.switch_core,c.observation_id,c.token_digest,c.deadline,c.settled_at,
           j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.bridge_claimed_at,j.bridge_seq,j.bridge_at,
           j.station_terminal_seq,j.station_terminal_at,j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at,
           r.interaction_id,r.agent_id,r.offer_revision,r.state AS reservation_state,i.state AS work_state,i.revision AS work_revision
    INTO proof
    FROM v2_voice.callback_receipt_pilot_inbox AS b
    JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
      AND (i.assigned_agent_id=r.agent_id OR r.state='manual_deferred') AND i.work_kind='callback'
    WHERE b.tenant_id=p_tenant AND b.attempt_id=p_attempt AND b.kind='bridge'
      AND b.switch_core=c.switch_core AND c.binding=r.binding AND c.queue_id=r.queue_id;
    IF NOT FOUND OR octet_length(proof.canonical_body) NOT BETWEEN 1 AND 2048
       OR sha256(proof.canonical_body) IS DISTINCT FROM proof.bridge_digest THEN RETURN; END IF;

    BEGIN
        payload := convert_from(proof.canonical_body,'UTF8')::jsonb;
        native_bridge_at := (payload->>'at')::timestamptz;
    EXCEPTION WHEN data_exception THEN
        RETURN;
    END;
    sampled_now := clock_timestamp();
    IF sampled_now<authorized_from OR sampled_now>=authorized_until OR native_bridge_at IS NULL OR NOT isfinite(native_bridge_at)
       OR native_bridge_at<='1970-01-01T00:00:00Z'::timestamptz OR native_bridge_at>sampled_now
       OR proof.bridge_claimed_at IS NULL OR native_bridge_at<proof.bridge_claimed_at
       OR native_bridge_at<proof.park_at OR native_bridge_at>=proof.deadline OR proof.bridge_sequence<=proof.park_seq
       OR proof.station_terminal_seq<=proof.bridge_sequence OR proof.station_terminal_at<native_bridge_at
       OR proof.recipient_terminal_seq<=proof.bridge_sequence OR proof.recipient_terminal_at<native_bridge_at THEN RETURN; END IF;

    -- Rebuild the canonical wire from the immutable parent claim and joined
    -- attempt. The worker accepts no caller-supplied native fact or digest.
    SELECT array_agg(to_char(t.at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
                coalesce('.' || nullif(rtrim(to_char(t.at AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z' ORDER BY t.ordinality)
    INTO canonical_times
    FROM unnest(ARRAY[proof.deadline,proof.park_at,native_bridge_at]) WITH ORDINALITY AS t(at,ordinality);
    expected_scope := json_build_object('tenant',p_tenant,'binding',proof.binding,'observation',proof.observation_id,
        'runtime',proof.runtime_id,'adapterBoot',proof.adapter_boot,'switchCore',proof.switch_core,'attempt',p_attempt,
        'station',proof.station_leg,'recipient',proof.recipient_leg,'tokenDigest',encode(proof.token_digest,'hex'),
        'deadline',canonical_times[1],'parkAt',canonical_times[2],'parkSequence',proof.park_seq);
    expected_payload := json_build_object('scope',expected_scope,'kind','bridge','leg',proof.station_leg,
        'peer',proof.recipient_leg,'sequence',proof.bridge_sequence,'at',canonical_times[3]);
    IF convert_to(regexp_replace(expected_payload::text,'[[:space:]]','','g'),'UTF8')<>proof.canonical_body THEN RETURN; END IF;

    -- Terminal-first inbox delivery orders native facts by same-boot sequence.
    -- Cached terminal UTC remains opaque until a separate settlement decision.
    IF EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS terminal
        WHERE terminal.tenant_id=p_tenant AND terminal.attempt_id=p_attempt AND terminal.kind<>'bridge'
          AND (terminal.switch_core<>proof.switch_core OR terminal.sequence<=proof.bridge_sequence)) THEN RETURN; END IF;

    pickup_revision := proof.offer_revision+2;
    IF to_regprocedure('v2_voice.callback_manual_deferral_history_closed(uuid,uuid,uuid,uuid,bigint)') IS NOT NULL THEN
        IF proof.reservation_state='manual_deferred' AND proof.work_revision>=pickup_revision+2 THEN
            manual_history := v2_voice.callback_manual_deferral_history_closed(p_tenant,p_attempt,proof.interaction_id,proof.agent_id,pickup_revision+1);
        END IF;
        IF manual_history THEN
            SELECT count(*) INTO pickup_count FROM v2_routing.outbox AS o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind)
                =(p_tenant,proof.interaction_id,pickup_revision,'interaction.callback_bridged');
        ELSE
            pickup_count := v2_voice.callback_manual_deferral_unexplained_events(
                p_tenant,proof.interaction_id,proof.offer_revision,'interaction.callback_bridged');
        END IF;
    ELSE
        SELECT count(*) INTO pickup_count FROM (
            SELECT 1 FROM v2_routing.outbox AS o
            WHERE o.tenant_id=p_tenant AND o.interaction_id=proof.interaction_id AND o.event_kind='interaction.callback_bridged'
            LIMIT 2
        ) AS pickups;
    END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<authorized_from OR sampled_now>=authorized_until THEN RETURN; END IF;
    IF proof.bridge_seq IS NOT NULL THEN
        IF pickup_count=1 AND proof.bridge_seq=proof.bridge_sequence AND proof.bridge_at=native_bridge_at AND
           ((proof.work_state='callback_active' AND proof.work_revision=pickup_revision
                 AND proof.reservation_state='connected' AND proof.finalized_at IS NULL) OR
            (proof.work_state='callback_wrap_up' AND proof.work_revision=pickup_revision+1
                 AND proof.reservation_state='connected' AND proof.final_outcome='bridged') OR
            (proof.work_state='callback_completed' AND proof.work_revision=pickup_revision+2
                 AND proof.reservation_state='completed' AND proof.final_outcome='bridged') OR
            (manual_history AND proof.final_outcome='bridged')) AND
           EXISTS (SELECT FROM v2_routing.outbox AS o WHERE o.tenant_id=p_tenant AND o.interaction_id=proof.interaction_id
               AND o.revision=pickup_revision AND o.event_kind='interaction.callback_bridged'
               AND o.agent_id=proof.agent_id AND o.occurred_at=native_bridge_at) THEN
            sampled_now := clock_timestamp();
            IF sampled_now>=authorized_from AND sampled_now<authorized_until THEN
                RETURN QUERY SELECT proof.bridge_sequence,native_bridge_at,pickup_revision,'replayed'::text;
            END IF;
        END IF;
        RETURN;
    END IF;

    IF pickup_count<>0 OR proof.finalized_at IS NOT NULL OR proof.settled_at IS NOT NULL OR proof.reservation_state<>'reserved'
       OR proof.work_state<>'callback_reserved' OR proof.work_revision<>proof.offer_revision+1 THEN RETURN; END IF;

    -- Match the existing routing pickup's three state transitions and outbox.
    -- A write lost mid-transaction cannot publish a partial pickup.
    BEGIN
        UPDATE v2_voice.callback_joined_attempts AS j SET bridge_seq=proof.bridge_sequence,bridge_at=native_bridge_at
        WHERE j.tenant_id=p_tenant AND j.attempt_id=p_attempt AND j.bridge_seq IS NULL AND j.finalized_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback pickup joined write unavailable' USING ERRCODE='P1002'; END IF;
        UPDATE v2_routing.interactions AS i SET state='callback_active',revision=pickup_revision
        WHERE i.tenant_id=p_tenant AND i.id=proof.interaction_id AND i.work_kind='callback' AND i.state='callback_reserved'
          AND i.assigned_agent_id=proof.agent_id AND i.revision=proof.offer_revision+1;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback pickup assignment write unavailable' USING ERRCODE='P1002'; END IF;
        UPDATE v2_voice.callback_reservations AS r SET state='connected'
        WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.state='reserved'
          AND r.interaction_id=proof.interaction_id AND r.agent_id=proof.agent_id AND r.offer_revision=proof.offer_revision;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback pickup reservation write unavailable' USING ERRCODE='P1002'; END IF;
        INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,proof.interaction_id,pickup_revision,'interaction.callback_bridged',proof.agent_id,native_bridge_at);
        IF NOT FOUND THEN
            RAISE EXCEPTION 'callback pickup outbox unavailable' USING ERRCODE='P1002';
        END IF;
        sampled_now := clock_timestamp();
        IF sampled_now<authorized_from OR sampled_now>=authorized_until THEN
            RAISE EXCEPTION 'callback pickup outbox or authority unavailable' USING ERRCODE='P1002';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1002' THEN
        RETURN;
    END;
    RETURN QUERY SELECT proof.bridge_sequence,native_bridge_at,pickup_revision,'stored'::text;
END;
$pickup_projection$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_pickup_executor;
ALTER FUNCTION v2_voice.pilot_project_callback_pickup(uuid,uuid) OWNER TO v2_callback_pickup_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_pickup_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_project_callback_pickup(uuid,uuid) FROM PUBLIC,v2_routing,v2_callback_receipt_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_project_callback_pickup(uuid,uuid) TO v2_callback_pickup_runtime_qa;
