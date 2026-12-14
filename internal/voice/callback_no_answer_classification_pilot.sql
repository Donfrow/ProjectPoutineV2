-- Disposable no-answer classification. Apply after typed receipt ingress and
-- durable End as the scratch bootstrap administrator.
DO $no_answer_roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback no-answer pilot requires a disposable callback database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_no_answer_executor','v2_callback_no_answer_runtime_qa'] LOOP
        login_role := role_name='v2_callback_no_answer_runtime_qa';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
                ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback no-answer pilot role privileges';
        END IF;
    END LOOP;
END;
$no_answer_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_no_answer_pilot_registry (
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
ALTER TABLE v2_voice.callback_no_answer_pilot_registry OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_no_answer_pilot_registry ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_no_answer_pilot_registry FROM PUBLIC,v2_routing,v2_callback_no_answer_runtime_qa;

CREATE TABLE IF NOT EXISTS v2_voice.callback_no_answer_pilot_classifications (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    source_task uuid NOT NULL,
    call_id uuid NOT NULL,
    callback_request_id uuid NOT NULL,
    enqueued_at timestamptz NOT NULL,
    reserved_revision bigint NOT NULL CHECK (reserved_revision>1),
    switch_core uuid NOT NULL,
    scope_digest bytea NOT NULL CHECK (octet_length(scope_digest)=32),
    station_seq bigint NOT NULL CHECK (station_seq>0),
    station_raw_at timestamptz NOT NULL,
    station_digest bytea NOT NULL CHECK (octet_length(station_digest)=32),
    recipient_seq bigint NOT NULL CHECK (recipient_seq>0),
    recipient_raw_at timestamptz NOT NULL,
    recipient_digest bytea NOT NULL CHECK (octet_length(recipient_digest)=32),
    timer_utc_micros bigint NOT NULL CHECK (timer_utc_micros>0),
    classified_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    FOREIGN KEY (switch_core,station_seq) REFERENCES v2_voice.callback_receipt_pilot_inbox(switch_core,sequence),
    FOREIGN KEY (switch_core,recipient_seq) REFERENCES v2_voice.callback_receipt_pilot_inbox(switch_core,sequence),
    CHECK (station_seq<>recipient_seq),
    CHECK (isfinite(enqueued_at) AND isfinite(classified_at) AND isfinite(station_raw_at) AND isfinite(recipient_raw_at))
);
ALTER TABLE v2_voice.callback_no_answer_pilot_classifications OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_no_answer_pilot_classifications ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_no_answer_pilot_classifications FROM PUBLIC,v2_routing,v2_callback_no_answer_runtime_qa;

DROP POLICY IF EXISTS no_answer_pilot_registry_read ON v2_voice.callback_no_answer_pilot_registry;
CREATE POLICY no_answer_pilot_registry_read ON v2_voice.callback_no_answer_pilot_registry
    FOR SELECT TO v2_callback_no_answer_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS no_answer_pilot_registry_lock ON v2_voice.callback_no_answer_pilot_registry;
CREATE POLICY no_answer_pilot_registry_lock ON v2_voice.callback_no_answer_pilot_registry
    FOR UPDATE TO v2_callback_no_answer_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);
DROP POLICY IF EXISTS no_answer_pilot_result_read ON v2_voice.callback_no_answer_pilot_classifications;
CREATE POLICY no_answer_pilot_result_read ON v2_voice.callback_no_answer_pilot_classifications
    FOR SELECT TO v2_callback_no_answer_executor USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS no_answer_pilot_result_insert ON v2_voice.callback_no_answer_pilot_classifications;
CREATE POLICY no_answer_pilot_result_insert ON v2_voice.callback_no_answer_pilot_classifications
    FOR INSERT TO v2_callback_no_answer_executor WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS no_answer_pilot_claim_lock ON v2_voice.callback_station_claims;
CREATE POLICY no_answer_pilot_claim_lock ON v2_voice.callback_station_claims FOR UPDATE TO v2_callback_no_answer_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_no_answer_executor,v2_callback_no_answer_runtime_qa;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_no_answer_executor;
GRANT SELECT (role_oid,tenant_id,attempt_id,enabled,not_before,not_after), UPDATE (enabled)
    ON v2_voice.callback_no_answer_pilot_registry TO v2_callback_no_answer_executor;
