CREATE SCHEMA IF NOT EXISTS v2_workflow;

CREATE TABLE IF NOT EXISTS v2_workflow.workflows (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    channel text NOT NULL CHECK (channel IN ('voice', 'digital')),
    role text NOT NULL CHECK (length(role) BETWEEN 1 AND 32),
    head bigint NOT NULL DEFAULT 0 CHECK (head BETWEEN 0 AND 100),
    active bigint NOT NULL DEFAULT 0 CHECK (active BETWEEN 0 AND head),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS workflow_name_by_tenant ON v2_workflow.workflows(tenant_id, lower(name));

CREATE TABLE IF NOT EXISTS v2_workflow.revisions (
    tenant_id uuid NOT NULL,
    workflow_id uuid NOT NULL,
    number bigint NOT NULL CHECK (number BETWEEN 1 AND 100),
    digest text NOT NULL CHECK (length(digest) = 64),
    snapshot bytea NOT NULL CHECK (octet_length(snapshot) BETWEEN 1 AND 131072),
    author_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, workflow_id, number),
    FOREIGN KEY (tenant_id, workflow_id) REFERENCES v2_workflow.workflows(tenant_id, id),
    FOREIGN KEY (tenant_id, author_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_workflow.publications (
    tenant_id uuid NOT NULL,
    workflow_id uuid NOT NULL,
    number bigint NOT NULL,
    previous bigint NOT NULL CHECK (previous >= 0 AND previous < number),
    author_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, workflow_id, number),
    FOREIGN KEY (tenant_id, workflow_id, number) REFERENCES v2_workflow.revisions(tenant_id, workflow_id, number),
    FOREIGN KEY (tenant_id, author_id) REFERENCES v2_identity.users(tenant_id, id)
);

DO $workflow_rls$
DECLARE relation_name text;
BEGIN
    FOREACH relation_name IN ARRAY ARRAY['workflows', 'revisions', 'publications'] LOOP
        EXECUTE format('ALTER TABLE v2_workflow.%I ENABLE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('ALTER TABLE v2_workflow.%I FORCE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_workflow.%I', relation_name);
        EXECUTE format(
            'CREATE POLICY tenant_scope ON v2_workflow.%I TO v2_workflow
             USING (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)
             WITH CHECK (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)',
            relation_name
        );
    END LOOP;
END;
$workflow_rls$;

REVOKE ALL ON SCHEMA v2_workflow FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_workflow FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_workflow TO v2_workflow;
GRANT SELECT, INSERT ON v2_workflow.workflows, v2_workflow.revisions, v2_workflow.publications TO v2_workflow;
GRANT UPDATE (head, active) ON v2_workflow.workflows TO v2_workflow;
GRANT USAGE ON SCHEMA v2_routing TO v2_workflow;
GRANT SELECT (tenant_id, id) ON v2_routing.queues TO v2_workflow;

CREATE TABLE IF NOT EXISTS v2_workflow.runs (
    tenant_id uuid NOT NULL,
    workflow_id uuid NOT NULL,
    request_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    revision bigint NOT NULL,
    digest text NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    fingerprint bytea NOT NULL CHECK (octet_length(fingerprint) = 32),
    status text NOT NULL CHECK (status IN ('completed', 'evaluation_error')),
    trace jsonb NOT NULL CHECK (jsonb_typeof(trace) = 'array' AND jsonb_array_length(trace) BETWEEN 1 AND 128),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, request_id),
    FOREIGN KEY (tenant_id, workflow_id, revision) REFERENCES v2_workflow.publications(tenant_id, workflow_id, number),
    FOREIGN KEY (tenant_id, actor_id) REFERENCES v2_identity.users(tenant_id, id)
);
CREATE INDEX IF NOT EXISTS workflow_recent_runs ON v2_workflow.runs (tenant_id, workflow_id, created_at DESC, request_id DESC);
ALTER TABLE v2_workflow.runs ADD COLUMN IF NOT EXISTS enqueue_queue_id uuid;
ALTER TABLE v2_workflow.runs DROP CONSTRAINT IF EXISTS runs_status_check;
ALTER TABLE v2_workflow.runs ADD CONSTRAINT runs_status_check
    CHECK (status IN ('completed', 'evaluation_error', 'enqueue_planned'));
ALTER TABLE v2_workflow.runs DROP CONSTRAINT IF EXISTS runs_enqueue_outcome_check;
ALTER TABLE v2_workflow.runs ADD CONSTRAINT runs_enqueue_outcome_check
    CHECK ((status = 'enqueue_planned') = (enqueue_queue_id IS NOT NULL));

ALTER TABLE v2_workflow.runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_workflow.runs FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_workflow.runs;
CREATE POLICY tenant_scope ON v2_workflow.runs TO v2_workflow
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);
REVOKE ALL ON v2_workflow.runs FROM PUBLIC;
GRANT SELECT ON v2_workflow.runs TO v2_workflow;
GRANT INSERT (tenant_id, workflow_id, request_id, actor_id, revision, digest, fingerprint, status, trace, enqueue_queue_id)
    ON v2_workflow.runs TO v2_workflow;
