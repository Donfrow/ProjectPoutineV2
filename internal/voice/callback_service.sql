-- Run atomically as v2_bootstrap. The installer matches the exact release
-- digest on replay. Never adopt a pre-existing role or replace another API.
DO $target$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>session_user OR current_database()<>'poutine_v2'
       OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
       OR EXISTS (SELECT FROM pg_proc WHERE pronamespace='v2_voice'::regnamespace
                  AND starts_with(proname,'callback_service_')) THEN
        RAISE EXCEPTION 'callback service requires a clean, drained migration target';
    END IF;
END $target$;

CREATE ROLE v2_callback_service_worker NOLOGIN NOINHERIT;
CREATE ROLE v2_callback_service_receiver NOLOGIN NOINHERIT;
CREATE ROLE v2_callback_service_definer NOLOGIN NOINHERIT;
GRANT USAGE ON SCHEMA v2_voice TO v2_callback_service_worker,v2_callback_service_receiver,v2_callback_service_definer;
GRANT USAGE ON SCHEMA v2_identity,v2_routing TO v2_callback_service_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_service_definer;

ALTER TABLE v2_voice.callback_requests DROP CONSTRAINT callback_requests_recipient_kind_check,
    ADD CONSTRAINT callback_requests_recipient_kind_check CHECK(recipient_kind IN ('local_fixture','private_sip'));

CREATE TABLE v2_voice.callback_service_stations (
    tenant_id uuid NOT NULL,
    station_id uuid NOT NULL UNIQUE CHECK(station_id<>'00000000-0000-0000-0000-000000000000'),
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    target text NOT NULL,
    enrolled_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    state text NOT NULL DEFAULT 'active' CHECK(state IN ('active','draining','revoked')),
    PRIMARY KEY(tenant_id,station_id),
    UNIQUE(tenant_id,runtime_id),
    UNIQUE(tenant_id,binding),
    FOREIGN KEY(tenant_id,binding,queue_id) REFERENCES v2_voice.bindings(tenant_id,generation,queue_id),
    FOREIGN KEY(tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id),
    CHECK(isfinite(expires_at) AND expires_at>enrolled_at AND expires_at<=enrolled_at+interval '30 days'),
    CHECK(target ~ '^sip:[0-9]{2,12}@[0-9]{1,3}([.][0-9]{1,3}){3}:5060$'
      AND split_part(split_part(target,'@',2),':',1) = host(split_part(split_part(target,'@',2),':',1)::inet)
      AND split_part(split_part(target,'@',2),':',1)::inet <<= ANY(ARRAY['10.0.0.0/8','172.16.0.0/12','192.168.0.0/16']::inet[]))
);
-- The protected switch has one station channel. Revoke only after drain.
CREATE UNIQUE INDEX callback_service_single_station ON v2_voice.callback_service_stations((true)) WHERE state<>'revoked';

