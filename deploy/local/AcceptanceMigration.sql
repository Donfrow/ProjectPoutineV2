-- Single-use installed V2 acceptance upgrade. The runner supplies BEGIN,
-- ON_ERROR_STOP and ROLLBACK or COMMIT. Rehearse before committing.
-- Leave existing 3.33 constraints, profile grants and data in place.
SET LOCAL lock_timeout='3s';
SET LOCAL statement_timeout='30s';
SET LOCAL search_path=pg_catalog;
DO $guard$
BEGIN
 IF current_database()<>'poutine_v2' OR current_user<>'v2_bootstrap'
    OR NOT EXISTS (SELECT FROM pg_class WHERE oid=to_regclass('v2_voice.callback_local_deferral_due')
       AND relowner=current_user::regrole AND relforcerowsecurity)
    OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_schema_owner'
       AND NOT (rolsuper OR rolcanlogin OR rolbypassrls)) THEN
   RAISE EXCEPTION 'Unexpected V2 acceptance baseline';
 END IF;
END $guard$;
CREATE ROLE v2_directory NOLOGIN NOINHERIT NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION;
GRANT CONNECT ON DATABASE poutine_v2 TO v2_directory;
CREATE SCHEMA v2_directory AUTHORIZATION v2_schema_owner;
SET LOCAL ROLE v2_schema_owner;

-- Existing receipts remain roots. Existing dispatch index and tenant policies stay intact.
ALTER TABLE v2_sms.receipts ADD COLUMN thread_root uuid;
        ALTER TABLE v2_sms.receipts ADD CONSTRAINT sms_thread_source
            FOREIGN KEY (tenant_id,thread_root,binding_id,sender) REFERENCES v2_sms.receipts(tenant_id,id,binding_id,sender),
            ADD CONSTRAINT sms_continuation CHECK (thread_root IS NULL OR
                (thread_root<>id AND interaction_id IS NULL AND kind='message' AND next_attempt_at='infinity'::timestamptz));
CREATE INDEX sms_conversation ON v2_sms.receipts
    (tenant_id,binding_id,sender,accepted_at DESC,id DESC) WHERE kind='message' AND thread_root IS NULL;
CREATE INDEX sms_transcript ON v2_sms.receipts (tenant_id,thread_root,accepted_at,id);
CREATE TABLE v2_sms.conflicting_stops (
    tenant_id uuid NOT NULL, binding_id uuid NOT NULL, sender text NOT NULL,
    receipt_id uuid NOT NULL,
    PRIMARY KEY(tenant_id,binding_id,sender),
    FOREIGN KEY(tenant_id,binding_id) REFERENCES v2_sms.bindings(tenant_id,id),
    FOREIGN KEY(tenant_id,receipt_id) REFERENCES v2_sms.receipt_conflicts(tenant_id,receipt_id)
);
ALTER TABLE v2_sms.conflicting_stops ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_sms.conflicting_stops FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_sms.conflicting_stops FROM PUBLIC;
CREATE POLICY tenant_scope ON v2_sms.conflicting_stops TO v2_sms
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT INSERT(thread_root) ON v2_sms.receipts TO v2_sms;
GRANT SELECT(tenant_id,binding_id,sender),INSERT ON v2_sms.conflicting_stops TO v2_sms;

-- Existing callback inserts have no booking. Never mix booking writers
-- with older dispatchers. Keep bindings closed throughout rollout.
ALTER TABLE v2_voice.workflow_bindings ADD COLUMN booking_business_zone text NOT NULL DEFAULT 'UTC';
ALTER TABLE v2_voice.workflow_bindings ADD COLUMN booking_customer_zone text;
ALTER TABLE v2_voice.callback_requests ADD COLUMN booked_for timestamptz;
ALTER TABLE v2_voice.callback_requests ADD COLUMN booking_admitted_at timestamptz;
ALTER TABLE v2_voice.callback_requests ADD COLUMN booking_cancelled_at timestamptz;
ALTER TABLE v2_voice.callback_requests ADD CONSTRAINT booking_receipt CHECK (
    (booked_for IS NULL OR (isfinite(booked_for) AND booked_for>=confirmed_at))
    AND (booking_admitted_at IS NULL OR (booked_for IS NOT NULL AND inbound_ended_at IS NOT NULL
        AND booking_admitted_at>=booked_for AND booking_cancelled_at IS NULL))
    AND (booking_cancelled_at IS NULL OR (booked_for IS NOT NULL AND booking_cancelled_at<booked_for)));
