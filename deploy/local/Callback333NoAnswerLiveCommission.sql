BEGIN;
SET LOCAL lock_timeout='250ms';
SET LOCAL statement_timeout='5s';
DO $stage$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
       OR inet_server_addr() IS NOT NULL OR (SELECT system_identifier FROM pg_control_system())<>__SYSTEM__
       OR (SELECT oid FROM pg_database WHERE datname=current_database())<>__OID__ THEN
        RAISE EXCEPTION 'Unexpected exact 06 commissioning database';
    END IF;
    PERFORM pg_advisory_xact_lock(963634);
    IF __LIVE__ AND NOT EXISTS (SELECT FROM v2_voice.callback_333_06_no_answer_release r
        WHERE r.version=1 AND r.scope='333dec1606' AND r.installed AND NOT r.commissioned
          AND r.source_sha256=decode('__COLD_SHA__','hex') AND r.catalog_sha256=(__COLD_CATALOG__)) THEN
        RAISE EXCEPTION 'The exact immutable cold 06 release did not verify';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry)
       OR (SELECT count(*) FROM pg_authid r WHERE rolname IN ('v2_callback_no_answer_station_report',
           'v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
         AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
         AND rolpassword IS NULL AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (roleid,member))
         AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usesysid=r.oid))<>3 THEN
        RAISE EXCEPTION 'The exact three no-answer roles and registries are not sealed and empty';
    END IF;
END;
$stage$;

CREATE TABLE v2_voice.callback_333_06_live_commission (
    scope text PRIMARY KEY CHECK (scope='333dec1606'),
    cohort_id uuid NOT NULL UNIQUE,
    tenant_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    binding uuid NOT NULL,
    runtime_id uuid NOT NULL,
    generation uuid NOT NULL,
    voice_pod uuid NOT NULL,
    platform_pod uuid NOT NULL,
    core uuid NOT NULL,
    leaves bytea[] NOT NULL CHECK (array_dims(leaves)='[1:3]' AND cardinality(leaves)=3
        AND num_nonnulls(leaves[1],leaves[2],leaves[3])=3
        AND octet_length(leaves[1])=32 AND octet_length(leaves[2])=32 AND octet_length(leaves[3])=32
        AND decode(repeat('00',32),'hex')<>ALL(leaves)
        AND leaves[1]<>leaves[2] AND leaves[1]<>leaves[3] AND leaves[2]<>leaves[3]),
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after AND not_after<=not_before+interval '15 minutes')
);
CREATE TABLE v2_voice.callback_333_06_live_intake (
    cohort_id uuid PRIMARY KEY REFERENCES v2_voice.callback_333_06_live_commission(cohort_id),
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    nonce uuid NOT NULL,
    acquisition_token uuid NOT NULL UNIQUE,
    plan_digest bytea NOT NULL CHECK (octet_length(plan_digest)=32),
    ready_at timestamptz NOT NULL,
    ready_until timestamptz NOT NULL,
    ready_digest bytea NOT NULL CHECK (octet_length(ready_digest)=32),
    UNIQUE (tenant_id,attempt_id)
);
ALTER TABLE v2_voice.callback_333_06_live_commission ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_06_live_commission FORCE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_06_live_intake ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_06_live_intake FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_333_06_live_commission,v2_voice.callback_333_06_live_intake FROM PUBLIC;
CREATE FUNCTION v2_voice.keep_callback_333_06_live_records() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $immutable$
BEGIN
    RAISE EXCEPTION 'The 06 commissioning and intake records are immutable';
END;
$immutable$;
REVOKE ALL ON FUNCTION v2_voice.keep_callback_333_06_live_records() FROM PUBLIC;
CREATE TRIGGER keep_live_commission BEFORE UPDATE OR DELETE OR TRUNCATE ON v2_voice.callback_333_06_live_commission
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.keep_callback_333_06_live_records();
CREATE TRIGGER keep_live_intake BEFORE UPDATE OR DELETE OR TRUNCATE ON v2_voice.callback_333_06_live_intake
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.keep_callback_333_06_live_records();

CREATE FUNCTION v2_voice.callback_333_06_live_target() RETURNS boolean
LANGUAGE sql STABLE SECURITY INVOKER SET search_path TO pg_catalog,pg_temp AS $scope$
    SELECT session_user='v2_bootstrap' AND current_user='v2_bootstrap' AND current_database()='poutine_v2'
      AND inet_server_addr() IS NULL AND (SELECT system_identifier FROM pg_control_system())=__SYSTEM__
      AND (SELECT oid FROM pg_database WHERE datname=current_database())=__OID__
$scope$;
CREATE FUNCTION v2_voice.callback_333_06_live_owned(p_tenant uuid,p_attempt uuid,p_runtime uuid,p_nonce uuid,p_acquisition uuid)
RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER SET search_path TO pg_catalog,pg_temp AS $scope$
    SELECT v2_voice.callback_333_06_live_target() AND EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake i
        WHERE (i.tenant_id,i.attempt_id,i.runtime_id,i.nonce,i.acquisition_token)=(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition))
$scope$;
REVOKE ALL ON FUNCTION v2_voice.callback_333_06_live_target(),v2_voice.callback_333_06_live_owned(uuid,uuid,uuid,uuid,uuid) FROM PUBLIC;

__REVIEWED_KERNEL__

