-- Disposable signed-in Ringing cancellation. Apply after callback receipt intake.
DO $ringing_cancel_roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback Ringing cancellation requires a disposable callback database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_ringing_cancel_executor','v2_callback_ringing_cancel_runtime_qa'] LOOP
        login_role := role_name='v2_callback_ringing_cancel_runtime_qa';
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname=role_name AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit
            OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role)) OR EXISTS (SELECT FROM pg_auth_members m
            JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected Ringing cancellation role privileges';
        END IF;
    END LOOP;
END;
$ringing_cancel_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_ringing_cancel_pilot_registry (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    request_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_ringing_cancel_pilot_receipts (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    request_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    source_task uuid NOT NULL,
    enqueued_at timestamptz NOT NULL,
    switch_core uuid NOT NULL,
    station_seq bigint NOT NULL CHECK (station_seq>0),
    station_at timestamptz NOT NULL,
    station_hash bytea NOT NULL CHECK (octet_length(station_hash)=32),
    recipient_seq bigint NOT NULL CHECK (recipient_seq>0),
    recipient_at timestamptz NOT NULL,
    recipient_hash bytea NOT NULL CHECK (octet_length(recipient_hash)=32),
    fresh_cancel_us bigint NOT NULL CHECK (fresh_cancel_us>0),
    revision bigint NOT NULL CHECK (revision>0),
    settled_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    FOREIGN KEY (switch_core,station_seq) REFERENCES v2_voice.callback_receipt_pilot_inbox(switch_core,sequence),
    FOREIGN KEY (switch_core,recipient_seq) REFERENCES v2_voice.callback_receipt_pilot_inbox(switch_core,sequence),
    CHECK (station_seq<>recipient_seq)
);
ALTER TABLE v2_voice.callback_ringing_cancel_pilot_registry OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_ringing_cancel_pilot_receipts OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_ringing_cancel_pilot_registry ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_ringing_cancel_pilot_receipts ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_ringing_cancel_pilot_registry,v2_voice.callback_ringing_cancel_pilot_receipts
    FROM PUBLIC,v2_routing,v2_callback_ringing_cancel_runtime_qa;

DROP POLICY IF EXISTS ringing_cancel_registry_read ON v2_voice.callback_ringing_cancel_pilot_registry;
CREATE POLICY ringing_cancel_registry_read ON v2_voice.callback_ringing_cancel_pilot_registry
    FOR SELECT TO v2_callback_ringing_cancel_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS ringing_cancel_registry_lock ON v2_voice.callback_ringing_cancel_pilot_registry;
CREATE POLICY ringing_cancel_registry_lock ON v2_voice.callback_ringing_cancel_pilot_registry
    FOR UPDATE TO v2_callback_ringing_cancel_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);
DROP POLICY IF EXISTS ringing_cancel_receipt_insert ON v2_voice.callback_ringing_cancel_pilot_receipts;
CREATE POLICY ringing_cancel_receipt_insert ON v2_voice.callback_ringing_cancel_pilot_receipts
    FOR INSERT TO v2_callback_ringing_cancel_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

DO $ringing_cancel_read$
DECLARE table_name regclass;
BEGIN
    FOREACH table_name IN ARRAY ARRAY['v2_voice.callback_ringing_cancel_pilot_receipts'::regclass,
        'v2_voice.callback_receipt_pilot_inbox'::regclass,'v2_voice.callback_station_claims'::regclass,
        'v2_voice.callback_joined_attempts'::regclass,'v2_voice.callback_reservations'::regclass,
        'v2_voice.callback_requests'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS ringing_cancel_read ON %s',table_name);
        EXECUTE format('CREATE POLICY ringing_cancel_read ON %s FOR SELECT TO v2_callback_ringing_cancel_executor
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',table_name);
    END LOOP;
END;
$ringing_cancel_read$;

DROP POLICY IF EXISTS ringing_cancel_claim_update ON v2_voice.callback_station_claims;
CREATE POLICY ringing_cancel_claim_update ON v2_voice.callback_station_claims FOR UPDATE TO v2_callback_ringing_cancel_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND stop_reason='cancelled')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND stop_reason='cancelled'
        AND settled_at IS NOT NULL AND settlement_kind='station-terminal');
DROP POLICY IF EXISTS ringing_cancel_join_update ON v2_voice.callback_joined_attempts;
CREATE POLICY ringing_cancel_join_update ON v2_voice.callback_joined_attempts FOR UPDATE TO v2_callback_ringing_cancel_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND final_outcome IS NULL AND bridge_claimed_at IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND final_outcome='no-bridge');
DROP POLICY IF EXISTS ringing_cancel_reservation_update ON v2_voice.callback_reservations;
CREATE POLICY ringing_cancel_reservation_update ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_ringing_cancel_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='cancelled');
DROP POLICY IF EXISTS ringing_cancel_work_update ON v2_routing.interactions;
CREATE POLICY ringing_cancel_work_update ON v2_routing.interactions AS RESTRICTIVE FOR UPDATE TO v2_callback_ringing_cancel_executor
    USING (work_kind='callback' AND state='callback_reserved') WITH CHECK (work_kind='callback' AND state='callback_waiting');