GRANT SELECT, INSERT ON v2_voice.callback_no_answer_pilot_classifications TO v2_callback_no_answer_executor;
-- These column grants enable the SHARE lock. RLS prevents updates.
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline,
              issued_at,stop_reason,settled_at,settlement_kind,station_leg,evidence_at), UPDATE (stop_reason)
    ON v2_voice.callback_station_claims TO v2_callback_no_answer_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
              station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_no_answer_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,interaction_id,agent_id,offer_revision,deadline,state)
    ON v2_voice.callback_reservations TO v2_callback_no_answer_executor;
GRANT SELECT (tenant_id,id,queue_id,binding,callback_task,source_task,call_id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_no_answer_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body,stored_at)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_no_answer_executor;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_end_pilot_intents TO v2_callback_no_answer_executor;
GRANT SELECT (tenant_id,id,queue_id,external_id,work_kind,state,revision,enqueued_at,assigned_agent_id,
              callback_source_id,voice_source_id,voice_deadline) ON v2_routing.interactions TO v2_callback_no_answer_executor;
GRANT SELECT (tenant_id,interaction_id,event_kind) ON v2_routing.outbox TO v2_callback_no_answer_executor;

DO $no_answer_read_policies$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_receipt_pilot_inbox'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.callback_requests'::regclass,
        'v2_voice.callback_end_pilot_intents'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS no_answer_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY no_answer_pilot_read ON %s FOR SELECT TO v2_callback_no_answer_executor
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
    END LOOP;
