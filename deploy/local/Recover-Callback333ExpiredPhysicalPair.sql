\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='6s';
SET LOCAL synchronous_commit=on;
SET LOCAL search_path=pg_catalog,pg_temp;
SELECT set_config('app.recovery_system',:'expected_system',true) AS system,
       set_config('app.recovery_oid',:'expected_db_oid',true) AS oid,
       set_config('app.recovery_live',:'live',true) AS live,
       set_config('app.recovery_native_ack',replace(:'native_ack','|',' '),true) AS native_ack
\gset recovery_
DO $guard$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>SESSION_USER OR inet_server_addr() IS NOT NULL
       OR current_setting('app.recovery_live')::boolean IS DISTINCT FROM ((SELECT system_identifier FROM pg_control_system())=7714077369538420775)
       OR (current_setting('app.recovery_live')::boolean AND (SELECT oid FROM pg_database WHERE datname=current_database())<>16384)
       OR (SELECT system_identifier::text FROM pg_control_system())<>current_setting('app.recovery_system')
       OR (SELECT oid::text FROM pg_database WHERE datname=current_database())<>current_setting('app.recovery_oid')
    THEN RAISE EXCEPTION 'Unexpected exact recovery database target'; END IF;
    IF current_setting('app.recovery_native_ack')<>'STATION_MANUAL_GENERATION_RETIRED 17ab01da-f83e-43c3-a7ef-12771359dc48 58de509d-1f5d-4838-ba43-fe9712ebaef8'
    THEN RAISE EXCEPTION 'Absent exact native retirement'; END IF;
END;
$guard$;
SELECT pg_advisory_xact_lock(7468827104) AS route_lock,
       pg_advisory_xact_lock(963634) AS bootstrap_lock,
       pg_advisory_xact_lock(hashtextextended('1248ef6c-2b59-4a36-b496-772549d4ac45',963634)) AS tenant_lock
\gset recovery_

CREATE TABLE IF NOT EXISTS v2_voice.callback_333_expired_pair_release (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    plan_digest bytea NOT NULL CHECK (octet_length(plan_digest)=32),
    terminal_digest bytea NOT NULL CHECK (octet_length(terminal_digest)=32),
    end_request_id uuid NOT NULL,
    station_leg uuid NOT NULL,
    station_raw_at timestamptz NOT NULL,
    released_at timestamptz NOT NULL CHECK (released_at>=station_raw_at),
    PRIMARY KEY (tenant_id,attempt_id)
);
ALTER TABLE v2_voice.callback_333_expired_pair_release ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_expired_pair_release FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_333_expired_pair_release FROM PUBLIC;
CREATE OR REPLACE FUNCTION v2_voice.keep_callback_333_expired_pair_release() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $history$
BEGIN
    RAISE EXCEPTION 'The expired-pair audit row is immutable';
END;
$history$;
REVOKE ALL ON FUNCTION v2_voice.keep_callback_333_expired_pair_release() FROM PUBLIC;
CREATE OR REPLACE TRIGGER keep_callback_333_expired_pair_release BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_333_expired_pair_release FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.keep_callback_333_expired_pair_release();

DO $recover$
DECLARE
    tenant constant uuid:='1248ef6c-2b59-4a36-b496-772549d4ac45';
    attempt constant uuid:='17ab01da-f83e-43c3-a7ef-12771359dc48';
    runtime constant uuid:='58de509d-1f5d-4838-ba43-fe9712ebaef8';
    interaction constant uuid:='0c4db951-7f25-4feb-a6c6-e3aa3ed3b4f9';
    scope_binding constant uuid:='29a3e4f4-f570-469b-a58c-9297babc6184';
    queue constant uuid:='2657b2fa-2ca7-47d3-89a5-8284f88a9b9b';
    agent constant uuid:='28310f5f-74f3-4702-b56d-1e33f9421f4d';
    source_task constant uuid:='51ea478d-0b86-47ce-b56b-e9e03b98475e';
    rank_at constant timestamptz:='2026-12-17T02:58:52.395982Z';
    station constant uuid:='df679561-1351-4bb7-be65-4101092d56ab';
    recipient constant uuid:='4202b0c4-9b81-40a2-bb97-8c8fc47341f3';
    raw_at constant timestamptz:='2026-12-17T03:01:12.861189Z';
    terminal constant bytea:=decode('ff4beba5351e5c3aa498ee89c114965c27c0352c6bceaf9d62b060b6c069b8e3','hex');
    end_request constant uuid:='5450db2e-5846-42fc-8cff-f2a9b82d5d1b';
    plan constant bytea:=sha256(convert_to((__PLAN__)::text,'UTF8'));
    sealed constant text[]:=ARRAY['v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness',
        'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer'];
    changed bigint;
    prior v2_voice.callback_333_expired_pair_release%ROWTYPE;
    stamp timestamptz;
