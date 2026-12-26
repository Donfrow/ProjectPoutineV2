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
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS browser_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS local_callback_offers boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS local_callback_reservations boolean NOT NULL DEFAULT false
    CONSTRAINT local_callback_reservations_require_offers CHECK (NOT local_callback_reservations OR local_callback_offers);
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS hold_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS transfer_agent_id uuid;
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS transfer_queue_id uuid;
-- WF-4, CB-1. A mixed route is dedicated to the local fixture for the
-- lifetime of the generation. The optional tenant migration can be installed
-- before or after this schema. Neither order may allow a later DID promotion.
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS local_mixed_ivr boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX IF NOT EXISTS binding_ivr_mode ON v2_voice.bindings(generation,local_mixed_ivr);
CREATE OR REPLACE FUNCTION v2_voice.guard_mixed_ivr() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
    IF (TG_OP='UPDATE' AND NEW.local_mixed_ivr <> OLD.local_mixed_ivr)
       OR (NEW.local_mixed_ivr AND ((NEW.enabled AND NOT NEW.media_enabled)
           OR NEW.local_callback_offers OR NEW.local_callback_reservations
           OR NEW.transfer_agent_id IS NOT NULL OR NEW.transfer_queue_id IS NOT NULL
           OR to_jsonb(NEW)->>'tenant_did_id' IS NOT NULL)) THEN
        RAISE EXCEPTION 'Use a fresh local mixed IVR generation with media and without DID, station or transfer grants'
            USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_voice.guard_mixed_ivr() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_mixed_ivr ON v2_voice.bindings;
CREATE TRIGGER guard_mixed_ivr BEFORE INSERT OR UPDATE ON v2_voice.bindings
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_mixed_ivr();
ALTER TABLE v2_voice.bindings DROP CONSTRAINT IF EXISTS binding_transfer_grant;
ALTER TABLE v2_voice.bindings ADD CONSTRAINT binding_transfer_grant CHECK (
    (transfer_agent_id IS NULL AND transfer_queue_id IS NULL) OR
    (transfer_agent_id IS NOT NULL AND transfer_queue_id IS NOT NULL AND transfer_queue_id<>queue_id AND media_enabled)
);
ALTER TABLE v2_voice.bindings DROP CONSTRAINT IF EXISTS browser_requires_media;
ALTER TABLE v2_voice.bindings ADD CONSTRAINT browser_requires_media CHECK (NOT browser_enabled OR media_enabled);
ALTER TABLE v2_voice.bindings DROP CONSTRAINT IF EXISTS hold_requires_media;
ALTER TABLE v2_voice.bindings ADD CONSTRAINT hold_requires_media CHECK (NOT hold_enabled OR media_enabled);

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
ALTER TABLE v2_voice.calls ADD COLUMN IF NOT EXISTS routed_queue_id uuid;
ALTER TABLE v2_voice.calls ADD COLUMN IF NOT EXISTS visit smallint NOT NULL DEFAULT 1;
ALTER TABLE v2_voice.calls DROP CONSTRAINT IF EXISTS calls_state_check;
ALTER TABLE v2_voice.calls ADD CONSTRAINT calls_state_check
    CHECK (state IN ('parked', 'bridged', 'closed') AND (state <> 'bridged' OR media_deadline IS NOT NULL));
ALTER TABLE v2_voice.calls DROP CONSTRAINT IF EXISTS calls_outcome_check;
ALTER TABLE v2_voice.calls ADD CONSTRAINT calls_outcome_check
    CHECK (outcome IN ('caller_hangup', 'switch_timeout', 'unknown_hangup', 'interrupted', 'connection_failed', 'bridge_unconfirmed'));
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
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS station_ended_at timestamptz;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS station_settle_at timestamptz;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS visit smallint NOT NULL DEFAULT 1;
ALTER TABLE v2_voice.media_attempts DROP CONSTRAINT IF EXISTS media_attempts_tenant_id_call_id_key;
CREATE UNIQUE INDEX IF NOT EXISTS one_voice_attempt_per_visit ON v2_voice.media_attempts (tenant_id,call_id,visit);
ALTER TABLE v2_voice.media_attempts DROP CONSTRAINT IF EXISTS station_terminal_fields;
ALTER TABLE v2_voice.media_attempts ADD CONSTRAINT station_terminal_fields CHECK (
    (station_ended_at IS NULL AND station_settle_at IS NULL)
    OR (station_ended_at IS NOT NULL AND station_settle_at IS NOT NULL AND station_leg IS NOT NULL)
);
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS end_request_id uuid;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS end_requested_at timestamptz;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS end_source_revision bigint;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS end_dispatched_at timestamptz;
-- BEGIN resolution survey v1
ALTER TABLE v2_voice.bindings ADD COLUMN IF NOT EXISTS survey_reviewer uuid;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS survey_consent boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS survey_version smallint CHECK (survey_version IS NULL OR (survey_version=1 AND survey_consent AND end_dispatched_at IS NOT NULL));
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS survey_result text CHECK (survey_result IS NULL OR (survey_version IS NOT NULL AND survey_result IN ('1','2','timeout','abandoned','failed')));
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS survey_finished_at timestamptz;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS survey_reviewed_by uuid;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS survey_reviewed_at timestamptz;
CREATE INDEX IF NOT EXISTS survey_pending_expiry ON v2_voice.media_attempts (tenant_id,binding,end_dispatched_at) WHERE survey_version=1 AND survey_result IS NULL;
CREATE INDEX IF NOT EXISTS survey_results_by_queue ON v2_voice.media_attempts (tenant_id,binding,survey_finished_at DESC) WHERE survey_result IS NOT NULL;
-- END resolution survey v1
ALTER TABLE v2_voice.media_attempts DROP CONSTRAINT IF EXISTS end_intent_fields;
ALTER TABLE v2_voice.media_attempts ADD CONSTRAINT end_intent_fields CHECK (
    (end_request_id IS NULL AND end_requested_at IS NULL AND end_source_revision IS NULL AND end_dispatched_at IS NULL)
    OR (end_request_id IS NOT NULL AND end_requested_at IS NOT NULL AND end_source_revision IS NOT NULL
        AND end_source_revision > 0 AND confirmed_at IS NOT NULL
        AND (end_dispatched_at IS NULL OR end_dispatched_at >= end_requested_at))
);
CREATE UNIQUE INDEX IF NOT EXISTS one_voice_end_per_request
    ON v2_voice.media_attempts (tenant_id, end_request_id) WHERE end_request_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS v2_voice.transfers (
    tenant_id uuid NOT NULL,
    call_id uuid NOT NULL,
    request_id uuid NOT NULL,
    source_id uuid NOT NULL,
    source_revision bigint NOT NULL CHECK (source_revision>0),
    agent_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    target_queue_id uuid NOT NULL,
    target_id uuid,
    requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    claimed_at timestamptz,
    dispatch_deadline timestamptz,
    finished_at timestamptz,
    PRIMARY KEY (tenant_id,call_id),
    UNIQUE (tenant_id,request_id),
    UNIQUE (tenant_id,source_id),
    FOREIGN KEY (tenant_id,call_id) REFERENCES v2_voice.calls(tenant_id,id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id,source_id) REFERENCES v2_routing.interactions(tenant_id,id),
    FOREIGN KEY (tenant_id,target_id) REFERENCES v2_routing.interactions(tenant_id,id),
    FOREIGN KEY (tenant_id,target_queue_id) REFERENCES v2_routing.queues(tenant_id,id),
    FOREIGN KEY (tenant_id,agent_id) REFERENCES v2_identity.users(tenant_id,id),
    CHECK ((claimed_at IS NULL)=(dispatch_deadline IS NULL)),
    CHECK (target_id IS NULL OR (claimed_at IS NOT NULL AND finished_at IS NOT NULL))
);

