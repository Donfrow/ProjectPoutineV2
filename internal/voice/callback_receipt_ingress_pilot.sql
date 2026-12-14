-- Disposable callback receipt inbox. Apply after the V2 schemas in a scratch
-- database, as the scratch bootstrap administrator. This file has no runtime
-- installer path and does not grant any callback lifecycle authority.
DO $receipt_roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback receipt pilot requires a disposable callback database';
    END IF;

    FOREACH role_name IN ARRAY ARRAY['v2_callback_receipt_executor','v2_callback_receipt_runtime_qa',
        'v2_callback_timer_receipt_runtime_qa'] LOOP
        login_role := role_name<>'v2_callback_receipt_executor';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
                OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
                ON (r.oid=m.roleid OR r.oid=m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback receipt pilot role privileges';
        END IF;
    END LOOP;
END;
$receipt_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_receipt_pilot_registry (
    role_oid oid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32 AND leaf_fingerprint<>decode(repeat('00',32),'hex')),
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,leaf_fingerprint,tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_receipt_pilot_inbox (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    sequence bigint NOT NULL CHECK (sequence>0),
    kind text NOT NULL,
    digest bytea NOT NULL CHECK (octet_length(digest)=32),
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 2048),
    stored_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (switch_core,sequence),
    UNIQUE (tenant_id,attempt_id,kind),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id)
);
ALTER TABLE v2_voice.callback_receipt_pilot_inbox
    DROP CONSTRAINT IF EXISTS callback_receipt_pilot_inbox_kind_check,
    ADD CONSTRAINT callback_receipt_pilot_inbox_kind_check
        CHECK (kind IN ('bridge','station_terminal','recipient_terminal','recipient_no_answer'));
-- Both kinds represent the same recipient leg's one terminal event.
CREATE UNIQUE INDEX IF NOT EXISTS callback_receipt_pilot_one_recipient_terminal
    ON v2_voice.callback_receipt_pilot_inbox (tenant_id,attempt_id)
    WHERE kind IN ('recipient_terminal','recipient_no_answer');

ALTER TABLE v2_voice.callback_receipt_pilot_registry OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_receipt_pilot_inbox OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_receipt_pilot_registry ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_receipt_pilot_inbox ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_receipt_pilot_inbox FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_receipt_pilot_registry,v2_voice.callback_receipt_pilot_inbox
    FROM PUBLIC,v2_routing,v2_callback_receipt_runtime_qa,v2_callback_timer_receipt_runtime_qa;

DROP POLICY IF EXISTS receipt_pilot_registry_read ON v2_voice.callback_receipt_pilot_registry;
CREATE POLICY receipt_pilot_registry_read ON v2_voice.callback_receipt_pilot_registry
    FOR SELECT TO v2_callback_receipt_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS receipt_pilot_registry_lock ON v2_voice.callback_receipt_pilot_registry;
CREATE POLICY receipt_pilot_registry_lock ON v2_voice.callback_receipt_pilot_registry
    FOR UPDATE TO v2_callback_receipt_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);

DROP POLICY IF EXISTS receipt_pilot_join_read ON v2_voice.callback_joined_attempts;
CREATE POLICY receipt_pilot_join_read ON v2_voice.callback_joined_attempts FOR SELECT TO v2_callback_receipt_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS receipt_pilot_claim_read ON v2_voice.callback_station_claims;
CREATE POLICY receipt_pilot_claim_read ON v2_voice.callback_station_claims FOR SELECT TO v2_callback_receipt_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS receipt_pilot_inbox_read ON v2_voice.callback_receipt_pilot_inbox;
CREATE POLICY receipt_pilot_inbox_read ON v2_voice.callback_receipt_pilot_inbox FOR SELECT TO v2_callback_receipt_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS receipt_pilot_inbox_insert ON v2_voice.callback_receipt_pilot_inbox;
CREATE POLICY receipt_pilot_inbox_insert ON v2_voice.callback_receipt_pilot_inbox FOR INSERT TO v2_callback_receipt_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_receipt_executor,v2_callback_receipt_runtime_qa,v2_callback_timer_receipt_runtime_qa;
-- UPDATE on one column is needed for the row lock. RLS prevents a change.
GRANT SELECT (role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after), UPDATE (enabled)
    ON v2_voice.callback_receipt_pilot_registry TO v2_callback_receipt_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,bridge_claimed_at,bridge_seq)
    ON v2_voice.callback_joined_attempts TO v2_callback_receipt_executor;
