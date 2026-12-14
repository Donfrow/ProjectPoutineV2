-- The hash-pinned renderer fills the target and supplies the reviewed modules.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL READ COMMITTED __ACCESS_MODE__;
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL synchronous_commit=on;
SET LOCAL client_min_messages=warning;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL idle_in_transaction_session_timeout='10s';

SELECT '__SYSTEM_IDENTIFIER__' AS activation_system,'__DATABASE_OID__' AS activation_database_oid,
    '__WRAPPER_SHA256__' AS activation_wrapper,'__INPUTS_SHA256__' AS activation_inputs,
    __READBACK__ AS activation_readback \gset
SELECT set_config('app.native_escrow_system_id',:'activation_system',true) AS escrow_system_pin,
    set_config('app.native_escrow_database_oid',:'activation_database_oid',true) AS escrow_oid_pin,
    set_config('app.native_arm_system_id',:'activation_system',true) AS arm_system_pin,
    set_config('app.native_arm_database_oid',:'activation_database_oid',true) AS arm_oid_pin,
    set_config('app.native_browser_system_id',:'activation_system',true) AS browser_system_pin,
    set_config('app.native_browser_database_oid',:'activation_database_oid',true) AS browser_oid_pin,
    set_config('app.station_activation_wrapper',:'activation_wrapper',true) AS wrapper_pin,
    set_config('app.station_activation_inputs',:'activation_inputs',true) AS inputs_pin \gset

DO $activation_target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_control_system())<>current_setting('app.native_escrow_system_id')
        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database()
            AND oid::text=current_setting('app.native_escrow_database_oid')) THEN
        RAISE EXCEPTION 'sealed Station activation target did not match';
    END IF;
    IF NOT pg_try_advisory_xact_lock(332033) OR NOT pg_try_advisory_xact_lock(332040) THEN
        RAISE EXCEPTION 'sealed Station activation migration is busy' USING ERRCODE='55P03';
    END IF;
END;
$activation_target$;

SELECT to_regclass('v2_voice.callback_sealed_station_activation_install') IS NULL AS activation_first \gset
\if :activation_first
\if :activation_readback
DO $$ BEGIN RAISE EXCEPTION 'sealed Station activation receipt is missing'; END $$;
\endif

-- Protect the callback writers across the proof and the schema/ACL changes.
LOCK TABLE v2_voice.bindings,v2_voice.observations,v2_voice.callback_reservations,
    v2_voice.callback_station_runtimes,v2_voice.callback_station_claims,v2_voice.callback_joined_attempts,
    v2_voice.callback_station_service_intents,v2_voice.callback_station_service_grants,
    v2_voice.callback_station_service_evidence,v2_voice.callback_browser_intents,
    v2_voice.callback_browser_link_epochs,v2_voice.callback_browser_station_links,
    v2_voice.callback_enrollment_qa_authority,v2_voice.callback_enrollment_qa_source_plans,
    v2_voice.callback_enrollment_qa_receipts,v2_voice.callback_enrollment_qa_promotions
    IN ACCESS EXCLUSIVE MODE NOWAIT;
LOCK TABLE v2_voice.calls IN SHARE MODE NOWAIT;

DO $activation_fresh$
BEGIN
    IF to_regclass('v2_voice.callback_local_station_native_escrows') IS NOT NULL
        OR to_regclass('v2_voice.callback_local_station_native_arms') IS NOT NULL
        OR EXISTS (SELECT FROM pg_proc WHERE pronamespace='v2_voice'::regnamespace AND proname IN (
            'preserve_callback_local_station_native_escrow','prepare_local_callback_station_native_escrow',
            'callback_local_native_arm_sealed','arm_local_callback_station_native_escrow',
            'revoke_callback_local_station_native_grants','pilot_activate_callback_browser_station_link',
            'serialize_callback_local_native_browser_revoke','callback_local_park_receiver_ready',
            'callback_local_physical_delivery_receiver_ready')) THEN
        RAISE EXCEPTION 'sealed Station activation found prior components without the release receipt';
    END IF;
END;
$activation_fresh$;
\endif