DROP POLICY IF EXISTS ringing_cancel_agent_update ON v2_routing.agent_state;
CREATE POLICY ringing_cancel_agent_update ON v2_routing.agent_state AS RESTRICTIVE FOR UPDATE TO v2_callback_ringing_cancel_executor
    USING (true) WITH CHECK (NOT available);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_ringing_cancel_executor,v2_callback_ringing_cancel_runtime_qa;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_ringing_cancel_executor;
GRANT SELECT (role_oid,tenant_id,attempt_id,request_id,enabled,not_before,not_after),UPDATE (enabled)
    ON v2_voice.callback_ringing_cancel_pilot_registry TO v2_callback_ringing_cancel_executor;
GRANT SELECT,INSERT ON v2_voice.callback_ringing_cancel_pilot_receipts TO v2_callback_ringing_cancel_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body,stored_at)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_ringing_cancel_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline,
    issued_at,stop_reason,settled_at,settlement_kind,station_leg,evidence_at),UPDATE (settled_at,settlement_kind,station_leg,evidence_at)
    ON v2_voice.callback_station_claims TO v2_callback_ringing_cancel_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
    station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at),
    UPDATE (station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_ringing_cancel_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,interaction_id,agent_id,offer_revision,deadline,state),UPDATE (state)
    ON v2_voice.callback_reservations TO v2_callback_ringing_cancel_executor;
