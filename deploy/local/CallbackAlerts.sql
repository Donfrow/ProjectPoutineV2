-- Apply after internal/callbacknotification/schema.sql. The platform pool
-- authenticates as NOINHERIT v2_routing. Worker transactions SET LOCAL ROLE.
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='v2_routing' AND NOT rolinherit AND NOT rolbypassrls AND NOT rolsuper)
 THEN RAISE EXCEPTION 'unexpected routing identity'; END IF;
END $$;
GRANT v2_callback_alert TO v2_routing WITH INHERIT FALSE, SET TRUE;
CREATE INDEX IF NOT EXISTS alert_global_due ON v2_workflow.alert_watches(next_check,tenant_id);
CREATE INDEX IF NOT EXISTS booking_global_due ON v2_voice.callback_requests(booked_for,tenant_id)
 WHERE booked_for IS NOT NULL AND booking_admitted_at IS NULL AND booking_cancelled_at IS NULL;

-- A keyset cursor prevents an unavailable tenant starving the next batch.
-- No customer, task or workflow data is returned outside tenant scope.
CREATE OR REPLACE FUNCTION v2_workflow.callback_due_tenants(after_id uuid)
RETURNS TABLE(tenant_id uuid) LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT t.id FROM v2_identity.tenants t WHERE t.active AND (after_id IS NULL OR t.id>after_id)
 AND (EXISTS (SELECT FROM v2_workflow.alert_watches w WHERE w.tenant_id=t.id
  AND w.next_check<=statement_timestamp() AND (w.lease IS NULL OR w.lease_until<=statement_timestamp()))
 OR EXISTS (SELECT FROM v2_voice.callback_requests q WHERE q.tenant_id=t.id AND q.booked_for<=statement_timestamp()
  AND q.booking_admitted_at IS NULL AND q.booking_cancelled_at IS NULL AND q.inbound_ended_at IS NOT NULL))
 ORDER BY t.id LIMIT 16
$$;
REVOKE ALL ON FUNCTION v2_workflow.callback_due_tenants(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.callback_due_tenants(uuid) TO v2_routing;
ALTER TABLE v2_workflow.alert_rules ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 1;
ALTER TABLE v2_workflow.alert_rules ADD COLUMN IF NOT EXISTS edited_by uuid;
ALTER TABLE v2_workflow.alert_rules ADD COLUMN IF NOT EXISTS edited_at timestamptz;
GRANT SELECT,INSERT ON v2_workflow.alert_hours,v2_workflow.alert_rules TO v2_routing;
GRANT UPDATE(threshold,threshold_variable,continue_after_pause,minutes_before_close,workflow_id,revision,schedule_id,schedule_revision,enabled,version,edited_by,edited_at)
 ON v2_workflow.alert_rules TO v2_routing;
GRANT SELECT(tenant_id,rule_id,completed_at) ON v2_workflow.alert_fires TO v2_routing;
DO $$ DECLARE rel regclass; BEGIN
 FOREACH rel IN ARRAY ARRAY['v2_workflow.alert_hours'::regclass,'v2_workflow.alert_rules'::regclass,'v2_workflow.alert_fires'::regclass] LOOP
 EXECUTE format('DROP POLICY IF EXISTS callback_admin ON %s',rel);
 EXECUTE format('CREATE POLICY callback_admin ON %s TO v2_routing USING
 (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
END $$;
