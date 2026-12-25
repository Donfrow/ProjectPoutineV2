-- GWY-2, SEC-14. Apply after Updates.sql, Routing and Operations. Events
-- are opaque change hints. A receiver must still authorize a full snapshot.
BEGIN;
SET LOCAL lock_timeout='5s';
SET LOCAL statement_timeout='30s';
SET LOCAL ROLE v2_schema_owner;
SET LOCAL search_path=pg_catalog;
SELECT pg_advisory_xact_lock(38210,7145);
SELECT 'v2_identity.update_tickets'::regclass;
DROP POLICY IF EXISTS workspace_recipients ON v2_operations.supervisor_queues;
CREATE POLICY workspace_recipients ON v2_operations.supervisor_queues FOR SELECT TO v2_schema_owner
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE INDEX IF NOT EXISTS workspace_queue_scope ON v2_operations.supervisor_queues(tenant_id,queue_id);
CREATE OR REPLACE FUNCTION v2_identity.signal_workspace() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE
 tenant uuid:=coalesce(NEW.tenant_id,OLD.tenant_id);
 before_agent uuid;
 after_agent uuid;
 before_queue uuid;
 after_queue uuid;
 recipient uuid;
BEGIN
 IF tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
  RETURN NULL;
 END IF;
 IF TG_TABLE_NAME='supervisor_queues' THEN
  before_agent:=OLD.supervisor_id;
  after_agent:=NEW.supervisor_id;
 ELSIF TG_TABLE_NAME='agent_state' THEN
  before_agent:=OLD.agent_id;
  after_agent:=NEW.agent_id;
 ELSIF TG_TABLE_NAME='interactions' THEN
  before_agent:=OLD.assigned_agent_id;
  after_agent:=NEW.assigned_agent_id;
  before_queue:=OLD.queue_id;
  after_queue:=NEW.queue_id;
 ELSE
  before_agent:=OLD.agent_id;
  after_agent:=NEW.agent_id;
  before_queue:=OLD.queue_id;
  after_queue:=NEW.queue_id;
 END IF;
 FOR recipient IN
  SELECT before_agent UNION SELECT after_agent UNION
  SELECT s.supervisor_id FROM v2_operations.supervisor_queues s
    WHERE s.tenant_id=tenant AND (s.queue_id IN (before_queue,after_queue) OR
     (TG_TABLE_NAME='agent_state' AND EXISTS(SELECT FROM v2_routing.queue_members m
       WHERE m.tenant_id=tenant AND m.agent_id IN (before_agent,after_agent) AND m.queue_id=s.queue_id)))
 LOOP
  IF recipient IS NOT NULL THEN
   PERFORM pg_notify('v2_workspace_changes',encode(sha256(convert_to(tenant::text||':'||recipient::text,'UTF8')),'hex'));
  END IF;
 END LOOP;
 RETURN NULL;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.signal_workspace() FROM PUBLIC;
CREATE OR REPLACE TRIGGER workspace_changes AFTER INSERT OR UPDATE OF state,assigned_agent_id,queue_id,revision OR DELETE
 ON v2_routing.interactions FOR EACH ROW EXECUTE FUNCTION v2_identity.signal_workspace();
CREATE OR REPLACE TRIGGER workspace_changes AFTER INSERT OR UPDATE OF available,digital_max,channel_limits OR DELETE
 ON v2_routing.agent_state FOR EACH ROW EXECUTE FUNCTION v2_identity.signal_workspace();
CREATE OR REPLACE TRIGGER workspace_changes AFTER INSERT OR UPDATE OR DELETE
 ON v2_routing.queue_members FOR EACH ROW EXECUTE FUNCTION v2_identity.signal_workspace();
CREATE OR REPLACE TRIGGER workspace_changes AFTER INSERT OR UPDATE OR DELETE
 ON v2_operations.supervisor_queues FOR EACH ROW EXECUTE FUNCTION v2_identity.signal_workspace();
COMMIT;
