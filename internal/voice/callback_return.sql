-- Apply after the C14 service, inside the release transaction. Existing
-- fixture requests stay unchanged and cannot acquire a private destination.
DO $$ BEGIN
 IF session_user<>'v2_bootstrap' OR current_user<>session_user OR current_database()<>'poutine_v2'
 OR EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
 OR EXISTS(SELECT FROM v2_voice.callback_service_stations)
 OR EXISTS(SELECT FROM v2_voice.callback_requests WHERE recipient_kind='private_sip')
 THEN RAISE EXCEPTION 'private return routing requires a drained, uncommissioned service'; END IF;
END $$;

CREATE TABLE v2_voice.callback_return_routes(
 tenant_id uuid NOT NULL,
 binding uuid NOT NULL,
 queue_id uuid NOT NULL,
 route_id uuid NOT NULL DEFAULT gen_random_uuid(),
 identity_id uuid NOT NULL CHECK(identity_id<>'00000000-0000-0000-0000-000000000000'),
 target text NOT NULL CHECK(target ~ '^sip:[0-9]{2,12}@[0-9]{1,3}([.][0-9]{1,3}){3}:5060$'
 AND split_part(split_part(target,'@',2),':',1)=host(split_part(split_part(target,'@',2),':',1)::inet)
 AND split_part(split_part(target,'@',2),':',1)::inet <<= ANY(ARRAY['10.0.0.0/8','172.16.0.0/12','192.168.0.0/16']::inet[])),
 enrolled_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 revoked_at timestamptz,
 PRIMARY KEY(tenant_id,binding,queue_id,route_id),
 FOREIGN KEY(tenant_id,binding,queue_id) REFERENCES v2_voice.bindings(tenant_id,generation,queue_id)
);
CREATE UNIQUE INDEX callback_return_active_identity ON v2_voice.callback_return_routes(tenant_id,binding,identity_id) WHERE revoked_at IS NULL;
ALTER TABLE v2_voice.callback_return_routes ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_return_routes FROM PUBLIC;
GRANT SELECT ON v2_voice.callback_return_routes TO v2_callback_service_definer;
CREATE POLICY callback_return_read ON v2_voice.callback_return_routes FOR SELECT TO v2_callback_service_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

ALTER TABLE v2_voice.calls ADD COLUMN callback_identity uuid;
ALTER TABLE v2_voice.callback_requests ADD COLUMN callback_return_route uuid,
 ADD FOREIGN KEY(tenant_id,binding,queue_id,callback_return_route) REFERENCES v2_voice.callback_return_routes(tenant_id,binding,queue_id,route_id),
 ADD CHECK((recipient_kind='private_sip')=(callback_return_route IS NOT NULL));
GRANT SELECT(tenant_id,binding,queue_id,id,state,callback_identity,deadline) ON v2_voice.calls TO v2_callback_service_definer;
CREATE POLICY callback_return_read ON v2_voice.calls FOR SELECT TO v2_callback_service_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE FUNCTION v2_voice.callback_return_immutable() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF TG_TABLE_NAME='callback_return_routes' AND TG_OP='UPDATE' THEN
   IF OLD.revoked_at IS NULL AND NEW.revoked_at IS NOT NULL AND
    (to_jsonb(OLD)-'revoked_at')=(to_jsonb(NEW)-'revoked_at') THEN RETURN NEW; END IF;
 END IF;
 RAISE EXCEPTION 'callback return identity is immutable' USING ERRCODE='23514';
END $$;
REVOKE ALL ON FUNCTION v2_voice.callback_return_immutable() FROM PUBLIC;
CREATE TRIGGER return_immutable BEFORE UPDATE OR DELETE ON v2_voice.callback_return_routes FOR EACH ROW EXECUTE FUNCTION v2_voice.callback_return_immutable();
CREATE TRIGGER return_immutable BEFORE UPDATE OF callback_identity ON v2_voice.calls FOR EACH ROW EXECUTE FUNCTION v2_voice.callback_return_immutable();
CREATE TRIGGER return_immutable BEFORE UPDATE OF callback_return_route,recipient_kind ON v2_voice.callback_requests FOR EACH ROW EXECUTE FUNCTION v2_voice.callback_return_immutable();

