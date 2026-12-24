\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='10s';
SET LOCAL synchronous_commit=on;
SET LOCAL client_min_messages=warning;
SET LOCAL search_path=pg_catalog,pg_temp;

SELECT set_config('app.stage_system', :'expected_system', true) AS system,
       set_config('app.stage_oid', :'expected_db_oid', true) AS database_oid,
       set_config('app.stage_live', :'live', true) AS live,
       set_config('app.stage_voice_roles', 'v2_callback_deferral_scan_runtime,v2_callback_deferral_mutate_runtime,v2_callback_deferral_cancel_runtime,v2_callback_deferral_scan_definer,v2_callback_deferral_mutate_definer,v2_callback_deferral_source_definer,v2_callback_no_answer_station_report,v2_callback_no_answer_recipient_report,v2_callback_no_answer_receipt_definer,v2_callback_no_answer_apply', true) AS voice_roles
\gset stage_

DO $scope$
BEGIN
    IF current_database()<>'poutine_v2' OR session_user<>'v2_bootstrap' OR current_user<>session_user
       OR (SELECT system_identifier::text FROM pg_control_system())<>current_setting('app.stage_system')
       OR (SELECT oid::text FROM pg_database WHERE datname=current_database())<>current_setting('app.stage_oid')
       OR current_setting('app.stage_live')::boolean<>(current_setting('app.stage_system')='7714077369538420775')
       OR (current_setting('app.stage_live')::boolean AND inet_server_addr() IS NOT NULL)
    THEN RAISE EXCEPTION 'Could not verify the exact 3.33 staging database'; END IF;
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended('f11a134e-a45b-4e7c-b30e-dd50bade68f1',963634));
END;
$scope$;

LOCK TABLE v2_routing.interactions,v2_voice.callback_reservations IN ACCESS EXCLUSIVE MODE;
LOCK TABLE v2_routing.outbox IN SHARE ROW EXCLUSIVE MODE;
LOCK TABLE v2_voice.callback_station_runtimes,v2_voice.callback_station_claims,v2_voice.calls IN SHARE MODE;

DO $prerequisite$
DECLARE
    marker oid := to_regclass('v2_voice.callback_local_deferral_install');
    actors text[] := string_to_array(current_setting('app.stage_voice_roles'),',');
BEGIN
    IF EXISTS (SELECT FROM pg_authid WHERE rolname=ANY(array_append(actors,'v2_callback_station_service_executor'))
           AND (rolpassword IS NOT NULL OR rolcanlogin OR rolbypassrls OR rolsuper OR rolreplication OR rolcreatedb OR rolcreaterole OR rolinherit))
       OR NOT EXISTS (SELECT FROM pg_authid WHERE rolname='v2_callback_station_service_executor')
       OR EXISTS (SELECT FROM pg_auth_members AS m JOIN pg_roles AS p ON p.oid IN (m.roleid,m.member)
           WHERE p.rolname=ANY(array_append(actors,'v2_callback_station_service_executor')))
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename=ANY(array_append(actors,'v2_callback_station_service_executor')))
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
       OR EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>=clock_timestamp())
    THEN RAISE EXCEPTION '3.33 staging requires a sealed and idle V2 runtime'; END IF;

    IF marker IS NOT NULL THEN
        IF obj_description(marker,'pg_class') IS DISTINCT FROM '3.33 reviewed catalog __REVIEWED_CATALOG_MANIFEST__'
        THEN RAISE EXCEPTION 'The pre-existing 3.33 marker differs from the reviewed catalog'; END IF;
        RETURN;
    END IF;
    IF EXISTS (SELECT FROM pg_roles WHERE rolname=ANY(actors))
       OR EXISTS (SELECT FROM pg_class AS c JOIN pg_namespace AS n ON n.oid=c.relnamespace
           WHERE n.nspname='v2_voice' AND c.relname ~ '^callback_local_(deferral|manual_deferral|preflight_fault|no_answer)')
       OR EXISTS (SELECT FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid=p.pronamespace
           WHERE n.nspname='v2_voice' AND p.proname ~ '^installed_.*(deferral|call_later|preflight_fault|no_answer)')
    THEN RAISE EXCEPTION 'An incomplete 3.33 catalog already exists'; END IF;

    IF (SELECT count(*) FROM pg_constraint AS c JOIN (VALUES
        ('v2_voice.callback_reservations'::regclass,'callback_reservations_state_check','20f57c73ae60be9ea03f6a0ac83dee2404929660cd02bedbf1d0c9fe479af3c1'),
        ('v2_routing.interactions'::regclass,'callback_work_link','bf9addb18ac575f1303f407dfd3a1d739c524c714bc874337bb477c7338b134c'),
        ('v2_routing.interactions'::regclass,'interactions_check','f75157222c06da140a8e3c042f840928d6cef75e681f1b40d6bb620147c6feaf'),
        ('v2_routing.interactions'::regclass,'interactions_state_check','2ee6d8c5449a4b85145d4b73cb2ff9a761bff7b61d5ee9ba4f713270507ce02f')
        ) AS baseline(rel,name,digest) ON (baseline.rel,baseline.name)=(c.conrelid,c.conname)
        WHERE c.convalidated AND encode(sha256(convert_to(pg_get_constraintdef(c.oid),'UTF8')),'hex')=baseline.digest)<>4
    THEN RAISE EXCEPTION 'The four pre-existing constraints differ from the reviewed V2 baseline'; END IF;
