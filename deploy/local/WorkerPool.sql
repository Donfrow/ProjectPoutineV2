-- BWP-1/2. Run as bootstrap after History. Only the controlled local
-- receiver is installed. No destination URLs, transcripts or credentials.
BEGIN;
SET LOCAL search_path=pg_catalog;
DO $$
BEGIN
 IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='v2_worker_pool') THEN
  CREATE ROLE v2_worker_pool LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION;
 END IF;
 IF NOT EXISTS (SELECT FROM pg_roles r WHERE rolname='v2_worker_pool' AND rolcanlogin
     AND NOT (rolsuper OR rolinherit OR rolcreatedb OR rolcreaterole OR rolbypassrls OR rolreplication)
     AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid))) THEN
  RAISE EXCEPTION 'Unsafe wrap-up worker login';
 END IF;
 EXECUTE format('GRANT CONNECT ON DATABASE %I TO v2_worker_pool',current_database());
END;
$$;
CREATE SCHEMA IF NOT EXISTS v2_worker AUTHORIZATION v2_schema_owner;
SET LOCAL ROLE v2_schema_owner;
REVOKE ALL ON SCHEMA v2_worker FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_worker TO v2_worker_pool;

-- Owner-provided read-only completion projection. Late events remain visible
-- because there is no advancing high-water mark that can skip earlier rows.
CREATE INDEX IF NOT EXISTS wrapup_completion_events ON v2_history.events(tenant_id,received_at,event_id)
 WHERE kind IN ('interaction.completed','interaction.callback_completed');
DROP POLICY IF EXISTS wrapup_reader ON v2_history.events;
CREATE POLICY wrapup_reader ON v2_history.events FOR SELECT TO v2_schema_owner
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
 AND kind IN ('interaction.completed','interaction.callback_completed'));
CREATE OR REPLACE VIEW v2_history.wrapup_events WITH(security_barrier=true) AS
 SELECT tenant_id,event_id,interaction_id,kind,received_at
 FROM v2_history.events WHERE tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
 AND kind IN ('interaction.completed','interaction.callback_completed');
REVOKE ALL ON v2_history.wrapup_events FROM PUBLIC;

