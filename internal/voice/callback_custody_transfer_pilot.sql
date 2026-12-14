-- Disposable custody pilot. Install after recipient eligibility.
DO $roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['v2_callback_custody_witness','v2_callback_physical_custody_witness',
        'v2_callback_custody_transfer','v2_callback_physical_custody_transfer','v2_callback_custody_definer'] LOOP
        login_role := role_name<>'v2_callback_custody_definer';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
                AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
           OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
                ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback custody role privileges';
        END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_custody_preparations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL,
    recipient_id uuid NOT NULL CHECK (recipient_id<>attempt_id),
    plan_digest bytea NOT NULL CHECK (octet_length(plan_digest)=32 AND plan_digest<>decode(repeat('00',32),'hex')),
    challenge uuid NOT NULL UNIQUE,
    witness_leaf_fingerprint bytea NOT NULL CHECK (octet_length(witness_leaf_fingerprint)=32 AND witness_leaf_fingerprint<>decode(repeat('00',32),'hex')),
    transfer_leaf_fingerprint bytea NOT NULL CHECK (octet_length(transfer_leaf_fingerprint)=32 AND transfer_leaf_fingerprint<>decode(repeat('00',32),'hex')),
    witness_role_oid oid NOT NULL DEFAULT (pg_catalog.to_regrole('v2_callback_custody_witness')::oid),
    transfer_role_oid oid NOT NULL DEFAULT (pg_catalog.to_regrole('v2_callback_custody_transfer')::oid),
    proof_source text NOT NULL DEFAULT 'synthetic-v1',
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_recipient_eligibility_preparations(tenant_id,attempt_id),
    CHECK (witness_leaf_fingerprint<>transfer_leaf_fingerprint AND witness_role_oid<>transfer_role_oid),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
ALTER TABLE v2_voice.callback_custody_preparations ADD COLUMN IF NOT EXISTS readiness_nonce uuid;
ALTER TABLE v2_voice.callback_custody_preparations ADD COLUMN IF NOT EXISTS readiness_digest bytea;
CREATE UNIQUE INDEX IF NOT EXISTS callback_custody_readiness_nonce
    ON v2_voice.callback_custody_preparations (readiness_nonce) WHERE readiness_nonce IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS callback_custody_readiness_digest
    ON v2_voice.callback_custody_preparations (readiness_digest) WHERE readiness_digest IS NOT NULL;
ALTER TABLE v2_voice.callback_custody_preparations DROP CONSTRAINT IF EXISTS callback_custody_preparations_proof_source_check;
ALTER TABLE v2_voice.callback_custody_preparations ADD CONSTRAINT callback_custody_preparations_proof_source_check CHECK (
    ((proof_source='synthetic-v1' AND witness_role_oid=pg_catalog.to_regrole('v2_callback_custody_witness')::oid
      OR proof_source='physical-v1' AND witness_role_oid=pg_catalog.to_regrole('v2_callback_physical_custody_witness')::oid)
       AND readiness_nonce IS NULL AND readiness_digest IS NULL)
    OR (proof_source='physical-admission-v1'
        AND witness_role_oid=pg_catalog.to_regrole('v2_callback_physical_custody_witness')::oid
        AND transfer_role_oid=pg_catalog.to_regrole('v2_callback_physical_custody_transfer')::oid
        AND readiness_nonce IS NOT NULL AND readiness_nonce<>'00000000-0000-0000-0000-000000000000'::uuid
        AND readiness_digest IS NOT NULL AND octet_length(readiness_digest)=32 AND readiness_digest<>decode(repeat('00',32),'hex')));

CREATE TABLE IF NOT EXISTS v2_voice.callback_custody_attestations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    eligibility_id uuid NOT NULL REFERENCES v2_voice.callback_recipient_eligibilities(eligibility_id),
    park_digest bytea NOT NULL,
    station_leg uuid NOT NULL CHECK (station_leg<>attempt_id),
    park_sequence bigint NOT NULL CHECK (park_sequence>0),
    park_raw_at timestamptz NOT NULL,
    park_commit_at timestamptz NOT NULL,
    bound_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 2048),
    digest bytea NOT NULL CHECK (octet_length(digest)=32 AND digest=sha256(canonical_body)),
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_custody_preparations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,park_digest) REFERENCES v2_voice.callback_station_park_checkpoints(tenant_id,attempt_id,digest),
    CHECK (isfinite(park_raw_at) AND isfinite(park_commit_at) AND isfinite(bound_at) AND isfinite(expires_at) AND isfinite(recorded_at)
        AND park_raw_at<=bound_at AND park_commit_at<=bound_at AND bound_at<=recorded_at AND recorded_at<expires_at
        AND expires_at<=bound_at+interval '1 second')
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_custody_transfers (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    request_id uuid NOT NULL,
    eligibility_id uuid NOT NULL UNIQUE REFERENCES v2_voice.callback_recipient_eligibilities(eligibility_id),
    custody_digest bytea NOT NULL,
    switch_core uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    park_sequence bigint NOT NULL CHECK (park_sequence>0),
    park_commit_at timestamptz NOT NULL,
    transferred_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,custody_digest) REFERENCES v2_voice.callback_custody_attestations(tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id) DEFERRABLE INITIALLY DEFERRED,
    CHECK (station_leg<>recipient_leg AND station_leg<>attempt_id AND recipient_leg<>attempt_id),
    CHECK (isfinite(park_commit_at) AND isfinite(transferred_at) AND park_commit_at<=transferred_at)
);