CREATE TABLE v2_voice.callback_service_outbox (
    tenant_id uuid NOT NULL,
    station_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    state text NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','leased','intent','consumed','unknown','settled','cancelled')),
    epoch bigint NOT NULL DEFAULT 0,
    worker_id uuid,
    lease_until timestamptz,
    deadline timestamptz NOT NULL,
    station_leg uuid,
    recipient_leg uuid,
    switch_core uuid,
    intent_at timestamptz,
    consumed_at timestamptz,
    settled_at timestamptz,
    PRIMARY KEY(tenant_id,attempt_id),
    FOREIGN KEY(tenant_id,station_id) REFERENCES v2_voice.callback_service_stations(tenant_id,station_id),
    FOREIGN KEY(tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    CHECK(isfinite(deadline) AND epoch>=0),
    CHECK((state IN ('intent','consumed','unknown','settled'))=(intent_at IS NOT NULL)),
    CHECK((state='settled')=(settled_at IS NOT NULL))
);
CREATE UNIQUE INDEX callback_service_single_dispatch ON v2_voice.callback_service_outbox(station_id)
    WHERE state IN ('leased','intent','consumed','unknown');
CREATE INDEX callback_service_pending ON v2_voice.callback_service_outbox(station_id,deadline)
    WHERE state='queued';
REVOKE ALL ON v2_voice.callback_service_stations,v2_voice.callback_service_outbox FROM PUBLIC;

-- Operator actions retain invoker identity and never grant access to a login.
CREATE FUNCTION v2_voice.callback_service_enroll(t uuid,s uuid,b uuid,q uuid,r uuid,destination text,expiry timestamptz)
RETURNS boolean LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $enroll$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>session_user THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
    PERFORM FROM v2_voice.callback_station_runtimes v
    JOIN v2_voice.bindings a ON (a.tenant_id,a.generation,a.queue_id)=(v.tenant_id,v.binding,v.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(t,b,q,v.observation_id)
    JOIN v2_identity.tenants h ON h.id=t
    WHERE (v.tenant_id,v.binding,v.queue_id,v.runtime_id)=(t,b,q,r) AND h.active
      AND v.retired_at IS NULL AND v.drained_at IS NULL AND v.opened_at<=clock_timestamp()
      AND a.enabled AND NOT a.drained AND a.media_enabled AND a.browser_enabled
      AND a.local_callback_offers AND a.local_callback_reservations
      AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
    FOR SHARE;
    IF NOT FOUND THEN RETURN false; END IF;
    INSERT INTO v2_voice.callback_service_stations(tenant_id,station_id,binding,queue_id,runtime_id,target,expires_at)
        VALUES(t,s,b,q,r,destination,expiry) ON CONFLICT DO NOTHING;
    RETURN FOUND;
END $enroll$;

CREATE FUNCTION v2_voice.callback_service_state(t uuid,s uuid,action text)
RETURNS boolean LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $state$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>session_user THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
    IF action='drain' THEN
        UPDATE v2_voice.callback_service_stations SET state='draining'
        WHERE (tenant_id,station_id)=(t,s) AND state IN ('active','draining');
        IF NOT FOUND THEN RETURN false; END IF;
        UPDATE v2_voice.callback_service_outbox SET state='cancelled'
        WHERE (tenant_id,station_id)=(t,s) AND state IN ('leased','queued');
        RETURN true;
    ELSIF action='revoke' THEN
        UPDATE v2_voice.callback_service_stations SET state='revoked'
        WHERE (tenant_id,station_id)=(t,s) AND state='draining'
          AND NOT EXISTS(SELECT FROM v2_voice.callback_service_outbox
              WHERE (tenant_id,station_id)=(t,s) AND state NOT IN ('cancelled','settled'));
        RETURN FOUND;
    END IF;
    RETURN false;
END $state$;
REVOKE ALL ON FUNCTION v2_voice.callback_service_enroll(uuid,uuid,uuid,uuid,uuid,text,timestamptz),
    v2_voice.callback_service_state(uuid,uuid,text) FROM PUBLIC;

-- A non-login definer reads only the selected tenant. Column UPDATE is for
-- row locks on the native records, with no write policy on those records.
GRANT SELECT ON v2_voice.callback_service_stations TO v2_callback_service_definer;
GRANT SELECT,INSERT,UPDATE ON v2_voice.callback_service_outbox TO v2_callback_service_definer;
GRANT SELECT,UPDATE(enabled) ON v2_voice.bindings TO v2_callback_service_definer;
GRANT SELECT,UPDATE(retired_at) ON v2_voice.observations,v2_voice.callback_station_runtimes TO v2_callback_service_definer;
GRANT SELECT,UPDATE(state) ON v2_voice.callback_reservations,v2_routing.interactions TO v2_callback_service_definer;
GRANT SELECT,UPDATE(stop_reason) ON v2_voice.callback_station_claims TO v2_callback_service_definer;
GRANT SELECT,UPDATE(finalized_at) ON v2_voice.callback_joined_attempts TO v2_callback_service_definer;
GRANT SELECT,UPDATE(available) ON v2_routing.agent_state TO v2_callback_service_definer;
GRANT SELECT,UPDATE(agent_id) ON v2_routing.queue_members TO v2_callback_service_definer;
GRANT SELECT ON v2_voice.callback_requests TO v2_callback_service_definer;
DO $scope$
DECLARE rel regclass;
BEGIN
    FOREACH rel IN ARRAY ARRAY['v2_voice.observations'::regclass,'v2_voice.callback_station_runtimes',
      'v2_voice.callback_reservations','v2_routing.interactions','v2_voice.callback_station_claims',
      'v2_voice.callback_joined_attempts','v2_routing.agent_state','v2_routing.queue_members','v2_voice.callback_requests',
      'v2_voice.callback_service_outbox','v2_voice.callback_service_stations'] LOOP
        EXECUTE format('CREATE POLICY callback_service_read ON %s FOR SELECT TO v2_callback_service_definer
          USING(tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
        IF rel NOT IN ('v2_voice.callback_service_outbox'::regclass,'v2_voice.callback_service_stations'::regclass) THEN
            EXECUTE format('CREATE POLICY callback_service_lock ON %s FOR UPDATE TO v2_callback_service_definer
                USING(tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid) WITH CHECK(false)',rel);
        END IF;
    END LOOP;
END $scope$;
ALTER TABLE v2_voice.callback_service_stations ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_service_outbox ENABLE ROW LEVEL SECURITY;
CREATE POLICY callback_service_write ON v2_voice.callback_service_outbox TO v2_callback_service_definer
    USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_service_definer;

CREATE FUNCTION v2_voice.callback_service_recipient(t uuid,b uuid,q uuid)
RETURNS boolean LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $recipient$
    SELECT coalesce(t=nullif(current_setting('app.current_tenant',true),'')::uuid,false) AND EXISTS(
      SELECT FROM v2_voice.callback_service_stations s
      JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id)=(t,s.runtime_id,b,q)
      JOIN v2_voice.bindings a ON (a.tenant_id,a.generation,a.queue_id)=(t,b,q)
      JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(t,b,q,v.observation_id)
      WHERE (s.tenant_id,s.binding,s.queue_id)=(t,b,q) AND s.state='active' AND s.expires_at>clock_timestamp()
       AND v.retired_at IS NULL AND v.drained_at IS NULL AND o.retired_at IS NULL AND o.opened_at IS NOT NULL
       AND a.enabled AND NOT a.drained AND a.browser_enabled AND a.media_enabled
       AND a.local_callback_reservations AND a.local_callback_offers)
$recipient$;

CREATE FUNCTION v2_voice.callback_service_enqueue()
RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' AS $enqueue$
BEGIN
    PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
    IF NOT EXISTS(SELECT FROM v2_voice.callback_requests q
        WHERE (q.tenant_id,q.callback_task)=(NEW.tenant_id,NEW.interaction_id) AND q.recipient_kind='private_sip')
        THEN RETURN NEW; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text,963634));
    IF NEW.state='reserved' AND NEW.deadline>clock_timestamp() AND
       v2_voice.callback_service_recipient(NEW.tenant_id,NEW.binding,NEW.queue_id) THEN
        INSERT INTO v2_voice.callback_service_outbox(tenant_id,station_id,attempt_id,deadline)
        SELECT s.tenant_id,s.station_id,NEW.attempt_id,NEW.deadline FROM v2_voice.callback_service_stations s
        JOIN v2_voice.callback_requests q ON (q.tenant_id,q.binding,q.queue_id)=(s.tenant_id,s.binding,s.queue_id)
        WHERE (s.tenant_id,s.binding,s.queue_id,q.callback_task)=(NEW.tenant_id,NEW.binding,NEW.queue_id,NEW.interaction_id)
          AND q.recipient_kind='private_sip' AND q.confirmed_at>=s.enrolled_at AND q.inbound_ended_at IS NOT NULL
          AND q.booking_cancelled_at IS NULL AND s.state='active' AND s.expires_at>=NEW.deadline;
        IF FOUND THEN RETURN NEW; END IF;
    END IF;
    RAISE EXCEPTION 'private station not accepting reservations' USING ERRCODE='23514',CONSTRAINT='callback_service_unavailable';
END $enqueue$;

-- An outbox row alone never authorizes a call. Lock the current assignment,
-- original browser session, independent station claim and pre-bridge leg pair
-- at each handoff. The service roles cannot manufacture any of this evidence.
CREATE FUNCTION v2_voice.callback_service_live(t uuid,s uuid,a uuid)
RETURNS TABLE(sl uuid,rl uuid,core uuid,cutoff timestamptz,destination text)
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $live$
DECLARE scope record;
BEGIN
    SELECT j.station_leg,j.recipient_leg,c.switch_core,r.deadline,n.target,r.agent_id,r.session_hash INTO scope
    FROM v2_voice.callback_service_stations n
    JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id)=(t,n.runtime_id,n.binding,n.queue_id)
    JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(t,n.binding,n.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(t,n.binding,n.queue_id,v.observation_id)
    JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.binding,r.queue_id)=(t,a,n.binding,n.queue_id)
    JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding,q.queue_id)=(t,r.interaction_id,n.binding,n.queue_id)
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id)=(t,r.interaction_id,n.queue_id,q.source_task)
    JOIN v2_routing.agent_state h ON (h.tenant_id,h.agent_id)=(t,r.agent_id)
    JOIN v2_routing.queue_members m ON (m.tenant_id,m.queue_id,m.agent_id)=(t,n.queue_id,r.agent_id)
    JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.binding,c.queue_id,c.deadline)
        =(t,a,n.runtime_id,n.binding,n.queue_id,r.deadline)
    JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id)=(t,a)
    WHERE (n.tenant_id,n.station_id)=(t,s) AND n.state='active' AND n.expires_at>=r.deadline
      AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_reservations AND b.local_callback_offers
      AND o.opened_at IS NOT NULL AND o.retired_at IS NULL AND v.retired_at IS NULL AND v.drained_at IS NULL
      AND q.recipient_kind='private_sip' AND q.confirmed_at>=n.enrolled_at AND q.inbound_ended_at IS NOT NULL
      AND q.booking_cancelled_at IS NULL AND (q.booked_for IS NULL OR q.booking_admitted_at IS NOT NULL)
      AND (i.work_kind,i.external_id,i.state,i.assigned_agent_id,i.revision)=('callback','callback:'||q.id::text,'callback_reserved',r.agent_id,r.offer_revision+1)
      AND h.available AND r.state='reserved' AND r.deadline<=clock_timestamp()+interval '30 seconds'
      AND (c.switch_core,c.adapter_boot,c.observation_id)=(v.switch_core,v.adapter_boot,o.id)
      AND c.issued_at>=n.enrolled_at AND c.stop_reason IS NULL AND c.settled_at IS NULL
      AND j.park_at>=c.issued_at AND j.claimed_at<=clock_timestamp()
      AND j.bridge_claimed_at IS NULL AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
    FOR SHARE OF v,b,o,r,i,h,m,c,j;
    IF FOUND AND v2_identity.lock_agent_session(t,scope.agent_id,scope.session_hash) AND scope.deadline>clock_timestamp() THEN
        RETURN QUERY SELECT scope.station_leg,scope.recipient_leg,scope.switch_core,scope.deadline,scope.target;
    END IF;
