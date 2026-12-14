-- Disposable pickup authority for a proved physical callback bridge.
DO $roles$
DECLARE
    name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'physical pickup requires a disposable qualification database';
    END IF;
    FOREACH name IN ARRAY ARRAY['v2_callback_pickup_native_witness_qa','v2_callback_pickup_station_media_qa',
        'v2_callback_pickup_recipient_media_qa','v2_callback_pickup_physical_runtime_qa','v2_callback_physical_pickup_definer'] LOOP
        login_role := name<>'v2_callback_physical_pickup_definer';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name
              AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
           OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r ON r.oid IN (m.roleid,m.member)
                      WHERE r.rolname=name) THEN
            RAISE EXCEPTION 'unexpected physical pickup role privileges';
        END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_pickup_registry (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('native_bridge','station_media','recipient_media','project')),
    source_id uuid NOT NULL,
    role_oid oid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32 AND leaf_fingerprint<>decode(repeat('00',32),'hex')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id,kind),
    UNIQUE (tenant_id,attempt_id,source_id),
    UNIQUE (tenant_id,attempt_id,role_oid),
    UNIQUE (tenant_id,attempt_id,leaf_fingerprint),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_bridge_grant_preparations(tenant_id,attempt_id),
    CHECK ('00000000-0000-0000-0000-000000000000'::uuid NOT IN (tenant_id,attempt_id,runtime_id,source_id)),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_pickup_evidence (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    grant_id uuid NOT NULL REFERENCES v2_voice.callback_physical_bridge_grants(grant_id),
    switch_core uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('native_bridge','station_media','recipient_media')),
    bridge_sequence bigint NOT NULL CHECK (bridge_sequence>0),
    commit_at timestamptz NOT NULL,
    observed_at timestamptz NOT NULL,
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 2048),
    digest bytea NOT NULL CHECK (octet_length(digest)=32 AND digest=sha256(canonical_body)),
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id,kind),
    FOREIGN KEY (tenant_id,attempt_id,kind) REFERENCES v2_voice.callback_physical_pickup_registry(tenant_id,attempt_id,kind),
    CHECK (isfinite(commit_at) AND isfinite(observed_at) AND isfinite(recorded_at)
        AND commit_at<=observed_at AND observed_at<=recorded_at AND recorded_at<commit_at+interval '2 seconds')
);
CREATE UNIQUE INDEX IF NOT EXISTS physical_pickup_native_sequence ON v2_voice.callback_physical_pickup_evidence(switch_core,bridge_sequence)
    WHERE kind='native_bridge';

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_pickups (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    grant_id uuid NOT NULL UNIQUE REFERENCES v2_voice.callback_physical_bridge_grants(grant_id),
    interaction_id uuid NOT NULL,
    revision bigint NOT NULL,
    event_id uuid NOT NULL,
    native_digest bytea NOT NULL CHECK (octet_length(native_digest)=32),
    station_digest bytea NOT NULL CHECK (octet_length(station_digest)=32),
    recipient_digest bytea NOT NULL CHECK (octet_length(recipient_digest)=32),
    bridge_sequence bigint NOT NULL CHECK (bridge_sequence>0),
    commit_at timestamptz NOT NULL,
    projected_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_bridge_grant_preparations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,event_id) REFERENCES v2_routing.outbox(tenant_id,id),
    CHECK (isfinite(commit_at) AND isfinite(projected_at) AND commit_at<=projected_at AND projected_at<commit_at+interval '2 seconds')
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_physical_pickup() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $preserve$
BEGIN
    IF TG_OP='UPDATE' AND TG_TABLE_NAME='callback_physical_pickup_registry'
        AND (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'physical pickup history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_physical_pickup() FROM PUBLIC;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_pickup_native_witness_qa,v2_callback_pickup_station_media_qa,
    v2_callback_pickup_recipient_media_qa,v2_callback_pickup_physical_runtime_qa,v2_callback_physical_pickup_definer;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_physical_pickup_definer;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_bridge_grant_predecessor(bytea,uuid,uuid,uuid,bytea,bytea,bytea,bytea)
    TO v2_callback_physical_pickup_definer;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_park_wire_clock(timestamptz) TO v2_callback_physical_pickup_definer;

DO $policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_pickup_registry'::regclass,
        'v2_voice.callback_physical_pickup_evidence'::regclass,'v2_voice.callback_physical_pickups'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_pickup_native_witness_qa,
            v2_callback_pickup_station_media_qa,v2_callback_pickup_recipient_media_qa,v2_callback_pickup_physical_runtime_qa',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_physical_pickup_definer',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_pickup ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_pickup BEFORE UPDATE OR DELETE ON %s FOR EACH ROW
            EXECUTE FUNCTION v2_voice.preserve_callback_physical_pickup()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_pickup_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_pickup_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT
            EXECUTE FUNCTION v2_voice.preserve_callback_physical_pickup()',relation);
        IF relation<>'v2_voice.callback_physical_pickup_registry'::regclass THEN
            EXECUTE format('GRANT INSERT ON %s TO v2_callback_physical_pickup_definer',relation);
            EXECUTE format('DROP POLICY IF EXISTS physical_pickup_insert ON %s',relation);
            EXECUTE format('CREATE POLICY physical_pickup_insert ON %s FOR INSERT TO v2_callback_physical_pickup_definer WITH CHECK (%s)',
                relation,tenant_scope);
        END IF;
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_pickup_registry'::regclass,
        'v2_voice.callback_physical_pickup_evidence'::regclass,'v2_voice.callback_physical_pickups'::regclass,
        'v2_voice.callback_physical_bridge_grants'::regclass,'v2_voice.callback_physical_park_proofs'::regclass,
        'v2_voice.callback_custody_execution_grants'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS physical_pickup_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_pickup_read ON %s FOR SELECT TO v2_callback_physical_pickup_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
END;
$policies$;

GRANT SELECT ON v2_voice.callback_physical_bridge_grants TO v2_callback_physical_pickup_definer;
GRANT SELECT (tenant_id,attempt_id,park_sequence) ON v2_voice.callback_physical_park_proofs TO v2_callback_physical_pickup_definer;
GRANT SELECT (tenant_id,attempt_id,readiness_nonce,station_leg,recipient_leg,granted_at)
    ON v2_voice.callback_custody_execution_grants TO v2_callback_physical_pickup_definer;
GRANT UPDATE (enabled) ON v2_voice.callback_physical_pickup_registry TO v2_callback_physical_pickup_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,claimed_at,bridge_seq,bridge_at,bridge_claimed_at,
    station_terminal_seq,recipient_terminal_seq,finalized_at) ON v2_voice.callback_joined_attempts TO v2_callback_physical_pickup_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,queue_id,agent_id,offer_revision,state),UPDATE (state)
    ON v2_voice.callback_reservations TO v2_callback_physical_pickup_definer;
