-- Widen the structural lifecycle and preserve deferred pairing across invoker roles.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL READ COMMITTED __ACCESS_MODE__;
SET LOCAL synchronous_commit=on;
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL idle_in_transaction_session_timeout='10s';
SET LOCAL client_min_messages=warning;

DO $delivery_target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_control_system())<>'__SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database() AND oid='__DATABASE_OID__'::oid) THEN
        RAISE EXCEPTION 'callback delivery compatibility target identity did not match';
    END IF;
    IF NOT pg_try_advisory_xact_lock(7468827104) THEN
        RAISE EXCEPTION 'callback delivery compatibility route lock is busy' USING ERRCODE='55P03';
    END IF;
    IF NOT pg_try_advisory_xact_lock(332033) THEN
        RAISE EXCEPTION 'callback delivery compatibility authority lock is busy' USING ERRCODE='55P03';
    END IF;
END;
$delivery_target$;

SELECT to_regclass('v2_routing.callback_delivery_compatibility_install') IS NULL AS delivery_first \gset
SELECT __READBACK__ AS delivery_readback \gset
\if :delivery_first
\if :delivery_readback
DO $$ BEGIN RAISE EXCEPTION 'callback delivery compatibility receipt is absent'; END $$;
\else
LOCK TABLE v2_voice.bindings,v2_voice.observations,v2_voice.calls,v2_voice.callback_reservations IN SHARE MODE NOWAIT;
LOCK TABLE v2_routing.interactions IN ACCESS EXCLUSIVE MODE NOWAIT;
\endif
\endif

DO $delivery_prerequisites$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_routing.callback_offer_reservation_install
            WHERE (version,wrapper_sha256,module_sha256,catalog_sha256)=(1,
                'b374a1fc7135c6db55458798449cacd4b6a37a4bac966c03e7e6709b4b9ea685',
                '48815a6c9231bb9a2cd81308d1e04bd8216735ae4873616b5bee4d28b5176287',
                '76e8d54e654ec548e5a0575b9ca1bd676cbd949c70b5d88dbf3e8bc5f184344d'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install
            WHERE (version,wrapper_sha256,inputs_sha256)=(1,
                '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
                '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_receiver_readiness_install
            WHERE (version,wrapper_sha256,defs_sha256)=(1,
                '9b500e1454be9182e14262f4161f594c799ede5b7a8543e290b15d524a811afa',
                '468cfe79f471be24812d25bfc833a9c739bddda8f2c85290718aa00c59c34ce2'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install
            WHERE (version,wrapper_sha256,preparation_sha256,promotion_sha256)=(1,
                'fdbba140f1304bce8482c2be2bb91db609c8280626fb806286ac4fafc58c3084',
                '14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71',
                'adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_binding_install
            WHERE (version,wrapper_sha256,epoch_sha256)=(1,
                'b629c8d39bcf7acfe513ca4026eda30d0839a0a2504ee4973507f11cfef8fa60',
                '80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d')) THEN
        RAISE EXCEPTION 'callback delivery compatibility prerequisite receipt changed';
    END IF;
END;
$delivery_prerequisites$;

\if :delivery_first
DO $delivery_fresh$
DECLARE
    actors constant text[] := ARRAY['v2_callback_station_service_executor','v2_callback_station_witness',
        'v2_callback_browser_link_control','v2_callback_browser_link_runtime','v2_callback_enrollment_executor_local',
        'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_custody_witness',
        'v2_callback_custody_transfer','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer',
        'v2_callback_physical_park_proof_runtime_local','v2_callback_physical_bridge_grant_runtime_local',
        'v2_callback_pickup_native_witness_local','v2_callback_pickup_physical_runtime_local',
        'v2_callback_pickup_recipient_media_local','v2_callback_pickup_station_media_local',
        'v2_callback_connected_broker_local','v2_callback_physical_end_worker_local',
        'v2_callback_physical_terminal_report_runtime_local','v2_callback_physical_terminal_wrap_runtime_local'];
BEGIN
    IF (SELECT count(*) FROM pg_authid WHERE rolname::text=ANY(actors) AND rolpassword IS NULL
            AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))<>cardinality(actors)
        OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname::text=ANY(actors))
        OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.observations WHERE opened_at IS NOT NULL AND retired_at IS NULL)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR EXISTS (SELECT FROM v2_routing.interactions WHERE state IN
            ('callback_offered','callback_reserved','callback_active','callback_wrap_up','callback_completed'))
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled) THEN
        RAISE EXCEPTION 'callback delivery compatibility requires sealed actors and no admitted callbacks';
    END IF;
    IF (SELECT count(*) FROM pg_constraint c WHERE c.conrelid='v2_routing.interactions'::regclass
            AND c.contype='c' AND c.convalidated AND (c.conname,pg_get_constraintdef(c.oid)) IN (
        ('interactions_state_check',$check$CHECK ((state = ANY (ARRAY['pending'::text, 'offered'::text, 'connecting'::text, 'active'::text, 'wrap_up'::text, 'completed'::text, 'abandoned'::text, 'voice_timed_out'::text, 'interrupted'::text, 'transferred'::text, 'callback_converted'::text, 'callback_waiting'::text, 'callback_offered'::text, 'callback_reserved'::text])))$check$),
        ('callback_work_link',$check$CHECK ((((work_kind = 'callback'::text) = (callback_source_id IS NOT NULL)) AND ((work_kind = 'callback'::text) = (state = ANY (ARRAY['callback_waiting'::text, 'callback_offered'::text, 'callback_reserved'::text]))) AND ((callback_source_id IS NULL) OR (callback_source_id <> id)) AND ((state <> 'callback_converted'::text) OR ((work_kind = 'standard'::text) AND (voice_deadline IS NOT NULL) AND (voice_source_id IS NULL)))))$check$)
    ))<>2 THEN
        RAISE EXCEPTION 'callback delivery compatibility original checks changed';
    END IF;
