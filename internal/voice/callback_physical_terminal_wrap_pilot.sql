-- Disposable receipt intake and Wrap-up for the P11b physical pickup path.
DO $roles$
DECLARE
    name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'physical callback terminal intake requires a disposable qualification database';
    END IF;
    FOREACH name IN ARRAY ARRAY['v2_callback_physical_terminal_report_runtime_qa','v2_callback_physical_terminal_wrap_runtime_qa',
        'v2_callback_physical_terminal_report_definer','v2_callback_physical_terminal_wrap_definer'] LOOP
        login_role := name IN ('v2_callback_physical_terminal_report_runtime_qa','v2_callback_physical_terminal_wrap_runtime_qa');
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname=name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname=name) THEN
            RAISE EXCEPTION 'unexpected physical callback terminal role privileges';
        END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_terminal_pilot_registry (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('report','wrap')),
    role_oid oid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32 AND leaf_fingerprint<>decode(repeat('00',32),'hex')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    capture_until timestamptz,
    PRIMARY KEY (tenant_id,attempt_id,purpose),
    UNIQUE (tenant_id,attempt_id,role_oid),
    UNIQUE (tenant_id,attempt_id,leaf_fingerprint),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after),
    CHECK ((purpose='report')=(capture_until IS NOT NULL) AND (capture_until IS NULL OR isfinite(capture_until)))
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_terminal_pilot_receipts (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    bridge_grant_id uuid NOT NULL REFERENCES v2_voice.callback_physical_bridge_grants(grant_id),
    switch_core uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    station_sequence bigint NOT NULL,
    recipient_sequence bigint NOT NULL,
    station_raw_at timestamptz NOT NULL,
    recipient_raw_at timestamptz NOT NULL,
    station_observed_at timestamptz NOT NULL,
    recipient_observed_at timestamptz NOT NULL,
    bridge_sequence bigint NOT NULL CHECK (bridge_sequence>0),
    bridge_commit_at timestamptz NOT NULL,
    pickup_event_id uuid NOT NULL,
    pickup_revision bigint NOT NULL CHECK (pickup_revision BETWEEN 3 AND 9223372036854775806),
    capture_until timestamptz NOT NULL,
    anchor_digest bytea NOT NULL CHECK (octet_length(anchor_digest)=32),
    station_digest bytea NOT NULL CHECK (octet_length(station_digest)=32),
    recipient_digest bytea NOT NULL CHECK (octet_length(recipient_digest)=32),
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 8192),
    digest bytea NOT NULL CHECK (octet_length(digest)=32 AND sha256(canonical_body)=digest),
    reporter_role_oid oid NOT NULL,
    reporter_leaf_fingerprint bytea NOT NULL CHECK (octet_length(reporter_leaf_fingerprint)=32),
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_pickups(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,pickup_event_id) REFERENCES v2_routing.outbox(tenant_id,id),
    CHECK (station_leg<>recipient_leg AND station_sequence<>recipient_sequence AND station_digest<>recipient_digest
        AND station_sequence>bridge_sequence AND recipient_sequence>bridge_sequence),
    CHECK (isfinite(station_raw_at) AND isfinite(recipient_raw_at) AND isfinite(station_observed_at) AND isfinite(recipient_observed_at)
        AND isfinite(bridge_commit_at) AND isfinite(recorded_at) AND isfinite(capture_until)
        AND station_raw_at<=station_observed_at AND recipient_raw_at<=recipient_observed_at
        AND greatest(station_observed_at,recipient_observed_at)<capture_until
        AND greatest(station_observed_at,recipient_observed_at)<=recorded_at)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_terminal_pilot_sequences (
    switch_core uuid NOT NULL,
    native_sequence bigint NOT NULL CHECK (native_sequence>0),
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    leg uuid NOT NULL,
    PRIMARY KEY (switch_core,native_sequence),
    UNIQUE (tenant_id,attempt_id,leg),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_terminal_pilot_receipts(tenant_id,attempt_id)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_terminal_pilot_wraps (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    receipt_digest bytea NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision>=4),
    event_id uuid NOT NULL,
    occurred_at timestamptz NOT NULL,
    projected_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,event_id),
    FOREIGN KEY (tenant_id,attempt_id,receipt_digest) REFERENCES v2_voice.callback_physical_terminal_pilot_receipts(tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,event_id) REFERENCES v2_routing.outbox(tenant_id,id),
    CHECK (isfinite(occurred_at) AND isfinite(projected_at) AND occurred_at<=projected_at)
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_physical_terminal_pilot() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    IF TG_TABLE_NAME='callback_physical_terminal_pilot_registry' AND TG_OP='UPDATE'
        AND (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'physical callback terminal history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_physical_terminal_pilot() FROM PUBLIC;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_physical_terminal_report_runtime_qa,v2_callback_physical_terminal_wrap_runtime_qa,
    v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_park_wire_clock(timestamptz)
    TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;

DO $policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_terminal_pilot_registry'::regclass,
        'v2_voice.callback_physical_terminal_pilot_receipts'::regclass,'v2_voice.callback_physical_terminal_pilot_sequences'::regclass,
        'v2_voice.callback_physical_terminal_pilot_wraps'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_physical_terminal_report_runtime_qa,v2_callback_physical_terminal_wrap_runtime_qa',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_terminal_history ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_terminal_history BEFORE UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_physical_terminal_pilot()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_terminal_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_terminal_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_physical_terminal_pilot()',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_terminal_pilot_registry'::regclass,
        'v2_voice.callback_physical_terminal_pilot_receipts'::regclass,'v2_voice.callback_physical_terminal_pilot_sequences'::regclass,
        'v2_voice.callback_physical_terminal_pilot_wraps'::regclass,'v2_voice.callback_physical_pickups'::regclass,
        'v2_voice.callback_physical_pickup_evidence'::regclass,'v2_voice.callback_physical_bridge_grants'::regclass,
        'v2_voice.callback_physical_park_proofs'::regclass,'v2_voice.callback_custody_execution_grants'::regclass,
        'v2_voice.callback_joined_attempts'::regclass,'v2_voice.callback_station_claims'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS physical_terminal_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_terminal_pilot_read ON %s FOR SELECT TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_terminal_pilot_receipts'::regclass,'v2_voice.callback_physical_terminal_pilot_sequences'::regclass] LOOP
        EXECUTE format('GRANT INSERT ON %s TO v2_callback_physical_terminal_report_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS physical_terminal_pilot_append ON %s',relation);
        EXECUTE format('CREATE POLICY physical_terminal_pilot_append ON %s FOR INSERT TO v2_callback_physical_terminal_report_definer WITH CHECK (%s)',relation,tenant_scope);
    END LOOP;
END;
$policies$;

GRANT UPDATE (enabled) ON v2_voice.callback_physical_terminal_pilot_registry
    TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
DROP POLICY IF EXISTS physical_terminal_pilot_lock ON v2_voice.callback_physical_terminal_pilot_registry;
CREATE POLICY physical_terminal_pilot_lock ON v2_voice.callback_physical_terminal_pilot_registry FOR UPDATE
    TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
GRANT INSERT ON v2_voice.callback_physical_terminal_pilot_wraps TO v2_callback_physical_terminal_wrap_definer;
DROP POLICY IF EXISTS physical_terminal_wrap_append ON v2_voice.callback_physical_terminal_pilot_wraps;
CREATE POLICY physical_terminal_wrap_append ON v2_voice.callback_physical_terminal_pilot_wraps FOR INSERT
    TO v2_callback_physical_terminal_wrap_definer WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT SELECT ON v2_voice.callback_physical_pickups TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT ON v2_voice.callback_physical_bridge_grants TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT (tenant_id,attempt_id,grant_id,switch_core,kind,bridge_sequence,commit_at,canonical_body,digest,recorded_at)
    ON v2_voice.callback_physical_pickup_evidence TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT (tenant_id,attempt_id,switch_core,station_leg,recipient_leg,park_sequence,canonical_body,digest,anchor_digest,grant_digest,
    envelope_digest,recorded_at,native_public_key)
    ON v2_voice.callback_physical_park_proofs TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg,custody_digest,readiness_nonce,granted_at,original_deadline)
    ON v2_voice.callback_custody_execution_grants TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
    station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,state,deadline)
    ON v2_voice.callback_reservations TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,binding,queue_id,switch_core,adapter_boot,issued_at,deadline,settled_at)
    ON v2_voice.callback_station_claims TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT (tenant_id,id,queue_id,assigned_agent_id,work_kind,state,revision)
    ON v2_routing.interactions TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT SELECT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at)
    ON v2_routing.outbox TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
