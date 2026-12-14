-- Disposable physical recipient Park evidence intake. Install after custody transfer.
DO $roles$
DECLARE
    name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'physical Park proof intake requires a disposable qualification database';
    END IF;
    FOREACH name IN ARRAY ARRAY['v2_callback_physical_park_proof_runtime_qa','v2_callback_physical_park_proof_definer'] LOOP
        login_role := name='v2_callback_physical_park_proof_runtime_qa';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name
                AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r ON r.oid IN (m.roleid,m.member)
                WHERE r.rolname=name) THEN
            RAISE EXCEPTION 'unexpected physical Park proof role privileges';
        END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_park_proof_preparations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    bound_epoch bigint NOT NULL CHECK (bound_epoch>0),
    proof_leaf_fingerprint bytea NOT NULL CHECK (octet_length(proof_leaf_fingerprint)=32),
    proof_role_oid oid NOT NULL DEFAULT (pg_catalog.to_regrole('v2_callback_physical_park_proof_runtime_qa')::oid),
    native_public_key bytea NOT NULL CHECK (octet_length(native_public_key)=32),
    proof_version smallint NOT NULL DEFAULT 1 CHECK (proof_version=1),
    proof_source text NOT NULL DEFAULT 'physical-admission-park-v1' CHECK (proof_source='physical-admission-park-v1'),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_custody_execution_grants(tenant_id,attempt_id),
    CHECK ('00000000-0000-0000-0000-000000000000'::uuid NOT IN (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg)),
    CHECK (station_leg<>recipient_leg AND station_leg<>attempt_id AND recipient_leg<>attempt_id),
    CHECK (proof_leaf_fingerprint<>decode(repeat('00',32),'hex') AND native_public_key<>decode(repeat('00',32),'hex')),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_park_proofs (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    grant_digest bytea NOT NULL CHECK (octet_length(grant_digest)=32),
    anchor_digest bytea NOT NULL CHECK (octet_length(anchor_digest)=32),
    native_public_key bytea NOT NULL CHECK (octet_length(native_public_key)=32),
    proof_version smallint NOT NULL CHECK (proof_version=1),
    switch_core uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    branch text NOT NULL CHECK (branch ~ '^z9hG4bK[A-Za-z0-9._-]{1,121}$'),
    cseq bigint NOT NULL CHECK (cseq BETWEEN 1 AND 2147483647),
    kernel_rx_ns bigint NOT NULL CHECK (kernel_rx_ns>0),
    native_sent_us bigint NOT NULL CHECK (native_sent_us>0 AND native_sent_us<=kernel_rx_ns/1000),
    native_commit_us bigint NOT NULL CHECK (native_commit_us>=kernel_rx_ns/1000),
    wire_digest bytea NOT NULL CHECK (octet_length(wire_digest)=32),
    answer_sequence bigint NOT NULL CHECK (answer_sequence>0),
    answer_raw_at timestamptz NOT NULL,
    park_sequence bigint NOT NULL CHECK (park_sequence>answer_sequence),
    park_raw_at timestamptz NOT NULL,
    observed_at timestamptz NOT NULL,
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 3072),
    digest bytea NOT NULL CHECK (octet_length(digest)=32),
    envelope_digest bytea NOT NULL CHECK (octet_length(envelope_digest)=32 AND envelope_digest=sha256(canonical_body)),
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (switch_core,branch,cseq),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_park_proof_preparations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,anchor_digest) REFERENCES v2_voice.callback_custody_attestations(tenant_id,attempt_id,digest),
    CHECK (isfinite(answer_raw_at) AND isfinite(park_raw_at) AND isfinite(observed_at) AND isfinite(recorded_at)
        AND greatest(answer_raw_at,park_raw_at)<=observed_at AND observed_at<=recorded_at)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_park_proof_sequences (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    sequence bigint NOT NULL CHECK (sequence>0),
    PRIMARY KEY (switch_core,sequence),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_park_proofs(tenant_id,attempt_id)
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_physical_park_proof() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $preserve$
BEGIN
    IF TG_OP='UPDATE' AND TG_TABLE_NAME='callback_physical_park_proof_preparations'
        AND (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'physical Park proof history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_physical_park_proof() FROM PUBLIC;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_physical_park_proof_runtime_qa,v2_callback_physical_park_proof_definer;

DO $tables$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_park_proof_preparations'::regclass,
        'v2_voice.callback_physical_park_proofs'::regclass,'v2_voice.callback_physical_park_proof_sequences'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_physical_park_proof_runtime_qa',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_physical_park_proof_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS physical_park_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_park_read ON %s FOR SELECT TO v2_callback_physical_park_proof_definer USING (%s)',relation,tenant_scope);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_park_mutation ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_park_mutation BEFORE UPDATE OR DELETE ON %s FOR EACH ROW
            EXECUTE FUNCTION v2_voice.preserve_callback_physical_park_proof()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_park_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_park_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT
            EXECUTE FUNCTION v2_voice.preserve_callback_physical_park_proof()',relation);
        IF relation<>'v2_voice.callback_physical_park_proof_preparations'::regclass THEN
            EXECUTE format('GRANT INSERT ON %s TO v2_callback_physical_park_proof_definer',relation);
            EXECUTE format('DROP POLICY IF EXISTS physical_park_intake ON %s',relation);
            EXECUTE format('CREATE POLICY physical_park_intake ON %s FOR INSERT TO v2_callback_physical_park_proof_definer WITH CHECK (%s)',relation,tenant_scope);
        END IF;
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_custody_execution_grants'::regclass,'v2_voice.callback_custody_attestations'::regclass,
        'v2_voice.callback_joined_attempts'::regclass,'v2_voice.callback_station_claims'::regclass,
        'v2_voice.callback_recipient_eligibility_preparations'::regclass,'v2_voice.callback_custody_preparations'::regclass,
        'v2_voice.callback_station_service_evidence'::regclass,'v2_voice.callback_browser_link_epochs'::regclass,
        to_regclass('v2_voice.callback_receipt_pilot_inbox'),to_regclass('v2_voice.callback_end_pilot_intents')] LOOP
        IF relation IS NULL THEN CONTINUE; END IF;
        EXECUTE format('DROP POLICY IF EXISTS physical_park_predecessor_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_park_predecessor_read ON %s FOR SELECT TO v2_callback_physical_park_proof_definer USING (%s)',relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_park_proof_preparations'::regclass,
        'v2_voice.callback_recipient_eligibility_preparations'::regclass,'v2_voice.callback_custody_preparations'::regclass] LOOP
        EXECUTE format('GRANT UPDATE (enabled) ON %s TO v2_callback_physical_park_proof_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS physical_park_predecessor_lock ON %s',relation);
        EXECUTE format('CREATE POLICY physical_park_predecessor_lock ON %s FOR UPDATE TO v2_callback_physical_park_proof_definer USING (%s) WITH CHECK (false)',
            relation,tenant_scope);
    END LOOP;
    IF to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NOT NULL THEN
        GRANT SELECT (tenant_id,attempt_id,kind) ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_physical_park_proof_definer;
    END IF;
    IF to_regclass('v2_voice.callback_end_pilot_intents') IS NOT NULL THEN
        GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_end_pilot_intents TO v2_callback_physical_park_proof_definer;
    END IF;