END;
$prerequisite$;

SELECT to_regclass('v2_voice.callback_local_deferral_install') IS NOT NULL AS replayed \gset stage_
\if :stage_replayed
\else
__REVIEWED_CATALOG_MODULES__
COMMENT ON TABLE v2_voice.callback_local_deferral_install IS '3.33 reviewed catalog __REVIEWED_CATALOG_MANIFEST__';
\endif

SELECT sha256(convert_to(prosrc,'UTF8'))=decode('4440a8e3dd5a6084460ade248c5e30cd5839a8143d7edf8de0ec016857825818','hex')
    AS migrate FROM pg_proc WHERE oid='v2_voice.guard_callback_custody_join()'::regprocedure \gset custody_
\if :custody_migrate
__CUSTODY_TERMINAL_MIGRATION__
\endif
DO $custody$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_proc WHERE oid='v2_voice.guard_callback_custody_join()'::regprocedure
        AND proowner='v2_callback_custody_definer'::regrole AND prosecdef
        AND sha256(convert_to(prosrc,'UTF8'))=decode('2f375ee3085d48077add5ebc3a8e105ece25bc1224f901117b35c41798074a7d','hex'))
    THEN RAISE EXCEPTION 'Unknown custody terminal guard'; END IF;
END;
$custody$;

DO $verify$
DECLARE
    entry record;
    table_name text;
    empty boolean;
    actors text[] := string_to_array(current_setting('app.stage_voice_roles'),',');