GRANT UPDATE (state,revision) ON v2_routing.interactions TO v2_callback_physical_terminal_wrap_definer;
GRANT INSERT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at)
    ON v2_routing.outbox TO v2_callback_physical_terminal_wrap_definer;
DROP POLICY IF EXISTS physical_terminal_wrap_transition ON v2_routing.interactions;
CREATE POLICY physical_terminal_wrap_transition ON v2_routing.interactions FOR UPDATE TO v2_callback_physical_terminal_wrap_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_active')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_wrap_up');
DROP POLICY IF EXISTS physical_terminal_wrap_outbox ON v2_routing.outbox;
CREATE POLICY physical_terminal_wrap_outbox ON v2_routing.outbox FOR INSERT TO v2_callback_physical_terminal_wrap_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND event_kind='interaction.callback_wrap_up');

CREATE OR REPLACE FUNCTION v2_voice.lock_callback_physical_terminal_pilot(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_purpose text)
RETURNS SETOF v2_voice.callback_physical_terminal_pilot_registry
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $authority$
DECLARE
    expected_login text := CASE p_purpose WHEN 'report' THEN 'v2_callback_physical_terminal_report_runtime_qa'
        WHEN 'wrap' THEN 'v2_callback_physical_terminal_wrap_runtime_qa' END;
    caller oid;