END $live$;

CREATE FUNCTION v2_voice.callback_service_poll(t uuid,s uuid,w uuid)
RETURNS TABLE(attempt_id uuid,epoch bigint,station_leg uuid,recipient_leg uuid,switch_core uuid,deadline timestamptz,target text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='500ms' AS $poll$
DECLARE job record; proof record;
BEGIN
    IF session_user<>'v2_callback_service_worker' OR w IS NULL OR w='00000000-0000-0000-0000-000000000000'
        OR NOT EXISTS(SELECT FROM pg_roles WHERE rolname=session_user AND rolcanlogin) THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',t::text,true);
    PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
    UPDATE v2_voice.callback_service_outbox x SET state='cancelled'
    WHERE (x.tenant_id,x.station_id)=(t,s) AND x.state IN ('leased','queued')
      AND (x.deadline<=clock_timestamp() OR NOT EXISTS(SELECT FROM v2_voice.callback_reservations r
        WHERE (r.tenant_id,r.attempt_id,r.state)=(t,x.attempt_id,'reserved')));
    IF EXISTS(SELECT FROM v2_voice.callback_service_outbox x WHERE (x.tenant_id,x.station_id)=(t,s)
        AND (x.state IN ('intent','consumed','unknown') OR (x.state='leased' AND x.lease_until>clock_timestamp()))) THEN RETURN; END IF;
    SELECT x.* INTO job FROM v2_voice.callback_service_outbox x
    WHERE (x.tenant_id,x.station_id)=(t,s) AND x.state IN ('queued','leased')
    ORDER BY x.state='leased' DESC,x.deadline,x.attempt_id LIMIT 1 FOR UPDATE;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT * INTO proof FROM v2_voice.callback_service_live(t,s,job.attempt_id);
    IF NOT FOUND OR job.deadline<>proof.cutoff THEN RETURN; END IF;
    RETURN QUERY UPDATE v2_voice.callback_service_outbox x SET state='leased',worker_id=w,epoch=x.epoch+1,
      lease_until=least(x.deadline,clock_timestamp()+interval '5 seconds'),
      station_leg=proof.sl,recipient_leg=proof.rl,switch_core=proof.core
    WHERE (x.tenant_id,x.attempt_id)=(t,job.attempt_id)
    RETURNING x.attempt_id,x.epoch,x.station_leg,x.recipient_leg,x.switch_core,x.deadline,proof.destination;
END $poll$;

-- This internal helper executes only inside a scoped security definer.
CREATE FUNCTION v2_voice.callback_service_gate(t uuid,s uuid,w uuid,a uuid,e bigint,phase text,
    sl uuid DEFAULT NULL,rl uuid DEFAULT NULL,core uuid DEFAULT NULL,destination text DEFAULT NULL,cutoff timestamptz DEFAULT NULL)
RETURNS boolean LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $gate$
DECLARE job v2_voice.callback_service_outbox; proof record;
BEGIN
    PERFORM set_config('app.current_tenant',t::text,true);
    PERFORM set_config('synchronous_commit','on',true);
    PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
    SELECT x.* INTO job FROM v2_voice.callback_service_outbox x
    WHERE (x.tenant_id,x.station_id,x.worker_id,x.attempt_id,x.epoch)=(t,s,w,a,e) FOR UPDATE;
    IF NOT FOUND THEN RETURN false; END IF;
    IF phase='unknown' THEN
        UPDATE v2_voice.callback_service_outbox SET state='unknown'
        WHERE tenant_id=t AND attempt_id=a AND state IN ('intent','consumed','unknown');
        RETURN FOUND;
    END IF;
    IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname=session_user AND rolcanlogin)
       OR NOT EXISTS(SELECT FROM pg_roles WHERE rolname='v2_callback_service_worker' AND rolcanlogin)
       THEN RETURN false; END IF;
    IF job.state<>phase THEN RETURN false; END IF;
    SELECT * INTO proof FROM v2_voice.callback_service_live(t,s,a);
    IF NOT FOUND OR (job.station_leg,job.recipient_leg,job.switch_core,job.deadline)
        IS DISTINCT FROM (proof.sl,proof.rl,proof.core,proof.cutoff) THEN RETURN false; END IF;
    IF phase='consumed' THEN RETURN job.consumed_at IS NOT NULL AND job.deadline>clock_timestamp(); END IF;
    IF phase='intent' AND (sl,rl,core,destination,cutoff) IS DISTINCT FROM
      (proof.sl,proof.rl,proof.core,proof.destination,proof.cutoff) THEN RETURN false; END IF;
    UPDATE v2_voice.callback_service_outbox SET
      state=CASE WHEN phase='leased' THEN 'intent' ELSE 'consumed' END,
      intent_at=coalesce(intent_at,clock_timestamp()),
      consumed_at=CASE WHEN phase='intent' THEN clock_timestamp() END
    WHERE tenant_id=t AND attempt_id=a AND lease_until>clock_timestamp() AND deadline>clock_timestamp();
    RETURN FOUND;