END;
$tables$;

GRANT SELECT ON v2_voice.callback_custody_execution_grants TO v2_callback_physical_park_proof_definer;
GRANT SELECT (tenant_id,attempt_id,digest,station_leg,park_sequence,park_raw_at,park_commit_at,eligibility_id)
    ON v2_voice.callback_custody_attestations TO v2_callback_physical_park_proof_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,claimed_at,bridge_claimed_at,bridge_seq,station_terminal_seq,
    recipient_terminal_seq,finalized_at) ON v2_voice.callback_joined_attempts TO v2_callback_physical_park_proof_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,token_digest,issued_at,deadline,stop_reason,settled_at)
    ON v2_voice.callback_station_claims TO v2_callback_physical_park_proof_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,browser_request_id,browser_revision,
    bound_epoch,recipient_id,enabled,not_before,not_after) ON v2_voice.callback_recipient_eligibility_preparations TO v2_callback_physical_park_proof_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,proof_source,enabled,not_before,not_after)
    ON v2_voice.callback_custody_preparations TO v2_callback_physical_park_proof_definer;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_station_service_evidence TO v2_callback_physical_park_proof_definer;
GRANT SELECT (tenant_id,epoch) ON v2_voice.callback_browser_link_epochs TO v2_callback_physical_park_proof_definer;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_park_owner_scope(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_epoch bigint,p_browser_request uuid,p_browser_revision bigint
) RETURNS TABLE(claim_issued_at timestamptz,deadline timestamptz,ready_until timestamptz)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $owner$
    SELECT x.claim_issued_at,x.deadline,l.ready_until
    FROM v2_voice.callback_browser_station_link_current_scope(p_tenant,p_attempt,p_runtime,p_epoch,true) AS x
    JOIN v2_voice.callback_browser_station_links AS l ON (l.tenant_id,l.attempt_id,l.runtime_id)=(p_tenant,p_attempt,p_runtime)
    WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
      AND (l.bound_epoch,x.browser_request_id,x.browser_revision)=(p_epoch,p_browser_request,p_browser_revision)
      AND l.ready_at<=x.claim_issued_at AND x.claim_issued_at<l.ready_until AND clock_timestamp()<l.ready_until