BEGIN
    IF expected_login IS NULL OR SESSION_USER<>expected_login OR current_setting('transaction_isolation')<>'read committed'
        OR p_tenant IS NULL OR p_attempt IS NULL OR p_runtime IS NULL OR octet_length(p_leaf) IS DISTINCT FROM 32
        OR p_leaf=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    caller := SESSION_USER::regrole::oid;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_registry AS a
        WHERE (a.tenant_id,a.attempt_id,a.runtime_id,a.purpose,a.role_oid,a.leaf_fingerprint)=(p_tenant,p_attempt,p_runtime,p_purpose,caller,p_leaf)
          AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    RETURN QUERY SELECT a.* FROM v2_voice.callback_physical_terminal_pilot_registry AS a
    WHERE (a.tenant_id,a.attempt_id,a.runtime_id,a.purpose,a.role_oid,a.leaf_fingerprint)=(p_tenant,p_attempt,p_runtime,p_purpose,caller,p_leaf)
      AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after FOR SHARE OF a;
END;
$authority$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_terminal_pilot_compact(p_value json) RETURNS bytea
LANGUAGE sql IMMUTABLE STRICT SET search_path TO pg_catalog,pg_temp AS $compact$
    SELECT convert_to(regexp_replace(p_value::text,'[[:space:]]','','g'),'UTF8')
$compact$;

