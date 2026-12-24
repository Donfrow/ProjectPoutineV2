-- Apply transactionally after CallbackAlerts.sql. Operator-managed defaults.
CREATE ROLE v2_callback_variable_lifecycle NOLOGIN NOINHERIT;
GRANT USAGE,CREATE ON SCHEMA v2_workflow TO v2_callback_variable_lifecycle;
CREATE TABLE v2_workflow.callback_variable_policy (
 tenant_id uuid PRIMARY KEY REFERENCES v2_identity.tenants(id) ON DELETE CASCADE,
 retention_days integer NOT NULL DEFAULT 14 CHECK(retention_days BETWEEN 1 AND 365),
 position_threshold integer NOT NULL DEFAULT 3 CHECK(position_threshold BETWEEN 1 AND 10000),
 wait_minutes integer NOT NULL DEFAULT 15 CHECK(wait_minutes BETWEEN 1 AND 1440)
);
REVOKE ALL ON v2_workflow.callback_variable_policy FROM PUBLIC;
GRANT SELECT ON v2_workflow.callback_variable_policy TO v2_callback_variable_lifecycle;
ALTER TABLE v2_workflow.callback_variables
 ADD COLUMN remembered_position integer NOT NULL DEFAULT 3,
 ADD COLUMN remembered_wait integer NOT NULL DEFAULT 15,
 ADD COLUMN defaults_source text NOT NULL DEFAULT 'builtin';
ALTER TABLE v2_workflow.alert_rules
 ADD COLUMN use_defaults boolean NOT NULL DEFAULT false,
 ADD COLUMN workflow_variable text CHECK(workflow_variable ~ '^[A-Za-z][A-Za-z0-9_.-]{0,63}$' AND workflow_variable !~ '^(system[._]|schedule[.])'),
 ADD COLUMN workflow_threshold integer CHECK(workflow_threshold BETWEEN 1 AND CASE trigger_kind WHEN 'position' THEN 10000 ELSE 1440 END),
 ADD COLUMN campaign_threshold integer CHECK(campaign_threshold BETWEEN 1 AND CASE trigger_kind WHEN 'position' THEN 10000 ELSE 1440 END);
GRANT UPDATE(use_defaults,workflow_variable,workflow_threshold,campaign_threshold) ON v2_workflow.alert_rules TO v2_routing;
GRANT SELECT(attempt_count,scheduled_seconds,binding,queue_id) ON v2_voice.callback_local_deferral_episodes TO v2_callback_alert;
GRANT SELECT(tenant_id,queue_id,binding,max_customer_attempts) ON v2_voice.callback_local_deferral_policy TO v2_callback_alert;
CREATE POLICY alert_scope ON v2_voice.callback_local_deferral_policy FOR SELECT TO v2_callback_alert
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_variable_lifecycle;
GRANT SELECT(tenant_id,interaction_id,revision,reason_id,reason_kind,reason_label)
 ON v2_routing.callback_pauses TO v2_callback_variable_lifecycle;
CREATE POLICY alert_scope ON v2_routing.callback_pauses FOR SELECT TO v2_callback_variable_lifecycle
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT SELECT(remembered_position,remembered_wait,defaults_source) ON v2_workflow.callback_variables TO v2_callback_alert;
CREATE INDEX callback_variable_age ON v2_workflow.callback_variables(created_at);
GRANT SELECT(tenant_id,task_id,created_at),DELETE,UPDATE(created_at) ON v2_workflow.callback_variables TO v2_callback_variable_lifecycle;
GRANT SELECT(tenant_id,task_id),DELETE,UPDATE(next_check,lease,lease_until) ON v2_workflow.alert_watches TO v2_callback_variable_lifecycle;
CREATE POLICY callback_lifecycle ON v2_workflow.callback_variables TO v2_callback_variable_lifecycle USING(true);
CREATE POLICY callback_lifecycle ON v2_workflow.alert_watches TO v2_callback_variable_lifecycle USING(true);

-- Redact before the worker can filter, sort or inspect private pause data.
CREATE VIEW v2_workflow.callback_alert_reasons WITH (security_barrier=true) AS
 SELECT p.tenant_id,p.interaction_id,p.revision,p.reason_id,p.reason_kind,
   CASE WHEN p.reason_kind IN ('registry','system') THEN p.reason_label ELSE '' END AS reason_label
 FROM v2_routing.callback_pauses p
 JOIN v2_workflow.alert_watches w ON (w.tenant_id,w.task_id)=(p.tenant_id,p.interaction_id)
 WHERE p.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid;
