-- Add the missing base callback relations used by ordinary default-off routing.
-- The release runner owns the transaction, target checks, lock limits and replay marker.
DO $callback_base_preflight$
BEGIN
    IF current_user <> 'v2_schema_owner' THEN
        RAISE EXCEPTION 'base callback compatibility requires the V2 schema owner';
    END IF;

    IF EXISTS (
        SELECT FROM pg_catalog.pg_attribute
        WHERE attnum>0 AND NOT attisdropped AND (
            (attrelid='v2_voice.bindings'::regclass AND attname IN ('local_callback_offers','local_callback_reservations'))
            OR (attrelid='v2_voice.callback_requests'::regclass AND attname='inbound_ended_at')
        )
    ) OR EXISTS (
        SELECT FROM pg_catalog.pg_policy
        WHERE polrelid='v2_identity.users'::regclass AND polname='users_agent_session_owner'
    ) OR pg_catalog.to_regprocedure('v2_identity.lock_agent_session(uuid,uuid,bytea)') IS NOT NULL
       OR pg_catalog.to_regprocedure('v2_voice.guard_callback_reservation_delivery()') IS NOT NULL
       OR pg_catalog.to_regprocedure('v2_voice.preserve_callback_station_runtime()') IS NOT NULL
       OR pg_catalog.to_regprocedure('v2_voice.guard_unsettled_callback_capacity()') IS NOT NULL
       OR pg_catalog.to_regprocedure('v2_voice.preserve_callback_station_stop()') IS NOT NULL
       OR pg_catalog.to_regclass('v2_voice.callback_reservations') IS NOT NULL
       OR pg_catalog.to_regclass('v2_voice.callback_station_runtimes') IS NOT NULL
       OR pg_catalog.to_regclass('v2_voice.callback_station_claims') IS NOT NULL THEN
        RAISE EXCEPTION 'base callback compatibility requires the original pre-migration schema';
    END IF;
END;
$callback_base_preflight$;

ALTER TABLE v2_voice.bindings ADD COLUMN local_callback_offers boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.bindings ADD COLUMN local_callback_reservations boolean NOT NULL DEFAULT false
    CONSTRAINT local_callback_reservations_require_offers CHECK (NOT local_callback_reservations OR local_callback_offers);

ALTER TABLE v2_voice.callback_requests ADD COLUMN inbound_ended_at timestamptz
    CONSTRAINT callback_inbound_terminal_time CHECK (inbound_ended_at>=confirmed_at);
GRANT UPDATE (inbound_ended_at) ON v2_voice.callback_requests TO v2_routing;

CREATE POLICY users_agent_session_owner ON v2_identity.users FOR SELECT TO v2_schema_owner
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

CREATE FUNCTION v2_identity.lock_agent_session(wanted_tenant uuid, wanted_agent uuid, fingerprint bytea)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog SET lock_timeout TO '250ms' AS $$
BEGIN
    IF wanted_tenant IS NULL OR wanted_agent IS NULL
       OR wanted_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant', true), '')::uuid
       OR octet_length(fingerprint) IS DISTINCT FROM 32 OR fingerprint=decode(repeat('00', 32), 'hex') THEN
        RETURN false;
    END IF;

    -- Logout deletes this row. Hold the lock until the routing decision commits.
    PERFORM FROM v2_identity.sessions AS s
        WHERE s.tenant_id=wanted_tenant AND s.user_id=wanted_agent AND s.token_hash=fingerprint
        FOR KEY SHARE OF s;
    IF NOT FOUND THEN
        RETURN false;
    END IF;

    RETURN EXISTS (
        SELECT FROM v2_identity.sessions AS s
        JOIN v2_identity.users AS u ON u.tenant_id=s.tenant_id AND u.id=s.user_id
        JOIN v2_identity.tenants AS t ON t.id=s.tenant_id
        WHERE s.tenant_id=wanted_tenant AND s.user_id=wanted_agent AND s.token_hash=fingerprint
          AND s.expires_at>clock_timestamp() AND t.active AND u.active AND u.role='agent'
    );
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_routing;

