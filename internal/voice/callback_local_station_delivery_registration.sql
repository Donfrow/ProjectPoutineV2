-- Apply in a transaction after the Station recipient registration and sealed delivery catalogs.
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
        OR to_regprocedure('v2_voice.register_local_callback_station_recipient(jsonb,jsonb)') IS NULL
        OR to_regprocedure('v2_voice.callback_local_park_receiver_ready()') IS NULL
        OR to_regprocedure('v2_voice.callback_local_physical_delivery_receiver_ready()') IS NULL THEN
        RAISE EXCEPTION 'Station delivery registration requires its installed catalogs';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(332033) OR NOT pg_catalog.pg_try_advisory_xact_lock(332040) THEN
        RAISE EXCEPTION 'Station delivery registration migration is busy' USING ERRCODE='55P03';
    END IF;
END;
$target$;

CREATE OR REPLACE FUNCTION v2_voice.register_local_callback_station_delivery(p_plan jsonb,p_inputs jsonb)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY INVOKER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $register$
DECLARE
    uuid_pattern constant text := '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$';
    uuid_keys constant text[] := ARRAY['bridgeRequest','pickupNativeSource','pickupStationSource','pickupRecipientSource','pickupProjectSource'];
    digest_keys constant text[] := ARRAY['parkLeaf','bridgeLeaf','nativePublicKey','pickupNativeLeaf','pickupStationLeaf',
        'pickupRecipientLeaf','pickupProjectLeaf'];
    park_role constant oid := 'v2_callback_physical_park_proof_runtime_local'::regrole::oid;
    bridge_role constant oid := 'v2_callback_physical_bridge_grant_runtime_local'::regrole::oid;
    pickup_roles constant text[] := ARRAY['v2_callback_pickup_native_witness_local','v2_callback_pickup_station_media_local',
        'v2_callback_pickup_recipient_media_local','v2_callback_pickup_physical_runtime_local'];
    pickup_kinds constant text[] := ARRAY['native_bridge','station_media','recipient_media','project'];
    pickup_source_keys constant text[] := ARRAY['pickupNativeSource','pickupStationSource','pickupRecipientSource','pickupProjectSource'];
    pickup_leaf_keys constant text[] := ARRAY['pickupNativeLeaf','pickupStationLeaf','pickupRecipientLeaf','pickupProjectLeaf'];
    tenant uuid;
    generation uuid;
    scope record;
    expected_park v2_voice.callback_physical_park_proof_preparations;
    expected_bridge v2_voice.callback_physical_bridge_grant_preparations;
    existing_park v2_voice.callback_physical_park_proof_preparations;
    existing_bridge v2_voice.callback_physical_bridge_grant_preparations;
    pickup_count integer;
    first_until timestamptz;
    cutoff timestamptz;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed'
        OR (SELECT system_identifier::text FROM pg_catalog.pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_database
            WHERE datname=current_database() AND oid='__OPERATOR_DATABASE_OID__'::oid)
        OR jsonb_typeof(p_plan) IS DISTINCT FROM 'object' OR octet_length(p_plan::text)>4096
        OR coalesce(p_plan->>'tenant','') !~ uuid_pattern OR coalesce(p_plan->>'generation','') !~ uuid_pattern
        OR jsonb_typeof(p_inputs) IS DISTINCT FROM 'object' OR octet_length(p_inputs::text)>1536 THEN RETURN NULL; END IF;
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
            <>cardinality(uuid_keys || digest_keys) THEN RETURN NULL; END IF;

    tenant := (p_plan->>'tenant')::uuid;
    generation := (p_plan->>'generation')::uuid;
    PERFORM pg_advisory_xact_lock(hashtextextended(tenant::text,963634));
    PERFORM set_config('app.current_tenant',tenant::text,true);

    -- Scope and clocks come from the immutable Station arm and the committed V4 grant.
    -- Runner inputs identify worker keys and never supply call legs or deadlines.
    SELECT g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,g.granted_at,
        g.original_deadline,g.execute_until,e.bound_epoch
    INTO scope
    FROM v2_voice.callback_local_station_operator_plans op
    JOIN v2_voice.callback_local_station_native_arms arm USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_receipts receipt USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_custody_execution_grants g USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_recipient_eligibility_preparations e USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_custody_preparations q USING (tenant_id,attempt_id,runtime_id)
    WHERE (op.tenant_id,op.station_generation,op.plan_digest)=(tenant,generation,sha256(convert_to(p_plan::text,'UTF8')))
        AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after
        AND (e.switch_core,e.adapter_boot,e.observation_id)=(receipt.switch_core,receipt.adapter_boot,receipt.observation_id)
        AND (e.switch_core,e.adapter_boot,e.recipient_id,e.request_id)=(g.switch_core,g.adapter_boot,g.recipient_leg,g.request_id)
        AND (q.recipient_id,q.request_id,q.readiness_nonce,q.readiness_digest,q.challenge)
           =(g.recipient_leg,g.request_id,g.readiness_nonce,g.readiness_digest,e.challenge)
        AND (arm.deadline,receipt.deadline,e.not_after,q.not_after)
           =(g.original_deadline,g.original_deadline,g.original_deadline,g.original_deadline)
        AND e.enabled AND q.enabled AND q.proof_source='physical-admission-v1' AND e.bound_epoch>0
        AND e.not_before=q.not_before AND g.granted_at>=e.not_before AND g.granted_at>=arm.armed_at
        AND NOT EXISTS (SELECT FROM unnest(uuid_keys) AS k(key) WHERE (p_inputs->>k.key)::uuid IN
            (g.attempt_id,g.request_id,g.station_leg,g.recipient_leg,g.readiness_nonce,e.challenge,e.browser_request_id))
        AND NOT EXISTS (SELECT FROM unnest(digest_keys) AS k(key) WHERE decode(p_inputs->>k.key,'hex') IN
            (q.readiness_digest,q.witness_leaf_fingerprint,q.transfer_leaf_fingerprint,e.witness_leaf_fingerprint,e.control_leaf_fingerprint))
    FOR SHARE OF a,e,q;
    IF NOT FOUND THEN RETURN NULL; END IF;

    expected_park := ROW(tenant,scope.attempt_id,scope.runtime_id,scope.switch_core,scope.adapter_boot,
        scope.station_leg,scope.recipient_leg,scope.bound_epoch,decode(p_inputs->>'parkLeaf','hex'),park_role,
        decode(p_inputs->>'nativePublicKey','hex'),1::smallint,'physical-admission-park-v1',true,clock_timestamp(),scope.original_deadline);
    expected_bridge := ROW(tenant,scope.attempt_id,scope.runtime_id,(p_inputs->>'bridgeRequest')::uuid,
        decode(p_inputs->>'bridgeLeaf','hex'),bridge_role,true,expected_park.not_before,scope.original_deadline);
    SELECT live.first_until INTO first_until FROM v2_voice.callback_physical_park_current(expected_park) live;
    IF NOT FOUND OR first_until IS NULL THEN RETURN NULL; END IF;
    cutoff := least(scope.execute_until,first_until);
    IF clock_timestamp()<scope.granted_at OR clock_timestamp()>=cutoff THEN RETURN NULL; END IF;

    SELECT p.* INTO existing_park FROM v2_voice.callback_physical_park_proof_preparations p
    WHERE (p.tenant_id,p.attempt_id)=(tenant,scope.attempt_id);
    SELECT p.* INTO existing_bridge FROM v2_voice.callback_physical_bridge_grant_preparations p
    WHERE (p.tenant_id,p.attempt_id)=(tenant,scope.attempt_id);
    SELECT count(*) INTO pickup_count FROM v2_voice.callback_physical_pickup_registry p
    WHERE (p.tenant_id,p.attempt_id)=(tenant,scope.attempt_id);
    IF existing_park.tenant_id IS NOT NULL OR existing_bridge.tenant_id IS NOT NULL OR pickup_count>0 THEN
        IF existing_park.tenant_id IS NOT NULL AND existing_bridge.tenant_id IS NOT NULL AND pickup_count=4
            AND to_jsonb(existing_park)-'not_before'=to_jsonb(expected_park)-'not_before'
            AND to_jsonb(existing_bridge)-'not_before'=to_jsonb(expected_bridge)-'not_before'
            AND existing_park.not_before=existing_bridge.not_before
            AND NOT EXISTS (SELECT FROM generate_subscripts(pickup_kinds,1) AS lane(i) WHERE NOT EXISTS (
                SELECT FROM v2_voice.callback_physical_pickup_registry p
                WHERE (p.tenant_id,p.attempt_id,p.runtime_id,p.kind,p.source_id,p.role_oid,p.leaf_fingerprint,
                    p.enabled,p.not_before,p.not_after)=(tenant,scope.attempt_id,scope.runtime_id,pickup_kinds[lane.i],
                    (p_inputs->>pickup_source_keys[lane.i])::uuid,to_regrole(pickup_roles[lane.i])::oid,
                    decode(p_inputs->>pickup_leaf_keys[lane.i],'hex'),true,existing_park.not_before,scope.original_deadline)))
            AND clock_timestamp()<cutoff THEN RETURN 'replayed'; END IF;
        RETURN NULL;
    END IF;

    BEGIN
        INSERT INTO v2_voice.callback_physical_park_proof_preparations SELECT (expected_park).*;
        INSERT INTO v2_voice.callback_physical_bridge_grant_preparations SELECT (expected_bridge).*;
        INSERT INTO v2_voice.callback_physical_pickup_registry
            (tenant_id,attempt_id,runtime_id,kind,source_id,role_oid,leaf_fingerprint,enabled,not_before,not_after)
        SELECT tenant,scope.attempt_id,scope.runtime_id,pickup_kinds[lane.i],(p_inputs->>pickup_source_keys[lane.i])::uuid,
            to_regrole(pickup_roles[lane.i])::oid,decode(p_inputs->>pickup_leaf_keys[lane.i],'hex'),true,
            expected_park.not_before,scope.original_deadline FROM generate_subscripts(pickup_kinds,1) AS lane(i);
        IF clock_timestamp()>=cutoff THEN RAISE SQLSTATE 'P1054'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1054' OR unique_violation THEN RETURN NULL;
    END;
    RETURN 'registered';
END;
$register$;

ALTER FUNCTION v2_voice.register_local_callback_station_delivery(jsonb,jsonb) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.register_local_callback_station_delivery(jsonb,jsonb) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.register_local_callback_station_delivery(jsonb,jsonb) TO v2_bootstrap;