END $gate$;

CREATE FUNCTION v2_voice.callback_service_intent(t uuid,s uuid,w uuid,a uuid,e bigint)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='500ms' AS $intent$
BEGIN
    IF session_user<>'v2_callback_service_worker' THEN RETURN false; END IF;
    RETURN v2_voice.callback_service_gate(t,s,w,a,e,'leased');
END $intent$;
CREATE FUNCTION v2_voice.callback_service_unknown(t uuid,s uuid,w uuid,a uuid,e bigint)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='500ms' AS $unknown$
BEGIN
    IF session_user<>'v2_callback_service_worker' THEN RETURN false; END IF;
    RETURN v2_voice.callback_service_gate(t,s,w,a,e,'unknown');
END $unknown$;
CREATE FUNCTION v2_voice.callback_service_consume(t uuid,s uuid,w uuid,a uuid,e bigint,
    sl uuid,rl uuid,core uuid,destination text,cutoff timestamptz)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='500ms' AS $consume$
BEGIN
    IF session_user<>'v2_callback_service_receiver' THEN RETURN false; END IF;
    RETURN v2_voice.callback_service_gate(t,s,w,a,e,'intent',sl,rl,core,destination,cutoff);
END $consume$;
CREATE FUNCTION v2_voice.callback_service_authorized(t uuid,s uuid,w uuid,a uuid,e bigint)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='500ms' AS $authorized$
BEGIN
    IF session_user<>'v2_callback_service_receiver' THEN RETURN false; END IF;
    RETURN v2_voice.callback_service_gate(t,s,w,a,e,'consumed');
