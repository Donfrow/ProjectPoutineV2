-- Optional recipient authorization pilot. Apply after the browser station link.
DO $roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['v2_callback_park_witness','v2_callback_recipient_eligibility',
        'v2_callback_recipient_eligibility_definer'] LOOP
        login_role := role_name<>'v2_callback_recipient_eligibility_definer';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
                AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
                ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback recipient eligibility role privileges';
        END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_recipient_eligibility_preparations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    observation_id uuid NOT NULL,
    browser_request_id uuid NOT NULL,
    browser_revision bigint NOT NULL CHECK (browser_revision>0),
    bound_epoch bigint NOT NULL CHECK (bound_epoch>0),
    challenge uuid NOT NULL UNIQUE,
    recipient_id uuid NOT NULL CHECK (recipient_id<>attempt_id),
    request_id uuid NOT NULL,
    witness_leaf_fingerprint bytea NOT NULL,
    control_leaf_fingerprint bytea NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (switch_core,recipient_id),
    UNIQUE (tenant_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id,runtime_id) REFERENCES v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after),
    CHECK (octet_length(witness_leaf_fingerprint)=32 AND witness_leaf_fingerprint<>decode(repeat('00',32),'hex')),
    CHECK (octet_length(control_leaf_fingerprint)=32 AND control_leaf_fingerprint<>decode(repeat('00',32),'hex')),
    CHECK (witness_leaf_fingerprint<>control_leaf_fingerprint)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_station_park_checkpoints (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    station_leg uuid NOT NULL CHECK (station_leg<>attempt_id),
    sequence bigint NOT NULL CHECK (sequence>0),
    raw_at timestamptz NOT NULL,
    commit_at timestamptz NOT NULL,
    observed_at timestamptz NOT NULL,
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 2048),
    digest bytea NOT NULL CHECK (octet_length(digest)=32 AND digest=sha256(canonical_body)),
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (switch_core,sequence),
    UNIQUE (switch_core,station_leg),
    UNIQUE (tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_recipient_eligibility_preparations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_station_claims(tenant_id,attempt_id),
    CHECK (isfinite(raw_at) AND isfinite(commit_at) AND isfinite(observed_at) AND isfinite(recorded_at)
        AND raw_at<=observed_at AND commit_at<=observed_at AND observed_at<=recorded_at
        AND recorded_at<observed_at+interval '2 seconds')
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_recipient_eligibilities (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    eligibility_id uuid NOT NULL UNIQUE,
    recipient_id uuid NOT NULL,
    request_id uuid NOT NULL,
    park_digest bytea NOT NULL,
    issued_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,park_digest) REFERENCES v2_voice.callback_station_park_checkpoints(tenant_id,attempt_id,digest),
    CHECK (isfinite(issued_at) AND isfinite(expires_at) AND issued_at<expires_at)
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_recipient_eligibility_history() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    IF TG_OP='UPDATE' AND TG_TABLE_NAME='callback_recipient_eligibility_preparations' THEN
        IF (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    END IF;
    RAISE EXCEPTION 'callback recipient authorization history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_recipient_eligibility_history() FROM PUBLIC;

DO $tables$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_recipient_eligibility_preparations'::regclass,
        'v2_voice.callback_station_park_checkpoints'::regclass,'v2_voice.callback_recipient_eligibilities'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_park_witness,v2_callback_recipient_eligibility',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_recipient_eligibility_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS recipient_eligibility_read ON %s',relation);
        EXECUTE format('CREATE POLICY recipient_eligibility_read ON %s FOR SELECT TO v2_callback_recipient_eligibility_definer USING (%s)',relation,tenant_scope);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_recipient_eligibility_history ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_recipient_eligibility_history BEFORE UPDATE OR DELETE ON %s FOR EACH ROW
            EXECUTE FUNCTION v2_voice.preserve_callback_recipient_eligibility_history()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_recipient_eligibility_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_recipient_eligibility_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT
            EXECUTE FUNCTION v2_voice.preserve_callback_recipient_eligibility_history()',relation);
        IF relation='v2_voice.callback_recipient_eligibility_preparations'::regclass THEN
            EXECUTE format('DROP POLICY IF EXISTS recipient_eligibility_lock ON %s',relation);
            EXECUTE format('CREATE POLICY recipient_eligibility_lock ON %s FOR UPDATE TO v2_callback_recipient_eligibility_definer
                USING (%s) WITH CHECK (false)',relation,tenant_scope);
        ELSE
            EXECUTE format('GRANT INSERT ON %s TO v2_callback_recipient_eligibility_definer',relation);
            EXECUTE format('DROP POLICY IF EXISTS recipient_eligibility_insert ON %s',relation);
            EXECUTE format('CREATE POLICY recipient_eligibility_insert ON %s FOR INSERT TO v2_callback_recipient_eligibility_definer WITH CHECK (%s)',
                relation,tenant_scope);
        END IF;
    END LOOP;
END;
$tables$;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_park_witness,v2_callback_recipient_eligibility,v2_callback_recipient_eligibility_definer;
GRANT UPDATE (enabled) ON v2_voice.callback_recipient_eligibility_preparations TO v2_callback_recipient_eligibility_definer;
GRANT SELECT (tenant_id,attempt_id,kind) ON v2_voice.callback_station_service_evidence TO v2_callback_recipient_eligibility_definer;
DROP POLICY IF EXISTS recipient_eligibility_terminal_read ON v2_voice.callback_station_service_evidence;
CREATE POLICY recipient_eligibility_terminal_read ON v2_voice.callback_station_service_evidence
    FOR SELECT TO v2_callback_recipient_eligibility_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND kind='station_terminal');

-- Keep the saved session and broader P7 table authority inside its original definer.
-- Callers hold the tenant lock before asking for this projection.
CREATE OR REPLACE FUNCTION v2_voice.callback_recipient_live_browser_scope(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_core uuid,p_adapter uuid,p_observation uuid,
    p_browser_request uuid,p_browser_revision bigint,p_epoch bigint
)
RETURNS TABLE(claim_issued_at timestamptz,deadline timestamptz,ready_until timestamptz)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
AS $live_scope$
    SELECT x.claim_issued_at,x.deadline,l.ready_until
    FROM v2_voice.callback_browser_station_link_current(p_tenant,p_attempt,p_runtime,p_epoch) AS x
    JOIN v2_voice.callback_browser_station_links AS l ON l.tenant_id=p_tenant AND l.attempt_id=p_attempt AND l.runtime_id=p_runtime
    JOIN v2_voice.callback_station_claims AS c ON c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.runtime_id=p_runtime
    WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
      AND (c.switch_core,c.adapter_boot,c.observation_id)=(p_core,p_adapter,p_observation)
      AND (l.bound_epoch,x.browser_request_id,x.browser_revision)=(p_epoch,p_browser_request,p_browser_revision)
      AND l.ready_at<=x.claim_issued_at AND x.claim_issued_at<l.ready_until AND l.ready_until>clock_timestamp()
$live_scope$;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_recipient_live_browser_scope(uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,bigint)
    OWNER TO v2_callback_browser_link_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_browser_link_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_recipient_live_browser_scope(uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.callback_recipient_live_browser_scope(uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,bigint)
    TO v2_callback_recipient_eligibility_definer;

CREATE OR REPLACE FUNCTION v2_voice.lock_callback_recipient_preparation(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS SETOF v2_voice.callback_recipient_eligibility_preparations
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $lock_preparation$
DECLARE
    is_witness boolean := SESSION_USER='v2_callback_park_witness';
BEGIN
    IF current_setting('transaction_isolation')<>'read committed'
       OR SESSION_USER NOT IN ('v2_callback_park_witness','v2_callback_recipient_eligibility')
       OR coalesce(octet_length(p_leaf),0)<>32 OR p_tenant IS NULL OR p_attempt IS NULL OR p_runtime IS NULL THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibility_preparations AS prep
        WHERE (prep.tenant_id,prep.attempt_id,prep.runtime_id)=(p_tenant,p_attempt,p_runtime) AND prep.enabled
          AND p_leaf=CASE WHEN is_witness THEN prep.witness_leaf_fingerprint ELSE prep.control_leaf_fingerprint END
          AND clock_timestamp()>=prep.not_before AND clock_timestamp()<prep.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    RETURN QUERY SELECT prep.* FROM v2_voice.callback_recipient_eligibility_preparations AS prep
        WHERE (prep.tenant_id,prep.attempt_id,prep.runtime_id)=(p_tenant,p_attempt,p_runtime) AND prep.enabled
          AND p_leaf=CASE WHEN is_witness THEN prep.witness_leaf_fingerprint ELSE prep.control_leaf_fingerprint END
          AND clock_timestamp()>=prep.not_before AND clock_timestamp()<prep.not_after
        FOR SHARE OF prep;
END;
$lock_preparation$;

CREATE OR REPLACE FUNCTION v2_voice.record_callback_station_park_checkpoint(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_core uuid,p_adapter uuid,p_observation uuid,
    p_challenge uuid,p_leg uuid,p_seq bigint,p_raw_at timestamptz,p_commit_at timestamptz,p_observed_at timestamptz,p_body bytea
)
RETURNS TABLE(outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $park_intake$
DECLARE
    prep v2_voice.callback_recipient_eligibility_preparations%ROWTYPE;
    prior v2_voice.callback_station_park_checkpoints%ROWTYPE;
    live_scope record;
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    clock_value timestamptz;
    clock_strings text[] := ARRAY[]::text[];
    expected_body bytea;
    body_digest bytea;
    sampled_now timestamptz;
    finished_at timestamptz;
    cutoff timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_park_witness' OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),
        coalesce(p_runtime,zero_uuid),coalesce(p_core,zero_uuid),coalesce(p_adapter,zero_uuid),coalesce(p_observation,zero_uuid),
        coalesce(p_challenge,zero_uuid),coalesce(p_leg,zero_uuid)) OR p_leg=p_attempt
        OR coalesce(p_seq,0)<=0 OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 2048 THEN RETURN; END IF;
    FOREACH clock_value IN ARRAY ARRAY[p_raw_at,p_commit_at,p_observed_at] LOOP
        IF clock_value IS NULL OR NOT isfinite(clock_value) OR clock_value<='1970-01-01T00:00:00Z'::timestamptz
           OR extract(year FROM clock_value AT TIME ZONE 'UTC')>9999 THEN RETURN; END IF;
        clock_strings := array_append(clock_strings,to_char(clock_value AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
            coalesce('.' || nullif(rtrim(to_char(clock_value AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z');
    END LOOP;
    IF p_raw_at>p_observed_at OR p_commit_at>p_observed_at THEN RETURN; END IF;
    expected_body := convert_to(regexp_replace(json_build_object('tenant',p_tenant,'attempt',p_attempt,'runtime',p_runtime,
        'switchCore',p_core,'adapterBoot',p_adapter,'observationId',p_observation,'challenge',p_challenge,'leg',p_leg,
        'sequence',p_seq,'rawAt',clock_strings[1],'commitAt',clock_strings[2],'observedAt',clock_strings[3])::text,
        '[[:space:]]','','g'),'UTF8');
    IF p_body<>expected_body THEN RETURN; END IF;
    body_digest := sha256(p_body);

    SELECT p.* INTO prep FROM v2_voice.lock_callback_recipient_preparation(p_leaf,p_tenant,p_attempt,p_runtime) AS p;
    IF NOT FOUND OR (prep.switch_core,prep.adapter_boot,prep.observation_id,prep.challenge)<>(p_core,p_adapter,p_observation,p_challenge)
       OR p_leg=prep.recipient_id THEN RETURN; END IF;
    SELECT e.* INTO prior FROM v2_voice.callback_station_park_checkpoints AS e
      WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt;
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        IF prior.canonical_body=p_body AND prior.digest=body_digest THEN
            RETURN QUERY SELECT 'replayed'::text,prior.digest,prior.recorded_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    SELECT x.* INTO live_scope FROM v2_voice.callback_recipient_live_browser_scope(p_tenant,p_attempt,p_runtime,p_core,p_adapter,
        p_observation,prep.browser_request_id,prep.browser_revision,prep.bound_epoch) AS x;
    IF NOT FOUND OR EXISTS (SELECT FROM v2_voice.callback_station_service_evidence AS e
        WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt AND e.kind='station_terminal') THEN RETURN; END IF;
    cutoff := least(live_scope.deadline,live_scope.ready_until,prep.not_after,p_observed_at+interval '2 seconds');
    sampled_now := clock_timestamp();
    IF p_raw_at<live_scope.claim_issued_at OR p_commit_at<live_scope.claim_issued_at
       OR p_observed_at<prep.not_before OR p_observed_at>sampled_now OR sampled_now>=cutoff THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_station_park_checkpoints
            (tenant_id,attempt_id,switch_core,station_leg,sequence,raw_at,commit_at,observed_at,canonical_body,digest,recorded_at)
        VALUES (p_tenant,p_attempt,p_core,p_leg,p_seq,p_raw_at,p_commit_at,p_observed_at,p_body,body_digest,sampled_now)
        ON CONFLICT DO NOTHING;
        IF NOT FOUND THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
            RETURN;
        END IF;
        finished_at := clock_timestamp();
        IF finished_at<sampled_now OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1009'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1009' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,body_digest,sampled_now;
END;
$park_intake$;

CREATE OR REPLACE FUNCTION v2_voice.issue_callback_recipient_eligibility(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,p_recipient uuid,p_park_digest bytea
)
RETURNS TABLE(outcome text,eligibility_id uuid,expires_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $issue$
DECLARE
    prep v2_voice.callback_recipient_eligibility_preparations%ROWTYPE;
    park v2_voice.callback_station_park_checkpoints%ROWTYPE;
    prior v2_voice.callback_recipient_eligibilities%ROWTYPE;
    live_scope record;
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    sampled_now timestamptz;
    finished_at timestamptz;
    cutoff timestamptz;
    issued_id uuid;
BEGIN
    IF SESSION_USER<>'v2_callback_recipient_eligibility' OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),
        coalesce(p_runtime,zero_uuid),coalesce(p_request,zero_uuid),coalesce(p_recipient,zero_uuid))
        OR coalesce(octet_length(p_park_digest),0)<>32 THEN RETURN; END IF;
    SELECT p.* INTO prep FROM v2_voice.lock_callback_recipient_preparation(p_leaf,p_tenant,p_attempt,p_runtime) AS p;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT e.* INTO prior FROM v2_voice.callback_recipient_eligibilities AS e
      WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt;
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        RETURN QUERY SELECT (CASE WHEN (prior.request_id,prior.recipient_id,prior.park_digest)=(p_request,p_recipient,p_park_digest)
            THEN 'replayed' ELSE 'conflict' END)::text,NULL::uuid,NULL::timestamptz;
        RETURN;
    END IF;
    IF (prep.request_id,prep.recipient_id)<>(p_request,p_recipient) THEN RETURN; END IF;
    SELECT e.* INTO park FROM v2_voice.callback_station_park_checkpoints AS e
      WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt AND e.digest=p_park_digest;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT x.* INTO live_scope FROM v2_voice.callback_recipient_live_browser_scope(p_tenant,p_attempt,p_runtime,prep.switch_core,
        prep.adapter_boot,prep.observation_id,prep.browser_request_id,prep.browser_revision,prep.bound_epoch) AS x;
    IF NOT FOUND OR EXISTS (SELECT FROM v2_voice.callback_station_service_evidence AS e
        WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt AND e.kind='station_terminal') THEN RETURN; END IF;
    cutoff := least(live_scope.deadline,live_scope.ready_until,prep.not_after,park.observed_at+interval '2 seconds');
    sampled_now := clock_timestamp();
    IF park.raw_at<live_scope.claim_issued_at OR park.commit_at<live_scope.claim_issued_at OR park.recorded_at>sampled_now
       OR sampled_now<prep.not_before OR sampled_now>=cutoff THEN RETURN; END IF;

    issued_id := gen_random_uuid();
    BEGIN
        INSERT INTO v2_voice.callback_recipient_eligibilities
            (tenant_id,attempt_id,eligibility_id,recipient_id,request_id,park_digest,issued_at,expires_at)
        VALUES (p_tenant,p_attempt,issued_id,p_recipient,p_request,p_park_digest,sampled_now,cutoff);
        finished_at := clock_timestamp();
        IF finished_at<sampled_now OR finished_at>=cutoff THEN RAISE SQLSTATE 'P1009'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1009' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,issued_id,cutoff;
END;
$issue$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_recipient_eligibility_definer;
ALTER FUNCTION v2_voice.lock_callback_recipient_preparation(bytea,uuid,uuid,uuid) OWNER TO v2_callback_recipient_eligibility_definer;
ALTER FUNCTION v2_voice.record_callback_station_park_checkpoint(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,timestamptz,timestamptz,timestamptz,bytea)
    OWNER TO v2_callback_recipient_eligibility_definer;
ALTER FUNCTION v2_voice.issue_callback_recipient_eligibility(bytea,uuid,uuid,uuid,uuid,uuid,bytea)
    OWNER TO v2_callback_recipient_eligibility_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_recipient_eligibility_definer;
REVOKE ALL ON FUNCTION v2_voice.lock_callback_recipient_preparation(bytea,uuid,uuid,uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.record_callback_station_park_checkpoint(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,timestamptz,timestamptz,timestamptz,bytea)
    FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.issue_callback_recipient_eligibility(bytea,uuid,uuid,uuid,uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.record_callback_station_park_checkpoint(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,timestamptz,timestamptz,timestamptz,bytea)
    TO v2_callback_park_witness;
GRANT EXECUTE ON FUNCTION v2_voice.issue_callback_recipient_eligibility(bytea,uuid,uuid,uuid,uuid,uuid,bytea)
    TO v2_callback_recipient_eligibility;