CREATE FUNCTION v2_voice.acquire_callback_333_06_live_actors(p_cohort uuid,p_tenant uuid,p_attempt uuid,p_runtime uuid,
    p_nonce uuid,p_acquisition uuid,p_forward timestamptz,p_ready timestamptz,p_deadline timestamptz,p_capture timestamptz,p_apply timestamptz,
    p_station_leaf bytea,p_recipient_leaf bytea,p_apply_leaf bytea,p_station_scram text,p_recipient_scram text,p_apply_scram text,p_plan_digest bytea)
RETURNS boolean LANGUAGE plpgsql SECURITY INVOKER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' AS $acquire$
DECLARE
    ready record;
    instant timestamptz;
BEGIN
    IF NOT v2_voice.callback_333_06_live_target() OR p_tenant IS NULL OR p_nonce IS NULL OR p_acquisition IS NULL
       OR current_setting('transaction_isolation')<>'read committed' THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    instant:=clock_timestamp();
    SELECT l.ready_at,l.ready_until,l.claim_proof_digest INTO ready
    FROM v2_voice.callback_333_06_live_commission c
    JOIN v2_voice.callback_local_station_operator_plans op ON (op.tenant_id,op.station_generation,op.plan_digest)=(c.tenant_id,c.generation,p_plan_digest)
    JOIN v2_voice.callback_local_station_native_arms arm ON (arm.tenant_id,arm.station_generation,arm.attempt_id,arm.runtime_id,arm.deadline)
      =(c.tenant_id,c.generation,p_attempt,c.runtime_id,p_deadline)
    JOIN v2_voice.callback_enrollment_qa_authority a ON (a.tenant_id,a.station_generation,a.binding,a.queue_id,a.voice_pod,a.switch_core)
      =(c.tenant_id,c.generation,c.binding,c.queue_id,c.voice_pod,c.core)
    JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot)
      =(arm.tenant_id,arm.attempt_id,arm.runtime_id,a.adapter_boot)
    WHERE (c.cohort_id,c.tenant_id,c.runtime_id,c.leaves)=(p_cohort,p_tenant,p_runtime,ARRAY[p_station_leaf,p_recipient_leaf,p_apply_leaf])
      AND c.not_before<=instant AND p_apply<=c.not_after AND instant<p_forward
      AND l.enabled AND l.claim_proof_digest IS NOT NULL AND l.ready_at<=instant AND l.ready_until=p_ready
      AND l.ready_at+interval '5 seconds'=p_ready AND p_ready<p_deadline AND p_forward<=p_ready-interval '2350ms'
      AND NOT EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake)
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims k WHERE (k.tenant_id,k.attempt_id)=(arm.tenant_id,arm.attempt_id));
    IF NOT FOUND THEN RETURN false; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_333_06_live_intake VALUES
          (p_cohort,p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition,p_plan_digest,ready.ready_at,ready.ready_until,ready.claim_proof_digest);
        IF NOT v2_voice.callback_333_06_live_kernel_acquire(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition,
            p_forward,p_ready,p_deadline,p_capture,p_apply,p_station_leaf,p_recipient_leaf,p_apply_leaf,p_station_scram,p_recipient_scram,p_apply_scram) THEN
            RAISE EXCEPTION '06 kernel refused acquisition' USING ERRCODE='P1060';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1060' THEN RETURN false;
    END;
    RETURN true;
END;
$acquire$;

CREATE FUNCTION v2_voice.read_callback_333_06_live_ownership(p_cohort uuid,p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS TABLE(tenant uuid,attempt uuid,runtime uuid,nonce uuid,acquisition_token uuid,closed_at timestamptz)
LANGUAGE sql STABLE SECURITY INVOKER SET search_path TO pg_catalog,pg_temp AS $read$
    SELECT o.tenant_id,o.attempt_id,o.runtime_id,o.nonce,o.acquisition_token,o.closed_at
    FROM v2_voice.callback_333_06_live_intake i JOIN v2_voice.callback_local_no_answer_actor_ownership o
      ON (o.tenant_id,o.attempt_id,o.runtime_id,o.nonce,o.acquisition_token)=(i.tenant_id,i.attempt_id,i.runtime_id,i.nonce,i.acquisition_token)
    WHERE v2_voice.callback_333_06_live_target() AND (i.cohort_id,i.tenant_id,i.attempt_id,i.runtime_id)=(p_cohort,p_tenant,p_attempt,p_runtime)
$read$;

CREATE FUNCTION v2_voice.close_callback_333_06_live_actors(p_cohort uuid,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_nonce uuid,p_acquisition uuid)
RETURNS boolean LANGUAGE plpgsql SECURITY INVOKER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' AS $close$
BEGIN
    IF NOT v2_voice.callback_333_06_live_target() OR NOT EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake i
        WHERE (i.cohort_id,i.tenant_id,i.attempt_id,i.runtime_id,i.nonce,i.acquisition_token)=(p_cohort,p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition))
        THEN RETURN false; END IF;
    RETURN v2_voice.callback_333_06_live_kernel_close(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition);
END;
$close$;
REVOKE ALL ON FUNCTION v2_voice.acquire_callback_333_06_live_actors(uuid,uuid,uuid,uuid,uuid,uuid,timestamptz,timestamptz,timestamptz,
    timestamptz,timestamptz,bytea,bytea,bytea,text,text,text,bytea),v2_voice.read_callback_333_06_live_ownership(uuid,uuid,uuid,uuid),
    v2_voice.close_callback_333_06_live_actors(uuid,uuid,uuid,uuid,uuid,uuid) FROM PUBLIC;

__EXACT_COMMISSION__
COMMIT;
