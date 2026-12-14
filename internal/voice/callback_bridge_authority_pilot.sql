-- Scratch-only synthetic recipient proof and bridge authorization.
DO $roles$
DECLARE
    name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback bridge authority requires a disposable qualification database';
    END IF;
    FOREACH name IN ARRAY ARRAY['v2_callback_bridge_proof_runtime_qa','v2_callback_bridge_grant_runtime_qa',
        'v2_callback_bridge_authority_definer'] LOOP
        login_role := name<>'v2_callback_bridge_authority_definer';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name
              AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
           OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r
                      ON r.oid IN (m.roleid,m.member) WHERE r.rolname=name) THEN
            RAISE EXCEPTION 'unexpected callback bridge authority role privileges';
        END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_bridge_pilot_preparations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL CHECK (request_id<>'00000000-0000-0000-0000-000000000000'::uuid),
    proof_leaf_fingerprint bytea NOT NULL CHECK (octet_length(proof_leaf_fingerprint)=32 AND proof_leaf_fingerprint<>decode(repeat('00',32),'hex')),
    grant_leaf_fingerprint bytea NOT NULL CHECK (octet_length(grant_leaf_fingerprint)=32 AND grant_leaf_fingerprint<>decode(repeat('00',32),'hex')),
    proof_source text NOT NULL DEFAULT 'synthetic-bridge-v1' CHECK (proof_source='synthetic-bridge-v1'),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_custody_execution_grants(tenant_id,attempt_id),
    CHECK (proof_leaf_fingerprint<>grant_leaf_fingerprint),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
-- The stable defaults populate deployed preparation rows without updating
-- immutable history. Each preparation retains the role OIDs it was given.
ALTER TABLE v2_voice.callback_bridge_pilot_preparations
    ADD COLUMN IF NOT EXISTS proof_role_oid oid NOT NULL
        DEFAULT (pg_catalog.to_regrole('v2_callback_bridge_proof_runtime_qa')::oid),
    ADD COLUMN IF NOT EXISTS grant_role_oid oid NOT NULL
        DEFAULT (pg_catalog.to_regrole('v2_callback_bridge_grant_runtime_qa')::oid);

