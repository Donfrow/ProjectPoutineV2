CREATE SCHEMA IF NOT EXISTS v2_chat;

CREATE TABLE IF NOT EXISTS v2_chat.invites (
    tenant_id uuid NOT NULL,
    digest bytea NOT NULL CHECK (octet_length(digest) = 32),
    queue_id uuid NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, digest),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_chat.threads (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    queue_id uuid NOT NULL,
    invite_digest bytea NOT NULL,
    proof_digest bytea NOT NULL CHECK (octet_length(proof_digest) = 32),
    interaction_id uuid,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    next_attempt_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    attempts smallint NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 6),
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, invite_digest),
    UNIQUE (tenant_id, proof_digest),
    UNIQUE (tenant_id, interaction_id),
    FOREIGN KEY (tenant_id, invite_digest) REFERENCES v2_chat.invites(tenant_id, digest),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id)
);
ALTER TABLE v2_chat.threads ADD COLUMN IF NOT EXISTS left_at timestamptz
    CHECK (left_at IS NULL OR next_attempt_at = 'infinity'::timestamptz);
ALTER TABLE v2_chat.threads ADD COLUMN IF NOT EXISTS visitor_ended_at timestamptz
    CHECK (visitor_ended_at IS NULL OR (left_at IS NULL AND interaction_id IS NOT NULL));
CREATE INDEX IF NOT EXISTS ready_open_threads ON v2_chat.threads (tenant_id, next_attempt_at, created_at, id)
    WHERE interaction_id IS NULL AND left_at IS NULL;
DROP INDEX IF EXISTS v2_chat.ready_threads;

CREATE TABLE IF NOT EXISTS v2_chat.messages (
    tenant_id uuid NOT NULL,
    thread_id uuid NOT NULL,
    id text NOT NULL CHECK (length(id) BETWEEN 1 AND 96),
    ordinal smallint NOT NULL CHECK (ordinal BETWEEN 1 AND 200),
    author text NOT NULL CHECK (author IN ('visitor', 'agent')),
    agent_id uuid,
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, thread_id, id),
    UNIQUE (tenant_id, thread_id, ordinal),
    FOREIGN KEY (tenant_id, thread_id) REFERENCES v2_chat.threads(tenant_id, id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id),
    CHECK ((author = 'agent') = (agent_id IS NOT NULL))
);

DO $chat_rls$
DECLARE relation_name text;
BEGIN
    FOREACH relation_name IN ARRAY ARRAY['invites', 'threads', 'messages'] LOOP
        EXECUTE format('ALTER TABLE v2_chat.%I ENABLE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('ALTER TABLE v2_chat.%I FORCE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_chat.%I', relation_name);
        EXECUTE format(
            'CREATE POLICY tenant_scope ON v2_chat.%I TO v2_chat
             USING (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)
             WITH CHECK (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)',
            relation_name
        );
    END LOOP;
END;
$chat_rls$;

REVOKE ALL ON SCHEMA v2_chat FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_chat FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_chat, v2_identity, v2_routing TO v2_chat;
GRANT SELECT (id) ON v2_identity.tenants TO v2_chat;
GRANT SELECT (tenant_id, id) ON v2_routing.queues TO v2_chat;
GRANT SELECT (tenant_id, id, queue_id, external_id, state, assigned_agent_id) ON v2_routing.interactions TO v2_chat;
GRANT SELECT, INSERT ON v2_chat.invites, v2_chat.threads, v2_chat.messages TO v2_chat;
GRANT UPDATE (interaction_id, next_attempt_at, attempts, left_at, visitor_ended_at) ON v2_chat.threads TO v2_chat;

-- The two routing bridge functions run as the schema owner, which still
-- needs a tenant-scoped read policy on this FORCE RLS table.
DROP POLICY IF EXISTS routing_bridge_thread ON v2_chat.threads;
CREATE POLICY routing_bridge_thread ON v2_chat.threads FOR SELECT TO v2_schema_owner
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

CREATE OR REPLACE FUNCTION v2_routing.abandon_chat(target_tenant uuid, target_thread uuid, target_queue uuid)
RETURNS uuid LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $abandon_chat$
DECLARE
    work_id uuid;
    work_state text;
    work_revision bigint;
    previous_agent uuid;
BEGIN
    IF target_tenant IS NULL OR target_thread IS NULL OR target_queue IS NULL
       OR target_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant', true), '')::uuid THEN
        RAISE EXCEPTION USING ERRCODE = '42501', MESSAGE = 'Chat tenant scope is required.';
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(target_tenant::text, 963634));
    IF NOT EXISTS (SELECT FROM v2_chat.threads AS t WHERE t.tenant_id=target_tenant AND t.id=target_thread AND t.queue_id=target_queue) THEN
        RAISE EXCEPTION USING ERRCODE = '42501', MESSAGE = 'Chat thread scope is required.';
    END IF;
    SELECT i.id,i.state,i.assigned_agent_id INTO work_id,work_state,previous_agent
    FROM v2_routing.interactions AS i WHERE i.tenant_id=target_tenant AND i.queue_id=target_queue
      AND i.external_id=('chat:' || target_thread::text);
    IF NOT FOUND OR work_state = 'abandoned' THEN
        RETURN work_id;
    END IF;
    IF work_state NOT IN ('pending', 'offered') THEN
        RAISE EXCEPTION USING ERRCODE = 'P2801', MESSAGE = 'Chat work has already been accepted.';
    END IF;
    UPDATE v2_routing.interactions AS i SET state='abandoned',assigned_agent_id=NULL,offer_expires_at=NULL,revision=revision+1
    WHERE i.tenant_id=target_tenant AND i.id=work_id RETURNING i.revision INTO work_revision;
    INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
    VALUES (target_tenant,work_id,work_revision,'interaction.abandoned',previous_agent);
    RETURN work_id;