END;
$no_answer_read_policies$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_classify_callback_no_answer(p_tenant uuid,p_attempt uuid)
RETURNS TABLE (station_seq bigint,recipient_seq bigint,timer_utc_micros bigint,classified_at timestamptz,outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $no_answer_classification$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_from timestamptz;
    grant_until timestamptz;
    sampled_now timestamptz;
    recorded_at timestamptz;
    proof record;
    receipt record;
    prior record;
    payload jsonb;
    expected_scope json;
    expected_payload json;
    canonical_times text[];
    raw_at timestamptz;
    native_timer bigint;
    station_sequence bigint;
    station_at timestamptz;
    station_hash bytea;
    recipient_sequence bigint;
    recipient_at timestamptz;
    recipient_hash bytea;
    scope_hash bytea;
BEGIN
    IF SESSION_USER<>'v2_callback_no_answer_runtime_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR coalesce(p_tenant,zero_uuid)=zero_uuid OR coalesce(p_attempt,zero_uuid)=zero_uuid THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_no_answer_pilot_registry AS auth
        WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.enabled
          AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO grant_from,grant_until
    FROM v2_voice.callback_no_answer_pilot_registry AS auth
    WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.enabled
    FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT c.binding,c.queue_id,c.runtime_id,c.adapter_boot,c.switch_core,c.observation_id,c.token_digest,c.deadline,c.issued_at,
           j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.claimed_at,
           r.interaction_id,r.agent_id,i.revision,i.enqueued_at,q.source_task,q.call_id,q.id AS callback_request_id
    INTO proof
    FROM v2_voice.callback_station_claims AS c
    JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
    JOIN v2_voice.callback_requests AS q ON q.tenant_id=r.tenant_id AND q.callback_task=i.id AND q.queue_id=r.queue_id
      AND q.binding=r.binding AND q.source_task=i.callback_source_id
    JOIN v2_routing.interactions AS source ON source.tenant_id=q.tenant_id AND source.id=q.source_task AND source.queue_id=q.queue_id
    WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.binding=r.binding AND c.queue_id=r.queue_id
      AND r.deadline=c.deadline AND (c.stop_reason IS NULL OR c.stop_reason='expired')
      AND c.settled_at IS NULL AND c.settlement_kind IS NULL AND c.station_leg IS NULL AND c.evidence_at IS NULL
      AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.bridge_at IS NULL
      AND j.station_terminal_seq IS NULL AND j.station_terminal_at IS NULL
      AND j.recipient_terminal_seq IS NULL AND j.recipient_terminal_at IS NULL AND j.final_outcome IS NULL AND j.finalized_at IS NULL
      AND r.state='reserved' AND i.work_kind='callback' AND i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id
      AND i.revision-1=r.offer_revision AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
      AND i.external_id='callback:' || q.id::text AND i.enqueued_at=source.enqueued_at
      AND source.work_kind='standard' AND source.state='callback_converted' AND source.external_id='voice:' || q.call_id::text
      AND source.voice_source_id IS NULL AND source.voice_deadline IS NOT NULL
      AND NOT EXISTS (SELECT FROM v2_voice.callback_end_pilot_intents AS e WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt)
    FOR SHARE OF c;
    IF NOT FOUND THEN RETURN; END IF;

    IF to_regprocedure('v2_voice.callback_manual_deferral_unexplained_events(uuid,uuid,bigint,text)') IS NOT NULL THEN
        IF v2_voice.callback_manual_deferral_unexplained_events(p_tenant,proof.interaction_id,proof.revision,'interaction.callback_bridged')<>0
            OR v2_voice.callback_manual_deferral_unexplained_events(p_tenant,proof.interaction_id,proof.revision,'interaction.callback_wrap_up')<>0
            OR v2_voice.callback_manual_deferral_unexplained_events(p_tenant,proof.interaction_id,proof.revision,'interaction.callback_completed')<>0
            THEN RETURN; END IF;
    ELSIF EXISTS (SELECT FROM v2_routing.outbox AS o WHERE o.tenant_id=p_tenant AND o.interaction_id=proof.interaction_id
        AND o.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed')) THEN RETURN;
    END IF;

    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until OR sampled_now<proof.deadline
       OR NOT isfinite(proof.deadline) OR NOT isfinite(proof.issued_at) OR NOT isfinite(proof.park_at)
       OR NOT isfinite(proof.claimed_at) OR NOT isfinite(proof.enqueued_at)
       OR proof.park_at<='1970-01-01T00:00:00Z'::timestamptz OR proof.park_at<proof.issued_at
       OR proof.claimed_at<proof.park_at OR proof.claimed_at>=proof.deadline
       OR extract(year FROM proof.deadline AT TIME ZONE 'UTC')>9999 THEN RETURN; END IF;

    -- Rebuild the exact Go wire envelope from the original durable join.
    SELECT array_agg(to_char(t.at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
                coalesce('.' || nullif(rtrim(to_char(t.at AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z' ORDER BY t.ordinality)
    INTO canonical_times
    FROM unnest(ARRAY[proof.deadline,proof.park_at]) WITH ORDINALITY AS t(at,ordinality);
    expected_scope := json_build_object('tenant',p_tenant,'binding',proof.binding,'observation',proof.observation_id,
        'runtime',proof.runtime_id,'adapterBoot',proof.adapter_boot,'switchCore',proof.switch_core,'attempt',p_attempt,
        'station',proof.station_leg,'recipient',proof.recipient_leg,'tokenDigest',encode(proof.token_digest,'hex'),
        'deadline',canonical_times[1],'parkAt',canonical_times[2],'parkSequence',proof.park_seq);
    scope_hash := sha256(convert_to(regexp_replace(expected_scope::text,'[[:space:]]','','g'),'UTF8'));
    FOR receipt IN SELECT b.switch_core,b.sequence,b.kind,b.digest,b.canonical_body,b.stored_at
        FROM v2_voice.callback_receipt_pilot_inbox AS b WHERE b.tenant_id=p_tenant AND b.attempt_id=p_attempt LOOP
        IF receipt.switch_core<>proof.switch_core OR receipt.sequence<=proof.park_seq
           OR NOT isfinite(receipt.stored_at) OR receipt.stored_at>sampled_now OR receipt.stored_at<proof.claimed_at
           OR octet_length(receipt.canonical_body) NOT BETWEEN 1 AND 2048
           OR sha256(receipt.canonical_body) IS DISTINCT FROM receipt.digest THEN RETURN; END IF;
        BEGIN
            payload := convert_from(receipt.canonical_body,'UTF8')::jsonb;
            raw_at := (payload->>'at')::timestamptz;
            IF receipt.kind='recipient_no_answer' THEN
                IF jsonb_typeof(payload->'timerUtcMicros') IS DISTINCT FROM 'number' THEN RETURN; END IF;
                native_timer := (payload->>'timerUtcMicros')::bigint;
            END IF;
        EXCEPTION WHEN data_exception THEN
            RETURN;
        END;
        IF raw_at IS NULL OR NOT isfinite(raw_at) OR raw_at<='1970-01-01T00:00:00Z'::timestamptz
           OR raw_at>receipt.stored_at OR extract(year FROM raw_at AT TIME ZONE 'UTC')>9999 THEN RETURN; END IF;
        canonical_times[3] := to_char(raw_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
            coalesce('.' || nullif(rtrim(to_char(raw_at AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z';

        IF receipt.kind='station_terminal' AND station_sequence IS NULL THEN
            station_sequence := receipt.sequence;
            station_at := raw_at;
            station_hash := receipt.digest;
            expected_payload := json_build_object('scope',expected_scope,'kind','station_terminal','leg',proof.station_leg,
                'sequence',receipt.sequence,'at',canonical_times[3]);
        ELSIF receipt.kind='recipient_no_answer' AND recipient_sequence IS NULL THEN
            -- Keep the raw terminal clock even when it trails the fresh timer.
            IF native_timer IS NULL OR native_timer<=0 OR native_timer<extract(epoch FROM proof.claimed_at)*1000000
               OR native_timer>=extract(epoch FROM proof.deadline)*1000000
               OR native_timer>extract(epoch FROM receipt.stored_at)*1000000 THEN RETURN; END IF;
            recipient_sequence := receipt.sequence;
            recipient_at := raw_at;
            recipient_hash := receipt.digest;
            expected_payload := json_build_object('scope',expected_scope,'kind','recipient_no_answer','leg',proof.recipient_leg,
                'sequence',receipt.sequence,'at',canonical_times[3],'timerUtcMicros',native_timer);
        ELSE
            RETURN;
        END IF;
        IF convert_to(regexp_replace(expected_payload::text,'[[:space:]]','','g'),'UTF8')<>receipt.canonical_body THEN RETURN; END IF;
    END LOOP;
    IF station_sequence IS NULL OR recipient_sequence IS NULL OR station_sequence=recipient_sequence THEN RETURN; END IF;

    recorded_at := clock_timestamp();
    IF recorded_at<sampled_now OR recorded_at<grant_from OR recorded_at>=grant_until THEN RETURN; END IF;
    SELECT saved.* INTO prior FROM v2_voice.callback_no_answer_pilot_classifications AS saved
    WHERE saved.tenant_id=p_tenant AND saved.attempt_id=p_attempt;
    IF FOUND THEN
        IF (prior.interaction_id,prior.agent_id,prior.queue_id,prior.source_task,prior.call_id,prior.callback_request_id,
            prior.enqueued_at,prior.reserved_revision,prior.switch_core,prior.scope_digest,prior.station_seq,prior.station_raw_at,
            prior.station_digest,prior.recipient_seq,prior.recipient_raw_at,prior.recipient_digest,prior.timer_utc_micros)
           IS NOT DISTINCT FROM
           (proof.interaction_id,proof.agent_id,proof.queue_id,proof.source_task,proof.call_id,proof.callback_request_id,
            proof.enqueued_at,proof.revision,proof.switch_core,scope_hash,station_sequence,station_at,station_hash,
            recipient_sequence,recipient_at,recipient_hash,native_timer) THEN
            RETURN QUERY SELECT prior.station_seq,prior.recipient_seq,prior.timer_utc_micros,prior.classified_at,'replayed'::text;
        END IF;
        RETURN;
    END IF;

    -- This audit result carries no release authority. The original held
    -- reservation and both joined terminal slots remain under routing ownership.
    BEGIN
        INSERT INTO v2_voice.callback_no_answer_pilot_classifications (tenant_id,attempt_id,interaction_id,agent_id,queue_id,
            source_task,call_id,callback_request_id,enqueued_at,reserved_revision,switch_core,scope_digest,station_seq,station_raw_at,
            station_digest,recipient_seq,recipient_raw_at,recipient_digest,timer_utc_micros,classified_at)
        VALUES (p_tenant,p_attempt,proof.interaction_id,proof.agent_id,proof.queue_id,proof.source_task,proof.call_id,
            proof.callback_request_id,proof.enqueued_at,proof.revision,proof.switch_core,scope_hash,station_sequence,station_at,
            station_hash,recipient_sequence,recipient_at,recipient_hash,native_timer,recorded_at)
        ON CONFLICT DO NOTHING;
        IF NOT FOUND THEN RETURN; END IF;
        IF clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN
            RAISE EXCEPTION 'callback no-answer authorization expired during insert' USING ERRCODE='P1003';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1003' THEN
        RETURN;
    END;
    RETURN QUERY SELECT station_sequence,recipient_sequence,native_timer,recorded_at,'stored'::text;
END;
$no_answer_classification$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_no_answer_executor;
ALTER FUNCTION v2_voice.pilot_classify_callback_no_answer(uuid,uuid) OWNER TO v2_callback_no_answer_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_no_answer_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_classify_callback_no_answer(uuid,uuid)
    FROM PUBLIC,v2_routing,v2_callback_receipt_runtime_qa,v2_callback_timer_receipt_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_classify_callback_no_answer(uuid,uuid) TO v2_callback_no_answer_runtime_qa;