END $authorized$;

CREATE FUNCTION v2_voice.callback_service_reconcile(t uuid,s uuid)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='500ms' AS $reconcile$
DECLARE job v2_voice.callback_service_outbox;
BEGIN
    IF session_user<>'v2_callback_service_worker' THEN RAISE insufficient_privilege; END IF;
    PERFORM set_config('app.current_tenant',t::text,true);
    PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
    SELECT * INTO job FROM v2_voice.callback_service_outbox
    WHERE tenant_id=t AND station_id=s AND state IN ('intent','consumed','unknown') FOR UPDATE;
    IF NOT FOUND THEN RETURN 'idle'; END IF;
    IF EXISTS(
        SELECT FROM v2_voice.callback_service_stations n
        JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.binding,c.queue_id)
          =(t,job.attempt_id,n.runtime_id,n.binding,n.queue_id)
        JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id)=(t,job.attempt_id)
        WHERE (n.tenant_id,n.station_id)=(t,s) AND c.settlement_kind='station-terminal' AND c.settled_at IS NOT NULL
          AND (c.station_leg,c.switch_core,c.deadline)=(job.station_leg,job.switch_core,job.deadline)
          AND (j.station_leg,j.recipient_leg)=(job.station_leg,job.recipient_leg)
          AND j.finalized_at IS NOT NULL AND j.final_outcome IN ('bridged','no-bridge')
          AND j.station_terminal_seq IS NOT NULL AND j.recipient_terminal_seq IS NOT NULL
          AND j.station_terminal_at>=job.intent_at AND j.recipient_terminal_at>=job.intent_at
          AND c.evidence_at=j.station_terminal_at
    ) THEN
        UPDATE v2_voice.callback_service_outbox SET state='settled',settled_at=clock_timestamp()
        WHERE tenant_id=t AND attempt_id=job.attempt_id;
        RETURN 'settled';
    END IF;
    IF job.state='unknown' THEN RETURN 'unknown'; END IF;
    IF job.deadline<=clock_timestamp() OR (job.state='intent' AND job.lease_until<=clock_timestamp()) THEN
        UPDATE v2_voice.callback_service_outbox SET state='unknown' WHERE tenant_id=t AND attempt_id=job.attempt_id;
        RETURN 'unknown';
    END IF;
    RETURN 'pending';