GRANT SELECT (tenant_id,id,queue_id,revision,work_kind,state,assigned_agent_id),UPDATE (state,revision)
    ON v2_routing.interactions TO v2_callback_physical_pickup_definer;
GRANT SELECT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at),
    INSERT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at)
    ON v2_routing.outbox TO v2_callback_physical_pickup_definer;

DROP POLICY IF EXISTS physical_pickup_authority_lock ON v2_voice.callback_physical_pickup_registry;
CREATE POLICY physical_pickup_authority_lock ON v2_voice.callback_physical_pickup_registry
    FOR UPDATE TO v2_callback_physical_pickup_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS physical_pickup_reservation ON v2_voice.callback_reservations;
CREATE POLICY physical_pickup_reservation ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_physical_pickup_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='connected');
DROP POLICY IF EXISTS physical_pickup_work ON v2_routing.interactions;
CREATE POLICY physical_pickup_work ON v2_routing.interactions AS RESTRICTIVE FOR UPDATE TO v2_callback_physical_pickup_definer
    USING (work_kind='callback' AND state='callback_reserved') WITH CHECK (work_kind='callback' AND state='callback_active');
DROP POLICY IF EXISTS physical_pickup_outbox ON v2_routing.outbox;
CREATE POLICY physical_pickup_outbox ON v2_routing.outbox AS RESTRICTIVE FOR INSERT TO v2_callback_physical_pickup_definer
    WITH CHECK (event_kind='interaction.callback_bridged');

CREATE OR REPLACE FUNCTION v2_voice.lock_callback_physical_pickup_authority(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_kind text
) RETURNS SETOF v2_voice.callback_physical_pickup_registry
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $authority$
DECLARE
    expected_login text;
    caller_oid oid;
