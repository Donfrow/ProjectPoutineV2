-- Render both target pins before applying this module in a transaction.
DO $operator_plan_target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_catalog.pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_database
            WHERE datname=current_database() AND oid='__OPERATOR_DATABASE_OID__'::oid)
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_station_activation_install WHERE version=1
            AND wrapper_sha256='2249bafef46506ae21d4905d96941bbeab09fa03ddf217adc43d1ca08093da17'
            AND inputs_sha256='a081d194a239539b81b5fee3e36c3cee1825c99bf8113f027cc9fa99e6e4d753') THEN
        RAISE EXCEPTION 'callback Station operator plan requires the exact qualified target';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(332033) OR NOT pg_catalog.pg_try_advisory_xact_lock(332040) THEN
        RAISE EXCEPTION 'callback Station operator plan migration is busy' USING ERRCODE='55P03';
    END IF;
END;
$operator_plan_target$;

SET LOCAL ROLE v2_schema_owner;
CREATE TABLE IF NOT EXISTS v2_voice.callback_local_station_operator_plans (
    tenant_id uuid NOT NULL,
    station_generation uuid NOT NULL,
    plan_digest bytea NOT NULL CHECK (octet_length(plan_digest)=32),
    PRIMARY KEY (tenant_id,station_generation),
    FOREIGN KEY (tenant_id,station_generation)
        REFERENCES v2_voice.callback_enrollment_qa_source_plans(tenant_id,station_generation)
);
ALTER TABLE v2_voice.callback_local_station_operator_plans ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_local_station_operator_plans FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_local_station_operator_plans FROM PUBLIC,v2_routing;
CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_local_station_operator_plan()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $preserve_operator_plan$
BEGIN
    RAISE EXCEPTION 'callback Station operator plan receipt is immutable' USING ERRCODE='23514';
END;
$preserve_operator_plan$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_local_station_operator_plan() FROM PUBLIC,v2_routing;
CREATE OR REPLACE TRIGGER preserve_callback_local_station_operator_plan
    BEFORE UPDATE OR DELETE OR TRUNCATE ON v2_voice.callback_local_station_operator_plans
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_local_station_operator_plan();
RESET ROLE;