-- The two insert-only slots share a boot-scoped key so an A/B reversal or
-- another tenant cannot reuse a channel already fenced by this pilot.
CREATE TABLE IF NOT EXISTS v2_voice.callback_custody_transfer_legs (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    leg uuid NOT NULL,
    PRIMARY KEY (switch_core,leg),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_custody_transfers(tenant_id,attempt_id)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_custody_execution_grants (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL,
    eligibility_id uuid NOT NULL REFERENCES v2_voice.callback_recipient_eligibilities(eligibility_id),
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    custody_digest bytea NOT NULL,
    readiness_nonce uuid NOT NULL UNIQUE,
    readiness_digest bytea NOT NULL UNIQUE CHECK (octet_length(readiness_digest)=32 AND readiness_digest<>decode(repeat('00',32),'hex')),
    granted_at timestamptz NOT NULL,
    original_deadline timestamptz NOT NULL,
    execute_until timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_custody_transfers(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,custody_digest) REFERENCES v2_voice.callback_custody_attestations(tenant_id,attempt_id,digest),
    CHECK (station_leg<>recipient_leg AND station_leg<>attempt_id AND recipient_leg<>attempt_id),
    CHECK (isfinite(granted_at) AND isfinite(original_deadline) AND isfinite(execute_until)
        AND granted_at<execute_until AND execute_until<=original_deadline)
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_custody_history() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    IF TG_OP='UPDATE' AND TG_TABLE_NAME='callback_custody_preparations' THEN
        IF (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    END IF;
    RAISE EXCEPTION 'callback custody history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_custody_history() FROM PUBLIC;

DO $tables$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_custody_preparations'::regclass,'v2_voice.callback_custody_attestations'::regclass,
        'v2_voice.callback_custody_transfers'::regclass,'v2_voice.callback_custody_transfer_legs'::regclass,
        'v2_voice.callback_custody_execution_grants'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_custody_witness,v2_callback_custody_transfer,v2_callback_physical_custody_witness,
            v2_callback_physical_custody_transfer',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_custody_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS callback_custody_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_custody_read ON %s FOR SELECT TO v2_callback_custody_definer USING (%s)',relation,tenant_scope);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_callback_custody_history ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_callback_custody_history BEFORE UPDATE OR DELETE ON %s FOR EACH ROW
            EXECUTE FUNCTION v2_voice.preserve_callback_custody_history()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_callback_custody_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_callback_custody_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT
            EXECUTE FUNCTION v2_voice.preserve_callback_custody_history()',relation);
        IF relation<>'v2_voice.callback_custody_preparations'::regclass THEN
            EXECUTE format('GRANT INSERT ON %s TO v2_callback_custody_definer',relation);
            EXECUTE format('DROP POLICY IF EXISTS callback_custody_insert ON %s',relation);
            EXECUTE format('CREATE POLICY callback_custody_insert ON %s FOR INSERT TO v2_callback_custody_definer WITH CHECK (%s)',
                relation,tenant_scope);
        END IF;
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_recipient_eligibility_preparations'::regclass,
        'v2_voice.callback_recipient_eligibilities'::regclass,'v2_voice.callback_station_park_checkpoints'::regclass,
        'v2_voice.callback_station_service_intents'::regclass,'v2_voice.callback_station_service_evidence'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_custody_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_custody_read ON %s FOR SELECT TO v2_callback_custody_definer USING (%s)',relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_custody_preparations'::regclass,
        'v2_voice.callback_recipient_eligibility_preparations'::regclass,'v2_voice.callback_station_service_intents'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_custody_lock ON %s',relation);
        EXECUTE format('CREATE POLICY callback_custody_lock ON %s FOR UPDATE TO v2_callback_custody_definer USING (%s) WITH CHECK (false)',
            relation,tenant_scope);
        EXECUTE format('GRANT UPDATE (enabled) ON %s TO v2_callback_custody_definer',relation);
    END LOOP;
END;
$tables$;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_custody_witness,v2_callback_custody_transfer,v2_callback_physical_custody_witness,
    v2_callback_physical_custody_transfer,v2_callback_custody_definer;

-- Reauthorize only the original owner lease of an exact held physical join.
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg,granted_at,original_deadline)
    ON v2_voice.callback_custody_execution_grants TO v2_callback_browser_link_definer;
GRANT SELECT (station_leg,recipient_leg,claimed_at,bridge_claimed_at,station_terminal_seq,recipient_terminal_seq,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_browser_link_definer;
DROP POLICY IF EXISTS callback_custody_owner_lease ON v2_voice.callback_custody_execution_grants;
CREATE POLICY callback_custody_owner_lease ON v2_voice.callback_custody_execution_grants
    FOR SELECT TO v2_callback_browser_link_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,browser_request_id,browser_revision,
    bound_epoch,request_id,recipient_id,enabled,not_before,not_after)
    ON v2_voice.callback_recipient_eligibility_preparations TO v2_callback_custody_definer;
GRANT SELECT (tenant_id,attempt_id,eligibility_id,request_id,recipient_id,park_digest,issued_at,expires_at)
    ON v2_voice.callback_recipient_eligibilities TO v2_callback_custody_definer;
GRANT SELECT (tenant_id,attempt_id,switch_core,station_leg,sequence,raw_at,commit_at,observed_at,digest,recorded_at)
    ON v2_voice.callback_station_park_checkpoints TO v2_callback_custody_definer;
GRANT SELECT (tenant_id,attempt_id,claim_mode) ON v2_voice.callback_station_service_intents TO v2_callback_custody_definer;
GRANT SELECT (tenant_id,attempt_id,switch_core,leg) ON v2_voice.callback_station_service_evidence TO v2_callback_custody_definer;
GRANT SELECT (tenant_id,attempt_id,switch_core,station_leg,runtime_id,deadline) ON v2_voice.callback_station_claims TO v2_callback_custody_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg),INSERT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_custody_definer;
GRANT EXECUTE ON FUNCTION v2_voice.callback_recipient_live_browser_scope(uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,bigint)
    TO v2_callback_custody_definer;