CREATE TABLE v2_voice.callback_reservations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL DEFAULT gen_random_uuid(),
    interaction_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    offer_revision bigint NOT NULL CHECK (offer_revision>0),
    request_id uuid NOT NULL,
    session_hash bytea NOT NULL CHECK (octet_length(session_hash)=32),
    deadline timestamptz NOT NULL,
    state text NOT NULL DEFAULT 'reserved',
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,interaction_id,offer_revision),
    UNIQUE (tenant_id,agent_id,request_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_voice.callback_requests(tenant_id,callback_task),
    FOREIGN KEY (tenant_id,binding,queue_id) REFERENCES v2_voice.bindings(tenant_id,generation,queue_id),
    FOREIGN KEY (tenant_id,agent_id) REFERENCES v2_identity.users(tenant_id,id)
);
ALTER TABLE v2_voice.callback_reservations ADD CONSTRAINT callback_reservations_state_check
    CHECK (state IN ('reserved','cancelled','expired','withdrawn','connected','completed'));
CREATE UNIQUE INDEX one_live_callback_reservation ON v2_voice.callback_reservations (tenant_id,interaction_id)
    WHERE state IN ('reserved','connected');
CREATE INDEX active_callback_reservation_agent ON v2_voice.callback_reservations (tenant_id,agent_id)
    WHERE state='reserved';
ALTER TABLE v2_voice.callback_reservations ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_reservations FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_scope ON v2_voice.callback_reservations TO v2_routing
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_voice.callback_reservations FROM PUBLIC;
GRANT SELECT,INSERT ON v2_voice.callback_reservations TO v2_routing;
GRANT UPDATE (state) ON v2_voice.callback_reservations TO v2_routing;

CREATE FUNCTION v2_voice.guard_callback_reservation_delivery()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF current_user='v2_routing' AND (NEW.state IN ('connected','completed') OR
       (TG_OP='UPDATE' AND OLD.state IN ('connected','completed'))) THEN
        RAISE EXCEPTION 'callback delivery reservation requires fixture authority' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.guard_callback_reservation_delivery() FROM PUBLIC;
CREATE TRIGGER guard_callback_reservation_delivery BEFORE INSERT OR UPDATE ON v2_voice.callback_reservations
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_callback_reservation_delivery();

-- The disposable station qualification supplies this authority out of band.
-- The tenant runtime has no permission to create, read, or drain a runtime.
CREATE TABLE v2_voice.callback_station_runtimes (
    tenant_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    switch_core uuid NOT NULL,
    observation_id uuid NOT NULL,
    opened_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    retired_at timestamptz,
    drained_at timestamptz,
    PRIMARY KEY (tenant_id,runtime_id),
    UNIQUE (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id),
    FOREIGN KEY (tenant_id,binding,queue_id) REFERENCES v2_voice.bindings(tenant_id,generation,queue_id),
    -- The claim verifies the active observation. Keep its identity here after
    -- the ordinary observer's shorter retention period ends.
    CHECK (retired_at>=opened_at),
    CHECK (drained_at IS NULL OR (retired_at IS NOT NULL AND drained_at>=retired_at))
);
CREATE UNIQUE INDEX one_open_callback_station_runtime ON v2_voice.callback_station_runtimes (tenant_id,binding)
    WHERE retired_at IS NULL AND drained_at IS NULL;
CREATE INDEX callback_station_runtimes_binding ON v2_voice.callback_station_runtimes (tenant_id,binding);
ALTER TABLE v2_voice.callback_station_runtimes ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_station_runtimes FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_station_runtimes FROM PUBLIC, v2_routing;