-- Historical scope. The current browser lease, owner session and End intent
-- confer no authority to manufacture evidence or revoke observed teardown.
CREATE OR REPLACE FUNCTION v2_voice.callback_physical_terminal_has_completed_history(p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS boolean LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $complete_history$
BEGIN
    IF to_regprocedure('v2_voice.callback_physical_completion_confirms_terminal_history(uuid,uuid,uuid)') IS NULL THEN
        RETURN false;
    END IF;
    RETURN v2_voice.callback_physical_completion_confirms_terminal_history(p_tenant,p_attempt,p_runtime);
END;
$complete_history$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_terminal_pilot_scope(p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS TABLE (grant_id uuid,switch_core uuid,adapter_boot uuid,station_leg uuid,recipient_leg uuid,original_deadline timestamptz,
    pickup_revision bigint,pickup_event_id uuid,interaction_id uuid,agent_id uuid,queue_id uuid,bridge_sequence bigint,
    bridge_commit_at timestamptz,pickup_projected_at timestamptz,v5_body bytea,native_body bytea,bridge_grant_digest bytea,
    native_public_key bytea,readiness_nonce uuid,proof_digest bytea,work_state text,work_revision bigint)
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $scope$
    SELECT g.grant_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,g.original_deadline,
        p.revision,p.event_id,p.interaction_id,r.agent_id,r.queue_id,p.bridge_sequence,p.commit_at,p.projected_at,
        b.canonical_body,n.canonical_body,sha256(v2_voice.callback_physical_terminal_pilot_compact(json_build_object(
            'outcome','stored','grantId',g.grant_id,'tenant',g.tenant_id,'attempt',g.attempt_id,'runtime',g.runtime_id,
            'request',g.request_id,'switchCore',g.switch_core,'adapterBoot',g.adapter_boot,'station',g.station_leg,'recipient',g.recipient_leg,
            'proofDigest',encode(g.proof_digest,'hex'),'anchorDigest',encode(g.anchor_digest,'hex'),
            'v4GrantDigest',encode(g.v4_grant_digest,'hex'),'envelopeDigest',encode(g.envelope_digest,'hex'),
            'originalDeadline',v2_voice.callback_physical_park_wire_clock(g.original_deadline),
            'executeUntil',v2_voice.callback_physical_park_wire_clock(g.execute_until)))),b.native_public_key,v.readiness_nonce,g.proof_digest,i.state,i.revision
    FROM v2_voice.callback_physical_pickups AS p
    JOIN v2_voice.callback_physical_bridge_grants AS g ON (g.tenant_id,g.attempt_id,g.grant_id)=(p.tenant_id,p.attempt_id,p.grant_id)
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.deadline)
        =(p.tenant_id,p.attempt_id,p.interaction_id,g.original_deadline)
    JOIN v2_voice.callback_station_claims AS c ON (c.tenant_id,c.attempt_id,c.binding,c.queue_id,c.deadline,c.runtime_id,c.switch_core,c.adapter_boot)
        =(r.tenant_id,r.attempt_id,r.binding,r.queue_id,r.deadline,g.runtime_id,g.switch_core,g.adapter_boot)
    JOIN v2_voice.callback_custody_execution_grants AS v ON (v.tenant_id,v.attempt_id,v.runtime_id,v.switch_core,v.adapter_boot,
        v.station_leg,v.recipient_leg,v.custody_digest,v.original_deadline)
        =(g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,g.anchor_digest,g.original_deadline)
    JOIN v2_voice.callback_joined_attempts AS j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.claimed_at)
        =(v.tenant_id,v.attempt_id,v.station_leg,v.recipient_leg,v.granted_at)
    JOIN v2_voice.callback_physical_park_proofs AS b ON (b.tenant_id,b.attempt_id,b.switch_core,b.station_leg,b.recipient_leg,
        b.digest,b.anchor_digest,b.grant_digest,b.envelope_digest)
        =(g.tenant_id,g.attempt_id,g.switch_core,g.station_leg,g.recipient_leg,g.proof_digest,g.anchor_digest,g.v4_grant_digest,g.envelope_digest)
    JOIN v2_voice.callback_physical_pickup_evidence AS n ON (n.tenant_id,n.attempt_id,n.grant_id,n.switch_core,n.bridge_sequence,n.commit_at,n.kind,n.digest)
        =(p.tenant_id,p.attempt_id,p.grant_id,g.switch_core,p.bridge_sequence,p.commit_at,'native_bridge',p.native_digest)
    JOIN v2_routing.outbox AS o ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
        =(p.tenant_id,p.event_id,p.interaction_id,p.revision,'interaction.callback_bridged',r.agent_id,p.commit_at)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
    WHERE (p.tenant_id,p.attempt_id,g.runtime_id)=(p_tenant,p_attempt,p_runtime)
      AND p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
      AND i.work_kind='callback' AND i.assigned_agent_id=r.agent_id
      AND (r.state='connected' OR (r.state='completed' AND i.state='callback_completed'
           AND v2_voice.callback_physical_terminal_has_completed_history(p_tenant,p_attempt,p_runtime)))
      AND p.revision BETWEEN 3 AND 9223372036854775806 AND r.offer_revision=p.revision-2
      AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
          j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
      AND c.settled_at IS NULL AND c.issued_at<=j.park_at AND j.park_at<=j.claimed_at AND j.park_seq>0
      AND b.park_sequence>j.park_seq AND p.bridge_sequence>b.park_sequence AND sha256(b.canonical_body)=b.envelope_digest
      AND b.recorded_at<=g.granted_at AND g.granted_at<=p.commit_at AND p.commit_at<g.execute_until
      AND p.commit_at<=n.recorded_at AND n.recorded_at<=p.projected_at
      AND p.projected_at<least(p.commit_at+interval '2 seconds',g.original_deadline)
      AND sha256(n.canonical_body)=n.digest
      AND p.native_digest<>p.station_digest AND p.native_digest<>p.recipient_digest AND p.station_digest<>p.recipient_digest
      AND (SELECT count(*)=2 FROM v2_voice.callback_physical_pickup_evidence AS m
           WHERE (m.tenant_id,m.attempt_id,m.grant_id,m.switch_core,m.bridge_sequence,m.commit_at)
            =(p.tenant_id,p.attempt_id,p.grant_id,g.switch_core,p.bridge_sequence,p.commit_at)
            AND m.digest=CASE m.kind WHEN 'station_media' THEN p.station_digest WHEN 'recipient_media' THEN p.recipient_digest END
            AND sha256(m.canonical_body)=m.digest AND m.recorded_at>=p.commit_at AND m.recorded_at<=p.projected_at)
$scope$;

