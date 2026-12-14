BEGIN ISOLATION LEVEL READ COMMITTED __ACCESS_MODE__;
SET LOCAL synchronous_commit=on;
SET LOCAL client_min_messages=warning;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL idle_in_transaction_session_timeout='10s';
SET LOCAL search_path TO pg_catalog,pg_temp;
DO $receiver_target$
DECLARE
    actors constant text[] := ARRAY['v2_callback_physical_end_worker_local','v2_callback_physical_terminal_report_runtime_local',
        'v2_callback_physical_terminal_wrap_runtime_local','v2_callback_enrollment_executor_local'];
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_control_system())<>'__SYSTEM_ID__'
        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database() AND oid=__DATABASE_OID__)
        OR NOT pg_try_advisory_xact_lock(332039) THEN
        RAISE EXCEPTION 'sealed receiver readiness target or lock did not match';
    END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install AS release
        WHERE (release.version,release.wrapper_sha256,release.inputs_sha256)=(1,
            '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
            '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install AS release
        WHERE (release.version,release.wrapper_sha256,release.preparation_sha256,release.promotion_sha256)=(1,
            'fdbba140f1304bce8482c2be2bb91db609c8280626fb806286ac4fafc58c3084',
            '14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71',
            'adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc'))
        OR (SELECT count(*) FROM pg_authid WHERE rolname::text=ANY(actors) AND rolpassword IS NULL
            AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls))<>cardinality(actors)
        OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname::text=ANY(actors)) THEN
        RAISE EXCEPTION 'sealed receiver readiness prerequisite changed';
    END IF;
END;
$receiver_target$;

SELECT to_regclass('v2_voice.callback_sealed_receiver_readiness_install') IS NULL AS receiver_first \gset
SELECT __READBACK__ AS receiver_readback \gset
\if :receiver_first
\if :receiver_readback
DO $$ BEGIN RAISE EXCEPTION 'sealed receiver readiness receipt is absent'; END $$;
\endif
DO $receiver_fresh$
BEGIN
    IF EXISTS (SELECT FROM pg_proc WHERE pronamespace='v2_voice'::regnamespace AND proname IN
        ('callback_local_end_receiver_ready','callback_local_terminal_receiver_ready','callback_local_enrollment_receiver_ready')) THEN
        RAISE EXCEPTION 'found pre-existing callback readiness outside its receipt';
    END IF;
END;
$receiver_fresh$;

__END_SQL__
__TERMINAL_SQL__
__ENROLLMENT_SQL__

SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_sealed_receiver_readiness_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    defs_sha256 text NOT NULL CHECK (defs_sha256 ~ '^[a-f0-9]{64}$')
);
REVOKE ALL ON v2_voice.callback_sealed_receiver_readiness_install FROM PUBLIC,v2_routing;
RESET ROLE;
\endif

DO $receiver_verify$
DECLARE
    functions constant text[] := ARRAY['callback_local_end_receiver_ready','callback_local_terminal_receiver_ready',
        'callback_local_enrollment_receiver_ready'];
    actor record;
    fn record;
    owner_oid constant oid := 'v2_schema_owner'::regrole::oid;
BEGIN
    IF (SELECT count(*) FROM pg_proc WHERE pronamespace='v2_voice'::regnamespace AND proname::text=ANY(functions))<>3
        OR NOT EXISTS (SELECT FROM pg_class c WHERE c.oid='v2_voice.callback_sealed_receiver_readiness_install'::regclass
            AND c.relowner=owner_oid AND c.relkind='r'
            AND NOT EXISTS (SELECT FROM aclexplode(coalesce(c.relacl,acldefault('r',owner_oid))) a WHERE a.grantee<>owner_oid)) THEN
        RAISE EXCEPTION 'callback readiness receipt or function count drifted';
    END IF;
    FOR fn IN SELECT * FROM (VALUES
        ('v2_voice.callback_local_end_receiver_ready(text,text)'::regprocedure::oid, ARRAY['v2_callback_physical_end_worker_local']),
        ('v2_voice.callback_local_terminal_receiver_ready(text,text)'::regprocedure::oid,
            ARRAY['v2_callback_physical_terminal_report_runtime_local','v2_callback_physical_terminal_wrap_runtime_local']),
        ('v2_voice.callback_local_enrollment_receiver_ready(text,text,text)'::regprocedure::oid,
            ARRAY['v2_callback_enrollment_executor_local'])) AS expected(proc,roles)
    LOOP
        IF NOT EXISTS (SELECT FROM pg_proc p WHERE p.oid=fn.proc AND p.proowner=owner_oid
            AND p.prosecdef AND p.provolatile='s' AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp']
            AND p.prorettype='boolean'::regtype AND NOT p.proretset
            AND (SELECT count(*) FROM aclexplode(p.proacl) a WHERE a.grantee<>owner_oid)=cardinality(fn.roles)
            AND NOT EXISTS (
                SELECT FROM aclexplode(p.proacl) a LEFT JOIN pg_roles r ON r.oid=a.grantee
                WHERE a.grantee<>owner_oid AND (r.rolname IS NULL OR r.rolname::text<>ALL(fn.roles)
                    OR a.privilege_type<>'EXECUTE' OR a.is_grantable)
            )) OR has_function_privilege('v2_routing',fn.proc,'EXECUTE') THEN
            RAISE EXCEPTION 'callback readiness function ownership or execution drifted';
        END IF;
        FOR actor IN SELECT oid FROM pg_roles WHERE rolname::text=ANY(fn.roles)
        LOOP
            IF NOT has_function_privilege(actor.oid,fn.proc,'EXECUTE')
                OR has_table_privilege(actor.oid,'v2_voice.callback_sealed_physical_install','SELECT')
                OR has_table_privilege(actor.oid,'v2_voice.callback_sealed_enrollment_promotion_install','SELECT')
                OR has_table_privilege(actor.oid,'v2_voice.callback_sealed_receiver_readiness_install','SELECT') THEN
                RAISE EXCEPTION 'callback readiness role access drifted';
            END IF;
        END LOOP;
    END LOOP;
END;
$receiver_verify$;

SELECT encode(sha256(convert_to(string_agg(pg_get_functiondef(p.oid),E'\n' ORDER BY p.proname),'UTF8')),'hex') AS receiver_defs
FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname IN
    ('callback_local_end_receiver_ready','callback_local_terminal_receiver_ready','callback_local_enrollment_receiver_ready') \gset
\if :receiver_first
SET LOCAL ROLE v2_schema_owner;
INSERT INTO v2_voice.callback_sealed_receiver_readiness_install VALUES (1,'__WRAPPER_SHA256__',:'receiver_defs');
RESET ROLE;
\endif
SELECT set_config('app.receiver_readiness_defs',:'receiver_defs',true) AS ignored_receiver_defs \gset
DO $receiver_receipt$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_receiver_readiness_install
        WHERE (version,wrapper_sha256,defs_sha256)=(1,'__WRAPPER_SHA256__',current_setting('app.receiver_readiness_defs'))) THEN
        RAISE EXCEPTION 'callback readiness receipt does not match the exact release';
    END IF;
END;
$receiver_receipt$;
__LATE_FAULT__
SELECT wrapper_sha256 || '|' || defs_sha256 FROM v2_voice.callback_sealed_receiver_readiness_install WHERE version=1;
COMMIT;
