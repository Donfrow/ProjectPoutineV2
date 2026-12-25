-- C9, OPC-2/3/6, TOP-2/5, D-19. Bootstrap after the console, tenant
-- settings and lifecycle migrations. A reporter has one profile identity.
-- The deployment supplies pod metadata. No account can address a cluster API.
BEGIN;
SET LOCAL search_path=pg_catalog;
SET LOCAL lock_timeout='5s';
SET LOCAL statement_timeout='30s';
SELECT pg_advisory_xact_lock(38210,7408);
SELECT pg_advisory_xact_lock(38210,7409);
CREATE SCHEMA IF NOT EXISTS v2_health AUTHORIZATION v2_schema_owner;
SET LOCAL ROLE v2_schema_owner;
REVOKE ALL ON SCHEMA v2_health FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_health TO v2_operator;

CREATE OR REPLACE FUNCTION v2_health.profiles() RETURNS text[]
LANGUAGE sql IMMUTABLE SET search_path=pg_catalog AS $$
 SELECT ARRAY['task-initiator','agent-presence','admin-history','live-supervision','reporting',
   'report-exports','interaction-log','queue-position','schedule','worker-pool','media-library',
   'directory','workflow-preview','queue-insights','delivery-health','worker-health']
$$;
CREATE OR REPLACE FUNCTION v2_health.controlled() RETURNS text[]
LANGUAGE sql IMMUTABLE SET search_path=pg_catalog AS $$
 SELECT ARRAY['report-exports','reporting','admin-history','queue-position','live-supervision',
     'workflow-preview','queue-insights','delivery-health','worker-health']
$$;
CREATE OR REPLACE FUNCTION v2_health.services() RETURNS text[]
LANGUAGE sql IMMUTABLE SET search_path=pg_catalog AS $$
 SELECT v2_health.profiles() || ARRAY['platform-system','platform-tenant','taskrouter','workflow',
   'events-relay','events-projector','voicewatch','tenantadmin','callbackservice','tenantportal']
$$;

-- Only the current boot of a pod may heartbeat. Keep compact used IDs after
-- the member itself ages out, so even a replayed start cannot replace it.
CREATE TABLE IF NOT EXISTS v2_health.boots(
 service text NOT NULL, boot_id uuid NOT NULL,
 PRIMARY KEY(service,boot_id)
);
CREATE TABLE IF NOT EXISTS v2_health.instances(
 service text NOT NULL, pod_uid uuid NOT NULL, boot_id uuid NOT NULL,
 pod_name text NOT NULL, process_id int NOT NULL, profiles text[] NOT NULL,
 supervised boolean NOT NULL, ready boolean NOT NULL, stopped boolean NOT NULL DEFAULT false,
 started_at timestamptz NOT NULL, last_seen timestamptz NOT NULL,
 PRIMARY KEY(service,pod_uid), FOREIGN KEY(service,boot_id) REFERENCES v2_health.boots
);
-- The protocol is immutable per boot. Legacy members remain visible but
-- cannot authorize or accept a lifecycle command during a rolling upgrade.
ALTER TABLE v2_health.instances ADD COLUMN IF NOT EXISTS control_v2 boolean NOT NULL DEFAULT false;
-- Receipts and the console audit are durable. A completed request ID must
-- never acquire a second meaning. No background worker replays an exit.
CREATE TABLE IF NOT EXISTS v2_health.requests(
 request_id uuid PRIMARY KEY, tenant_id uuid NOT NULL, actor text NOT NULL,
 account_revision bigint NOT NULL, config_revision bigint NOT NULL, lifecycle_revision bigint NOT NULL,
 reason_code text NOT NULL CHECK(reason_code IN ('maintenance','diagnostics','recovery')),
 service text NOT NULL,
 pod_uid uuid NOT NULL, boot_id uuid NOT NULL, gateways jsonb NOT NULL,
 state text NOT NULL,
 requested_at timestamptz NOT NULL, changed_at timestamptz NOT NULL, deadline timestamptz NOT NULL
);
-- Upgrade the C8 table in place. Its only operation was restart.
ALTER TABLE v2_health.requests ADD COLUMN IF NOT EXISTS operation text NOT NULL DEFAULT 'restart';
ALTER TABLE v2_health.requests
 DROP CONSTRAINT IF EXISTS requests_service_check,
 DROP CONSTRAINT IF EXISTS requests_state_check;