BEGIN
    IF (SELECT count(*) FROM pg_authid WHERE rolname=ANY(sealed) AND NOT rolcanlogin AND rolpassword IS NULL
           AND NOT (rolsuper OR rolinherit OR rolreplication OR rolbypassrls OR rolcreatedb OR rolcreaterole))<>7
       OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles p ON p.oid IN (m.roleid,m.member) WHERE p.rolname=ANY(sealed))
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename=ANY(sealed))
       OR EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp())
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_voice.callback_reservations r WHERE r.state IN ('reserved','connected') AND (r.tenant_id,r.attempt_id)<>(tenant,attempt))
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE c.settled_at IS NULL AND (c.tenant_id,c.attempt_id)<>(tenant,attempt))
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes v WHERE v.drained_at IS NULL AND (v.tenant_id,v.runtime_id)<>(tenant,runtime))
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority a WHERE a.enabled AND a.tenant_id<>tenant)
       OR EXISTS (SELECT FROM v2_voice.bindings b WHERE (b.enabled OR NOT b.drained) AND b.generation<>scope_binding)
       OR EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps w WHERE (w.tenant_id,w.attempt_id)=(tenant,attempt))
       OR EXISTS (SELECT FROM v2_voice.callback_physical_completions w WHERE (w.tenant_id,w.attempt_id)=(tenant,attempt))
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes w WHERE (w.tenant_id,w.attempt_id)=(tenant,attempt))
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due w WHERE (w.tenant_id,w.interaction_id)=(tenant,interaction))
       OR NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts t
           JOIN v2_voice.callback_physical_end_pilot_intents e ON (e.tenant_id,e.attempt_id,e.runtime_id,e.station_leg,e.recipient_leg,e.switch_core,e.pickup_revision)
                 =(t.tenant_id,t.attempt_id,t.runtime_id,t.station_leg,t.recipient_leg,t.switch_core,t.pickup_revision)
           JOIN v2_voice.callback_physical_end_pilot_claims x ON (x.tenant_id,x.attempt_id,x.request_id)=(e.tenant_id,e.attempt_id,e.request_id)
           WHERE (t.tenant_id,t.attempt_id,t.runtime_id,t.station_leg,t.recipient_leg,t.digest,t.station_raw_at,e.request_id,e.interaction_id,e.agent_id)
                =(tenant,attempt,runtime,station,recipient,terminal,raw_at,end_request,interaction,agent)
             AND t.digest=sha256(t.canonical_body) AND x.claimed_at BETWEEN e.requested_at AND least(t.station_raw_at,t.recipient_raw_at)
             AND greatest(t.station_raw_at,t.recipient_raw_at)<=e.deadline AND t.capture_until<clock_timestamp())
    THEN RAISE EXCEPTION 'The original expired pair or idle boundary changed'; END IF;

    SELECT a.* INTO prior FROM v2_voice.callback_333_expired_pair_release a WHERE (a.tenant_id,a.attempt_id)=(tenant,attempt);
    IF FOUND THEN
        IF (prior.runtime_id,prior.interaction_id,prior.plan_digest,prior.terminal_digest,prior.end_request_id,prior.station_leg,prior.station_raw_at)
             IS DISTINCT FROM (runtime,interaction,plan,terminal,end_request,station,raw_at)
            OR NOT EXISTS (SELECT FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i
                ON (i.tenant_id,i.id,i.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
                JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id)=(r.tenant_id,r.attempt_id,runtime)
                JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id)=(c.tenant_id,c.runtime_id)
                JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(r.tenant_id,r.binding,r.queue_id)
                JOIN v2_routing.agent_state g ON (g.tenant_id,g.agent_id)=(r.tenant_id,r.agent_id)
                WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.binding,r.queue_id,r.agent_id)=(tenant,attempt,interaction,scope_binding,queue,agent)
                  AND (r.state,i.state,i.revision,i.callback_source_id,i.enqueued_at)=('withdrawn','callback_waiting',5,source_task,rank_at)
                  AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL AND NOT g.available AND NOT b.enabled AND b.drained
                  AND (c.settled_at,c.settlement_kind,c.station_leg,c.evidence_at,v.retired_at,v.drained_at,b.disabled_at)
                      =(prior.released_at,'station-terminal',station,raw_at,prior.released_at,prior.released_at,prior.released_at))
            OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority a WHERE a.tenant_id=tenant AND a.enabled)
        THEN RAISE EXCEPTION 'The prior exact release no longer matches its audit'; END IF;
        PERFORM set_config('app.recovery_result','replayed',true);
        RETURN;
    END IF;

    SELECT count(*) INTO changed FROM (__EXACT_PROOF__) proof
        WHERE (proof.attempt_id,proof.station_leg,proof.recipient_leg)=(attempt,station,recipient);
    IF changed<>1 THEN RAISE EXCEPTION 'Expected one original stranded pair'; END IF;
    stamp:=clock_timestamp();
    UPDATE v2_voice.bindings b SET enabled=false,drained=true,disabled_at=stamp
        WHERE (b.generation,b.tenant_id,b.queue_id)=(scope_binding,tenant,queue) AND b.enabled AND NOT b.drained;
    IF NOT FOUND THEN RAISE EXCEPTION 'Original synthetic binding changed'; END IF;
    UPDATE v2_routing.agent_state g SET available=false WHERE (g.tenant_id,g.agent_id)=(tenant,agent);
    IF NOT FOUND THEN RAISE EXCEPTION 'Original Agent capacity changed'; END IF;
    UPDATE v2_voice.callback_reservations r SET state='withdrawn'
        WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.binding,r.queue_id,r.agent_id,r.state)=(tenant,attempt,interaction,scope_binding,queue,agent,'connected');
    IF NOT FOUND THEN RAISE EXCEPTION 'Original reservation changed'; END IF;
    UPDATE v2_routing.interactions i SET state='callback_waiting',assigned_agent_id=NULL,offer_expires_at=NULL,revision=i.revision+1
        WHERE (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.state,i.revision,i.callback_source_id,i.enqueued_at)
            =(tenant,interaction,queue,agent,'callback_active',4,source_task,rank_at);
    IF NOT FOUND THEN RAISE EXCEPTION 'Original queue rank or revision changed'; END IF;
    UPDATE v2_voice.callback_station_claims c SET settled_at=stamp,settlement_kind='station-terminal',station_leg=station,evidence_at=raw_at
        WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.binding,c.queue_id)=(tenant,attempt,runtime,scope_binding,queue) AND c.settled_at IS NULL
           AND c.stop_reason IS NULL AND raw_at BETWEEN c.issued_at AND c.deadline AND c.deadline<stamp;
    IF NOT FOUND THEN RAISE EXCEPTION 'Original canonical claim changed'; END IF;
    UPDATE v2_voice.callback_station_runtimes v SET retired_at=stamp,drained_at=stamp
        WHERE (v.tenant_id,v.runtime_id,v.binding,v.queue_id)=(tenant,runtime,scope_binding,queue) AND v.retired_at IS NULL AND v.drained_at IS NULL;
    IF NOT FOUND THEN RAISE EXCEPTION 'Original runtime changed'; END IF;
    UPDATE v2_voice.callback_enrollment_qa_authority a SET enabled=false
        WHERE (a.tenant_id,a.binding,a.queue_id)=(tenant,scope_binding,queue) AND a.enabled AND a.not_after<stamp;
    IF NOT FOUND THEN RAISE EXCEPTION 'Original enrollment authority changed'; END IF;
    INSERT INTO v2_voice.callback_333_expired_pair_release VALUES(tenant,attempt,runtime,interaction,plan,terminal,end_request,station,raw_at,stamp);
    PERFORM set_config('app.recovery_result','released',true);
END;
$recover$;
SELECT current_setting('app.recovery_result') AS result \gset
COMMIT;
\echo :result