DO $voice_policy$
DECLARE tab text;
BEGIN
    FOREACH tab IN ARRAY ARRAY['observations', 'calls', 'receipts', 'media_attempts', 'transfers'] LOOP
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
GRANT SELECT, INSERT, UPDATE ON v2_voice.transfers TO v2_routing;

ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS held boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS v2_voice.hold_requests (
    tenant_id uuid NOT NULL,
    request_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision>0),
    desired boolean NOT NULL,
    requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    claimed_at timestamptz,
    claim_deadline timestamptz,
    resolution text,
    PRIMARY KEY (tenant_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.media_attempts(tenant_id,id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_routing.interactions(tenant_id,id),
    FOREIGN KEY (tenant_id,agent_id) REFERENCES v2_identity.users(tenant_id,id),
    CHECK ((claimed_at IS NULL)=(claim_deadline IS NULL))
);
ALTER TABLE v2_voice.hold_requests DROP CONSTRAINT IF EXISTS hold_requests_resolution_check;
ALTER TABLE v2_voice.hold_requests ADD CONSTRAINT hold_requests_resolution_check
    CHECK (resolution IN ('confirmed','superseded','expired'));
CREATE UNIQUE INDEX IF NOT EXISTS one_pending_hold ON v2_voice.hold_requests (tenant_id,attempt_id) WHERE resolution IS NULL;
ALTER TABLE v2_voice.hold_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.hold_requests FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_voice.hold_requests;
CREATE POLICY tenant_scope ON v2_voice.hold_requests TO v2_routing
    USING (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_voice.hold_requests FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE ON v2_voice.hold_requests TO v2_routing;

CREATE TABLE IF NOT EXISTS v2_voice.workflow_bindings (
    tenant_id uuid NOT NULL,
    binding uuid PRIMARY KEY,
    queue_id uuid NOT NULL,
    workflow_id uuid NOT NULL,
    revision bigint NOT NULL,
    digest text NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    snapshot bytea NOT NULL CHECK (octet_length(snapshot) BETWEEN 1 AND 131072),
    UNIQUE (tenant_id,binding),
    FOREIGN KEY (tenant_id,binding,queue_id) REFERENCES v2_voice.bindings(tenant_id,generation,queue_id),
    FOREIGN KEY (tenant_id,workflow_id,revision) REFERENCES v2_workflow.publications(tenant_id,workflow_id,number)
);
ALTER TABLE v2_voice.workflow_bindings ADD COLUMN IF NOT EXISTS effects_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.workflow_bindings ADD COLUMN IF NOT EXISTS voicemail_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.workflow_bindings ADD COLUMN IF NOT EXISTS callback_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.workflow_bindings ADD COLUMN IF NOT EXISTS local_mixed_ivr boolean NOT NULL DEFAULT false;
-- Fixed local fixture identity. Zone settings belong to the operator, never to workflow text.
ALTER TABLE v2_voice.workflow_bindings ADD COLUMN IF NOT EXISTS booking_business_zone text NOT NULL DEFAULT 'UTC';
ALTER TABLE v2_voice.workflow_bindings ADD COLUMN IF NOT EXISTS booking_customer_zone text;
ALTER TABLE v2_voice.workflow_bindings DROP CONSTRAINT IF EXISTS workflow_callback_binding;
ALTER TABLE v2_voice.workflow_bindings ADD CONSTRAINT workflow_callback_binding
    CHECK ((NOT callback_enabled OR effects_enabled) AND local_mixed_ivr=(callback_enabled AND voicemail_enabled));
ALTER TABLE v2_voice.workflow_bindings DROP CONSTRAINT IF EXISTS workflow_ivr_mode;
ALTER TABLE v2_voice.workflow_bindings ADD CONSTRAINT workflow_ivr_mode FOREIGN KEY(binding,local_mixed_ivr)
    REFERENCES v2_voice.bindings(generation,local_mixed_ivr);

-- Match the immutable publication byte for byte. The operator and workflow
-- validator both check *all* targets, including branches not taken at runtime.
CREATE OR REPLACE FUNCTION v2_voice.guard_mixed_publication() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE nodes jsonb;
BEGIN
    IF TG_OP='UPDATE' AND NEW IS NOT DISTINCT FROM OLD THEN RETURN NEW; END IF;
    IF TG_OP<>'INSERT' AND OLD.local_mixed_ivr AND
        (SELECT enabled OR NOT drained FROM v2_voice.bindings WHERE generation=OLD.binding FOR UPDATE) THEN
        RAISE EXCEPTION 'Drain the mixed IVR generation before removing its publication' USING ERRCODE='23514';
    END IF;
    IF TG_OP='DELETE' THEN RETURN OLD; END IF;
    IF NOT NEW.local_mixed_ivr THEN RETURN NEW; END IF;
    SELECT convert_from(r.snapshot,'UTF8')::jsonb->'nodes' INTO nodes
      FROM v2_workflow.revisions r JOIN v2_workflow.workflows w ON w.tenant_id=r.tenant_id AND w.id=r.workflow_id
      WHERE r.tenant_id=NEW.tenant_id AND r.workflow_id=NEW.workflow_id AND r.number=NEW.revision
        AND w.channel='voice' AND w.role='standard' AND w.active=r.number
        AND r.snapshot=NEW.snapshot AND r.digest=NEW.digest AND r.digest=encode(sha256(r.snapshot),'hex')
      FOR SHARE OF w;
    IF nodes IS NULL OR jsonb_typeof(nodes)<>'array' OR NOT (
        SELECT count(*) FILTER (WHERE n->>'kind'='callback')=1
            AND count(*) FILTER (WHERE n->>'kind'='voicemail')=1
            AND count(*) FILTER (WHERE n->>'kind'='enqueue')>0
            AND bool_and(n->'config' IS NOT DISTINCT FROM jsonb_build_object('queueId',NEW.queue_id))
        FROM jsonb_array_elements(nodes) n WHERE n->>'kind' IN ('callback','voicemail','enqueue')
    ) THEN
        RAISE EXCEPTION 'Pin the published mixed IVR and its single fixed queue' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_voice.guard_mixed_publication() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_mixed_publication ON v2_voice.workflow_bindings;
CREATE TRIGGER guard_mixed_publication BEFORE INSERT OR UPDATE OR DELETE ON v2_voice.workflow_bindings
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_mixed_publication();

-- The route tool inserts the generation first, and the pin in the same
-- transaction. A partial configuration must never admit a direct queue call.
CREATE OR REPLACE FUNCTION v2_voice.require_mixed_publication() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
    IF EXISTS (SELECT FROM v2_voice.bindings WHERE generation=NEW.generation AND enabled)
       AND NOT EXISTS (SELECT FROM v2_voice.workflow_bindings WHERE binding=NEW.generation AND local_mixed_ivr) THEN
        RAISE EXCEPTION 'The local mixed IVR requires a published workflow' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END $$;
REVOKE ALL ON FUNCTION v2_voice.require_mixed_publication() FROM PUBLIC;
DROP TRIGGER IF EXISTS require_mixed_publication ON v2_voice.bindings;
CREATE CONSTRAINT TRIGGER require_mixed_publication AFTER INSERT OR UPDATE OF enabled ON v2_voice.bindings
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.enabled AND NEW.local_mixed_ivr)
    EXECUTE FUNCTION v2_voice.require_mixed_publication();

CREATE TABLE IF NOT EXISTS v2_voice.workflow_runs (
    tenant_id uuid NOT NULL,
    call_id uuid NOT NULL,
    binding uuid NOT NULL,
    status text NOT NULL CHECK (status IN ('enqueued','declined','evaluation_error','queue_unavailable')),
    trace jsonb NOT NULL CHECK (jsonb_typeof(trace)='array' AND jsonb_array_length(trace)<=128),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id,call_id),
    FOREIGN KEY (tenant_id,call_id) REFERENCES v2_voice.calls(tenant_id,id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id,binding) REFERENCES v2_voice.workflow_bindings(tenant_id,binding)
);
ALTER TABLE v2_voice.workflow_runs DROP CONSTRAINT IF EXISTS workflow_runs_status_check;
ALTER TABLE v2_voice.workflow_runs ADD CONSTRAINT workflow_runs_status_check
    CHECK (status IN ('running','enqueued','voicemail_ready','callback_queued','declined','evaluation_error','queue_unavailable','interrupted'));