DROP POLICY IF EXISTS callback_custody_insert ON v2_voice.callback_joined_attempts;
CREATE POLICY callback_custody_insert ON v2_voice.callback_joined_attempts FOR INSERT TO v2_callback_custody_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE OR REPLACE FUNCTION v2_voice.guard_callback_custody_join() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO ''
AS $guard$
BEGIN
    IF TG_OP<>'INSERT' THEN
        PERFORM set_config('app.current_tenant',OLD.tenant_id::text,true);
        IF EXISTS (SELECT FROM v2_voice.callback_custody_transfers AS moved
            WHERE moved.tenant_id=OLD.tenant_id AND moved.attempt_id=OLD.attempt_id) THEN
            RAISE EXCEPTION 'transferred callback custody is retained' USING ERRCODE='23514';
        END IF;
        IF TG_OP='DELETE' THEN RETURN OLD; END IF;
    END IF;
    PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
    IF EXISTS (SELECT FROM v2_voice.callback_station_service_intents AS intent
            WHERE intent.tenant_id=NEW.tenant_id AND intent.attempt_id=NEW.attempt_id AND intent.claim_mode='browser') THEN
        IF TG_OP<>'INSERT' OR NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers AS moved
            WHERE (moved.tenant_id,moved.attempt_id,moved.station_leg,moved.recipient_leg,moved.park_sequence,
                moved.park_commit_at,moved.transferred_at)=(NEW.tenant_id,NEW.attempt_id,NEW.station_leg,NEW.recipient_leg,
                NEW.park_seq,NEW.park_at,NEW.claimed_at))
           OR num_nonnulls(NEW.bridge_claimed_at,NEW.bridge_seq,NEW.bridge_at,NEW.station_terminal_seq,NEW.station_terminal_at,
                NEW.recipient_terminal_seq,NEW.recipient_terminal_at,NEW.final_outcome,NEW.finalized_at)>0 THEN
            RAISE EXCEPTION 'browser callback join requires exact custody transfer' USING ERRCODE='23514';
        END IF;
    END IF;
    RETURN NEW;
END;
$guard$;

