\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='10s';
SET LOCAL synchronous_commit=on;
SET LOCAL client_min_messages=warning;
SET LOCAL search_path=pg_catalog,pg_temp;
SELECT set_config('app.no_answer_stage_system',:'expected_system',true) AS system,
       set_config('app.no_answer_stage_oid',:'expected_db_oid',true) AS oid,
       set_config('app.no_answer_stage_live',:'live',true) AS live \gset

DO $target$
DECLARE
    live boolean:=current_setting('app.no_answer_stage_live')::boolean;
    actors constant text[]:=ARRAY['v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'];
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>SESSION_USER OR current_database()<>'poutine_v2' OR inet_server_addr() IS NOT NULL
       OR (SELECT system_identifier::text FROM pg_control_system())<>current_setting('app.no_answer_stage_system')
       OR (SELECT oid::text FROM pg_database WHERE datname=current_database())<>current_setting('app.no_answer_stage_oid')
       OR live<>(current_setting('app.no_answer_stage_system')='7714077369538420775')
       OR live<>('__PROOF_MODE__'<>'clone')
       OR (live AND current_setting('app.no_answer_stage_oid')<>'16384')
    THEN RAISE EXCEPTION 'Unexpected exact 3.33 no-answer ownership staging target'; END IF;
    PERFORM pg_advisory_xact_lock(7468827104);
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended('ca715421-25df-4076-9a3e-359b29984e04',963634));
    IF (SELECT count(*) FROM v2_voice.callback_local_deferral_install WHERE version=1)<>1
       OR (SELECT count(*) FROM pg_authid WHERE rolname=ANY(actors) AND NOT rolcanlogin AND rolpassword IS NULL
           AND NOT (rolinherit OR rolsuper OR rolreplication OR rolbypassrls OR rolcreatedb OR rolcreaterole))<>3
       OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname=ANY(actors))
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename=ANY(actors))
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes)
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
       OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
       OR EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp())
    THEN RAISE EXCEPTION 'No-answer staging requires sealed and empty lanes and closed local Voice authority'; END IF;
    IF live AND (NOT (__EXACT_04_CLOSED_PROOF__)
        OR NOT EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation)=('ca715421-25df-4076-9a3e-359b29984e04','1b4eee28-0d0d-4ea7-ad15-1e3462f3de46') AND NOT enabled AND drained)
        OR (SELECT count(*) FROM pg_authid WHERE rolname LIKE 'v2_callback_%' AND rolcanlogin)<>2
        OR (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime') AND rolcanlogin)<>2)
    THEN RAISE EXCEPTION 'The exact closed 04 history or receiver seal changed'; END IF;
END;
$target$;

SELECT to_regclass('v2_voice.callback_333_no_answer_ownership_install') IS NOT NULL AS stage_replayed \gset
\if :stage_replayed
\else
__REVIEWED_OWNERSHIP_MODULE__

CREATE TABLE v2_voice.callback_333_no_answer_ownership_install (
    version integer PRIMARY KEY CHECK (version=1),
    proof_mode text NOT NULL CHECK (proof_mode IN ('clone','failed-ready-abandoned','platform-retry-resumed')),
    source_sha256 bytea NOT NULL CHECK (octet_length(source_sha256)=32),
    catalog_sha256 bytea NOT NULL CHECK (octet_length(catalog_sha256)=32)
);
ALTER TABLE v2_voice.callback_333_no_answer_ownership_install ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_no_answer_ownership_install FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_333_no_answer_ownership_install FROM PUBLIC;
CREATE FUNCTION v2_voice.keep_callback_333_no_answer_ownership_install() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $keep$
BEGIN
    RAISE EXCEPTION 'The no-answer ownership install receipt is immutable';
END;
$keep$;
REVOKE ALL ON FUNCTION v2_voice.keep_callback_333_no_answer_ownership_install() FROM PUBLIC;
CREATE TRIGGER keep_callback_333_no_answer_ownership_install BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_333_no_answer_ownership_install FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.keep_callback_333_no_answer_ownership_install();
\endif

CREATE FUNCTION pg_temp.callback_333_no_answer_owned_catalog() RETURNS bytea LANGUAGE sql STABLE AS $catalog$
    WITH relations AS (
        SELECT c.* FROM pg_class c WHERE c.relnamespace='v2_voice'::regnamespace
            AND c.relname IN ('callback_local_no_answer_actor_ownership','callback_333_no_answer_ownership_install')
    ), facts AS (
        SELECT p.proname AS name,'routine' AS kind,jsonb_build_array(pg_get_function_identity_arguments(p.oid),p.prosrc,p.proconfig,
            p.proowner::regrole::text,p.prosecdef,p.provolatile,p.proacl::text) AS data
        FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname IN ('acquire_callback_no_answer_actors',
            'read_callback_no_answer_actor_ownership','close_callback_no_answer_actors','keep_callback_no_answer_actor_owner',
            'keep_callback_333_no_answer_ownership_install')
        UNION ALL SELECT r.relname,'table',jsonb_build_array(r.relowner::regrole::text,r.relacl::text,r.relrowsecurity,r.relforcerowsecurity,
            obj_description(r.oid,'pg_class')) FROM relations r
        UNION ALL SELECT r.relname,'column',jsonb_build_array(a.attnum,a.attname,format_type(a.atttypid,a.atttypmod),a.attnotnull,
            a.attacl::text,pg_get_expr(d.adbin,d.adrelid)) FROM relations r JOIN pg_attribute a ON a.attrelid=r.oid
            LEFT JOIN pg_attrdef d ON (d.adrelid,d.adnum)=(r.oid,a.attnum) WHERE a.attnum>0 AND NOT a.attisdropped
        UNION ALL SELECT r.relname,'constraint',jsonb_build_array(c.conname,pg_get_constraintdef(c.oid))
            FROM relations r JOIN pg_constraint c ON c.conrelid=r.oid
        UNION ALL SELECT r.relname,'index',jsonb_build_array(pg_get_indexdef(i.indexrelid),i.indisvalid,i.indisready)
            FROM relations r JOIN pg_index i ON i.indrelid=r.oid
        UNION ALL SELECT r.relname,'trigger',jsonb_build_array(pg_get_triggerdef(t.oid),t.tgenabled)
            FROM relations r JOIN pg_trigger t ON t.tgrelid=r.oid WHERE NOT t.tgisinternal
        UNION ALL SELECT r.relname,'policy',jsonb_build_array(p.polname,p.polcmd,p.polroles,pg_get_expr(p.polqual,p.polrelid),
            pg_get_expr(p.polwithcheck,p.polrelid)) FROM relations r JOIN pg_policy p ON p.polrelid=r.oid
    )
    SELECT sha256(convert_to(jsonb_agg(facts ORDER BY kind,name,data::text)::text,'UTF8')) FROM facts
$catalog$;

DO $shape$
BEGIN
    IF (SELECT count(*) FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace
           AND p.proname IN ('acquire_callback_no_answer_actors','read_callback_no_answer_actor_ownership','close_callback_no_answer_actors',
               'keep_callback_no_answer_actor_owner','keep_callback_333_no_answer_ownership_install')
           AND p.proowner='v2_bootstrap'::regrole AND NOT p.prosecdef
           AND NOT EXISTS (SELECT FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) x WHERE x.grantee<>p.proowner))<>5
       OR (SELECT count(*) FROM pg_class c WHERE c.relnamespace='v2_voice'::regnamespace
           AND c.relname IN ('callback_local_no_answer_actor_ownership','callback_333_no_answer_ownership_install')
           AND c.relowner='v2_bootstrap'::regrole AND c.relrowsecurity AND c.relforcerowsecurity
           AND NOT EXISTS (SELECT FROM aclexplode(coalesce(c.relacl,acldefault('r',c.relowner))) x WHERE x.grantee<>c.relowner))<>2
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership)
    THEN RAISE EXCEPTION 'The staged owner, ACL, or empty ownership table does not match'; END IF;
END;
$shape$;

\if :stage_replayed
DO $receipt$
BEGIN
    IF (SELECT count(*) FROM v2_voice.callback_333_no_answer_ownership_install WHERE version=1
            AND proof_mode='__PROOF_MODE__'
            AND source_sha256=decode('__OWNERSHIP_STAGE_DIGEST__','hex')
            AND catalog_sha256=pg_temp.callback_333_no_answer_owned_catalog())<>1
    THEN RAISE EXCEPTION 'The immutable no-answer ownership catalog receipt changed'; END IF;
END;
$receipt$;
\else
INSERT INTO v2_voice.callback_333_no_answer_ownership_install
VALUES (1,'__PROOF_MODE__',decode('__OWNERSHIP_STAGE_DIGEST__','hex'),pg_temp.callback_333_no_answer_owned_catalog());
\endif
COMMIT;
\if :stage_replayed
\echo replayed
\else
\echo staged
\endif