CREATE INDEX IF NOT EXISTS voice_workflow_runs_latest ON v2_voice.workflow_runs (tenant_id,binding,created_at DESC);

CREATE TABLE IF NOT EXISTS v2_voice.workflow_effects (
    tenant_id uuid NOT NULL,
    call_id uuid NOT NULL,
    operation uuid NOT NULL DEFAULT gen_random_uuid(),
    node_id text NOT NULL CHECK (length(node_id) BETWEEN 1 AND 64),
    kind text NOT NULL CHECK (kind IN ('audio','menu')),
    deadline timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    claimed_at timestamptz,
    outcome text,
    PRIMARY KEY (tenant_id,operation),
    UNIQUE (tenant_id,call_id,node_id),
    FOREIGN KEY (tenant_id,call_id) REFERENCES v2_voice.workflow_runs(tenant_id,call_id) ON DELETE CASCADE,
    CHECK (outcome IS NULL OR (claimed_at IS NOT NULL AND
        ((kind='audio' AND outcome='played') OR (kind='menu' AND outcome IN ('chosen','invalid','no_input')))))
);
CREATE UNIQUE INDEX IF NOT EXISTS one_pending_voice_effect ON v2_voice.workflow_effects (tenant_id,call_id) WHERE outcome IS NULL;
ALTER TABLE v2_voice.workflow_effects ADD COLUMN IF NOT EXISTS activated_at timestamptz;
ALTER TABLE v2_voice.workflow_effects ADD COLUMN IF NOT EXISTS resume_at timestamptz;
ALTER TABLE v2_voice.workflow_effects ADD COLUMN IF NOT EXISTS two_choices boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.workflow_effects ADD COLUMN IF NOT EXISTS target_queue_id uuid;
ALTER TABLE v2_voice.workflow_effects ADD COLUMN IF NOT EXISTS callback_queue_id uuid;
ALTER TABLE v2_voice.workflow_effects DROP CONSTRAINT IF EXISTS workflow_effects_kind_check;
ALTER TABLE v2_voice.workflow_effects ADD CONSTRAINT workflow_effects_kind_check CHECK (kind IN ('audio','menu','musicOnHold','voicemail'));
ALTER TABLE v2_voice.workflow_effects DROP CONSTRAINT IF EXISTS workflow_effects_check;
ALTER TABLE v2_voice.workflow_effects DROP CONSTRAINT IF EXISTS workflow_effects_outcome_check;
ALTER TABLE v2_voice.workflow_effects ADD CONSTRAINT workflow_effects_outcome_check CHECK (outcome IS NULL OR (claimed_at IS NOT NULL AND
    ((kind='audio' AND outcome='played') OR (kind='musicOnHold' AND outcome='elapsed') OR
     (kind='menu' AND (outcome IN ('chosen','invalid','no_input') OR (two_choices AND outcome='alternative'))) OR
     (kind='voicemail' AND outcome='recorded'))));
ALTER TABLE v2_voice.workflow_effects DROP CONSTRAINT IF EXISTS workflow_effect_limits;
ALTER TABLE v2_voice.workflow_effects ADD CONSTRAINT workflow_effect_limits CHECK (
    (kind='musicOnHold')=(resume_at IS NOT NULL) AND (resume_at IS NULL OR resume_at<=deadline) AND
    (kind='voicemail')=(target_queue_id IS NOT NULL) AND (NOT two_choices OR kind='menu') AND
    (callback_queue_id IS NULL OR (kind='menu' AND NOT two_choices)));

