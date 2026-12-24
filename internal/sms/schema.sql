CREATE SCHEMA IF NOT EXISTS v2_sms;

CREATE TABLE IF NOT EXISTS v2_sms.bindings (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    queue_id uuid NOT NULL,
    account text NOT NULL CHECK (account ~ '^lab-[a-z0-9][a-z0-9-]{0,47}$'),
    destination text NOT NULL CHECK (destination ~ '^lab-[a-z0-9][a-z0-9-]{0,47}$'),
    author_id uuid NOT NULL,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, account, destination),
    UNIQUE (tenant_id, id, queue_id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    FOREIGN KEY (tenant_id, author_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_sms.binding_directory (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    FOREIGN KEY (tenant_id, id) REFERENCES v2_sms.bindings(tenant_id, id)
);
ALTER TABLE v2_sms.bindings ADD COLUMN IF NOT EXISTS allow_replies boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS v2_sms.receipts (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    binding_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    delivery_id text NOT NULL CHECK (length(delivery_id) BETWEEN 1 AND 128),
    sender text NOT NULL CHECK (sender ~ '^lab-[a-z0-9][a-z0-9-]{0,47}$'),
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
    accepted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    next_attempt_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    dispatch_generation bigint NOT NULL DEFAULT 0 CHECK (dispatch_generation >= 0),
    attempts smallint NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 6),
    interaction_id uuid,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, binding_id, delivery_id),
    UNIQUE (tenant_id, interaction_id),
    FOREIGN KEY (tenant_id, binding_id, queue_id) REFERENCES v2_sms.bindings(tenant_id, id, queue_id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id)
);
ALTER TABLE v2_sms.receipts ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'message' CHECK (
    kind = 'message' OR (kind = 'stop' AND body = 'STOP' AND interaction_id IS NULL AND next_attempt_at = 'infinity'::timestamptz)
);
CREATE UNIQUE INDEX IF NOT EXISTS sms_reply_source ON v2_sms.receipts (tenant_id, id, interaction_id);
CREATE UNIQUE INDEX IF NOT EXISTS sms_stop_source ON v2_sms.receipts (tenant_id, id, binding_id, sender);
-- The first message alone owns Router dispatch. A continuation must have
-- the same tenant, connector and sender and can never claim a second task.
ALTER TABLE v2_sms.receipts ADD COLUMN IF NOT EXISTS thread_root uuid;
DO $thread$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_sms.receipts'::regclass AND conname='sms_thread_source') THEN
        ALTER TABLE v2_sms.receipts ADD CONSTRAINT sms_thread_source
            FOREIGN KEY (tenant_id,thread_root,binding_id,sender) REFERENCES v2_sms.receipts(tenant_id,id,binding_id,sender),
            ADD CONSTRAINT sms_continuation CHECK (thread_root IS NULL OR
                (thread_root<>id AND interaction_id IS NULL AND kind='message' AND next_attempt_at='infinity'::timestamptz));
    END IF;
END;
$thread$;
CREATE INDEX IF NOT EXISTS sms_conversation ON v2_sms.receipts
    (tenant_id,binding_id,sender,accepted_at DESC,id DESC) WHERE kind='message' AND thread_root IS NULL;
CREATE INDEX IF NOT EXISTS sms_transcript ON v2_sms.receipts (tenant_id,thread_root,accepted_at,id);
CREATE INDEX IF NOT EXISTS ready_sms_messages ON v2_sms.receipts (tenant_id, next_attempt_at, accepted_at, id)
    WHERE kind = 'message' AND interaction_id IS NULL;
DROP INDEX IF EXISTS v2_sms.ready_sms_receipts;

CREATE TABLE IF NOT EXISTS v2_sms.receipt_conflicts (
    tenant_id uuid NOT NULL,
    receipt_id uuid NOT NULL,
    detected_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, receipt_id),
    FOREIGN KEY (tenant_id, receipt_id) REFERENCES v2_sms.receipts(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_sms.reply_suppressions (
    tenant_id uuid NOT NULL,
    binding_id uuid NOT NULL,
    sender text NOT NULL,
    receipt_id uuid NOT NULL,
    PRIMARY KEY (tenant_id, binding_id, sender),
    FOREIGN KEY (tenant_id, binding_id) REFERENCES v2_sms.bindings(tenant_id, id),
    FOREIGN KEY (tenant_id, receipt_id, binding_id, sender) REFERENCES v2_sms.receipts(tenant_id, id, binding_id, sender)
);

CREATE TABLE IF NOT EXISTS v2_sms.reply_safety (
    tenant_id uuid PRIMARY KEY REFERENCES v2_identity.tenants(id),
    stopped_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
-- A signed STOP using a colliding provider ID must also fence replies,
-- without changing the original receipt or suppressing unrelated customers.
CREATE TABLE IF NOT EXISTS v2_sms.conflicting_stops (
    tenant_id uuid NOT NULL, binding_id uuid NOT NULL, sender text NOT NULL,
    receipt_id uuid NOT NULL,
    PRIMARY KEY(tenant_id,binding_id,sender),
    FOREIGN KEY(tenant_id,binding_id) REFERENCES v2_sms.bindings(tenant_id,id),
    FOREIGN KEY(tenant_id,receipt_id) REFERENCES v2_sms.receipt_conflicts(tenant_id,receipt_id)
);

CREATE TABLE IF NOT EXISTS v2_sms.reply_intents (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    receipt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    request_id uuid NOT NULL,
    route_revision bigint NOT NULL CHECK (route_revision > 0),
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'received', 'blocked')),
    reason text CHECK (reason IN ('policy', 'assignment')),
    CHECK ((status = 'blocked') = (reason IS NOT NULL)),
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, interaction_id, agent_id, request_id),
    FOREIGN KEY (tenant_id, receipt_id, interaction_id) REFERENCES v2_sms.receipts(tenant_id, id, interaction_id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id)
);
CREATE INDEX IF NOT EXISTS ready_sms_replies ON v2_sms.reply_intents (tenant_id, created_at, id) WHERE status = 'queued';