CREATE OR REPLACE FUNCTION v2_voice.stage_local_callback_station_operator_plan(p_plan jsonb)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY INVOKER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $stage_operator_plan$
DECLARE
    uuid_keys constant text[] := ARRAY['tenant','binding','queue','observation','generation','voicePod',
        'switchCore','adapterBoot','interaction','agent','reserveRequest','prepareRequest','runtime','nativeRequest','adapterGrant'];
    digest_keys constant text[] := ARRAY['launcherLeaf','adapterLeaf','claimLeaf','witnessLeaf','sessionFingerprint','tokenDigest'];
    plan record;
    plan_digest bytea;
    existing_digest bytea;
    session_digest bytea;
    starts_at timestamptz;
    offer_cutoff timestamptz;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed'
        OR (SELECT system_identifier::text FROM pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_database
            WHERE datname=current_database() AND oid='__OPERATOR_DATABASE_OID__'::oid)
        OR jsonb_typeof(p_plan) IS DISTINCT FROM 'object' THEN RETURN NULL; END IF;
    IF NOT (p_plan ?& (uuid_keys || digest_keys || ARRAY['offerRevision']))
        OR p_plan - (uuid_keys || digest_keys || ARRAY['offerRevision'])<>'{}'::jsonb
        OR jsonb_typeof(p_plan->'offerRevision') IS DISTINCT FROM 'number'
        OR p_plan->>'offerRevision' !~ '^[1-9][0-9]{0,15}$'
        OR EXISTS (SELECT FROM unnest(uuid_keys) AS k(key) WHERE jsonb_typeof(p_plan->k.key)<>'string'
            OR p_plan->>k.key !~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
            OR p_plan->>k.key='00000000-0000-0000-0000-000000000000')
        OR EXISTS (SELECT FROM unnest(digest_keys) AS k(key) WHERE jsonb_typeof(p_plan->k.key)<>'string'
            OR p_plan->>k.key !~ '^[0-9a-f]{64}$' OR p_plan->>k.key=repeat('0',64))
        OR (SELECT count(DISTINCT p_plan->>k.key) FROM unnest(digest_keys) AS k(key))<>cardinality(digest_keys)
        OR (SELECT count(DISTINCT p_plan->>k.key) FROM unnest(ARRAY['reserveRequest','prepareRequest',
            'nativeRequest','adapterGrant']) AS k(key))<>4 THEN RETURN NULL; END IF;
    IF (p_plan->>'offerRevision')::bigint>9007199254740991 THEN RETURN NULL; END IF;

    SELECT * INTO plan FROM jsonb_to_record(p_plan) AS x(tenant uuid,binding uuid,queue uuid,observation uuid,
        generation uuid,"voicePod" uuid,"switchCore" uuid,"adapterBoot" uuid,interaction uuid,agent uuid,
        "reserveRequest" uuid,"prepareRequest" uuid,runtime uuid,"nativeRequest" uuid,"adapterGrant" uuid,
        "launcherLeaf" text,"adapterLeaf" text,"claimLeaf" text,"witnessLeaf" text,"sessionFingerprint" text,"tokenDigest" text,
        "offerRevision" bigint);
    plan_digest := sha256(convert_to(p_plan::text,'UTF8'));
    session_digest := decode(plan."sessionFingerprint",'hex');
    PERFORM pg_advisory_xact_lock(hashtextextended(plan.tenant::text,963634));
    PERFORM set_config('app.current_tenant',plan.tenant::text,true);

    SELECT r.plan_digest INTO existing_digest FROM v2_voice.callback_local_station_operator_plans r
    WHERE (r.tenant_id,r.station_generation)=(plan.tenant,plan.generation);
    IF FOUND THEN
        IF existing_digest=plan_digest THEN RETURN 'replayed'; END IF;
        RETURN NULL;
    END IF;
    IF NOT v2_voice.callback_local_native_arm_sealed()
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority a WHERE a.tenant_id=plan.tenant)
        OR v2_identity.lock_agent_session(plan.tenant,plan.agent,session_digest) IS NOT TRUE THEN RETURN NULL; END IF;

    SELECT i.offer_expires_at INTO offer_cutoff
    FROM v2_routing.interactions i
    JOIN v2_voice.callback_requests q
        ON (q.tenant_id,q.callback_task,q.queue_id,q.source_task)=(i.tenant_id,i.id,i.queue_id,i.callback_source_id)
    JOIN v2_routing.interactions source ON (source.tenant_id,source.id,source.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
    JOIN v2_voice.calls c ON (c.tenant_id,c.id,c.binding,c.queue_id)=(q.tenant_id,q.call_id,q.binding,q.queue_id)
    JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(q.tenant_id,q.binding,q.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(c.tenant_id,c.binding,c.queue_id,c.observation)
    JOIN v2_voice.callback_browser_link_epochs e ON e.tenant_id=i.tenant_id
    JOIN v2_routing.queue_members m ON (m.tenant_id,m.queue_id,m.agent_id)=(i.tenant_id,i.queue_id,i.assigned_agent_id)
    JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(i.tenant_id,i.assigned_agent_id)
    WHERE (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(plan.tenant,plan.interaction,plan.queue,plan.agent)
      AND i.revision=plan."offerRevision"
      AND (b.generation,o.id,c.core_uuid)=(plan.binding,plan.observation,plan."switchCore")
      AND i.state='callback_offered' AND i.work_kind='callback' AND i.external_id='callback:'||q.id::text
      AND isfinite(i.offer_expires_at) AND i.offer_expires_at>clock_timestamp() AND a.available
      AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
      AND source.state='callback_converted' AND source.work_kind='standard' AND source.external_id='voice:'||q.call_id::text
      AND c.state='closed' AND c.switched_end_at=q.inbound_ended_at
      AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled
      AND b.local_callback_offers AND b.local_callback_reservations AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
      AND e.epoch=0 AND e.control_role_oid='v2_callback_browser_link_control'::regrole::oid
      AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations r WHERE r.tenant_id=plan.tenant
           AND (r.request_id=plan."reserveRequest" OR (r.interaction_id=i.id AND r.state IN ('reserved','connected'))))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes r
           WHERE r.tenant_id=plan.tenant AND (r.runtime_id=plan.runtime OR r.drained_at IS NULL))
    FOR SHARE OF i,q,source,c,b,o,e,m,a;
    IF NOT FOUND THEN RETURN NULL; END IF;

    starts_at := clock_timestamp();
    IF starts_at>=offer_cutoff THEN RETURN NULL; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_enrollment_qa_authority
            (tenant_id,binding,queue_id,observation_id,station_generation,voice_pod,switch_core,adapter_boot,
             launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,not_before,not_after,enabled)
        VALUES (plan.tenant,plan.binding,plan.queue,plan.observation,plan.generation,plan."voicePod",plan."switchCore",
            plan."adapterBoot",decode(plan."launcherLeaf",'hex'),decode(plan."adapterLeaf",'hex'),
            decode(plan."claimLeaf",'hex'),decode(plan."witnessLeaf",'hex'),starts_at,offer_cutoff,true);

        INSERT INTO v2_voice.callback_enrollment_qa_source_plans
            (tenant_id,station_generation,interaction_id,agent_id,reserve_request_id,prepare_request_id,runtime_id,
             native_request_id,adapter_grant_id,token_digest,not_before,not_after)
        VALUES (plan.tenant,plan.generation,plan.interaction,plan.agent,plan."reserveRequest",plan."prepareRequest",
            plan.runtime,plan."nativeRequest",plan."adapterGrant",decode(plan."tokenDigest",'hex'),starts_at,offer_cutoff);

        INSERT INTO v2_voice.callback_local_station_operator_plans(tenant_id,station_generation,plan_digest)
        VALUES (plan.tenant,plan.generation,plan_digest);
        IF clock_timestamp()>=offer_cutoff OR v2_identity.lock_agent_session(plan.tenant,plan.agent,session_digest) IS NOT TRUE
            OR NOT v2_voice.callback_local_native_arm_sealed() THEN RAISE SQLSTATE 'P1051'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1051' OR unique_violation THEN RETURN NULL;
    END;
    RETURN 'staged';
END;
$stage_operator_plan$;

ALTER FUNCTION v2_voice.stage_local_callback_station_operator_plan(jsonb) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.stage_local_callback_station_operator_plan(jsonb) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.stage_local_callback_station_operator_plan(jsonb) TO v2_bootstrap;

CREATE OR REPLACE FUNCTION v2_voice.arm_local_callback_station_operator_plan(p_plan jsonb)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY INVOKER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $arm_operator_plan$
DECLARE
    tenant uuid;
    generation uuid;
    promoted record;
    preparation text;
    arm text;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed'
        OR (SELECT system_identifier::text FROM pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_database
            WHERE datname=current_database() AND oid='__OPERATOR_DATABASE_OID__'::oid)
        OR jsonb_typeof(p_plan) IS DISTINCT FROM 'object'
        OR octet_length(p_plan::text)>4096
        OR coalesce(p_plan->>'tenant','') !~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
        OR coalesce(p_plan->>'generation','') !~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' THEN RETURN NULL; END IF;
    tenant := (p_plan->>'tenant')::uuid;
    generation := (p_plan->>'generation')::uuid;
    PERFORM pg_advisory_xact_lock(hashtextextended(tenant::text,963634));
    PERFORM set_config('app.current_tenant',tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans r
        WHERE (r.tenant_id,r.station_generation,r.plan_digest)
            =(tenant,generation,sha256(convert_to(p_plan::text,'UTF8')))) THEN RETURN NULL; END IF;

    SELECT m.attempt_id,m.deadline INTO promoted
    FROM v2_voice.callback_enrollment_qa_source_plans p
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,runtime_id)
    JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    WHERE (p.tenant_id,p.station_generation)=(tenant,generation)
      AND (e.request_id,e.agent_id,e.interaction_id)=(p.prepare_request_id,p.agent_id,p.interaction_id)
      AND (r.request_id,r.agent_id,r.interaction_id,r.session_hash)
           =(p.reserve_request_id,p.agent_id,p.interaction_id,e.session_hash)
      AND r.offer_revision=(p_plan->>'offerRevision')::bigint AND e.reserved_revision=r.offer_revision+1
      AND e.session_hash=decode(p_plan->>'sessionFingerprint','hex')
      AND (m.deadline,e.deadline)=(r.deadline,r.deadline);
    IF NOT FOUND THEN RETURN NULL; END IF;
    IF EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms a
        WHERE (a.tenant_id,a.station_generation,a.attempt_id)=(tenant,generation,promoted.attempt_id)) THEN
        RETURN 'replayed';
    END IF;
    IF clock_timestamp()>=promoted.deadline THEN RETURN NULL; END IF;

    BEGIN
        preparation := v2_voice.prepare_local_callback_station_native_escrow(tenant,generation,promoted.attempt_id);
        IF preparation IS DISTINCT FROM 'prepared' AND preparation IS DISTINCT FROM 'replayed' THEN RETURN NULL; END IF;
        arm := v2_voice.arm_local_callback_station_native_escrow(tenant,generation,promoted.attempt_id);
        IF arm IS DISTINCT FROM 'armed' OR clock_timestamp()>=promoted.deadline THEN RAISE SQLSTATE 'P1052'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1052' THEN RETURN NULL;
    END;
    RETURN 'armed';
END;
$arm_operator_plan$;

ALTER FUNCTION v2_voice.arm_local_callback_station_operator_plan(jsonb) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.arm_local_callback_station_operator_plan(jsonb) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.arm_local_callback_station_operator_plan(jsonb) TO v2_bootstrap;