ALTER TABLE v2_health.requests
 ADD CONSTRAINT requests_service_check CHECK(service=ANY(v2_health.controlled())),
 ADD CONSTRAINT requests_state_check CHECK(operation IN ('restart','terminate') AND
    (state IN ('requested','draining','cancelled','unconfirmed') OR
     (operation='restart' AND state IN ('restarting','recovered')) OR
     (operation='terminate' AND state IN ('terminating','terminated'))));
CREATE UNIQUE INDEX IF NOT EXISTS one_shared_operation ON v2_health.requests(service)
 WHERE state IN ('requested','draining','restarting','terminating');
DROP INDEX IF EXISTS v2_health.one_shared_restart;
CREATE INDEX IF NOT EXISTS restart_cooldown ON v2_health.requests(service,requested_at DESC);
CREATE INDEX IF NOT EXISTS restart_history ON v2_health.requests(tenant_id,requested_at DESC);

CREATE TABLE IF NOT EXISTS v2_health.events(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, at_time timestamptz NOT NULL,
 service text NOT NULL, pod_uid uuid NOT NULL, boot_id uuid NOT NULL,
 kind text NOT NULL, request_id uuid REFERENCES v2_health.requests(request_id)
);
CREATE INDEX IF NOT EXISTS service_events ON v2_health.events(service,id DESC);
REVOKE ALL ON ALL TABLES IN SCHEMA v2_health FROM PUBLIC,v2_operator;

-- This is a shared deployment registry. Keep the cross-tenant lease lock,
-- but filter request history before projection for the selected tenant.
ALTER TABLE v2_health.requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_health.requests FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS health_control ON v2_health.requests;
CREATE POLICY health_control ON v2_health.requests TO v2_schema_owner USING(true) WITH CHECK(true);

CREATE OR REPLACE FUNCTION v2_health.record_event(s text,pod uuid,boot uuid,kind text,rid uuid DEFAULT NULL)
RETURNS void LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 INSERT INTO v2_health.events(at_time,service,pod_uid,boot_id,kind,request_id)
 VALUES(clock_timestamp(),s,pod,boot,kind,rid);
 -- Only transitions are logged. Bound the operational tail per service.
 DELETE FROM v2_health.events e WHERE e.service=s AND e.id<(
    SELECT x.id FROM v2_health.events x WHERE x.service=s ORDER BY x.id DESC OFFSET 499 LIMIT 1
 );
END;
$$;

CREATE OR REPLACE FUNCTION v2_health.transition(rid uuid,next_state text)
RETURNS void LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE cmd v2_health.requests; stamp timestamptz:=clock_timestamp();
BEGIN
 UPDATE v2_health.requests SET state=next_state,changed_at=stamp,deadline=stamp+
     CASE next_state WHEN 'requested' THEN interval '15 seconds' WHEN 'draining' THEN interval '14 seconds'
          WHEN 'restarting' THEN interval '90 seconds' WHEN 'terminating' THEN interval '90 seconds'
          ELSE interval '0' END
   WHERE request_id=rid RETURNING * INTO STRICT cmd;
 PERFORM v2_health.record_event(cmd.service,cmd.pod_uid,cmd.boot_id,next_state,rid);
 INSERT INTO v2_identity.console_audit(actor,action,tenant_id,target)
 VALUES(cmd.actor,'health.'||next_state,cmd.tenant_id,
        cmd.service||'/'||cmd.pod_uid||'/'||cmd.boot_id||'/'||cmd.operation||'/'||rid||'/'||cmd.reason_code);
END;
$$;

-- Serialize all gateway observations and lifecycle commands on the SAME lock,
-- independent of tenant selection. Do not block unrelated service pulses.
CREATE OR REPLACE FUNCTION v2_health.fence(s text) RETURNS void
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE rid uuid;
BEGIN
 IF current_setting('transaction_isolation')<>'read committed' THEN
    RAISE EXCEPTION 'current runtime observations required' USING ERRCODE='40001';
 END IF;
 IF s='platform-tenant' OR s=ANY(v2_health.controlled()) THEN
   PERFORM pg_advisory_xact_lock(38210,7409);
   FOR rid IN SELECT request_id FROM v2_health.requests
    WHERE state IN ('requested','draining','restarting','terminating') AND deadline<=clock_timestamp()
   LOOP
     PERFORM v2_health.transition(rid,'unconfirmed');
   END LOOP;
 ELSE
   PERFORM pg_advisory_xact_lock(38211,hashtext(s));
 END IF;