BEGIN
    expected_login := CASE p_kind WHEN 'native_bridge' THEN 'v2_callback_pickup_native_witness_qa'
        WHEN 'station_media' THEN 'v2_callback_pickup_station_media_qa'
        WHEN 'recipient_media' THEN 'v2_callback_pickup_recipient_media_qa'
        WHEN 'project' THEN 'v2_callback_pickup_physical_runtime_qa' END;
    IF expected_login IS NULL OR SESSION_USER<>expected_login OR current_setting('transaction_isolation')<>'read committed'
        OR p_tenant IS NULL OR p_attempt IS NULL OR p_runtime IS NULL OR coalesce(octet_length(p_leaf),0)<>32 THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_registry AS r
        WHERE (r.tenant_id,r.attempt_id,r.runtime_id,r.kind,r.role_oid,r.leaf_fingerprint)
            =(p_tenant,p_attempt,p_runtime,p_kind,caller_oid,p_leaf) AND r.enabled
            AND clock_timestamp()>=r.not_before AND clock_timestamp()<r.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    RETURN QUERY SELECT r.* FROM v2_voice.callback_physical_pickup_registry AS r
    WHERE (r.tenant_id,r.attempt_id,r.runtime_id,r.kind,r.role_oid,r.leaf_fingerprint)
        =(p_tenant,p_attempt,p_runtime,p_kind,caller_oid,p_leaf) AND r.enabled
        AND clock_timestamp()>=r.not_before AND clock_timestamp()<r.not_after
    FOR SHARE OF r;