END $reconcile$;

REVOKE ALL ON FUNCTION v2_voice.callback_service_recipient(uuid,uuid,uuid),
    v2_voice.callback_service_enqueue(),
    v2_voice.callback_service_live(uuid,uuid,uuid),
    v2_voice.callback_service_gate(uuid,uuid,uuid,uuid,bigint,text,uuid,uuid,uuid,text,timestamptz),
    v2_voice.callback_service_poll(uuid,uuid,uuid),
    v2_voice.callback_service_intent(uuid,uuid,uuid,uuid,bigint),
    v2_voice.callback_service_unknown(uuid,uuid,uuid,uuid,bigint),
    v2_voice.callback_service_consume(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text,timestamptz),
    v2_voice.callback_service_authorized(uuid,uuid,uuid,uuid,bigint),
    v2_voice.callback_service_reconcile(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.callback_service_recipient(uuid,uuid,uuid) TO v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.callback_service_poll(uuid,uuid,uuid),
    v2_voice.callback_service_intent(uuid,uuid,uuid,uuid,bigint),
    v2_voice.callback_service_unknown(uuid,uuid,uuid,uuid,bigint),
    v2_voice.callback_service_reconcile(uuid,uuid) TO v2_callback_service_worker;
GRANT EXECUTE ON FUNCTION v2_voice.callback_service_consume(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text,timestamptz),
    v2_voice.callback_service_authorized(uuid,uuid,uuid,uuid,bigint) TO v2_callback_service_receiver;
DO $owners$
DECLARE fn regprocedure;
BEGIN
    FOR fn IN SELECT oid::regprocedure FROM pg_proc WHERE pronamespace='v2_voice'::regnamespace
        AND starts_with(proname,'callback_service_') AND proname NOT IN ('callback_service_enroll','callback_service_state')
    LOOP
        EXECUTE format('ALTER FUNCTION %s OWNER TO v2_callback_service_definer',fn);
    END LOOP;
END $owners$;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_service_definer;
CREATE TRIGGER callback_service_enqueue AFTER INSERT ON v2_voice.callback_reservations
    FOR EACH ROW EXECUTE FUNCTION v2_voice.callback_service_enqueue();