END;
$delivery_fresh$;

SET LOCAL ROLE v2_schema_owner;
DO $delivery_pair$
DECLARE
    original text;
    repaired text;
BEGIN
    SELECT pg_get_functiondef(p.oid) INTO STRICT original
    FROM pg_proc p
    WHERE p.oid='v2_routing.check_callback_reservation_pair()'::regprocedure
        AND p.proowner='v2_schema_owner'::regrole AND NOT p.prosecdef;
    IF encode(sha256(convert_to(original,'UTF8')),'hex')
        <>'0855c8259ef57f3f11b959f21a2b8c21c26246a064d4f0e3df32cf5b84437358' THEN
        RAISE EXCEPTION 'callback delivery compatibility original pairing function changed';
    END IF;
    repaired := replace(replace(replace(original,
        '    task v2_routing.interactions%ROWTYPE;', '    task record;'),
        '    live v2_voice.callback_reservations%ROWTYPE;', '    live record;'),
        '    accepted v2_voice.callback_reservations%ROWTYPE;', '    accepted record;');
    IF encode(sha256(convert_to(repaired,'UTF8')),'hex')
        <>'c7a4cb820fb24ec60ce4c5805e97bdcbafe9da909fa915113fdf7d091519125e' THEN
        RAISE EXCEPTION 'callback delivery compatibility repaired pairing function changed';
    END IF;
    EXECUTE repaired;
END;
$delivery_pair$;
ALTER TABLE v2_routing.interactions
    DROP CONSTRAINT interactions_state_check,
    ADD CONSTRAINT interactions_state_check CHECK (
        state IN ('pending','offered','connecting','active','wrap_up','completed','abandoned',
            'voice_timed_out','interrupted','transferred','callback_converted','callback_waiting','callback_offered',
            'callback_reserved','callback_active','callback_wrap_up','callback_completed')
    ),
    DROP CONSTRAINT callback_work_link,
    ADD CONSTRAINT callback_work_link CHECK (
        (work_kind='callback')=(callback_source_id IS NOT NULL)
        AND (work_kind='callback')=(state IN ('callback_waiting','callback_offered','callback_reserved',
            'callback_active','callback_wrap_up','callback_completed'))
        AND (callback_source_id IS NULL OR callback_source_id<>id)
        AND (state<>'callback_converted' OR (work_kind='standard' AND voice_deadline IS NOT NULL AND voice_source_id IS NULL))
    );
