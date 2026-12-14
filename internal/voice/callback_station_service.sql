-- Private station-only service authority. Provisioning is explicit; both the
-- intent and the exact certificate grant start disabled.
DO $service_roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['v2_callback_station_service_executor','v2_callback_station_witness',
        'v2_callback_station_service_claim_definer','v2_callback_station_service_evidence_definer'] LOOP
        login_role := role_name IN ('v2_callback_station_service_executor','v2_callback_station_witness');
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS membership JOIN pg_catalog.pg_roles AS r
                ON r.oid IN (membership.roleid,membership.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback station service role privileges';
        END IF;
    END LOOP;
END;
$service_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_station_service_intents (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL,
    token_digest bytea NOT NULL CHECK (octet_length(token_digest)=32 AND token_digest<>decode(repeat('00',32),'hex')),
    enabled boolean NOT NULL DEFAULT false,
    claimed_at timestamptz CHECK (isfinite(claimed_at)),
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    UNIQUE (tenant_id,attempt_id,runtime_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_station_service_grants (
    role_oid oid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32 AND leaf_fingerprint<>decode(repeat('00',32),'hex')),
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('claim','witness')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose),
    FOREIGN KEY (tenant_id,attempt_id,runtime_id) REFERENCES v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_station_service_evidence (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    observation_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('station_park','station_terminal')),
    leg uuid NOT NULL,
    sequence bigint NOT NULL CHECK (sequence>0),
    raw_at timestamptz NOT NULL,
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 2048),
    digest bytea NOT NULL CHECK (octet_length(digest)=32),
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (switch_core,sequence),
    UNIQUE (tenant_id,attempt_id,kind),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_station_claims(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,runtime_id) REFERENCES v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id),
    CHECK (leg<>attempt_id AND isfinite(raw_at) AND isfinite(recorded_at) AND raw_at<=recorded_at)
);
CREATE UNIQUE INDEX IF NOT EXISTS callback_station_service_one_park_leg
    ON v2_voice.callback_station_service_evidence(switch_core,leg) WHERE kind='station_park';

-- Existing provisioned attempts and receipts keep their original version.
-- The shared versioned foreign key also fences older v1 insert statements.
ALTER TABLE v2_voice.callback_station_service_intents
    ADD COLUMN IF NOT EXISTS evidence_version smallint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS claim_mode text NOT NULL DEFAULT 'standalone';
ALTER TABLE v2_voice.callback_station_service_evidence
    ADD COLUMN IF NOT EXISTS evidence_version smallint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS adapter_boot uuid,
    ADD COLUMN IF NOT EXISTS commit_at timestamptz;

DO $service_evidence_version$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_constraint WHERE conrelid='v2_voice.callback_station_service_intents'::regclass
        AND conname='station_service_intent_claim_mode') THEN
        ALTER TABLE v2_voice.callback_station_service_intents ADD CONSTRAINT station_service_intent_claim_mode
            CHECK (claim_mode IN ('standalone','browser'));
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_constraint WHERE conrelid='v2_voice.callback_station_service_intents'::regclass
        AND conname='station_service_intent_evidence_version') THEN
        ALTER TABLE v2_voice.callback_station_service_intents ADD CONSTRAINT station_service_intent_evidence_version
            CHECK (evidence_version IN (1,2));
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_constraint WHERE conrelid='v2_voice.callback_station_service_intents'::regclass
        AND conname='station_service_versioned_intent_key') THEN
        ALTER TABLE v2_voice.callback_station_service_intents ADD CONSTRAINT station_service_versioned_intent_key
            UNIQUE (tenant_id,attempt_id,runtime_id,evidence_version);
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_constraint WHERE conrelid='v2_voice.callback_station_service_evidence'::regclass
        AND conname='station_service_evidence_intent_version') THEN
        ALTER TABLE v2_voice.callback_station_service_evidence ADD CONSTRAINT station_service_evidence_intent_version
            FOREIGN KEY (tenant_id,attempt_id,runtime_id,evidence_version)
            REFERENCES v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id,evidence_version);
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_constraint WHERE conrelid='v2_voice.callback_station_service_evidence'::regclass
        AND conname='station_service_versioned_evidence_shape') THEN
        ALTER TABLE v2_voice.callback_station_service_evidence ADD CONSTRAINT station_service_versioned_evidence_shape
            CHECK ((evidence_version=1 AND adapter_boot IS NULL AND commit_at IS NULL) OR
                (evidence_version=2 AND adapter_boot IS NOT NULL AND commit_at IS NOT NULL
                    AND isfinite(commit_at) AND commit_at<=recorded_at));
    END IF;
END;
$service_evidence_version$;

DO $service_private$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_station_service_intents'::regclass,
        'v2_voice.callback_station_service_grants'::regclass,'v2_voice.callback_station_service_evidence'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_station_service_executor,v2_callback_station_witness',relation);
    END LOOP;