ALTER TABLE v2_voice.workflow_bindings ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.workflow_bindings FORCE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.workflow_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.workflow_runs FORCE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.workflow_effects ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.workflow_effects FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_voice.workflow_bindings;
CREATE POLICY tenant_scope ON v2_voice.workflow_bindings TO v2_routing
    USING (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS tenant_scope ON v2_voice.workflow_runs;
CREATE POLICY tenant_scope ON v2_voice.workflow_runs TO v2_routing
    USING (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS tenant_scope ON v2_voice.workflow_effects;
CREATE POLICY tenant_scope ON v2_voice.workflow_effects TO v2_routing
    USING (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_voice.workflow_bindings, v2_voice.workflow_runs, v2_voice.workflow_effects FROM PUBLIC;
GRANT SELECT ON v2_voice.workflow_bindings TO v2_routing;
GRANT SELECT, INSERT ON v2_voice.workflow_runs TO v2_routing;
GRANT UPDATE (status,trace) ON v2_voice.workflow_runs TO v2_routing;
GRANT SELECT, INSERT ON v2_voice.workflow_effects TO v2_routing;
GRANT UPDATE (claimed_at,activated_at,outcome) ON v2_voice.workflow_effects TO v2_routing;

CREATE TABLE IF NOT EXISTS v2_voice.callback_requests (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL,
    call_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    source_task uuid NOT NULL,
    callback_task uuid NOT NULL,
    recipient_kind text NOT NULL CHECK (recipient_kind='local_fixture'),
    confirmed_at timestamptz NOT NULL,
    variables_saved boolean NOT NULL DEFAULT true,
    release_operation uuid NOT NULL DEFAULT gen_random_uuid(),
    release_claimed_at timestamptz,
    PRIMARY KEY (tenant_id,id),
    UNIQUE (tenant_id,call_id),
    UNIQUE (tenant_id,source_task),
    UNIQUE (tenant_id,callback_task),
    UNIQUE (tenant_id,release_operation),
    FOREIGN KEY (tenant_id,binding) REFERENCES v2_voice.workflow_bindings(tenant_id,binding),
    FOREIGN KEY (tenant_id,queue_id) REFERENCES v2_routing.queues(tenant_id,id),
    FOREIGN KEY (tenant_id,source_task) REFERENCES v2_routing.interactions(tenant_id,id),
    FOREIGN KEY (tenant_id,callback_task) REFERENCES v2_routing.interactions(tenant_id,id),
    CHECK (source_task<>callback_task)
);
ALTER TABLE v2_voice.callback_requests ADD COLUMN IF NOT EXISTS inbound_ended_at timestamptz
    CONSTRAINT callback_inbound_terminal_time CHECK (inbound_ended_at>=confirmed_at);
ALTER TABLE v2_voice.callback_requests ADD COLUMN IF NOT EXISTS booked_for timestamptz;
ALTER TABLE v2_voice.callback_requests ADD COLUMN IF NOT EXISTS booking_admitted_at timestamptz;
ALTER TABLE v2_voice.callback_requests ADD COLUMN IF NOT EXISTS booking_cancelled_at timestamptz;
ALTER TABLE v2_voice.callback_requests DROP CONSTRAINT IF EXISTS booking_receipt;
ALTER TABLE v2_voice.callback_requests ADD CONSTRAINT booking_receipt CHECK (
    (booked_for IS NULL OR (isfinite(booked_for) AND booked_for>=confirmed_at))
    AND (booking_admitted_at IS NULL OR (booked_for IS NOT NULL AND inbound_ended_at IS NOT NULL
        AND booking_admitted_at>=booked_for AND booking_cancelled_at IS NULL))
    AND (booking_cancelled_at IS NULL OR (booked_for IS NOT NULL AND booking_cancelled_at<booked_for)));
CREATE INDEX IF NOT EXISTS callback_bookings_due ON v2_voice.callback_requests(tenant_id,booked_for,id)
    WHERE booked_for IS NOT NULL AND booking_admitted_at IS NULL AND booking_cancelled_at IS NULL;
CREATE OR REPLACE FUNCTION v2_voice.guard_booking_receipt() RETURNS trigger LANGUAGE plpgsql
SET search_path=pg_catalog AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        IF NEW.booking_admitted_at IS NOT NULL OR NEW.booking_cancelled_at IS NOT NULL THEN
            RAISE EXCEPTION 'booking must start pending';
        END IF;
    ELSIF OLD.booking_admitted_at IS NOT NULL OR OLD.booking_cancelled_at IS NOT NULL
        OR NEW.booked_for IS DISTINCT FROM OLD.booked_for
        OR NEW.booking_admitted_at > clock_timestamp() OR NEW.booking_cancelled_at > clock_timestamp() THEN
        RAISE EXCEPTION 'booking receipt conflict';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS guard_booking_receipt ON v2_voice.callback_requests;
CREATE TRIGGER guard_booking_receipt BEFORE INSERT OR UPDATE OF booked_for,booking_admitted_at,booking_cancelled_at
    ON v2_voice.callback_requests FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_booking_receipt();
ALTER TABLE v2_voice.callback_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_requests FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_voice.callback_requests;
CREATE POLICY tenant_scope ON v2_voice.callback_requests TO v2_routing
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_voice.callback_requests FROM PUBLIC;
GRANT SELECT, INSERT ON v2_voice.callback_requests TO v2_routing;
GRANT UPDATE (release_claimed_at,variables_saved,inbound_ended_at) ON v2_voice.callback_requests TO v2_routing;
GRANT UPDATE (booking_admitted_at,booking_cancelled_at) ON v2_voice.callback_requests TO v2_routing;

CREATE TABLE IF NOT EXISTS v2_voice.callback_reservations (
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
ALTER TABLE v2_voice.callback_reservations DROP CONSTRAINT IF EXISTS callback_reservations_state_check;
ALTER TABLE v2_voice.callback_reservations ADD CONSTRAINT callback_reservations_state_check
    CHECK (state IN ('reserved','cancelled','expired','withdrawn','connected','completed'));
CREATE UNIQUE INDEX IF NOT EXISTS one_live_callback_reservation ON v2_voice.callback_reservations (tenant_id,interaction_id)
    WHERE state IN ('reserved','connected');
DROP INDEX IF EXISTS v2_voice.one_active_callback_reservation;
CREATE INDEX IF NOT EXISTS active_callback_reservation_agent ON v2_voice.callback_reservations (tenant_id,agent_id)
    WHERE state='reserved';
ALTER TABLE v2_voice.callback_reservations ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_reservations FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_voice.callback_reservations;
CREATE POLICY tenant_scope ON v2_voice.callback_reservations TO v2_routing
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_voice.callback_reservations FROM PUBLIC;
GRANT SELECT,INSERT ON v2_voice.callback_reservations TO v2_routing;
GRANT UPDATE (state) ON v2_voice.callback_reservations TO v2_routing;

CREATE OR REPLACE FUNCTION v2_voice.guard_callback_reservation_delivery()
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
DROP TRIGGER IF EXISTS guard_callback_reservation_delivery ON v2_voice.callback_reservations;
CREATE TRIGGER guard_callback_reservation_delivery BEFORE INSERT OR UPDATE ON v2_voice.callback_reservations
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_callback_reservation_delivery();

-- The disposable station qualification supplies this authority out of band.
-- The tenant runtime has no permission to create, read, or drain a runtime.
CREATE TABLE IF NOT EXISTS v2_voice.callback_station_runtimes (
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
CREATE UNIQUE INDEX IF NOT EXISTS one_open_callback_station_runtime ON v2_voice.callback_station_runtimes (tenant_id,binding)
    WHERE retired_at IS NULL AND drained_at IS NULL;
CREATE INDEX IF NOT EXISTS callback_station_runtimes_binding ON v2_voice.callback_station_runtimes (tenant_id,binding);
ALTER TABLE v2_voice.callback_station_runtimes ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_station_runtimes FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_station_runtimes FROM PUBLIC, v2_routing;

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_station_runtime()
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
DROP TRIGGER IF EXISTS preserve_station_runtime ON v2_voice.callback_station_runtimes;
CREATE TRIGGER preserve_station_runtime BEFORE INSERT OR UPDATE OR DELETE ON v2_voice.callback_station_runtimes
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_station_runtime();

CREATE UNIQUE INDEX IF NOT EXISTS callback_reservation_station_scope
    ON v2_voice.callback_reservations (tenant_id,attempt_id,binding,queue_id,deadline);
CREATE TABLE IF NOT EXISTS v2_voice.callback_station_claims (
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
CREATE UNIQUE INDEX IF NOT EXISTS one_callback_station_terminal_leg ON v2_voice.callback_station_claims (tenant_id,switch_core,station_leg)
    WHERE station_leg IS NOT NULL;
ALTER TABLE v2_voice.callback_station_claims ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_station_claims FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_voice.callback_station_claims;
CREATE POLICY tenant_scope ON v2_voice.callback_station_claims TO v2_routing
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_voice.callback_station_claims FROM PUBLIC, v2_routing;
GRANT SELECT (tenant_id,attempt_id,settled_at,stop_reason), UPDATE (stop_reason)
    ON v2_voice.callback_station_claims TO v2_routing;

CREATE OR REPLACE FUNCTION v2_voice.guard_unsettled_callback_capacity()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF current_user<>'v2_routing' THEN RETURN NEW; END IF;
    IF TG_TABLE_NAME='interactions' THEN
        IF OLD.state='callback_reserved' AND
           (NEW.state,NEW.assigned_agent_id,NEW.revision) IS DISTINCT FROM (OLD.state,OLD.assigned_agent_id,OLD.revision) AND EXISTS (
               SELECT FROM v2_voice.callback_reservations r JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
               WHERE r.tenant_id=OLD.tenant_id AND r.interaction_id=OLD.id AND r.state='reserved' AND c.settled_at IS NULL) THEN
            RAISE EXCEPTION 'unsettled callback station retains capacity' USING ERRCODE='42501';
        END IF;
    ELSIF OLD.state='reserved' AND NEW.state<>OLD.state AND EXISTS (
        SELECT FROM v2_voice.callback_station_claims c
        WHERE c.tenant_id=OLD.tenant_id AND c.attempt_id=OLD.attempt_id AND c.settled_at IS NULL) THEN
        RAISE EXCEPTION 'unsettled callback station retains reservation' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.guard_unsettled_callback_capacity() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_unsettled_callback_interaction ON v2_routing.interactions;
CREATE TRIGGER guard_unsettled_callback_interaction BEFORE UPDATE ON v2_routing.interactions
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_unsettled_callback_capacity();
DROP TRIGGER IF EXISTS guard_unsettled_callback_reservation ON v2_voice.callback_reservations;
CREATE TRIGGER guard_unsettled_callback_reservation BEFORE UPDATE ON v2_voice.callback_reservations
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_unsettled_callback_capacity();

-- This disposable receipt has no tenant runtime grants. Its parent claim
-- supplies the trusted runtime, boot, observation, digest, and cutoff.
CREATE TABLE IF NOT EXISTS v2_voice.callback_joined_attempts (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    park_seq bigint NOT NULL CHECK (park_seq>0),
    park_at timestamptz NOT NULL,
    claimed_at timestamptz NOT NULL,
    bridge_claimed_at timestamptz,
    bridge_seq bigint,
    bridge_at timestamptz,
    station_terminal_seq bigint,
    station_terminal_at timestamptz,
    recipient_terminal_seq bigint,
    recipient_terminal_at timestamptz,
    final_outcome text CHECK (final_outcome IN ('bridged','no-bridge')),
    finalized_at timestamptz,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_station_claims(tenant_id,attempt_id),
    CHECK (station_leg<>recipient_leg AND station_leg<>attempt_id AND recipient_leg<>attempt_id),
    CHECK (claimed_at>=park_at AND bridge_claimed_at>=claimed_at),
    CHECK ((bridge_seq IS NULL)=(bridge_at IS NULL) AND
        (bridge_seq IS NULL OR (bridge_claimed_at IS NOT NULL AND bridge_seq>park_seq AND bridge_at>=bridge_claimed_at))),
    CHECK ((station_terminal_seq IS NULL)=(station_terminal_at IS NULL) AND
        (station_terminal_seq IS NULL OR (station_terminal_seq>park_seq AND station_terminal_at>=claimed_at))),
    CHECK ((recipient_terminal_seq IS NULL)=(recipient_terminal_at IS NULL) AND
        (recipient_terminal_seq IS NULL OR (recipient_terminal_seq>park_seq AND recipient_terminal_at>=claimed_at))),
    CHECK (station_terminal_seq<>recipient_terminal_seq),
    CHECK (station_terminal_seq>bridge_seq AND station_terminal_at>=bridge_at),
    CHECK (recipient_terminal_seq>bridge_seq AND recipient_terminal_at>=bridge_at),
    CHECK ((final_outcome IS NULL)=(finalized_at IS NULL)),
    CHECK (final_outcome IS NULL OR (station_terminal_at IS NOT NULL AND recipient_terminal_at IS NOT NULL AND
        finalized_at>=greatest(station_terminal_at,recipient_terminal_at) AND (final_outcome='bridged')=(bridge_seq IS NOT NULL)))
);
ALTER TABLE v2_voice.callback_joined_attempts ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_joined_attempts FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_joined_attempts FROM PUBLIC, v2_routing;

-- An intent records one exact browser offer hash under the original reservation.
CREATE TABLE IF NOT EXISTS v2_voice.callback_browser_intents (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    binding uuid NOT NULL,
    agent_id uuid NOT NULL,
    session_hash bytea NOT NULL CHECK (octet_length(session_hash)=32),
    revision bigint NOT NULL CHECK (revision>0),
    request_id uuid NOT NULL,
    deadline timestamptz NOT NULL,
    offer_digest bytea NOT NULL CHECK (octet_length(offer_digest)=32 AND offer_digest<>decode(repeat('00',32),'hex')),
    issued_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,agent_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id,binding,queue_id,deadline)
        REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id,binding,queue_id,deadline),
    CHECK (isfinite(issued_at) AND isfinite(deadline) AND issued_at<deadline)
);
ALTER TABLE v2_voice.callback_browser_intents OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_browser_intents ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_browser_intents FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_browser_intents FROM PUBLIC,v2_routing;
DROP POLICY IF EXISTS callback_browser_intent_read ON v2_voice.callback_browser_intents;
CREATE POLICY callback_browser_intent_read ON v2_voice.callback_browser_intents FOR SELECT TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS callback_browser_intent_append ON v2_voice.callback_browser_intents;
CREATE POLICY callback_browser_intent_append ON v2_voice.callback_browser_intents FOR INSERT TO v2_schema_owner
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE OR REPLACE FUNCTION v2_voice.guard_callback_browser_intent() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $callback_browser_immutable$
BEGIN
    RAISE EXCEPTION 'callback browser intent is immutable' USING ERRCODE='23514';
END;
$callback_browser_immutable$;
REVOKE ALL ON FUNCTION v2_voice.guard_callback_browser_intent() FROM PUBLIC;
DROP TRIGGER IF EXISTS callback_browser_intent_immutable ON v2_voice.callback_browser_intents;
CREATE TRIGGER callback_browser_intent_immutable BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_browser_intents FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.guard_callback_browser_intent();

-- The schema-owner routine needs tenant reads on these FORCE RLS tables.
DROP POLICY IF EXISTS callback_browser_intent_owner ON v2_voice.callback_reservations;
CREATE POLICY callback_browser_intent_owner ON v2_voice.callback_reservations FOR SELECT TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS callback_browser_intent_owner ON v2_voice.callback_requests;
CREATE POLICY callback_browser_intent_owner ON v2_voice.callback_requests FOR SELECT TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS callback_browser_intent_owner ON v2_voice.callback_station_claims;
CREATE POLICY callback_browser_intent_owner ON v2_voice.callback_station_claims FOR SELECT TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT USAGE ON SCHEMA v2_identity,v2_routing TO v2_schema_owner;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_schema_owner;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,session_hash,state,deadline)
    ON v2_voice.callback_reservations TO v2_schema_owner;
GRANT SELECT (tenant_id,binding,queue_id,source_task,callback_task,call_id,id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_schema_owner;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_station_claims TO v2_schema_owner;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),
    UPDATE (drained) ON v2_voice.bindings TO v2_schema_owner;
GRANT SELECT (tenant_id,id,queue_id,state,assigned_agent_id,revision,callback_source_id,external_id,work_kind)
    ON v2_routing.interactions TO v2_schema_owner;
GRANT SELECT (tenant_id,queue_id,agent_id) ON v2_routing.queue_members TO v2_schema_owner;
GRANT SELECT (tenant_id,agent_id,available) ON v2_routing.agent_state TO v2_schema_owner;

CREATE OR REPLACE FUNCTION v2_voice.callback_browser_intent(
    p_action text,p_tenant uuid,p_agent uuid,p_attempt uuid,p_session bytea,
    p_interaction uuid,p_revision bigint,p_request uuid,p_digest bytea
)
RETURNS TABLE(result text,interaction_id uuid,revision bigint,request_id uuid,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
AS $callback_browser_intent$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    eligible record;
    existing v2_voice.callback_browser_intents%ROWTYPE;
    sampled_now timestamptz;
    is_start boolean := p_action IN ('start','start-fresh');
    inserted boolean := false;
BEGIN
    IF current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_agent,zero_uuid),coalesce(p_attempt,zero_uuid))
       OR octet_length(p_session) IS DISTINCT FROM 32 OR p_session=decode(repeat('00',32),'hex')
       OR coalesce(p_action,'') NOT IN ('metadata','start','start-fresh','poll')
       OR (p_action='metadata' AND (p_interaction IS NOT NULL OR p_revision IS NOT NULL OR p_request IS NOT NULL))
       OR (p_action<>'metadata' AND (zero_uuid IN (coalesce(p_interaction,zero_uuid),coalesce(p_request,zero_uuid))
           OR coalesce(p_revision,0)<1))
       OR (is_start AND (octet_length(p_digest) IS DISTINCT FROM 32 OR p_digest=decode(repeat('00',32),'hex')))
       OR (NOT is_start AND p_digest IS NOT NULL) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RETURN; END IF;
    SELECT r.interaction_id,r.queue_id,r.binding,i.revision,r.deadline INTO eligible
    FROM v2_voice.callback_reservations AS r
    JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
    JOIN v2_voice.callback_requests AS q ON q.tenant_id=r.tenant_id AND q.callback_task=r.interaction_id
        AND q.binding=r.binding AND q.queue_id=r.queue_id AND q.source_task=i.callback_source_id
    JOIN v2_routing.interactions AS src ON src.tenant_id=q.tenant_id AND src.id=q.source_task AND src.queue_id=q.queue_id
    JOIN v2_voice.bindings AS b ON b.tenant_id=r.tenant_id AND b.generation=r.binding AND b.queue_id=r.queue_id
    JOIN v2_routing.queue_members AS m ON m.tenant_id=r.tenant_id AND m.queue_id=r.queue_id AND m.agent_id=r.agent_id
    JOIN v2_routing.agent_state AS a ON a.tenant_id=r.tenant_id AND a.agent_id=r.agent_id
    WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.agent_id=p_agent AND r.session_hash=p_session
      AND r.state='reserved' AND isfinite(r.deadline) AND r.deadline>clock_timestamp()
      AND i.state='callback_reserved' AND i.work_kind='callback' AND i.assigned_agent_id=r.agent_id AND i.revision-1=r.offer_revision
      AND i.external_id='callback:' || q.id::text AND src.state='callback_converted' AND src.work_kind='standard'
      AND src.external_id='voice:' || q.call_id::text AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
      AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations AND a.available
      -- The native join has a foreign key to the claim for this attempt.
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims AS c WHERE c.tenant_id=r.tenant_id AND c.attempt_id=r.attempt_id)
    FOR SHARE OF b;
    IF NOT FOUND THEN RETURN; END IF;

    SELECT x.* INTO existing FROM v2_voice.callback_browser_intents AS x
    WHERE x.tenant_id=p_tenant AND x.attempt_id=p_attempt;
    IF FOUND AND (existing.interaction_id,existing.queue_id,existing.binding,existing.agent_id,existing.session_hash,
        existing.revision,existing.deadline) IS DISTINCT FROM
        (eligible.interaction_id,eligible.queue_id,eligible.binding,p_agent,p_session,eligible.revision,eligible.deadline) THEN
        RETURN;
    END IF;
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) OR clock_timestamp()>=eligible.deadline THEN RETURN; END IF;

    IF p_action='metadata' THEN
        RETURN QUERY SELECT 'metadata'::text,eligible.interaction_id,eligible.revision,existing.request_id,eligible.deadline;
        RETURN;
    END IF;
    IF p_action='poll' THEN
        IF (p_interaction,p_revision,p_request)=(eligible.interaction_id,eligible.revision,existing.request_id) THEN
            RETURN QUERY SELECT 'pending'::text,eligible.interaction_id,eligible.revision,existing.request_id,eligible.deadline;
        END IF;
        RETURN;
    END IF;
    IF (p_interaction,p_revision) IS DISTINCT FROM (eligible.interaction_id,eligible.revision)
       OR (existing.request_id IS NOT NULL AND (p_request,p_digest) IS DISTINCT FROM (existing.request_id,existing.offer_digest)) THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::uuid,NULL::timestamptz;
        RETURN;
    END IF;

    IF existing.request_id IS NULL THEN
        sampled_now := clock_timestamp();
        IF sampled_now>=eligible.deadline THEN RETURN; END IF;
        BEGIN
            INSERT INTO v2_voice.callback_browser_intents
                (tenant_id,attempt_id,interaction_id,queue_id,binding,agent_id,session_hash,revision,request_id,deadline,offer_digest,issued_at)
            VALUES (p_tenant,p_attempt,eligible.interaction_id,eligible.queue_id,eligible.binding,p_agent,p_session,
                eligible.revision,p_request,eligible.deadline,p_digest,sampled_now)
            ON CONFLICT DO NOTHING;
            inserted := FOUND;
            IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) OR clock_timestamp()>=eligible.deadline THEN
                RAISE EXCEPTION 'callback browser intent lost its reservation' USING ERRCODE='P1007';
            END IF;
            IF NOT inserted THEN
                RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::uuid,NULL::timestamptz;
                RETURN;
            END IF;
        EXCEPTION WHEN SQLSTATE 'P1007' THEN
            RETURN;
        END;
    END IF;
    RETURN QUERY SELECT CASE WHEN p_action='start-fresh' AND inserted THEN 'stored'
                             WHEN p_action='start-fresh' THEN 'replayed'
                             ELSE 'pending' END,eligible.interaction_id,eligible.revision,p_request,eligible.deadline;
