\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='6s';
SET LOCAL synchronous_commit=on;
SET LOCAL search_path=pg_catalog,pg_temp;

SELECT set_config('app.retirement_system', :'expected_system', true) AS system,
       set_config('app.retirement_db_oid', :'expected_db_oid', true) AS db_oid,
       set_config('app.retirement_live', :'live', true) AS live,
       set_config('app.current_tenant', :'tenant', true) AS tenant,
       set_config('app.retirement_attempt', :'attempt', true) AS attempt,
       set_config('app.retirement_runtime', :'runtime', true) AS runtime,
       set_config('app.retirement_core', :'old_core', true) AS core,
       set_config('app.retirement_pod', :'old_pod', true) AS pod,
       set_config('app.retirement_digest', :'receipt_digest', true) AS digest,
       set_config('app.retirement_request', :'completion_request', true) AS request,
       set_config('app.retirement_scope_hash', :'scope_hash', true) AS scope_hash
\gset retirement_

DO $guard$
DECLARE
    live boolean := current_setting('app.retirement_live')::boolean;
    system_id text := current_setting('app.retirement_system');
    scope_id oid := 'v2_voice.callback_physical_completion_scope(uuid,uuid,uuid,bytea)'::regprocedure;
BEGIN
    IF current_database()<>'poutine_v2' OR session_user<>'v2_bootstrap' OR current_user<>session_user
       OR (SELECT system_identifier::text FROM pg_control_system())<>system_id
       OR (SELECT oid::text FROM pg_database WHERE datname=current_database())<>current_setting('app.retirement_db_oid')
       OR live<>(system_id='7714077369538420775')
       OR NOT EXISTS (SELECT FROM pg_proc WHERE oid=scope_id
           AND proowner='v2_callback_physical_completion_definer'::regrole AND NOT prosecdef
           AND encode(sha256(convert_to(prosrc,'UTF8')),'hex') IN (
               '453a84dd4b15e38cb5d1d080c14c99e834a5a7e2913e8d3035e80c5222eb8cef',current_setting('app.retirement_scope_hash')))
    THEN RAISE EXCEPTION 'Unexpected database or completion function'; END IF;
    IF live AND (inet_server_addr() IS NOT NULL OR (
        current_setting('app.current_tenant'),current_setting('app.retirement_attempt'),current_setting('app.retirement_runtime'),
        current_setting('app.retirement_core'),current_setting('app.retirement_pod'),current_setting('app.retirement_digest'),
        current_setting('app.retirement_request')) IS DISTINCT FROM (
        'f11a134e-a45b-4e7c-b30e-dd50bade68f1','2593a43f-6d51-496d-ba2f-7525ece6fb5f','8e01c5b2-db34-4228-98b7-275f8c3586d4',
        'fc00ca6b-eaa4-4dcf-b7d1-1f0854e84a5a','d07b7ff0-1014-4791-b1f6-243e69fa37ac',
        '185be9bfab2a631a299bdeaaac0eca39d83af6b474d135413dfc428d24b497bc','9a50dae1-f06f-43bb-b134-582e8b02347a'))
    THEN RAISE EXCEPTION 'Unexpected installed callback scope'; END IF;

    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended(current_setting('app.current_tenant'),963634));
END;
$guard$;

GRANT SELECT (settlement_kind,station_leg,evidence_at) ON v2_voice.callback_station_claims
    TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,runtime_id,retired_at,drained_at) ON v2_voice.callback_station_runtimes
    TO v2_callback_physical_completion_definer;
DROP POLICY IF EXISTS physical_completion_read ON v2_voice.callback_station_runtimes;
CREATE POLICY physical_completion_read ON v2_voice.callback_station_runtimes FOR SELECT TO v2_callback_physical_completion_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

__COMPLETION_SCOPE_SQL__

