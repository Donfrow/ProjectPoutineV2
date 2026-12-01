CREATE SCHEMA IF NOT EXISTS v2_routing AUTHORIZATION v2_schema_owner;

CREATE TABLE IF NOT EXISTS v2_routing.queues (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS queue_name_unique ON v2_routing.queues (tenant_id, lower(name));

CREATE TABLE IF NOT EXISTS v2_routing.queue_members (
    tenant_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    PRIMARY KEY (tenant_id, queue_id, agent_id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_routing.agent_state (
    tenant_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    available boolean NOT NULL,
    idle_since timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, agent_id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_routing.interactions (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    queue_id uuid NOT NULL,
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 128),
    subject text NOT NULL CHECK (length(subject) BETWEEN 1 AND 256),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'offered', 'active', 'wrap_up', 'completed')),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    enqueued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    assigned_agent_id uuid,
    offer_expires_at timestamptz,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, external_id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    FOREIGN KEY (tenant_id, assigned_agent_id) REFERENCES v2_identity.users(tenant_id, id),
    CHECK ((state = 'pending') = (assigned_agent_id IS NULL)),
    CHECK ((state = 'offered') = (offer_expires_at IS NOT NULL))
);
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interactions_state_check;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT interactions_state_check
    CHECK (state IN ('pending', 'offered', 'connecting', 'active', 'wrap_up', 'completed', 'abandoned', 'voice_timed_out', 'interrupted'));
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interactions_check;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT interactions_check
    CHECK ((state IN ('pending', 'abandoned', 'voice_timed_out', 'interrupted')) = (assigned_agent_id IS NULL));
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_deadline timestamptz;
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_can_answer boolean NOT NULL DEFAULT false;
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_end_pending boolean NOT NULL DEFAULT false;
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS voice_route_end_pending;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT voice_route_end_pending CHECK (
    NOT voice_end_pending OR (voice_can_answer AND state = 'active')
);
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS voice_route_source;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT voice_route_source CHECK (
    (voice_deadline IS NULL AND NOT voice_can_answer AND state NOT IN ('connecting', 'voice_timed_out', 'interrupted')) OR
    (voice_deadline IS NOT NULL AND external_id COLLATE "C" ~ '^voice:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
        AND subject = 'Local voice call' AND (voice_can_answer OR state NOT IN ('connecting', 'active', 'wrap_up', 'completed'))
        AND (offer_expires_at IS NULL OR offer_expires_at <= voice_deadline))
);
CREATE INDEX IF NOT EXISTS pending_order ON v2_routing.interactions (tenant_id, enqueued_at, id) WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS offer_deadline ON v2_routing.interactions (tenant_id, offer_expires_at) WHERE state = 'offered';
CREATE INDEX IF NOT EXISTS recent_interactions ON v2_routing.interactions (tenant_id, enqueued_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS live_work_including_connecting ON v2_routing.interactions (tenant_id)
WHERE state IN ('pending', 'offered', 'connecting', 'active', 'wrap_up');
CREATE UNIQUE INDEX IF NOT EXISTS agent_one_open_including_connecting ON v2_routing.interactions (tenant_id, assigned_agent_id)
WHERE state IN ('offered', 'connecting', 'active', 'wrap_up');
DROP INDEX IF EXISTS v2_routing.live_work_by_tenant;
DROP INDEX IF EXISTS v2_routing.agent_one_open_interaction;

CREATE TABLE IF NOT EXISTS v2_routing.outbox (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    interaction_id uuid NOT NULL,
    revision bigint NOT NULL,
    event_kind text NOT NULL,
    agent_id uuid,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, interaction_id, revision),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_routing.dispositions (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id text NOT NULL CHECK (id COLLATE "C" ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$' AND lower(id COLLATE "C") NOT LIKE 'dgrp-%'),
    label text NOT NULL CHECK (length(label) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS disposition_label_unique ON v2_routing.dispositions (tenant_id, lower(label));

CREATE TABLE IF NOT EXISTS v2_routing.disposition_groups (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id text NOT NULL DEFAULT ('dgrp-' || replace(gen_random_uuid()::text, '-', ''))
        CHECK (id COLLATE "C" ~ '^dgrp-[0-9a-f]{32}$'),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS disposition_group_name_unique ON v2_routing.disposition_groups (tenant_id, lower(name));

CREATE TABLE IF NOT EXISTS v2_routing.disposition_group_members (
    tenant_id uuid NOT NULL,
    group_id text NOT NULL,
    disposition_id text NOT NULL,
    PRIMARY KEY (tenant_id, group_id, disposition_id),
    FOREIGN KEY (tenant_id, group_id) REFERENCES v2_routing.disposition_groups(tenant_id, id),
    FOREIGN KEY (tenant_id, disposition_id) REFERENCES v2_routing.dispositions(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_routing.queue_disposition_groups (
    tenant_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    group_id text NOT NULL,
    PRIMARY KEY (tenant_id, queue_id, group_id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    FOREIGN KEY (tenant_id, group_id) REFERENCES v2_routing.disposition_groups(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_routing.completion_receipts (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    request_id uuid NOT NULL,
    from_revision bigint NOT NULL CHECK (from_revision > 0),
    disposition_id text,
    disposition_label text CHECK (length(disposition_label) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, request_id),
    UNIQUE (tenant_id, interaction_id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id),
    FOREIGN KEY (tenant_id, disposition_id) REFERENCES v2_routing.dispositions(tenant_id, id),
    CHECK ((disposition_id IS NULL) = (disposition_label IS NULL))
);

DO $routing_rls$
DECLARE table_name text;
BEGIN
    FOREACH table_name IN ARRAY ARRAY[
        'queues', 'queue_members', 'agent_state', 'interactions', 'outbox', 'dispositions', 'completion_receipts',
        'disposition_groups', 'disposition_group_members', 'queue_disposition_groups'
    ] LOOP
        EXECUTE format('ALTER TABLE v2_routing.%I ENABLE ROW LEVEL SECURITY', table_name);
        EXECUTE format('ALTER TABLE v2_routing.%I FORCE ROW LEVEL SECURITY', table_name);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_routing.%I', table_name);
        EXECUTE format(
            'CREATE POLICY tenant_scope ON v2_routing.%I USING (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)',
            table_name
        );
    END LOOP;
END;
$routing_rls$;

REVOKE ALL ON SCHEMA v2_routing FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_routing FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_routing TO v2_routing;
GRANT SELECT, INSERT ON v2_routing.queues, v2_routing.queue_members, v2_routing.outbox TO v2_routing;
GRANT SELECT, INSERT ON v2_routing.dispositions, v2_routing.completion_receipts TO v2_routing;
GRANT SELECT, INSERT ON v2_routing.disposition_groups, v2_routing.disposition_group_members TO v2_routing;
GRANT SELECT, INSERT, DELETE ON v2_routing.queue_disposition_groups TO v2_routing;
GRANT SELECT, INSERT, UPDATE ON v2_routing.agent_state, v2_routing.interactions TO v2_routing;
