CREATE SCHEMA IF NOT EXISTS v2_voice AUTHORIZATION v2_schema_owner;
REVOKE ALL ON SCHEMA v2_voice FROM PUBLIC;

-- A binding generation is immutable. Only the V2 operator's scoped
-- configuration tool can disable it or create its replacement.
CREATE TABLE IF NOT EXISTS v2_voice.bindings (
    generation uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    disabled_at timestamptz,
    drained boolean NOT NULL DEFAULT false,
    UNIQUE (tenant_id, generation, queue_id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    CHECK (enabled = (disabled_at IS NULL)),
    CHECK (NOT enabled OR NOT drained)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_enabled_lab_voice_binding ON v2_voice.bindings (enabled) WHERE enabled;
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS media_enabled boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS v2_voice.observations (
    tenant_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    id uuid NOT NULL,
    opened_at timestamptz,
    retired_at timestamptz,
    PRIMARY KEY (tenant_id, binding, id),
    FOREIGN KEY (tenant_id, binding, queue_id) REFERENCES v2_voice.bindings(tenant_id, generation, queue_id),
    CHECK (opened_at IS NOT NULL OR retired_at IS NOT NULL)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_live_observation_per_binding
    ON v2_voice.observations (tenant_id, binding) WHERE retired_at IS NULL;

CREATE TABLE IF NOT EXISTS v2_voice.calls (
    tenant_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    id uuid NOT NULL UNIQUE,
    observation uuid NOT NULL,
    state text NOT NULL CHECK (state IN ('parked', 'closed')),
    deadline timestamptz,
    switched_end_at timestamptz,
    switched_end_reason text CHECK (switched_end_reason IN ('caller_hangup', 'switch_timeout', 'unknown_hangup')),
    closed_at timestamptz,
    outcome text CHECK (outcome IN ('caller_hangup', 'switch_timeout', 'unknown_hangup', 'interrupted')),
    interaction_id uuid,
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, binding, queue_id) REFERENCES v2_voice.bindings(tenant_id, generation, queue_id),
    FOREIGN KEY (tenant_id, binding, observation) REFERENCES v2_voice.observations(tenant_id, binding, id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id),
    CHECK ((state = 'closed') = (closed_at IS NOT NULL)),
    CHECK ((state = 'closed') = (outcome IS NOT NULL)),
    CHECK ((switched_end_at IS NULL) = (switched_end_reason IS NULL)),
    CHECK (state <> 'parked' OR deadline IS NOT NULL)
);
ALTER TABLE v2_voice.calls ADD COLUMN IF NOT EXISTS core_uuid uuid;
ALTER TABLE v2_voice.calls ADD COLUMN IF NOT EXISTS caller_leg uuid;
ALTER TABLE v2_voice.calls ADD COLUMN IF NOT EXISTS media_deadline timestamptz;
ALTER TABLE v2_voice.calls DROP CONSTRAINT IF EXISTS calls_state_check;
ALTER TABLE v2_voice.calls ADD CONSTRAINT calls_state_check
    CHECK (state IN ('parked', 'bridged', 'closed') AND (state <> 'bridged' OR media_deadline IS NOT NULL));
ALTER TABLE v2_voice.calls DROP CONSTRAINT IF EXISTS calls_outcome_check;
ALTER TABLE v2_voice.calls ADD CONSTRAINT calls_outcome_check
    CHECK (outcome IN ('caller_hangup', 'switch_timeout', 'unknown_hangup', 'interrupted', 'connection_failed'));
CREATE INDEX IF NOT EXISTS live_calls ON v2_voice.calls (tenant_id, binding, deadline)
    WHERE state = 'parked';
CREATE INDEX IF NOT EXISTS live_media_calls ON v2_voice.calls (tenant_id, binding, media_deadline)
    WHERE state = 'bridged';
CREATE INDEX IF NOT EXISTS closed_calls ON v2_voice.calls (tenant_id, binding, closed_at)
    WHERE state = 'closed';

CREATE TABLE IF NOT EXISTS v2_voice.receipts (
    tenant_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    event_id text NOT NULL CHECK (event_id COLLATE "C" ~ '^[a-f0-9]{64}$'),
    digest text NOT NULL CHECK (digest COLLATE "C" ~ '^[a-f0-9]{64}$'),
    outcome text NOT NULL CHECK (outcome IN ('accepted', 'retired', 'stale', 'disabled')),
    conflict_at timestamptz,
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, binding, event_id),
    FOREIGN KEY (tenant_id, binding, queue_id) REFERENCES v2_voice.bindings(tenant_id, generation, queue_id)
);
CREATE INDEX IF NOT EXISTS receipt_retention ON v2_voice.receipts (tenant_id, binding, received_at);

CREATE TABLE IF NOT EXISTS v2_voice.media_attempts (
    tenant_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    call_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    offered_revision bigint NOT NULL CHECK (offered_revision > 0),
    code_digest text NOT NULL CHECK (code_digest COLLATE "C" ~ '^[a-f0-9]{64}$'),
    requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    station_leg uuid,
    station_deadline timestamptz,
    dispatched_at timestamptz,
    dispatch_deadline timestamptz,
    confirmed_at timestamptz,
    finished_at timestamptz,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, call_id),
    UNIQUE (tenant_id, binding, code_digest),
    UNIQUE (tenant_id, binding, station_leg),
    FOREIGN KEY (tenant_id, call_id) REFERENCES v2_voice.calls(tenant_id, id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, binding, queue_id) REFERENCES v2_voice.bindings(tenant_id, generation, queue_id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id),
    CHECK ((station_leg IS NULL) = (station_deadline IS NULL)),
    CHECK ((dispatched_at IS NULL) = (dispatch_deadline IS NULL)),
    CHECK (dispatched_at IS NULL OR station_leg IS NOT NULL),
    CHECK (confirmed_at IS NULL OR dispatched_at IS NOT NULL)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_lab_station_attempt
    ON v2_voice.media_attempts (tenant_id, binding) WHERE finished_at IS NULL;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS end_request_id uuid;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS end_requested_at timestamptz;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS end_source_revision bigint;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS end_dispatched_at timestamptz;
ALTER TABLE v2_voice.media_attempts DROP CONSTRAINT IF EXISTS end_intent_fields;
ALTER TABLE v2_voice.media_attempts ADD CONSTRAINT end_intent_fields CHECK (
    (end_request_id IS NULL AND end_requested_at IS NULL AND end_source_revision IS NULL AND end_dispatched_at IS NULL)
    OR (end_request_id IS NOT NULL AND end_requested_at IS NOT NULL AND end_source_revision IS NOT NULL
        AND end_source_revision > 0 AND confirmed_at IS NOT NULL
        AND (end_dispatched_at IS NULL OR end_dispatched_at >= end_requested_at))
);
CREATE UNIQUE INDEX IF NOT EXISTS one_voice_end_per_request
    ON v2_voice.media_attempts (tenant_id, end_request_id) WHERE end_request_id IS NOT NULL;

DO $voice_policy$
DECLARE tab text;
BEGIN
    FOREACH tab IN ARRAY ARRAY['observations', 'calls', 'receipts', 'media_attempts'] LOOP
        EXECUTE format('ALTER TABLE v2_voice.%I ENABLE ROW LEVEL SECURITY', tab);
        EXECUTE format('ALTER TABLE v2_voice.%I FORCE ROW LEVEL SECURITY', tab);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_voice.%I', tab);
        EXECUTE format(
            'CREATE POLICY tenant_scope ON v2_voice.%I TO v2_routing
             USING (tenant_id = NULLIF(current_setting(''app.current_tenant'', true), '''')::uuid)
             WITH CHECK (tenant_id = NULLIF(current_setting(''app.current_tenant'', true), '''')::uuid)', tab);
    END LOOP;
END
$voice_policy$;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_voice FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_voice TO v2_routing;
GRANT SELECT ON v2_voice.bindings TO v2_routing;
GRANT UPDATE (drained) ON v2_voice.bindings TO v2_routing;
GRANT SELECT, INSERT, UPDATE, DELETE ON v2_voice.observations, v2_voice.calls, v2_voice.receipts TO v2_routing;
GRANT SELECT, INSERT, UPDATE ON v2_voice.media_attempts TO v2_routing;

CREATE OR REPLACE FUNCTION v2_voice.guard_enqueue() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    IF lower(left(NEW.external_id, 6) COLLATE "C") = 'voice:' AND
       (NEW.voice_deadline IS NULL OR NOT EXISTS (
        SELECT FROM v2_voice.calls AS call
        WHERE call.tenant_id = NEW.tenant_id AND call.queue_id = NEW.queue_id
          AND 'voice:' || call.id::text = NEW.external_id AND call.deadline = NEW.voice_deadline
          AND call.state = 'parked' AND call.deadline > clock_timestamp()
    )) THEN
        RAISE EXCEPTION 'The voice interaction has no eligible source call' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_voice.guard_enqueue() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.guard_enqueue() TO v2_routing;
DROP TRIGGER IF EXISTS guard_voice_enqueue ON v2_routing.interactions;
CREATE TRIGGER guard_voice_enqueue BEFORE INSERT OR UPDATE OF external_id, queue_id, voice_deadline
    ON v2_routing.interactions FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_enqueue();
