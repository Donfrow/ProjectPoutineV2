-- Disposable paired-terminal callback projection. Apply after the V2 schemas
-- and authenticated receipt/pickup pilots as the scratch bootstrap administrator.
DO $settle_roles$
DECLARE
    role_name text;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback terminal pilot requires a disposable callback database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_settle_executor','v2_callback_settle_runtime_qa'] LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN role_name='v2_callback_settle_executor' THEN 'NOLOGIN' ELSE 'LOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
                OR rolcanlogin<>(role_name='v2_callback_settle_runtime_qa')))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
                ON (r.oid=m.roleid OR r.oid=m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback terminal pilot role privileges';
        END IF;
    END LOOP;
END;
$settle_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_settle_pilot_registry (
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
ALTER TABLE v2_voice.callback_settle_pilot_registry OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_settle_pilot_registry ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_settle_pilot_registry FROM PUBLIC,v2_routing,v2_callback_settle_runtime_qa;

DROP POLICY IF EXISTS settle_pilot_registry_read ON v2_voice.callback_settle_pilot_registry;
CREATE POLICY settle_pilot_registry_read ON v2_voice.callback_settle_pilot_registry
    FOR SELECT TO v2_callback_settle_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS settle_pilot_registry_lock ON v2_voice.callback_settle_pilot_registry;
CREATE POLICY settle_pilot_registry_lock ON v2_voice.callback_settle_pilot_registry
    FOR UPDATE TO v2_callback_settle_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_settle_runtime_qa,v2_callback_settle_executor;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_settle_executor;
-- The executor alone needs a column permission to take the revocation lock.
GRANT SELECT (role_oid,tenant_id,attempt_id,enabled,not_before,not_after), UPDATE (enabled)
    ON v2_voice.callback_settle_pilot_registry TO v2_callback_settle_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body,stored_at)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_settle_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline,
              settled_at,settlement_kind,station_leg,evidence_at), UPDATE (settled_at,settlement_kind,station_leg,evidence_at)
    ON v2_voice.callback_station_claims TO v2_callback_settle_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
              station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at),
    UPDATE (station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_settle_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,interaction_id,agent_id,offer_revision,state)
    ON v2_voice.callback_reservations TO v2_callback_settle_executor;
GRANT SELECT (tenant_id,id,queue_id,work_kind,state,revision,assigned_agent_id), UPDATE (state,revision)
    ON v2_routing.interactions TO v2_callback_settle_executor;
GRANT SELECT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at),
    INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
    ON v2_routing.outbox TO v2_callback_settle_executor;

DO $settle_read_policies$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_receipt_pilot_inbox'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS settle_pilot_read ON %s', relation);
        EXECUTE format('CREATE POLICY settle_pilot_read ON %s FOR SELECT TO v2_callback_settle_executor
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)', relation);
    END LOOP;
END;
$settle_read_policies$;

DROP POLICY IF EXISTS settle_pilot_claim_update ON v2_voice.callback_station_claims;
CREATE POLICY settle_pilot_claim_update ON v2_voice.callback_station_claims FOR UPDATE TO v2_callback_settle_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND settled_at IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
        AND settled_at IS NOT NULL AND settlement_kind='station-terminal');
DROP POLICY IF EXISTS settle_pilot_join_update ON v2_voice.callback_joined_attempts;
CREATE POLICY settle_pilot_join_update ON v2_voice.callback_joined_attempts FOR UPDATE TO v2_callback_settle_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND bridge_seq IS NOT NULL AND finalized_at IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
        AND bridge_seq IS NOT NULL AND finalized_at IS NOT NULL AND final_outcome='bridged');
DROP POLICY IF EXISTS settle_pilot_work_update ON v2_routing.interactions;
CREATE POLICY settle_pilot_work_update ON v2_routing.interactions AS RESTRICTIVE FOR UPDATE TO v2_callback_settle_executor
    USING (work_kind='callback' AND state='callback_active') WITH CHECK (work_kind='callback' AND state='callback_wrap_up');