END;
$service_private$;

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_station_service_intent()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $service_intent$
BEGIN
    IF (OLD.tenant_id,OLD.attempt_id,OLD.runtime_id,OLD.request_id,OLD.token_digest,OLD.evidence_version,OLD.claim_mode)
       IS DISTINCT FROM (NEW.tenant_id,NEW.attempt_id,NEW.runtime_id,NEW.request_id,NEW.token_digest,NEW.evidence_version,NEW.claim_mode)
       OR (OLD.claimed_at IS NOT NULL AND NEW.claimed_at IS DISTINCT FROM OLD.claimed_at) THEN
        RAISE EXCEPTION 'callback station service intent identity is immutable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$service_intent$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_station_service_intent() FROM PUBLIC;
DROP TRIGGER IF EXISTS preserve_callback_station_service_intent ON v2_voice.callback_station_service_intents;
CREATE TRIGGER preserve_callback_station_service_intent BEFORE UPDATE ON v2_voice.callback_station_service_intents
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_station_service_intent();

DROP POLICY IF EXISTS station_service_grant_read ON v2_voice.callback_station_service_grants;
CREATE POLICY station_service_grant_read ON v2_voice.callback_station_service_grants
    FOR SELECT TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer
    USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS station_service_grant_lock ON v2_voice.callback_station_service_grants;
CREATE POLICY station_service_grant_lock ON v2_voice.callback_station_service_grants
    FOR UPDATE TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer
    USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);
DROP POLICY IF EXISTS station_service_intent_claim ON v2_voice.callback_station_service_intents;
CREATE POLICY station_service_intent_claim ON v2_voice.callback_station_service_intents
    FOR UPDATE TO v2_callback_station_service_claim_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND claimed_at IS NOT NULL);
DROP POLICY IF EXISTS station_service_intent_evidence_lock ON v2_voice.callback_station_service_intents;
CREATE POLICY station_service_intent_evidence_lock ON v2_voice.callback_station_service_intents
    FOR UPDATE TO v2_callback_station_service_evidence_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS station_service_claim_insert ON v2_voice.callback_station_claims;
CREATE POLICY station_service_claim_insert ON v2_voice.callback_station_claims
    FOR INSERT TO v2_callback_station_service_claim_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS station_service_evidence_insert ON v2_voice.callback_station_service_evidence;
CREATE POLICY station_service_evidence_insert ON v2_voice.callback_station_service_evidence
    FOR INSERT TO v2_callback_station_service_evidence_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_station_service_executor,v2_callback_station_witness,
    v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;
GRANT USAGE ON SCHEMA v2_identity,v2_routing TO v2_callback_station_service_claim_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_station_service_claim_definer;
GRANT SELECT (role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after), UPDATE (enabled)
    ON v2_voice.callback_station_service_grants TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;
GRANT SELECT ON v2_voice.callback_station_service_intents
    TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;
GRANT UPDATE (claimed_at) ON v2_voice.callback_station_service_intents TO v2_callback_station_service_claim_definer;
GRANT UPDATE (enabled) ON v2_voice.callback_station_service_intents TO v2_callback_station_service_evidence_definer;
GRANT SELECT, INSERT ON v2_voice.callback_station_service_evidence TO v2_callback_station_service_evidence_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,deadline,issued_at,settled_at)
    ON v2_voice.callback_station_claims TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;
GRANT INSERT (tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,deadline,issued_at)
    ON v2_voice.callback_station_claims TO v2_callback_station_service_claim_definer;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_joined_attempts
    TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,session_hash,state,deadline)
    ON v2_voice.callback_reservations TO v2_callback_station_service_claim_definer;
GRANT SELECT (tenant_id,attempt_id,state) ON v2_voice.callback_reservations TO v2_callback_station_service_evidence_definer;
GRANT SELECT (tenant_id,id,queue_id,state,assigned_agent_id,revision,callback_source_id,external_id,work_kind)
    ON v2_routing.interactions TO v2_callback_station_service_claim_definer;
GRANT SELECT (tenant_id,binding,queue_id,source_task,callback_task,call_id,id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_station_service_claim_definer;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),
    UPDATE (enabled) ON v2_voice.bindings TO v2_callback_station_service_claim_definer;
GRANT SELECT (tenant_id,queue_id,agent_id), UPDATE (agent_id) ON v2_routing.queue_members TO v2_callback_station_service_claim_definer;
GRANT SELECT (tenant_id,id,active,role), UPDATE (active) ON v2_identity.users TO v2_callback_station_service_claim_definer;
GRANT SELECT (tenant_id,agent_id,available), UPDATE (available) ON v2_routing.agent_state TO v2_callback_station_service_claim_definer;
GRANT SELECT (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,retired_at,drained_at), UPDATE (retired_at)
    ON v2_voice.callback_station_runtimes TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;
GRANT SELECT (tenant_id,binding,queue_id,id,opened_at,retired_at), UPDATE (retired_at)
    ON v2_voice.observations TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;