CREATE OR REPLACE FUNCTION v2_voice.lock_callback_custody_preparation(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS SETOF v2_voice.callback_custody_preparations
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $lock_prep$
DECLARE
    caller_oid oid := SESSION_USER::regrole::oid;
    is_witness boolean := SESSION_USER IN ('v2_callback_custody_witness','v2_callback_physical_custody_witness');
    expected_sources text[] := CASE SESSION_USER
        WHEN 'v2_callback_physical_custody_witness' THEN ARRAY['physical-v1','physical-admission-v1']
        WHEN 'v2_callback_physical_custody_transfer' THEN ARRAY['physical-admission-v1']
        WHEN 'v2_callback_custody_witness' THEN ARRAY['synthetic-v1']
        WHEN 'v2_callback_custody_transfer' THEN ARRAY['synthetic-v1']
        ELSE ARRAY[]::text[]
    END;
BEGIN
    IF current_setting('transaction_isolation')<>'read committed'
       OR cardinality(expected_sources)=0
       OR coalesce(octet_length(p_leaf),0)<>32 OR p_tenant IS NULL OR p_attempt IS NULL OR p_runtime IS NULL THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_custody_preparations AS prep
        WHERE (prep.tenant_id,prep.attempt_id,prep.runtime_id)=(p_tenant,p_attempt,p_runtime) AND prep.enabled AND prep.proof_source=ANY(expected_sources)
          AND (p_leaf,caller_oid)=(CASE WHEN is_witness THEN prep.witness_leaf_fingerprint ELSE prep.transfer_leaf_fingerprint END,
                CASE WHEN is_witness THEN prep.witness_role_oid ELSE prep.transfer_role_oid END)
          AND clock_timestamp()>=prep.not_before AND clock_timestamp()<prep.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    RETURN QUERY SELECT prep.* FROM v2_voice.callback_custody_preparations AS prep
      WHERE (prep.tenant_id,prep.attempt_id,prep.runtime_id)=(p_tenant,p_attempt,p_runtime) AND prep.enabled AND prep.proof_source=ANY(expected_sources)
        AND (p_leaf,caller_oid)=(CASE WHEN is_witness THEN prep.witness_leaf_fingerprint ELSE prep.transfer_leaf_fingerprint END,
                CASE WHEN is_witness THEN prep.witness_role_oid ELSE prep.transfer_role_oid END)
        AND clock_timestamp()>=prep.not_before AND clock_timestamp()<prep.not_after FOR SHARE OF prep;
END;
$lock_prep$;

CREATE OR REPLACE FUNCTION v2_voice.callback_custody_current(p v2_voice.callback_custody_preparations,p_eligibility uuid)
RETURNS TABLE(switch_core uuid,adapter_boot uuid,observation_id uuid,park_digest bytea,station_leg uuid,park_sequence bigint,
    park_raw_at timestamptz,park_commit_at timestamptz,park_recorded_at timestamptz,eligibility_issued_at timestamptz,deadline timestamptz)
LANGUAGE sql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $current$
    SELECT r.switch_core,r.adapter_boot,r.observation_id,k.digest,k.station_leg,k.sequence,k.raw_at,k.commit_at,k.recorded_at,
        e.issued_at,least(x.deadline,x.ready_until,e.expires_at,r.not_after,(p).not_after,k.observed_at+interval '2 seconds')
    FROM v2_voice.callback_recipient_eligibility_preparations AS r
    JOIN v2_voice.callback_recipient_eligibilities AS e ON e.tenant_id=r.tenant_id AND e.attempt_id=r.attempt_id
    JOIN v2_voice.callback_station_park_checkpoints AS k ON k.tenant_id=e.tenant_id AND k.attempt_id=e.attempt_id AND k.digest=e.park_digest
    CROSS JOIN LATERAL v2_voice.callback_recipient_live_browser_scope(r.tenant_id,r.attempt_id,r.runtime_id,r.switch_core,
        r.adapter_boot,r.observation_id,r.browser_request_id,r.browser_revision,r.bound_epoch) AS x
    WHERE (r.tenant_id,r.attempt_id,r.runtime_id,r.request_id,r.recipient_id)=((p).tenant_id,(p).attempt_id,(p).runtime_id,(p).request_id,(p).recipient_id)
      AND (e.eligibility_id,e.request_id,e.recipient_id)=(p_eligibility,(p).request_id,(p).recipient_id)
      AND r.enabled AND clock_timestamp()>=r.not_before AND clock_timestamp()<r.not_after
      AND (p).recipient_id<>k.station_leg AND k.switch_core=r.switch_core AND k.raw_at>=x.claim_issued_at AND k.commit_at>=x.claim_issued_at
      AND k.recorded_at<=e.issued_at AND e.issued_at<=clock_timestamp()
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence AS evidence
          WHERE evidence.tenant_id=r.tenant_id AND (evidence.attempt_id=r.attempt_id OR
            (evidence.switch_core=r.switch_core AND evidence.leg IN (k.station_leg,(p).recipient_id))))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts AS j JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
          WHERE j.tenant_id=r.tenant_id AND c.switch_core=r.switch_core AND
            (j.station_leg IN (k.station_leg,(p).recipient_id) OR j.recipient_leg IN (k.station_leg,(p).recipient_id)))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims AS c
          WHERE c.tenant_id=r.tenant_id AND c.switch_core=r.switch_core AND c.station_leg IN (k.station_leg,(p).recipient_id))
    FOR SHARE OF r