GRANT SELECT (tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_ringing_cancel_executor;
GRANT SELECT (tenant_id,id,queue_id,work_kind,external_id,state,assigned_agent_id,revision,enqueued_at,callback_source_id),
    UPDATE (state,assigned_agent_id,revision) ON v2_routing.interactions TO v2_callback_ringing_cancel_executor;
GRANT SELECT (tenant_id,agent_id),UPDATE (available) ON v2_routing.agent_state TO v2_callback_ringing_cancel_executor;
GRANT SELECT (tenant_id,interaction_id,event_kind) ON v2_routing.outbox TO v2_callback_ringing_cancel_executor;

CREATE OR REPLACE FUNCTION v2_voice.pilot_settle_cancelled_callback(
    p_tenant uuid,p_attempt uuid,p_request uuid,p_fresh_us bigint,p_recipient_seq bigint,p_raw_recipient_at timestamptz
) RETURNS TABLE (revision bigint,settled_at timestamptz,outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $ringing_cancel$
DECLARE
    grant_window record;
    proof record;
    saved v2_voice.callback_ringing_cancel_pilot_receipts%ROWTYPE;
    item record;
    native_at timestamptz;
    now_at timestamptz;
    canonical_scope json;
    canonical_body json;
    payload jsonb;
    timestamps text[];
    a_seq bigint;
    a_at timestamptz;
    a_hash bytea;
    b_hash bytea;
BEGIN
    IF SESSION_USER<>'v2_callback_ringing_cancel_runtime_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS NULL OR p_attempt IS NULL OR p_request IS NULL OR coalesce(p_fresh_us,0)<=0
       OR coalesce(p_recipient_seq,0)<=0 OR p_raw_recipient_at IS NULL OR NOT isfinite(p_raw_recipient_at) THEN RETURN; END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_ringing_cancel_pilot_registry a WHERE a.role_oid=SESSION_USER::regrole::oid
        AND a.tenant_id=p_tenant AND a.attempt_id=p_attempt AND a.request_id=p_request AND a.enabled
        AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT a.not_before,a.not_after INTO grant_window FROM v2_voice.callback_ringing_cancel_pilot_registry a
    WHERE a.role_oid=SESSION_USER::regrole::oid AND a.tenant_id=p_tenant AND a.attempt_id=p_attempt
        AND a.request_id=p_request AND a.enabled FOR SHARE OF a;
    IF NOT FOUND THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);

    SELECT c.binding,c.switch_core,c.runtime_id,c.adapter_boot,c.observation_id,c.token_digest,c.deadline,c.issued_at,
        c.settled_at AS claim_settled,c.settlement_kind,c.station_leg AS settled_leg,c.evidence_at,
        j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.claimed_at,j.station_terminal_seq,j.station_terminal_at,
        j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at,
        r.interaction_id,r.agent_id,r.offer_revision,r.state AS reservation_state,
        i.assigned_agent_id,i.revision AS work_revision,i.state AS work_state,i.enqueued_at,i.callback_source_id
    INTO proof FROM v2_voice.callback_station_claims c JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_requests q ON q.tenant_id=r.tenant_id AND q.callback_task=r.interaction_id AND q.binding=r.binding AND q.queue_id=r.queue_id
    JOIN v2_routing.interactions i ON i.tenant_id=q.tenant_id AND i.id=q.callback_task AND i.queue_id=q.queue_id AND i.callback_source_id=q.source_task
    JOIN v2_routing.interactions source ON source.tenant_id=q.tenant_id AND source.id=q.source_task AND source.queue_id=q.queue_id
    WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.stop_reason='cancelled' AND c.binding=r.binding AND c.queue_id=r.queue_id
        AND r.deadline=c.deadline AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.bridge_at IS NULL
        AND i.work_kind='callback' AND i.external_id='callback:'||q.id::text AND i.enqueued_at=source.enqueued_at
        AND source.state='callback_converted' AND source.external_id='voice:'||q.call_id::text
        AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL FOR UPDATE OF c;
    IF NOT FOUND THEN RETURN; END IF;
    now_at := clock_timestamp();
    IF now_at<grant_window.not_before OR now_at>=grant_window.not_after
       OR p_fresh_us<extract(epoch FROM greatest(grant_window.not_before,proof.claimed_at))*1000000
       OR p_fresh_us>=extract(epoch FROM proof.deadline)*1000000 OR p_fresh_us>extract(epoch FROM now_at)*1000000
       OR p_recipient_seq<=proof.park_seq OR p_raw_recipient_at<proof.claimed_at OR p_raw_recipient_at>now_at THEN RETURN; END IF;

    -- Reconstruct the canonical scope from immutable claim authority. The two
    -- terminal clocks are independently authenticated and remain verbatim.
    SELECT array_agg(to_char(t.at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
        coalesce('.'||nullif(rtrim(to_char(t.at AT TIME ZONE 'UTC','US'),'0'),''),'')||'Z' ORDER BY t.ordinality)
    INTO timestamps FROM unnest(ARRAY[proof.deadline,proof.park_at]) WITH ORDINALITY AS t(at,ordinality);
    canonical_scope := json_build_object('tenant',p_tenant,'binding',proof.binding,'observation',proof.observation_id,'runtime',proof.runtime_id,
        'adapterBoot',proof.adapter_boot,'switchCore',proof.switch_core,'attempt',p_attempt,'station',proof.station_leg,
        'recipient',proof.recipient_leg,'tokenDigest',encode(proof.token_digest,'hex'),'deadline',timestamps[1],'parkAt',timestamps[2],'parkSequence',proof.park_seq);
    FOR item IN SELECT b.kind,b.sequence,b.stored_at,b.digest,b.canonical_body,b.switch_core
        FROM v2_voice.callback_receipt_pilot_inbox b WHERE b.tenant_id=p_tenant AND b.attempt_id=p_attempt LOOP
        IF item.switch_core<>proof.switch_core OR item.sequence<=proof.park_seq OR item.stored_at>now_at
           OR sha256(item.canonical_body) IS DISTINCT FROM item.digest THEN RETURN; END IF;
        BEGIN
            payload := convert_from(item.canonical_body,'UTF8')::jsonb;
            native_at := (payload->>'at')::timestamptz;
        EXCEPTION WHEN data_exception THEN RETURN;
        END;
        IF native_at IS NULL OR NOT isfinite(native_at) OR native_at<proof.claimed_at OR native_at>item.stored_at THEN RETURN; END IF;
        timestamps[3] := to_char(native_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
            coalesce('.'||nullif(rtrim(to_char(native_at AT TIME ZONE 'UTC','US'),'0'),''),'')||'Z';
        IF item.kind='station_terminal' AND a_seq IS NULL AND native_at>=proof.issued_at THEN
            a_seq := item.sequence; a_at := native_at; a_hash := item.digest;
            canonical_body := json_build_object('scope',canonical_scope,'kind','station_terminal','leg',proof.station_leg,
                'sequence',item.sequence,'at',timestamps[3]);
        ELSIF item.kind='recipient_terminal' AND b_hash IS NULL AND item.sequence=p_recipient_seq AND native_at=p_raw_recipient_at
           AND p_fresh_us<=extract(epoch FROM item.stored_at)*1000000 THEN
            b_hash := item.digest;
            canonical_body := json_build_object('scope',canonical_scope,'kind','recipient_terminal','leg',proof.recipient_leg,
                'sequence',item.sequence,'at',timestamps[3]);
        ELSE RETURN;
        END IF;
        IF convert_to(regexp_replace(canonical_body::text,'[[:space:]]','','g'),'UTF8')<>item.canonical_body THEN RETURN; END IF;
    END LOOP;
    IF a_seq IS NULL OR b_hash IS NULL OR a_seq=p_recipient_seq OR clock_timestamp()>=grant_window.not_after THEN RETURN; END IF;

    SELECT x.* INTO saved FROM v2_voice.callback_ringing_cancel_pilot_receipts x WHERE x.tenant_id=p_tenant AND x.attempt_id=p_attempt;
    IF FOUND THEN
        IF (saved.request_id,saved.interaction_id,saved.source_task,saved.enqueued_at,saved.switch_core,saved.station_seq,saved.station_at,
            saved.station_hash,saved.recipient_seq,saved.recipient_at,saved.recipient_hash,saved.fresh_cancel_us,saved.revision)
            IS DISTINCT FROM (p_request,proof.interaction_id,proof.callback_source_id,proof.enqueued_at,proof.switch_core,a_seq,a_at,a_hash,
                p_recipient_seq,p_raw_recipient_at,b_hash,p_fresh_us,proof.offer_revision+2)
           OR (proof.station_terminal_seq,proof.station_terminal_at,proof.recipient_terminal_seq,proof.recipient_terminal_at,proof.final_outcome,
                proof.finalized_at,proof.claim_settled,proof.settlement_kind,proof.settled_leg,proof.evidence_at,proof.reservation_state)
              IS DISTINCT FROM (a_seq,a_at,p_recipient_seq,p_raw_recipient_at,'no-bridge',saved.settled_at,saved.settled_at,'station-terminal',
                  proof.station_leg,a_at,'cancelled') THEN RETURN; END IF;
        RETURN QUERY SELECT saved.revision,saved.settled_at,'replayed'::text;
        RETURN;
    END IF;
    IF proof.reservation_state<>'reserved' OR proof.work_state<>'callback_reserved' OR proof.assigned_agent_id IS DISTINCT FROM proof.agent_id
       OR proof.work_revision<>proof.offer_revision+1 OR proof.claim_settled IS NOT NULL OR proof.final_outcome IS NOT NULL
       OR proof.station_terminal_seq IS NOT NULL OR proof.recipient_terminal_seq IS NOT NULL
       OR EXISTS (SELECT FROM v2_routing.outbox o WHERE o.tenant_id=p_tenant AND o.interaction_id=proof.interaction_id
           AND o.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed',
               'interaction.callback_deferred','interaction.callback_exhausted')) THEN RETURN; END IF;

    now_at := clock_timestamp();
    IF now_at>=grant_window.not_after THEN RETURN; END IF;
    BEGIN
        UPDATE v2_voice.callback_station_claims c SET settled_at=now_at,settlement_kind='station-terminal',station_leg=proof.station_leg,evidence_at=a_at
        WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.stop_reason='cancelled' AND c.settled_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'cancel claim no longer current' USING ERRCODE='P1005'; END IF;
        UPDATE v2_voice.callback_joined_attempts j SET station_terminal_seq=a_seq,station_terminal_at=a_at,recipient_terminal_seq=p_recipient_seq,
            recipient_terminal_at=p_raw_recipient_at,final_outcome='no-bridge',finalized_at=now_at
        WHERE j.tenant_id=p_tenant AND j.attempt_id=p_attempt AND j.final_outcome IS NULL AND j.bridge_claimed_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'cancel join no longer current' USING ERRCODE='P1005'; END IF;
        UPDATE v2_voice.callback_reservations r SET state='cancelled'
        WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.state='reserved';
        IF NOT FOUND THEN RAISE EXCEPTION 'cancel reservation no longer current' USING ERRCODE='P1005'; END IF;
        UPDATE v2_routing.interactions i SET state='callback_waiting',assigned_agent_id=NULL,revision=i.revision+1
        WHERE i.tenant_id=p_tenant AND i.id=proof.interaction_id AND i.state='callback_reserved' AND i.revision=proof.work_revision
            AND i.assigned_agent_id=proof.agent_id;
        IF NOT FOUND THEN RAISE EXCEPTION 'cancel assignment no longer current' USING ERRCODE='P1005'; END IF;
        UPDATE v2_routing.agent_state a SET available=false WHERE a.tenant_id=p_tenant AND a.agent_id=proof.agent_id;
        IF NOT FOUND THEN RAISE EXCEPTION 'cancel agent no longer current' USING ERRCODE='P1005'; END IF;
        INSERT INTO v2_voice.callback_ringing_cancel_pilot_receipts (tenant_id,attempt_id,request_id,interaction_id,source_task,enqueued_at,
            switch_core,station_seq,station_at,station_hash,recipient_seq,recipient_at,recipient_hash,fresh_cancel_us,revision,settled_at)
        VALUES (p_tenant,p_attempt,p_request,proof.interaction_id,proof.callback_source_id,proof.enqueued_at,proof.switch_core,a_seq,a_at,a_hash,
            p_recipient_seq,p_raw_recipient_at,b_hash,p_fresh_us,proof.offer_revision+2,now_at);
        IF clock_timestamp()>=grant_window.not_after THEN RAISE EXCEPTION 'cancel grant expired' USING ERRCODE='P1005'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1005' THEN RETURN;
    END;
    RETURN QUERY SELECT proof.offer_revision+2,now_at,'stored'::text;
END;
$ringing_cancel$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_ringing_cancel_executor;
ALTER FUNCTION v2_voice.pilot_settle_cancelled_callback(uuid,uuid,uuid,bigint,bigint,timestamptz) OWNER TO v2_callback_ringing_cancel_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_ringing_cancel_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_settle_cancelled_callback(uuid,uuid,uuid,bigint,bigint,timestamptz) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_settle_cancelled_callback(uuid,uuid,uuid,bigint,bigint,timestamptz) TO v2_callback_ringing_cancel_runtime_qa;