CREATE INDEX callback_bookings_due ON v2_voice.callback_requests(tenant_id,booked_for,id)
    WHERE booked_for IS NOT NULL AND booking_admitted_at IS NULL AND booking_cancelled_at IS NULL;
CREATE FUNCTION v2_voice.guard_booking_receipt() RETURNS trigger LANGUAGE plpgsql
SET search_path=pg_catalog AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        IF NEW.booking_admitted_at IS NOT NULL OR NEW.booking_cancelled_at IS NOT NULL THEN
            RAISE EXCEPTION 'booking must start pending';
        END IF;
    ELSIF OLD.booking_admitted_at IS NOT NULL OR OLD.booking_cancelled_at IS NOT NULL
        OR NEW.booked_for IS DISTINCT FROM OLD.booked_for
        OR NEW.booking_admitted_at > clock_timestamp() OR NEW.booking_cancelled_at > clock_timestamp() THEN
        RAISE EXCEPTION 'booking receipt conflict';
    END IF;
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_voice.guard_booking_receipt() FROM PUBLIC;
CREATE TRIGGER guard_booking_receipt BEFORE INSERT OR UPDATE OF booked_for,booking_admitted_at,booking_cancelled_at
    ON v2_voice.callback_requests FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_booking_receipt();
GRANT UPDATE (booking_admitted_at,booking_cancelled_at) ON v2_voice.callback_requests TO v2_routing;
-- Apply after identity, routing, voice and any installed local deferral schema.
-- Router gets only a presence predicate, never a session inventory.
CREATE FUNCTION v2_identity.position_online(wanted uuid, agent uuid, fingerprint bytea)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT wanted=nullif(current_setting('app.current_tenant',true),'')::uuid AND EXISTS(
 SELECT FROM v2_identity.sessions s JOIN v2_identity.tenants t ON t.id=s.tenant_id
 WHERE s.tenant_id=wanted AND s.user_id=agent AND t.active AND s.expires_at>statement_timestamp()
 AND (fingerprint IS NULL OR (octet_length(fingerprint)=32 AND s.token_hash=fingerprint)))
