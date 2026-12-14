DO $operations_history$
BEGIN
    IF to_regclass('v2_history.events') IS NULL OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'v2_ops_reporting') THEN
        RETURN;
    END IF;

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
END;
$operations_history$;