CREATE TABLE IF NOT EXISTS v2_sms.reply_mailbox (
    tenant_id uuid NOT NULL,
    intent_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid() CHECK (id <> intent_id),
    sender text NOT NULL CHECK (sender ~ '^lab-[a-z0-9][a-z0-9-]{0,47}$'),
    recipient text NOT NULL CHECK (recipient ~ '^lab-[a-z0-9][a-z0-9-]{0,47}$'),
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, intent_id),
    UNIQUE (id),
    FOREIGN KEY (tenant_id, intent_id) REFERENCES v2_sms.reply_intents(tenant_id, id)
);

DO $sms_rls$
DECLARE relation_name text;
BEGIN
    FOREACH relation_name IN ARRAY ARRAY['bindings', 'receipts', 'receipt_conflicts', 'conflicting_stops', 'reply_suppressions', 'reply_safety', 'reply_intents', 'reply_mailbox'] LOOP
        EXECUTE format('ALTER TABLE v2_sms.%I ENABLE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('ALTER TABLE v2_sms.%I FORCE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_sms.%I', relation_name);
        EXECUTE format(
            'CREATE POLICY tenant_scope ON v2_sms.%I TO v2_sms
             USING (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)
             WITH CHECK (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)',
            relation_name
        );
    END LOOP;
END;
$sms_rls$;

ALTER TABLE v2_sms.binding_directory ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_sms.binding_directory FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS directory_resolve ON v2_sms.binding_directory;
CREATE POLICY directory_resolve ON v2_sms.binding_directory FOR SELECT TO v2_schema_owner USING (true);
DROP POLICY IF EXISTS directory_create ON v2_sms.binding_directory;
CREATE POLICY directory_create ON v2_sms.binding_directory FOR INSERT TO v2_sms
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

CREATE OR REPLACE FUNCTION v2_sms.binding_tenant(binding_id uuid) RETURNS uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog AS $lookup$
        SELECT d.tenant_id FROM v2_sms.binding_directory AS d WHERE d.id = binding_id
    $lookup$;

REVOKE ALL ON SCHEMA v2_sms FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_sms FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_sms.binding_tenant(uuid) FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_sms, v2_identity, v2_routing TO v2_sms;
GRANT EXECUTE ON FUNCTION v2_sms.binding_tenant(uuid) TO v2_sms;
GRANT INSERT (id, tenant_id) ON v2_sms.binding_directory TO v2_sms;
GRANT SELECT ON v2_sms.bindings, v2_sms.receipts TO v2_sms;
GRANT INSERT (tenant_id, queue_id, account, destination, author_id, allow_replies) ON v2_sms.bindings TO v2_sms;
GRANT INSERT (tenant_id, binding_id, queue_id, delivery_id, sender, body, kind, next_attempt_at,thread_root) ON v2_sms.receipts TO v2_sms;
GRANT INSERT (tenant_id, receipt_id) ON v2_sms.receipt_conflicts TO v2_sms;
GRANT SELECT(tenant_id,binding_id,sender),INSERT ON v2_sms.conflicting_stops TO v2_sms;
GRANT SELECT (tenant_id, binding_id, sender), INSERT (tenant_id, binding_id, sender, receipt_id) ON v2_sms.reply_suppressions TO v2_sms;
GRANT SELECT (tenant_id), INSERT (tenant_id) ON v2_sms.reply_safety TO v2_sms;
GRANT SELECT ON v2_sms.reply_intents TO v2_sms;
GRANT INSERT (tenant_id, receipt_id, interaction_id, agent_id, request_id, route_revision, body), UPDATE (status, reason) ON v2_sms.reply_intents TO v2_sms;
GRANT SELECT, INSERT (tenant_id, intent_id, sender, recipient) ON v2_sms.reply_mailbox TO v2_sms;
GRANT UPDATE (next_attempt_at, dispatch_generation, attempts, interaction_id) ON v2_sms.receipts TO v2_sms;
GRANT SELECT (id, active) ON v2_identity.tenants TO v2_sms;
GRANT SELECT (tenant_id, id) ON v2_routing.queues TO v2_sms;
GRANT SELECT (tenant_id, id, queue_id, external_id, state, assigned_agent_id, revision) ON v2_routing.interactions TO v2_sms;