CREATE TABLE IF NOT EXISTS v2_voice.callback_bridge_pilot_proofs (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    custody_digest bytea NOT NULL CHECK (octet_length(custody_digest)=32),
    switch_core uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    branch text NOT NULL,
    cseq bigint NOT NULL CHECK (cseq BETWEEN 1 AND 2147483647),
    wire_digest bytea NOT NULL CHECK (octet_length(wire_digest)=32),
    received_at timestamptz NOT NULL,
    admitted_at timestamptz NOT NULL,
    answer_sequence bigint NOT NULL CHECK (answer_sequence>0),
    answer_raw_at timestamptz NOT NULL,
    park_sequence bigint NOT NULL CHECK (park_sequence>answer_sequence),
    park_raw_at timestamptz NOT NULL,
    observed_at timestamptz NOT NULL,
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 2048),
    digest bytea NOT NULL CHECK (octet_length(digest)=32 AND digest=sha256(canonical_body)),
    recorded_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,attempt_id,digest),
    UNIQUE (switch_core,branch,cseq),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_bridge_pilot_preparations(tenant_id,attempt_id),
    CHECK (station_leg<>recipient_leg AND station_leg<>attempt_id AND recipient_leg<>attempt_id),
    CHECK (isfinite(received_at) AND isfinite(admitted_at) AND isfinite(answer_raw_at) AND isfinite(park_raw_at)
        AND isfinite(observed_at) AND isfinite(recorded_at) AND isfinite(expires_at)
        AND received_at<=admitted_at AND answer_raw_at<=park_raw_at AND greatest(admitted_at,park_raw_at)<=observed_at
        AND observed_at<=recorded_at AND recorded_at<expires_at AND expires_at<=observed_at+interval '1 second')
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_bridge_pilot_sequences (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    sequence bigint NOT NULL CHECK (sequence>0),
    PRIMARY KEY (switch_core,sequence),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_bridge_pilot_proofs(tenant_id,attempt_id)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_bridge_pilot_grants (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    grant_id uuid NOT NULL UNIQUE,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    proof_digest bytea NOT NULL,
    granted_at timestamptz NOT NULL,
    original_deadline timestamptz NOT NULL,
    execute_until timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,proof_digest) REFERENCES v2_voice.callback_bridge_pilot_proofs(tenant_id,attempt_id,digest),
    CHECK (station_leg<>recipient_leg AND station_leg<>attempt_id AND recipient_leg<>attempt_id),
    CHECK (isfinite(granted_at) AND isfinite(original_deadline) AND isfinite(execute_until)
        AND granted_at<execute_until AND execute_until<=original_deadline)
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_bridge_pilot_history() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    IF TG_OP='UPDATE' AND TG_TABLE_NAME='callback_bridge_pilot_preparations' THEN
        IF (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    END IF;
    RAISE EXCEPTION 'callback bridge authority history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_bridge_pilot_history() FROM PUBLIC;

DO $tables$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_bridge_pilot_preparations'::regclass,'v2_voice.callback_bridge_pilot_proofs'::regclass,
        'v2_voice.callback_bridge_pilot_sequences'::regclass,'v2_voice.callback_bridge_pilot_grants'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_bridge_proof_runtime_qa,v2_callback_bridge_grant_runtime_qa',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_bridge_authority_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS callback_bridge_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_bridge_pilot_read ON %s FOR SELECT TO v2_callback_bridge_authority_definer USING (%s)',relation,tenant_scope);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_callback_bridge_pilot_history ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_callback_bridge_pilot_history BEFORE UPDATE OR DELETE ON %s FOR EACH ROW
            EXECUTE FUNCTION v2_voice.preserve_callback_bridge_pilot_history()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_callback_bridge_pilot_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_callback_bridge_pilot_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT
            EXECUTE FUNCTION v2_voice.preserve_callback_bridge_pilot_history()',relation);
        IF relation<>'v2_voice.callback_bridge_pilot_preparations'::regclass THEN
            EXECUTE format('GRANT INSERT ON %s TO v2_callback_bridge_authority_definer',relation);
            EXECUTE format('DROP POLICY IF EXISTS callback_bridge_pilot_insert ON %s',relation);
            EXECUTE format('CREATE POLICY callback_bridge_pilot_insert ON %s FOR INSERT TO v2_callback_bridge_authority_definer WITH CHECK (%s)',
                relation,tenant_scope);
        END IF;
    END LOOP;
END;
$tables$;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_bridge_proof_runtime_qa,v2_callback_bridge_grant_runtime_qa,v2_callback_bridge_authority_definer;
GRANT UPDATE (enabled) ON v2_voice.callback_bridge_pilot_preparations TO v2_callback_bridge_authority_definer;
DROP POLICY IF EXISTS callback_bridge_pilot_lock ON v2_voice.callback_bridge_pilot_preparations;
CREATE POLICY callback_bridge_pilot_lock ON v2_voice.callback_bridge_pilot_preparations FOR UPDATE TO v2_callback_bridge_authority_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);

GRANT SELECT (tenant_id,attempt_id,runtime_id,request_id,switch_core,adapter_boot,station_leg,recipient_leg,custody_digest,granted_at,
    original_deadline,execute_until) ON v2_voice.callback_custody_execution_grants TO v2_callback_bridge_authority_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,claimed_at,bridge_claimed_at,bridge_seq,station_terminal_seq,
    recipient_terminal_seq,finalized_at) ON v2_voice.callback_joined_attempts TO v2_callback_bridge_authority_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,issued_at,deadline,stop_reason,settled_at)
    ON v2_voice.callback_station_claims TO v2_callback_bridge_authority_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,browser_request_id,browser_revision,
    bound_epoch,recipient_id,enabled,not_before,not_after),UPDATE (enabled)
    ON v2_voice.callback_recipient_eligibility_preparations TO v2_callback_bridge_authority_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,proof_source,enabled,not_before,not_after),UPDATE (enabled)
    ON v2_voice.callback_custody_preparations TO v2_callback_bridge_authority_definer;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_station_service_evidence TO v2_callback_bridge_authority_definer;