END;
$$;

-- Require identical, fresh and ready routing reports. Include every gateway
-- boot and selection in the proof held from request through final drain.
CREATE OR REPLACE FUNCTION v2_health.mapping(stamp timestamptz) RETURNS jsonb
LANGUAGE sql STABLE SET search_path=pg_catalog AS $$
 SELECT CASE WHEN bool_and(control_v2 AND ready AND last_seen>stamp-interval '15 seconds'
    AND last_seen<=stamp) AND count(DISTINCT profiles)=1
   THEN jsonb_agg(jsonb_build_array(pod_uid,boot_id,profiles) ORDER BY pod_uid) END
 FROM v2_health.instances WHERE service='platform-tenant' AND NOT stopped
$$;

CREATE OR REPLACE FUNCTION v2_health.blocker(x v2_health.instances,stamp timestamptz,gateways jsonb,
  owner_access boolean,tenant_active boolean,dispatch boolean) RETURNS text
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF NOT owner_access THEN RETURN 'Only a full administrator can control a shared instance.'; END IF;
 IF NOT tenant_active THEN RETURN 'Select an active tenant first.'; END IF;
 IF NOT x.service=ANY(v2_health.controlled()) THEN RETURN 'This service requires its own maintenance procedure.'; END IF;
 IF NOT x.control_v2 THEN RETURN 'Upgrade the reporter before controlling this instance.'; END IF;
 IF NOT x.supervised THEN RETURN 'Supervised maintenance is disabled for this process.'; END IF;
 IF x.stopped OR NOT x.ready OR x.last_seen<=stamp-interval '15 seconds' OR x.last_seen>stamp THEN
   RETURN 'Wait for a fresh ready report from this process.';
 END IF;
 -- mapping() requires identical profile lists across every active gateway.
 IF (gateways->0->2 ? x.service) IS NOT TRUE THEN
   RETURN 'Verify that all tenant gateways are upgraded, ready and route to this service.';
 END IF;
 IF NOT EXISTS (SELECT FROM v2_health.instances p WHERE p.service=x.service AND p.pod_uid<>x.pod_uid
     AND p.pod_name<>x.pod_name AND p.control_v2 AND p.ready AND NOT p.stopped AND p.last_seen>stamp-interval '15 seconds'
     AND p.last_seen<=stamp) THEN RETURN 'A second ready pod with an upgraded reporter is required.'; END IF;
 IF NOT dispatch THEN
   IF EXISTS(SELECT FROM v2_health.requests WHERE service=x.service AND state IN ('requested','draining','restarting','terminating')) THEN
     RETURN 'Wait for the current shared operation to finish.';
   END IF;
   IF EXISTS(SELECT FROM v2_health.requests WHERE service=x.service AND requested_at>stamp-interval '60 seconds') THEN
     RETURN 'Wait at least one minute between operations on this service.';
   END IF;
 END IF;
 RETURN NULL;
END;
$$;

-- Revalidate service-wide owner authorization and tenant lifecycle after
-- acquiring the shared command lock. A suspended tenant cannot dispatch.
CREATE OR REPLACE FUNCTION v2_health.authorized(cmd v2_health.requests) RETURNS boolean
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 PERFORM FROM v2_identity.system_accounts WHERE username=cmd.actor AND revision=cmd.account_revision
   AND enabled AND NOT must_change AND access_role='owner' FOR SHARE;
 IF NOT FOUND THEN RETURN false; END IF;
 PERFORM pg_advisory_xact_lock_shared(hashtextextended(cmd.tenant_id::text,963634));
 PERFORM FROM v2_identity.tenants WHERE id=cmd.tenant_id AND active FOR SHARE;
 IF NOT FOUND THEN RETURN false; END IF;
 PERFORM FROM v2_identity.console_tenants WHERE tenant_id=cmd.tenant_id FOR SHARE;
 RETURN cmd.lifecycle_revision=v2_identity.console_lifecycle_revision(cmd.tenant_id)
   AND cmd.config_revision=coalesce((SELECT revision FROM v2_identity.console_tenants WHERE tenant_id=cmd.tenant_id),0)
   AND NOT EXISTS(SELECT FROM v2_identity.console_tenants WHERE tenant_id=cmd.tenant_id AND archived);