CREATE TABLE IF NOT EXISTS v2_worker.jobs(
 tenant_id uuid NOT NULL, id uuid NOT NULL, interaction_id uuid NOT NULL,
 kind text NOT NULL CHECK(kind IN ('interaction.completed','interaction.callback_completed')),
 state text NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','retry','processing','done','failed')),
 attempts integer NOT NULL DEFAULT 0 CHECK(attempts>=0),
 cycle integer NOT NULL DEFAULT 0 CHECK(cycle BETWEEN 0 AND 5),
 revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
 due_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 reason text NOT NULL DEFAULT '' CHECK(reason IN ('','lease_expired','unconfirmed','rejected')),
 PRIMARY KEY(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS worker_due ON v2_worker.jobs(tenant_id,due_at,id)
 WHERE state IN ('queued','processing','retry');
CREATE INDEX IF NOT EXISTS worker_inspection ON v2_worker.jobs(tenant_id,updated_at DESC,id);
CREATE TABLE IF NOT EXISTS v2_worker.attempts(
 tenant_id uuid NOT NULL,id uuid NOT NULL,attempt integer NOT NULL,
 started_at timestamptz NOT NULL DEFAULT clock_timestamp(),ended_at timestamptz,
 result text NOT NULL DEFAULT 'processing' CHECK(result IN ('processing','done','unconfirmed','rejected','lease_expired')),
 PRIMARY KEY(tenant_id,id,attempt),
 FOREIGN KEY(tenant_id,id) REFERENCES v2_worker.jobs ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS v2_worker.receipts(
 tenant_id uuid NOT NULL,id uuid NOT NULL,key_digest bytea NOT NULL CHECK(octet_length(key_digest)=32),
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,id),UNIQUE(tenant_id,key_digest),
 FOREIGN KEY(tenant_id,id) REFERENCES v2_worker.jobs ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS v2_worker.replays(
 tenant_id uuid NOT NULL,id uuid NOT NULL,revision bigint NOT NULL,actor uuid NOT NULL,
 replayed_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(tenant_id,id,revision),
 FOREIGN KEY(tenant_id,id) REFERENCES v2_worker.jobs ON DELETE CASCADE
);
DO $$
DECLARE tab text;
BEGIN
 FOREACH tab IN ARRAY ARRAY['jobs','attempts','receipts','replays'] LOOP
  EXECUTE format('ALTER TABLE v2_worker.%I ENABLE ROW LEVEL SECURITY',tab);
  EXECUTE format('ALTER TABLE v2_worker.%I FORCE ROW LEVEL SECURITY',tab);
  EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_worker.%I',tab);
  EXECUTE format('CREATE POLICY tenant_scope ON v2_worker.%I TO v2_schema_owner USING
      (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',tab);
 END LOOP;
END;
$$;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_worker FROM PUBLIC, v2_worker_pool;

CREATE OR REPLACE FUNCTION v2_worker.tenants(cursor_id uuid)
 RETURNS SETOF uuid LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT id FROM v2_identity.tenants WHERE active AND (cursor_id IS NULL OR id>cursor_id) ORDER BY id LIMIT 32
$$;

-- The shared lock orders worker writes with suspension and purge.
CREATE OR REPLACE FUNCTION v2_worker.current_tenant()
 RETURNS uuid LANGUAGE sql VOLATILE SET search_path=pg_catalog AS $$
 SELECT id FROM v2_identity.tenants WHERE active AND id=nullif(current_setting('app.current_tenant',true),'')::uuid FOR SHARE
$$;

CREATE OR REPLACE FUNCTION v2_worker.stage() RETURNS void
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE t uuid:=v2_worker.current_tenant();
BEGIN
 INSERT INTO v2_worker.jobs(tenant_id,id,interaction_id,kind)
 SELECT t,e.event_id,e.interaction_id,e.kind FROM v2_history.wrapup_events e
 WHERE e.tenant_id=t AND NOT EXISTS(SELECT FROM v2_worker.jobs j WHERE j.tenant_id=t AND j.id=e.event_id)
 ORDER BY e.received_at,e.event_id LIMIT 64 ON CONFLICT(tenant_id,id) DO NOTHING;
END;
$$;

-- due_at is the next eligible instant for queued/retry and the lease expiry
-- for processing. Attempt numbers are never reused, even after manual replay.
CREATE OR REPLACE FUNCTION v2_worker.claim(batch integer) RETURNS TABLE(job_id uuid,attempt integer)
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE t uuid:=v2_worker.current_tenant(); j v2_worker.jobs%ROWTYPE;
BEGIN
 IF batch IS NULL OR batch NOT BETWEEN 1 AND 8 THEN RAISE EXCEPTION 'Invalid batch'; END IF;
 FOR j IN SELECT * FROM v2_worker.jobs WHERE tenant_id=t
     AND state IN ('queued','processing','retry') AND due_at<=statement_timestamp()
     ORDER BY due_at,id LIMIT batch FOR UPDATE SKIP LOCKED LOOP
  IF j.state='processing' THEN
   UPDATE v2_worker.attempts a SET ended_at=clock_timestamp(),result='lease_expired'
    WHERE a.tenant_id=t AND a.id=j.id AND a.attempt=j.attempts;
   IF j.cycle>=5 THEN
    UPDATE v2_worker.jobs SET state='failed',reason='lease_expired',updated_at=clock_timestamp(),revision=revision+1
     WHERE tenant_id=t AND id=j.id;
    CONTINUE;
   END IF;
  END IF;
  UPDATE v2_worker.jobs SET state='processing',attempts=attempts+1,cycle=cycle+1,reason='',
   due_at=clock_timestamp()+interval '2 minutes',updated_at=clock_timestamp(),revision=revision+1
   WHERE tenant_id=t AND id=j.id;
  INSERT INTO v2_worker.attempts(tenant_id,id,attempt) VALUES(t,j.id,j.attempts+1);
  job_id:=j.id; attempt:=j.attempts+1; RETURN NEXT;
 END LOOP;
END;
$$;

-- Separate commit from settle. A dropped reply after receive has the same
-- idempotency key on redelivery, including after the application is replaced.
CREATE OR REPLACE FUNCTION v2_worker.receive(wanted uuid, n integer) RETURNS boolean
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE t uuid:=v2_worker.current_tenant();
BEGIN
 PERFORM FROM v2_worker.jobs WHERE tenant_id=t AND id=wanted AND state='processing'
    AND attempts=n AND due_at>clock_timestamp() FOR UPDATE;
 IF NOT FOUND THEN RETURN false; END IF;
 INSERT INTO v2_worker.receipts(tenant_id,id,key_digest)
 VALUES(t,wanted,sha256(convert_to(t::text||'/wrapup/'||wanted::text,'UTF8')))
 ON CONFLICT(tenant_id,id) DO NOTHING;
 RETURN true;
END;
$$;

CREATE OR REPLACE FUNCTION v2_worker.settle(wanted uuid,n integer,outcome text) RETURNS boolean
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE t uuid:=v2_worker.current_tenant();
BEGIN
 IF outcome IS NULL OR outcome NOT IN ('done','unconfirmed','rejected') THEN RETURN false; END IF;
 IF outcome='done' AND NOT EXISTS (SELECT FROM v2_worker.receipts WHERE tenant_id=t AND id=wanted)
 THEN RETURN false; END IF;
 UPDATE v2_worker.jobs SET revision=revision+1,updated_at=clock_timestamp(),
   state=CASE WHEN outcome='done' THEN 'done' WHEN cycle>=5 OR outcome='rejected' THEN 'failed' ELSE 'retry' END,
   due_at=clock_timestamp()+least(cycle*30,300)*interval '1 second',
   reason=CASE WHEN outcome='done' THEN '' ELSE outcome END
 WHERE tenant_id=t AND id=wanted AND state='processing' AND attempts=n AND due_at>clock_timestamp();
 IF NOT FOUND THEN RETURN false; END IF;
 UPDATE v2_worker.attempts SET ended_at=clock_timestamp(),result=outcome
 WHERE tenant_id=t AND id=wanted AND attempt=n;
 RETURN true;
END;
$$;

CREATE OR REPLACE FUNCTION v2_worker.inspect() RETURNS TABLE(id uuid,interaction_id uuid,kind text,
 state text,attempts integer,revision bigint,updated_at timestamptz,reason text)
 LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT id,interaction_id,kind,state,attempts,revision,updated_at,reason FROM v2_worker.jobs
 WHERE tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND v2_identity.routing_active()
 ORDER BY (state='failed') DESC,updated_at DESC,id LIMIT 101
$$;

CREATE OR REPLACE FUNCTION v2_worker.retry(wanted uuid,expected bigint,who uuid) RETURNS bigint
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE t uuid:=v2_worker.current_tenant(); next_revision bigint;
BEGIN
 PERFORM FROM v2_identity.users WHERE tenant_id=t AND id=who AND active AND role='admin';
 IF NOT FOUND THEN RETURN -1; END IF;
 PERFORM FROM v2_worker.jobs WHERE tenant_id=t AND id=wanted FOR UPDATE;
 IF NOT FOUND THEN RETURN -1; END IF;
 UPDATE v2_worker.jobs SET state='queued',cycle=0,reason='',due_at=clock_timestamp(),
  updated_at=clock_timestamp(),revision=revision+1
 WHERE tenant_id=t AND id=wanted AND revision=expected AND state='failed'
 RETURNING revision INTO next_revision;
 IF NOT FOUND THEN RETURN 0; END IF;
 INSERT INTO v2_worker.replays(tenant_id,id,revision,actor) VALUES(t,wanted,next_revision,who);
 RETURN next_revision;
END;
$$;

-- INV-5. Bootstrap invokes this scoped purge after suspension. Child attempts,
-- dedupe receipts and replay audits cascade atomically. Remove upstream history
-- before any reactivation so previously purged jobs cannot be re-created.
CREATE OR REPLACE FUNCTION v2_worker.purge_tenant(wanted uuid) RETURNS void
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF wanted IS NULL OR wanted IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
  RAISE EXCEPTION 'Tenant scope required for wrap-up purge';
 END IF;
 PERFORM FROM v2_identity.tenants WHERE id=wanted AND NOT active FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'Suspend the tenant before purging wrap-up jobs'; END IF;
 IF EXISTS (SELECT FROM v2_history.wrapup_events WHERE tenant_id=wanted) THEN
  RAISE EXCEPTION 'Purge completion history before retiring wrap-up receipts';
 END IF;
 DELETE FROM v2_worker.jobs WHERE tenant_id=wanted;
END;
$$;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA v2_worker FROM PUBLIC,v2_worker_pool;
GRANT EXECUTE ON FUNCTION v2_worker.tenants(uuid), v2_worker.stage(), v2_worker.claim(integer),
 v2_worker.receive(uuid,integer),v2_worker.settle(uuid,integer,text),v2_worker.inspect(),
 v2_worker.retry(uuid,bigint,uuid) TO v2_worker_pool;
COMMIT;