GRANT SELECT (tenant_id,attempt_id,binding,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline)
    ON v2_voice.callback_station_claims TO v2_callback_receipt_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body),
    INSERT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_receipt_executor;

CREATE OR REPLACE FUNCTION v2_voice.pilot_store_callback_receipt(p_fingerprint bytea, p_canonical_body bytea)
RETURNS TABLE (boot uuid, sequence bigint, digest bytea, outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $receipt_store$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    zero_digest constant bytea := decode(repeat('00',32),'hex');
    caller_oid oid;
    body jsonb;
    supplied_scope jsonb;
    canonical_scope json;
    expected json;
    native_tenant uuid;
    native_binding uuid;
    native_observation uuid;
    native_runtime uuid;
    native_adapter uuid;
    native_boot uuid;
    native_attempt uuid;
    native_station uuid;
    native_recipient uuid;
    native_leg uuid;
    native_peer uuid;
    native_kind text;
    native_token text;
    native_sequence bigint;
    native_park_sequence bigint;
    native_deadline timestamptz;
    native_park timestamptz;
    native_at timestamptz;
    native_timer_utc_us bigint;
    value_text text;
    value_time timestamptz;
    fractional text;
    expected_time text;
    authorized_from timestamptz;
    authorized_until timestamptz;
    bridge_claimed timestamptz;
    bridge_sequence bigint;
    now_at timestamptz;
    native_digest bytea;
    timer_writer boolean := SESSION_USER='v2_callback_timer_receipt_runtime_qa';
BEGIN
    -- The tenant lock orders conflicting kinds. Each check after the lock
    -- must see the preceding transaction's commit, even for direct callers.
    IF current_setting('transaction_isolation')<>'read committed'
       OR (SESSION_USER<>'v2_callback_receipt_runtime_qa' AND NOT timer_writer) OR octet_length(p_fingerprint) IS DISTINCT FROM 32
       OR p_fingerprint=zero_digest OR coalesce(octet_length(p_canonical_body),0) NOT BETWEEN 1 AND 2048 THEN
        RETURN;
    END IF;

    BEGIN
        body := convert_from(p_canonical_body,'UTF8')::jsonb;
        supplied_scope := body->'scope';
        IF jsonb_typeof(body) IS DISTINCT FROM 'object' OR jsonb_typeof(supplied_scope) IS DISTINCT FROM 'object' THEN RETURN; END IF;

        native_tenant := (supplied_scope->>'tenant')::uuid;
        native_binding := (supplied_scope->>'binding')::uuid;
        native_observation := (supplied_scope->>'observation')::uuid;
        native_runtime := (supplied_scope->>'runtime')::uuid;
        native_adapter := (supplied_scope->>'adapterBoot')::uuid;
        native_boot := (supplied_scope->>'switchCore')::uuid;
        native_attempt := (supplied_scope->>'attempt')::uuid;
        native_station := (supplied_scope->>'station')::uuid;
        native_recipient := (supplied_scope->>'recipient')::uuid;
        native_leg := (body->>'leg')::uuid;
        native_peer := (body->>'peer')::uuid;
        native_kind := body->>'kind';
        native_token := supplied_scope->>'tokenDigest';
        native_park_sequence := (supplied_scope->>'parkSequence')::bigint;
        native_sequence := (body->>'sequence')::bigint;
        IF zero_uuid=ANY(ARRAY[native_tenant,native_binding,native_observation,native_runtime,native_adapter,native_boot,
                             native_attempt,native_station,native_recipient,native_leg]) IS NOT FALSE
           OR native_station IN (native_recipient,native_attempt) OR native_recipient=native_attempt
           OR native_token IS NULL OR native_token !~ '^[0-9a-f]{64}$' OR native_token=repeat('0',64)
           OR coalesce(native_park_sequence,0)<=0 OR coalesce(native_sequence,0)<=coalesce(native_park_sequence,0)
           OR native_kind IS NULL OR native_kind NOT IN ('bridge','station_terminal','recipient_terminal','recipient_no_answer')
           OR timer_writer<>(native_kind='recipient_no_answer') THEN
            RETURN;
        END IF;
        IF (native_kind='bridge' AND (native_leg<>native_station OR native_peer IS DISTINCT FROM native_recipient))
           OR (native_kind='station_terminal' AND (native_leg<>native_station OR body ? 'peer'))
           OR (native_kind IN ('recipient_terminal','recipient_no_answer') AND (native_leg<>native_recipient OR body ? 'peer')) THEN
            RETURN;
        END IF;
        IF timer_writer THEN
            IF jsonb_typeof(body->'timerUtcMicros') IS DISTINCT FROM 'number' THEN RETURN; END IF;
            native_timer_utc_us := (body->>'timerUtcMicros')::bigint;
            IF native_timer_utc_us<=0 THEN RETURN; END IF;
        END IF;

        -- RFC3339 UTC with the same microsecond precision and trimmed trailing
        -- zeroes emitted by Go. Round trip prevents PostgreSQL date normalization.
        FOREACH value_text IN ARRAY ARRAY[supplied_scope->>'deadline',supplied_scope->>'parkAt',body->>'at'] LOOP
            IF value_text IS NULL OR value_text !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{0,5}[1-9])?Z$' THEN
                RETURN;
            END IF;
            value_time := value_text::timestamptz;
            fractional := rtrim(to_char(value_time AT TIME ZONE 'UTC','US'),'0');
            expected_time := to_char(value_time AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
                             CASE WHEN fractional='' THEN '' ELSE '.' || fractional END || 'Z';
            IF expected_time<>value_text OR value_time<='1970-01-01T00:00:00Z'::timestamptz THEN RETURN; END IF;
        END LOOP;
        native_deadline := (supplied_scope->>'deadline')::timestamptz;
        native_park := (supplied_scope->>'parkAt')::timestamptz;
        native_at := (body->>'at')::timestamptz;
    EXCEPTION WHEN data_exception THEN
        RETURN;
    END;

    -- The timer decision must be within the original permit. Keep the raw
    -- terminal event's wall clock independently, including its cached value.
    IF native_park>=native_deadline
       OR (native_kind='bridge' AND (native_at<native_park OR native_at>=native_deadline))
       OR (timer_writer AND (native_timer_utc_us<extract(epoch FROM native_park)*1000000
                            OR native_timer_utc_us>=extract(epoch FROM native_deadline)*1000000)) THEN RETURN; END IF;

    -- This is the shared Go DTO's field order. All variable strings above are
    -- canonical UUIDs, hex, UTC timestamps or fixed enum values without spaces.
    -- Re-encoding rejects duplicates, unknown keys and alternate spellings even
    -- when the JSONB parser would otherwise accept them.
    canonical_scope := json_build_object('tenant',native_tenant,'binding',native_binding,
        'observation',native_observation,'runtime',native_runtime,'adapterBoot',native_adapter,'switchCore',native_boot,
        'attempt',native_attempt,'station',native_station,'recipient',native_recipient,'tokenDigest',native_token,
        'deadline',supplied_scope->>'deadline','parkAt',supplied_scope->>'parkAt','parkSequence',native_park_sequence);
    IF native_kind='bridge' THEN
        expected := json_build_object('scope',canonical_scope,'kind',native_kind,'leg',native_leg,'peer',native_peer,
                                      'sequence',native_sequence,'at',body->>'at');
    ELSIF timer_writer THEN
        expected := json_build_object('scope',canonical_scope,'kind',native_kind,'leg',native_leg,
                                      'sequence',native_sequence,'at',body->>'at','timerUtcMicros',native_timer_utc_us);
    ELSE
        expected := json_build_object('scope',canonical_scope,'kind',native_kind,'leg',native_leg,
                                      'sequence',native_sequence,'at',body->>'at');
    END IF;
    IF convert_to(regexp_replace(expected::text,'[[:space:]]','','g'),'UTF8')<>p_canonical_body THEN RETURN; END IF;

    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_registry AS registry WHERE registry.role_oid=caller_oid
        AND registry.leaf_fingerprint=p_fingerprint AND registry.tenant_id=native_tenant AND registry.attempt_id=native_attempt
        AND registry.enabled AND clock_timestamp()>=registry.not_before AND clock_timestamp()<registry.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(native_tenant::text,963634));
    SELECT registry.not_before,registry.not_after INTO authorized_from,authorized_until
    FROM v2_voice.callback_receipt_pilot_registry AS registry WHERE registry.role_oid=caller_oid
      AND registry.leaf_fingerprint=p_fingerprint AND registry.tenant_id=native_tenant AND registry.attempt_id=native_attempt
      AND registry.enabled FOR SHARE OF registry;
    IF NOT FOUND THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',native_tenant::text,true);
    SELECT j.bridge_claimed_at,j.bridge_seq INTO bridge_claimed,bridge_sequence
    FROM v2_voice.callback_joined_attempts AS j JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    WHERE j.tenant_id=native_tenant AND j.attempt_id=native_attempt AND j.station_leg=native_station AND j.recipient_leg=native_recipient
      AND j.park_seq=native_park_sequence AND j.park_at=native_park AND c.binding=native_binding AND c.runtime_id=native_runtime
      AND c.adapter_boot=native_adapter AND c.switch_core=native_boot AND c.observation_id=native_observation
      AND c.token_digest=decode(native_token,'hex') AND c.deadline=native_deadline;
    IF NOT FOUND THEN RETURN; END IF;
    now_at := clock_timestamp();
    IF now_at<authorized_from OR now_at>=authorized_until OR native_at>now_at OR
       (native_kind='bridge' AND (bridge_claimed IS NULL OR native_at<bridge_claimed)) OR
       (timer_writer AND (bridge_sequence IS NOT NULL OR native_timer_utc_us>extract(epoch FROM now_at)*1000000)) THEN RETURN; END IF;

    -- The wire's terminal clock may trail the explicit commitment clock.
    -- Compare native sequences in either receipt order, preserve the exact
    -- original timestamps and leave authority to settle outside this inbox.
    IF EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS receipt
        WHERE receipt.tenant_id=native_tenant AND receipt.attempt_id=native_attempt
          AND ((native_kind='bridge' AND receipt.kind<>'bridge' AND receipt.sequence<=native_sequence)
            OR (native_kind<>'bridge' AND receipt.kind='bridge' AND receipt.sequence>=native_sequence)
            OR (native_kind='bridge' AND receipt.kind='recipient_no_answer')
            OR (native_kind='recipient_no_answer' AND receipt.kind='bridge'))) THEN
        RETURN QUERY SELECT native_boot,native_sequence,NULL::bytea,'conflict'::text;
        RETURN;
    END IF;

    native_digest := sha256(p_canonical_body);
    BEGIN
        INSERT INTO v2_voice.callback_receipt_pilot_inbox (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body)
        VALUES (native_tenant,native_attempt,native_boot,native_sequence,native_kind,native_digest,p_canonical_body)
        ON CONFLICT DO NOTHING;
        IF FOUND THEN
            IF clock_timestamp()>=authorized_until THEN
                RAISE EXCEPTION 'callback receipt authorization expired during insert' USING ERRCODE='P1001';
            END IF;
            RETURN QUERY SELECT native_boot,native_sequence,native_digest,'stored'::text;
            RETURN;
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1001' THEN
        -- Roll back this insert before returning the same empty denial.
        RETURN;
    END;

    -- A separate read after the insert reconciles a concurrent committed row
    -- without altering first storage. RLS hides any other tenant's collision.
    IF clock_timestamp()>=authorized_until THEN RETURN; END IF;
    IF EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS receipt
        WHERE receipt.tenant_id=native_tenant AND receipt.attempt_id=native_attempt AND receipt.switch_core=native_boot
          AND receipt.sequence=native_sequence AND receipt.kind=native_kind AND receipt.digest=native_digest
          AND receipt.canonical_body=p_canonical_body) THEN
        RETURN QUERY SELECT native_boot,native_sequence,native_digest,'replayed'::text;
        RETURN;
    END IF;
    RETURN QUERY SELECT native_boot,native_sequence,NULL::bytea,'conflict'::text;
END;
$receipt_store$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_receipt_executor;
ALTER FUNCTION v2_voice.pilot_store_callback_receipt(bytea,bytea) OWNER TO v2_callback_receipt_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_receipt_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_store_callback_receipt(bytea,bytea) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_store_callback_receipt(bytea,bytea)
    TO v2_callback_receipt_runtime_qa,v2_callback_timer_receipt_runtime_qa;
