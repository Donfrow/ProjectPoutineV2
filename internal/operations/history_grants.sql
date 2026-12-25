DO $operations_history$
DECLARE previous_timeout text := current_setting('lock_timeout');
BEGIN
    IF to_regclass('v2_history.events') IS NULL OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'v2_ops_reporting') THEN
        RETURN;
    END IF;

    -- D-19. A concurrent export installer depends on the complete set of grants.
    PERFORM set_config('lock_timeout','5s',true);
    PERFORM pg_advisory_xact_lock(38210,6145);
    PERFORM set_config('lock_timeout',previous_timeout,true);
    DROP POLICY IF EXISTS operations_history_read ON v2_history.events;
    CREATE POLICY operations_history_read ON v2_history.events FOR SELECT TO v2_ops_reporting
        USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);
    CREATE INDEX IF NOT EXISTS operations_history_queue_visit_window ON v2_history.events (tenant_id, kind, occurred_at, interaction_id, revision)
        WHERE kind IN ('interaction.enqueued', 'interaction.voice_transfer_arrived', 'offer.accepted',
                       'interaction.voice_bridged', 'interaction.voice_transferred', 'interaction.wrap_up', 'interaction.completed');
    CREATE INDEX IF NOT EXISTS operations_history_abandoned ON v2_history.events (tenant_id, occurred_at, interaction_id)
        WHERE kind = 'interaction.abandoned';
    CREATE INDEX IF NOT EXISTS operations_history_voice_call_outcomes ON v2_history.events (tenant_id, kind, occurred_at, interaction_id)
        WHERE kind IN ('interaction.voice_timed_out', 'interaction.interrupted', 'interaction.voice_end_unknown',
                       'interaction.voice_connect_failed', 'interaction.voice_wrap_unconfirmed');
    CREATE INDEX IF NOT EXISTS operations_history_queue_visit_stages ON v2_history.events (tenant_id, interaction_id, kind, revision DESC)
        INCLUDE (occurred_at) WHERE kind IN ('interaction.enqueued', 'interaction.voice_transfer_arrived', 'offer.accepted',
                                           'interaction.wrap_up', 'interaction.voice_bridged', 'interaction.voice_wrap_unconfirmed');
    DROP INDEX IF EXISTS v2_history.operations_history_voice_outcomes;
    DROP INDEX IF EXISTS v2_history.operations_history_stages;
    DROP INDEX IF EXISTS v2_history.operations_history_stages_with_voice;
    DROP INDEX IF EXISTS v2_history.operations_history_window;
    CREATE INDEX IF NOT EXISTS operations_history_freshness ON v2_history.events (tenant_id, received_at DESC);
    GRANT USAGE ON SCHEMA v2_history, v2_routing TO v2_ops_reporting;
    GRANT SELECT (tenant_id, interaction_id, revision, kind, occurred_at, received_at) ON v2_history.events TO v2_ops_reporting;
    GRANT SELECT (tenant_id, id, queue_id, work_kind) ON v2_routing.interactions TO v2_ops_reporting;
    GRANT SELECT (tenant_id, id, name) ON v2_routing.queues TO v2_ops_reporting;
    -- This private registry contains only identifiers and the canonical digest
    -- of the accepted leg. The reporting login has no access to it.
    CREATE TABLE IF NOT EXISTS v2_history.review_segments (
        tenant_id uuid NOT NULL, task_id uuid NOT NULL, leg_id uuid NOT NULL,
        segment_id uuid NOT NULL, binding bytea NOT NULL CHECK(octet_length(binding)=32),
        PRIMARY KEY(tenant_id,task_id,leg_id),
        UNIQUE(tenant_id,segment_id),
        FOREIGN KEY(tenant_id,task_id) REFERENCES v2_routing.interactions(tenant_id,id)
    );
    ALTER TABLE v2_history.review_segments ENABLE ROW LEVEL SECURITY;
    ALTER TABLE v2_history.review_segments FORCE ROW LEVEL SECURITY;
    DROP POLICY IF EXISTS scoped_review_segments ON v2_history.review_segments;
    CREATE POLICY scoped_review_segments ON v2_history.review_segments TO v2_event_projector
        USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
    GRANT SELECT,INSERT ON v2_history.review_segments TO v2_event_projector;
    -- One immutable observation per owner revision. A reopened evaluation
    -- supersedes the previous submission without destroying the old fact.
    CREATE TABLE IF NOT EXISTS v2_history.review_facts (
        tenant_id uuid NOT NULL, task_id uuid NOT NULL, leg_id uuid NOT NULL,
        segment_id uuid NOT NULL, evaluator_id uuid NOT NULL, card_id uuid NOT NULL,
        revision bigint NOT NULL CHECK(revision>0),
        recorded_at timestamptz NOT NULL, submitted_at timestamptz, score double precision,
        PRIMARY KEY(tenant_id,task_id,leg_id,segment_id,evaluator_id,card_id,revision),
        FOREIGN KEY(tenant_id,task_id) REFERENCES v2_routing.interactions(tenant_id,id),
        CHECK((submitted_at IS NULL)=(score IS NULL)),
        CHECK(score BETWEEN 0 AND 100 AND submitted_at>=recorded_at)
    );
    ALTER TABLE v2_history.review_facts ENABLE ROW LEVEL SECURITY;
    ALTER TABLE v2_history.review_facts FORCE ROW LEVEL SECURITY;
    CREATE INDEX IF NOT EXISTS review_recorded_window ON v2_history.review_facts (tenant_id,recorded_at);
    CREATE INDEX IF NOT EXISTS review_submitted_window ON v2_history.review_facts (tenant_id,submitted_at)
        WHERE submitted_at IS NOT NULL;
    DROP POLICY IF EXISTS scoped_reviews ON v2_history.review_facts;
    CREATE POLICY scoped_reviews ON v2_history.review_facts TO v2_event_projector,v2_ops_reporting
        USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
    GRANT SELECT,INSERT ON v2_history.review_facts TO v2_event_projector;
    GRANT SELECT(tenant_id,task_id,leg_id,segment_id,evaluator_id,card_id,revision,recorded_at,submitted_at,score)
        ON v2_history.review_facts TO v2_ops_reporting;
END;
$operations_history$;