$$;
REVOKE ALL ON FUNCTION v2_identity.position_online(uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.position_online(uuid,uuid,bytea) TO v2_routing;

-- Apply callback_position_due.sql as the due table owner for 3.33 installations.
CREATE FUNCTION v2_voice.position_due(wanted uuid, task uuid, rev bigint)
RETURNS timestamptz LANGUAGE plpgsql STABLE SECURITY INVOKER SET search_path=pg_catalog AS $$
BEGIN
 IF to_regclass('v2_voice.callback_local_deferral_due') IS NULL THEN RETURN NULL; END IF;
 RETURN (SELECT due_at FROM v2_voice.callback_local_deferral_due
          WHERE tenant_id=wanted AND interaction_id=task AND revision=rev);
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.position_due(uuid,uuid,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.position_due(uuid,uuid,bigint) TO v2_routing;

CREATE INDEX position_completed ON v2_routing.outbox(tenant_id,occurred_at DESC,interaction_id)
 WHERE event_kind IN ('interaction.completed','interaction.callback_completed');
CREATE INDEX position_sessions ON v2_identity.sessions(tenant_id,user_id,expires_at);

RESET ROLE;
-- Optional 3.33 extension. Run only as the installed due table owner.
DO $due$
BEGIN
 IF to_regclass('v2_voice.callback_local_deferral_due') IS NOT NULL THEN

    CREATE POLICY position_due ON v2_voice.callback_local_deferral_due FOR SELECT TO v2_routing
        USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
    GRANT SELECT (tenant_id,interaction_id,revision,due_at) ON v2_voice.callback_local_deferral_due TO v2_routing;
 END IF;
END;
$due$;

SET LOCAL ROLE v2_schema_owner;

-- Inert callback notification schema only. Deny all access until a separate
-- worker, its policies, and conversion trigger are qualified together.
-- Operator-owned pinned bindings. Only an active published digital alert is evaluated.
CREATE TABLE v2_workflow.alert_hours (
 tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id), id uuid NOT NULL, revision bigint NOT NULL CHECK(revision>0),
 opens timestamptz NOT NULL, closes timestamptz NOT NULL, enabled boolean NOT NULL DEFAULT false,
 CHECK(isfinite(opens) AND isfinite(closes) AND opens<closes), PRIMARY KEY(tenant_id,id,revision)
);
CREATE TABLE v2_workflow.alert_rules (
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
CREATE TABLE v2_workflow.alert_watches (
 tenant_id uuid NOT NULL, task_id uuid NOT NULL, next_check timestamptz NOT NULL DEFAULT clock_timestamp(),
 lease uuid, lease_until timestamptz, CHECK((lease IS NULL)=(lease_until IS NULL)),
 PRIMARY KEY(tenant_id,task_id),
 FOREIGN KEY(tenant_id,task_id) REFERENCES v2_voice.callback_requests(tenant_id,callback_task) ON DELETE CASCADE
);
CREATE INDEX alert_watch_due ON v2_workflow.alert_watches(tenant_id,next_check,task_id);
CREATE TABLE v2_workflow.alert_thresholds (
 tenant_id uuid NOT NULL, task_id uuid NOT NULL, rule_id uuid NOT NULL, episode bigint NOT NULL CHECK(episode>=0),
 lowest integer NOT NULL CHECK(lowest BETWEEN 1 AND 10000),
 PRIMARY KEY(tenant_id,task_id,rule_id,episode),
 FOREIGN KEY(tenant_id,rule_id) REFERENCES v2_workflow.alert_rules(tenant_id,id),
 FOREIGN KEY(tenant_id,task_id) REFERENCES v2_workflow.alert_watches(tenant_id,task_id) ON DELETE CASCADE
);
CREATE TABLE v2_workflow.alert_fires (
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
 END LOOP;
END $roles$;

-- Tenant fences and lifecycle journals under the unprivileged schema owner.
CREATE TABLE v2_identity.lifecycle_deny(
 tenant_id uuid NOT NULL, user_id uuid NOT NULL,
 removed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,user_id)
);
CREATE TABLE v2_identity.lifecycle_events(
 tenant_id uuid NOT NULL, revision bigint NOT NULL CHECK(revision>0),
 actor text NOT NULL, action text NOT NULL, target uuid,
 occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,revision)
);
DO $ddl$
DECLARE n text;
BEGIN
 FOREACH n IN ARRAY ARRAY['lifecycle_events','lifecycle_deny'] LOOP
  EXECUTE format('ALTER TABLE v2_identity.%I ENABLE ROW LEVEL SECURITY',n);
  EXECUTE format('ALTER TABLE v2_identity.%I FORCE ROW LEVEL SECURITY',n);
  EXECUTE format('CREATE POLICY lifecycle_scope ON v2_identity.%I TO v2_schema_owner USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',n);
 END LOOP;
END;
$ddl$;

CREATE POLICY lifecycle_disable ON v2_identity.users FOR UPDATE TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (NOT active);

-- Defining a custom function-local GUC requires bootstrap privileges.
-- Transfer ownership in this transaction before enabling either trigger.
RESET ROLE;
CREATE FUNCTION v2_identity.fence_removed_user() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET app.current_tenant='' AS $$
BEGIN
 PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
 IF NEW.active AND EXISTS(SELECT FROM v2_identity.lifecycle_deny WHERE tenant_id=NEW.tenant_id AND user_id=NEW.id)
 THEN RAISE EXCEPTION 'workspace removed'; END IF;
 RETURN NEW;
END;
$$;
ALTER FUNCTION v2_identity.fence_removed_user() OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_identity.fence_removed_user() FROM PUBLIC;

CREATE TRIGGER fence_removed_user BEFORE INSERT OR UPDATE OF active ON v2_identity.users
 FOR EACH ROW EXECUTE FUNCTION v2_identity.fence_removed_user();

-- An admission can have passed authentication before suspension and then
-- waited behind lifecycle_step. Recheck under the same tenant lock even for
-- internal worker admissions which have no browser session.
CREATE FUNCTION v2_identity.fence_suspended_admission() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET app.current_tenant='' SET lock_timeout='2s' AS $$
BEGIN
 PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text,963634));
 IF NOT EXISTS(SELECT FROM v2_identity.tenants WHERE id=NEW.tenant_id AND active)
 THEN RAISE EXCEPTION 'routing admission unavailable'; END IF;
 RETURN NEW;
END;
$$;
ALTER FUNCTION v2_identity.fence_suspended_admission() OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_identity.fence_suspended_admission() FROM PUBLIC;

CREATE TRIGGER fence_suspended_admission BEFORE INSERT ON v2_routing.interactions
 FOR EACH ROW EXECUTE FUNCTION v2_identity.fence_suspended_admission();

