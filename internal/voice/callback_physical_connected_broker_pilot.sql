-- Install only in a disposable database after the connected lease mint pilot.
DO $roles$
BEGIN
    IF to_regrole('v2_callback_connected_broker_definer') IS NULL THEN
        CREATE ROLE v2_callback_connected_broker_definer NOLOGIN NOINHERIT;
    END IF;
    IF to_regrole('v2_callback_connected_broker_qa') IS NULL THEN
        CREATE ROLE v2_callback_connected_broker_qa LOGIN NOINHERIT;
    END IF;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_connected_broker_workers (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL UNIQUE,
    role_oid oid NOT NULL,
    leaf bytea NOT NULL CHECK (octet_length(leaf)=32),
    public_key bytea NOT NULL CHECK (octet_length(public_key)=32),
    not_after timestamptz NOT NULL CHECK (isfinite(not_after)),
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_connected_enrollments(tenant_id,attempt_id)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_connected_broker_claims (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    claimed_at timestamptz NOT NULL CHECK (isfinite(claimed_at)),
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_connected_broker_workers(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_connected_leases(tenant_id,attempt_id)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_connected_broker_confirmations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    digest bytea NOT NULL CHECK (octet_length(digest)=32),
    acknowledged_at timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_connected_broker_claims(tenant_id,attempt_id),
    CHECK (isfinite(acknowledged_at) AND isfinite(recorded_at) AND acknowledged_at<=recorded_at)
);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_connected_broker_qa,v2_callback_connected_broker_definer;
GRANT USAGE ON SCHEMA v2_identity TO v2_callback_connected_broker_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_connected_broker_definer;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_pickup_owner_current(uuid,uuid,uuid,bigint,bigint)
    TO v2_callback_connected_broker_definer;
GRANT SELECT ON v2_voice.callback_physical_connected_leases TO v2_callback_connected_broker_definer;
DROP POLICY IF EXISTS connected_broker_read ON v2_voice.callback_physical_connected_leases;
CREATE POLICY connected_broker_read ON v2_voice.callback_physical_connected_leases
    FOR SELECT TO v2_callback_connected_broker_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DO $rights$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_connected_broker_workers'::regclass,
        'v2_voice.callback_connected_broker_claims'::regclass,'v2_voice.callback_connected_broker_confirmations'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_connected_broker_qa',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_connected_broker_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS connected_broker_read ON %s',relation);
        EXECUTE format('CREATE POLICY connected_broker_read ON %s FOR SELECT TO v2_callback_connected_broker_definer USING (%s)',relation,tenant_scope);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_connected_broker ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_connected_broker BEFORE UPDATE OR DELETE OR TRUNCATE ON %s FOR EACH STATEMENT
            EXECUTE FUNCTION v2_voice.preserve_callback_physical_pickup()',relation);
        IF relation<>'v2_voice.callback_connected_broker_workers'::regclass THEN
            EXECUTE format('GRANT INSERT ON %s TO v2_callback_connected_broker_definer',relation);
            EXECUTE format('DROP POLICY IF EXISTS connected_broker_insert ON %s',relation);
            EXECUTE format('CREATE POLICY connected_broker_insert ON %s FOR INSERT TO v2_callback_connected_broker_definer WITH CHECK (%s)',relation,tenant_scope);
        END IF;
    END LOOP;
END;
$rights$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_callback_connected_broker_key(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid
) RETURNS bytea
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' AS $key$
    SELECT set_config('app.current_tenant',p_tenant::text,true);
    SELECT w.public_key FROM v2_voice.callback_connected_broker_workers AS w
    WHERE (w.tenant_id,w.attempt_id,w.runtime_id,w.request_id,w.role_oid,w.leaf)
        =(p_tenant,p_attempt,p_runtime,p_request,to_regrole(session_user)::oid,p_leaf)
      AND session_user='v2_callback_connected_broker_qa' AND clock_timestamp()<w.not_after;
$key$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_claim_callback_physical_connected(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid
) RETURNS TABLE(outcome text,core uuid,boot uuid,capability text,station uuid,recipient uuid,bridge_grant uuid,
    bridge_commit timestamptz,lease uuid,scope_digest text,setup_until timestamptz,connected_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '175ms' AS $claim$
DECLARE
    original v2_voice.callback_physical_connected_leases%ROWTYPE;
    claimed timestamptz;
BEGIN
    IF p_tenant IS NULL OR v2_voice.pilot_callback_connected_broker_key(p_leaf,p_tenant,p_attempt,p_runtime,p_request) IS NULL THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    IF v2_voice.pilot_callback_connected_broker_key(p_leaf,p_tenant,p_attempt,p_runtime,p_request) IS NULL THEN RETURN; END IF;
    SELECT l.* INTO original FROM v2_voice.callback_physical_connected_leases AS l
    WHERE (l.tenant_id,l.attempt_id,l.runtime_id)=(p_tenant,p_attempt,p_runtime);
    IF NOT FOUND THEN RETURN; END IF;
    IF EXISTS(SELECT FROM v2_voice.callback_connected_broker_claims AS c WHERE (c.tenant_id,c.attempt_id)=(p_tenant,p_attempt)) THEN
        RETURN QUERY SELECT 'replayed'::text,NULL::uuid,NULL::uuid,NULL::text,NULL::uuid,NULL::uuid,NULL::uuid,
            NULL::timestamptz,NULL::uuid,NULL::text,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;
    claimed := clock_timestamp();
    IF claimed>=original.setup_until OR claimed<original.minted_at
        OR NOT v2_identity.lock_agent_session(p_tenant,original.agent_id,original.session_hash)
        OR NOT v2_voice.callback_physical_pickup_owner_current(p_tenant,p_attempt,p_runtime,original.browser_epoch,original.browser_revision)
        OR clock_timestamp()>=original.setup_until THEN RETURN; END IF;
    INSERT INTO v2_voice.callback_connected_broker_claims (tenant_id,attempt_id,claimed_at)
    VALUES (p_tenant,p_attempt,claimed) ON CONFLICT DO NOTHING;
    IF NOT FOUND THEN
        RETURN QUERY SELECT 'replayed'::text,NULL::uuid,NULL::uuid,NULL::text,NULL::uuid,NULL::uuid,NULL::uuid,
            NULL::timestamptz,NULL::uuid,NULL::text,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;
    RETURN QUERY SELECT 'stored'::text,original.switch_core,original.adapter_boot,encode(original.capability_digest,'hex'),
        original.station_leg,original.recipient_leg,original.physical_grant_id,original.bridge_commit_at,original.lease_id,
        encode(original.scope_digest,'hex'),original.setup_until,original.connected_until;
END;
$claim$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_confirm_callback_physical_connected(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,p_lease uuid,
    p_scope_digest bytea,p_ack timestamptz,p_digest bytea
) RETURNS TABLE(outcome text,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '175ms' AS $confirm$
DECLARE
    original v2_voice.callback_physical_connected_leases%ROWTYPE;
    previous v2_voice.callback_connected_broker_confirmations%ROWTYPE;
    claimed timestamptz;
    recorded timestamptz;
BEGIN
    IF p_tenant IS NULL OR p_ack IS NULL OR NOT isfinite(p_ack) OR p_digest IS NULL OR octet_length(p_digest)<>32
        OR v2_voice.pilot_callback_connected_broker_key(p_leaf,p_tenant,p_attempt,p_runtime,p_request) IS NULL THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    IF v2_voice.pilot_callback_connected_broker_key(p_leaf,p_tenant,p_attempt,p_runtime,p_request) IS NULL THEN RETURN; END IF;
    SELECT l.* INTO original FROM v2_voice.callback_physical_connected_leases AS l
    WHERE (l.tenant_id,l.attempt_id,l.runtime_id,l.lease_id,l.scope_digest)=(p_tenant,p_attempt,p_runtime,p_lease,p_scope_digest);
    IF NOT FOUND THEN RETURN; END IF;
    SELECT c.claimed_at INTO claimed FROM v2_voice.callback_connected_broker_claims AS c WHERE (c.tenant_id,c.attempt_id)=(p_tenant,p_attempt);
    IF NOT FOUND THEN RETURN; END IF;
    SELECT c.* INTO previous FROM v2_voice.callback_connected_broker_confirmations AS c WHERE (c.tenant_id,c.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF (previous.acknowledged_at,previous.digest)=(p_ack,p_digest) THEN
            RETURN QUERY SELECT 'replayed'::text,previous.recorded_at;
        END IF;
        RETURN;
    END IF;
    recorded := clock_timestamp();
    IF p_ack<claimed OR p_ack>recorded OR recorded>=original.setup_until
        OR NOT v2_identity.lock_agent_session(p_tenant,original.agent_id,original.session_hash)
        OR NOT v2_voice.callback_physical_pickup_owner_current(p_tenant,p_attempt,p_runtime,original.browser_epoch,original.browser_revision)
        OR clock_timestamp()>=original.setup_until THEN RETURN; END IF;
    INSERT INTO v2_voice.callback_connected_broker_confirmations (tenant_id,attempt_id,digest,acknowledged_at,recorded_at)
    VALUES (p_tenant,p_attempt,p_digest,p_ack,recorded) ON CONFLICT DO NOTHING;
    IF FOUND THEN RETURN QUERY SELECT 'stored'::text,recorded; END IF;
END;
$confirm$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_connected_broker_definer;
ALTER FUNCTION v2_voice.pilot_callback_connected_broker_key(bytea,uuid,uuid,uuid,uuid) OWNER TO v2_callback_connected_broker_definer;
ALTER FUNCTION v2_voice.pilot_claim_callback_physical_connected(bytea,uuid,uuid,uuid,uuid) OWNER TO v2_callback_connected_broker_definer;
ALTER FUNCTION v2_voice.pilot_confirm_callback_physical_connected(bytea,uuid,uuid,uuid,uuid,uuid,bytea,timestamptz,bytea)
    OWNER TO v2_callback_connected_broker_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_connected_broker_definer;
REVOKE ALL ON FUNCTION v2_voice.pilot_callback_connected_broker_key(bytea,uuid,uuid,uuid,uuid),
    v2_voice.pilot_claim_callback_physical_connected(bytea,uuid,uuid,uuid,uuid),
    v2_voice.pilot_confirm_callback_physical_connected(bytea,uuid,uuid,uuid,uuid,uuid,bytea,timestamptz,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_callback_connected_broker_key(bytea,uuid,uuid,uuid,uuid),
    v2_voice.pilot_claim_callback_physical_connected(bytea,uuid,uuid,uuid,uuid),
    v2_voice.pilot_confirm_callback_physical_connected(bytea,uuid,uuid,uuid,uuid,uuid,bytea,timestamptz,bytea)
    TO v2_callback_connected_broker_qa;

GRANT SELECT ON v2_voice.callback_physical_connected_leases TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,attempt_id,acknowledged_at,recorded_at)
    ON v2_voice.callback_connected_broker_confirmations TO v2_callback_browser_link_definer;
DROP POLICY IF EXISTS connected_media_read ON v2_voice.callback_physical_connected_leases;
CREATE POLICY connected_media_read ON v2_voice.callback_physical_connected_leases
    FOR SELECT TO v2_callback_browser_link_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS connected_media_read ON v2_voice.callback_connected_broker_confirmations;
CREATE POLICY connected_media_read ON v2_voice.callback_connected_broker_confirmations
    FOR SELECT TO v2_callback_browser_link_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE OR REPLACE FUNCTION v2_voice.pilot_read_callback_physical_connected(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid,p_revision bigint,
    p_adapter_grant uuid,p_adapter_boot uuid,p_epoch bigint,p_adapter_lease bytea
) RETURNS TABLE(lease_id uuid,connected_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '175ms' AS $connected$
BEGIN
    IF session_user<>'v2_callback_browser_link_runtime' OR p_tenant IS NULL OR p_leaf IS NULL OR octet_length(p_leaf)<>32
        OR p_adapter_lease IS NULL OR octet_length(p_adapter_lease)<>32 THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_confirmations AS proof
        WHERE (proof.tenant_id,proof.attempt_id)=(p_tenant,p_attempt)) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    RETURN QUERY
    SELECT m.lease_id,m.connected_until
    FROM v2_voice.callback_physical_connected_leases AS m
    JOIN v2_voice.callback_connected_broker_confirmations AS proof USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_station_links AS l USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_intents AS intent USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_intents AS service USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_link_epochs AS epoch ON (epoch.tenant_id,epoch.epoch)=(l.tenant_id,l.bound_epoch)
    JOIN v2_voice.callback_station_runtimes AS native ON (native.tenant_id,native.runtime_id)=(m.tenant_id,m.runtime_id)
    JOIN v2_voice.observations AS observation ON (observation.tenant_id,observation.id)=(m.tenant_id,m.observation_id)
    JOIN v2_voice.bindings AS b ON (b.tenant_id,b.generation,b.queue_id)=(r.tenant_id,r.binding,r.queue_id)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id,m.pickup_revision)
    JOIN v2_routing.queue_members AS member ON (member.tenant_id,member.queue_id,member.agent_id)=(r.tenant_id,r.queue_id,r.agent_id)
    JOIN v2_routing.agent_state AS agent ON (agent.tenant_id,agent.agent_id)=(r.tenant_id,r.agent_id)
    WHERE (m.tenant_id,m.attempt_id,m.runtime_id,m.browser_request_id,m.browser_revision,m.adapter_grant_id,m.adapter_boot,
            m.browser_epoch,m.adapter_leaf,m.adapter_lease_digest)
        =(p_tenant,p_attempt,p_runtime,p_request,p_revision,p_adapter_grant,p_adapter_boot,p_epoch,p_leaf,sha256(p_adapter_lease))
      AND (l.runtime_id,l.browser_request_id,l.browser_revision,l.adapter_grant_id,l.adapter_boot,l.bound_epoch,l.leaf_fingerprint,
            l.lease_digest,l.offer_digest,l.answer_digest,l.ready_until)
        =(m.runtime_id,m.browser_request_id,m.browser_revision,m.adapter_grant_id,m.adapter_boot,m.browser_epoch,m.adapter_leaf,
            m.adapter_lease_digest,m.offer_digest,m.answer_digest,m.setup_until)
      AND (intent.request_id,intent.revision,intent.offer_digest,intent.session_hash,intent.agent_id)
        =(m.browser_request_id,m.browser_revision,m.offer_digest,m.session_hash,m.agent_id)
      AND (intent.binding,intent.queue_id,intent.interaction_id,intent.deadline)=(r.binding,r.queue_id,r.interaction_id,r.deadline)
      AND (r.session_hash,r.agent_id,r.offer_revision)=(m.session_hash,m.agent_id,m.browser_revision-1) AND r.state='connected'
      AND i.state='callback_active' AND i.work_kind='callback' AND agent.available
      AND (c.runtime_id,c.switch_core,c.adapter_boot,c.observation_id,c.binding,c.queue_id,c.token_digest,c.issued_at,c.deadline)
        =(m.runtime_id,m.switch_core,m.adapter_boot,m.observation_id,r.binding,r.queue_id,m.capability_digest,service.claimed_at,r.deadline)
      AND (native.switch_core,native.adapter_boot,native.observation_id,native.binding,native.queue_id)
        =(m.switch_core,m.adapter_boot,m.observation_id,r.binding,r.queue_id)
      AND (observation.binding,observation.queue_id)=(r.binding,r.queue_id)
      AND c.stop_reason IS NULL AND c.settled_at IS NULL AND native.retired_at IS NULL AND native.drained_at IS NULL
      AND observation.opened_at IS NOT NULL AND observation.retired_at IS NULL
      AND service.enabled AND service.claim_mode='browser' AND service.evidence_version=2
      AND (service.runtime_id,service.token_digest)=(m.runtime_id,m.capability_digest)
      AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
      AND l.enabled AND clock_timestamp()>=greatest(l.not_before,proof.recorded_at)
      AND proof.acknowledged_at>=m.minted_at AND proof.recorded_at<m.setup_until
      AND clock_timestamp()<least(l.not_after,r.deadline,m.connected_until)
      AND v2_voice.callback_browser_link_physical_hold(p_tenant,p_attempt,p_runtime,m.switch_core,m.adapter_boot,r.deadline)
      AND v2_identity.lock_agent_session(p_tenant,m.agent_id,m.session_hash)
    FOR SHARE OF l,b,native,observation;
END;
$connected$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.pilot_read_callback_physical_connected(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,bytea)
    OWNER TO v2_callback_browser_link_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_browser_link_definer;
REVOKE ALL ON FUNCTION v2_voice.pilot_read_callback_physical_connected(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,bytea)
    FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_read_callback_physical_connected(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,bytea)
    TO v2_callback_browser_link_runtime;