END;
$callback_browser_intent$;
ALTER FUNCTION v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) TO v2_routing;

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_station_stop()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF OLD.stop_reason IS NOT NULL AND NEW.stop_reason IS DISTINCT FROM OLD.stop_reason THEN
        RAISE EXCEPTION 'callback station stop reason is immutable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_station_stop() FROM PUBLIC;
DROP TRIGGER IF EXISTS preserve_station_stop ON v2_voice.callback_station_claims;
CREATE TRIGGER preserve_station_stop BEFORE UPDATE OF stop_reason ON v2_voice.callback_station_claims
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_station_stop();

CREATE TABLE IF NOT EXISTS v2_workflow.callback_variables (
    tenant_id uuid NOT NULL,
    task_id uuid NOT NULL,
    variables jsonb NOT NULL CHECK (jsonb_typeof(variables)='object' AND octet_length(variables::text)<=131072),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id,task_id),
    FOREIGN KEY (tenant_id,task_id) REFERENCES v2_voice.callback_requests(tenant_id,callback_task) ON DELETE CASCADE
);
ALTER TABLE v2_workflow.callback_variables ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_workflow.callback_variables FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_workflow.callback_variables;
CREATE POLICY tenant_scope ON v2_workflow.callback_variables TO v2_routing
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_workflow.callback_variables FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_workflow TO v2_routing;
GRANT INSERT ON v2_workflow.callback_variables TO v2_routing;