$current$;

CREATE OR REPLACE FUNCTION v2_voice.record_callback_custody_attestation(p_leaf bytea,p_body bytea,p_digest bytea)
RETURNS TABLE(outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $attest$
DECLARE
    prep v2_voice.callback_custody_preparations%ROWTYPE;
    prior v2_voice.callback_custody_attestations%ROWTYPE;
    scope record;
    body jsonb;
    input_tenant uuid;
    input_attempt uuid;
    input_runtime uuid;
    input_core uuid;
    input_adapter uuid;
    input_observation uuid;
    input_station uuid;
    input_recipient uuid;
    input_sequence bigint;
    input_raw_at timestamptz;
    input_commit_at timestamptz;
    input_park_digest bytea;
    input_eligibility uuid;
    input_plan_digest bytea;
    input_challenge uuid;
    input_bound_at timestamptz;
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    sampled_now timestamptz;
    finished_at timestamptz;
    cutoff timestamptz;
    clock_value timestamptz;
    clocks text[] := ARRAY[]::text[];
    expected_body bytea;
BEGIN
    IF SESSION_USER NOT IN ('v2_callback_custody_witness','v2_callback_physical_custody_witness') OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 2048
       OR coalesce(octet_length(p_digest),0)<>32 OR sha256(p_body)<>p_digest THEN RETURN; END IF;
    BEGIN
        body := convert_from(p_body,'UTF8')::jsonb;
        input_tenant := (body->>'tenant')::uuid;
        input_attempt := (body->>'attempt')::uuid;
        input_runtime := (body->>'runtime')::uuid;
        input_core := (body->>'switchCore')::uuid;
        input_adapter := (body->>'adapterBoot')::uuid;
        input_observation := (body->>'observationId')::uuid;
        input_station := (body->>'station')::uuid;
        input_recipient := (body->>'recipient')::uuid;
        input_sequence := (body->>'parkSequence')::bigint;
        input_raw_at := (body->>'parkRawAt')::timestamptz;
        input_commit_at := (body->>'parkCommitAt')::timestamptz;
        input_park_digest := decode(body->>'parkDigest','hex');
        input_eligibility := (body->>'eligibilityId')::uuid;
        input_plan_digest := decode(body->>'planDigest','hex');
        input_challenge := (body->>'challenge')::uuid;
        input_bound_at := (body->>'boundAt')::timestamptz;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    IF zero_uuid IN (coalesce(input_tenant,zero_uuid),coalesce(input_attempt,zero_uuid),coalesce(input_runtime,zero_uuid),
        coalesce(input_core,zero_uuid),coalesce(input_adapter,zero_uuid),coalesce(input_observation,zero_uuid),
        coalesce(input_station,zero_uuid),coalesce(input_recipient,zero_uuid),coalesce(input_eligibility,zero_uuid),coalesce(input_challenge,zero_uuid))
       OR input_station IN (input_attempt,input_recipient) OR input_recipient=input_attempt OR coalesce(input_sequence,0)<=0
       OR coalesce(octet_length(input_park_digest),0)<>32 OR coalesce(octet_length(input_plan_digest),0)<>32 THEN RETURN; END IF;
    FOREACH clock_value IN ARRAY ARRAY[input_raw_at,input_commit_at,input_bound_at] LOOP
        IF clock_value IS NULL OR NOT isfinite(clock_value) OR clock_value<='1970-01-01T00:00:00Z'::timestamptz
           OR extract(year FROM clock_value AT TIME ZONE 'UTC')>9999 THEN RETURN; END IF;
        clocks := array_append(clocks,to_char(clock_value AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
            coalesce('.' || nullif(rtrim(to_char(clock_value AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z');
    END LOOP;
    IF input_bound_at<input_raw_at OR input_bound_at<input_commit_at THEN RETURN; END IF;
    expected_body := convert_to(regexp_replace(json_build_object('tenant',input_tenant,'attempt',input_attempt,'runtime',input_runtime,
        'switchCore',input_core,'adapterBoot',input_adapter,'observationId',input_observation,'station',input_station,
        'recipient',input_recipient,'parkSequence',input_sequence,'parkRawAt',clocks[1],'parkCommitAt',clocks[2],
        'parkDigest',encode(input_park_digest,'hex'),'eligibilityId',input_eligibility,'planDigest',encode(input_plan_digest,'hex'),
        'challenge',input_challenge,'boundAt',clocks[3])::text,'[[:space:]]','','g'),'UTF8');
    IF p_body<>expected_body THEN RETURN; END IF;

    SELECT u.* INTO prep FROM v2_voice.lock_callback_custody_preparation(p_leaf,input_tenant,input_attempt,input_runtime) AS u;
    IF NOT FOUND OR (prep.recipient_id,prep.plan_digest,prep.challenge)<>(input_recipient,input_plan_digest,input_challenge) THEN RETURN; END IF;
    SELECT a.* INTO prior FROM v2_voice.callback_custody_attestations AS a WHERE a.tenant_id=input_tenant AND a.attempt_id=input_attempt;
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        IF prior.canonical_body=p_body AND prior.digest=p_digest THEN
            RETURN QUERY SELECT 'replayed'::text,prior.digest,prior.recorded_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;
    SELECT x.* INTO scope FROM v2_voice.callback_custody_current(prep,input_eligibility) AS x;
    IF NOT FOUND OR (scope.switch_core,scope.adapter_boot,scope.observation_id,scope.park_digest,scope.station_leg,
        scope.park_sequence,scope.park_raw_at,scope.park_commit_at)<>(input_core,input_adapter,input_observation,input_park_digest,
        input_station,input_sequence,input_raw_at,input_commit_at) THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    cutoff := least(scope.deadline,input_bound_at+interval '1 second');
    IF input_bound_at<greatest(scope.park_recorded_at,prep.not_before) OR input_bound_at>sampled_now OR sampled_now>=cutoff THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_custody_attestations (tenant_id,attempt_id,eligibility_id,park_digest,station_leg,
            park_sequence,park_raw_at,park_commit_at,bound_at,expires_at,canonical_body,digest,recorded_at)
        VALUES (input_tenant,input_attempt,input_eligibility,input_park_digest,input_station,input_sequence,input_raw_at,
            input_commit_at,input_bound_at,cutoff,p_body,p_digest,sampled_now);
        finished_at := clock_timestamp();
        IF finished_at<sampled_now OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1010'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1010' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,p_digest,sampled_now;
END;
$attest$;

CREATE OR REPLACE FUNCTION v2_voice.insert_callback_custody_transfer_rows(
    p_tenant uuid,p_attempt uuid,p_request uuid,p_eligibility uuid,p_custody_digest bytea,p_core uuid,p_station uuid,
    p_recipient uuid,p_park_sequence bigint,p_park_commit_at timestamptz,p_transferred_at timestamptz
)
RETURNS void
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $insert_transfer$
BEGIN
    INSERT INTO v2_voice.callback_custody_transfers (tenant_id,attempt_id,request_id,eligibility_id,custody_digest,
        switch_core,station_leg,recipient_leg,park_sequence,park_commit_at,transferred_at)
    VALUES (p_tenant,p_attempt,p_request,p_eligibility,p_custody_digest,p_core,p_station,p_recipient,p_park_sequence,p_park_commit_at,p_transferred_at);
    INSERT INTO v2_voice.callback_custody_transfer_legs (tenant_id,attempt_id,switch_core,leg)
      SELECT p_tenant,p_attempt,p_core,protected.leg FROM (VALUES (p_station),(p_recipient)) AS protected(leg) ORDER BY protected.leg;
    INSERT INTO v2_voice.callback_joined_attempts (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
    VALUES (p_tenant,p_attempt,p_station,p_recipient,p_park_sequence,p_park_commit_at,p_transferred_at);
END;
$insert_transfer$;

CREATE OR REPLACE FUNCTION v2_voice.transfer_callback_custody(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,p_eligibility uuid,p_custody_digest bytea
)
RETURNS TABLE(outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $transfer$
DECLARE
    prep v2_voice.callback_custody_preparations%ROWTYPE;
    proof v2_voice.callback_custody_attestations%ROWTYPE;
    prior v2_voice.callback_custody_transfers%ROWTYPE;
    scope record;
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    sampled_now timestamptz;
    finished_at timestamptz;
    cutoff timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_custody_transfer' OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),
        coalesce(p_runtime,zero_uuid),coalesce(p_request,zero_uuid),coalesce(p_eligibility,zero_uuid))
       OR coalesce(octet_length(p_custody_digest),0)<>32 THEN RETURN; END IF;
    SELECT u.* INTO prep FROM v2_voice.lock_callback_custody_preparation(p_leaf,p_tenant,p_attempt,p_runtime) AS u;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT x.* INTO prior FROM v2_voice.callback_custody_transfers AS x WHERE x.tenant_id=p_tenant AND x.attempt_id=p_attempt;
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        RETURN QUERY SELECT (CASE WHEN (prior.request_id,prior.eligibility_id,prior.custody_digest)=(p_request,p_eligibility,p_custody_digest)
            THEN 'replayed' ELSE 'conflict' END)::text;
        RETURN;
    END IF;
    IF prep.request_id<>p_request THEN RETURN; END IF;
    SELECT a.* INTO proof FROM v2_voice.callback_custody_attestations AS a WHERE a.tenant_id=p_tenant AND a.attempt_id=p_attempt
      AND a.eligibility_id=p_eligibility AND a.digest=p_custody_digest;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT x.* INTO scope FROM v2_voice.callback_custody_current(prep,p_eligibility) AS x;
    IF NOT FOUND OR (scope.park_digest,scope.station_leg,scope.park_sequence,scope.park_raw_at,scope.park_commit_at)
        <>(proof.park_digest,proof.station_leg,proof.park_sequence,proof.park_raw_at,proof.park_commit_at) THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    cutoff := least(scope.deadline,proof.expires_at);
    IF sampled_now<greatest(prep.not_before,proof.recorded_at) OR sampled_now>=cutoff THEN RETURN; END IF;
    BEGIN
        PERFORM v2_voice.insert_callback_custody_transfer_rows(p_tenant,p_attempt,p_request,p_eligibility,p_custody_digest,scope.switch_core,
            scope.station_leg,prep.recipient_id,scope.park_sequence,scope.park_commit_at,sampled_now);
        finished_at := clock_timestamp();
        IF finished_at<sampled_now OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1010'; END IF;
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text;
        RETURN;
    WHEN SQLSTATE 'P1010' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text;
END;
$transfer$;

CREATE OR REPLACE FUNCTION v2_voice.transfer_callback_custody_physical(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,p_eligibility uuid,p_custody_digest bytea,
    p_readiness_nonce uuid,p_readiness_proof bytea
)
RETURNS TABLE(outcome text,tenant_id uuid,attempt_id uuid,runtime_id uuid,request_id uuid,eligibility_id uuid,switch_core uuid,
    adapter_boot uuid,station_leg uuid,recipient_leg uuid,custody_digest bytea,readiness_nonce uuid,readiness_digest bytea,
    original_deadline timestamptz,execute_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $physical_transfer$
DECLARE
    prep v2_voice.callback_custody_preparations%ROWTYPE;
    proof v2_voice.callback_custody_attestations%ROWTYPE;
    prior v2_voice.callback_custody_execution_grants%ROWTYPE;
    scope record;
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    sampled_now timestamptz;
    finished_at timestamptz;
    cutoff timestamptz;
    station_deadline timestamptz;
    proof_digest bytea;
BEGIN
    IF SESSION_USER<>'v2_callback_physical_custody_transfer' OR
       zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),coalesce(p_runtime,zero_uuid),
          coalesce(p_request,zero_uuid),coalesce(p_eligibility,zero_uuid),coalesce(p_readiness_nonce,zero_uuid))
       OR coalesce(octet_length(p_custody_digest),0)<>32 OR coalesce(octet_length(p_readiness_proof),0)<>32
       OR p_readiness_proof=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    proof_digest := sha256(p_readiness_proof);
    SELECT u.* INTO prep FROM v2_voice.lock_callback_custody_preparation(p_leaf,p_tenant,p_attempt,p_runtime) AS u;
    IF NOT FOUND OR (prep.readiness_nonce,prep.readiness_digest) IS DISTINCT FROM (p_readiness_nonce,proof_digest) THEN RETURN; END IF;

    SELECT g.* INTO prior FROM v2_voice.callback_custody_execution_grants AS g
        WHERE g.tenant_id=p_tenant AND g.attempt_id=p_attempt;
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        RETURN QUERY SELECT (CASE WHEN (prior.runtime_id,prior.request_id,prior.eligibility_id,prior.custody_digest,
                prior.readiness_nonce,prior.readiness_digest)=(p_runtime,p_request,p_eligibility,p_custody_digest,p_readiness_nonce,proof_digest)
            THEN 'replayed' ELSE 'conflict' END)::text,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,
            NULL::uuid,NULL::uuid,NULL::bytea,NULL::uuid,NULL::bytea,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;

    IF prep.request_id<>p_request THEN RETURN; END IF;
    SELECT a.* INTO proof FROM v2_voice.callback_custody_attestations AS a
      WHERE a.tenant_id=p_tenant AND a.attempt_id=p_attempt AND a.eligibility_id=p_eligibility AND a.digest=p_custody_digest;
    IF NOT FOUND OR clock_timestamp()>=proof.expires_at THEN RETURN; END IF;
    SELECT x.* INTO scope FROM v2_voice.callback_custody_current(prep,p_eligibility) AS x;
    IF NOT FOUND OR (scope.park_digest,scope.station_leg,scope.park_sequence,scope.park_raw_at,scope.park_commit_at)
        <>(proof.park_digest,proof.station_leg,proof.park_sequence,proof.park_raw_at,proof.park_commit_at) THEN RETURN; END IF;
    SELECT c.deadline INTO station_deadline FROM v2_voice.callback_station_claims AS c
      WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core)=(p_tenant,p_attempt,p_runtime,scope.switch_core);
    IF NOT FOUND OR NOT isfinite(station_deadline) THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    cutoff := least(station_deadline,scope.deadline,proof.expires_at);
    IF sampled_now<greatest(prep.not_before,proof.recorded_at) OR sampled_now>=cutoff THEN RETURN; END IF;

    BEGIN
        PERFORM v2_voice.insert_callback_custody_transfer_rows(p_tenant,p_attempt,p_request,p_eligibility,p_custody_digest,scope.switch_core,
            scope.station_leg,prep.recipient_id,scope.park_sequence,scope.park_commit_at,sampled_now);
        INSERT INTO v2_voice.callback_custody_execution_grants (tenant_id,attempt_id,runtime_id,request_id,eligibility_id,switch_core,adapter_boot,
            station_leg,recipient_leg,custody_digest,readiness_nonce,readiness_digest,granted_at,original_deadline,execute_until)
        VALUES (p_tenant,p_attempt,p_runtime,p_request,p_eligibility,scope.switch_core,scope.adapter_boot,scope.station_leg,prep.recipient_id,
            p_custody_digest,p_readiness_nonce,proof_digest,sampled_now,station_deadline,cutoff);
        finished_at := clock_timestamp();
        IF finished_at<sampled_now OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1010'; END IF;
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,
            NULL::uuid,NULL::uuid,NULL::bytea,NULL::uuid,NULL::bytea,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    WHEN SQLSTATE 'P1010' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,p_tenant,p_attempt,p_runtime,p_request,p_eligibility,scope.switch_core,scope.adapter_boot,
        scope.station_leg,prep.recipient_id,p_custody_digest,p_readiness_nonce,proof_digest,station_deadline,cutoff;
END;
$physical_transfer$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_custody_definer;
ALTER FUNCTION v2_voice.guard_callback_custody_join() OWNER TO v2_callback_custody_definer;
ALTER FUNCTION v2_voice.lock_callback_custody_preparation(bytea,uuid,uuid,uuid) OWNER TO v2_callback_custody_definer;
ALTER FUNCTION v2_voice.callback_custody_current(v2_voice.callback_custody_preparations,uuid) OWNER TO v2_callback_custody_definer;
ALTER FUNCTION v2_voice.record_callback_custody_attestation(bytea,bytea,bytea) OWNER TO v2_callback_custody_definer;
ALTER FUNCTION v2_voice.insert_callback_custody_transfer_rows(uuid,uuid,uuid,uuid,bytea,uuid,uuid,uuid,bigint,timestamptz,timestamptz)
    OWNER TO v2_callback_custody_definer;
ALTER FUNCTION v2_voice.transfer_callback_custody(bytea,uuid,uuid,uuid,uuid,uuid,bytea) OWNER TO v2_callback_custody_definer;
ALTER FUNCTION v2_voice.transfer_callback_custody_physical(bytea,uuid,uuid,uuid,uuid,uuid,bytea,uuid,bytea) OWNER TO v2_callback_custody_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_custody_definer;
REVOKE ALL ON FUNCTION v2_voice.guard_callback_custody_join() FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.lock_callback_custody_preparation(bytea,uuid,uuid,uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.callback_custody_current(v2_voice.callback_custody_preparations,uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.record_callback_custody_attestation(bytea,bytea,bytea) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.insert_callback_custody_transfer_rows(uuid,uuid,uuid,uuid,bytea,uuid,uuid,uuid,bigint,timestamptz,timestamptz) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.transfer_callback_custody(bytea,uuid,uuid,uuid,uuid,uuid,bytea) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.transfer_callback_custody_physical(bytea,uuid,uuid,uuid,uuid,uuid,bytea,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.record_callback_custody_attestation(bytea,bytea,bytea)
    TO v2_callback_custody_witness,v2_callback_physical_custody_witness;
GRANT EXECUTE ON FUNCTION v2_voice.transfer_callback_custody(bytea,uuid,uuid,uuid,uuid,uuid,bytea) TO v2_callback_custody_transfer;
GRANT EXECUTE ON FUNCTION v2_voice.transfer_callback_custody_physical(bytea,uuid,uuid,uuid,uuid,uuid,bytea,uuid,bytea)
    TO v2_callback_physical_custody_transfer;

DROP TRIGGER IF EXISTS guard_callback_custody_join ON v2_voice.callback_joined_attempts;
CREATE TRIGGER guard_callback_custody_join BEFORE INSERT OR UPDATE OR DELETE ON v2_voice.callback_joined_attempts
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_callback_custody_join();
