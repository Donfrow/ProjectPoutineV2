CREATE SCHEMA IF NOT EXISTS v2_operations;

CREATE TABLE IF NOT EXISTS v2_operations.supervisor_queues (
    tenant_id uuid NOT NULL,
    supervisor_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    PRIMARY KEY (tenant_id, supervisor_id, queue_id),
    FOREIGN KEY (tenant_id, supervisor_id) REFERENCES v2_identity.users(tenant_id, id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id)
);

ALTER TABLE v2_operations.supervisor_queues ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_operations.supervisor_queues FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS supervisor_scope_manager ON v2_operations.supervisor_queues;
CREATE POLICY supervisor_scope_manager ON v2_operations.supervisor_queues TO v2_ops_scope
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);
DROP POLICY IF EXISTS supervisor_own_scope ON v2_operations.supervisor_queues;
CREATE POLICY supervisor_own_scope ON v2_operations.supervisor_queues FOR SELECT TO v2_ops_supervisor
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid
       AND supervisor_id = nullif(current_setting('app.current_supervisor', true), '')::uuid);

DROP POLICY IF EXISTS operations_scope_read ON v2_identity.users;
CREATE POLICY operations_scope_read ON v2_identity.users FOR SELECT TO v2_ops_scope
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid AND role = 'supervisor' AND active);
DROP POLICY IF EXISTS operations_member_read ON v2_identity.users;
CREATE POLICY operations_member_read ON v2_identity.users FOR SELECT TO v2_ops_supervisor
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid AND role = 'agent' AND active
       AND EXISTS (SELECT FROM v2_routing.queue_members AS m WHERE m.tenant_id = users.tenant_id AND m.agent_id = users.id));

DROP POLICY IF EXISTS operations_visible_queues ON v2_routing.queues;
CREATE POLICY operations_visible_queues ON v2_routing.queues AS RESTRICTIVE FOR SELECT TO v2_ops_supervisor
    USING (EXISTS (SELECT FROM v2_operations.supervisor_queues AS s WHERE s.tenant_id = queues.tenant_id AND s.queue_id = queues.id));
DROP POLICY IF EXISTS operations_visible_members ON v2_routing.queue_members;
CREATE POLICY operations_visible_members ON v2_routing.queue_members AS RESTRICTIVE FOR SELECT TO v2_ops_supervisor
    USING (EXISTS (SELECT FROM v2_operations.supervisor_queues AS s
       WHERE s.tenant_id = queue_members.tenant_id AND s.queue_id = queue_members.queue_id));
DROP POLICY IF EXISTS operations_visible_agents ON v2_routing.agent_state;
CREATE POLICY operations_visible_agents ON v2_routing.agent_state AS RESTRICTIVE FOR SELECT TO v2_ops_supervisor
    USING (EXISTS (SELECT FROM v2_routing.queue_members AS m WHERE m.tenant_id = agent_state.tenant_id AND m.agent_id = agent_state.agent_id));
DROP POLICY IF EXISTS operations_visible_interactions ON v2_routing.interactions;
CREATE POLICY operations_visible_interactions ON v2_routing.interactions AS RESTRICTIVE FOR SELECT TO v2_ops_supervisor
    USING (EXISTS (SELECT FROM v2_operations.supervisor_queues AS s
       WHERE s.tenant_id = interactions.tenant_id AND s.queue_id = interactions.queue_id));
DROP POLICY IF EXISTS operations_visible_transfer_events ON v2_routing.outbox;
CREATE POLICY operations_visible_transfer_events ON v2_routing.outbox AS RESTRICTIVE FOR SELECT TO v2_ops_supervisor
    USING (event_kind IN ('interaction.voice_transfer_arrived', 'interaction.voice_transferred')
        AND EXISTS (SELECT FROM v2_routing.interactions AS i WHERE i.tenant_id = outbox.tenant_id AND i.id = outbox.interaction_id));
CREATE INDEX IF NOT EXISTS operations_supervisor_transfer_window ON v2_routing.outbox (tenant_id, occurred_at, interaction_id)
    WHERE event_kind IN ('interaction.voice_transfer_arrived', 'interaction.voice_transferred');

REVOKE ALL ON SCHEMA v2_operations FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_operations FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_operations, v2_identity, v2_routing TO v2_ops_scope, v2_ops_supervisor;
GRANT SELECT, INSERT, DELETE ON v2_operations.supervisor_queues TO v2_ops_scope;
GRANT SELECT ON v2_operations.supervisor_queues TO v2_ops_supervisor;
GRANT SELECT (tenant_id, id, display_name, role, active) ON v2_identity.users TO v2_ops_scope, v2_ops_supervisor;
GRANT SELECT (tenant_id, id) ON v2_routing.queues TO v2_ops_scope;
GRANT SELECT (tenant_id, id, name) ON v2_routing.queues TO v2_ops_supervisor;
GRANT SELECT (tenant_id, queue_id, agent_id) ON v2_routing.queue_members TO v2_ops_supervisor;
GRANT SELECT (tenant_id, agent_id, available,digital_max) ON v2_routing.agent_state TO v2_ops_supervisor;
GRANT SELECT (tenant_id, id, queue_id, assigned_agent_id, state, enqueued_at, offer_expires_at, voice_deadline, work_kind) ON v2_routing.interactions TO v2_ops_supervisor;
GRANT SELECT (tenant_id, interaction_id, event_kind, occurred_at) ON v2_routing.outbox TO v2_ops_supervisor;

-- Supervisors may check live presence only for agents in their own queues.
-- The function never grants access to Identity's sessions or token hashes.
DROP POLICY IF EXISTS supervisor_presence_scope ON v2_operations.supervisor_queues;
CREATE POLICY supervisor_presence_scope ON v2_operations.supervisor_queues FOR SELECT TO v2_schema_owner
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid
       AND supervisor_id = nullif(current_setting('app.current_supervisor', true), '')::uuid);
CREATE OR REPLACE FUNCTION v2_operations.agent_online(agent uuid)
RETURNS boolean LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog AS $$
    SELECT EXISTS (
        SELECT FROM v2_operations.supervisor_queues g
        JOIN v2_routing.queue_members m USING (tenant_id,queue_id)
        WHERE g.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
          AND g.supervisor_id=nullif(current_setting('app.current_supervisor',true),'')::uuid
          AND m.agent_id=agent
    ) AND v2_identity.routing_session(agent,false)
$$;
REVOKE ALL ON FUNCTION v2_operations.agent_online(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_operations.agent_online(uuid) TO v2_ops_supervisor;