$owner$;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_physical_park_owner_scope(uuid,uuid,uuid,bigint,uuid,bigint) OWNER TO v2_callback_browser_link_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_browser_link_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_physical_park_owner_scope(uuid,uuid,uuid,bigint,uuid,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_park_owner_scope(uuid,uuid,uuid,bigint,uuid,bigint) TO v2_callback_physical_park_proof_definer;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_park_wire_clock(p_time timestamptz) RETURNS text
LANGUAGE sql STABLE STRICT SET search_path TO pg_catalog,pg_temp AS $clock$
    SELECT CASE WHEN isfinite(p_time) AND p_time>'1970-01-01T00:00:00Z' AND p_time<'10000-01-01T00:00:00Z' THEN
        rtrim(rtrim(to_char(p_time AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US'),'0'),'.') || 'Z'
    END
$clock$;

CREATE OR REPLACE FUNCTION v2_voice.lock_callback_physical_park_preparation(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS SETOF v2_voice.callback_physical_park_proof_preparations
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $scope$
DECLARE
    caller_oid oid;
BEGIN
    IF SESSION_USER<>'v2_callback_physical_park_proof_runtime_qa' OR current_setting('transaction_isolation')<>'read committed'
        OR coalesce(octet_length(p_leaf),0)<>32 OR p_tenant IS NULL OR p_attempt IS NULL OR p_runtime IS NULL THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_preparations AS p
        WHERE (p.tenant_id,p.attempt_id,p.runtime_id,p.proof_leaf_fingerprint,p.proof_role_oid)=(p_tenant,p_attempt,p_runtime,p_leaf,caller_oid)
          AND p.enabled AND clock_timestamp()>=p.not_before AND clock_timestamp()<p.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    RETURN QUERY SELECT p.* FROM v2_voice.callback_physical_park_proof_preparations AS p
        WHERE (p.tenant_id,p.attempt_id,p.runtime_id,p.proof_leaf_fingerprint,p.proof_role_oid)=(p_tenant,p_attempt,p_runtime,p_leaf,caller_oid)
          AND p.enabled AND clock_timestamp()>=p.not_before AND clock_timestamp()<p.not_after
          AND EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs AS e WHERE (e.tenant_id,e.epoch)=(p_tenant,p.bound_epoch))
        FOR SHARE OF p;
END;
$scope$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_park_v4(g v2_voice.callback_custody_execution_grants) RETURNS bytea
LANGUAGE sql STABLE STRICT SET search_path TO pg_catalog,pg_temp AS $v4$
    SELECT sha256(convert_to(regexp_replace(json_build_object('outcome','stored','tenant',(g).tenant_id,'attempt',(g).attempt_id,
        'runtime',(g).runtime_id,'request',(g).request_id,'eligibilityId',(g).eligibility_id,'switchCore',(g).switch_core,
        'adapterBoot',(g).adapter_boot,'station',(g).station_leg,'recipient',(g).recipient_leg,'custodyDigest',encode((g).custody_digest,'hex'),
        'readinessNonce',(g).readiness_nonce,'readinessDigest',encode((g).readiness_digest,'hex'),
        'originalDeadline',v2_voice.callback_physical_park_wire_clock((g).original_deadline),
        'executeUntil',v2_voice.callback_physical_park_wire_clock((g).execute_until))::text,'[[:space:]]','','g'),'UTF8'))
    WHERE v2_voice.callback_physical_park_wire_clock((g).original_deadline) IS NOT NULL
      AND v2_voice.callback_physical_park_wire_clock((g).execute_until) IS NOT NULL
$v4$;

CREATE OR REPLACE FUNCTION v2_voice.resolve_callback_physical_park_proof(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS TABLE(proof_version smallint,native_public_key bytea,grant_digest bytea)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms'
SET app.current_tenant TO '' AS $resolve$
DECLARE
    prep v2_voice.callback_physical_park_proof_preparations%ROWTYPE;
BEGIN
    SELECT p.* INTO prep FROM v2_voice.lock_callback_physical_park_preparation(p_leaf,p_tenant,p_attempt,p_runtime) AS p;
    IF NOT FOUND THEN RETURN; END IF;
    RETURN QUERY SELECT prep.proof_version,prep.native_public_key,v2_voice.callback_physical_park_v4(g)
    FROM v2_voice.callback_custody_execution_grants AS g
    WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg)
        =(prep.tenant_id,prep.attempt_id,prep.runtime_id,prep.switch_core,prep.adapter_boot,prep.station_leg,prep.recipient_leg)
      AND v2_voice.callback_physical_park_v4(g) IS NOT NULL
      AND clock_timestamp()>=prep.not_before AND clock_timestamp()<prep.not_after;
END;
$resolve$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_park_evidence_clear(p_tenant uuid,p_attempt uuid) RETURNS boolean
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $clear$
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

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_park_current(p v2_voice.callback_physical_park_proof_preparations)
RETURNS TABLE(issued_at timestamptz,token_digest bytea,station_park_sequence bigint,station_park_raw_at timestamptz,
    station_commit_at timestamptz,first_until timestamptz)
LANGUAGE sql VOLATILE SET search_path TO pg_catalog,pg_temp AS $current$
    SELECT c.issued_at,c.token_digest,a.park_sequence,a.park_raw_at,a.park_commit_at,
        least(g.original_deadline,owner.ready_until,(p).not_after,e.not_after,q.not_after)
    FROM v2_voice.callback_custody_execution_grants AS g
    JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_recipient_eligibility_preparations AS e USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_custody_preparations AS q USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_custody_attestations AS a ON (a.tenant_id,a.attempt_id,a.digest,a.eligibility_id)
        =(g.tenant_id,g.attempt_id,g.custody_digest,g.eligibility_id)
    CROSS JOIN LATERAL v2_voice.callback_physical_park_owner_scope(g.tenant_id,g.attempt_id,g.runtime_id,
        e.bound_epoch,e.browser_request_id,e.browser_revision) AS owner
    WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg)
        =((p).tenant_id,(p).attempt_id,(p).runtime_id,(p).switch_core,(p).adapter_boot,(p).station_leg,(p).recipient_leg)
      AND (j.station_leg,j.recipient_leg,j.claimed_at,j.park_seq)=(g.station_leg,g.recipient_leg,g.granted_at,a.park_sequence)
      AND a.station_leg=g.station_leg AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL
      AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
      AND (c.runtime_id,c.switch_core,c.adapter_boot,c.observation_id,c.deadline,c.issued_at)
          =(g.runtime_id,g.switch_core,g.adapter_boot,e.observation_id,g.original_deadline,owner.claim_issued_at)
      AND c.deadline=owner.deadline AND c.stop_reason IS NULL AND c.settled_at IS NULL
      AND (e.runtime_id,e.switch_core,e.adapter_boot,e.recipient_id,e.bound_epoch)
          =(g.runtime_id,g.switch_core,g.adapter_boot,g.recipient_leg,(p).bound_epoch)
      AND q.runtime_id=g.runtime_id AND q.proof_source='physical-admission-v1' AND q.enabled AND e.enabled
      AND clock_timestamp()>=greatest(e.not_before,q.not_before,g.granted_at)
      AND clock_timestamp()<least(e.not_after,q.not_after)
      AND v2_voice.callback_physical_park_evidence_clear(g.tenant_id,g.attempt_id)
    FOR SHARE OF e,q
$current$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_record_callback_physical_park_proof(p_leaf bytea,p_body bytea,p_digest bytea,
    p_grant_digest bytea,p_native_public_key bytea,p_proof_version smallint)
RETURNS TABLE(outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms'
SET app.current_tenant TO '' AS $record$
DECLARE
    body jsonb;
    proof jsonb;
    anchor jsonb;
    anchor_park jsonb;
    admission_scope jsonb;
    receipt jsonb;
    answer_fact jsonb;
    park_fact jsonb;
    tenant uuid;
    attempt uuid;
    runtime uuid;
    core uuid;
    generation uuid;
    station uuid;
    recipient uuid;
    nonce uuid;
    capability bytea;
    wire_digest bytea;
    claimed_key bytea;
    proof_digest bytea;
    anchor_digest bytea;
    grant_digest_input bytea;
    native_signature bytea;
    branch text;
    cseq bigint;
    kernel_ns bigint;
    sent_us bigint;
    commit_us bigint;
    anchor_seq bigint;
    answer_seq bigint;
    park_seq bigint;
    clocks timestamptz[];
    wire_clocks text[];
    time_value timestamptz;
    proof_body bytea;
    expected bytea;
    prep v2_voice.callback_physical_park_proof_preparations%ROWTYPE;
    committed v2_voice.callback_custody_execution_grants%ROWTYPE;
    prior v2_voice.callback_physical_park_proofs%ROWTYPE;
    fresh record;
    sampled_now timestamptz;
    finished_at timestamptz;
    cutoff timestamptz;
    zero_digest constant bytea := decode(repeat('00',32),'hex');
BEGIN
    IF SESSION_USER<>'v2_callback_physical_park_proof_runtime_qa' OR p_proof_version IS DISTINCT FROM 1::smallint
        OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 3072 OR p_digest IS DISTINCT FROM sha256(p_body)
        OR coalesce(octet_length(p_grant_digest),0)<>32 OR coalesce(octet_length(p_native_public_key),0)<>32 THEN RETURN; END IF;
    BEGIN
        body := convert_from(p_body,'UTF8')::jsonb;
        proof := body->'proof';
        anchor := proof->'stationPark';
        anchor_park := anchor->'park';
        admission_scope := proof->'admissionScope';
        receipt := proof->'admission';
        answer_fact := proof->'answer';
        park_fact := proof->'recipientPark';
        tenant := (anchor->>'tenant')::uuid;
        attempt := (anchor->>'attempt')::uuid;
        runtime := (anchor->>'runtime')::uuid;
        core := (anchor->>'core')::uuid;
        generation := (anchor->>'generation')::uuid;
        station := (anchor_park->>'leg')::uuid;
        anchor_seq := (anchor_park->>'sequence')::bigint;
        nonce := (admission_scope->>'nonce')::uuid;
        recipient := (admission_scope->>'recipient')::uuid;
        capability := decode(admission_scope->>'capabilityDigest','hex');
        claimed_key := decode(admission_scope->>'receiptPublicKey','hex');
        branch := receipt->>'branch';
        cseq := (receipt->>'cseq')::bigint;
        sent_us := (receipt->>'nativeSentUs')::bigint;
        kernel_ns := (receipt->>'kernelRxNs')::bigint;
        commit_us := (receipt->>'nativeCommitUs')::bigint;
        wire_digest := decode(receipt->>'wireDigest','hex');
        native_signature := decode(receipt->>'signature','hex');
        answer_seq := (answer_fact->>'sequence')::bigint;
        park_seq := (park_fact->>'sequence')::bigint;
        clocks := ARRAY[(anchor_park->>'rawAt')::timestamptz,(anchor->>'commitAt')::timestamptz,
            (admission_scope->>'originalDeadline')::timestamptz,(admission_scope->>'effectiveDeadline')::timestamptz,
            (answer_fact->>'rawAt')::timestamptz,(park_fact->>'rawAt')::timestamptz,(proof->>'observedAt')::timestamptz];
        proof_digest := decode(body->>'proofDigest','hex');
        anchor_digest := decode(body->>'anchorDigest','hex');
        grant_digest_input := decode(body->>'v4GrantDigest','hex');
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    IF (body->>'version') IS DISTINCT FROM '1' OR tenant IS NULL OR attempt IS NULL OR runtime IS NULL OR core IS NULL OR generation IS NULL
        OR station IS NULL OR recipient IS NULL OR nonce IS NULL OR station=recipient OR station=attempt OR recipient=attempt
        OR coalesce(octet_length(capability),0)<>32 OR capability=zero_digest OR claimed_key IS DISTINCT FROM p_native_public_key
        OR coalesce(branch,'') !~ '^z9hG4bK[A-Za-z0-9._-]{1,121}$' OR coalesce(cseq,0) NOT BETWEEN 1 AND 2147483647
        OR coalesce(sent_us,0)<=0 OR coalesce(kernel_ns,0)<=0 OR sent_us>kernel_ns/1000 OR coalesce(commit_us,0)<kernel_ns/1000
        OR coalesce(octet_length(wire_digest),0)<>32 OR wire_digest=zero_digest OR coalesce(octet_length(native_signature),0)<>64
        OR coalesce(anchor_seq,0)<=0 OR coalesce(answer_seq,0)<=anchor_seq OR coalesce(park_seq,0)<=answer_seq
        OR coalesce(octet_length(proof_digest),0)<>32 OR coalesce(octet_length(anchor_digest),0)<>32
        OR grant_digest_input IS DISTINCT FROM p_grant_digest THEN RETURN; END IF;
    FOREACH time_value IN ARRAY clocks LOOP
        IF v2_voice.callback_physical_park_wire_clock(time_value) IS NULL THEN RETURN; END IF;
        wire_clocks := array_append(wire_clocks,v2_voice.callback_physical_park_wire_clock(time_value));
    END LOOP;
    IF clocks[4]>clocks[3] OR clocks[7]>=clocks[3] OR greatest(clocks[1],clocks[2],clocks[5],clocks[6])>clocks[7]
        OR commit_us>=extract(epoch FROM clocks[4])*1000000 OR commit_us>extract(epoch FROM clocks[7])*1000000 THEN RETURN; END IF;

    -- Rebuild from typed values, including repeated scope. Exact byte equality
    -- rejects unknown/duplicate keys, aliases, alternate times and prior modes.
    proof_body := convert_to(regexp_replace(json_build_object(
        'stationPark',json_build_object('tenant',tenant,'attempt',attempt,'runtime',runtime,'core',core,'generation',generation,
            'park',json_build_object('leg',station,'sequence',anchor_seq,'rawAt',wire_clocks[1]),'commitAt',wire_clocks[2]),
        'admissionScope',json_build_object('nonce',nonce,'switchCore',core,'runtime',runtime,'adapterBoot',generation,'attempt',attempt,
            'capabilityDigest',encode(capability,'hex'),'station',station,'recipient',recipient,'originalDeadline',wire_clocks[3],
            'effectiveDeadline',wire_clocks[4],'receiptPublicKey',encode(claimed_key,'hex')),
        'admission',json_build_object('branch',branch,'cseq',cseq,'nativeSentUs',sent_us,'kernelRxNs',kernel_ns,'nativeCommitUs',commit_us,
            'wireDigest',encode(wire_digest,'hex'),'signature',encode(native_signature,'hex')),
        'answer',json_build_object('leg',recipient,'sequence',answer_seq,'rawAt',wire_clocks[5]),
        'recipientPark',json_build_object('leg',recipient,'sequence',park_seq,'rawAt',wire_clocks[6]),'observedAt',wire_clocks[7])::text,
        '[[:space:]]','','g'),'UTF8');
    IF sha256(proof_body)<>proof_digest THEN RETURN; END IF;
    expected := convert_to(regexp_replace(json_build_object('version',1,'proof',convert_from(proof_body,'UTF8')::json,
        'proofDigest',encode(proof_digest,'hex'),'anchorDigest',encode(anchor_digest,'hex'),'v4GrantDigest',encode(p_grant_digest,'hex'))::text,
        '[[:space:]]','','g'),'UTF8');
    IF p_body<>expected THEN RETURN; END IF;

    SELECT p.* INTO prep FROM v2_voice.lock_callback_physical_park_preparation(p_leaf,tenant,attempt,runtime) AS p;
    IF NOT FOUND OR (prep.switch_core,prep.adapter_boot,prep.station_leg,prep.recipient_leg,prep.native_public_key,prep.proof_version)
        IS DISTINCT FROM (core,generation,station,recipient,p_native_public_key,p_proof_version) THEN RETURN; END IF;
    SELECT g.* INTO committed FROM v2_voice.callback_custody_execution_grants AS g WHERE (g.tenant_id,g.attempt_id)=(tenant,attempt);
    IF NOT FOUND OR (committed.runtime_id,committed.switch_core,committed.adapter_boot,committed.station_leg,committed.recipient_leg,
        committed.readiness_nonce,committed.custody_digest,committed.original_deadline,committed.execute_until)
        IS DISTINCT FROM (runtime,core,generation,station,recipient,nonce,anchor_digest,clocks[3],clocks[4])
        OR v2_voice.callback_physical_park_v4(committed) IS DISTINCT FROM p_grant_digest THEN RETURN; END IF;
    SELECT h.* INTO prior FROM v2_voice.callback_physical_park_proofs AS h WHERE (h.tenant_id,h.attempt_id)=(tenant,attempt);
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        IF (prior.canonical_body,prior.digest,prior.envelope_digest)=(p_body,proof_digest,p_digest) THEN
            RETURN QUERY SELECT 'replayed'::text,prior.digest,prior.recorded_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    SELECT c.* INTO fresh FROM v2_voice.callback_physical_park_current(prep) AS c;
    IF NOT FOUND OR (fresh.token_digest,fresh.station_park_sequence,fresh.station_park_raw_at,fresh.station_commit_at)
        IS DISTINCT FROM (capability,anchor_seq,clocks[1],clocks[2]) OR clocks[7]<prep.not_before
        OR sent_us<extract(epoch FROM committed.granted_at)*1000000 OR least(clocks[5],clocks[6])<fresh.issued_at THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    cutoff := least(fresh.first_until,clocks[7]+interval '1 second');
    IF sampled_now<clocks[7] OR sampled_now<prep.not_before OR sampled_now>=cutoff THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_physical_park_proofs(tenant_id,attempt_id,grant_digest,anchor_digest,native_public_key,
            proof_version,switch_core,station_leg,recipient_leg,branch,cseq,kernel_rx_ns,native_sent_us,native_commit_us,wire_digest,
            answer_sequence,answer_raw_at,park_sequence,park_raw_at,observed_at,canonical_body,digest,envelope_digest,recorded_at)
        VALUES (tenant,attempt,p_grant_digest,anchor_digest,p_native_public_key,p_proof_version,core,station,recipient,branch,cseq,kernel_ns,
            sent_us,commit_us,wire_digest,answer_seq,clocks[5],park_seq,clocks[6],clocks[7],p_body,proof_digest,p_digest,sampled_now);
        INSERT INTO v2_voice.callback_physical_park_proof_sequences(tenant_id,attempt_id,switch_core,sequence)
        VALUES (tenant,attempt,core,answer_seq),(tenant,attempt,core,park_seq);
        finished_at := clock_timestamp();
        IF finished_at<sampled_now OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1011'; END IF;
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        RETURN;
    WHEN SQLSTATE 'P1011' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,proof_digest,sampled_now;
END;
$record$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_park_proof_definer;
DO $functions$
DECLARE
    fn regprocedure;
BEGIN
    FOREACH fn IN ARRAY ARRAY['v2_voice.callback_physical_park_wire_clock(timestamptz)'::regprocedure,
        'v2_voice.lock_callback_physical_park_preparation(bytea,uuid,uuid,uuid)'::regprocedure,
        'v2_voice.callback_physical_park_v4(v2_voice.callback_custody_execution_grants)'::regprocedure,
        'v2_voice.callback_physical_park_current(v2_voice.callback_physical_park_proof_preparations)'::regprocedure,
        'v2_voice.callback_physical_park_evidence_clear(uuid,uuid)'::regprocedure,
        'v2_voice.resolve_callback_physical_park_proof(bytea,uuid,uuid,uuid)'::regprocedure,
        'v2_voice.pilot_record_callback_physical_park_proof(bytea,bytea,bytea,bytea,bytea,smallint)'::regprocedure] LOOP
        EXECUTE format('ALTER FUNCTION %s OWNER TO v2_callback_physical_park_proof_definer',fn);
        EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC',fn);
    END LOOP;
END;
$functions$;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_park_proof_definer;
GRANT EXECUTE ON FUNCTION v2_voice.resolve_callback_physical_park_proof(bytea,uuid,uuid,uuid),
    v2_voice.pilot_record_callback_physical_park_proof(bytea,bytea,bytea,bytea,bytea,smallint) TO v2_callback_physical_park_proof_runtime_qa;