CREATE FUNCTION v2_voice.preserve_callback_station_runtime()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text,963634));
        -- Count retired generations as well. Preserve the existing generations
        -- and reject provisioning before the claim limit can be exceeded.
        IF EXISTS (SELECT FROM v2_voice.callback_station_runtimes r
            WHERE r.tenant_id=NEW.tenant_id AND r.binding=NEW.binding LIMIT 1 OFFSET 7) THEN
            RAISE EXCEPTION 'callback station runtime generation limit reached' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'callback station runtime is retained' USING ERRCODE='23514';
    END IF;
    IF (NEW.tenant_id,NEW.runtime_id,NEW.binding,NEW.queue_id,NEW.adapter_boot,NEW.switch_core,NEW.observation_id,NEW.opened_at)
       IS DISTINCT FROM (OLD.tenant_id,OLD.runtime_id,OLD.binding,OLD.queue_id,OLD.adapter_boot,OLD.switch_core,OLD.observation_id,OLD.opened_at)
       OR (OLD.retired_at IS NOT NULL AND NEW.retired_at IS DISTINCT FROM OLD.retired_at)
       OR (OLD.drained_at IS NOT NULL AND NEW.drained_at IS DISTINCT FROM OLD.drained_at) THEN
        RAISE EXCEPTION 'callback station runtime identity and terminal evidence are immutable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_station_runtime() FROM PUBLIC;
CREATE TRIGGER preserve_station_runtime BEFORE INSERT OR UPDATE OR DELETE ON v2_voice.callback_station_runtimes
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_station_runtime();

CREATE UNIQUE INDEX callback_reservation_station_scope
    ON v2_voice.callback_reservations (tenant_id,attempt_id,binding,queue_id,deadline);
CREATE TABLE v2_voice.callback_station_claims (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    switch_core uuid NOT NULL,
    observation_id uuid NOT NULL,
    token_digest bytea NOT NULL CHECK (octet_length(token_digest)=32 AND token_digest<>decode(repeat('00',32),'hex')),
    deadline timestamptz NOT NULL,
    issued_at timestamptz NOT NULL,
    stop_reason text CHECK (stop_reason IN ('expired','withdrawn','session-ended','cancelled')),
    settled_at timestamptz,
    settlement_kind text CHECK (settlement_kind IN ('station-terminal','runtime-drained')),
    station_leg uuid,
    evidence_at timestamptz,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,token_digest),
    FOREIGN KEY (tenant_id,attempt_id,binding,queue_id,deadline)
        REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id,binding,queue_id,deadline),
    FOREIGN KEY (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
        REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id),
    CHECK (issued_at<deadline),
    CHECK ((settled_at IS NULL)=(settlement_kind IS NULL) AND (settled_at IS NULL)=(evidence_at IS NULL)),
    CHECK ((coalesce(settlement_kind,'')='station-terminal')=(station_leg IS NOT NULL)),
    CHECK (evidence_at>=issued_at AND settled_at>=evidence_at)
);
CREATE UNIQUE INDEX one_callback_station_terminal_leg ON v2_voice.callback_station_claims (tenant_id,switch_core,station_leg)
    WHERE station_leg IS NOT NULL;
ALTER TABLE v2_voice.callback_station_claims ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_station_claims FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_scope ON v2_voice.callback_station_claims TO v2_routing
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_voice.callback_station_claims FROM PUBLIC, v2_routing;
GRANT SELECT (tenant_id,attempt_id,settled_at,stop_reason), UPDATE (stop_reason)
    ON v2_voice.callback_station_claims TO v2_routing;

CREATE FUNCTION v2_voice.guard_unsettled_callback_capacity()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $capacity$
BEGIN
    IF current_user='v2_routing' AND OLD.state='reserved' AND NEW.state<>OLD.state AND EXISTS (
        SELECT FROM v2_voice.callback_station_claims c
        WHERE c.tenant_id=OLD.tenant_id AND c.attempt_id=OLD.attempt_id AND c.settled_at IS NULL
    ) THEN
        RAISE EXCEPTION 'unsettled callback station retains reservation' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$capacity$;
REVOKE ALL ON FUNCTION v2_voice.guard_unsettled_callback_capacity() FROM PUBLIC;
CREATE TRIGGER guard_unsettled_callback_reservation BEFORE UPDATE ON v2_voice.callback_reservations
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_unsettled_callback_capacity();

CREATE FUNCTION v2_voice.preserve_callback_station_stop()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF OLD.stop_reason IS NOT NULL AND NEW.stop_reason IS DISTINCT FROM OLD.stop_reason THEN
        RAISE EXCEPTION 'callback station stop reason is immutable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_station_stop() FROM PUBLIC;
CREATE TRIGGER preserve_station_stop BEFORE UPDATE OF stop_reason ON v2_voice.callback_station_claims
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_station_stop();
