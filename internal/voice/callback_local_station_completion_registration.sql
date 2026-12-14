-- Apply in a transaction after the Station delivery registration and sealed receiver catalogs.
-- The installer substitutes the exact target system identifier and database OID.
DO $target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_catalog.pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_database
            WHERE datname=current_database() AND oid='__OPERATOR_DATABASE_OID__'::oid)
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE (version,wrapper_sha256,inputs_sha256)=(1,
            '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
            '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
        OR to_regprocedure('v2_voice.register_local_callback_station_delivery(jsonb,jsonb)') IS NULL
        OR to_regprocedure('v2_voice.callback_local_end_receiver_ready(text,text)') IS NULL
        OR to_regprocedure('v2_voice.callback_local_terminal_receiver_ready(text,text)') IS NULL THEN
        RAISE EXCEPTION 'Station completion registration requires its installed catalogs';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(332033) OR NOT pg_catalog.pg_try_advisory_xact_lock(332040) THEN
        RAISE EXCEPTION 'Station completion registration migration is busy' USING ERRCODE='55P03';
    END IF;
END;
$target$;

CREATE OR REPLACE FUNCTION v2_voice.register_local_callback_station_completion(p_plan jsonb,p_inputs jsonb)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY INVOKER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $register$
DECLARE
    uuid_pattern constant text := '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$';
    digest_keys constant text[] := ARRAY['brokerLeaf','brokerPublicKey','endLeaf','terminalReportLeaf','terminalWrapLeaf'];
    broker_role constant oid := 'v2_callback_connected_broker_local'::regrole::oid;
    end_role constant oid := 'v2_callback_physical_end_worker_local'::regrole::oid;
    report_role constant oid := 'v2_callback_physical_terminal_report_runtime_local'::regrole::oid;
    wrap_role constant oid := 'v2_callback_physical_terminal_wrap_runtime_local'::regrole::oid;
    tenant uuid;
    generation uuid;
    broker_request uuid;
    scope record;
    credentials record;
    enrollment v2_voice.callback_physical_connected_enrollments;
    broker v2_voice.callback_connected_broker_workers;
    end_worker v2_voice.callback_physical_end_pilot_workers;
    reporter v2_voice.callback_physical_terminal_pilot_registry;
    wrapper v2_voice.callback_physical_terminal_pilot_registry;
    sampled_now timestamptz;
    capture_until timestamptz;
    terminal_until timestamptz;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed'
        OR (SELECT system_identifier::text FROM pg_catalog.pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_database
            WHERE datname=current_database() AND oid='__OPERATOR_DATABASE_OID__'::oid)
        OR jsonb_typeof(p_plan) IS DISTINCT FROM 'object' OR octet_length(p_plan::text)>4096
        OR coalesce(p_plan->>'tenant','') !~ uuid_pattern OR coalesce(p_plan->>'generation','') !~ uuid_pattern
        OR jsonb_typeof(p_inputs) IS DISTINCT FROM 'object' OR octet_length(p_inputs::text)>1024 THEN RETURN NULL; END IF;
    IF NOT p_inputs ?& (digest_keys || ARRAY['brokerRequest']) OR p_inputs - (digest_keys || ARRAY['brokerRequest'])<>'{}'::jsonb
        OR jsonb_typeof(p_inputs->'brokerRequest')<>'string' OR p_inputs->>'brokerRequest' !~ uuid_pattern
        OR p_inputs->>'brokerRequest'='00000000-0000-0000-0000-000000000000'
        OR p_inputs->>'brokerRequest' IN (p_plan->>'reserveRequest',p_plan->>'prepareRequest',p_plan->>'nativeRequest',p_plan->>'adapterGrant')
        OR EXISTS (SELECT FROM unnest(digest_keys) AS k(key)
            WHERE jsonb_typeof(p_inputs->k.key)<>'string' OR p_inputs->>k.key !~ '^[0-9a-f]{64}$'
            OR p_inputs->>k.key=repeat('0',64) OR p_inputs->>k.key IN (p_plan->>'launcherLeaf',p_plan->>'adapterLeaf',
                p_plan->>'claimLeaf',p_plan->>'witnessLeaf',p_plan->>'tokenDigest',p_plan->>'sessionFingerprint'))
        OR (SELECT count(DISTINCT p_inputs->>k.key) FROM unnest(digest_keys) AS k(key))<>cardinality(digest_keys)
        THEN RETURN NULL; END IF;

    tenant := (p_plan->>'tenant')::uuid;
    generation := (p_plan->>'generation')::uuid;
    broker_request := (p_inputs->>'brokerRequest')::uuid;
    PERFORM pg_advisory_xact_lock(hashtextextended(tenant::text,963634));
    PERFORM set_config('app.current_tenant',tenant::text,true);

    -- Enroll before pickup projection. Its existing trigger is the only lease mint.
    -- The owner scope only returns a current session with a live, already-Ready Browser peer.
    SELECT g.attempt_id,g.runtime_id,g.original_deadline,owner.ready_until,b.not_before
    INTO scope
    FROM v2_voice.callback_local_station_operator_plans op
    JOIN v2_voice.callback_local_station_native_arms arm USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_receipts receipt USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_custody_execution_grants g USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_recipient_eligibility_preparations e USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_custody_preparations q USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_physical_park_proof_preparations p USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_physical_bridge_grant_preparations b USING (tenant_id,attempt_id,runtime_id)
    JOIN LATERAL v2_voice.callback_physical_park_owner_scope(g.tenant_id,g.attempt_id,g.runtime_id,
        e.bound_epoch,e.browser_request_id,e.browser_revision) owner ON true
    WHERE (op.tenant_id,op.station_generation,op.plan_digest)=(tenant,generation,sha256(convert_to(p_plan::text,'UTF8')))
        AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after
        AND (receipt.switch_core,receipt.adapter_boot,receipt.observation_id)=(e.switch_core,e.adapter_boot,e.observation_id)
        AND (p.switch_core,p.adapter_boot,p.station_leg,p.recipient_leg,p.bound_epoch)
           =(g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,e.bound_epoch)
        AND (q.recipient_id,q.request_id,q.readiness_nonce,q.readiness_digest,q.challenge)
           =(g.recipient_leg,g.request_id,g.readiness_nonce,g.readiness_digest,e.challenge)
        AND (arm.deadline,receipt.deadline,e.not_after,q.not_after,p.not_after,b.not_after,owner.deadline)
           =(g.original_deadline,g.original_deadline,g.original_deadline,g.original_deadline,g.original_deadline,g.original_deadline,g.original_deadline)
        AND p.enabled AND b.enabled AND e.enabled AND q.enabled AND q.proof_source='physical-admission-v1'
        AND p.not_before=b.not_before AND g.granted_at<=b.not_before AND owner.ready_until<g.original_deadline
        AND broker_request NOT IN (g.attempt_id,g.request_id,g.station_leg,g.recipient_leg,g.readiness_nonce,e.challenge,
            e.browser_request_id,b.request_id)
        AND NOT EXISTS (SELECT FROM unnest(digest_keys) AS k(key) WHERE decode(p_inputs->>k.key,'hex') IN
            (q.readiness_digest,q.witness_leaf_fingerprint,q.transfer_leaf_fingerprint,e.witness_leaf_fingerprint,
             e.control_leaf_fingerprint,p.proof_leaf_fingerprint,p.native_public_key,b.grant_leaf_fingerprint))
        AND (SELECT count(*) FROM v2_voice.callback_physical_pickup_registry lane
            WHERE (lane.tenant_id,lane.attempt_id,lane.runtime_id,lane.not_before,lane.not_after)
                 =(g.tenant_id,g.attempt_id,g.runtime_id,b.not_before,g.original_deadline)
                AND lane.enabled AND lane.source_id<>broker_request
                AND NOT EXISTS (SELECT FROM unnest(digest_keys) AS k(key) WHERE decode(p_inputs->>k.key,'hex')=lane.leaf_fingerprint))=4
    FOR SHARE OF a,e,q,p,b;
    IF NOT FOUND THEN RETURN NULL; END IF;

    sampled_now := clock_timestamp();
    IF sampled_now<scope.not_before OR sampled_now>=scope.ready_until THEN RETURN NULL; END IF;
    capture_until := scope.original_deadline+interval '20 seconds';
    terminal_until := capture_until+interval '30 seconds';
    SELECT decode(p_inputs->>'brokerLeaf','hex') AS broker_leaf,decode(p_inputs->>'brokerPublicKey','hex') AS broker_public_key,
        decode(p_inputs->>'endLeaf','hex') AS end_leaf,decode(p_inputs->>'terminalReportLeaf','hex') AS report_leaf,
        decode(p_inputs->>'terminalWrapLeaf','hex') AS wrap_leaf INTO credentials;

    SELECT e.* INTO enrollment FROM v2_voice.callback_physical_connected_enrollments e
    WHERE (e.tenant_id,e.attempt_id)=(tenant,scope.attempt_id);
    SELECT w.* INTO broker FROM v2_voice.callback_connected_broker_workers w
    WHERE (w.tenant_id,w.attempt_id)=(tenant,scope.attempt_id);
    SELECT w.* INTO end_worker FROM v2_voice.callback_physical_end_pilot_workers w
    WHERE (w.tenant_id,w.attempt_id,w.runtime_id,w.role_oid)=(tenant,scope.attempt_id,scope.runtime_id,end_role);
    SELECT w.* INTO reporter FROM v2_voice.callback_physical_terminal_pilot_registry w
    WHERE (w.tenant_id,w.attempt_id,w.purpose)=(tenant,scope.attempt_id,'report');
    SELECT w.* INTO wrapper FROM v2_voice.callback_physical_terminal_pilot_registry w
    WHERE (w.tenant_id,w.attempt_id,w.purpose)=(tenant,scope.attempt_id,'wrap');
    IF num_nonnulls(enrollment.tenant_id,broker.tenant_id,end_worker.tenant_id,reporter.tenant_id,wrapper.tenant_id)>0 THEN
        IF enrollment.enabled AND enrollment.connected_limit=scope.original_deadline
            AND (broker.runtime_id,broker.request_id,broker.role_oid,broker.leaf,broker.public_key,broker.not_after)
               =(scope.runtime_id,broker_request,broker_role,credentials.broker_leaf,credentials.broker_public_key,scope.original_deadline)
            AND end_worker.enabled AND end_worker.connected_enabled AND end_worker.leaf_fingerprint=credentials.end_leaf
            AND end_worker.not_after=scope.original_deadline AND reporter.not_before=end_worker.not_before
            AND wrapper.not_before=end_worker.not_before
            AND (reporter.runtime_id,reporter.role_oid,reporter.leaf_fingerprint,reporter.enabled,reporter.capture_until,reporter.not_after)
               =(scope.runtime_id,report_role,credentials.report_leaf,true,capture_until,terminal_until)
            AND (wrapper.runtime_id,wrapper.role_oid,wrapper.leaf_fingerprint,wrapper.enabled,wrapper.not_after)
               =(scope.runtime_id,wrap_role,credentials.wrap_leaf,true,terminal_until)
            AND wrapper.capture_until IS NULL AND clock_timestamp()<scope.ready_until THEN RETURN 'replayed'; END IF;
        RETURN NULL;
    END IF;

    -- A pickup already committed without this enrollment cannot mint a new lease on replay.
    IF EXISTS (SELECT FROM v2_voice.callback_physical_pickups p WHERE (p.tenant_id,p.attempt_id)=(tenant,scope.attempt_id))
        OR EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_workers w WHERE (w.tenant_id,w.attempt_id)=(tenant,scope.attempt_id))
        OR clock_timestamp()>=scope.ready_until THEN RETURN NULL; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_physical_connected_enrollments (tenant_id,attempt_id,enabled,connected_limit)
        VALUES (tenant,scope.attempt_id,true,scope.original_deadline);
        INSERT INTO v2_voice.callback_connected_broker_workers (tenant_id,attempt_id,runtime_id,request_id,role_oid,leaf,public_key,not_after)
        VALUES (tenant,scope.attempt_id,scope.runtime_id,broker_request,broker_role,credentials.broker_leaf,
            credentials.broker_public_key,scope.original_deadline);
        INSERT INTO v2_voice.callback_physical_end_pilot_workers
            (role_oid,tenant_id,attempt_id,runtime_id,leaf_fingerprint,enabled,connected_enabled,not_before,not_after)
        VALUES (end_role,tenant,scope.attempt_id,scope.runtime_id,credentials.end_leaf,true,true,sampled_now,scope.original_deadline);
        INSERT INTO v2_voice.callback_physical_terminal_pilot_registry
            (tenant_id,attempt_id,runtime_id,purpose,role_oid,leaf_fingerprint,enabled,not_before,not_after,capture_until)
        VALUES (tenant,scope.attempt_id,scope.runtime_id,'report',report_role,credentials.report_leaf,true,sampled_now,terminal_until,capture_until),
               (tenant,scope.attempt_id,scope.runtime_id,'wrap',wrap_role,credentials.wrap_leaf,true,sampled_now,terminal_until,NULL);
        IF clock_timestamp()>=scope.ready_until THEN RAISE SQLSTATE 'P1055'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1055' OR unique_violation THEN RETURN NULL;
    END;
    RETURN 'registered';
END;
$register$;

ALTER FUNCTION v2_voice.register_local_callback_station_completion(jsonb,jsonb) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.register_local_callback_station_completion(jsonb,jsonb) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.register_local_callback_station_completion(jsonb,jsonb) TO v2_bootstrap;