END;
$authority$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_record_callback_physical_pickup_evidence(
    p_leaf bytea,p_body bytea,p_digest bytea
) RETURNS TABLE(outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $record$
DECLARE
    body jsonb;
    kind_name text;
    scope_ids uuid[];
    raw_times timestamptz[];
    clocks text[] := ARRAY[]::text[];
    value timestamptz;
    body_proof_digest bytea;
    seq bigint;
    first_seq bigint;
    last_seq bigint;
    packets integer;
    expected bytea;
    registry v2_voice.callback_physical_pickup_registry%ROWTYPE;
    grant_row v2_voice.callback_physical_bridge_grants%ROWTYPE;
    existing v2_voice.callback_physical_pickup_evidence%ROWTYPE;
    guarded record;
    b_park bigint;
    instant timestamptz;
    cutoff timestamptz;
BEGIN
    IF SESSION_USER NOT IN ('v2_callback_pickup_native_witness_qa','v2_callback_pickup_station_media_qa',
        'v2_callback_pickup_recipient_media_qa') OR current_setting('transaction_isolation')<>'read committed'
        OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 2048 OR coalesce(octet_length(p_digest),0)<>32
        OR sha256(p_body)<>p_digest THEN RETURN; END IF;
    BEGIN
        body := convert_from(p_body,'UTF8')::jsonb;
        kind_name := body->>'kind';
        scope_ids := ARRAY[(body->>'tenant')::uuid,(body->>'attempt')::uuid,(body->>'runtime')::uuid,
            (body->>'switchCore')::uuid,(body->>'adapterBoot')::uuid,(body->>'station')::uuid,
            (body->>'recipient')::uuid,(body->>'grantId')::uuid,(body->>'nonce')::uuid,(body->>'sourceId')::uuid];
        raw_times := ARRAY[(body->>'commitAt')::timestamptz,(body->>'firstRawAt')::timestamptz,
            (body->>'lastRawAt')::timestamptz,(body->>'observedAt')::timestamptz];
        body_proof_digest := decode(body->>'proofDigest','hex');
        seq := (body->>'bridgeSequence')::bigint;
        first_seq := (body->>'firstSequence')::bigint;
        last_seq := (body->>'lastSequence')::bigint;
        packets := (body->>'packets')::integer;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    IF coalesce(kind_name,'') NOT IN ('native_bridge','station_media','recipient_media')
       OR array_position(scope_ids,NULL) IS NOT NULL OR coalesce(octet_length(body_proof_digest),0)<>32
       OR coalesce(seq,0)<=0 OR first_seq IS NULL OR last_seq IS NULL OR packets IS NULL THEN RETURN; END IF;
    FOREACH value IN ARRAY raw_times LOOP
        IF v2_voice.callback_physical_park_wire_clock(value) IS NULL THEN RETURN; END IF;
        clocks := array_append(clocks,v2_voice.callback_physical_park_wire_clock(value));
    END LOOP;
    IF raw_times[4]<greatest(raw_times[1],raw_times[3]) THEN RETURN; END IF;
    IF kind_name='native_bridge' THEN
        -- FreeSWITCH holds a cached raw clock separate from its fresh guarded commit.
        IF first_seq<>seq OR last_seq<>seq OR packets<>0 OR raw_times[2]<>raw_times[3] THEN RETURN; END IF;
    ELSE
        IF first_seq<0 OR last_seq<=first_seq OR packets NOT BETWEEN 12 AND 256
            OR raw_times[2]<raw_times[1] OR raw_times[3]<=raw_times[2] THEN RETURN; END IF;
        IF last_seq-first_seq NOT BETWEEN packets-1 AND 4096 THEN RETURN; END IF;
    END IF;
    expected := convert_to(regexp_replace(json_build_object(
        'tenant',scope_ids[1],'attempt',scope_ids[2],'runtime',scope_ids[3],'switchCore',scope_ids[4],'adapterBoot',scope_ids[5],
        'station',scope_ids[6],'recipient',scope_ids[7],'grantId',scope_ids[8],'nonce',scope_ids[9],'proofDigest',encode(body_proof_digest,'hex'),
        'kind',kind_name,'sourceId',scope_ids[10],'bridgeSequence',seq,'commitAt',clocks[1],
        'firstSequence',first_seq,'lastSequence',last_seq,'packets',packets,'firstRawAt',clocks[2],'lastRawAt',clocks[3],
        'observedAt',clocks[4])::text,'[[:space:]]','','g'),'UTF8');
    IF p_body<>expected THEN RETURN; END IF;
    SELECT a.* INTO registry FROM v2_voice.lock_callback_physical_pickup_authority(p_leaf,scope_ids[1],scope_ids[2],scope_ids[3],kind_name) AS a;
    IF NOT FOUND OR registry.source_id<>scope_ids[10] THEN RETURN; END IF;
    SELECT g.* INTO grant_row FROM v2_voice.callback_physical_bridge_grants AS g
    WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,g.grant_id,g.proof_digest)
        =(scope_ids[1],scope_ids[2],scope_ids[3],scope_ids[4],scope_ids[5],scope_ids[6],scope_ids[7],scope_ids[8],body_proof_digest);
    IF NOT FOUND OR NOT EXISTS (SELECT 1 FROM v2_voice.callback_custody_execution_grants AS c
        WHERE (c.tenant_id,c.attempt_id,c.readiness_nonce)=(scope_ids[1],scope_ids[2],scope_ids[9])) THEN RETURN; END IF;
    SELECT e.* INTO existing FROM v2_voice.callback_physical_pickup_evidence AS e
    WHERE (e.tenant_id,e.attempt_id,e.kind)=(scope_ids[1],scope_ids[2],kind_name);
    IF FOUND THEN
        IF clock_timestamp()<registry.not_before OR clock_timestamp()>=registry.not_after THEN RETURN; END IF;
        IF existing.canonical_body=p_body AND existing.digest=p_digest THEN
            RETURN QUERY SELECT 'replayed'::text,existing.digest,existing.recorded_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;
    SELECT p.park_sequence INTO b_park FROM v2_voice.callback_physical_park_proofs AS p
    WHERE (p.tenant_id,p.attempt_id)=(scope_ids[1],scope_ids[2]);
    IF NOT FOUND OR seq<=b_park OR raw_times[1]<grant_row.granted_at OR raw_times[1]>=grant_row.execute_until THEN RETURN; END IF;
    IF EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence AS e
        WHERE (e.tenant_id,e.attempt_id)=(scope_ids[1],scope_ids[2])
          AND (e.grant_id,e.bridge_sequence,e.commit_at) IS DISTINCT FROM (scope_ids[8],seq,raw_times[1])) THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        RETURN;
    END IF;
    SELECT p.* INTO guarded FROM v2_voice.callback_physical_bridge_grant_predecessor(p_leaf,scope_ids[1],scope_ids[2],scope_ids[3],
        grant_row.proof_digest,grant_row.anchor_digest,grant_row.v4_grant_digest,grant_row.envelope_digest) AS p;
    IF NOT FOUND THEN RETURN; END IF;
    instant := clock_timestamp();
    cutoff := least(grant_row.original_deadline,guarded.first_until,registry.not_after,raw_times[1]+interval '2 seconds');
    IF instant<greatest(raw_times[4],registry.not_before) OR instant>=cutoff THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_physical_pickup_evidence
            (tenant_id,attempt_id,grant_id,switch_core,kind,bridge_sequence,commit_at,observed_at,canonical_body,digest,recorded_at)
        VALUES (scope_ids[1],scope_ids[2],scope_ids[8],scope_ids[4],kind_name,seq,raw_times[1],raw_times[4],p_body,p_digest,instant);
        IF clock_timestamp()>=cutoff THEN RAISE SQLSTATE 'P1013'; END IF;
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        RETURN;
    WHEN SQLSTATE 'P1013' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,p_digest,instant;