DO $retire$
DECLARE
    tenant uuid := current_setting('app.current_tenant')::uuid;
    attempt uuid := current_setting('app.retirement_attempt')::uuid;
    runtime uuid := current_setting('app.retirement_runtime')::uuid;
    old_core uuid := current_setting('app.retirement_core')::uuid;
    expected_digest bytea := decode(current_setting('app.retirement_digest'),'hex');
    expected_request uuid := current_setting('app.retirement_request')::uuid;
    live boolean := current_setting('app.retirement_live')::boolean;
    claims v2_voice.callback_station_claims%ROWTYPE;
    original v2_voice.callback_station_runtimes%ROWTYPE;
    completed record;
    stamp timestamptz := clock_timestamp();
    sealed constant text[] := ARRAY['v2_callback_browser_link_runtime','v2_callback_station_service_executor',
        'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility',
        'v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer'];
BEGIN
    IF NOT EXISTS (SELECT FROM pg_proc
        WHERE oid='v2_voice.callback_physical_completion_scope(uuid,uuid,uuid,bytea)'::regprocedure
        AND encode(sha256(convert_to(prosrc,'UTF8')),'hex')=current_setting('app.retirement_scope_hash'))
    THEN RAISE EXCEPTION 'The replacement completion scope differs from the reviewed source'; END IF;
    SELECT c.* INTO STRICT claims FROM v2_voice.callback_station_claims AS c
    WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core)=(tenant,attempt,runtime,old_core) FOR UPDATE;
    SELECT v.* INTO STRICT original FROM v2_voice.callback_station_runtimes AS v
    WHERE (v.tenant_id,v.runtime_id,v.switch_core)=(tenant,runtime,old_core) FOR UPDATE;
    PERFORM FROM v2_voice.callback_reservations AS r
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
    WHERE (r.tenant_id,r.attempt_id,r.state,i.state)=(tenant,attempt,'completed','callback_completed')
    FOR UPDATE OF r,i;
    IF NOT FOUND THEN RAISE EXCEPTION 'The exact callback is not completed'; END IF;
    IF stamp<=claims.deadline OR claims.stop_reason IS NOT NULL
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims AS c WHERE c.settled_at IS NULL
           AND (c.tenant_id,c.attempt_id)<>(tenant,attempt))
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes AS v WHERE v.drained_at IS NULL
           AND (v.tenant_id,v.runtime_id)<>(tenant,runtime))
       OR (SELECT count(*) FROM pg_authid WHERE rolname=ANY(sealed) AND rolpassword IS NULL
           AND NOT (rolcanlogin OR rolbypassrls OR rolsuper OR rolreplication OR rolcreatedb OR rolcreaterole OR rolinherit))<>7
       OR EXISTS (SELECT FROM pg_auth_members AS m JOIN pg_roles AS p ON p.oid IN (m.roleid,m.member) WHERE p.rolname=ANY(sealed))
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename=ANY(sealed))
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
       OR EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>=stamp)
    THEN RAISE EXCEPTION 'Callback scope is still active or worker roles are unsealed'; END IF;

    IF live AND (NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority AS e
          JOIN v2_voice.callback_local_station_native_arms AS a USING (tenant_id,station_generation)
          JOIN v2_voice.callback_local_station_operator_plans AS p USING (tenant_id,station_generation)
          WHERE (a.tenant_id,a.attempt_id,a.runtime_id,a.deadline,e.switch_core,e.adapter_boot,e.voice_pod)=
              (tenant,attempt,runtime,claims.deadline,old_core,claims.adapter_boot,current_setting('app.retirement_pod')::uuid)
          AND p.plan_digest=decode('413bfab4d480c0e8e2dd7a1818ea42c5e51fbbac9f2628a98023b3f76d0b08ee','hex')
          AND e.not_after<=claims.deadline AND NOT e.enabled)
       OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants WHERE enabled AND not_after>=stamp)
       OR EXISTS (SELECT FROM v2_voice.callback_recipient_eligibility_preparations WHERE enabled AND not_after>=stamp)
       OR EXISTS (SELECT FROM v2_voice.callback_custody_preparations WHERE enabled AND not_after>=stamp)
       OR EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_registry WHERE enabled AND capture_until>=stamp))
    THEN RAISE EXCEPTION 'The exact original native authority did not expire'; END IF;

    SELECT h.completed_at,t.station_leg,t.station_raw_at INTO STRICT completed
    FROM v2_voice.callback_reservations AS r
    JOIN v2_voice.callback_physical_terminal_pilot_receipts AS t USING (tenant_id,attempt_id)
    JOIN LATERAL v2_voice.callback_physical_completion_scope(r.tenant_id,r.agent_id,r.attempt_id,r.session_hash) AS s ON true
    JOIN LATERAL v2_voice.callback_physical_completion_receipt(r.tenant_id,r.agent_id,r.attempt_id,
        s.linked_interaction,s.original_queue,s.wrap_revision,s.pickup_event,s.wrap_event,s.receipt_digest) AS h ON true
    WHERE (r.tenant_id,r.attempt_id,t.runtime_id,t.switch_core,t.digest,h.request_id)=
        (tenant,attempt,runtime,old_core,expected_digest,expected_request)
      AND r.state='completed' AND s.work_state='callback_completed' AND s.work_revision=h.revision
      AND (s.linked_interaction,s.original_queue,s.receipt_digest)=(r.interaction_id,r.queue_id,t.digest)
      AND t.station_leg<>t.recipient_leg AND least(t.station_raw_at,t.recipient_raw_at)>=claims.issued_at
      AND greatest(t.station_raw_at,t.recipient_raw_at)<=claims.deadline
      AND t.recorded_at<=h.completed_at AND h.completed_at<=stamp
      AND (NOT live OR EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_intents AS e
          JOIN v2_voice.callback_physical_end_pilot_claims AS x USING (tenant_id,attempt_id,request_id)
          WHERE (e.tenant_id,e.attempt_id,e.runtime_id,e.switch_core,e.station_leg,e.recipient_leg,e.deadline,e.request_id)=
              (tenant,attempt,runtime,old_core,t.station_leg,t.recipient_leg,claims.deadline,'dd90f7a1-267a-41e5-aee8-e3629467727f'::uuid)
          AND x.claimed_at BETWEEN e.requested_at AND least(t.station_raw_at,t.recipient_raw_at)));

    IF claims.settled_at IS NOT NULL THEN
        IF (claims.settlement_kind,claims.station_leg,claims.evidence_at,original.retired_at,original.drained_at)
            IS DISTINCT FROM ('station-terminal',completed.station_leg,completed.station_raw_at,claims.settled_at,claims.settled_at)
        THEN RAISE EXCEPTION 'Unexpected prior callback retirement'; END IF;
        PERFORM set_config('app.retirement_result','replayed',true);
    ELSE
        IF original.retired_at IS NOT NULL OR original.drained_at IS NOT NULL THEN
            RAISE EXCEPTION 'The runtime was only partially retired'; END IF;
        UPDATE v2_voice.callback_station_claims AS c
        SET settled_at=stamp,settlement_kind='station-terminal',station_leg=completed.station_leg,evidence_at=completed.station_raw_at
        WHERE (c.tenant_id,c.attempt_id,c.runtime_id)=(tenant,attempt,runtime) AND c.settled_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'The claim changed before settlement'; END IF;
        UPDATE v2_voice.callback_station_runtimes AS v SET retired_at=stamp,drained_at=stamp
        WHERE (v.tenant_id,v.runtime_id)=(tenant,runtime) AND v.retired_at IS NULL AND v.drained_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'The runtime changed before retirement'; END IF;
        PERFORM set_config('app.retirement_result','retired',true);
    END IF;

    IF NOT EXISTS (SELECT FROM v2_voice.callback_reservations AS r
        JOIN LATERAL v2_voice.callback_physical_completion_scope(r.tenant_id,r.agent_id,r.attempt_id,r.session_hash) AS s ON true
        WHERE (r.tenant_id,r.attempt_id,s.work_state,s.receipt_digest)=(tenant,attempt,'callback_completed',expected_digest))
    THEN RAISE EXCEPTION 'The completed callback lost its exact replay scope'; END IF;
END;
$retire$;

SELECT current_setting('app.retirement_result') AS result \gset retirement_
COMMIT;
\echo :retirement_result
