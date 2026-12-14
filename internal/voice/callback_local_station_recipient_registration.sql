-- Apply in a transaction after the sealed recipient/custody and Station operator catalogs.
-- The installer substitutes the exact target system identifier and database OID.
DO $target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_catalog.pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_database
            WHERE datname=current_database() AND oid='__OPERATOR_DATABASE_OID__'::oid)
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_recipient_custody_install WHERE
            (version,wrapper_sha256,recipient_sha256,custody_sha256)=(1,
             '2ccf6b50225fb870a0dce4d12084190afe1834fbfd2c12d61272484947a68170',
             'ac7f36c7c1f99b7702062d1d44d0085569dc7809137516fe5dd1fb0610026d1c',
             'bfecc05c52f9e01b32b69dc62efcf03014a1913eb5877083643670aa7479ba65'))
        OR to_regprocedure('v2_voice.arm_local_callback_station_operator_plan(jsonb)') IS NULL THEN
        RAISE EXCEPTION 'Station recipient registration requires its installed catalogs';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(332033) OR NOT pg_catalog.pg_try_advisory_xact_lock(332040) THEN
        RAISE EXCEPTION 'Station recipient registration migration is busy' USING ERRCODE='55P03';
    END IF;
END;
$target$;

CREATE OR REPLACE FUNCTION v2_voice.register_local_callback_station_recipient(p_plan jsonb,p_inputs jsonb)
RETURNS TABLE(outcome text,custody_plan text) LANGUAGE plpgsql VOLATILE SECURITY INVOKER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $register$
DECLARE
    uuid_pattern constant text := '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$';
    uuid_keys constant text[] := ARRAY['challenge','recipient','request','readinessNonce'];
    digest_keys constant text[] := ARRAY['checkpointLeaf','eligibilityLeaf','custodyWitnessLeaf','physicalTransferLeaf','readinessDigest'];
    tenant uuid;
    generation uuid;
    scope record;
    config record;
    prior_recipient v2_voice.callback_recipient_eligibility_preparations;
    prior_custody v2_voice.callback_custody_preparations;
    witness_role constant oid := 'v2_callback_physical_custody_witness'::regrole::oid;
    transfer_role constant oid := 'v2_callback_physical_custody_transfer'::regrole::oid;
    sampled_now timestamptz;
    plan_clock timestamptz;
    clock_strings text[] := ARRAY[]::text[];
    plan_body text;
    plan_digest bytea;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed'
        OR (SELECT system_identifier::text FROM pg_catalog.pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_database
            WHERE datname=current_database() AND oid='__OPERATOR_DATABASE_OID__'::oid)
        OR jsonb_typeof(p_plan) IS DISTINCT FROM 'object' OR octet_length(p_plan::text)>4096
        OR coalesce(p_plan->>'tenant','') !~ uuid_pattern OR coalesce(p_plan->>'generation','') !~ uuid_pattern
        OR jsonb_typeof(p_inputs) IS DISTINCT FROM 'object' OR octet_length(p_inputs::text)>1024 THEN RETURN; END IF;
    IF NOT p_inputs ?& (uuid_keys || digest_keys) OR p_inputs - (uuid_keys || digest_keys)<>'{}'::jsonb
        OR EXISTS (SELECT FROM unnest(uuid_keys) AS k(key)
            WHERE jsonb_typeof(p_inputs->k.key)<>'string' OR p_inputs->>k.key !~ uuid_pattern
            OR p_inputs->>k.key='00000000-0000-0000-0000-000000000000'
            OR p_inputs->>k.key IN (p_plan->>'reserveRequest',p_plan->>'prepareRequest',p_plan->>'nativeRequest',p_plan->>'adapterGrant'))
        OR EXISTS (SELECT FROM unnest(digest_keys) AS k(key)
            WHERE jsonb_typeof(p_inputs->k.key)<>'string' OR p_inputs->>k.key !~ '^[0-9a-f]{64}$'
            OR p_inputs->>k.key=repeat('0',64) OR p_inputs->>k.key IN (p_plan->>'launcherLeaf',p_plan->>'adapterLeaf',
                p_plan->>'claimLeaf',p_plan->>'witnessLeaf',p_plan->>'tokenDigest',p_plan->>'sessionFingerprint'))
        OR (SELECT count(DISTINCT p_inputs->>k.key) FROM unnest(uuid_keys || digest_keys) AS k(key))
           <>cardinality(uuid_keys || digest_keys) THEN RETURN; END IF;

    tenant := (p_plan->>'tenant')::uuid;
    generation := (p_plan->>'generation')::uuid;
    PERFORM pg_advisory_xact_lock(hashtextextended(tenant::text,963634));
    PERFORM set_config('app.current_tenant',tenant::text,true);

    -- The immutable operator receipt matches the whole signed plan. The live Browser
    -- scope rechecks the exact call, task, active owner, and bound link after arming.
    SELECT arm.attempt_id,arm.runtime_id,arm.deadline,arm.armed_at,e.switch_core,e.adapter_boot,e.observation_id,
           l.browser_request_id,l.browser_revision,l.bound_epoch,live.claim_issued_at,r.agent_id,r.session_hash
    INTO scope
    FROM v2_voice.callback_local_station_operator_plans op
    JOIN v2_voice.callback_local_station_native_arms arm USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN LATERAL v2_voice.callback_browser_station_link_current(l.tenant_id,l.attempt_id,l.runtime_id,l.bound_epoch) live ON true
    WHERE (op.tenant_id,op.station_generation,op.plan_digest)=(tenant,generation,sha256(convert_to(p_plan::text,'UTF8')))
        AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after
        AND (e.binding,e.queue_id,e.observation_id,e.voice_pod,e.switch_core,e.adapter_boot)
           =(a.binding,a.queue_id,a.observation_id,a.voice_pod,a.switch_core,a.adapter_boot)
        AND (live.binding,live.queue_id,live.interaction_id,live.agent_id,live.session_hash)
           =(r.binding,r.queue_id,r.interaction_id,r.agent_id,r.session_hash)
        AND (live.browser_request_id,live.browser_revision,live.deadline)
           =(l.browser_request_id,l.browser_revision,arm.deadline)
        AND (e.interaction_id,e.agent_id,e.session_hash,e.deadline)
           =(r.interaction_id,r.agent_id,r.session_hash,r.deadline)
        AND r.deadline=arm.deadline AND arm.deadline<=a.not_after AND l.bound_epoch>0
        AND a.claim_leaf=arm.claim_leaf AND a.witness_leaf=arm.witness_leaf
        AND e.session_hash=decode(p_plan->>'sessionFingerprint','hex')
    FOR SHARE OF a,e,r,l;
    IF NOT FOUND OR v2_identity.lock_agent_session(tenant,scope.agent_id,scope.session_hash) IS NOT TRUE
        OR clock_timestamp()>=scope.deadline THEN RETURN; END IF;

    SELECT (p_inputs->>'challenge')::uuid AS challenge,(p_inputs->>'recipient')::uuid AS recipient,
        (p_inputs->>'request')::uuid AS request,(p_inputs->>'readinessNonce')::uuid AS readiness_nonce,
        decode(p_inputs->>'checkpointLeaf','hex') AS checkpoint_leaf,decode(p_inputs->>'eligibilityLeaf','hex') AS eligibility_leaf,
        decode(p_inputs->>'custodyWitnessLeaf','hex') AS witness_leaf,decode(p_inputs->>'physicalTransferLeaf','hex') AS transfer_leaf,
        decode(p_inputs->>'readinessDigest','hex') AS readiness_digest INTO config;
    IF scope.attempt_id IN (config.challenge,config.recipient,config.request,config.readiness_nonce)
        OR scope.browser_request_id IN (config.challenge,config.recipient,config.request,config.readiness_nonce) THEN RETURN; END IF;

    -- Produce the custody worker's canonical wire bytes from the reservation clock.
    -- Capture can outlive setup, but neither authorization can exceed setup.
    FOREACH plan_clock IN ARRAY ARRAY[scope.deadline,scope.deadline+interval '20 seconds'] LOOP
        clock_strings := array_append(clock_strings,to_char(plan_clock AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
            coalesce('.' || nullif(rtrim(to_char(plan_clock AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z');
    END LOOP;
    plan_body := regexp_replace(json_build_object('tenant',tenant,'attempt',scope.attempt_id,'runtime',scope.runtime_id,
        'core',scope.switch_core,'generation',scope.adapter_boot,'recipient',config.recipient,'deadline',clock_strings[1],
        'captureUntil',clock_strings[2])::text,'[[:space:]]','','g');
    plan_digest := sha256(convert_to(plan_body,'UTF8'));

    SELECT p.* INTO prior_recipient FROM v2_voice.callback_recipient_eligibility_preparations p
    WHERE (p.tenant_id,p.attempt_id)=(tenant,scope.attempt_id);
    SELECT p.* INTO prior_custody FROM v2_voice.callback_custody_preparations p
    WHERE (p.tenant_id,p.attempt_id)=(tenant,scope.attempt_id);
    IF prior_recipient.tenant_id IS NOT NULL OR prior_custody.tenant_id IS NOT NULL THEN
        IF prior_recipient.enabled AND prior_custody.enabled AND clock_timestamp()<scope.deadline
            AND (prior_recipient.runtime_id,prior_recipient.switch_core,prior_recipient.adapter_boot,prior_recipient.observation_id,
                 prior_recipient.browser_request_id,prior_recipient.browser_revision,prior_recipient.bound_epoch)
               =(scope.runtime_id,scope.switch_core,scope.adapter_boot,scope.observation_id,
                 scope.browser_request_id,scope.browser_revision,scope.bound_epoch)
            AND (prior_recipient.challenge,prior_recipient.recipient_id,prior_recipient.request_id,
                 prior_recipient.witness_leaf_fingerprint,prior_recipient.control_leaf_fingerprint,prior_recipient.not_after)
               =(config.challenge,config.recipient,config.request,config.checkpoint_leaf,config.eligibility_leaf,scope.deadline)
            AND (prior_custody.runtime_id,prior_custody.challenge,prior_custody.recipient_id,prior_custody.request_id,
                 prior_custody.witness_leaf_fingerprint,prior_custody.transfer_leaf_fingerprint,prior_custody.witness_role_oid,
                 prior_custody.transfer_role_oid,prior_custody.proof_source,prior_custody.plan_digest,prior_custody.readiness_nonce,
                 prior_custody.readiness_digest,prior_custody.not_before,prior_custody.not_after)
               =(scope.runtime_id,config.challenge,config.recipient,config.request,config.witness_leaf,config.transfer_leaf,witness_role,
                 transfer_role,'physical-admission-v1',plan_digest,config.readiness_nonce,config.readiness_digest,
                 prior_recipient.not_before,scope.deadline) THEN
            RETURN QUERY SELECT 'replayed'::text,plan_body;
        END IF;
        RETURN;
    END IF;

    sampled_now := clock_timestamp();
    IF scope.claim_issued_at IS NOT NULL OR sampled_now<scope.armed_at OR sampled_now>=scope.deadline THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_recipient_eligibility_preparations
            (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,browser_request_id,browser_revision,
             bound_epoch,challenge,recipient_id,request_id,witness_leaf_fingerprint,control_leaf_fingerprint,enabled,not_before,not_after)
        VALUES (tenant,scope.attempt_id,scope.runtime_id,scope.switch_core,scope.adapter_boot,scope.observation_id,
            scope.browser_request_id,scope.browser_revision,scope.bound_epoch,config.challenge,config.recipient,config.request,
            config.checkpoint_leaf,config.eligibility_leaf,true,sampled_now,scope.deadline);
        INSERT INTO v2_voice.callback_custody_preparations
            (tenant_id,attempt_id,runtime_id,request_id,recipient_id,plan_digest,challenge,witness_leaf_fingerprint,
             transfer_leaf_fingerprint,witness_role_oid,transfer_role_oid,proof_source,readiness_nonce,readiness_digest,
             enabled,not_before,not_after)
        VALUES (tenant,scope.attempt_id,scope.runtime_id,config.request,config.recipient,plan_digest,config.challenge,
            config.witness_leaf,config.transfer_leaf,witness_role,transfer_role,'physical-admission-v1',config.readiness_nonce,
            config.readiness_digest,true,sampled_now,scope.deadline);
        IF clock_timestamp()>=scope.deadline OR v2_identity.lock_agent_session(tenant,scope.agent_id,scope.session_hash) IS NOT TRUE THEN
            RAISE SQLSTATE 'P1053';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1053' OR unique_violation THEN RETURN;
    END;
    RETURN QUERY SELECT 'registered'::text,plan_body;
END;
$register$;

ALTER FUNCTION v2_voice.register_local_callback_station_recipient(jsonb,jsonb) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.register_local_callback_station_recipient(jsonb,jsonb) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.register_local_callback_station_recipient(jsonb,jsonb) TO v2_bootstrap;