END;
$record$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_project_callback_physical_pickup(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_grant uuid
) RETURNS TABLE(outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $project$
DECLARE
    registry v2_voice.callback_physical_pickup_registry%ROWTYPE;
    grant_row v2_voice.callback_physical_bridge_grants%ROWTYPE;
    native v2_voice.callback_physical_pickup_evidence%ROWTYPE;
    station v2_voice.callback_physical_pickup_evidence%ROWTYPE;
    recipient v2_voice.callback_physical_pickup_evidence%ROWTYPE;
    current_scope record;
    work record;
    evidence_roles integer;
    evidence_until timestamptz;
    instant timestamptz;
    cutoff timestamptz;
    pickup_revision bigint;
    pickup_event uuid;
BEGIN
    SELECT a.* INTO registry FROM v2_voice.lock_callback_physical_pickup_authority(p_leaf,p_tenant,p_attempt,p_runtime,'project') AS a;
    IF NOT FOUND OR p_grant IS NULL THEN RETURN; END IF;
    SELECT g.* INTO grant_row FROM v2_voice.callback_physical_bridge_grants AS g
    WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.grant_id)=(p_tenant,p_attempt,p_runtime,p_grant);
    IF NOT FOUND THEN RETURN; END IF;
    IF EXISTS (SELECT FROM v2_voice.callback_physical_pickups AS p
        WHERE (p.tenant_id,p.attempt_id,p.grant_id)=(p_tenant,p_attempt,p_grant)) THEN
        IF clock_timestamp()>=registry.not_before AND clock_timestamp()<registry.not_after THEN
            RETURN QUERY SELECT 'replayed'::text;
        END IF;
        RETURN;
    END IF;
    SELECT e.* INTO native FROM v2_voice.callback_physical_pickup_evidence AS e
    WHERE (e.tenant_id,e.attempt_id,e.kind)=(p_tenant,p_attempt,'native_bridge');
    IF NOT FOUND THEN RETURN; END IF;
    SELECT e.* INTO station FROM v2_voice.callback_physical_pickup_evidence AS e
    WHERE (e.tenant_id,e.attempt_id,e.kind)=(p_tenant,p_attempt,'station_media');
    IF NOT FOUND THEN RETURN; END IF;
    SELECT e.* INTO recipient FROM v2_voice.callback_physical_pickup_evidence AS e
    WHERE (e.tenant_id,e.attempt_id,e.kind)=(p_tenant,p_attempt,'recipient_media');
    IF NOT FOUND OR (native.grant_id,native.switch_core) IS DISTINCT FROM (p_grant,grant_row.switch_core)
        OR (station.grant_id,station.switch_core,station.bridge_sequence,station.commit_at)
            IS DISTINCT FROM (native.grant_id,native.switch_core,native.bridge_sequence,native.commit_at)
        OR (recipient.grant_id,recipient.switch_core,recipient.bridge_sequence,recipient.commit_at)
            IS DISTINCT FROM (native.grant_id,native.switch_core,native.bridge_sequence,native.commit_at)
        OR native.commit_at<grant_row.granted_at OR native.commit_at>=grant_row.execute_until THEN RETURN; END IF;
    -- Retain all three independent access grants through the transition.
    SELECT count(*),min(a.not_after) INTO evidence_roles,evidence_until
    FROM (
        SELECT r.not_after
        FROM v2_voice.callback_physical_pickup_registry AS r
        WHERE (r.tenant_id,r.attempt_id,r.runtime_id)=(p_tenant,p_attempt,p_runtime) AND r.enabled
          AND r.kind IN ('native_bridge','station_media','recipient_media')
          AND clock_timestamp()>=r.not_before AND clock_timestamp()<r.not_after
        ORDER BY r.kind FOR SHARE OF r
    ) AS a;
    IF evidence_roles<>3 THEN RETURN; END IF;
    SELECT s.* INTO current_scope FROM v2_voice.callback_physical_bridge_grant_predecessor(p_leaf,p_tenant,p_attempt,p_runtime,
        grant_row.proof_digest,grant_row.anchor_digest,grant_row.v4_grant_digest,grant_row.envelope_digest) AS s;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT r.interaction_id,r.agent_id,r.offer_revision INTO work
    FROM v2_voice.callback_reservations AS r
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
    WHERE (r.tenant_id,r.attempt_id)=(p_tenant,p_attempt) AND r.state='reserved' AND i.state='callback_reserved' AND i.work_kind='callback'
       AND r.offer_revision<9223372036854775806 AND i.revision-1=r.offer_revision;
    IF NOT FOUND THEN RETURN; END IF;
    instant := clock_timestamp();
    cutoff := least(grant_row.original_deadline,current_scope.first_until,registry.not_after,evidence_until,native.commit_at+interval '2 seconds');
    IF instant<greatest(registry.not_before,native.recorded_at,station.recorded_at,recipient.recorded_at) OR instant>=cutoff THEN RETURN; END IF;
    pickup_revision := work.offer_revision+2;
    pickup_event := gen_random_uuid();
    BEGIN
        UPDATE v2_routing.interactions AS i SET state='callback_active',revision=pickup_revision
        WHERE (i.tenant_id,i.id,i.assigned_agent_id,i.revision)=(p_tenant,work.interaction_id,work.agent_id,pickup_revision-1)
          AND i.work_kind='callback' AND i.state='callback_reserved';
        IF NOT FOUND THEN RAISE SQLSTATE 'P1014'; END IF;
        UPDATE v2_voice.callback_reservations AS r SET state='connected'
        WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.offer_revision)
            =(p_tenant,p_attempt,work.interaction_id,work.agent_id,work.offer_revision) AND r.state='reserved';
        IF NOT FOUND THEN RAISE SQLSTATE 'P1014'; END IF;
        INSERT INTO v2_routing.outbox (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,pickup_event,work.interaction_id,pickup_revision,'interaction.callback_bridged',work.agent_id,native.commit_at);
        INSERT INTO v2_voice.callback_physical_pickups (tenant_id,attempt_id,grant_id,interaction_id,revision,event_id,
            native_digest,station_digest,recipient_digest,bridge_sequence,commit_at,projected_at)
        VALUES (p_tenant,p_attempt,p_grant,work.interaction_id,pickup_revision,pickup_event,
            native.digest,station.digest,recipient.digest,native.bridge_sequence,native.commit_at,instant);
        IF clock_timestamp()>=cutoff THEN RAISE SQLSTATE 'P1014'; END IF;
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text;
        RETURN;
    WHEN SQLSTATE 'P1014' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text;
