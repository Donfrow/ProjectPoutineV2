-- Disposable-only enrollment and transactional mint for the original physical media peer.
SET LOCAL lock_timeout TO '2s';

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_connected_enrollments (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    connected_limit timestamptz NOT NULL CHECK (isfinite(connected_limit)),
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id)
        REFERENCES v2_voice.callback_physical_bridge_grant_preparations(tenant_id,attempt_id)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_connected_leases (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    lease_id uuid NOT NULL UNIQUE,
    scope_digest bytea NOT NULL CHECK (octet_length(scope_digest)=32),
    agent_id uuid NOT NULL,
    session_hash bytea NOT NULL CHECK (octet_length(session_hash)=32),
    browser_request_id uuid NOT NULL,
    browser_revision bigint NOT NULL CHECK (browser_revision>0),
    browser_epoch bigint NOT NULL CHECK (browser_epoch>0),
    offer_digest bytea NOT NULL CHECK (octet_length(offer_digest)=32),
    answer_digest bytea NOT NULL CHECK (octet_length(answer_digest)=32),
    adapter_grant_id uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    adapter_leaf bytea NOT NULL CHECK (octet_length(adapter_leaf)=32),
    adapter_lease_digest bytea NOT NULL CHECK (octet_length(adapter_lease_digest)=32),
    runtime_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    observation_id uuid NOT NULL,
    capability_digest bytea NOT NULL CHECK (octet_length(capability_digest)=32),
    physical_grant_id uuid NOT NULL REFERENCES v2_voice.callback_physical_bridge_grants(grant_id),
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    pickup_event_id uuid NOT NULL,
    pickup_revision bigint NOT NULL CHECK (pickup_revision>0),
    bridge_sequence bigint NOT NULL CHECK (bridge_sequence>0),
    bridge_commit_at timestamptz NOT NULL,
    minted_at timestamptz NOT NULL,
    setup_until timestamptz NOT NULL,
    connected_until timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_pickups(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_connected_enrollments(tenant_id,attempt_id),
    CHECK (station_leg<>recipient_leg AND pickup_revision-1=browser_revision),
    CHECK (isfinite(bridge_commit_at) AND isfinite(minted_at) AND isfinite(setup_until) AND isfinite(connected_until)
        AND bridge_commit_at<=minted_at AND minted_at<setup_until AND setup_until<connected_until)
);

ALTER TABLE v2_voice.callback_physical_connected_enrollments OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_physical_connected_leases OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_physical_connected_enrollments ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_physical_connected_leases ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_physical_connected_enrollments FORCE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_physical_connected_leases FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_physical_connected_enrollments,v2_voice.callback_physical_connected_leases
    FROM PUBLIC,v2_routing,v2_callback_pickup_physical_runtime_qa;
GRANT SELECT ON v2_voice.callback_physical_connected_enrollments TO v2_callback_physical_pickup_definer;
GRANT INSERT ON v2_voice.callback_physical_connected_leases TO v2_callback_physical_pickup_definer;
DROP POLICY IF EXISTS physical_connected_enrollment_read ON v2_voice.callback_physical_connected_enrollments;
CREATE POLICY physical_connected_enrollment_read ON v2_voice.callback_physical_connected_enrollments
    FOR SELECT TO v2_callback_physical_pickup_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS physical_connected_lease_insert ON v2_voice.callback_physical_connected_leases;
CREATE POLICY physical_connected_lease_insert ON v2_voice.callback_physical_connected_leases
    FOR INSERT TO v2_callback_physical_pickup_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

DROP TRIGGER IF EXISTS preserve_physical_connected_enrollment ON v2_voice.callback_physical_connected_enrollments;
CREATE TRIGGER preserve_physical_connected_enrollment BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_physical_connected_enrollments FOR EACH STATEMENT
    EXECUTE FUNCTION v2_voice.preserve_callback_physical_pickup();
DROP TRIGGER IF EXISTS preserve_physical_connected_lease ON v2_voice.callback_physical_connected_leases;
CREATE TRIGGER preserve_physical_connected_lease BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_physical_connected_leases FOR EACH STATEMENT
    EXECUTE FUNCTION v2_voice.preserve_callback_physical_pickup();

GRANT SELECT (agent_id,session_hash,deadline) ON v2_voice.callback_reservations TO v2_callback_physical_pickup_definer;
GRANT SELECT (observation_id,adapter_boot,switch_core,token_digest) ON v2_voice.callback_station_claims TO v2_callback_physical_pickup_definer;
GRANT SELECT (adapter_grant_id,adapter_boot,leaf_fingerprint,browser_request_id,offer_digest,answer_digest,lease_digest)
    ON v2_voice.callback_browser_station_links TO v2_callback_physical_pickup_definer;
GRANT USAGE ON SCHEMA v2_identity TO v2_callback_physical_pickup_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_physical_pickup_definer;

CREATE OR REPLACE FUNCTION v2_voice.mint_callback_physical_connected_lease() RETURNS trigger
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $mint$
DECLARE
    enrollment_limit timestamptz;
    owner record;
    mint_time timestamptz;
    lease uuid;
    scope_digest bytea;
BEGIN
    SELECT e.connected_limit INTO enrollment_limit FROM v2_voice.callback_physical_connected_enrollments AS e
    WHERE (e.tenant_id,e.attempt_id)=(NEW.tenant_id,NEW.attempt_id) AND e.enabled;
    IF NOT FOUND THEN RETURN NEW; END IF;

    SELECT r.agent_id,r.session_hash,l.browser_request_id,l.browser_revision,l.bound_epoch,l.offer_digest,l.answer_digest,
        l.adapter_grant_id,l.adapter_boot,l.leaf_fingerprint,l.lease_digest,c.runtime_id,c.switch_core,c.observation_id,
        c.token_digest,g.station_leg,g.recipient_leg,l.ready_until,least(enrollment_limit,r.deadline,g.original_deadline,l.not_after) AS hard_limit
    INTO owner
    FROM v2_voice.callback_physical_bridge_grants AS g
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_station_links AS l USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_link_epochs AS epoch ON (epoch.tenant_id,epoch.epoch)=(l.tenant_id,l.bound_epoch)
    WHERE (g.tenant_id,g.attempt_id,g.grant_id)=(NEW.tenant_id,NEW.attempt_id,NEW.grant_id)
      AND (r.interaction_id,r.offer_revision,r.deadline)=(NEW.interaction_id,NEW.revision-2,g.original_deadline)
      AND r.state='connected' AND c.settled_at IS NULL AND c.stop_reason IS NULL AND l.enabled
      AND (c.runtime_id,c.switch_core,c.adapter_boot,c.deadline)=(g.runtime_id,g.switch_core,g.adapter_boot,g.original_deadline)
      AND (l.runtime_id,l.adapter_boot,l.browser_revision)=(c.runtime_id,c.adapter_boot,NEW.revision-1)
      AND l.ready_until IS NOT NULL AND l.browser_request_id IS NOT NULL
      AND l.offer_digest IS NOT NULL AND l.answer_digest IS NOT NULL AND l.lease_digest IS NOT NULL
      AND v2_identity.lock_agent_session(NEW.tenant_id,r.agent_id,r.session_hash);
    IF NOT FOUND THEN RETURN NEW; END IF;
    mint_time := clock_timestamp();
    IF mint_time>=owner.ready_until OR owner.ready_until>=owner.hard_limit THEN RETURN NEW; END IF;
    lease := gen_random_uuid();
    scope_digest := sha256(convert_to(jsonb_build_array('callback-connected-lease-v1',NEW.tenant_id,NEW.attempt_id,lease,
        owner.agent_id,encode(owner.session_hash,'hex'),owner.browser_request_id,owner.browser_revision,owner.bound_epoch,
        encode(owner.offer_digest,'hex'),encode(owner.answer_digest,'hex'),owner.adapter_grant_id,owner.adapter_boot,
        encode(owner.leaf_fingerprint,'hex'),encode(owner.lease_digest,'hex'),owner.runtime_id,owner.switch_core,
        owner.observation_id,encode(owner.token_digest,'hex'),NEW.grant_id,owner.station_leg,owner.recipient_leg,NEW.event_id,
        NEW.revision,NEW.bridge_sequence,
        (extract(epoch FROM NEW.commit_at)*1000000)::bigint,(extract(epoch FROM mint_time)*1000000)::bigint,
        (extract(epoch FROM owner.ready_until)*1000000)::bigint,(extract(epoch FROM owner.hard_limit)*1000000)::bigint)::text,'UTF8'));

    INSERT INTO v2_voice.callback_physical_connected_leases (tenant_id,attempt_id,lease_id,scope_digest,agent_id,session_hash,
        browser_request_id,browser_revision,browser_epoch,offer_digest,answer_digest,adapter_grant_id,adapter_boot,
        adapter_leaf,adapter_lease_digest,runtime_id,switch_core,observation_id,capability_digest,physical_grant_id,station_leg,recipient_leg,
        pickup_event_id,pickup_revision,bridge_sequence,bridge_commit_at,minted_at,setup_until,connected_until)
    VALUES (NEW.tenant_id,NEW.attempt_id,lease,scope_digest,owner.agent_id,owner.session_hash,owner.browser_request_id,
        owner.browser_revision,owner.bound_epoch,owner.offer_digest,owner.answer_digest,owner.adapter_grant_id,owner.adapter_boot,
        owner.leaf_fingerprint,owner.lease_digest,owner.runtime_id,owner.switch_core,owner.observation_id,owner.token_digest,NEW.grant_id,
        owner.station_leg,owner.recipient_leg,NEW.event_id,NEW.revision,NEW.bridge_sequence,NEW.commit_at,mint_time,
        owner.ready_until,owner.hard_limit);
    RETURN NEW;
END;
$mint$;
REVOKE ALL ON FUNCTION v2_voice.mint_callback_physical_connected_lease() FROM PUBLIC;
DROP TRIGGER IF EXISTS mint_physical_connected_lease ON v2_voice.callback_physical_pickups;
CREATE TRIGGER mint_physical_connected_lease AFTER INSERT ON v2_voice.callback_physical_pickups
    FOR EACH ROW EXECUTE FUNCTION v2_voice.mint_callback_physical_connected_lease();