END;
$$;

CREATE OR REPLACE FUNCTION v2_health.beat(
 s text,pod uuid,boot uuid,podname text,pid integer,ready boolean,profiles text[],supervised boolean,phase text)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='1s' AS $beat$
DECLARE
 modes text[]:=coalesce(profiles,'{}'); stamp timestamptz;
 x v2_health.instances; cmd v2_health.requests;
 fresh boolean; registering boolean; available boolean; was_ready boolean; action text:='continue';
BEGIN
 IF s IS NULL OR NOT (s=ANY(v2_health.services())) OR session_user::text<>'v2_health_'||replace(s,'-','_')
    OR pod IS NULL OR boot IS NULL OR pod=boot OR pod='00000000-0000-0000-0000-000000000000'
    OR boot='00000000-0000-0000-0000-000000000000'
    OR podname IS NULL OR length(podname)>253 OR podname !~ '^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$'
    OR pid IS NULL OR pid<1 OR ready IS NULL OR supervised IS NULL
    OR (supervised AND NOT s=ANY(v2_health.controlled()))
    OR phase IS NULL OR phase NOT IN ('start','start-v2','pulse','drained','busy','stop')
    OR (phase IN ('drained','busy') AND NOT supervised)
    OR cardinality(modes)>cardinality(v2_health.profiles()) OR (cardinality(modes)>0 AND s<>'platform-tenant')
    OR NOT modes <@ v2_health.profiles() OR cardinality(modes)<>(SELECT count(DISTINCT v) FROM unnest(modes) v)
 THEN RETURN 'rejected'; END IF;
 modes:=ARRAY(SELECT v FROM unnest(modes) v ORDER BY v);
 PERFORM v2_health.fence(s);
 stamp:=clock_timestamp();
 SELECT * INTO x FROM v2_health.instances WHERE service=s AND pod_uid=pod;
 registering:=x.boot_id IS DISTINCT FROM boot;
 IF registering THEN
   IF phase NOT IN ('start','start-v2') OR (x.pod_name IS NOT NULL AND x.pod_name<>podname)
      OR EXISTS(SELECT FROM v2_health.boots WHERE service=s AND boot_id=boot) THEN RETURN 'rejected'; END IF;
   -- Compact inactive observations; receipts and replay fences survive.
   DELETE FROM v2_health.instances WHERE service=s AND pod_uid<>pod AND last_seen<stamp-interval '24 hours';
   IF x.pod_uid IS NULL AND (SELECT count(*) FROM v2_health.instances WHERE service=s)>=64 THEN
      RETURN 'rejected';
   END IF;
   INSERT INTO v2_health.boots VALUES(s,boot);
   INSERT INTO v2_health.instances AS i(service,pod_uid,boot_id,pod_name,process_id,profiles,supervised,ready,started_at,last_seen,control_v2)
    VALUES(s,pod,boot,podname,pid,modes,supervised,ready,stamp,stamp,phase='start-v2')
    ON CONFLICT(service,pod_uid) DO UPDATE SET boot_id=excluded.boot_id,process_id=excluded.process_id,
      profiles=excluded.profiles,supervised=excluded.supervised,ready=excluded.ready,stopped=false,
      started_at=excluded.started_at,last_seen=excluded.last_seen,control_v2=excluded.control_v2 RETURNING * INTO x;
   PERFORM v2_health.record_event(s,pod,boot,'started');
 ELSIF x.stopped OR x.pod_name<>podname OR x.process_id<>pid OR x.profiles<>modes OR x.supervised<>supervised
      OR (phase IN ('start','start-v2') AND x.control_v2<>(phase='start-v2'))
 THEN RETURN 'rejected'; END IF;

 was_ready:=x.ready;
 available:=ready AND phase<>'stop';
 fresh:=x.last_seen>stamp-interval '15 seconds' AND x.last_seen<=stamp;
 IF NOT fresh THEN PERFORM v2_health.record_event(s,pod,boot,'stale'); END IF;
 IF phase IN ('drained','busy') THEN action:='resume'; END IF;
 IF s=ANY(v2_health.controlled()) THEN
   SELECT * INTO cmd FROM v2_health.requests WHERE service=s AND pod_uid=pod
     AND state IN ('requested','draining','restarting','terminating');
   IF FOUND THEN
     IF cmd.state IN ('restarting','terminating') THEN
       -- A replacement boot on the same pod proves termination. Restart
       -- additionally needs the replacement to become ready.
       IF cmd.boot_id<>boot AND x.control_v2 AND x.started_at>cmd.changed_at AND
          (cmd.operation='terminate' OR available) THEN
          PERFORM v2_health.transition(cmd.request_id,
             CASE WHEN cmd.operation='terminate' THEN 'terminated' ELSE 'recovered' END);
       ELSIF cmd.boot_id=boot AND phase<>'stop' THEN
          -- Lost final ACK. Never order this incarnation to exit twice.
          PERFORM v2_health.transition(cmd.request_id,'unconfirmed');
       END IF;
     ELSIF cmd.boot_id<>boot OR NOT x.control_v2 OR NOT fresh OR NOT available OR NOT supervised OR
        (cmd.state='requested' AND phase<>'pulse') OR
        (cmd.state='draining' AND (phase NOT IN ('drained','busy')
           OR (cmd.operation='terminate' AND phase='busy') OR stamp<cmd.changed_at+interval '7 seconds')) THEN
       PERFORM v2_health.transition(cmd.request_id,'cancelled');
     ELSE
       -- Readiness while drained means the dependency checks still pass.
       -- Advertised readiness stays false until a resume or a new boot.
       x.ready:=available;
       IF NOT v2_health.authorized(cmd) OR cmd.deadline<=clock_timestamp()
          OR cmd.gateways IS DISTINCT FROM v2_health.mapping(clock_timestamp())
          -- A 15s freshness window is longer than the drain. Require a
          -- new observation from the remaining capacity and all gateways
          -- while this pod was actually withdrawn from service.
          OR (cmd.state='draining' AND (
             EXISTS (SELECT FROM v2_health.instances g WHERE g.service='platform-tenant'
                AND NOT g.stopped AND g.last_seen<=cmd.changed_at)
             OR NOT EXISTS (SELECT FROM v2_health.instances p WHERE p.service=s
                AND p.pod_uid<>pod AND p.pod_name<>podname AND p.control_v2 AND p.ready AND NOT p.stopped
                AND p.last_seen>cmd.changed_at AND p.last_seen<=clock_timestamp())))
          OR v2_health.blocker(x,clock_timestamp(),cmd.gateways,true,true,true) IS NOT NULL THEN
          PERFORM v2_health.transition(cmd.request_id,'cancelled');
       ELSIF cmd.state='requested' THEN
          PERFORM v2_health.transition(cmd.request_id,'draining');
          action:='drain'; available:=false;
       ELSIF cmd.operation='terminate' THEN
          PERFORM v2_health.transition(cmd.request_id,'terminating');
          action:='terminate'; available:=false;
       ELSE
          PERFORM v2_health.transition(cmd.request_id,'restarting');
          action:='exit'; available:=false;
       END IF;
     END IF;
   END IF;
 END IF;
 IF phase='stop' THEN
   PERFORM v2_health.record_event(s,pod,boot,'stopped');
 ELSIF registering OR NOT fresh OR available<>was_ready THEN
   PERFORM v2_health.record_event(s,pod,boot,CASE WHEN available THEN 'ready' ELSE 'unready' END);
 END IF;
 UPDATE v2_health.instances i SET ready=available,stopped=phase='stop',last_seen=stamp
   WHERE i.service=s AND i.pod_uid=pod AND i.boot_id=boot;
 RETURN action;
