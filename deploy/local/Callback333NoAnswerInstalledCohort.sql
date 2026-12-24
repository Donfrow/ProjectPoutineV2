BEGIN;
\if :{?preview}
\else
\set preview false
\endif
\if :preview
SET TRANSACTION READ ONLY;
\endif
SET LOCAL lock_timeout='250ms';
SET LOCAL statement_timeout='5s';
DO $target$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
       OR inet_server_addr() IS NOT NULL OR (SELECT system_identifier FROM pg_control_system())<>__SYSTEM__
       OR (SELECT oid FROM pg_database WHERE datname=current_database())<>__OID__ THEN
        RAISE EXCEPTION 'Unexpected exact 06 PostgreSQL target';
    END IF;
    PERFORM pg_advisory_xact_lock(963634);
    IF to_regclass('v2_voice.callback_local_no_answer_actor_ownership') IS NULL
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership WHERE closed_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry)
       OR (SELECT count(*) FROM pg_authid r WHERE rolname IN ('v2_callback_no_answer_station_report',
           'v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
         AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
         AND rolpassword IS NULL AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (roleid,member))
         AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usesysid=r.oid))<>3 THEN
        RAISE EXCEPTION '06 staging requires the exact sealed and empty no-answer authorities';
    END IF;
    IF __INSTALLED__ THEN
        IF NOT EXISTS (SELECT FROM v2_voice.callback_333_no_answer_ownership_install
            WHERE version=1 AND proof_mode='failed-ready-abandoned') OR NOT (__EXACT_PREDECESSOR__)
           OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
           OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
           OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership)
           OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts)
           OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes) THEN
            RAISE EXCEPTION 'The exact previous 3.33 stages and completed 05 history are required';
        END IF;
    END IF;
END;
$target$;

SELECT to_regclass('v2_voice.callback_333_06_no_answer_release') IS NOT NULL AS stage_replayed \gset
\if :stage_replayed
\else
\if :preview
\else

CREATE TABLE v2_voice.callback_333_06_no_answer_release (
    version integer PRIMARY KEY CHECK (version=1),
    scope text NOT NULL CHECK (scope='333dec1606'),
    installed boolean NOT NULL,
    commissioned boolean NOT NULL CHECK (commissioned=NOT installed),
    tenant uuid,
    queue uuid,
    binding uuid,
    runtime uuid,
    generation uuid,
    source_sha256 bytea NOT NULL CHECK (octet_length(source_sha256)=32),
    catalog_sha256 bytea NOT NULL CHECK (octet_length(catalog_sha256)=32),
    CHECK (num_nonnulls(tenant,queue,binding,runtime,generation)=CASE WHEN installed THEN 5 ELSE 0 END)
);
ALTER TABLE v2_voice.callback_333_06_no_answer_release ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_06_no_answer_release FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_333_06_no_answer_release FROM PUBLIC;

CREATE FUNCTION v2_voice.callback_333_06_no_answer_scope(p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS boolean LANGUAGE plpgsql STABLE SECURITY INVOKER SET search_path TO pg_catalog,pg_temp AS $scope$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
       OR inet_server_addr() IS NOT NULL OR (SELECT system_identifier FROM pg_control_system())<>__SYSTEM__
       OR (SELECT oid FROM pg_database WHERE datname=current_database())<>__OID__ THEN RETURN false; END IF;
    RETURN EXISTS (SELECT FROM v2_voice.callback_333_06_no_answer_release r
        JOIN v2_voice.callback_333_no_answer_installed_cohort c ON (c.tenant_id,c.attempt_id,c.runtime_id)=(p_tenant,p_attempt,p_runtime)
        WHERE r.version=1 AND r.scope='333dec1606' AND r.commissioned
          AND (NOT r.installed OR (c.tenant_id,c.queue_id,c.binding,c.runtime_id,c.station_generation)=
              (r.tenant,r.queue,r.binding,r.runtime,r.generation)));
END;
$scope$;
REVOKE ALL ON FUNCTION v2_voice.callback_333_06_no_answer_scope(uuid,uuid,uuid) FROM PUBLIC;

__KERNEL__
__COHORT__

CREATE TRIGGER keep_callback_333_06_no_answer_release BEFORE UPDATE OR DELETE
    ON v2_voice.callback_333_06_no_answer_release FOR EACH ROW EXECUTE FUNCTION v2_voice.keep_callback_no_answer_actor_owner();
CREATE TRIGGER keep_callback_333_06_no_answer_release_truncate BEFORE TRUNCATE
    ON v2_voice.callback_333_06_no_answer_release FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.keep_callback_no_answer_actor_owner();
INSERT INTO v2_voice.callback_333_06_no_answer_release
VALUES (1,'333dec1606',__INSTALLED__,NOT __INSTALLED__,__IDENTITY__,decode('__SOURCE_SHA256__','hex'),(__CATALOG_SHA256__));
\endif
\endif

\if :stage_replayed
DO $verify$
BEGIN
    IF (SELECT count(*) FROM v2_voice.callback_333_06_no_answer_release
        WHERE version=1 AND scope='333dec1606' AND installed=__INSTALLED__ AND commissioned=NOT __INSTALLED__
          AND ROW(tenant,queue,binding,runtime,generation) IS NOT DISTINCT FROM ROW(__IDENTITY__)
          AND source_sha256=decode('__SOURCE_SHA256__','hex') AND catalog_sha256=(__CATALOG_SHA256__))<>1
       OR EXISTS (SELECT FROM v2_voice.callback_333_no_answer_installed_cohort)
       OR EXISTS (SELECT FROM v2_voice.callback_333_no_answer_cohort_acquisition) THEN
        RAISE EXCEPTION 'The immutable cold 06 ownership catalog receipt changed';
    END IF;
END;
$verify$;
\endif
COMMIT;
\if :preview
SELECT 'ready';
\elif :stage_replayed
SELECT 'replayed';
\else
SELECT 'staged';
\endif