DO $service_policies$
DECLARE
    relation regclass;
    predicate constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_station_service_intents'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.callback_station_runtimes'::regclass,'v2_voice.observations'::regclass,
        'v2_voice.callback_station_service_evidence'::regclass,'v2_voice.callback_requests'::regclass,
        'v2_voice.bindings'::regclass,'v2_identity.users'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS station_service_read ON %s',relation);
        EXECUTE format('CREATE POLICY station_service_read ON %s FOR SELECT
            TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer USING (%s)',relation,predicate);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.bindings'::regclass,'v2_routing.queue_members'::regclass,
        'v2_identity.users'::regclass,'v2_routing.agent_state'::regclass,'v2_voice.callback_station_runtimes'::regclass,
        'v2_voice.observations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS station_service_lock ON %s',relation);
        EXECUTE format('CREATE POLICY station_service_lock ON %s FOR UPDATE
            TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer
            USING (%s) WITH CHECK (false)',relation,predicate);
        EXECUTE format('DROP POLICY IF EXISTS station_service_no_updates ON %s',relation);
        EXECUTE format('CREATE POLICY station_service_no_updates ON %s AS RESTRICTIVE FOR UPDATE
            TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer
            USING (%s) WITH CHECK (false)',relation,predicate);
    END LOOP;
END;
$service_policies$;

CREATE OR REPLACE FUNCTION v2_voice.claim_callback_station_service(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,p_browser_epoch bigint,p_browser_proof bytea
)
RETURNS TABLE (outcome text,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $station_service_claim$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_from timestamptz;
    grant_until timestamptz;
    provisioned record;
    owner_agent uuid;
    owner_session bytea;
    eligible record;
    sampled_now timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_station_service_executor' OR current_setting('transaction_isolation')<>'read committed'
       OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=decode(repeat('00',32),'hex')
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),
           coalesce(p_runtime,zero_uuid),coalesce(p_request,zero_uuid)) THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants AS auth
        WHERE auth.role_oid=caller_oid AND auth.leaf_fingerprint=p_leaf AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt
          AND auth.runtime_id=p_runtime AND auth.purpose='claim' AND auth.enabled
          AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO grant_from,grant_until
    FROM v2_voice.callback_station_service_grants AS auth
    WHERE auth.role_oid=caller_oid AND auth.leaf_fingerprint=p_leaf AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt
      AND auth.runtime_id=p_runtime AND auth.purpose='claim' AND auth.enabled FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT intent.token_digest,intent.claimed_at,intent.claim_mode INTO provisioned
    FROM v2_voice.callback_station_service_intents AS intent
    WHERE intent.tenant_id=p_tenant AND intent.attempt_id=p_attempt AND intent.runtime_id=p_runtime
      AND intent.request_id=p_request AND intent.enabled FOR SHARE OF intent;
    IF NOT FOUND OR EXISTS (SELECT FROM v2_voice.callback_joined_attempts AS j
        WHERE j.tenant_id=p_tenant AND j.attempt_id=p_attempt) THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until THEN RETURN; END IF;
    IF provisioned.claimed_at IS NOT NULL THEN
        IF EXISTS (SELECT FROM v2_voice.callback_station_claims AS c
            WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.runtime_id=p_runtime
              AND c.token_digest=provisioned.token_digest AND c.issued_at=provisioned.claimed_at) THEN
            RETURN QUERY SELECT 'replayed'::text,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;
    IF provisioned.claim_mode='browser' THEN
        IF coalesce(p_browser_epoch,0)<=0 OR octet_length(p_browser_proof) IS DISTINCT FROM 32
           OR p_browser_proof=decode(repeat('00',32),'hex')
           OR to_regprocedure('v2_voice.callback_browser_station_link_allows_claim(uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,bytea)') IS NULL
        THEN RETURN; END IF;
    ELSIF p_browser_epoch IS NOT NULL OR p_browser_proof IS NOT NULL THEN RETURN;
    END IF;

    SELECT r.agent_id,r.session_hash INTO owner_agent,owner_session
    FROM v2_voice.callback_reservations AS r WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.state='reserved';
    IF NOT FOUND OR NOT v2_identity.lock_agent_session(p_tenant,owner_agent,owner_session) THEN RETURN; END IF;
    SELECT r.binding,r.queue_id,r.deadline,v.adapter_boot,v.switch_core,v.observation_id INTO eligible
    FROM v2_voice.callback_reservations AS r
    JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
    JOIN v2_voice.callback_requests AS q ON q.tenant_id=r.tenant_id AND q.callback_task=i.id
      AND q.binding=r.binding AND q.queue_id=r.queue_id AND q.source_task=i.callback_source_id
    JOIN v2_routing.interactions AS src ON src.tenant_id=q.tenant_id AND src.id=q.source_task AND src.queue_id=q.queue_id
    JOIN v2_voice.bindings AS b ON b.tenant_id=r.tenant_id AND b.generation=r.binding AND b.queue_id=r.queue_id
    JOIN v2_routing.queue_members AS m ON m.tenant_id=r.tenant_id AND m.queue_id=r.queue_id AND m.agent_id=r.agent_id
    JOIN v2_identity.users AS u ON u.tenant_id=r.tenant_id AND u.id=r.agent_id
    JOIN v2_routing.agent_state AS a ON a.tenant_id=r.tenant_id AND a.agent_id=r.agent_id
    JOIN v2_voice.callback_station_runtimes AS v ON v.tenant_id=r.tenant_id AND v.binding=r.binding AND v.queue_id=r.queue_id
    JOIN v2_voice.observations AS o ON o.tenant_id=v.tenant_id AND o.binding=v.binding AND o.queue_id=v.queue_id AND o.id=v.observation_id
    WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.agent_id=owner_agent AND r.session_hash=owner_session
      AND r.state='reserved' AND i.state='callback_reserved' AND i.work_kind='callback' AND i.assigned_agent_id=r.agent_id
      AND i.revision-1=r.offer_revision AND i.external_id='callback:' || q.id::text
      AND src.state='callback_converted' AND src.work_kind='standard' AND src.external_id='voice:' || q.call_id::text
      AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
      AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
      AND u.active AND u.role='agent' AND a.available AND v.runtime_id=p_runtime AND v.retired_at IS NULL AND v.drained_at IS NULL
      AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
      -- Match the existing station claim's bound on retained runtimes per binding.
      AND (SELECT count(*) FROM (
          SELECT FROM v2_voice.callback_station_runtimes AS previous
          WHERE previous.tenant_id=r.tenant_id AND previous.binding=r.binding LIMIT 9
      ) AS bounded)<=8
    FOR SHARE OF b,m,u,a,v,o;
    IF NOT FOUND OR NOT v2_identity.lock_agent_session(p_tenant,owner_agent,owner_session) THEN RETURN; END IF;
    IF provisioned.claim_mode='browser' THEN
        IF NOT v2_voice.callback_browser_station_link_allows_claim(
            p_tenant,p_attempt,p_runtime,p_request,eligible.adapter_boot,eligible.deadline,p_browser_epoch,p_browser_proof) THEN RETURN; END IF;
    END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until OR sampled_now>=eligible.deadline THEN RETURN; END IF;

    BEGIN
        INSERT INTO v2_voice.callback_station_claims
            (tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,deadline,issued_at)
        VALUES (p_tenant,p_attempt,p_runtime,eligible.binding,eligible.queue_id,eligible.adapter_boot,eligible.switch_core,
            eligible.observation_id,provisioned.token_digest,eligible.deadline,sampled_now)
        ON CONFLICT DO NOTHING;
        IF NOT FOUND THEN RETURN; END IF;
        UPDATE v2_voice.callback_station_service_intents AS intent SET claimed_at=sampled_now
        WHERE intent.tenant_id=p_tenant AND intent.attempt_id=p_attempt AND intent.runtime_id=p_runtime
          AND intent.request_id=p_request AND intent.enabled AND intent.claimed_at IS NULL;
        IF NOT FOUND OR clock_timestamp()<grant_from OR clock_timestamp()>=grant_until
           OR clock_timestamp()>=eligible.deadline OR NOT v2_identity.lock_agent_session(p_tenant,owner_agent,owner_session) THEN
            RAISE EXCEPTION 'callback station claim lost its authority' USING ERRCODE='P1005';
        END IF;
        IF provisioned.claim_mode='browser' THEN
            IF NOT v2_voice.callback_browser_station_link_allows_claim(
                p_tenant,p_attempt,p_runtime,p_request,eligible.adapter_boot,eligible.deadline,p_browser_epoch,p_browser_proof) THEN
                RAISE EXCEPTION 'callback station claim lost its browser readiness' USING ERRCODE='P1005';
            END IF;
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1005' THEN
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,eligible.deadline;
END;
$station_service_claim$;

CREATE OR REPLACE FUNCTION v2_voice.claim_callback_station_service(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid
)
RETURNS TABLE (outcome text,deadline timestamptz)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog, pg_temp
AS $station_service_legacy_claim$
    SELECT c.outcome,c.deadline FROM v2_voice.claim_callback_station_service(
        p_leaf,p_tenant,p_attempt,p_runtime,p_request,NULL::bigint,NULL::bytea) AS c
$station_service_legacy_claim$;

CREATE OR REPLACE FUNCTION v2_voice.claim_callback_station_service_v2(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,p_browser_epoch bigint,p_browser_proof bytea
)
RETURNS TABLE (outcome text,tenant_id uuid,attempt_id uuid,runtime_id uuid,request_id uuid,binding uuid,queue_id uuid,
    switch_core uuid,adapter_boot uuid,observation_id uuid,token_digest bytea,issued_at timestamptz,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $station_service_claim_v2$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    first_claim record;
    persisted record;
    sampled_now timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_station_service_executor' OR current_setting('transaction_isolation')<>'read committed' THEN
        RETURN;
    END IF;
    SELECT result.outcome,result.deadline INTO first_claim
    FROM v2_voice.claim_callback_station_service(p_leaf,p_tenant,p_attempt,p_runtime,p_request,p_browser_epoch,p_browser_proof) AS result;
    IF NOT FOUND THEN RETURN; END IF;
    IF first_claim.outcome='replayed' AND first_claim.deadline IS NULL THEN
        RETURN QUERY SELECT 'replayed'::text,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,
            NULL::uuid,NULL::uuid,NULL::uuid,NULL::bytea,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;
    IF first_claim.outcome IS DISTINCT FROM 'stored' OR first_claim.deadline IS NULL THEN
        RAISE EXCEPTION 'callback station claim has an invalid transition result' USING ERRCODE='P1006';
    END IF;

    -- The original function's tenant setting is restored at its return. Its
    -- transaction locks remain held, including the exact grant and intent.
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT c.tenant_id,c.attempt_id,c.runtime_id,i.request_id,c.binding,c.queue_id,c.switch_core,c.adapter_boot,
           c.observation_id,c.token_digest,c.issued_at,c.deadline,g.not_before,g.not_after
    INTO persisted
    FROM v2_voice.callback_station_service_intents AS i
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_grants AS g USING (tenant_id,attempt_id,runtime_id)
    WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.runtime_id=p_runtime AND i.request_id=p_request
      AND i.enabled AND c.issued_at=i.claimed_at AND c.token_digest=i.token_digest AND c.deadline=first_claim.deadline
      AND c.settled_at IS NULL AND r.state='reserved' AND r.binding=c.binding AND r.queue_id=c.queue_id AND r.deadline=c.deadline
      AND g.role_oid=SESSION_USER::regrole::oid AND g.leaf_fingerprint=p_leaf AND g.purpose='claim' AND g.enabled;
    IF NOT FOUND THEN
        -- A denial here would allow the nested write to commit. Abort both
        -- original writes if the exact first claim cannot be projected.
        RAISE EXCEPTION 'callback station claim does not match its persisted authority' USING ERRCODE='P1006';
    END IF;
    sampled_now := clock_timestamp();
    IF zero_uuid IN (persisted.binding,persisted.queue_id,persisted.switch_core,persisted.adapter_boot,persisted.observation_id)
       OR octet_length(persisted.token_digest) IS DISTINCT FROM 32 OR persisted.token_digest=decode(repeat('00',32),'hex')
       OR NOT isfinite(persisted.issued_at) OR NOT isfinite(persisted.deadline) OR persisted.issued_at>=persisted.deadline
       OR persisted.issued_at>sampled_now OR sampled_now>=persisted.deadline
       OR sampled_now<persisted.not_before OR sampled_now>=persisted.not_after THEN
        RAISE EXCEPTION 'callback station claim has invalid or elapsed persisted authority' USING ERRCODE='P1006';
    END IF;
    RETURN QUERY SELECT 'stored'::text,persisted.tenant_id,persisted.attempt_id,persisted.runtime_id,persisted.request_id,
        persisted.binding,persisted.queue_id,persisted.switch_core,persisted.adapter_boot,persisted.observation_id,
        persisted.token_digest,persisted.issued_at,persisted.deadline;
END;
$station_service_claim_v2$;

CREATE OR REPLACE FUNCTION v2_voice.claim_callback_station_service_v2(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid
)
RETURNS TABLE (outcome text,tenant_id uuid,attempt_id uuid,runtime_id uuid,request_id uuid,binding uuid,queue_id uuid,
    switch_core uuid,adapter_boot uuid,observation_id uuid,token_digest bytea,issued_at timestamptz,deadline timestamptz)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog, pg_temp
AS $station_service_legacy_claim_v2$
    SELECT * FROM v2_voice.claim_callback_station_service_v2(
        p_leaf,p_tenant,p_attempt,p_runtime,p_request,NULL::bigint,NULL::bytea)
$station_service_legacy_claim_v2$;

CREATE OR REPLACE FUNCTION v2_voice.record_callback_station_evidence(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_kind text,p_leg uuid,p_seq bigint,
    p_raw_at timestamptz,p_body bytea
)
RETURNS TABLE (outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $station_service_evidence$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_from timestamptz;
    grant_until timestamptz;
    proof record;
    prior record;
    expected_body bytea;
    body_digest bytea;
    sampled_now timestamptz;
    raw_text text;
BEGIN
    IF SESSION_USER<>'v2_callback_station_witness' OR current_setting('transaction_isolation')<>'read committed'
       OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=decode(repeat('00',32),'hex')
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),coalesce(p_runtime,zero_uuid),coalesce(p_leg,zero_uuid))
       OR coalesce(p_kind,'') NOT IN ('station_park','station_terminal') OR p_leg=p_attempt OR coalesce(p_seq,0)<=0
       OR p_raw_at IS NULL OR NOT isfinite(p_raw_at) OR p_raw_at<='1970-01-01T00:00:00Z'::timestamptz
       OR extract(year FROM p_raw_at AT TIME ZONE 'UTC')>9999
       OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 2048 THEN RETURN; END IF;
    raw_text := to_char(p_raw_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
        coalesce('.' || nullif(rtrim(to_char(p_raw_at AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z';
    expected_body := convert_to(regexp_replace(json_build_object('tenant',p_tenant,'attempt',p_attempt,'runtime',p_runtime,
        'kind',p_kind,'leg',p_leg,'sequence',p_seq,'rawAt',raw_text)::text,'[[:space:]]','','g'),'UTF8');
    IF expected_body<>p_body THEN RETURN; END IF;
    body_digest := sha256(p_body);
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants AS auth
        WHERE auth.role_oid=caller_oid AND auth.leaf_fingerprint=p_leaf AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt
          AND auth.runtime_id=p_runtime AND auth.purpose='witness' AND auth.enabled
          AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO grant_from,grant_until
    FROM v2_voice.callback_station_service_grants AS auth
    WHERE auth.role_oid=caller_oid AND auth.leaf_fingerprint=p_leaf AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt
      AND auth.runtime_id=p_runtime AND auth.purpose='witness' AND auth.enabled FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT c.binding,c.queue_id,c.adapter_boot,c.switch_core,c.observation_id,c.deadline,c.issued_at,c.settled_at,r.state
    INTO proof
    FROM v2_voice.callback_station_service_intents AS intent
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.runtime_id=p_runtime
      AND c.issued_at=intent.claimed_at AND c.token_digest=intent.token_digest AND intent.evidence_version=1
      AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts AS joined
          WHERE joined.tenant_id=p_tenant AND joined.attempt_id=p_attempt);
    IF NOT FOUND THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until THEN RETURN; END IF;
    SELECT e.leg,e.sequence,e.digest,e.recorded_at,e.canonical_body INTO prior
    FROM v2_voice.callback_station_service_evidence AS e
    WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt AND e.runtime_id=p_runtime AND e.switch_core=proof.switch_core
      AND e.observation_id=proof.observation_id AND e.evidence_version=1 AND e.kind=p_kind;
    IF FOUND THEN
        -- A current witness grant can read its original immutable receipt
        -- after logout, deadline or retirement, without storing a new fact.
        sampled_now := clock_timestamp();
        IF sampled_now>=grant_from AND sampled_now<grant_until AND prior.leg=p_leg AND prior.sequence=p_seq
           AND prior.canonical_body=p_body AND prior.digest=body_digest THEN
            RETURN QUERY SELECT 'replayed'::text,prior.digest,prior.recorded_at;
        END IF;
        RETURN;
    END IF;

    IF proof.state<>'reserved' OR proof.settled_at IS NOT NULL OR p_raw_at<proof.issued_at THEN RETURN; END IF;
    PERFORM FROM v2_voice.callback_station_runtimes AS v
    JOIN v2_voice.observations AS o ON o.tenant_id=v.tenant_id AND o.binding=v.binding AND o.queue_id=v.queue_id AND o.id=v.observation_id
    WHERE v.tenant_id=p_tenant AND v.runtime_id=p_runtime AND v.binding=proof.binding AND v.queue_id=proof.queue_id
      AND v.adapter_boot=proof.adapter_boot AND v.switch_core=proof.switch_core AND v.observation_id=proof.observation_id
      AND v.retired_at IS NULL AND v.drained_at IS NULL AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
    FOR SHARE OF v,o;
    IF NOT FOUND THEN RETURN; END IF;
    IF p_kind='station_park' THEN
        IF p_raw_at>=proof.deadline THEN RETURN; END IF;
    ELSIF NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence AS e
        WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt AND e.runtime_id=p_runtime AND e.switch_core=proof.switch_core
          AND e.observation_id=proof.observation_id AND e.evidence_version=1 AND e.kind='station_park' AND e.leg=p_leg AND e.sequence<p_seq) THEN
        RETURN;
    END IF;

    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until OR p_raw_at>sampled_now THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_station_service_evidence
            (tenant_id,attempt_id,runtime_id,switch_core,observation_id,kind,leg,sequence,raw_at,canonical_body,digest,recorded_at)
        VALUES (p_tenant,p_attempt,p_runtime,proof.switch_core,proof.observation_id,p_kind,p_leg,p_seq,p_raw_at,p_body,body_digest,sampled_now)
        ON CONFLICT DO NOTHING;
        IF NOT FOUND THEN RETURN; END IF;
        IF clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN
            RAISE EXCEPTION 'callback station evidence lost its authority' USING ERRCODE='P1005';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1005' THEN
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,body_digest,sampled_now;
END;
$station_service_evidence$;

CREATE OR REPLACE FUNCTION v2_voice.record_callback_station_pair(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_core uuid,p_adapter uuid,p_observation uuid,p_leg uuid,
    p_commit_at timestamptz,p_park_sequence bigint,p_park_raw_at timestamptz,
    p_terminal_sequence bigint,p_terminal_raw_at timestamptz,p_body bytea
)
RETURNS TABLE (outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $station_service_pair$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_from timestamptz;
    grant_until timestamptz;
    claim record;
    prior_park v2_voice.callback_station_service_evidence%ROWTYPE;
    prior_terminal v2_voice.callback_station_service_evidence%ROWTYPE;
    evidence_clock timestamptz;
    clock_text text[] := ARRAY[]::text[];
    expected_body bytea;
    body_digest bytea;
    sampled_now timestamptz;
    inserted_count bigint;
BEGIN
    IF SESSION_USER<>'v2_callback_station_witness' OR current_setting('transaction_isolation')<>'read committed'
       OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=decode(repeat('00',32),'hex')
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),coalesce(p_runtime,zero_uuid),
           coalesce(p_core,zero_uuid),coalesce(p_adapter,zero_uuid),coalesce(p_observation,zero_uuid),coalesce(p_leg,zero_uuid))
       OR p_leg=p_attempt OR coalesce(p_park_sequence,0)<=0 OR coalesce(p_terminal_sequence,0)<=p_park_sequence
       OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 2048 THEN RETURN; END IF;
    FOREACH evidence_clock IN ARRAY ARRAY[p_commit_at,p_park_raw_at,p_terminal_raw_at] LOOP
        IF evidence_clock IS NULL OR NOT isfinite(evidence_clock) OR evidence_clock<='1970-01-01T00:00:00Z'::timestamptz
           OR extract(year FROM evidence_clock AT TIME ZONE 'UTC')>9999 THEN RETURN; END IF;
        clock_text := array_append(clock_text,to_char(evidence_clock AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
            coalesce('.' || nullif(rtrim(to_char(evidence_clock AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z');
    END LOOP;
    expected_body := convert_to(regexp_replace(json_build_object('tenant',p_tenant,'attempt',p_attempt,'runtime',p_runtime,
        'switchCore',p_core,'adapterBoot',p_adapter,'observationId',p_observation,'leg',p_leg,'commitAt',clock_text[1],
        'park',json_build_object('sequence',p_park_sequence,'rawAt',clock_text[2]),
        'terminal',json_build_object('sequence',p_terminal_sequence,'rawAt',clock_text[3]))::text,'[[:space:]]','','g'),'UTF8');
    IF expected_body<>p_body THEN RETURN; END IF;
    body_digest := sha256(p_body);

    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants AS auth
        WHERE auth.role_oid=caller_oid AND auth.leaf_fingerprint=p_leaf AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt
          AND auth.runtime_id=p_runtime AND auth.purpose='witness' AND auth.enabled
          AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO grant_from,grant_until
    FROM v2_voice.callback_station_service_grants AS auth
    WHERE auth.role_oid=caller_oid AND auth.leaf_fingerprint=p_leaf AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt
      AND auth.runtime_id=p_runtime AND auth.purpose='witness' AND auth.enabled FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT c.binding,c.queue_id,c.deadline,c.issued_at,c.settled_at,r.state,intent.enabled INTO claim
    FROM v2_voice.callback_station_service_intents AS intent
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.runtime_id=p_runtime
      AND c.switch_core=p_core AND c.adapter_boot=p_adapter AND c.observation_id=p_observation
      AND c.issued_at=intent.claimed_at AND c.token_digest=intent.token_digest AND intent.evidence_version=2
      AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts AS joined
          WHERE joined.tenant_id=p_tenant AND joined.attempt_id=p_attempt)
    FOR SHARE OF intent;
    IF NOT FOUND THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until OR p_commit_at<claim.issued_at OR p_commit_at>=claim.deadline
       OR p_park_raw_at<claim.issued_at OR p_park_raw_at>=claim.deadline OR p_terminal_raw_at<claim.issued_at THEN RETURN; END IF;

    SELECT e.* INTO prior_park FROM v2_voice.callback_station_service_evidence AS e
    WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt AND e.kind='station_park';
    SELECT e.* INTO prior_terminal FROM v2_voice.callback_station_service_evidence AS e
    WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt AND e.kind='station_terminal';
    IF prior_park.sequence IS NOT NULL OR prior_terminal.sequence IS NOT NULL THEN
        sampled_now := clock_timestamp();
        IF sampled_now<grant_from OR sampled_now>=grant_until THEN RETURN; END IF;
        -- Replay the stored whole pair even after original runtime retirement.
        IF (prior_park.runtime_id,prior_park.switch_core,prior_park.adapter_boot,prior_park.observation_id,prior_park.leg,
                prior_park.sequence,prior_park.raw_at,prior_park.commit_at,prior_park.evidence_version,prior_park.canonical_body,prior_park.digest)
              =(p_runtime,p_core,p_adapter,p_observation,p_leg,p_park_sequence,p_park_raw_at,p_commit_at,2,p_body,body_digest)
           AND (prior_terminal.runtime_id,prior_terminal.switch_core,prior_terminal.adapter_boot,prior_terminal.observation_id,
                prior_terminal.leg,prior_terminal.sequence,prior_terminal.raw_at,prior_terminal.commit_at,prior_terminal.evidence_version,
                prior_terminal.canonical_body,prior_terminal.digest)
              =(p_runtime,p_core,p_adapter,p_observation,p_leg,p_terminal_sequence,p_terminal_raw_at,p_commit_at,2,p_body,body_digest)
           AND prior_park.recorded_at=prior_terminal.recorded_at THEN
            RETURN QUERY SELECT 'replayed'::text,prior_park.digest,prior_park.recorded_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    IF NOT claim.enabled OR claim.state<>'reserved' OR claim.settled_at IS NOT NULL THEN RETURN; END IF;
    PERFORM FROM v2_voice.callback_station_runtimes AS v
    JOIN v2_voice.observations AS o ON o.tenant_id=v.tenant_id AND o.binding=v.binding AND o.queue_id=v.queue_id AND o.id=v.observation_id
    WHERE v.tenant_id=p_tenant AND v.runtime_id=p_runtime AND v.binding=claim.binding AND v.queue_id=claim.queue_id
      AND v.adapter_boot=p_adapter AND v.switch_core=p_core AND v.observation_id=p_observation
      AND v.retired_at IS NULL AND v.drained_at IS NULL AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
    FOR SHARE OF v,o;
    IF NOT FOUND THEN RETURN; END IF;

    -- Raw cached event clocks may predate the separately sampled Answer
    -- commitment. Same-core sequence establishes the order of the two events.
    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until
       OR greatest(p_commit_at,p_park_raw_at,p_terminal_raw_at)>sampled_now THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_station_service_evidence
            (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,kind,leg,sequence,raw_at,
                commit_at,evidence_version,canonical_body,digest,recorded_at)
        VALUES
            (p_tenant,p_attempt,p_runtime,p_core,p_adapter,p_observation,'station_park',p_leg,p_park_sequence,p_park_raw_at,
                p_commit_at,2,p_body,body_digest,sampled_now),
            (p_tenant,p_attempt,p_runtime,p_core,p_adapter,p_observation,'station_terminal',p_leg,p_terminal_sequence,p_terminal_raw_at,
                p_commit_at,2,p_body,body_digest,sampled_now);
        GET DIAGNOSTICS inserted_count = ROW_COUNT;
        IF inserted_count<>2 OR clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN
            RAISE EXCEPTION 'callback station pair lost its authority' USING ERRCODE='P1005';
        END IF;
    EXCEPTION WHEN unique_violation THEN
        sampled_now := clock_timestamp();
        IF sampled_now>=grant_from AND sampled_now<grant_until THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    WHEN SQLSTATE 'P1005' THEN
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,body_digest,sampled_now;
END;
$station_service_pair$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;
ALTER FUNCTION v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid) OWNER TO v2_callback_station_service_claim_definer;
ALTER FUNCTION v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid) OWNER TO v2_callback_station_service_claim_definer;
ALTER FUNCTION v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid,bigint,bytea) OWNER TO v2_callback_station_service_claim_definer;
ALTER FUNCTION v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea) OWNER TO v2_callback_station_service_claim_definer;
ALTER FUNCTION v2_voice.record_callback_station_evidence(bytea,uuid,uuid,uuid,text,uuid,bigint,timestamptz,bytea)
    OWNER TO v2_callback_station_service_evidence_definer;
ALTER FUNCTION v2_voice.record_callback_station_pair(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,timestamptz,bigint,timestamptz,bytea)
    OWNER TO v2_callback_station_service_evidence_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_station_service_claim_definer,v2_callback_station_service_evidence_definer;
REVOKE ALL ON FUNCTION v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid)
    FROM PUBLIC,v2_routing,v2_callback_station_witness;
REVOKE ALL ON FUNCTION v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid)
    FROM PUBLIC,v2_routing,v2_callback_station_witness;
REVOKE ALL ON FUNCTION v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid,bigint,bytea)
    FROM PUBLIC,v2_routing,v2_callback_station_witness;
REVOKE ALL ON FUNCTION v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea)
    FROM PUBLIC,v2_routing,v2_callback_station_witness;