END;
$beat$;

CREATE OR REPLACE FUNCTION v2_health.receipt(cmd v2_health.requests,who text,rev bigint,is_owner boolean)
RETURNS jsonb LANGUAGE sql STABLE SET search_path=pg_catalog AS $$
 SELECT jsonb_build_object('requestId',cmd.request_id,'status',cmd.state,'at',cmd.changed_at,
    'service',cmd.service,'podUid',cmd.pod_uid,'bootId',cmd.boot_id,'operation',cmd.operation,'reason',cmd.reason_code,
    'canCancel',is_owner AND cmd.actor=who AND cmd.account_revision=rev AND cmd.state IN ('requested','draining'))
$$;

-- A C9 client must never dispatch using the weaker C8 readiness proof.
-- Mixed-version consoles fail closed until both sides support v2.
DROP FUNCTION IF EXISTS v2_health.console(uuid,text,bigint,text,text,uuid,uuid,uuid,text,text);
CREATE OR REPLACE FUNCTION v2_health.console_v2(
 t uuid,who text,rev bigint,op text,svc text,pod uuid,boot uuid,request uuid,reason text,impact text)
RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $console$
DECLARE
 is_owner boolean; enabled boolean; archived boolean; quality boolean; channels jsonb;
 config_rev bigint; life_rev bigint; stamp timestamptz; mapped jsonb;
 cmd v2_health.requests; x v2_health.instances; members jsonb; tail jsonb; receipt jsonb; pending jsonb;
 cancel_requested boolean:=op IN ('cancel-restart','cancel-terminate');
 action_name text:=CASE WHEN op IN ('terminate','cancel-terminate') THEN 'terminate' ELSE 'restart' END;
