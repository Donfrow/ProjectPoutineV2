-- Disposable grant lane for an already committed physical recipient Park proof.
-- Install after the physical Park proof and custody migrations.
DO $roles$
DECLARE
    name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'physical bridge grants require a disposable qualification database';
    END IF;
    FOREACH name IN ARRAY ARRAY['v2_callback_physical_bridge_grant_runtime_qa','v2_callback_physical_bridge_grant_definer'] LOOP
        login_role := name='v2_callback_physical_bridge_grant_runtime_qa';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name
                AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r ON r.oid IN (m.roleid,m.member)
                WHERE r.rolname=name) THEN
            RAISE EXCEPTION 'unexpected physical bridge grant role privileges';
        END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_bridge_grant_preparations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL,
    grant_leaf_fingerprint bytea NOT NULL CHECK (octet_length(grant_leaf_fingerprint)=32
        AND grant_leaf_fingerprint<>decode(repeat('00',32),'hex')),
    grant_role_oid oid NOT NULL DEFAULT (pg_catalog.to_regrole('v2_callback_physical_bridge_grant_runtime_qa')::oid),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    UNIQUE (tenant_id,attempt_id,runtime_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_custody_execution_grants(tenant_id,attempt_id),
    CHECK ('00000000-0000-0000-0000-000000000000'::uuid NOT IN (tenant_id,attempt_id,runtime_id,request_id)),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_bridge_grants (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    grant_id uuid NOT NULL UNIQUE,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    proof_digest bytea NOT NULL CHECK (octet_length(proof_digest)=32),
    anchor_digest bytea NOT NULL CHECK (octet_length(anchor_digest)=32),
    v4_grant_digest bytea NOT NULL CHECK (octet_length(v4_grant_digest)=32),
    envelope_digest bytea NOT NULL CHECK (octet_length(envelope_digest)=32),
    granted_at timestamptz NOT NULL,
    original_deadline timestamptz NOT NULL,
    execute_until timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,runtime_id,request_id)
        REFERENCES v2_voice.callback_physical_bridge_grant_preparations(tenant_id,attempt_id,runtime_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_park_proofs(tenant_id,attempt_id),
    CHECK (station_leg<>recipient_leg AND station_leg<>attempt_id AND recipient_leg<>attempt_id),
    CHECK (isfinite(granted_at) AND isfinite(original_deadline) AND isfinite(execute_until)
        AND granted_at<execute_until AND execute_until<=original_deadline AND execute_until<=granted_at+interval '1 second')
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_physical_bridge_grant() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $preserve$
BEGIN
    IF TG_OP='UPDATE' AND TG_TABLE_NAME='callback_physical_bridge_grant_preparations'
        AND (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'physical bridge grant history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_physical_bridge_grant() FROM PUBLIC;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_physical_bridge_grant_runtime_qa,v2_callback_physical_bridge_grant_definer;
GRANT UPDATE (enabled) ON v2_voice.callback_physical_bridge_grant_preparations TO v2_callback_physical_bridge_grant_definer;
GRANT INSERT ON v2_voice.callback_physical_bridge_grants TO v2_callback_physical_bridge_grant_definer;

DO $tables$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_bridge_grant_preparations'::regclass,
        'v2_voice.callback_physical_bridge_grants'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_physical_bridge_grant_runtime_qa',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_physical_bridge_grant_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS physical_bridge_grant_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_bridge_grant_read ON %s FOR SELECT TO v2_callback_physical_bridge_grant_definer USING (%s)',
            relation,tenant_scope);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_bridge_grant_mutation ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_bridge_grant_mutation BEFORE UPDATE OR DELETE ON %s FOR EACH ROW
            EXECUTE FUNCTION v2_voice.preserve_callback_physical_bridge_grant()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_bridge_grant_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_bridge_grant_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT
            EXECUTE FUNCTION v2_voice.preserve_callback_physical_bridge_grant()',relation);
    END LOOP;
END;
$tables$;

DROP POLICY IF EXISTS physical_bridge_grant_lock ON v2_voice.callback_physical_bridge_grant_preparations;
CREATE POLICY physical_bridge_grant_lock ON v2_voice.callback_physical_bridge_grant_preparations
    FOR UPDATE TO v2_callback_physical_bridge_grant_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS physical_bridge_grant_issue ON v2_voice.callback_physical_bridge_grants;
CREATE POLICY physical_bridge_grant_issue ON v2_voice.callback_physical_bridge_grants
    FOR INSERT TO v2_callback_physical_bridge_grant_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

-- Only this exact predecessor projection crosses into the P10d role.
CREATE OR REPLACE FUNCTION v2_voice.callback_physical_bridge_grant_predecessor(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,
    p_proof_digest bytea,p_anchor_digest bytea,p_v4_grant_digest bytea,p_envelope_digest bytea
)
RETURNS TABLE(switch_core uuid,adapter_boot uuid,station_leg uuid,recipient_leg uuid,
    original_deadline timestamptz,observed_at timestamptz,recorded_at timestamptz,first_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $predecessor$
DECLARE
    source v2_voice.callback_physical_park_proof_preparations%ROWTYPE;
    proof v2_voice.callback_physical_park_proofs%ROWTYPE;
    v4 v2_voice.callback_custody_execution_grants%ROWTYPE;
    current_scope record;
    envelope json;
    inner_proof json;
BEGIN
    IF p_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN RETURN; END IF;
    SELECT s.* INTO source FROM v2_voice.callback_physical_park_proof_preparations AS s
    WHERE (s.tenant_id,s.attempt_id,s.runtime_id)=(p_tenant,p_attempt,p_runtime)
      AND s.proof_source='physical-admission-park-v1' AND s.proof_version=1
      AND s.proof_leaf_fingerprint<>p_leaf AND s.enabled
      AND clock_timestamp()>=s.not_before AND clock_timestamp()<s.not_after
    FOR SHARE OF s;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT h.* INTO proof FROM v2_voice.callback_physical_park_proofs AS h
    WHERE (h.tenant_id,h.attempt_id,h.digest,h.anchor_digest,h.grant_digest,h.envelope_digest)
        =(p_tenant,p_attempt,p_proof_digest,p_anchor_digest,p_v4_grant_digest,p_envelope_digest);
    IF NOT FOUND OR (proof.switch_core,proof.station_leg,proof.recipient_leg,proof.proof_version,proof.native_public_key)
        IS DISTINCT FROM (source.switch_core,source.station_leg,source.recipient_leg,source.proof_version,source.native_public_key)
        OR sha256(proof.canonical_body)<>p_envelope_digest THEN RETURN; END IF;
    BEGIN
        envelope := convert_from(proof.canonical_body,'UTF8')::json;
        inner_proof := envelope->'proof';
        IF (envelope->>'version',envelope->>'proofDigest',envelope->>'anchorDigest',envelope->>'v4GrantDigest')
            IS DISTINCT FROM ('1'::text,encode(p_proof_digest,'hex'),encode(p_anchor_digest,'hex'),encode(p_v4_grant_digest,'hex'))
            OR sha256(convert_to(inner_proof::text,'UTF8')) IS DISTINCT FROM p_proof_digest
            OR (inner_proof->>'observedAt') IS DISTINCT FROM v2_voice.callback_physical_park_wire_clock(proof.observed_at)
            THEN RETURN; END IF;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    SELECT g.* INTO v4 FROM v2_voice.callback_custody_execution_grants AS g
    WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,g.custody_digest)
        =(p_tenant,p_attempt,p_runtime,source.switch_core,source.adapter_boot,source.station_leg,source.recipient_leg,p_anchor_digest);
    IF NOT FOUND OR v2_voice.callback_physical_park_v4(v4) IS DISTINCT FROM p_v4_grant_digest
        OR proof.native_sent_us<extract(epoch FROM v4.granted_at)*1000000
        OR proof.native_commit_us>=extract(epoch FROM v4.execute_until)*1000000
        OR proof.recorded_at<proof.observed_at OR proof.recorded_at>clock_timestamp() THEN RETURN; END IF;
    IF (SELECT count(*) FROM v2_voice.callback_physical_park_proof_sequences AS s
        WHERE (s.tenant_id,s.attempt_id,s.switch_core)=(p_tenant,p_attempt,source.switch_core)
          AND s.sequence IN (proof.answer_sequence,proof.park_sequence))<>2 THEN RETURN; END IF;
    SELECT s.* INTO current_scope FROM v2_voice.callback_physical_park_current(source) AS s;
    IF NOT FOUND OR current_scope.station_park_sequence>=proof.answer_sequence
        OR (inner_proof#>>'{stationPark,tenant}',inner_proof#>>'{stationPark,attempt}',inner_proof#>>'{stationPark,runtime}',
            inner_proof#>>'{stationPark,core}',inner_proof#>>'{stationPark,generation}',inner_proof#>>'{stationPark,park,leg}',
            inner_proof#>>'{stationPark,park,sequence}',inner_proof#>>'{stationPark,park,rawAt}',inner_proof#>>'{stationPark,commitAt}')
            IS DISTINCT FROM (p_tenant::text,p_attempt::text,p_runtime::text,source.switch_core::text,source.adapter_boot::text,
                source.station_leg::text,current_scope.station_park_sequence::text,
                v2_voice.callback_physical_park_wire_clock(current_scope.station_park_raw_at),
                v2_voice.callback_physical_park_wire_clock(current_scope.station_commit_at))
        OR (inner_proof#>>'{admissionScope,nonce}',inner_proof#>>'{admissionScope,capabilityDigest}',
            inner_proof#>>'{admissionScope,originalDeadline}',inner_proof#>>'{admissionScope,effectiveDeadline}',
            inner_proof#>>'{recipientPark,leg}',inner_proof#>>'{recipientPark,sequence}')
            IS DISTINCT FROM (v4.readiness_nonce::text,encode(current_scope.token_digest,'hex'),
                v2_voice.callback_physical_park_wire_clock(v4.original_deadline),
                v2_voice.callback_physical_park_wire_clock(v4.execute_until),source.recipient_leg::text,proof.park_sequence::text)
        THEN RETURN; END IF;
    -- The V4 cutoff proved earlier admission. Current bridge permission
    -- uses the original A and current owner deadlines.
    RETURN QUERY SELECT source.switch_core,source.adapter_boot,source.station_leg,source.recipient_leg,
        v4.original_deadline,proof.observed_at,proof.recorded_at,current_scope.first_until;
END;
$predecessor$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_park_proof_definer;
ALTER FUNCTION v2_voice.callback_physical_bridge_grant_predecessor(bytea,uuid,uuid,uuid,bytea,bytea,bytea,bytea)
    OWNER TO v2_callback_physical_park_proof_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_park_proof_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_physical_bridge_grant_predecessor(bytea,uuid,uuid,uuid,bytea,bytea,bytea,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_bridge_grant_predecessor(bytea,uuid,uuid,uuid,bytea,bytea,bytea,bytea)
    TO v2_callback_physical_bridge_grant_definer;

DO $optional$
BEGIN
    IF to_regclass('v2_voice.callback_bridge_pilot_preparations') IS NOT NULL THEN
        GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_bridge_pilot_preparations TO v2_callback_physical_bridge_grant_definer;
        DROP POLICY IF EXISTS physical_bridge_other_source_read ON v2_voice.callback_bridge_pilot_preparations;
        CREATE POLICY physical_bridge_other_source_read ON v2_voice.callback_bridge_pilot_preparations
            FOR SELECT TO v2_callback_physical_bridge_grant_definer
            USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
    END IF;
END;
$optional$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_issue_callback_physical_bridge_grant(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,
    p_proof_digest bytea,p_anchor_digest bytea,p_v4_grant_digest bytea,p_envelope_digest bytea
)
RETURNS TABLE(outcome text,grant_id uuid,tenant_id uuid,attempt_id uuid,runtime_id uuid,request_id uuid,switch_core uuid,adapter_boot uuid,
    station_leg uuid,recipient_leg uuid,proof_digest bytea,anchor_digest bytea,v4_grant_digest bytea,envelope_digest bytea,
    original_deadline timestamptz,execute_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $issue$
DECLARE
    caller_oid oid;
    prep v2_voice.callback_physical_bridge_grant_preparations%ROWTYPE;
    previous v2_voice.callback_physical_bridge_grants%ROWTYPE;
    exact_scope record;
    new_grant uuid;
    sampled_at timestamptz;
    cutoff timestamptz;
    finished_at timestamptz;
    digest bytea;
BEGIN
    IF SESSION_USER<>'v2_callback_physical_bridge_grant_runtime_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS NULL OR p_attempt IS NULL OR p_runtime IS NULL OR p_request IS NULL THEN RETURN; END IF;
    FOREACH digest IN ARRAY ARRAY[p_leaf,p_proof_digest,p_anchor_digest,p_v4_grant_digest,p_envelope_digest] LOOP
        IF coalesce(octet_length(digest),0)<>32 OR digest=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    END LOOP;
    caller_oid := SESSION_USER::regrole::oid;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grant_preparations AS p
        WHERE (p.tenant_id,p.attempt_id,p.runtime_id,p.grant_role_oid,p.grant_leaf_fingerprint)
            =(p_tenant,p_attempt,p_runtime,caller_oid,p_leaf) AND p.enabled
            AND clock_timestamp()>=p.not_before AND clock_timestamp()<p.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT p.* INTO prep FROM v2_voice.callback_physical_bridge_grant_preparations AS p
    WHERE (p.tenant_id,p.attempt_id,p.runtime_id,p.grant_role_oid,p.grant_leaf_fingerprint)
        =(p_tenant,p_attempt,p_runtime,caller_oid,p_leaf) AND p.enabled
        AND clock_timestamp()>=p.not_before AND clock_timestamp()<p.not_after
    FOR SHARE OF p;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT g.* INTO previous FROM v2_voice.callback_physical_bridge_grants AS g
    WHERE (g.tenant_id,g.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        RETURN QUERY SELECT CASE WHEN (previous.request_id,previous.proof_digest,previous.anchor_digest,
                previous.v4_grant_digest,previous.envelope_digest)
                =(p_request,p_proof_digest,p_anchor_digest,p_v4_grant_digest,p_envelope_digest)
            THEN 'replayed'::text ELSE 'conflict'::text END,
            NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,
            NULL::bytea,NULL::bytea,NULL::bytea,NULL::bytea,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;
    IF p_request<>prep.request_id THEN RETURN; END IF;
    IF to_regclass('v2_voice.callback_bridge_pilot_preparations') IS NOT NULL THEN
        IF NOT has_column_privilege('v2_voice.callback_bridge_pilot_preparations','attempt_id','SELECT')
           OR EXISTS (SELECT FROM v2_voice.callback_bridge_pilot_preparations AS p
              WHERE (p.tenant_id,p.attempt_id)=(p_tenant,p_attempt)) THEN RETURN; END IF;
    END IF;
    SELECT s.* INTO exact_scope FROM v2_voice.callback_physical_bridge_grant_predecessor(
        p_leaf,p_tenant,p_attempt,p_runtime,p_proof_digest,p_anchor_digest,p_v4_grant_digest,p_envelope_digest) AS s;
    IF NOT FOUND THEN RETURN; END IF;
    sampled_at := clock_timestamp();
    cutoff := least(exact_scope.original_deadline,exact_scope.first_until,prep.not_after,
        exact_scope.observed_at+interval '1 second',sampled_at+interval '1 second');
    IF sampled_at<greatest(prep.not_before,exact_scope.recorded_at) OR sampled_at>=cutoff THEN RETURN; END IF;
    new_grant := gen_random_uuid();
    BEGIN
        INSERT INTO v2_voice.callback_physical_bridge_grants (
            tenant_id,attempt_id,grant_id,runtime_id,request_id,switch_core,adapter_boot,station_leg,recipient_leg,
            proof_digest,anchor_digest,v4_grant_digest,envelope_digest,granted_at,original_deadline,execute_until)
        VALUES (p_tenant,p_attempt,new_grant,p_runtime,p_request,exact_scope.switch_core,exact_scope.adapter_boot,
            exact_scope.station_leg,exact_scope.recipient_leg,p_proof_digest,p_anchor_digest,p_v4_grant_digest,p_envelope_digest,
            sampled_at,exact_scope.original_deadline,cutoff);
        finished_at := clock_timestamp();
        IF finished_at<sampled_at OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1012'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1012' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,new_grant,p_tenant,p_attempt,p_runtime,p_request,exact_scope.switch_core,
        exact_scope.adapter_boot,exact_scope.station_leg,exact_scope.recipient_leg,p_proof_digest,p_anchor_digest,
        p_v4_grant_digest,p_envelope_digest,exact_scope.original_deadline,cutoff;
END;
$issue$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_bridge_grant_definer;
ALTER FUNCTION v2_voice.pilot_issue_callback_physical_bridge_grant(bytea,uuid,uuid,uuid,uuid,bytea,bytea,bytea,bytea)
    OWNER TO v2_callback_physical_bridge_grant_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_bridge_grant_definer;
REVOKE ALL ON FUNCTION v2_voice.pilot_issue_callback_physical_bridge_grant(bytea,uuid,uuid,uuid,uuid,bytea,bytea,bytea,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_issue_callback_physical_bridge_grant(bytea,uuid,uuid,uuid,uuid,bytea,bytea,bytea,bytea)
    TO v2_callback_physical_bridge_grant_runtime_qa;