REVOKE ALL ON FUNCTION v2_voice.record_callback_station_evidence(bytea,uuid,uuid,uuid,text,uuid,bigint,timestamptz,bytea)
    FROM PUBLIC,v2_routing,v2_callback_station_service_executor;
REVOKE ALL ON FUNCTION v2_voice.record_callback_station_pair(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,timestamptz,bigint,timestamptz,bytea)
    FROM PUBLIC,v2_routing,v2_callback_station_service_executor;
GRANT EXECUTE ON FUNCTION v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid)
    TO v2_callback_station_service_executor;
GRANT EXECUTE ON FUNCTION v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid)
    TO v2_callback_station_service_executor;
GRANT EXECUTE ON FUNCTION v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid,bigint,bytea)
    TO v2_callback_station_service_executor;
GRANT EXECUTE ON FUNCTION v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea)
    TO v2_callback_station_service_executor;
GRANT EXECUTE ON FUNCTION v2_voice.record_callback_station_evidence(bytea,uuid,uuid,uuid,text,uuid,bigint,timestamptz,bytea)
    TO v2_callback_station_witness;
GRANT EXECUTE ON FUNCTION v2_voice.record_callback_station_pair(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,timestamptz,bigint,timestamptz,bytea)
    TO v2_callback_station_witness;