END;
$abandon_chat$;
REVOKE ALL ON FUNCTION v2_routing.abandon_chat(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_routing.abandon_chat(uuid,uuid,uuid) TO v2_chat;

CREATE OR REPLACE FUNCTION v2_routing.end_chat(target_tenant uuid, target_thread uuid, target_queue uuid)
RETURNS uuid LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $end_chat$
DECLARE
    work_id uuid;
    work_revision bigint;
    work_agent uuid;
BEGIN
    IF target_tenant IS NULL OR target_thread IS NULL OR target_queue IS NULL
       OR target_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant', true), '')::uuid THEN
        RAISE EXCEPTION USING ERRCODE = '42501', MESSAGE = 'Chat tenant scope is required.';
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(target_tenant::text, 963634));
    IF NOT EXISTS (SELECT FROM v2_chat.threads AS t WHERE t.tenant_id=target_tenant AND t.id=target_thread AND t.queue_id=target_queue
        AND t.left_at IS NULL AND t.visitor_ended_at IS NULL) THEN
        RAISE EXCEPTION USING ERRCODE = 'P2901', MESSAGE = 'Chat cannot be ended.';
    END IF;
    UPDATE v2_routing.interactions AS i SET state='wrap_up',revision=revision+1
    WHERE i.tenant_id=target_tenant AND i.queue_id=target_queue AND i.external_id=('chat:' || target_thread::text)
      AND i.state='active' AND i.assigned_agent_id IS NOT NULL
    RETURNING i.id,i.revision,i.assigned_agent_id INTO work_id,work_revision,work_agent;
    IF NOT FOUND THEN
        RAISE EXCEPTION USING ERRCODE = 'P2901', MESSAGE = 'Chat cannot be ended.';
    END IF;
    INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
    VALUES (target_tenant,work_id,work_revision,'interaction.wrap_up',work_agent);
    RETURN work_id;
END;
$end_chat$;
REVOKE ALL ON FUNCTION v2_routing.end_chat(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_routing.end_chat(uuid,uuid,uuid) TO v2_chat;

CREATE OR REPLACE FUNCTION v2_chat.guard_chat_enqueue() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $guard_chat_enqueue$
DECLARE
    source_thread uuid;
BEGIN
    IF NEW.external_id !~ '^chat:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
       OR NEW.subject IS DISTINCT FROM 'Web chat'
       OR NEW.tenant_id IS DISTINCT FROM nullif(current_setting('app.current_tenant', true), '')::uuid THEN
        RAISE EXCEPTION USING ERRCODE = '23514', MESSAGE = 'Chat intake is unavailable.';
    END IF;
    source_thread := substring(NEW.external_id FROM 6)::uuid;
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text, 963634));
    IF NOT EXISTS (SELECT FROM v2_chat.threads AS t WHERE t.tenant_id=NEW.tenant_id AND t.id=source_thread
        AND t.queue_id=NEW.queue_id AND t.left_at IS NULL) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', MESSAGE = 'Chat intake is unavailable.';
    END IF;
    RETURN NEW;
END;
$guard_chat_enqueue$;
REVOKE ALL ON FUNCTION v2_chat.guard_chat_enqueue() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_chat_enqueue ON v2_routing.interactions;
CREATE TRIGGER guard_chat_enqueue BEFORE INSERT ON v2_routing.interactions
    FOR EACH ROW WHEN (lower(left(NEW.external_id, 5)) = 'chat:') EXECUTE FUNCTION v2_chat.guard_chat_enqueue();

CREATE OR REPLACE FUNCTION v2_chat.guard_left_thread_message() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $guard_left_thread_message$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text, 963634));
    IF EXISTS (SELECT FROM v2_chat.threads AS t
        LEFT JOIN v2_routing.interactions AS i ON i.tenant_id=t.tenant_id AND i.queue_id=t.queue_id AND i.external_id=('chat:' || t.id::text)
        WHERE t.tenant_id=NEW.tenant_id AND t.id=NEW.thread_id AND (
            t.left_at IS NOT NULL OR t.visitor_ended_at IS NOT NULL OR i.state IN ('abandoned','wrap_up','completed')))
    THEN
        RAISE EXCEPTION USING ERRCODE = '23514', MESSAGE = 'The chat is closed for new messages.';
    END IF;
    RETURN NEW;
END;
$guard_left_thread_message$;
REVOKE ALL ON FUNCTION v2_chat.guard_left_thread_message() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_left_thread_message ON v2_chat.messages;
CREATE TRIGGER guard_left_thread_message BEFORE INSERT ON v2_chat.messages
    FOR EACH ROW EXECUTE FUNCTION v2_chat.guard_left_thread_message();