END;
$project$;

GRANT SELECT (tenant_id,attempt_id,runtime_id,bound_epoch,browser_revision,ready_until,enabled,not_before,not_after)
    ON v2_voice.callback_browser_station_links TO v2_callback_physical_pickup_definer;
GRANT SELECT (tenant_id,epoch) ON v2_voice.callback_browser_link_epochs TO v2_callback_physical_pickup_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,deadline,stop_reason,settled_at)
    ON v2_voice.callback_station_claims TO v2_callback_physical_pickup_definer;
DROP POLICY IF EXISTS physical_pickup_read ON v2_voice.callback_browser_station_links;
CREATE POLICY physical_pickup_read ON v2_voice.callback_browser_station_links FOR SELECT TO v2_callback_physical_pickup_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS physical_pickup_read ON v2_voice.callback_browser_link_epochs;
CREATE POLICY physical_pickup_read ON v2_voice.callback_browser_link_epochs FOR SELECT TO v2_callback_physical_pickup_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS physical_pickup_read ON v2_voice.callback_station_claims;
CREATE POLICY physical_pickup_read ON v2_voice.callback_station_claims FOR SELECT TO v2_callback_physical_pickup_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

-- The calling browser role validates and locks the original owner session.
-- This predicate only corroborates the active physical pickup lineage.
CREATE OR REPLACE FUNCTION v2_voice.callback_physical_pickup_owner_current(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_epoch bigint,p_original_revision bigint
) RETURNS boolean
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $owner$
    SELECT EXISTS (
        SELECT 1 FROM v2_voice.callback_physical_pickups AS p
        JOIN v2_voice.callback_physical_bridge_grants AS g USING (tenant_id,attempt_id,grant_id)
        JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_custody_execution_grants AS v4 USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_browser_station_links AS l USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_browser_link_epochs AS e ON e.tenant_id=p.tenant_id AND e.epoch=l.bound_epoch
        JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.assigned_agent_id,i.revision,i.queue_id)
            =(r.tenant_id,r.interaction_id,r.agent_id,p.revision,r.queue_id)
        JOIN v2_routing.outbox AS o ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.agent_id,o.occurred_at)
            =(p.tenant_id,p.event_id,p.interaction_id,p.revision,r.agent_id,p.commit_at)
        WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
          AND (p.tenant_id,p.attempt_id,g.runtime_id,c.runtime_id,l.runtime_id,e.epoch,l.browser_revision)
              =(p_tenant,p_attempt,p_runtime,p_runtime,p_runtime,p_epoch,p_original_revision)
          AND (j.station_leg,j.recipient_leg,j.claimed_at)=(g.station_leg,g.recipient_leg,v4.granted_at)
          AND (j.station_leg,j.recipient_leg)=(v4.station_leg,v4.recipient_leg)
          AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.bridge_at IS NULL
          AND p.interaction_id=r.interaction_id AND p.revision-1=p_original_revision AND p_original_revision-1=r.offer_revision
          AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
          AND c.stop_reason IS NULL AND c.settled_at IS NULL AND c.deadline=g.original_deadline
          AND r.state='connected' AND i.work_kind='callback' AND i.state='callback_active' AND o.event_kind='interaction.callback_bridged'
          AND l.enabled AND clock_timestamp()>=l.not_before AND clock_timestamp()<least(l.not_after,l.ready_until,c.deadline)
          AND EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence AS n
              WHERE (n.tenant_id,n.attempt_id,n.kind,n.digest,n.grant_id,n.bridge_sequence,n.commit_at)
                  =(p.tenant_id,p.attempt_id,'native_bridge',p.native_digest,p.grant_id,p.bridge_sequence,p.commit_at))
          AND EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence AS s
              WHERE (s.tenant_id,s.attempt_id,s.kind,s.digest,s.grant_id,s.bridge_sequence,s.commit_at)
                  =(p.tenant_id,p.attempt_id,'station_media',p.station_digest,p.grant_id,p.bridge_sequence,p.commit_at))
          AND EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence AS b
              WHERE (b.tenant_id,b.attempt_id,b.kind,b.digest,b.grant_id,b.bridge_sequence,b.commit_at)
                  =(p.tenant_id,p.attempt_id,'recipient_media',p.recipient_digest,p.grant_id,p.bridge_sequence,p.commit_at))
    )