CREATE TABLE v2_routing.callback_delivery_compatibility_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    checks_sha256 text NOT NULL CHECK (checks_sha256 ~ '^[a-f0-9]{64}$'),
    guard_sha256 text NOT NULL CHECK (guard_sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_routing.callback_delivery_compatibility_install FROM PUBLIC,v2_routing;
RESET ROLE;
\endif

-- Normalize by names and ACL grantees, so the same shape can be verified on a schema-only clone.
WITH delivery_tables(rel) AS (VALUES ('v2_routing.interactions'::regclass),('v2_routing.outbox'::regclass),
    ('v2_routing.completion_receipts'::regclass),('v2_voice.callback_reservations'::regclass)),
delivery_triggers AS (
    SELECT t.* FROM pg_trigger t JOIN delivery_tables watched ON watched.rel=t.tgrelid WHERE NOT t.tgisinternal
),
delivery_functions(proc) AS (
    SELECT tgfoid FROM delivery_triggers
    UNION SELECT to_regprocedure(procedure_name)::oid FROM unnest(ARRAY[
        'v2_voice.pilot_project_callback_physical_pickup(bytea,uuid,uuid,uuid,uuid)',
        'v2_voice.pilot_project_callback_physical_wrap_up(bytea,uuid,uuid,uuid,uuid,bytea)',
        'v2_voice.pilot_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)',
        'v2_voice.pilot_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea)',
        'v2_voice.pilot_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea)'
    ]) AS expected(procedure_name)
),
delivery_catalog AS (
    SELECT jsonb_build_array('relation',c.oid::regclass::text,pg_get_userbyid(c.relowner),
        c.relrowsecurity,c.relforcerowsecurity,to_jsonb(ARRAY(SELECT x::text FROM unnest(c.relacl) AS x ORDER BY x::text COLLATE "C")))::text AS item
    FROM pg_class c JOIN delivery_tables watched ON watched.rel=c.oid
    UNION ALL SELECT jsonb_build_array('column-acl',a.attrelid::regclass::text,a.attname,
        to_jsonb(ARRAY(SELECT x::text FROM unnest(a.attacl) AS x ORDER BY x::text COLLATE "C")))::text
    FROM pg_attribute a JOIN delivery_tables watched ON watched.rel=a.attrelid
    WHERE a.attnum>0 AND NOT a.attisdropped AND a.attacl IS NOT NULL
    UNION ALL SELECT jsonb_build_array('check',c.conrelid::regclass::text,c.conname,c.convalidated,pg_get_constraintdef(c.oid))::text
    FROM pg_constraint c JOIN delivery_tables watched ON watched.rel=c.conrelid
    WHERE (c.conrelid<> 'v2_routing.interactions'::regclass OR c.conname NOT IN ('interactions_state_check','callback_work_link'))
    UNION ALL SELECT jsonb_build_array('index',i.indrelid::regclass::text,i.indexrelid::regclass::text,
        i.indisvalid,i.indisready,pg_get_indexdef(i.indexrelid))::text
    FROM pg_index i JOIN delivery_tables watched ON watched.rel=i.indrelid
    UNION ALL SELECT jsonb_build_array('trigger',t.tgrelid::regclass::text,t.tgname,t.tgenabled,t.tgdeferrable,
        t.tginitdeferred,pg_get_triggerdef(t.oid))::text FROM delivery_triggers t
    UNION ALL SELECT jsonb_build_array('function',f.proc::regprocedure::text,pg_get_userbyid(p.proowner),pg_get_functiondef(p.oid),
        to_jsonb(ARRAY(SELECT x::text FROM unnest(p.proacl) AS x ORDER BY x::text COLLATE "C")))::text
    FROM delivery_functions f LEFT JOIN pg_proc p ON p.oid=f.proc
    UNION ALL SELECT jsonb_build_array('policy',schemaname,tablename,policyname,
        ARRAY(SELECT role::text FROM unnest(roles) allowed(role) ORDER BY role::text COLLATE "C"),permissive,cmd,qual,with_check)::text
    FROM pg_policies WHERE (schemaname,tablename) IN (('v2_routing','interactions'),('v2_routing','outbox'),
        ('v2_routing','completion_receipts'),('v2_voice','callback_reservations'))
)
SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item COLLATE "C"),'UTF8')),'hex') AS delivery_guard_sha
FROM delivery_catalog
\gset

SELECT encode(sha256(convert_to(string_agg(pg_get_constraintdef(c.oid),E'\n' ORDER BY c.conname),'UTF8')),'hex') AS delivery_checks_sha
FROM pg_constraint c WHERE c.conrelid='v2_routing.interactions'::regclass
    AND c.contype='c' AND c.convalidated AND c.conname IN ('interactions_state_check','callback_work_link')
HAVING count(*)=2
\gset

SELECT set_config('app.delivery_checks_sha',:'delivery_checks_sha',true) AS ignored_delivery_checks,
       set_config('app.delivery_guard_sha',:'delivery_guard_sha',true) AS ignored_delivery_guard \gset

DO $delivery_verify$
BEGIN
    IF current_setting('app.delivery_checks_sha')<>'__DELIVERY_CHECKS_SHA__'
        OR current_setting('app.delivery_guard_sha')<>'__DELIVERY_GUARD_SHA__'
        OR NOT EXISTS(SELECT FROM pg_class c WHERE c.oid='v2_routing.callback_delivery_compatibility_install'::regclass
            AND c.relowner='v2_schema_owner'::regrole AND c.relkind='r'
            AND NOT EXISTS (SELECT FROM aclexplode(coalesce(c.relacl,acldefault('r',c.relowner))) a WHERE a.grantee<>c.relowner)) THEN
        RAISE EXCEPTION 'callback delivery compatibility checks, guards, or ownership changed';
    END IF;
END;
$delivery_verify$;

\if :delivery_first
SET LOCAL ROLE v2_schema_owner;
INSERT INTO v2_routing.callback_delivery_compatibility_install (version,wrapper_sha256,checks_sha256,guard_sha256)
    VALUES (1,'__WRAPPER_SHA256__',:'delivery_checks_sha',:'delivery_guard_sha');
RESET ROLE;
\endif

DO $delivery_receipt$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install WHERE
        (version,wrapper_sha256,checks_sha256,guard_sha256)=(1,'__WRAPPER_SHA256__','__DELIVERY_CHECKS_SHA__','__DELIVERY_GUARD_SHA__')) THEN
        RAISE EXCEPTION 'callback delivery compatibility receipt changed';
    END IF;
END;
$delivery_receipt$;
__LATE_FAULT__
SELECT concat_ws('|',wrapper_sha256,checks_sha256,guard_sha256)
FROM v2_routing.callback_delivery_compatibility_install WHERE version=1;
COMMIT;