-- No account can be granted by replay. Retain tombstones independently of
SET LOCAL ROLE v2_schema_owner;
-- expired-session cleanup. Resolve the current Admin inside the write fence.
CREATE FUNCTION v2_identity.remove_workspace(t uuid, fingerprint bytea, who uuid, workspace text)
 RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE actor_id uuid;
BEGIN
 IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN RETURN false; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 SELECT u.id INTO actor_id FROM v2_identity.sessions s JOIN v2_identity.users u ON u.tenant_id=s.tenant_id AND u.id=s.user_id
 JOIN v2_identity.tenants a ON a.id=s.tenant_id AND a.active WHERE s.tenant_id=t AND s.token_hash=fingerprint
 AND u.role='admin' AND u.active AND s.expires_at>clock_timestamp() FOR UPDATE OF s;
 IF actor_id IS NULL OR workspace NOT IN ('agent','reporting','quality','supervisor') THEN RETURN false; END IF;
 IF EXISTS (SELECT FROM v2_routing.interactions WHERE tenant_id=t AND assigned_agent_id=who AND state NOT IN
 ('completed','abandoned','voice_timed_out','interrupted','transferred','callback_converted','callback_completed')) THEN RETURN false; END IF;
 UPDATE v2_identity.users SET active=false WHERE tenant_id=t AND id=who AND active AND role=workspace;
 IF NOT FOUND THEN RETURN false; END IF;
 INSERT INTO v2_identity.lifecycle_deny(tenant_id,user_id) VALUES(t,who);
 -- User deactivation denies all sessions immediately. Physical cleanup
 -- remains page bounded even if this user has many browser sessions.
 DELETE FROM v2_identity.sessions WHERE tenant_id=t AND token_hash IN
 (SELECT token_hash FROM v2_identity.sessions WHERE tenant_id=t AND user_id=who
  ORDER BY expires_at,token_hash LIMIT 100);
 INSERT INTO v2_identity.lifecycle_events(tenant_id,revision,actor,action,target)
 SELECT t,coalesce(max(revision),0)+1,actor_id::text,'remove_workspace',who FROM v2_identity.lifecycle_events WHERE tenant_id=t;
 RETURN true;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.remove_workspace(uuid,bytea,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.remove_workspace(uuid,bytea,uuid,text) TO v2_identity;

-- Each successful operator action consumes exactly one revision. A suspended
-- tenant remains sealed until every stale session has been purged in pages.
CREATE FUNCTION v2_identity.lifecycle_step(t uuid, expected bigint, op text)
 RETURNS TABLE(revision_out bigint,removed integer) LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE enabled boolean; version_now bigint;
BEGIN
 IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN RETURN; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 SELECT active INTO enabled FROM v2_identity.tenants WHERE id=t FOR UPDATE;
 IF NOT FOUND THEN RETURN; END IF;
 SELECT coalesce(max(revision),0) INTO version_now FROM v2_identity.lifecycle_events WHERE tenant_id=t;
 IF expected IS DISTINCT FROM version_now THEN RETURN; END IF;
 removed:=0;
 IF op='suspend' AND enabled THEN
  IF EXISTS(SELECT FROM v2_routing.interactions WHERE tenant_id=t AND state NOT IN
  ('completed','abandoned','voice_timed_out','interrupted','transferred','callback_converted','callback_completed')) THEN RETURN; END IF;
  UPDATE v2_identity.tenants SET active=false WHERE id=t;
 ELSIF op='purge_sessions' THEN
  DELETE FROM v2_identity.sessions WHERE tenant_id=t AND token_hash IN (
   SELECT token_hash FROM v2_identity.sessions s WHERE tenant_id=t AND (NOT enabled OR expires_at<=clock_timestamp()
    OR EXISTS (SELECT FROM v2_identity.lifecycle_deny d WHERE d.tenant_id=t AND d.user_id=s.user_id))
   ORDER BY expires_at,token_hash LIMIT 100);
  GET DIAGNOSTICS removed=ROW_COUNT;
 ELSIF op='reactivate' AND NOT enabled AND NOT EXISTS(SELECT FROM v2_identity.sessions WHERE tenant_id=t) THEN
  UPDATE v2_identity.tenants SET active=true WHERE id=t;
 ELSE RETURN;
 END IF;
 revision_out:=version_now+1;
 INSERT INTO v2_identity.lifecycle_events(tenant_id,revision,actor,action) VALUES(t,revision_out,'local-operator',op);
 RETURN NEXT;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.lifecycle_step(uuid,bigint,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.lifecycle_step(uuid,bigint,text) TO v2_operator;

-- Isolated directory role. Login is provisioned separately.
CREATE TABLE v2_directory.books (
 tenant_id uuid NOT NULL, id uuid NOT NULL DEFAULT gen_random_uuid(),
 kind text NOT NULL CHECK(kind IN ('table','directory')),
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 creator uuid NOT NULL, PRIMARY KEY(tenant_id,id),
 FOREIGN KEY(tenant_id,creator) REFERENCES v2_identity.users(tenant_id,id)
);
CREATE UNIQUE INDEX unique_book ON v2_directory.books(tenant_id,kind,lower(name));

CREATE TABLE v2_directory.access (
 tenant_id uuid NOT NULL, book uuid NOT NULL, person uuid NOT NULL,
 segment text NOT NULL, editable boolean NOT NULL, revision bigint NOT NULL DEFAULT 1,
 PRIMARY KEY(tenant_id,book,person),
 FOREIGN KEY(tenant_id,person) REFERENCES v2_identity.users(tenant_id,id),
 FOREIGN KEY(tenant_id,book) REFERENCES v2_directory.books(tenant_id,id)
);
ALTER TABLE v2_directory.access ADD COLUMN revoked boolean NOT NULL DEFAULT false;

-- Fixed plain columns for the local workflow directory. Typed storage makes
-- canonical phone lookup and uniqueness independent of JSON representation.
CREATE TABLE v2_directory.data_rows (
 tenant_id uuid NOT NULL, id uuid NOT NULL DEFAULT gen_random_uuid(),
 book uuid NOT NULL, phone text NOT NULL CHECK(phone ~ '^[0-9]{1,32}$'),
 segment text NOT NULL CHECK(length(segment) BETWEEN 1 AND 80),
 units integer NOT NULL, active boolean NOT NULL,
 note text NOT NULL CHECK(length(note)<=300), revision bigint NOT NULL DEFAULT 1,
 PRIMARY KEY(tenant_id,id), UNIQUE(tenant_id,book,phone),
 FOREIGN KEY(tenant_id,book) REFERENCES v2_directory.books(tenant_id,id)
);

CREATE TABLE v2_directory.contacts (
 tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id), id uuid NOT NULL DEFAULT gen_random_uuid(),
 scope text NOT NULL, person uuid, book uuid, revision bigint NOT NULL DEFAULT 1,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 company text NOT NULL CHECK(length(company)<=80),
 phone text NOT NULL CHECK(phone ~ '^[+]?[0-9]{1,32}$'),
 note text NOT NULL CHECK(length(note)<=300),
 PRIMARY KEY(tenant_id,id),
 CHECK((scope='personal' AND person IS NOT NULL AND book IS NULL)
    OR (scope='shared' AND person IS NULL AND book IS NULL)
    OR (scope='directory' AND person IS NULL AND book IS NOT NULL)),
 FOREIGN KEY(tenant_id,book) REFERENCES v2_directory.books(tenant_id,id),
 FOREIGN KEY(tenant_id,person) REFERENCES v2_identity.users(tenant_id,id)
);
CREATE INDEX scope_lookup ON v2_directory.contacts(tenant_id,scope,person,book,lower(name),id);

DO $ddl$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['books','access','data_rows','contacts'] LOOP
 EXECUTE format('ALTER TABLE v2_directory.%I ENABLE ROW LEVEL SECURITY',rel);
 EXECUTE format('ALTER TABLE v2_directory.%I FORCE ROW LEVEL SECURITY',rel);
 EXECUTE format('CREATE POLICY scoped ON v2_directory.%I TO v2_directory USING
   (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
END;
$ddl$;
REVOKE ALL ON SCHEMA v2_directory FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_directory TO v2_directory;
GRANT SELECT, INSERT, UPDATE, DELETE ON v2_directory.data_rows,v2_directory.contacts,v2_directory.access TO v2_directory;
GRANT SELECT, INSERT, DELETE ON v2_directory.books TO v2_directory;
GRANT USAGE ON SCHEMA v2_identity TO v2_directory;
GRANT SELECT(id,active) ON v2_identity.tenants TO v2_directory;
GRANT SELECT(tenant_id,id,role,active) ON v2_identity.users TO v2_directory;

CREATE POLICY directory_users ON v2_identity.users FOR SELECT TO v2_directory
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

RESET ROLE;