$owner$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_pickup_definer;
DO $functions$
DECLARE
    fn regprocedure;
BEGIN
    FOREACH fn IN ARRAY ARRAY['v2_voice.lock_callback_physical_pickup_authority(bytea,uuid,uuid,uuid,text)'::regprocedure,
        'v2_voice.pilot_record_callback_physical_pickup_evidence(bytea,bytea,bytea)'::regprocedure,
        'v2_voice.pilot_project_callback_physical_pickup(bytea,uuid,uuid,uuid,uuid)'::regprocedure,
        'v2_voice.callback_physical_pickup_owner_current(uuid,uuid,uuid,bigint,bigint)'::regprocedure] LOOP
        EXECUTE format('ALTER FUNCTION %s OWNER TO v2_callback_physical_pickup_definer',fn);
        EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC',fn);
    END LOOP;
END;
$functions$;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_pickup_definer;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_record_callback_physical_pickup_evidence(bytea,bytea,bytea)
    TO v2_callback_pickup_native_witness_qa,v2_callback_pickup_station_media_qa,v2_callback_pickup_recipient_media_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_project_callback_physical_pickup(bytea,uuid,uuid,uuid,uuid)
    TO v2_callback_pickup_physical_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_pickup_owner_current(uuid,uuid,uuid,bigint,bigint)
    TO v2_callback_browser_link_definer;