BEGIN
 IF t IS NULL OR op IS NULL OR op NOT IN ('inspect','restart','terminate','cancel-restart','cancel-terminate') THEN RETURN NULL; END IF;
 IF op<>'inspect' AND (svc IS NULL OR NOT svc=ANY(v2_health.controlled()) OR impact IS DISTINCT FROM 'all-tenants'
   OR pod IS NULL OR boot IS NULL OR request IS NULL OR request='00000000-0000-0000-0000-000000000000'
   OR reason IS NULL OR reason NOT IN ('maintenance','diagnostics','recovery')) THEN RETURN NULL; END IF;
 IF op='inspect' AND (nullif(svc,'') IS NOT NULL OR pod IS NOT NULL OR boot IS NOT NULL OR request IS NOT NULL
     OR nullif(reason,'') IS NOT NULL OR nullif(impact,'') IS NOT NULL) THEN RETURN NULL; END IF;
 PERFORM v2_health.fence('platform-tenant');
 SELECT a.access_role='owner' INTO is_owner FROM v2_identity.system_accounts a
    WHERE a.username=who AND a.enabled AND NOT a.must_change AND a.revision=rev
     AND a.access_role IN ('owner','auditor') FOR SHARE;
 IF NOT FOUND OR (op<>'inspect' AND NOT is_owner) THEN RETURN NULL; END IF;
 PERFORM pg_advisory_xact_lock_shared(hashtextextended(t::text,963634));
 SELECT a.active INTO enabled FROM v2_identity.tenants a WHERE a.id=t FOR SHARE;
 IF NOT FOUND THEN RETURN NULL; END IF;
 SELECT c.archived,c.quality,c.channels,c.revision INTO archived,quality,channels,config_rev
   FROM v2_identity.console_tenants c WHERE c.tenant_id=t FOR SHARE;
 archived:=coalesce(archived,false);
 life_rev:=v2_identity.console_lifecycle_revision(t);
 stamp:=clock_timestamp();
 mapped:=v2_health.mapping(stamp);

 IF op<>'inspect' THEN
   IF NOT cancel_requested AND (NOT enabled OR archived) THEN RETURN NULL; END IF;
   SELECT * INTO cmd FROM v2_health.requests WHERE request_id=request;
   IF FOUND THEN
     IF (cmd.tenant_id,cmd.actor,cmd.account_revision,cmd.service,cmd.pod_uid,cmd.boot_id,cmd.reason_code,cmd.operation)
         IS DISTINCT FROM (t,who,rev,svc,pod,boot,reason,action_name) THEN RETURN NULL; END IF;
     IF cancel_requested THEN
       -- The command lock serializes this compare-and-set with the final
       -- drain grant. A cancellation cannot recall an already issued exit.
       IF cmd.state NOT IN ('requested','draining') OR cmd.deadline<=clock_timestamp() THEN RETURN NULL; END IF;
       PERFORM v2_health.transition(request,'cancelled');
       SELECT * INTO STRICT cmd FROM v2_health.requests WHERE request_id=request;
     END IF;
   ELSE
     IF cancel_requested THEN RETURN NULL; END IF;
     SELECT * INTO x FROM v2_health.instances WHERE service=svc AND pod_uid=pod AND boot_id=boot;
     IF NOT FOUND OR v2_health.blocker(x,stamp,mapped,is_owner,true,false) IS NOT NULL THEN RETURN NULL; END IF;
     INSERT INTO v2_health.requests(request_id,tenant_id,actor,account_revision,config_revision,lifecycle_revision,
        reason_code,service,pod_uid,boot_id,gateways,state,requested_at,changed_at,deadline,operation)
       VALUES(request,t,who,rev,coalesce(config_rev,0),life_rev,reason,svc,pod,boot,mapped,
        'requested',stamp,stamp,stamp+interval '15 seconds',action_name);
     PERFORM v2_health.transition(request,'requested');
     SELECT * INTO cmd FROM v2_health.requests WHERE request_id=request;
   END IF;
 ELSE
   SELECT * INTO cmd FROM v2_health.requests WHERE tenant_id=t ORDER BY requested_at DESC LIMIT 1;
 END IF;
 IF cmd.request_id IS NOT NULL THEN
   receipt:=v2_health.receipt(cmd,who,rev,is_owner);
 END IF;
 SELECT coalesce(jsonb_agg(v2_health.receipt(r,who,rev,is_owner) ORDER BY r.requested_at DESC),'[]') INTO pending
   FROM v2_health.requests r WHERE is_owner AND r.tenant_id=t AND r.actor=who AND r.account_revision=rev
     AND r.state IN ('requested','draining');

 SELECT coalesce(jsonb_agg(jsonb_build_object(
    'service',i.service,'podUid',i.pod_uid,'bootId',i.boot_id,'podName',i.pod_name,'pid',i.process_id,
    'ready',i.ready AND NOT freshness.stale,'stopped',i.stopped,'profiles',i.profiles,'supervised',i.supervised,
    'lastSeen',i.last_seen,'startedAt',i.started_at,'stale',freshness.stale,
    'controlV2',i.control_v2,'canRestart',b.message IS NULL,'canTerminate',b.message IS NULL,'blocked',coalesce(b.message,''))
    ORDER BY i.service,i.pod_name,i.pod_uid),'[]') INTO members
 FROM v2_health.instances i CROSS JOIN LATERAL (
    SELECT i.stopped OR i.last_seen<=stamp-interval '15 seconds' OR i.last_seen>stamp AS stale
 ) freshness CROSS JOIN LATERAL (
    SELECT v2_health.blocker(i,stamp,mapped,is_owner,enabled AND NOT archived,false) AS message
 ) b WHERE i.last_seen>=stamp-interval '24 hours' OR (i.service='platform-tenant' AND NOT i.stopped);

 SELECT coalesce(jsonb_agg(entry ORDER BY id DESC),'[]') INTO tail FROM (
   SELECT e.id,jsonb_strip_nulls(jsonb_build_object('service',e.service,'at',e.at_time,'kind',e.kind,
      'podUid',e.pod_uid,'bootId',e.boot_id,'actor',r.actor,'reason',r.reason_code,'requestId',r.request_id,
      'operation',r.operation)) AS entry
   FROM v2_health.events e LEFT JOIN v2_health.requests r ON e.request_id=r.request_id
   WHERE e.request_id IS NULL OR r.tenant_id=t ORDER BY e.id DESC LIMIT 100
 ) recent;
 RETURN jsonb_build_object('observedAt',stamp,'active',enabled,'archived',archived,'quality',quality,
    'channels',coalesce(channels,'[]'),'workClear',v2_identity.console_work_clear(t),
    'instances',members,'events',tail,'receipt',receipt,'pending',pending);
END;
$console$;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA v2_health FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_health.console_v2(uuid,text,bigint,text,text,uuid,uuid,uuid,text,text) TO v2_operator;

RESET ROLE;
DO $roles$
DECLARE s text; reporter text;
BEGIN
 FOREACH s IN ARRAY v2_health.services() LOOP
   reporter:='v2_health_'||replace(s,'-','_');
   IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=reporter) THEN
     EXECUTE format('CREATE ROLE %I NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION',reporter);
   END IF;
   IF NOT EXISTS (SELECT FROM pg_roles r WHERE r.rolname=reporter
     AND NOT (rolsuper OR rolinherit OR rolcreatedb OR rolcreaterole OR rolbypassrls OR rolreplication)
     AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid))) THEN
     RAISE EXCEPTION 'Unsafe service reporter role';
   END IF;
   EXECUTE format('GRANT CONNECT ON DATABASE %I TO %I',current_database(),reporter);
   EXECUTE format('GRANT USAGE ON SCHEMA v2_health TO %I',reporter);
   EXECUTE format('GRANT EXECUTE ON FUNCTION v2_health.beat(text,uuid,uuid,text,integer,boolean,text[],boolean,text) TO %I',reporter);
 END LOOP;
END;
$roles$;
COMMIT;
