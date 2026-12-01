CREATE SCHEMA IF NOT EXISTS v2_quality;

CREATE TABLE IF NOT EXISTS v2_quality.cards (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    head bigint NOT NULL DEFAULT 1 CHECK (head BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS quality_card_names ON v2_quality.cards (tenant_id, lower(name));

CREATE TABLE IF NOT EXISTS v2_quality.revisions (
    tenant_id uuid NOT NULL,
    card_id uuid NOT NULL,
    number bigint NOT NULL CHECK (number BETWEEN 1 AND 100),
    questions jsonb NOT NULL CHECK (jsonb_typeof(questions) = 'array' AND jsonb_array_length(questions) BETWEEN 1 AND 50),
    author_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, card_id, number),
    FOREIGN KEY (tenant_id, card_id) REFERENCES v2_quality.cards(tenant_id, id),
    FOREIGN KEY (tenant_id, author_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_quality.evaluations (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    scorecard_id uuid NOT NULL,
    version bigint NOT NULL,
    reviewer_id uuid NOT NULL,
    answers jsonb NOT NULL CHECK (jsonb_typeof(answers) = 'object'),
    earned integer NOT NULL CHECK (earned >= 0),
    possible integer NOT NULL CHECK (possible BETWEEN 1 AND 5000 AND earned <= possible),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, interaction_id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id),
    FOREIGN KEY (tenant_id, scorecard_id, version) REFERENCES v2_quality.revisions(tenant_id, card_id, number),
    FOREIGN KEY (tenant_id, reviewer_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_quality.evidence_audit (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    reviewer_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    accessed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, reviewer_id) REFERENCES v2_identity.users(tenant_id, id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id)
);

DO $quality_rls$
DECLARE relation_name text;
BEGIN
    FOREACH relation_name IN ARRAY ARRAY['cards', 'revisions', 'evaluations', 'evidence_audit'] LOOP
        EXECUTE format('ALTER TABLE v2_quality.%I ENABLE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('ALTER TABLE v2_quality.%I FORCE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_quality.%I', relation_name);
        EXECUTE format(
            'CREATE POLICY tenant_scope ON v2_quality.%I TO v2_quality
             USING (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)
             WITH CHECK (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)',
            relation_name
        );
    END LOOP;
END;
$quality_rls$;

DROP POLICY IF EXISTS quality_completed_chats ON v2_routing.interactions;
CREATE POLICY quality_completed_chats ON v2_routing.interactions AS RESTRICTIVE FOR SELECT TO v2_quality
    USING (state = 'completed' AND external_id LIKE 'chat:%');
DROP POLICY IF EXISTS quality_completion_events ON v2_routing.outbox;
CREATE POLICY quality_completion_events ON v2_routing.outbox AS RESTRICTIVE FOR SELECT TO v2_quality
    USING (event_kind = 'interaction.completed' AND EXISTS (
        SELECT FROM v2_routing.interactions AS work
        WHERE work.tenant_id = outbox.tenant_id AND work.id = outbox.interaction_id AND work.revision = outbox.revision
    ));
DROP POLICY IF EXISTS quality_completed_threads ON v2_chat.threads;
CREATE POLICY quality_completed_threads ON v2_chat.threads FOR SELECT TO v2_quality
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid AND EXISTS (
        SELECT FROM v2_routing.interactions AS work
        WHERE work.tenant_id = threads.tenant_id AND work.id = threads.interaction_id
    ));
DROP POLICY IF EXISTS quality_completed_messages ON v2_chat.messages;
CREATE POLICY quality_completed_messages ON v2_chat.messages FOR SELECT TO v2_quality
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid AND EXISTS (
        SELECT FROM v2_chat.threads AS thread
        WHERE thread.tenant_id = messages.tenant_id AND thread.id = messages.thread_id
    ));

REVOKE ALL ON SCHEMA v2_quality FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_quality FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_quality, v2_routing, v2_chat TO v2_quality;
GRANT SELECT ON v2_quality.cards, v2_quality.revisions, v2_quality.evaluations TO v2_quality;
GRANT INSERT (tenant_id, name), UPDATE (head) ON v2_quality.cards TO v2_quality;
GRANT INSERT (tenant_id, card_id, number, questions, author_id) ON v2_quality.revisions TO v2_quality;
GRANT INSERT (tenant_id, interaction_id, scorecard_id, version, reviewer_id, answers, earned, possible)
    ON v2_quality.evaluations TO v2_quality;
GRANT INSERT (tenant_id, reviewer_id, interaction_id) ON v2_quality.evidence_audit TO v2_quality;
GRANT SELECT (tenant_id, id, queue_id, revision, assigned_agent_id) ON v2_routing.interactions TO v2_quality;
GRANT SELECT (tenant_id, interaction_id, revision, event_kind, occurred_at) ON v2_routing.outbox TO v2_quality;
GRANT SELECT (tenant_id, id, interaction_id) ON v2_chat.threads TO v2_quality;
GRANT SELECT (tenant_id, thread_id, id, author, body, ordinal, created_at) ON v2_chat.messages TO v2_quality;