ALTER VIEW v2_workflow.callback_alert_reasons OWNER TO v2_callback_variable_lifecycle;
REVOKE ALL ON v2_workflow.callback_alert_reasons FROM PUBLIC;
GRANT SELECT ON v2_workflow.callback_alert_reasons TO v2_callback_alert;

CREATE FUNCTION v2_workflow.protect_callback_variables() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE k text; v jsonb; p integer; w integer;
BEGIN
 IF TG_OP='INSERT' THEN
   BEGIN
     SELECT position_threshold,wait_minutes INTO p,w FROM v2_workflow.callback_variable_policy WHERE tenant_id=NEW.tenant_id;
   EXCEPTION WHEN OTHERS THEN
     RAISE WARNING 'ERROR callback_threshold_read_failed tenant=%',NEW.tenant_id;
   END;
   NEW.remembered_position:=coalesce(p,3);
   NEW.remembered_wait:=coalesce(w,15);
   NEW.defaults_source:=CASE WHEN p IS NULL THEN 'builtin' ELSE 'tenant' END;
 ELSE
   FOR k,v IN SELECT * FROM jsonb_each(OLD.variables) WHERE jsonb_typeof(value)='object' LOOP
     NEW.variables:=jsonb_set(NEW.variables,ARRAY[k],v);
   END LOOP;
 END IF;
 FOR k,v IN SELECT * FROM jsonb_each(NEW.variables) LOOP
   IF k !~ '^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$' OR k ~ '^(system[._]|schedule[.])' THEN
     RAISE EXCEPTION 'invalid callback variable name';
   END IF;
   IF jsonb_typeof(v)='object' AND v->'secure'='true'::jsonb AND jsonb_typeof(v->'kind')='string'
      AND v->>'kind' ~ '^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$' THEN
     NEW.variables:=jsonb_set(NEW.variables,ARRAY[k],jsonb_build_object('secure',true,'kind',v->>'kind'));
   ELSIF jsonb_typeof(v) NOT IN ('boolean','number','string') THEN
     RAISE EXCEPTION 'invalid callback variable value';
   END IF;
 END LOOP;
 RETURN NEW;
END $$;
ALTER FUNCTION v2_workflow.protect_callback_variables() OWNER TO v2_callback_variable_lifecycle;
REVOKE ALL ON FUNCTION v2_workflow.protect_callback_variables() FROM PUBLIC;
CREATE TRIGGER protect_callback_variables BEFORE INSERT OR UPDATE OF variables ON v2_workflow.callback_variables
 FOR EACH ROW EXECUTE FUNCTION v2_workflow.protect_callback_variables();

CREATE FUNCTION v2_workflow.callback_transition() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE task uuid;
BEGIN
 IF TG_TABLE_NAME='interactions' THEN
   task:=NEW.id;
   IF NEW.state IN ('callback_deferred','callback_waiting') THEN
     UPDATE v2_workflow.alert_watches SET lease=NULL,lease_until=NULL,
       next_check=CASE WHEN NEW.state='callback_deferred' THEN 'infinity'::timestamptz ELSE clock_timestamp() END
       WHERE (tenant_id,task_id)=(NEW.tenant_id,task);
     RETURN NULL;
   END IF;
 ELSE
   task:=NEW.callback_task;
 END IF;
 DELETE FROM v2_workflow.alert_watches WHERE (tenant_id,task_id)=(NEW.tenant_id,task);
 DELETE FROM v2_workflow.callback_variables WHERE (tenant_id,task_id)=(NEW.tenant_id,task);
 RETURN NULL;
END $$;
ALTER FUNCTION v2_workflow.callback_transition() OWNER TO v2_callback_variable_lifecycle;
REVOKE ALL ON FUNCTION v2_workflow.callback_transition() FROM PUBLIC;
CREATE TRIGGER callback_transition AFTER UPDATE OF state ON v2_routing.interactions FOR EACH ROW
 WHEN (OLD.state IS DISTINCT FROM NEW.state AND NEW.work_kind='callback' AND
 NEW.state IN ('callback_deferred','callback_waiting','callback_completed','callback_cancelled',
               'callback_abandoned','callback_exhausted','callback_platform_exhausted'))
 EXECUTE FUNCTION v2_workflow.callback_transition();