-- The encrypted local archive can outlive the native call correlation row.
CREATE TABLE IF NOT EXISTS v2_voice.voicemail_assets (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL,
    call_id uuid NOT NULL,
    binding uuid NOT NULL,
    observation_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    interaction_id uuid,
    digest bytea NOT NULL CHECK (octet_length(digest)=32),
    nonce bytea NOT NULL CHECK (octet_length(nonce)=12),
    sealed bytea CHECK (octet_length(sealed) BETWEEN 16060 AND 48060),
    recorded_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL DEFAULT (clock_timestamp()+interval '24 hours'),
    purged_at timestamptz,
    PRIMARY KEY (tenant_id,id),
    UNIQUE (tenant_id,call_id),
    UNIQUE (tenant_id,interaction_id),
    FOREIGN KEY (tenant_id,binding,queue_id) REFERENCES v2_voice.bindings(tenant_id,generation,queue_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_routing.interactions(tenant_id,id),
    CHECK ((sealed IS NULL)=(purged_at IS NOT NULL))
);
ALTER TABLE v2_voice.voicemail_assets ADD COLUMN IF NOT EXISTS observation_id uuid;
ALTER TABLE v2_voice.voicemail_assets ALTER COLUMN observation_id SET NOT NULL;
ALTER TABLE v2_voice.voicemail_assets DROP CONSTRAINT IF EXISTS voicemail_assets_check;
ALTER TABLE v2_voice.voicemail_assets DROP CONSTRAINT IF EXISTS voicemail_asset_lifecycle;
ALTER TABLE v2_voice.voicemail_assets ADD CONSTRAINT voicemail_asset_lifecycle CHECK ((sealed IS NULL)=(purged_at IS NOT NULL));
ALTER TABLE v2_voice.voicemail_assets ALTER COLUMN nonce SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS voicemail_nonce_once ON v2_voice.voicemail_assets (nonce) WHERE nonce IS NOT NULL;
CREATE INDEX IF NOT EXISTS voicemail_expiry ON v2_voice.voicemail_assets (tenant_id,expires_at) WHERE purged_at IS NULL;

CREATE TABLE IF NOT EXISTS v2_voice.voicemail_quality_queues (
    tenant_id uuid NOT NULL,
    reviewer_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    PRIMARY KEY (tenant_id,reviewer_id,queue_id),
    FOREIGN KEY (tenant_id,reviewer_id) REFERENCES v2_identity.users(tenant_id,id),
    FOREIGN KEY (tenant_id,queue_id) REFERENCES v2_routing.queues(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS v2_voice.voicemail_audit (
    tenant_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('read','denied','purged')),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS voicemail_audit_expiry ON v2_voice.voicemail_audit (tenant_id,recorded_at);

DO $voicemail_rls$
DECLARE relation_name text;
BEGIN
    FOREACH relation_name IN ARRAY ARRAY['voicemail_assets','voicemail_quality_queues','voicemail_audit'] LOOP
        EXECUTE format('ALTER TABLE v2_voice.%I ENABLE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('ALTER TABLE v2_voice.%I FORCE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_voice.%I', relation_name);
        EXECUTE format('CREATE POLICY tenant_scope ON v2_voice.%I TO v2_routing
          USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)
          WITH CHECK (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)', relation_name);
    END LOOP;
END
$voicemail_rls$;
GRANT SELECT, INSERT ON v2_voice.voicemail_assets TO v2_routing;
REVOKE UPDATE (nonce) ON v2_voice.voicemail_assets FROM v2_routing;
GRANT UPDATE (interaction_id,sealed,purged_at) ON v2_voice.voicemail_assets TO v2_routing;
GRANT SELECT, INSERT, DELETE ON v2_voice.voicemail_quality_queues TO v2_routing;
GRANT SELECT, INSERT, DELETE ON v2_voice.voicemail_audit TO v2_routing;

CREATE OR REPLACE FUNCTION v2_voice.guard_voicemail() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
    IF NEW.work_kind='voicemail' OR lower(left(NEW.external_id,10) COLLATE "C")='voicemail:' THEN
        IF NEW.work_kind<>'voicemail' OR NOT EXISTS (
            SELECT FROM v2_voice.voicemail_assets a WHERE a.tenant_id=NEW.tenant_id AND a.queue_id=NEW.queue_id
              AND 'voicemail:'||a.id::text=NEW.external_id
              AND (a.interaction_id=NEW.id OR (a.interaction_id IS NULL AND a.sealed IS NOT NULL AND a.expires_at>clock_timestamp()))
        ) THEN
            RAISE EXCEPTION 'Voicemail requires a finalized private archive' USING ERRCODE='23514';
        END IF;
    END IF;
    RETURN NEW;
END
$$;
REVOKE ALL ON FUNCTION v2_voice.guard_voicemail() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.guard_voicemail() TO v2_routing;
DROP TRIGGER IF EXISTS guard_voicemail_intake ON v2_routing.interactions;
CREATE TRIGGER guard_voicemail_intake BEFORE INSERT OR UPDATE OF external_id,queue_id,work_kind
    ON v2_routing.interactions FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_voicemail();

CREATE OR REPLACE FUNCTION v2_voice.guard_enqueue() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    IF lower(left(NEW.external_id, 6) COLLATE "C") = 'voice:' AND
       (NEW.voice_deadline IS NULL OR NOT EXISTS (
        SELECT FROM v2_voice.calls AS call
        WHERE call.tenant_id = NEW.tenant_id AND coalesce(call.routed_queue_id,call.queue_id) = NEW.queue_id
          AND (('voice:' || call.id::text = NEW.external_id AND NEW.voice_call_id IS NULL AND call.visit=1)
               OR (call.id=NEW.voice_call_id AND call.visit=2 AND EXISTS (
                    SELECT FROM v2_voice.transfers t WHERE t.tenant_id=call.tenant_id AND t.call_id=call.id
                      AND t.source_id=NEW.voice_source_id AND t.target_queue_id=NEW.queue_id
                      AND t.claimed_at IS NOT NULL AND t.finished_at IS NULL)))
          AND call.deadline = NEW.voice_deadline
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

-- Connected-call media. One grant per original queue, one segment per attempt.
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS recording_consent_at timestamptz;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS recording_interaction uuid;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS recording_queue uuid;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS recording_rev bigint NOT NULL DEFAULT 0;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS recording_mode text CHECK (recording_mode IN ('recording','paused','revoked'));
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS recording_state text CHECK (recording_state IN ('recording','paused','failed','final'));
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS recording_sealed bytea;
ALTER TABLE v2_voice.media_attempts ADD COLUMN IF NOT EXISTS recording_digest bytea;
CREATE TABLE IF NOT EXISTS v2_voice.recording_grants(
 tenant_id uuid NOT NULL,reviewer_id uuid NOT NULL,queue_id uuid NOT NULL,
 PRIMARY KEY (tenant_id,reviewer_id,queue_id),
 FOREIGN KEY (tenant_id,reviewer_id) REFERENCES v2_identity.users(tenant_id,id),
 FOREIGN KEY (tenant_id,queue_id) REFERENCES v2_routing.queues(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS v2_voice.recording_log(
 tenant_id uuid NOT NULL,actor_id uuid NOT NULL,subject_id uuid NOT NULL,
 event text NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp()
);
DO $recording$
DECLARE t text;
BEGIN
 FOREACH t IN ARRAY ARRAY['recording_grants','recording_log'] LOOP
 EXECUTE format('ALTER TABLE v2_voice.%I ENABLE ROW LEVEL SECURITY',t);
 EXECUTE format('ALTER TABLE v2_voice.%I FORCE ROW LEVEL SECURITY',t);
 EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_voice.%I',t);
 EXECUTE format('CREATE POLICY tenant_scope ON v2_voice.%I TO v2_routing USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid) WITH CHECK (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',t);
 END LOOP;
END
$recording$;
GRANT SELECT,INSERT,DELETE ON v2_voice.recording_grants TO v2_routing;
GRANT SELECT,INSERT ON v2_voice.recording_log TO v2_routing;

-- One local synthetic recipient per finalized archive. A lost permit is
-- permanently fenced, including after observation and process replacement.
CREATE TABLE IF NOT EXISTS v2_voice.voicemail_returns (
 tenant_id uuid NOT NULL,
 asset uuid NOT NULL,
 binding uuid NOT NULL,
 observation uuid NOT NULL,
 attempt uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
 recipient_leg uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
 agent uuid NOT NULL,
 revision bigint NOT NULL,
 fingerprint bytea NOT NULL CHECK (octet_length(fingerprint)=32),
 station_digest text NOT NULL CHECK (station_digest ~ '^[a-f0-9]{64}$'),
 station uuid UNIQUE,
 state text NOT NULL CHECK (state IN ('requested','dialing','waiting','joining','connected','no_answer','unknown','drained')),
 requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 deadline timestamptz NOT NULL DEFAULT clock_timestamp()+interval '5 seconds',
 PRIMARY KEY (tenant_id,asset),
 UNIQUE(tenant_id,binding,station_digest),
 FOREIGN KEY (tenant_id,asset) REFERENCES v2_voice.voicemail_assets(tenant_id,id),
 FOREIGN KEY (tenant_id,binding,observation) REFERENCES v2_voice.observations(tenant_id,binding,id)
);
ALTER TABLE v2_voice.voicemail_returns ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.voicemail_returns FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_voice.voicemail_returns;
CREATE POLICY tenant_scope ON v2_voice.voicemail_returns TO v2_routing
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT SELECT, INSERT, UPDATE(state,station,deadline) ON v2_voice.voicemail_returns TO v2_routing;