DO $predecessors$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_custody_execution_grants'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_recipient_eligibility_preparations'::regclass,
        'v2_voice.callback_custody_preparations'::regclass,'v2_voice.callback_station_service_evidence'::regclass,
        to_regclass('v2_voice.callback_receipt_pilot_inbox'),to_regclass('v2_voice.callback_end_pilot_intents')] LOOP
        IF relation IS NULL THEN CONTINUE; END IF;
        EXECUTE format('DROP POLICY IF EXISTS callback_bridge_predecessor_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_bridge_predecessor_read ON %s FOR SELECT TO v2_callback_bridge_authority_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_recipient_eligibility_preparations'::regclass,
        'v2_voice.callback_custody_preparations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_bridge_predecessor_lock ON %s',relation);
        EXECUTE format('CREATE POLICY callback_bridge_predecessor_lock ON %s FOR UPDATE TO v2_callback_bridge_authority_definer USING (%s) WITH CHECK (false)',
            relation,tenant_scope);
    END LOOP;
    IF to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NOT NULL THEN
        GRANT SELECT (tenant_id,attempt_id,kind) ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_bridge_authority_definer;
    END IF;
    IF to_regclass('v2_voice.callback_end_pilot_intents') IS NOT NULL THEN
        GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_end_pilot_intents TO v2_callback_bridge_authority_definer;
    END IF;
END;
$predecessors$;

CREATE OR REPLACE FUNCTION v2_voice.callback_bridge_pilot_owner_scope(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_epoch bigint,p_browser_request uuid,p_browser_revision bigint
)
RETURNS TABLE(claim_issued_at timestamptz,deadline timestamptz,ready_until timestamptz)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
AS $owner$
    SELECT x.claim_issued_at,x.deadline,l.ready_until
    FROM v2_voice.callback_browser_station_link_current_scope(p_tenant,p_attempt,p_runtime,p_epoch,true) AS x
    JOIN v2_voice.callback_browser_station_links AS l ON (l.tenant_id,l.attempt_id,l.runtime_id)=(p_tenant,p_attempt,p_runtime)
    WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
      AND (l.bound_epoch,x.browser_request_id,x.browser_revision)=(p_epoch,p_browser_request,p_browser_revision)
      AND l.ready_at<=x.claim_issued_at AND x.claim_issued_at<l.ready_until AND clock_timestamp()<l.ready_until
