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

    -- HRP-3. The intake and queue ledgers have different sort keys. Both
    -- seek past the last displayed row even when a whole page shares a time.
    CREATE INDEX IF NOT EXISTS history_receipt_seek ON v2_history.events
        (tenant_id,occurred_at DESC,interaction_id DESC) WHERE kind='task.received';
    CREATE INDEX IF NOT EXISTS history_visit_seek ON v2_history.events
        (tenant_id,occurred_at DESC,interaction_id DESC)
        WHERE kind IN ('interaction.enqueued','interaction.voice_transfer_arrived');

    -- REP-2, INV-3. Only enrich a stage that has reached History. Do not
    -- expose outbox identities, addresses or an agent merely offered a task.
    -- A transfer whose other leg has not yet projected stays unmatched.
    DROP POLICY IF EXISTS report_stage_owner ON v2_history.events;
    CREATE POLICY report_stage_owner ON v2_history.events FOR SELECT TO v2_schema_owner
        USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
    CREATE OR REPLACE FUNCTION v2_routing.report_task_v1(task uuid, rev bigint, stage text)
    RETURNS TABLE(channel text, source_id uuid, destination_id uuid, agent_id uuid, agent_name text,
                  receipt boolean, disposition_id text, disposition_label text)
    LANGUAGE sql STABLE STRICT SECURITY DEFINER SET search_path=pg_catalog ROWS 1 AS $metadata$
        SELECT v2_routing.task_channel(i.work_kind,i.voice_deadline,i.external_id),
               CASE WHEN e.kind='interaction.voice_transfer_arrived' AND EXISTS (
                   SELECT FROM v2_history.events x WHERE x.tenant_id=e.tenant_id
                     AND x.interaction_id=i.voice_source_id AND x.kind='interaction.voice_transferred'
               ) THEN i.voice_source_id END,
               (SELECT d.id FROM v2_routing.interactions d
                JOIN v2_history.events a ON a.tenant_id=d.tenant_id AND a.interaction_id=d.id
                  AND a.revision=1 AND a.kind='interaction.voice_transfer_arrived'
                WHERE e.kind='interaction.voice_transferred' AND d.tenant_id=i.tenant_id AND d.voice_source_id=i.id),
               o.agent_id, u.display_name, c.interaction_id IS NOT NULL, c.disposition_id, c.disposition_label
        FROM v2_history.events e
        JOIN v2_routing.interactions i ON i.tenant_id=e.tenant_id AND i.id=e.interaction_id
        LEFT JOIN v2_routing.outbox o ON o.tenant_id=e.tenant_id AND o.interaction_id=e.interaction_id
          AND o.revision=e.revision AND o.event_kind=e.kind AND o.id=e.event_id
          AND e.kind IN ('offer.accepted','interaction.voice_bridged','interaction.callback_bridged')
        LEFT JOIN v2_identity.users u ON u.tenant_id=o.tenant_id AND u.id=o.agent_id AND u.role='agent'
        LEFT JOIN v2_routing.completion_receipts c ON c.tenant_id=e.tenant_id AND c.interaction_id=e.interaction_id
          AND e.kind IN ('interaction.completed','interaction.callback_completed') AND c.from_revision=e.revision-1
        WHERE e.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
          AND e.interaction_id=task AND e.revision=rev AND e.kind=stage AND e.revision>0
    $metadata$;
    REVOKE ALL ON FUNCTION v2_routing.report_task_v1(uuid,bigint,text) FROM PUBLIC;
    GRANT EXECUTE ON FUNCTION v2_routing.report_task_v1(uuid,bigint,text) TO v2_ops_reporting;

    -- REP-2. An exact former login still selects the original UUID. Labels
    -- and logins shown in reports describe the account today. Keep the
    -- underlying account and alias tables inaccessible to Reporting.
    CREATE OR REPLACE FUNCTION v2_routing.report_people_v1(term text, wanted uuid)
    RETURNS TABLE(id uuid, label text, login text, exact_login boolean)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog ROWS 21 AS $people$
        SELECT u.id,u.display_name,coalesce(a.login_id,''),matched.user_id IS NOT NULL AS exact_login
        FROM v2_identity.users u
        LEFT JOIN v2_identity.login_aliases a
          ON a.tenant_id=u.tenant_id AND a.user_id=u.id AND a.is_current
        LEFT JOIN v2_identity.login_aliases matched
          ON matched.tenant_id=u.tenant_id AND matched.user_id=u.id AND matched.login_id=lower(term)
        WHERE u.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND u.role='agent'
          AND ((wanted IS NOT NULL AND term IS NULL AND u.id=wanted)
            OR (wanted IS NULL AND octet_length(btrim(term)) BETWEEN 1 AND 120
                AND (matched.user_id IS NOT NULL OR strpos(lower(u.display_name),lower(term))>0
                    OR strpos(a.login_id,lower(term))>0)))
        ORDER BY exact_login DESC,lower(u.display_name),u.id LIMIT 21
    $people$;
    REVOKE ALL ON FUNCTION v2_routing.report_people_v1(text,uuid) FROM PUBLIC;
    GRANT EXECUTE ON FUNCTION v2_routing.report_people_v1(text,uuid) TO v2_ops_reporting;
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