BEGIN
    IF (SELECT count(*) FROM v2_voice.callback_local_deferral_install)<>1
       OR NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_install WHERE version=1)
       OR (SELECT count(*) FROM pg_authid WHERE rolname=ANY(actors) AND rolpassword IS NULL
           AND NOT (rolcanlogin OR rolbypassrls OR rolsuper OR rolreplication OR rolcreatedb OR rolcreaterole OR rolinherit))<>10
       OR EXISTS (SELECT FROM pg_auth_members AS m JOIN pg_roles AS p ON p.oid IN (m.roleid,m.member) WHERE p.rolname=ANY(actors))
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename=ANY(actors))
    THEN RAISE EXCEPTION 'The staged version or sealed role boundary changed'; END IF;

    IF current_setting('app.stage_live')::boolean THEN
        PERFORM set_config('app.current_tenant','f11a134e-a45b-4e7c-b30e-dd50bade68f1',true);
        IF NOT EXISTS (SELECT FROM v2_voice.callback_reservations AS r
            JOIN LATERAL v2_voice.callback_physical_completion_scope(r.tenant_id,r.agent_id,r.attempt_id,r.session_hash) AS s ON true
            JOIN LATERAL v2_voice.callback_physical_completion_receipt(r.tenant_id,r.agent_id,r.attempt_id,
                s.linked_interaction,s.original_queue,s.wrap_revision,s.pickup_event,s.wrap_event,s.receipt_digest) AS h ON true
            WHERE r.attempt_id='2593a43f-6d51-496d-ba2f-7525ece6fb5f' AND r.state='completed' AND s.work_state='callback_completed'
                AND s.receipt_digest=decode('185be9bfab2a631a299bdeaaac0eca39d83af6b474d135413dfc428d24b497bc','hex')
                AND h.request_id='9a50dae1-f06f-43bb-b134-582e8b02347a' AND h.revision=6)
        THEN RAISE EXCEPTION 'The original 3.32 completion replay changed'; END IF;
    END IF;

    FOREACH table_name IN ARRAY ARRAY['deferral_policy','deferral_episodes','deferral_due','deferral_transitions',
        'manual_deferral_receipts','preflight_faults','no_answer_receipt_registry','no_answer_receipts',
        'no_answer_apply_registry','no_answer_outcomes'] LOOP
        IF NOT EXISTS (SELECT FROM pg_class WHERE oid=to_regclass('v2_voice.callback_local_'||table_name)
          AND relrowsecurity AND relforcerowsecurity)
        THEN RAISE EXCEPTION 'Incomplete row isolation on %',table_name; END IF;
        EXECUTE format('SELECT NOT EXISTS (SELECT FROM v2_voice.%I)','callback_local_'||table_name) INTO empty;
        IF NOT empty THEN RAISE EXCEPTION 'The staged catalog has live data in %',table_name; END IF;
    END LOOP;

    FOR entry IN SELECT * FROM (VALUES
        ('v2_voice.installed_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint)', 'v2_callback_deferral_scan_runtime'),
        ('v2_voice.installed_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)', 'v2_callback_deferral_mutate_runtime,v2_callback_deferral_cancel_runtime'),
        ('v2_voice.installed_callback_deferral_role_ready()', 'v2_callback_deferral_scan_runtime,v2_callback_deferral_mutate_runtime'),
        ('v2_voice.installed_read_callback_call_later_options(uuid,uuid,uuid,uuid,uuid,bigint,bytea)', 'v2_routing'),
        ('v2_voice.installed_apply_callback_call_later(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid)', 'v2_routing'),
        ('v2_voice.installed_record_apply_callback_preflight_fault(bytea,uuid,uuid,uuid,uuid,uuid,timestamptz,bytea,bigint,bytea)', 'v2_callback_station_service_executor'),
        ('v2_voice.installed_record_callback_no_answer(bytea,uuid,uuid,uuid,text,bytea)', 'v2_callback_no_answer_station_report,v2_callback_no_answer_recipient_report'),
        ('v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea)', 'v2_callback_no_answer_apply')
    ) AS p(signature,roles) LOOP
        IF NOT EXISTS (SELECT FROM pg_proc AS f WHERE f.oid=to_regprocedure(entry.signature) AND f.prosecdef
            AND ARRAY(SELECT coalesce(pg_get_userbyid(a.grantee),'public')::text FROM aclexplode(f.proacl) AS a
                WHERE a.grantee<>f.proowner AND a.privilege_type='EXECUTE' ORDER BY 1)
                = ARRAY(SELECT unnest(string_to_array(entry.roles,',')) AS role_name ORDER BY role_name))
        THEN RAISE EXCEPTION 'Unexpected staged function ACL on %',entry.signature; END IF;
    END LOOP;
END;
$verify$;

COMMIT;
\if :stage_replayed
\echo replayed
\else
\echo staged
\endif