-- Resolve at original conversion and retain this exact version across retries.
-- Reassigning an address never changes an existing booking's destination.
CREATE FUNCTION v2_voice.callback_return_lookup(t uuid,b uuid,q uuid,c uuid) RETURNS uuid
LANGUAGE sql SET search_path=pg_catalog AS $$
 SELECT d.route_id FROM v2_voice.calls x
 JOIN v2_voice.callback_return_routes d ON (d.tenant_id,d.binding,d.queue_id,d.identity_id)=(x.tenant_id,x.binding,x.queue_id,x.callback_identity)
 WHERE (x.tenant_id,x.binding,x.queue_id,x.id)=(t,b,q,c) AND x.state='parked' AND x.deadline>clock_timestamp()
 AND d.revoked_at IS NULL AND v2_voice.callback_service_recipient(t,b,q)
$$;
CREATE FUNCTION v2_voice.callback_return_ready(t uuid,b uuid,q uuid,c uuid) RETURNS boolean
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT v2_voice.callback_return_lookup(t,b,q,c) IS NOT NULL
$$;
CREATE FUNCTION v2_voice.callback_return_bind() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF NEW.callback_return_route IS NOT NULL THEN RAISE EXCEPTION 'return route cannot be supplied'; END IF;
 IF NEW.recipient_kind='private_sip' THEN
   PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text,963634));
   NEW.callback_return_route:=v2_voice.callback_return_lookup(NEW.tenant_id,NEW.binding,NEW.queue_id,NEW.call_id);
   IF NEW.callback_return_route IS NULL THEN RAISE EXCEPTION 'return identity unavailable' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_voice.callback_return_lookup(uuid,uuid,uuid,uuid),v2_voice.callback_return_ready(uuid,uuid,uuid,uuid),v2_voice.callback_return_bind() FROM PUBLIC;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_service_definer;
ALTER FUNCTION v2_voice.callback_return_lookup(uuid,uuid,uuid,uuid) OWNER TO v2_callback_service_definer;
ALTER FUNCTION v2_voice.callback_return_ready(uuid,uuid,uuid,uuid) OWNER TO v2_callback_service_definer;
ALTER FUNCTION v2_voice.callback_return_bind() OWNER TO v2_callback_service_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_service_definer;
GRANT EXECUTE ON FUNCTION v2_voice.callback_return_ready(uuid,uuid,uuid,uuid) TO v2_routing;
CREATE TRIGGER callback_return_bind BEFORE INSERT ON v2_voice.callback_requests FOR EACH ROW EXECUTE FUNCTION v2_voice.callback_return_bind();

CREATE OR REPLACE FUNCTION v2_voice.callback_service_live(t uuid,s uuid,a uuid)
RETURNS TABLE(sl uuid,rl uuid,core uuid,cutoff timestamptz,destination text)
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $live$
DECLARE scope record;
BEGIN
    SELECT j.station_leg,j.recipient_leg,c.switch_core,r.deadline,d.target,r.agent_id,r.session_hash INTO scope
    FROM v2_voice.callback_service_stations n
    JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id)=(t,n.runtime_id,n.binding,n.queue_id)
    JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(t,n.binding,n.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(t,n.binding,n.queue_id,v.observation_id)
    JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.binding,r.queue_id)=(t,a,n.binding,n.queue_id)
    JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding,q.queue_id)=(t,r.interaction_id,n.binding,n.queue_id)
    JOIN v2_voice.callback_return_routes d ON (d.tenant_id,d.binding,d.queue_id,d.route_id)=(t,n.binding,n.queue_id,q.callback_return_route) AND d.revoked_at IS NULL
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