CREATE TRIGGER callback_cancelled AFTER UPDATE OF booking_cancelled_at,variables_saved ON v2_voice.callback_requests
 FOR EACH ROW WHEN (NEW.booking_cancelled_at IS NOT NULL OR NOT NEW.variables_saved)
 EXECUTE FUNCTION v2_workflow.callback_transition();

-- No tenant or task arguments and no customer payloads returned. Skip active writers.
CREATE FUNCTION v2_workflow.expire_callback_variables() RETURNS integer
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 WITH expired AS MATERIALIZED (
   SELECT v.tenant_id,v.task_id FROM v2_workflow.callback_variables v
   LEFT JOIN v2_workflow.callback_variable_policy p ON p.tenant_id=v.tenant_id
   WHERE v.created_at<statement_timestamp()-interval '1 day'
     AND v.created_at<statement_timestamp()-coalesce(p.retention_days,14)*interval '1 day'
   ORDER BY v.created_at LIMIT 128 FOR UPDATE OF v SKIP LOCKED
 ), watches AS (
   DELETE FROM v2_workflow.alert_watches w USING expired e WHERE (w.tenant_id,w.task_id)=(e.tenant_id,e.task_id)
 ), removed AS (
   DELETE FROM v2_workflow.callback_variables v USING expired e WHERE (v.tenant_id,v.task_id)=(e.tenant_id,e.task_id) RETURNING 1
 ) SELECT count(*)::integer FROM removed
$$;
ALTER FUNCTION v2_workflow.expire_callback_variables() OWNER TO v2_callback_variable_lifecycle;
REVOKE ALL ON FUNCTION v2_workflow.expire_callback_variables() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.expire_callback_variables() TO v2_routing;
REVOKE CREATE ON SCHEMA v2_workflow FROM v2_callback_variable_lifecycle;

-- Operator-only tenant erasure. No application principal may target another tenant.
CREATE FUNCTION v2_workflow.purge_callback_variables(t uuid) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE n bigint;
BEGIN
 DELETE FROM v2_workflow.alert_watches WHERE tenant_id=t;
 DELETE FROM v2_workflow.callback_variables WHERE tenant_id=t;
 GET DIAGNOSTICS n=ROW_COUNT;
 RETURN n;
END $$;
ALTER FUNCTION v2_workflow.purge_callback_variables(uuid) OWNER TO v2_callback_variable_lifecycle;
REVOKE ALL ON FUNCTION v2_workflow.purge_callback_variables(uuid) FROM PUBLIC;

-- Lock the same published digital revision and initiator hours selected from
-- the locked task's reference variable. Never follow cross-tenant references.
CREATE FUNCTION v2_workflow.lock_alert_reference(t uuid,task uuid,rule uuid,flow uuid,rev bigint,
 schedule uuid,hours_version bigint,expected_digest text,generation uuid) RETURNS boolean
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 SELECT true FROM v2_workflow.alert_rules r
 JOIN v2_workflow.callback_variables cv ON (cv.tenant_id,cv.task_id)=(r.tenant_id,task)
 JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding)=(r.tenant_id,task,r.binding)
 JOIN v2_workflow.workflows w ON (w.tenant_id,w.id,w.active)=(r.tenant_id,flow,rev)
 JOIN v2_workflow.revisions v ON (v.tenant_id,v.workflow_id,v.number)=(w.tenant_id,w.id,w.active)
 JOIN v2_workflow.alert_hours h ON (h.tenant_id,h.id,h.revision)=(r.tenant_id,r.schedule_id,r.schedule_revision)
 WHERE t=nullif(current_setting('app.current_tenant',true),'')::uuid
 AND (r.tenant_id,r.id,r.schedule_id,r.schedule_revision,r.binding)=(t,rule,schedule,hours_version,generation)
 AND cv.variables->>r.workflow_variable=flow::text
 AND r.enabled AND h.enabled AND w.channel='digital' AND w.role='callbackAlert' AND v.digest=expected_digest
 AND clock_timestamp()>=h.opens AND clock_timestamp()<h.closes-make_interval(mins=>r.minutes_before_close)
 FOR SHARE OF r,h,w,v
$$;
REVOKE ALL ON FUNCTION v2_workflow.lock_alert_reference(uuid,uuid,uuid,uuid,bigint,uuid,bigint,text,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.lock_alert_reference(uuid,uuid,uuid,uuid,bigint,uuid,bigint,text,uuid) TO v2_callback_alert;