DO $activation_idle$
DECLARE
    sealed constant text[] := ARRAY[
        'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_recipient_eligibility_definer',
        'v2_callback_custody_witness','v2_callback_physical_custody_witness','v2_callback_custody_transfer',
        'v2_callback_physical_custody_transfer','v2_callback_custody_definer','v2_callback_browser_link_definer',
        'v2_callback_browser_link_runtime','v2_callback_browser_link_control','v2_callback_station_service_claim_definer',
        'v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_station_service_evidence_definer',
        'v2_callback_enrollment_executor_local','v2_callback_enrollment_definer',
        'v2_callback_connected_broker_local','v2_callback_physical_bridge_grant_runtime_local',
        'v2_callback_physical_end_worker_local','v2_callback_physical_park_proof_runtime_local',
        'v2_callback_physical_terminal_report_runtime_local','v2_callback_physical_terminal_wrap_runtime_local',
        'v2_callback_pickup_native_witness_local','v2_callback_pickup_physical_runtime_local',
        'v2_callback_pickup_recipient_media_local','v2_callback_pickup_station_media_local'];
BEGIN
    IF (SELECT count(*) FROM pg_authid WHERE rolname=ANY(sealed))<>cardinality(sealed)
        OR EXISTS (SELECT FROM pg_authid WHERE rolname=ANY(sealed)
            AND (rolcanlogin OR rolpassword IS NOT NULL OR rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit
                 OR rolreplication OR rolbypassrls))
        OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname=ANY(sealed))
        OR EXISTS (SELECT FROM v2_voice.bindings
            WHERE enabled OR NOT drained OR disabled_at IS NULL OR local_callback_offers OR local_callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.observations WHERE opened_at IS NOT NULL AND retired_at IS NULL)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims)
        OR EXISTS (SELECT FROM v2_voice.callback_joined_attempts)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_evidence)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_source_plans)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_receipts)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions) THEN
        RAISE EXCEPTION 'sealed Station activation requires idle callback records and sealed actors';
    END IF;
    IF NOT EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install
        WHERE (version,wrapper_sha256,checks_sha256,guard_sha256)=(1,
            '4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d',
            '230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6',
            '92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE (version,wrapper_sha256,inputs_sha256)=(1,
            '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
            '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install
            WHERE (version,wrapper_sha256,preparation_sha256,promotion_sha256)=(1,
                'fdbba140f1304bce8482c2be2bb91db609c8280626fb806286ac4fafc58c3084',
                '14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71',
                'adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_binding_install
            WHERE (version,wrapper_sha256,epoch_sha256)=(1,
                'b629c8d39bcf7acfe513ca4026eda30d0839a0a2504ee4973507f11cfef8fa60',
                '80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d')) THEN
        RAISE EXCEPTION 'sealed Station activation requires the exact prior release receipts';
    END IF;
END;
$activation_idle$;

\if :activation_first
__ESCROW_MODULE__
__ARM_MODULE__
__BROWSER_MODULE__
__PARK_MODULE__
__DELIVERY_MODULE__

SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_sealed_station_activation_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    inputs_sha256 text NOT NULL CHECK (inputs_sha256 ~ '^[a-f0-9]{64}$'),
    catalog_sha256 text NOT NULL CHECK (catalog_sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_voice.callback_sealed_station_activation_install FROM PUBLIC,v2_routing;
RESET ROLE;
\endif

DO $activation_verify$
BEGIN
    IF NOT v2_voice.callback_local_native_arm_sealed()
        OR EXISTS (SELECT FROM v2_voice.callback_local_station_native_escrows)
        OR EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms)
        OR NOT EXISTS (SELECT FROM pg_class c
            WHERE c.oid='v2_voice.callback_sealed_station_activation_install'::regclass
            AND c.relkind='r' AND c.relowner='v2_schema_owner'::regrole
            AND NOT EXISTS (SELECT FROM aclexplode(c.relacl) acl WHERE acl.grantee<>c.relowner)) THEN
        RAISE EXCEPTION 'Station activation components are outside their sealed release';
    END IF;
END;
$activation_verify$;

-- The scope is every new or changed procedure, table, relation ACL, column
-- ACL, row policy and trigger, including both readiness procedure ACLs.
WITH relations AS (
    SELECT c.oid,n.nspname,c.relname,c.relkind,c.relowner,c.relacl,c.relrowsecurity,c.relforcerowsecurity,c.relpersistence
    FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    WHERE n.nspname='v2_voice' AND c.relname IN (
        'callback_local_station_native_escrows','callback_local_station_native_arms','callback_sealed_station_activation_install',
        'callback_enrollment_qa_authority','callback_browser_station_links','callback_station_service_grants')
), procedures AS (
    SELECT p.* FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname IN (
        'preserve_callback_local_station_native_escrow','prepare_local_callback_station_native_escrow',
        'callback_local_native_arm_sealed','arm_local_callback_station_native_escrow',
        'revoke_callback_local_station_native_grants','preserve_callback_enrollment_qa_promoted_link',
        'pilot_activate_callback_browser_station_link','serialize_callback_local_native_browser_revoke',
        'callback_local_park_receiver_ready','callback_local_physical_delivery_receiver_ready')
), items AS (
    SELECT jsonb_build_array('relation',nspname,relname,relkind,pg_get_userbyid(relowner),relrowsecurity,
        relforcerowsecurity,relpersistence,relacl)::text AS item FROM relations
    UNION ALL SELECT jsonb_build_array('column',r.relname,a.attname,a.attnum,format_type(a.atttypid,a.atttypmod),
        a.attnotnull,a.attacl,pg_get_expr(d.adbin,d.adrelid))::text
    FROM relations r JOIN pg_attribute a ON a.attrelid=r.oid
    LEFT JOIN pg_attrdef d ON (d.adrelid,d.adnum)=(a.attrelid,a.attnum)
    WHERE a.attnum>0 AND NOT a.attisdropped
    UNION ALL SELECT jsonb_build_array('constraint',r.relname,c.conname,pg_get_constraintdef(c.oid),c.convalidated)::text
    FROM relations r JOIN pg_constraint c ON c.conrelid=r.oid
    UNION ALL SELECT jsonb_build_array('index',r.relname,pg_get_indexdef(i.indexrelid),i.indisvalid,i.indisready)::text
    FROM relations r JOIN pg_index i ON i.indrelid=r.oid
    UNION ALL SELECT jsonb_build_array('policy',p.tablename,p.policyname,p.permissive,p.roles,p.cmd,p.qual,p.with_check)::text
    FROM relations r JOIN pg_policies p ON (p.schemaname,p.tablename)=(r.nspname,r.relname)
    UNION ALL SELECT jsonb_build_array('trigger',r.relname,t.tgname,t.tgenabled,pg_get_triggerdef(t.oid))::text
    FROM relations r JOIN pg_trigger t ON t.tgrelid=r.oid WHERE NOT t.tgisinternal
    UNION ALL SELECT jsonb_build_array('procedure',p.oid::regprocedure::text,pg_get_userbyid(p.proowner),
        p.proacl,pg_get_functiondef(p.oid))::text FROM procedures p
)
SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item COLLATE "C"),'UTF8')),'hex') AS activation_catalog,
    (SELECT count(*) FROM relations)=6 AND (SELECT count(*) FROM procedures)=10 AS activation_catalog_complete
FROM items \gset

\if :activation_catalog_complete
\else
DO $$ BEGIN RAISE EXCEPTION 'sealed Station activation catalog is incomplete'; END $$;
\endif

\if :activation_first
SET LOCAL ROLE v2_schema_owner;
INSERT INTO v2_voice.callback_sealed_station_activation_install(version,wrapper_sha256,inputs_sha256,catalog_sha256)
VALUES (1,:'activation_wrapper',:'activation_inputs',:'activation_catalog');
RESET ROLE;
\endif

SELECT set_config('app.station_activation_catalog',:'activation_catalog',true) AS activation_catalog_pin \gset
DO $activation_receipt$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_station_activation_install
        WHERE (version,wrapper_sha256,inputs_sha256,catalog_sha256)=(1,current_setting('app.station_activation_wrapper'),
            current_setting('app.station_activation_inputs'),current_setting('app.station_activation_catalog'))) THEN
        RAISE EXCEPTION 'sealed Station activation receipt or catalog drift';
    END IF;
END;
$activation_receipt$;
__LATE_FAULT__
COMMIT;
SELECT concat_ws('|',:'activation_wrapper',:'activation_inputs',:'activation_catalog');