CREATE OR REPLACE FUNCTION v2_voice.resolve_callback_physical_terminal_signer(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS TABLE(native_public_key bytea)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $signer$
DECLARE
    authority record;
BEGIN
    SELECT a.role_oid,a.not_before,a.not_after INTO authority
    FROM v2_voice.lock_callback_physical_terminal_pilot(p_leaf,p_tenant,p_attempt,p_runtime,'report') AS a;
    IF NOT FOUND THEN RETURN; END IF;
    RETURN QUERY SELECT s.native_public_key FROM v2_voice.callback_physical_terminal_pilot_scope(p_tenant,p_attempt,p_runtime) AS s
    WHERE clock_timestamp()>=authority.not_before AND clock_timestamp()<authority.not_after
      AND (s.work_state<>'callback_completed' OR EXISTS (
          SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts AS t
          WHERE (t.tenant_id,t.attempt_id,t.runtime_id,t.reporter_role_oid,t.reporter_leaf_fingerprint)
              =(p_tenant,p_attempt,p_runtime,authority.role_oid,p_leaf)));
END;
$signer$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_terminal_pilot_slot(p_slot json,p_anchor bytea,p_core uuid,p_kind text,
    p_leg uuid,p_bridge_sequence bigint,p_projected timestamptz,p_capture_until timestamptz)
RETURNS TABLE(native_sequence bigint,raw_at timestamptz,observed_at timestamptz,receipt_digest bytea)
LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $slot$
DECLARE
    receipt json := p_slot->'receipt';
    fact json := receipt->'terminal';
    seq bigint;
    raw_time timestamptz;
    observed_time timestamptz;
    slot_digest bytea;
    encoded json;
BEGIN
    BEGIN
        seq := (fact->>'sequence')::bigint;
        raw_time := (fact->>'rawAt')::timestamptz;
        observed_time := (receipt->>'observedAt')::timestamptz;
        slot_digest := decode(p_slot->>'digest','hex');
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    IF seq IS NULL OR seq<=p_bridge_sequence OR octet_length(slot_digest) IS DISTINCT FROM 32
        OR v2_voice.callback_physical_park_wire_clock(raw_time) IS NULL
        OR v2_voice.callback_physical_park_wire_clock(observed_time) IS NULL
        OR observed_time<greatest(raw_time,p_projected) OR observed_time>=p_capture_until THEN RETURN; END IF;
    encoded := json_build_object('anchorDigest',encode(p_anchor,'hex'),'switchCore',p_core,'kind',p_kind,
        'terminal',json_build_object('leg',p_leg,'sequence',seq,'rawAt',v2_voice.callback_physical_park_wire_clock(raw_time)),
        'observedAt',v2_voice.callback_physical_park_wire_clock(observed_time));
    IF sha256(v2_voice.callback_physical_terminal_pilot_compact(encoded)) IS DISTINCT FROM slot_digest
        OR convert_to(p_slot::text,'UTF8') IS DISTINCT FROM v2_voice.callback_physical_terminal_pilot_compact(
            json_build_object('receipt',encoded,'digest',encode(slot_digest,'hex'))) THEN RETURN; END IF;
    RETURN QUERY SELECT seq,raw_time,observed_time,slot_digest;
END;
$slot$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_record_callback_physical_terminal_pair(p_leaf bytea,p_body bytea,p_digest bytea)
RETURNS TABLE(outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $report$
DECLARE
    body json;
    anchor json;
    supplied_bridge json;
    tenant uuid;
    attempt uuid;
    runtime uuid;
    capture_cutoff timestamptz;
    exact_anchor json;
    exact_anchor_digest bytea;
    pickup json;
    authority record;
    scope record;
    station record;
    recipient record;
    saved v2_voice.callback_physical_terminal_pilot_receipts%ROWTYPE;
    instant timestamptz;
    slots integer;
BEGIN
    IF SESSION_USER<>'v2_callback_physical_terminal_report_runtime_qa' OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 8192
        OR p_digest IS DISTINCT FROM sha256(p_body) THEN RETURN; END IF;
    BEGIN
        body := convert_from(p_body,'UTF8')::json;
        anchor := body->'anchor';
        supplied_bridge := anchor->'bridge';
        tenant := (supplied_bridge->>'tenant')::uuid;
        attempt := (supplied_bridge->>'attempt')::uuid;
        runtime := (supplied_bridge->>'runtime')::uuid;
        capture_cutoff := (anchor->>'captureUntil')::timestamptz;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    IF (body->>'version') IS DISTINCT FROM '6' OR body->'disputed' IS NOT NULL
        OR v2_voice.callback_physical_park_wire_clock(capture_cutoff) IS NULL THEN RETURN; END IF;
    SELECT a.* INTO authority FROM v2_voice.lock_callback_physical_terminal_pilot(p_leaf,tenant,attempt,runtime,'report') AS a;
    IF NOT FOUND OR capture_cutoff IS DISTINCT FROM authority.capture_until THEN RETURN; END IF;
    SELECT s.* INTO scope FROM v2_voice.callback_physical_terminal_pilot_scope(tenant,attempt,runtime) AS s;
    IF NOT FOUND OR capture_cutoff<=scope.original_deadline OR capture_cutoff>scope.original_deadline+interval '30 seconds'
        OR capture_cutoff>scope.pickup_projected_at+interval '1 minute'
        OR convert_to(supplied_bridge::text,'UTF8') IS DISTINCT FROM scope.native_body
        OR convert_to((anchor->'v5')::text,'UTF8') IS DISTINCT FROM scope.v5_body THEN RETURN; END IF;

    pickup := json_build_object('anchor',json_build_object(
        'tenant',tenant,'attempt',attempt,'runtime',runtime,'switchCore',scope.switch_core,'adapterBoot',scope.adapter_boot,
        'station',scope.station_leg,'recipient',scope.recipient_leg,'grantId',scope.grant_id,'nonce',scope.readiness_nonce,
        'proofDigest',encode(scope.proof_digest,'hex'),'bridgeSequence',scope.bridge_sequence,
        'commitAt',v2_voice.callback_physical_park_wire_clock(scope.bridge_commit_at)),
        'interactionId',scope.interaction_id,'revision',scope.pickup_revision,'eventId',scope.pickup_event_id,
        'projectedAt',v2_voice.callback_physical_park_wire_clock(scope.pickup_projected_at));
    exact_anchor := json_build_object('v5',anchor->'v5','bridgeGrantDigest',encode(scope.bridge_grant_digest,'hex'),
        'bridge',supplied_bridge,'pickup',pickup,'captureUntil',v2_voice.callback_physical_park_wire_clock(capture_cutoff));
    exact_anchor_digest := sha256(v2_voice.callback_physical_terminal_pilot_compact(exact_anchor));
    IF convert_to(anchor::text,'UTF8') IS DISTINCT FROM v2_voice.callback_physical_terminal_pilot_compact(exact_anchor) THEN RETURN; END IF;

    SELECT s.* INTO station FROM v2_voice.callback_physical_terminal_pilot_slot(body->'station',exact_anchor_digest,scope.switch_core,
        'station_terminal',scope.station_leg,scope.bridge_sequence,scope.pickup_projected_at,capture_cutoff) AS s;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT s.* INTO recipient FROM v2_voice.callback_physical_terminal_pilot_slot(body->'recipient',exact_anchor_digest,scope.switch_core,
        'recipient_terminal',scope.recipient_leg,scope.bridge_sequence,scope.pickup_projected_at,capture_cutoff) AS s;
    IF NOT FOUND OR station.native_sequence=recipient.native_sequence OR station.receipt_digest=recipient.receipt_digest
        OR p_body IS DISTINCT FROM v2_voice.callback_physical_terminal_pilot_compact(json_build_object(
            'version',6,'anchor',exact_anchor,'anchorDigest',encode(exact_anchor_digest,'hex'),
            'station',body->'station','recipient',body->'recipient')) THEN RETURN; END IF;

    SELECT h.* INTO saved FROM v2_voice.callback_physical_terminal_pilot_receipts AS h WHERE (h.tenant_id,h.attempt_id)=(tenant,attempt);
    IF FOUND THEN
        IF clock_timestamp()<authority.not_before OR clock_timestamp()>=authority.not_after THEN RETURN; END IF;
        IF (saved.reporter_role_oid,saved.reporter_leaf_fingerprint)<>(authority.role_oid,p_leaf) THEN RETURN; END IF;
        IF (saved.canonical_body,saved.digest)=(p_body,p_digest) THEN
            RETURN QUERY SELECT 'replayed'::text,saved.digest,saved.recorded_at;
        ELSIF scope.work_state<>'callback_completed' THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    -- Hold an authentic raw-clock contradiction for inspection. The projector
    -- independently requires both original clocks to be comparable.
    instant := clock_timestamp();
    IF scope.work_state<>'callback_active' OR scope.work_revision<>scope.pickup_revision
        OR instant<greatest(authority.not_before,station.observed_at,recipient.observed_at) OR instant>=authority.not_after THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_physical_terminal_pilot_receipts (tenant_id,attempt_id,runtime_id,bridge_grant_id,switch_core,
            station_leg,recipient_leg,station_sequence,recipient_sequence,station_raw_at,recipient_raw_at,station_observed_at,recipient_observed_at,
            bridge_sequence,bridge_commit_at,pickup_event_id,pickup_revision,capture_until,anchor_digest,station_digest,recipient_digest,
            canonical_body,digest,reporter_role_oid,reporter_leaf_fingerprint,recorded_at)
        VALUES (tenant,attempt,runtime,scope.grant_id,scope.switch_core,scope.station_leg,scope.recipient_leg,
            station.native_sequence,recipient.native_sequence,station.raw_at,recipient.raw_at,station.observed_at,recipient.observed_at,
            scope.bridge_sequence,scope.bridge_commit_at,scope.pickup_event_id,scope.pickup_revision,capture_cutoff,exact_anchor_digest,
            station.receipt_digest,recipient.receipt_digest,p_body,p_digest,authority.role_oid,p_leaf,instant);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1016'; END IF;
        INSERT INTO v2_voice.callback_physical_terminal_pilot_sequences (switch_core,native_sequence,tenant_id,attempt_id,leg)
        VALUES (scope.switch_core,station.native_sequence,tenant,attempt,scope.station_leg),
            (scope.switch_core,recipient.native_sequence,tenant,attempt,scope.recipient_leg);
        GET DIAGNOSTICS slots=ROW_COUNT;
        IF slots<>2 OR clock_timestamp()<instant OR clock_timestamp()>=authority.not_after THEN RAISE SQLSTATE 'P1016'; END IF;
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        RETURN;
    WHEN SQLSTATE 'P1016' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,p_digest,instant;
END;
$report$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_project_callback_physical_wrap_up(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_grant uuid,p_digest bytea
) RETURNS TABLE(outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $wrap$
DECLARE
    authority record;
    scope record;
    evidence v2_voice.callback_physical_terminal_pilot_receipts%ROWTYPE;
    saved v2_voice.callback_physical_terminal_pilot_wraps%ROWTYPE;
    body json;
    station record;
    recipient record;
    wrap_revision bigint;
    wrap_event uuid;
    wrap_at timestamptz;
    instant timestamptz;
BEGIN
    IF p_grant IS NULL OR octet_length(p_digest) IS DISTINCT FROM 32 THEN RETURN; END IF;
    SELECT a.* INTO authority FROM v2_voice.lock_callback_physical_terminal_pilot(p_leaf,p_tenant,p_attempt,p_runtime,'wrap') AS a;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT h.* INTO evidence FROM v2_voice.callback_physical_terminal_pilot_receipts AS h
    WHERE (h.tenant_id,h.attempt_id,h.runtime_id,h.bridge_grant_id,h.digest)=(p_tenant,p_attempt,p_runtime,p_grant,p_digest);
    IF NOT FOUND OR evidence.digest IS DISTINCT FROM sha256(evidence.canonical_body) THEN RETURN; END IF;
    SELECT s.* INTO scope FROM v2_voice.callback_physical_terminal_pilot_scope(p_tenant,p_attempt,p_runtime) AS s;
    IF NOT FOUND OR (evidence.bridge_grant_id,evidence.switch_core,evidence.station_leg,evidence.recipient_leg,
        evidence.bridge_sequence,evidence.bridge_commit_at,evidence.pickup_event_id,evidence.pickup_revision)
        IS DISTINCT FROM (scope.grant_id,scope.switch_core,scope.station_leg,scope.recipient_leg,
            scope.bridge_sequence,scope.bridge_commit_at,scope.pickup_event_id,scope.pickup_revision) THEN RETURN; END IF;
    IF (SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_sequences AS x
        WHERE (x.tenant_id,x.attempt_id,x.switch_core)=(p_tenant,p_attempt,scope.switch_core)
          AND (x.leg,x.native_sequence) IN ((scope.station_leg,evidence.station_sequence),(scope.recipient_leg,evidence.recipient_sequence)))<>2 THEN RETURN; END IF;
    BEGIN
        body := convert_from(evidence.canonical_body,'UTF8')::json;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    IF sha256(convert_to((body->'anchor')::text,'UTF8')) IS DISTINCT FROM evidence.anchor_digest THEN RETURN; END IF;
    SELECT t.* INTO station FROM v2_voice.callback_physical_terminal_pilot_slot(body->'station',evidence.anchor_digest,scope.switch_core,
        'station_terminal',scope.station_leg,scope.bridge_sequence,scope.pickup_projected_at,evidence.capture_until) AS t;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT t.* INTO recipient FROM v2_voice.callback_physical_terminal_pilot_slot(body->'recipient',evidence.anchor_digest,scope.switch_core,
        'recipient_terminal',scope.recipient_leg,scope.bridge_sequence,scope.pickup_projected_at,evidence.capture_until) AS t;
    IF NOT FOUND OR (station.native_sequence,station.raw_at,station.observed_at,station.receipt_digest,
        recipient.native_sequence,recipient.raw_at,recipient.observed_at,recipient.receipt_digest) IS DISTINCT FROM
        (evidence.station_sequence,evidence.station_raw_at,evidence.station_observed_at,evidence.station_digest,
            evidence.recipient_sequence,evidence.recipient_raw_at,evidence.recipient_observed_at,evidence.recipient_digest) THEN RETURN; END IF;

    instant := clock_timestamp();
    IF instant<greatest(authority.not_before,evidence.recorded_at) OR instant>=authority.not_after
        OR least(station.raw_at,recipient.raw_at)<scope.bridge_commit_at THEN RETURN; END IF;
    wrap_at := greatest(station.raw_at,recipient.raw_at);
    wrap_revision := scope.pickup_revision+1;
    SELECT h.* INTO saved FROM v2_voice.callback_physical_terminal_pilot_wraps AS h
    WHERE (h.tenant_id,h.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF (saved.receipt_digest,saved.interaction_id,saved.agent_id,saved.revision,saved.occurred_at)
            =(p_digest,scope.interaction_id,scope.agent_id,wrap_revision,wrap_at)
            AND ((scope.work_state='callback_wrap_up' AND scope.work_revision=wrap_revision)
                 OR (scope.work_state='callback_completed' AND scope.work_revision-1=wrap_revision))
            AND EXISTS (SELECT FROM v2_routing.outbox AS o WHERE
                (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(p_tenant,saved.event_id,scope.interaction_id,wrap_revision,'interaction.callback_wrap_up',scope.agent_id,wrap_at))
            AND clock_timestamp()>=authority.not_before AND clock_timestamp()<authority.not_after THEN
            RETURN QUERY SELECT 'replayed'::text;
        END IF;
        RETURN;
    END IF;
    IF scope.work_state<>'callback_active' OR scope.work_revision<>scope.pickup_revision
        OR EXISTS (SELECT FROM v2_routing.outbox AS o WHERE (o.tenant_id,o.interaction_id)=(p_tenant,scope.interaction_id)
            AND o.revision>scope.pickup_revision) THEN RETURN; END IF;

    -- Connected capacity remains held. The frozen joined row and station claim
    -- do not participate in the writes below.
    wrap_event := gen_random_uuid();
    BEGIN
        UPDATE v2_routing.interactions AS i SET state='callback_wrap_up',revision=wrap_revision
        WHERE (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.work_kind,i.state,i.revision)
            =(p_tenant,scope.interaction_id,scope.queue_id,scope.agent_id,'callback','callback_active',scope.pickup_revision);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1017'; END IF;
        INSERT INTO v2_routing.outbox(tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,wrap_event,scope.interaction_id,wrap_revision,'interaction.callback_wrap_up',scope.agent_id,wrap_at);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1017'; END IF;
        INSERT INTO v2_voice.callback_physical_terminal_pilot_wraps(tenant_id,attempt_id,receipt_digest,interaction_id,agent_id,
            revision,event_id,occurred_at,projected_at)
        VALUES (p_tenant,p_attempt,p_digest,scope.interaction_id,scope.agent_id,wrap_revision,wrap_event,wrap_at,instant);
        IF NOT FOUND OR clock_timestamp()<instant OR clock_timestamp()>=authority.not_after THEN RAISE SQLSTATE 'P1017'; END IF;
    EXCEPTION WHEN unique_violation OR SQLSTATE 'P1017' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text;
END;
$wrap$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
ALTER FUNCTION v2_voice.lock_callback_physical_terminal_pilot(bytea,uuid,uuid,uuid,text) OWNER TO v2_callback_physical_terminal_report_definer;
ALTER FUNCTION v2_voice.callback_physical_terminal_pilot_compact(json) OWNER TO v2_callback_physical_terminal_report_definer;
ALTER FUNCTION v2_voice.callback_physical_terminal_has_completed_history(uuid,uuid,uuid) OWNER TO v2_callback_physical_terminal_report_definer;
ALTER FUNCTION v2_voice.callback_physical_terminal_pilot_scope(uuid,uuid,uuid) OWNER TO v2_callback_physical_terminal_report_definer;
ALTER FUNCTION v2_voice.callback_physical_terminal_pilot_slot(json,bytea,uuid,text,uuid,bigint,timestamptz,timestamptz)
    OWNER TO v2_callback_physical_terminal_report_definer;
ALTER FUNCTION v2_voice.resolve_callback_physical_terminal_signer(bytea,uuid,uuid,uuid) OWNER TO v2_callback_physical_terminal_report_definer;
ALTER FUNCTION v2_voice.pilot_record_callback_physical_terminal_pair(bytea,bytea,bytea) OWNER TO v2_callback_physical_terminal_report_definer;
ALTER FUNCTION v2_voice.pilot_project_callback_physical_wrap_up(bytea,uuid,uuid,uuid,uuid,bytea) OWNER TO v2_callback_physical_terminal_wrap_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
REVOKE ALL ON FUNCTION v2_voice.lock_callback_physical_terminal_pilot(bytea,uuid,uuid,uuid,text),
    v2_voice.callback_physical_terminal_pilot_compact(json),v2_voice.callback_physical_terminal_has_completed_history(uuid,uuid,uuid),
    v2_voice.callback_physical_terminal_pilot_scope(uuid,uuid,uuid),
    v2_voice.callback_physical_terminal_pilot_slot(json,bytea,uuid,text,uuid,bigint,timestamptz,timestamptz),
    v2_voice.resolve_callback_physical_terminal_signer(bytea,uuid,uuid,uuid),v2_voice.pilot_record_callback_physical_terminal_pair(bytea,bytea,bytea),
    v2_voice.pilot_project_callback_physical_wrap_up(bytea,uuid,uuid,uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.lock_callback_physical_terminal_pilot(bytea,uuid,uuid,uuid,text),
    v2_voice.callback_physical_terminal_pilot_compact(json),v2_voice.callback_physical_terminal_has_completed_history(uuid,uuid,uuid),
    v2_voice.callback_physical_terminal_pilot_scope(uuid,uuid,uuid),
    v2_voice.callback_physical_terminal_pilot_slot(json,bytea,uuid,text,uuid,bigint,timestamptz,timestamptz)
    TO v2_callback_physical_terminal_wrap_definer;
GRANT EXECUTE ON FUNCTION v2_voice.resolve_callback_physical_terminal_signer(bytea,uuid,uuid,uuid),
    v2_voice.pilot_record_callback_physical_terminal_pair(bytea,bytea,bytea) TO v2_callback_physical_terminal_report_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_project_callback_physical_wrap_up(bytea,uuid,uuid,uuid,uuid,bytea)
    TO v2_callback_physical_terminal_wrap_runtime_qa;
