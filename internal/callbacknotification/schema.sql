-- Optional V2 local migration. Install after voice, position and any local deferral tables.
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='v2_callback_alert') THEN
   CREATE ROLE v2_callback_alert NOLOGIN NOINHERIT;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='v2_callback_alert' AND
     (rolcanlogin OR rolsuper OR rolbypassrls OR rolinherit OR rolcreaterole OR rolcreatedb)) THEN
   RAISE EXCEPTION 'Unexpected local alert role';
 END IF;
END $$;
GRANT USAGE ON SCHEMA v2_voice,v2_workflow,v2_routing TO v2_callback_alert;

-- Operator-owned pinned bindings. Only an active published digital alert is evaluated.
CREATE TABLE IF NOT EXISTS v2_workflow.alert_hours (
 tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id), id uuid NOT NULL, revision bigint NOT NULL CHECK(revision>0),
 opens timestamptz NOT NULL, closes timestamptz NOT NULL, enabled boolean NOT NULL DEFAULT false,
 CHECK(isfinite(opens) AND isfinite(closes) AND opens<closes), PRIMARY KEY(tenant_id,id,revision)
);
CREATE TABLE IF NOT EXISTS v2_workflow.alert_rules (
 tenant_id uuid NOT NULL, binding uuid NOT NULL, id uuid NOT NULL DEFAULT gen_random_uuid(),
 trigger_kind text NOT NULL CHECK(trigger_kind IN ('position','estimated_wait')),
 threshold integer NOT NULL CHECK(threshold BETWEEN 1 AND CASE trigger_kind WHEN 'position' THEN 10000 ELSE 1440 END),
 threshold_variable text CHECK(threshold_variable ~ '^[A-Za-z][A-Za-z0-9_.-]{0,63}$' AND threshold_variable !~ '^(system[._]|schedule\.)'),
 continue_after_pause boolean NOT NULL DEFAULT false,
 minutes_before_close integer NOT NULL DEFAULT 0 CHECK(minutes_before_close BETWEEN 0 AND 1440),
 workflow_id uuid NOT NULL, revision bigint NOT NULL, schedule_id uuid NOT NULL, schedule_revision bigint NOT NULL,
 enabled boolean NOT NULL DEFAULT false,
 PRIMARY KEY(tenant_id,id), UNIQUE(tenant_id,binding,trigger_kind),
 FOREIGN KEY(tenant_id,binding) REFERENCES v2_voice.workflow_bindings(tenant_id,binding),
 FOREIGN KEY(tenant_id,workflow_id,revision) REFERENCES v2_workflow.publications(tenant_id,workflow_id,number),
 FOREIGN KEY(tenant_id,schedule_id,schedule_revision) REFERENCES v2_workflow.alert_hours(tenant_id,id,revision)
);
CREATE TABLE IF NOT EXISTS v2_workflow.alert_watches (
 tenant_id uuid NOT NULL, task_id uuid NOT NULL, next_check timestamptz NOT NULL DEFAULT clock_timestamp(),
 lease uuid, lease_until timestamptz, CHECK((lease IS NULL)=(lease_until IS NULL)),
 PRIMARY KEY(tenant_id,task_id),
 FOREIGN KEY(tenant_id,task_id) REFERENCES v2_voice.callback_requests(tenant_id,callback_task) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS alert_watch_due ON v2_workflow.alert_watches(tenant_id,next_check,task_id);
CREATE TABLE IF NOT EXISTS v2_workflow.alert_thresholds (
 tenant_id uuid NOT NULL, task_id uuid NOT NULL, rule_id uuid NOT NULL, episode bigint NOT NULL CHECK(episode>=0),
 lowest integer NOT NULL CHECK(lowest BETWEEN 1 AND 10000),
 PRIMARY KEY(tenant_id,task_id,rule_id,episode),
 FOREIGN KEY(tenant_id,rule_id) REFERENCES v2_workflow.alert_rules(tenant_id,id),
 FOREIGN KEY(tenant_id,task_id) REFERENCES v2_workflow.alert_watches(tenant_id,task_id) ON DELETE CASCADE
);
GRANT INSERT, UPDATE(lowest) ON v2_workflow.alert_thresholds TO v2_callback_alert;
CREATE TABLE IF NOT EXISTS v2_workflow.alert_fires (
 tenant_id uuid NOT NULL, task_id uuid NOT NULL, rule_id uuid NOT NULL, episode bigint NOT NULL CHECK(episode>=0),
 threshold integer NOT NULL CHECK(threshold>0), intent text NOT NULL CHECK(intent ~ '^[0-9a-f]{64}$'),
 waiting_revision bigint NOT NULL, fired_at timestamptz NOT NULL DEFAULT clock_timestamp(), completed_at timestamptz,
 PRIMARY KEY(tenant_id,task_id,rule_id,episode,threshold), UNIQUE(tenant_id,intent),
 FOREIGN KEY(tenant_id,rule_id) REFERENCES v2_workflow.alert_rules(tenant_id,id),
 FOREIGN KEY(tenant_id,task_id) REFERENCES v2_voice.callback_requests(tenant_id,callback_task)
);
DO $roles$
DECLARE rel regclass;
BEGIN
 FOREACH rel IN ARRAY ARRAY['v2_workflow.alert_hours'::regclass,'v2_workflow.alert_rules'::regclass,
   'v2_workflow.alert_watches'::regclass,'v2_workflow.alert_fires'::regclass,'v2_workflow.alert_thresholds'::regclass] LOOP
   EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',rel);
   EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',rel);
   EXECUTE format('REVOKE ALL ON %s FROM PUBLIC',rel);
   EXECUTE format('GRANT SELECT ON %s TO v2_callback_alert',rel);
 END LOOP;
 FOREACH rel IN ARRAY ARRAY['v2_workflow.alert_hours'::regclass,'v2_workflow.alert_rules'::regclass,
   'v2_workflow.alert_watches'::regclass,'v2_workflow.alert_fires'::regclass,'v2_workflow.alert_thresholds'::regclass,
   'v2_voice.callback_requests'::regclass,'v2_voice.bindings'::regclass,'v2_routing.interactions'::regclass,
   'v2_workflow.revisions'::regclass,'v2_workflow.workflows'::regclass,
   to_regclass('v2_voice.callback_local_deferral_episodes'),to_regclass('v2_voice.callback_local_deferral_transitions')] LOOP
   IF rel IS NULL THEN CONTINUE; END IF;
   EXECUTE format('DROP POLICY IF EXISTS alert_scope ON %s',rel);
   EXECUTE format('CREATE POLICY alert_scope ON %s TO v2_callback_alert
     USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
 IF to_regclass('v2_voice.callback_local_deferral_episodes') IS NOT NULL THEN
   GRANT SELECT (tenant_id,interaction_id,source_kind,attempt_id,deferred_revision,due_at) ON v2_voice.callback_local_deferral_episodes TO v2_callback_alert;
   GRANT SELECT (tenant_id,interaction_id,action,deferred_revision,due_at,occurred_at) ON v2_voice.callback_local_deferral_transitions TO v2_callback_alert;
 END IF;
END $roles$;

GRANT SELECT(tenant_id,id,callback_task,binding,queue_id,inbound_ended_at,variables_saved,booked_for,booking_admitted_at,booking_cancelled_at)
 ON v2_voice.callback_requests TO v2_callback_alert;
GRANT SELECT(tenant_id,generation,queue_id,enabled,local_callback_offers) ON v2_voice.bindings TO v2_callback_alert;
GRANT SELECT(tenant_id,id,queue_id,state,revision) ON v2_routing.interactions TO v2_callback_alert;
GRANT SELECT(tenant_id,id,channel,role,active) ON v2_workflow.workflows TO v2_callback_alert;
GRANT SELECT(tenant_id,workflow_id,number,snapshot,digest) ON v2_workflow.revisions TO v2_callback_alert;
GRANT UPDATE(next_check,lease,lease_until),DELETE ON v2_workflow.alert_watches TO v2_callback_alert;
GRANT INSERT(tenant_id,task_id,rule_id,episode,threshold,intent,waiting_revision),UPDATE(completed_at)
 ON v2_workflow.alert_fires TO v2_callback_alert;
DROP POLICY IF EXISTS alert_vars ON v2_workflow.callback_variables;
CREATE POLICY alert_vars ON v2_workflow.callback_variables TO v2_callback_alert
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND EXISTS
 (SELECT FROM v2_workflow.alert_watches w WHERE w.tenant_id=callback_variables.tenant_id AND w.task_id=callback_variables.task_id));
GRANT SELECT(tenant_id,task_id,variables),UPDATE(variables) ON v2_workflow.callback_variables TO v2_callback_alert;

-- A new conversion enrolls atomically. No watches are inferred from prior historical rows.
GRANT SELECT(tenant_id,binding,enabled) ON v2_workflow.alert_rules TO v2_routing;
GRANT INSERT(tenant_id,task_id,next_check) ON v2_workflow.alert_watches TO v2_routing;
DROP POLICY IF EXISTS alert_enrollment ON v2_workflow.alert_rules;
CREATE POLICY alert_enrollment ON v2_workflow.alert_rules FOR SELECT TO v2_routing
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS alert_enrollment ON v2_workflow.alert_watches;
CREATE POLICY alert_enrollment ON v2_workflow.alert_watches FOR INSERT TO v2_routing
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE OR REPLACE FUNCTION v2_workflow.watch_callback() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF EXISTS(SELECT FROM v2_workflow.alert_rules r WHERE (r.tenant_id,r.binding)=(NEW.tenant_id,NEW.binding) AND r.enabled) THEN
   INSERT INTO v2_workflow.alert_watches(tenant_id,task_id,next_check)
   VALUES(NEW.tenant_id,NEW.callback_task,coalesce(NEW.booked_for,clock_timestamp()));
 END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_workflow.watch_callback() FROM PUBLIC;
DROP TRIGGER IF EXISTS watch_callback ON v2_voice.callback_requests;
CREATE TRIGGER watch_callback AFTER INSERT ON v2_voice.callback_requests FOR EACH ROW EXECUTE FUNCTION v2_workflow.watch_callback();

-- Lock the exact approval rows without giving the worker write access to
-- workflow publications or hours. A concurrent edit aborts a stale snapshot.
CREATE OR REPLACE FUNCTION v2_workflow.lock_alert_policy(t uuid, rule uuid, flow uuid, version bigint,
 schedule uuid, hours_version bigint, expected_digest text, generation uuid)
RETURNS boolean LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT true FROM v2_workflow.alert_rules r
 JOIN v2_workflow.workflows w ON (w.tenant_id,w.id,w.active)=(r.tenant_id,r.workflow_id,r.revision)
 JOIN v2_workflow.revisions v ON (v.tenant_id,v.workflow_id,v.number)=(w.tenant_id,w.id,w.active)
 JOIN v2_workflow.alert_hours h ON (h.tenant_id,h.id,h.revision)=(r.tenant_id,r.schedule_id,r.schedule_revision)
 WHERE t=nullif(current_setting('app.current_tenant',true),'')::uuid
 AND (r.tenant_id,r.id,r.workflow_id,r.revision,r.schedule_id,r.schedule_revision,r.binding)=
     (t,rule,flow,version,schedule,hours_version,generation)
 AND r.enabled AND h.enabled AND w.channel='digital' AND w.role='callbackAlert' AND v.digest=expected_digest
 AND clock_timestamp()>=h.opens AND clock_timestamp()<h.closes-make_interval(mins=>r.minutes_before_close)
 FOR SHARE OF r,h,w,v
$$;
REVOKE ALL ON FUNCTION v2_workflow.lock_alert_policy(uuid,uuid,uuid,bigint,uuid,bigint,text,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.lock_alert_policy(uuid,uuid,uuid,bigint,uuid,bigint,text,uuid) TO v2_callback_alert;
