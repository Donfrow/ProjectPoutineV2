CREATE SCHEMA IF NOT EXISTS v2_history;

CREATE INDEX IF NOT EXISTS outbox_delivery_order
    ON v2_routing.outbox (tenant_id, occurred_at, id);

CREATE TABLE IF NOT EXISTS v2_history.delivery (
    tenant_id uuid NOT NULL,
    event_id uuid NOT NULL,
    stream_sequence bigint NOT NULL CHECK (stream_sequence > 0),
    published_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, event_id),
    FOREIGN KEY (tenant_id, event_id) REFERENCES v2_routing.outbox(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_history.events (
    tenant_id uuid NOT NULL,
    event_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    revision bigint NOT NULL,
    kind text NOT NULL,
    occurred_at timestamptz NOT NULL,
    digest bytea NOT NULL CHECK (octet_length(digest) = 32),
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    stream_sequence bigint NOT NULL CHECK (stream_sequence > 0),
    PRIMARY KEY (tenant_id, event_id),
    UNIQUE (tenant_id, interaction_id, revision)
);

-- INT-5: reserve zero for the receipt observation without renumbering any
-- Router revisions. Validate once, before relaxing the pre-upgrade check.
DO $$ BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_history.events'::regclass
                    AND conname='events_kind_revision_check') THEN
        ALTER TABLE v2_history.events ADD CONSTRAINT events_kind_revision_check
            CHECK ((kind='task.received' AND revision=0) OR (kind<>'task.received' AND revision>0));
    END IF;
    ALTER TABLE v2_history.events DROP CONSTRAINT IF EXISTS events_revision_check;
END $$;

CREATE INDEX IF NOT EXISTS history_recent
    ON v2_history.events (tenant_id, occurred_at DESC, revision DESC, event_id DESC);

CREATE TABLE IF NOT EXISTS v2_history.quarantine (
    stream_sequence bigint PRIMARY KEY CHECK (stream_sequence > 0),
    reason text NOT NULL CHECK (reason IN ('invalid_envelope', 'conflicting_identity')),
    received_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

ALTER TABLE v2_history.delivery ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_history.delivery FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS relay_scope ON v2_history.delivery;
CREATE POLICY relay_scope ON v2_history.delivery TO v2_event_relay
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

ALTER TABLE v2_history.events ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_history.events FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS history_scope ON v2_history.events;
CREATE POLICY history_scope ON v2_history.events TO v2_event_projector, v2_routing
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

REVOKE ALL ON SCHEMA v2_history FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_history FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_identity, v2_routing TO v2_event_relay;
GRANT SELECT (id) ON v2_identity.tenants TO v2_event_relay;
GRANT SELECT (tenant_id, id, interaction_id, revision, event_kind, occurred_at) ON v2_routing.outbox TO v2_event_relay;
-- The publisher can acknowledge a required receipt once. Router handoff and
-- customer fields are outside its contract, even when tenant scope is set.
DROP POLICY IF EXISTS receipt_relay_read ON v2_routing.intake_outbox;
CREATE POLICY receipt_relay_read ON v2_routing.intake_outbox FOR SELECT TO v2_event_relay
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid AND history_required);
DROP POLICY IF EXISTS receipt_relay_mark ON v2_routing.intake_outbox;
CREATE POLICY receipt_relay_mark ON v2_routing.intake_outbox FOR UPDATE TO v2_event_relay
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid
           AND history_required AND history_sequence IS NULL)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid
                AND history_required AND history_sequence > 0);
REVOKE ALL ON v2_routing.intake_outbox FROM v2_event_relay;
GRANT SELECT (tenant_id, id, event_id, event_kind, received_at, history_required, history_sequence),
      UPDATE (history_sequence) ON v2_routing.intake_outbox TO v2_event_relay;
GRANT USAGE ON SCHEMA v2_history TO v2_event_relay, v2_event_projector, v2_routing;
GRANT SELECT, INSERT ON v2_history.delivery TO v2_event_relay;
GRANT INSERT, SELECT (tenant_id, event_id, digest) ON v2_history.events TO v2_event_projector;
GRANT INSERT ON v2_history.quarantine TO v2_event_projector;
GRANT SELECT (tenant_id, event_id, interaction_id, revision, kind, occurred_at) ON v2_history.events TO v2_routing;
DO $$ BEGIN
 IF to_regprocedure('v2_identity.console_activity(text,uuid)') IS NOT NULL AND NOT EXISTS (
   SELECT FROM pg_policies WHERE schemaname='v2_history' AND tablename='events' AND policyname='console_history_scope'
 ) THEN
   CREATE POLICY console_history_scope ON v2_history.events FOR SELECT TO v2_schema_owner
   USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
 END IF;
END $$;