$owner$;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_bridge_pilot_owner_scope(uuid,uuid,uuid,bigint,uuid,bigint) OWNER TO v2_callback_browser_link_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_browser_link_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_bridge_pilot_owner_scope(uuid,uuid,uuid,bigint,uuid,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.callback_bridge_pilot_owner_scope(uuid,uuid,uuid,bigint,uuid,bigint) TO v2_callback_bridge_authority_definer;

CREATE OR REPLACE FUNCTION v2_voice.lock_callback_bridge_pilot_preparation(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS SETOF v2_voice.callback_bridge_pilot_preparations
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $lock$
DECLARE
    author boolean := SESSION_USER='v2_callback_bridge_proof_runtime_qa';
    caller_oid oid;
BEGIN
    IF current_setting('transaction_isolation')<>'read committed' OR
       SESSION_USER NOT IN ('v2_callback_bridge_proof_runtime_qa','v2_callback_bridge_grant_runtime_qa') OR
       coalesce(octet_length(p_leaf),0)<>32 THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_bridge_pilot_preparations AS p
        WHERE (p.tenant_id,p.attempt_id,p.runtime_id)=(p_tenant,p_attempt,p_runtime) AND p.enabled
          AND (p_leaf,caller_oid)=(CASE WHEN author THEN p.proof_leaf_fingerprint ELSE p.grant_leaf_fingerprint END,
                                 CASE WHEN author THEN p.proof_role_oid ELSE p.grant_role_oid END)
          AND clock_timestamp()>=p.not_before AND clock_timestamp()<p.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    RETURN QUERY SELECT p.* FROM v2_voice.callback_bridge_pilot_preparations AS p
      WHERE (p.tenant_id,p.attempt_id,p.runtime_id)=(p_tenant,p_attempt,p_runtime) AND p.enabled
        AND (p_leaf,caller_oid)=(CASE WHEN author THEN p.proof_leaf_fingerprint ELSE p.grant_leaf_fingerprint END,
                               CASE WHEN author THEN p.proof_role_oid ELSE p.grant_role_oid END)
        AND clock_timestamp()>=p.not_before AND clock_timestamp()<p.not_after FOR SHARE OF p;
END;
$lock$;

CREATE OR REPLACE FUNCTION v2_voice.callback_bridge_pilot_evidence_clear(p_tenant uuid,p_attempt uuid)
RETURNS boolean LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $clear$
BEGIN
    IF EXISTS (SELECT FROM v2_voice.callback_station_service_evidence AS e WHERE (e.tenant_id,e.attempt_id)=(p_tenant,p_attempt))
       THEN RETURN false; END IF;
    IF to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NOT NULL THEN
        IF EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS i WHERE (i.tenant_id,i.attempt_id)=(p_tenant,p_attempt)
            AND i.kind IN ('station_terminal','recipient_terminal','recipient_no_answer','bridge')) THEN RETURN false; END IF;
    END IF;
    IF to_regclass('v2_voice.callback_end_pilot_intents') IS NOT NULL THEN
        IF EXISTS (SELECT FROM v2_voice.callback_end_pilot_intents AS i WHERE (i.tenant_id,i.attempt_id)=(p_tenant,p_attempt))
           THEN RETURN false; END IF;
    END IF;
    RETURN true;
END;
$clear$;

CREATE OR REPLACE FUNCTION v2_voice.callback_bridge_pilot_current(p v2_voice.callback_bridge_pilot_preparations)
RETURNS TABLE(switch_core uuid,adapter_boot uuid,station_leg uuid,recipient_leg uuid,custody_digest bytea,station_park_sequence bigint,
    original_issued_at timestamptz,original_deadline timestamptz,admission_granted_at timestamptz,admit_until timestamptz,bridge_limit timestamptz)
LANGUAGE sql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $current$
    SELECT g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,g.custody_digest,j.park_seq,c.issued_at,
        g.original_deadline,g.granted_at,g.execute_until,least(g.original_deadline,owner.ready_until,(p).not_after,e.not_after,a.not_after)
    FROM v2_voice.callback_custody_execution_grants AS g
    JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_recipient_eligibility_preparations AS e USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_custody_preparations AS a USING (tenant_id,attempt_id)
    CROSS JOIN LATERAL v2_voice.callback_bridge_pilot_owner_scope(g.tenant_id,g.attempt_id,g.runtime_id,
        e.bound_epoch,e.browser_request_id,e.browser_revision) AS owner
    WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=((p).tenant_id,(p).attempt_id,(p).runtime_id)
      AND (j.station_leg,j.recipient_leg,j.claimed_at)=(g.station_leg,g.recipient_leg,g.granted_at)
      AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.station_terminal_seq IS NULL
      AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
      AND (c.runtime_id,c.switch_core,c.adapter_boot,c.observation_id,c.deadline,c.issued_at)
          =(g.runtime_id,g.switch_core,g.adapter_boot,e.observation_id,g.original_deadline,owner.claim_issued_at)
      AND c.deadline=owner.deadline AND c.stop_reason IS NULL AND c.settled_at IS NULL
      AND (e.runtime_id,e.switch_core,e.adapter_boot,e.recipient_id)=(g.runtime_id,g.switch_core,g.adapter_boot,g.recipient_leg)
      AND a.runtime_id=g.runtime_id AND a.proof_source='physical-admission-v1' AND a.enabled AND e.enabled
      AND clock_timestamp()>=greatest(e.not_before,a.not_before,g.granted_at)
      AND clock_timestamp()<least(e.not_after,a.not_after)
      AND v2_voice.callback_bridge_pilot_evidence_clear(g.tenant_id,g.attempt_id)
    FOR SHARE OF e,a
$current$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_record_callback_bridge_proof(p_leaf bytea,p_body bytea,p_digest bytea)
RETURNS TABLE(outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $record$
DECLARE
    prep v2_voice.callback_bridge_pilot_preparations%ROWTYPE;
    prior v2_voice.callback_bridge_pilot_proofs%ROWTYPE;
    scope record;
    body jsonb;
    t uuid;
    attempt uuid;
    runtime uuid;
    core uuid;
    adapter uuid;
    station uuid;
    recipient uuid;
    custody_digest bytea;
    request_id uuid;
    branch text;
    cseq bigint;
    wire_digest bytea;
    received_at timestamptz;
    admitted_at timestamptz;
    answer_sequence bigint;
    answer_raw_at timestamptz;
    park_sequence bigint;
    park_raw_at timestamptz;
    observed_at timestamptz;
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    zero_digest constant bytea := decode(repeat('00',32),'hex');
    clock_value timestamptz;
    clocks text[] := ARRAY[]::text[];
    expected bytea;
    sampled_now timestamptz;
    finished_at timestamptz;
    cutoff timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_bridge_proof_runtime_qa' OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 2048
       OR coalesce(octet_length(p_digest),0)<>32 OR sha256(p_body)<>p_digest THEN RETURN; END IF;
    BEGIN
        body := convert_from(p_body,'UTF8')::jsonb;
        t := (body->>'tenant')::uuid;
        attempt := (body->>'attempt')::uuid;
        runtime := (body->>'runtime')::uuid;
        core := (body->>'switchCore')::uuid;
        adapter := (body->>'adapterBoot')::uuid;
        station := (body->>'station')::uuid;
        recipient := (body->>'recipient')::uuid;
        custody_digest := decode(body->>'custodyDigest','hex');
        request_id := (body->>'request')::uuid;
        branch := body->>'branch';
        cseq := (body->>'cseq')::bigint;
        wire_digest := decode(body->>'wireDigest','hex');
        received_at := (body->>'receivedAt')::timestamptz;
        admitted_at := (body->>'admittedAt')::timestamptz;
        answer_sequence := (body->>'answerSequence')::bigint;
        answer_raw_at := (body->>'answerRawAt')::timestamptz;
        park_sequence := (body->>'parkSequence')::bigint;
        park_raw_at := (body->>'parkRawAt')::timestamptz;
        observed_at := (body->>'observedAt')::timestamptz;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    IF zero_uuid IN (coalesce(t,zero_uuid),coalesce(attempt,zero_uuid),coalesce(runtime,zero_uuid),coalesce(core,zero_uuid),
        coalesce(adapter,zero_uuid),coalesce(station,zero_uuid),coalesce(recipient,zero_uuid),coalesce(request_id,zero_uuid))
        OR station IN (attempt,recipient) OR recipient=attempt
        OR coalesce(octet_length(custody_digest),0)<>32 OR custody_digest=zero_digest
        OR coalesce(octet_length(wire_digest),0)<>32 OR wire_digest=zero_digest
        OR coalesce(branch,'') COLLATE "C" !~ '^z9hG4bK[A-Za-z0-9._-]{1,121}$'
        OR coalesce(cseq,0) NOT BETWEEN 1 AND 2147483647
        OR coalesce(answer_sequence,0)<=0 OR coalesce(park_sequence,0)<=answer_sequence THEN RETURN; END IF;
    FOREACH clock_value IN ARRAY ARRAY[received_at,admitted_at,answer_raw_at,park_raw_at,observed_at] LOOP
        IF clock_value IS NULL OR NOT isfinite(clock_value) OR clock_value<='1970-01-01T00:00:00Z'::timestamptz
           OR extract(year FROM clock_value AT TIME ZONE 'UTC')>9999 THEN RETURN; END IF;
        clocks := array_append(clocks,to_char(clock_value AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
            coalesce('.' || nullif(rtrim(to_char(clock_value AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z');
    END LOOP;
    IF received_at>admitted_at OR answer_raw_at>park_raw_at OR greatest(admitted_at,park_raw_at)>observed_at THEN RETURN; END IF;
    expected := convert_to(regexp_replace(json_build_object('tenant',t,'attempt',attempt,'runtime',runtime,'switchCore',core,
       'adapterBoot',adapter,'station',station,'recipient',recipient,'custodyDigest',encode(custody_digest,'hex'),'request',request_id,
       'branch',branch,'cseq',cseq,'wireDigest',encode(wire_digest,'hex'),'receivedAt',clocks[1],'admittedAt',clocks[2],
       'answerSequence',answer_sequence,'answerRawAt',clocks[3],'parkSequence',park_sequence,'parkRawAt',clocks[4],
       'observedAt',clocks[5])::text,'[[:space:]]','','g'),'UTF8');
    IF p_body<>expected THEN RETURN; END IF;

    SELECT p.* INTO prep FROM v2_voice.lock_callback_bridge_pilot_preparation(p_leaf,t,attempt,runtime) AS p;
    IF NOT FOUND OR prep.request_id<>request_id THEN RETURN; END IF;
    SELECT p.* INTO prior FROM v2_voice.callback_bridge_pilot_proofs AS p WHERE (p.tenant_id,p.attempt_id)=(t,attempt);
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        IF prior.canonical_body=p_body AND prior.digest=p_digest THEN
            RETURN QUERY SELECT 'replayed'::text,prior.digest,prior.recorded_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    SELECT x.* INTO scope FROM v2_voice.callback_bridge_pilot_current(prep) AS x;
    IF NOT FOUND OR (scope.switch_core,scope.adapter_boot,scope.station_leg,scope.recipient_leg,scope.custody_digest)
        <>(core,adapter,station,recipient,custody_digest) OR answer_sequence<=scope.station_park_sequence
        OR received_at<scope.admission_granted_at OR admitted_at>=scope.admit_until OR answer_raw_at<scope.original_issued_at
        OR observed_at<prep.not_before THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    cutoff := least(scope.bridge_limit,observed_at+interval '1 second');
    IF observed_at>sampled_now OR sampled_now>=cutoff THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_bridge_pilot_proofs (tenant_id,attempt_id,custody_digest,switch_core,station_leg,recipient_leg,
            branch,cseq,wire_digest,received_at,admitted_at,answer_sequence,answer_raw_at,park_sequence,park_raw_at,observed_at,
            canonical_body,digest,recorded_at,expires_at)
        VALUES (t,attempt,custody_digest,core,station,recipient,branch,cseq,wire_digest,received_at,admitted_at,
            answer_sequence,answer_raw_at,park_sequence,park_raw_at,observed_at,p_body,p_digest,sampled_now,cutoff);
        INSERT INTO v2_voice.callback_bridge_pilot_sequences (tenant_id,attempt_id,switch_core,sequence)
        VALUES (t,attempt,core,answer_sequence),(t,attempt,core,park_sequence);
        finished_at := clock_timestamp();
        IF finished_at<sampled_now OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1011'; END IF;
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        RETURN;
    WHEN SQLSTATE 'P1011' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,p_digest,sampled_now;
END;
$record$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_consume_callback_bridge_grant(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,p_proof_digest bytea
)
RETURNS TABLE(outcome text,grant_id uuid,tenant_id uuid,attempt_id uuid,runtime_id uuid,request_id uuid,switch_core uuid,
    adapter_boot uuid,station_leg uuid,recipient_leg uuid,proof_digest bytea,original_deadline timestamptz,execute_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $grant$
DECLARE
    prep v2_voice.callback_bridge_pilot_preparations%ROWTYPE;
    proof v2_voice.callback_bridge_pilot_proofs%ROWTYPE;
    prior v2_voice.callback_bridge_pilot_grants%ROWTYPE;
    scope record;
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    sampled_now timestamptz;
    finished_at timestamptz;
    cutoff timestamptz;
    issued_id uuid;
BEGIN
    IF SESSION_USER<>'v2_callback_bridge_grant_runtime_qa'
        OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),coalesce(p_runtime,zero_uuid),coalesce(p_request,zero_uuid))
        OR coalesce(octet_length(p_proof_digest),0)<>32 THEN RETURN; END IF;
    SELECT p.* INTO prep FROM v2_voice.lock_callback_bridge_pilot_preparation(p_leaf,p_tenant,p_attempt,p_runtime) AS p;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT g.* INTO prior FROM v2_voice.callback_bridge_pilot_grants AS g WHERE (g.tenant_id,g.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        RETURN QUERY SELECT (CASE WHEN (prior.runtime_id,prior.request_id,prior.proof_digest)=(p_runtime,p_request,p_proof_digest)
            THEN 'replayed' ELSE 'conflict' END)::text,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,
            NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::bytea,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;

    IF prep.request_id<>p_request THEN RETURN; END IF;
    SELECT p.* INTO proof FROM v2_voice.callback_bridge_pilot_proofs AS p
        WHERE (p.tenant_id,p.attempt_id,p.digest)=(p_tenant,p_attempt,p_proof_digest);
    IF NOT FOUND OR clock_timestamp()>=proof.expires_at THEN RETURN; END IF;
    SELECT x.* INTO scope FROM v2_voice.callback_bridge_pilot_current(prep) AS x;
    IF NOT FOUND OR (scope.switch_core,scope.station_leg,scope.recipient_leg,scope.custody_digest)
        <>(proof.switch_core,proof.station_leg,proof.recipient_leg,proof.custody_digest) THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    cutoff := least(scope.bridge_limit,proof.expires_at);
    IF sampled_now<proof.recorded_at OR sampled_now>=cutoff THEN RETURN; END IF;
    issued_id := gen_random_uuid();
    BEGIN
        INSERT INTO v2_voice.callback_bridge_pilot_grants (tenant_id,attempt_id,grant_id,runtime_id,request_id,switch_core,adapter_boot,
            station_leg,recipient_leg,proof_digest,granted_at,original_deadline,execute_until)
        VALUES (p_tenant,p_attempt,issued_id,p_runtime,p_request,scope.switch_core,scope.adapter_boot,scope.station_leg,scope.recipient_leg,
            p_proof_digest,sampled_now,scope.original_deadline,cutoff);
        finished_at := clock_timestamp();
        IF finished_at<sampled_now OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1011'; END IF;
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,
            NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::bytea,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    WHEN SQLSTATE 'P1011' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,issued_id,p_tenant,p_attempt,p_runtime,p_request,scope.switch_core,scope.adapter_boot,
        scope.station_leg,scope.recipient_leg,p_proof_digest,scope.original_deadline,cutoff;
END;
$grant$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_bridge_authority_definer;
ALTER FUNCTION v2_voice.lock_callback_bridge_pilot_preparation(bytea,uuid,uuid,uuid) OWNER TO v2_callback_bridge_authority_definer;
ALTER FUNCTION v2_voice.callback_bridge_pilot_evidence_clear(uuid,uuid) OWNER TO v2_callback_bridge_authority_definer;
ALTER FUNCTION v2_voice.callback_bridge_pilot_current(v2_voice.callback_bridge_pilot_preparations) OWNER TO v2_callback_bridge_authority_definer;
ALTER FUNCTION v2_voice.pilot_record_callback_bridge_proof(bytea,bytea,bytea) OWNER TO v2_callback_bridge_authority_definer;
ALTER FUNCTION v2_voice.pilot_consume_callback_bridge_grant(bytea,uuid,uuid,uuid,uuid,bytea) OWNER TO v2_callback_bridge_authority_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_bridge_authority_definer;
REVOKE ALL ON FUNCTION v2_voice.lock_callback_bridge_pilot_preparation(bytea,uuid,uuid,uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.callback_bridge_pilot_evidence_clear(uuid,uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.callback_bridge_pilot_current(v2_voice.callback_bridge_pilot_preparations) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.pilot_record_callback_bridge_proof(bytea,bytea,bytea) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.pilot_consume_callback_bridge_grant(bytea,uuid,uuid,uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_record_callback_bridge_proof(bytea,bytea,bytea) TO v2_callback_bridge_proof_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_consume_callback_bridge_grant(bytea,uuid,uuid,uuid,uuid,bytea)
    TO v2_callback_bridge_grant_runtime_qa;