DROP POLICY IF EXISTS settle_pilot_outbox_insert ON v2_routing.outbox;
CREATE POLICY settle_pilot_outbox_insert ON v2_routing.outbox AS RESTRICTIVE FOR INSERT TO v2_callback_settle_executor
    WITH CHECK (event_kind='interaction.callback_wrap_up');

-- Both pilot executors must supply the tenant context and their own authority.
-- This verifier only reads the exact authenticated native bridge and terminals.
CREATE OR REPLACE FUNCTION v2_voice.pilot_read_callback_terminal_receipts(
    p_tenant uuid, p_attempt uuid, p_sampled_now timestamptz
)
RETURNS TABLE (native_station_seq bigint, native_station_at timestamptz,
    native_recipient_seq bigint, native_recipient_at timestamptz)
LANGUAGE plpgsql STABLE SECURITY INVOKER
SET search_path TO pg_catalog, pg_temp
AS $terminal_receipts$
DECLARE
    proof record;
    receipt record;
    payload jsonb;
    expected_scope json;
    expected_payload json;
    canonical_times text[];
    raw_at timestamptz;
    bridge_seen boolean := false;
BEGIN
    IF p_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
       OR p_sampled_now IS NULL THEN RETURN; END IF;
    SELECT c.binding,c.runtime_id,c.adapter_boot,c.switch_core,c.observation_id,c.token_digest,c.deadline,
           j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.claimed_at,j.bridge_claimed_at,j.bridge_seq,j.bridge_at,
           j.station_terminal_seq,j.station_terminal_at,j.recipient_terminal_seq,j.recipient_terminal_at
    INTO proof
    FROM v2_voice.callback_joined_attempts AS j
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    WHERE j.tenant_id=p_tenant AND j.attempt_id=p_attempt;
    IF NOT FOUND OR proof.bridge_seq IS NULL OR proof.bridge_claimed_at IS NULL
       OR proof.bridge_at<proof.bridge_claimed_at OR proof.bridge_seq<=proof.park_seq OR proof.bridge_at<proof.park_at
       OR proof.bridge_at>=proof.deadline OR proof.bridge_at>p_sampled_now THEN RETURN; END IF;

    SELECT array_agg(to_char(t.at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
                coalesce('.' || nullif(rtrim(to_char(t.at AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z' ORDER BY t.ordinality)
    INTO canonical_times
    FROM unnest(ARRAY[proof.deadline,proof.park_at]) WITH ORDINALITY AS t(at,ordinality);
    expected_scope := json_build_object('tenant',p_tenant,'binding',proof.binding,'observation',proof.observation_id,
        'runtime',proof.runtime_id,'adapterBoot',proof.adapter_boot,'switchCore',proof.switch_core,'attempt',p_attempt,
        'station',proof.station_leg,'recipient',proof.recipient_leg,'tokenDigest',encode(proof.token_digest,'hex'),
        'deadline',canonical_times[1],'parkAt',canonical_times[2],'parkSequence',proof.park_seq);

    FOR receipt IN SELECT b.switch_core,b.sequence,b.kind,b.digest,b.canonical_body,b.stored_at
        FROM v2_voice.callback_receipt_pilot_inbox AS b WHERE b.tenant_id=p_tenant AND b.attempt_id=p_attempt LOOP
        IF receipt.switch_core<>proof.switch_core OR receipt.stored_at>p_sampled_now
           OR octet_length(receipt.canonical_body) NOT BETWEEN 1 AND 2048
           OR sha256(receipt.canonical_body) IS DISTINCT FROM receipt.digest THEN RETURN; END IF;
        BEGIN
            payload := convert_from(receipt.canonical_body,'UTF8')::jsonb;
            raw_at := (payload->>'at')::timestamptz;
        EXCEPTION WHEN data_exception THEN
            RETURN;
        END;
        IF raw_at IS NULL OR NOT isfinite(raw_at) OR raw_at<='1970-01-01T00:00:00Z'::timestamptz
           OR raw_at>receipt.stored_at THEN RETURN; END IF;
        canonical_times[3] := to_char(raw_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
            coalesce('.' || nullif(rtrim(to_char(raw_at AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z';

        IF receipt.kind='bridge' THEN
            IF bridge_seen OR receipt.sequence<>proof.bridge_seq OR raw_at<>proof.bridge_at THEN RETURN; END IF;
            bridge_seen := true;
            expected_payload := json_build_object('scope',expected_scope,'kind','bridge','leg',proof.station_leg,
                'peer',proof.recipient_leg,'sequence',receipt.sequence,'at',canonical_times[3]);
        ELSE
            -- The inbox preserves an authenticated but possibly cached terminal
            -- clock. A contradictory original value cannot settle this attempt.
            IF receipt.sequence<=proof.bridge_seq OR raw_at<proof.claimed_at OR raw_at<proof.park_at
               OR raw_at<proof.bridge_at THEN RETURN; END IF;
            IF receipt.kind='station_terminal' AND native_station_seq IS NULL THEN
                native_station_seq := receipt.sequence;
                native_station_at := raw_at;
                expected_payload := json_build_object('scope',expected_scope,'kind','station_terminal','leg',proof.station_leg,
                    'sequence',receipt.sequence,'at',canonical_times[3]);
            ELSIF receipt.kind='recipient_terminal' AND native_recipient_seq IS NULL THEN
                native_recipient_seq := receipt.sequence;
                native_recipient_at := raw_at;
                expected_payload := json_build_object('scope',expected_scope,'kind','recipient_terminal','leg',proof.recipient_leg,
                    'sequence',receipt.sequence,'at',canonical_times[3]);
            ELSE
                RETURN;
            END IF;
        END IF;
        IF convert_to(regexp_replace(expected_payload::text,'[[:space:]]','','g'),'UTF8')<>receipt.canonical_body THEN RETURN; END IF;
    END LOOP;
    IF NOT bridge_seen OR native_station_seq IS NULL OR native_recipient_seq IS NULL OR native_station_seq=native_recipient_seq
       OR (proof.station_terminal_seq IS NOT NULL AND (proof.station_terminal_seq<>native_station_seq OR proof.station_terminal_at<>native_station_at))
       OR (proof.recipient_terminal_seq IS NOT NULL AND (proof.recipient_terminal_seq<>native_recipient_seq OR proof.recipient_terminal_at<>native_recipient_at)) THEN RETURN; END IF;

    RETURN NEXT;
END;
$terminal_receipts$;
REVOKE ALL ON FUNCTION v2_voice.pilot_read_callback_terminal_receipts(uuid,uuid,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_read_callback_terminal_receipts(uuid,uuid,timestamptz)
    TO v2_callback_settle_executor;


CREATE OR REPLACE FUNCTION v2_voice.pilot_project_callback_wrap_up(p_tenant uuid, p_attempt uuid)
RETURNS TABLE (station_seq bigint, recipient_seq bigint, occurred_at timestamptz, revision bigint, outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $terminal_projection$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    authorized_from timestamptz;
    authorized_until timestamptz;
    sampled_now timestamptz;
    proof record;
    native_station_seq bigint;
    native_station_at timestamptz;
    native_recipient_seq bigint;
    native_recipient_at timestamptz;
    pickup_revision bigint;
    wrap_revision bigint;
    pickup_count bigint;
    wrap_count bigint;
    manual_history boolean := false;
    wrap_time timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_settle_runtime_qa' OR coalesce(p_tenant,zero_uuid)=zero_uuid
       OR coalesce(p_attempt,zero_uuid)=zero_uuid THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_settle_pilot_registry AS auth
        WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.enabled
          AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO authorized_from,authorized_until
    FROM v2_voice.callback_settle_pilot_registry AS auth
    WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.enabled
    FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT c.settled_at,c.settlement_kind,c.station_leg AS settled_leg,c.evidence_at,
           j.station_leg,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.recipient_terminal_seq,j.final_outcome,j.finalized_at,
           r.interaction_id,r.agent_id,r.offer_revision,r.state AS reservation_state,i.state AS work_state,i.revision AS work_revision
    INTO proof
    FROM v2_voice.callback_joined_attempts AS j
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
      AND (i.assigned_agent_id=r.agent_id OR r.state='manual_deferred') AND i.work_kind='callback'
    WHERE j.tenant_id=p_tenant AND j.attempt_id=p_attempt AND c.binding=r.binding AND c.queue_id=r.queue_id;
    IF NOT FOUND THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<authorized_from OR sampled_now>=authorized_until THEN RETURN; END IF;

    SELECT b.native_station_seq,b.native_station_at,b.native_recipient_seq,b.native_recipient_at
    INTO native_station_seq,native_station_at,native_recipient_seq,native_recipient_at
    FROM v2_voice.pilot_read_callback_terminal_receipts(p_tenant,p_attempt,sampled_now) AS b;
    IF NOT FOUND THEN RETURN; END IF;

    pickup_revision := proof.offer_revision+2;
    wrap_revision := proof.offer_revision+3;
    wrap_time := greatest(native_station_at,native_recipient_at);
    IF to_regprocedure('v2_voice.callback_manual_deferral_history_closed(uuid,uuid,uuid,uuid,bigint)') IS NOT NULL THEN
        IF proof.reservation_state='manual_deferred' AND proof.work_revision>=wrap_revision+1 THEN
            manual_history := v2_voice.callback_manual_deferral_history_closed(p_tenant,p_attempt,proof.interaction_id,proof.agent_id,wrap_revision);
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
            WHERE o.tenant_id=p_tenant AND o.interaction_id=proof.interaction_id AND o.event_kind='interaction.callback_bridged' LIMIT 2
        ) AS pickups;
    END IF;
    IF pickup_count<>1 OR NOT EXISTS (SELECT FROM v2_routing.outbox AS o
        WHERE o.tenant_id=p_tenant AND o.interaction_id=proof.interaction_id AND o.event_kind='interaction.callback_bridged'
          AND o.revision=pickup_revision AND o.agent_id=proof.agent_id AND o.occurred_at=proof.bridge_at) THEN RETURN; END IF;
    IF manual_history THEN
        SELECT count(*) INTO wrap_count FROM v2_routing.outbox AS o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind)
            =(p_tenant,proof.interaction_id,wrap_revision,'interaction.callback_wrap_up');
    ELSIF to_regprocedure('v2_voice.callback_manual_deferral_unexplained_events(uuid,uuid,bigint,text)') IS NOT NULL THEN
        wrap_count := v2_voice.callback_manual_deferral_unexplained_events(
            p_tenant,proof.interaction_id,proof.offer_revision,'interaction.callback_wrap_up');
    ELSE
        SELECT count(*) INTO wrap_count FROM (
            SELECT 1 FROM v2_routing.outbox AS o
            WHERE o.tenant_id=p_tenant AND o.interaction_id=proof.interaction_id AND o.event_kind='interaction.callback_wrap_up' LIMIT 2
        ) AS wraps;
    END IF;

    sampled_now := clock_timestamp();
    IF sampled_now<authorized_from OR sampled_now>=authorized_until THEN RETURN; END IF;
    IF proof.finalized_at IS NOT NULL THEN
        IF wrap_count=1 AND proof.final_outcome='bridged' AND proof.station_terminal_seq=native_station_seq
           AND proof.recipient_terminal_seq=native_recipient_seq AND proof.settled_at IS NOT NULL
           AND proof.settlement_kind='station-terminal' AND proof.settled_leg=proof.station_leg AND proof.evidence_at=native_station_at
           AND ((proof.work_state='callback_wrap_up' AND proof.work_revision=wrap_revision AND proof.reservation_state='connected') OR
                (proof.work_state='callback_completed' AND proof.work_revision=wrap_revision+1 AND proof.reservation_state='completed') OR manual_history)
           AND EXISTS (SELECT FROM v2_routing.outbox AS o
             WHERE o.tenant_id=p_tenant AND o.interaction_id=proof.interaction_id AND o.event_kind='interaction.callback_wrap_up'
               AND o.revision=wrap_revision AND o.agent_id=proof.agent_id AND o.occurred_at=wrap_time) THEN
            sampled_now := clock_timestamp();
            IF sampled_now>=authorized_from AND sampled_now<authorized_until THEN
                RETURN QUERY SELECT native_station_seq,native_recipient_seq,wrap_time,wrap_revision,'replayed'::text;
            END IF;
        END IF;
        RETURN;
    END IF;
    IF wrap_count<>0 OR proof.settled_at IS NOT NULL OR proof.reservation_state<>'connected'
       OR proof.work_state<>'callback_active' OR proof.work_revision<>pickup_revision THEN RETURN; END IF;

    -- This is the existing paired bridged settlement. The connected reservation
    -- continues to occupy its Agent until the separately authorized disposition.
    BEGIN
        UPDATE v2_voice.callback_station_claims AS c
        SET settled_at=clock_timestamp(),settlement_kind='station-terminal',station_leg=proof.station_leg,evidence_at=native_station_at
        WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.settled_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback terminal claim write unavailable' USING ERRCODE='P1003'; END IF;
        UPDATE v2_voice.callback_joined_attempts AS j
        SET station_terminal_seq=native_station_seq,station_terminal_at=native_station_at,
            recipient_terminal_seq=native_recipient_seq,recipient_terminal_at=native_recipient_at,
            final_outcome='bridged',finalized_at=clock_timestamp()
        WHERE j.tenant_id=p_tenant AND j.attempt_id=p_attempt AND j.finalized_at IS NULL
          AND j.bridge_seq=proof.bridge_seq AND j.bridge_at=proof.bridge_at
          AND (j.station_terminal_seq IS NULL OR (j.station_terminal_seq=native_station_seq AND j.station_terminal_at=native_station_at))
          AND (j.recipient_terminal_seq IS NULL OR (j.recipient_terminal_seq=native_recipient_seq AND j.recipient_terminal_at=native_recipient_at));
        IF NOT FOUND THEN RAISE EXCEPTION 'callback terminal joined write unavailable' USING ERRCODE='P1003'; END IF;
        UPDATE v2_routing.interactions AS i SET state='callback_wrap_up',revision=wrap_revision
        WHERE i.tenant_id=p_tenant AND i.id=proof.interaction_id AND i.work_kind='callback' AND i.state='callback_active'
          AND i.assigned_agent_id=proof.agent_id AND i.revision=pickup_revision;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback terminal assignment write unavailable' USING ERRCODE='P1003'; END IF;
        INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,proof.interaction_id,wrap_revision,'interaction.callback_wrap_up',proof.agent_id,wrap_time);
        IF NOT FOUND THEN RAISE EXCEPTION 'callback terminal outbox unavailable' USING ERRCODE='P1003'; END IF;
        sampled_now := clock_timestamp();
        IF sampled_now<authorized_from OR sampled_now>=authorized_until THEN
            RAISE EXCEPTION 'callback terminal authority unavailable' USING ERRCODE='P1003';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1003' THEN
        RETURN;
    END;
    RETURN QUERY SELECT native_station_seq,native_recipient_seq,wrap_time,wrap_revision,'stored'::text;
END;
$terminal_projection$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_settle_executor;
ALTER FUNCTION v2_voice.pilot_project_callback_wrap_up(uuid,uuid) OWNER TO v2_callback_settle_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_settle_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_project_callback_wrap_up(uuid,uuid)
    FROM PUBLIC,v2_routing,v2_callback_receipt_runtime_qa,v2_callback_pickup_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_project_callback_wrap_up(uuid,uuid) TO v2_callback_settle_runtime_qa;
