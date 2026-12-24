-- C28. Requires the exact predecessor catalog. No principal receives dialing authority.
CREATE TABLE v2_voice.callback_connected_authority_v2(
 tenant_id uuid NOT NULL,station_id uuid NOT NULL,runtime_id uuid NOT NULL,
 adapter_boot uuid NOT NULL,switch_core uuid NOT NULL,enabled_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,station_id),
 FOREIGN KEY(tenant_id,station_id) REFERENCES v2_voice.callback_service_stations(tenant_id,station_id),
 FOREIGN KEY(tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id)
);
REVOKE ALL ON v2_voice.callback_connected_authority_v2 FROM PUBLIC;
ALTER TABLE v2_voice.callback_connected_authority_v2 ENABLE ROW LEVEL SECURITY;
CREATE POLICY connected_scope ON v2_voice.callback_connected_authority_v2 FOR SELECT TO v2_callback_service_definer
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT SELECT ON v2_voice.callback_connected_authority_v2 TO v2_callback_service_definer;
GRANT SELECT(tenant_id,user_id,token_hash,expires_at) ON v2_identity.sessions TO v2_callback_service_definer;
CREATE POLICY connected_expiry ON v2_identity.sessions FOR SELECT TO v2_callback_service_definer
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_service_definer,v2_callback_deferral_source_definer;

CREATE FUNCTION v2_voice.connected_limit_v2(t uuid,a uuid)
RETURNS timestamptz LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET lock_timeout='250ms' AS $limit$
 SELECT least(x.deadline+interval '15 minutes',s.expires_at,u.expires_at)
 FROM v2_voice.callback_service_outbox x
 JOIN v2_voice.callback_service_stations s USING(tenant_id,station_id)
 JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.switch_core)=(t,s.runtime_id,x.switch_core)
 JOIN v2_voice.callback_connected_authority_v2 m ON (m.tenant_id,m.station_id,m.runtime_id,m.adapter_boot,m.switch_core)
  =(t,s.station_id,v.runtime_id,v.adapter_boot,v.switch_core)
 JOIN v2_voice.callback_reservations b ON (b.tenant_id,b.attempt_id,b.binding,b.queue_id,b.deadline)=(t,a,s.binding,s.queue_id,x.deadline)
 JOIN v2_identity.sessions u ON (u.tenant_id,u.user_id,u.token_hash)=(t,b.agent_id,b.session_hash)
 JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding,q.queue_id)=(t,b.interaction_id,s.binding,s.queue_id)
 JOIN v2_voice.callback_return_routes d ON (d.tenant_id,d.binding,d.queue_id,d.route_id)=(t,s.binding,s.queue_id,q.callback_return_route)
 JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.deadline)
  =(t,a,v.runtime_id,v.switch_core,v.adapter_boot,x.deadline)
 JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot)=(t,a,v.runtime_id,v.adapter_boot)
 JOIN v2_voice.callback_browser_link_epochs e ON e.tenant_id=t AND e.epoch=l.bound_epoch
 JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.bridge_claimed_at)
  =(t,a,x.station_leg,x.recipient_leg,x.consumed_at)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.assigned_agent_id,i.revision)=(t,b.interaction_id,b.agent_id,b.offer_revision+2)
 WHERE t=nullif(current_setting('app.current_tenant',true),'')::uuid
 AND (x.tenant_id,x.attempt_id,x.state)=(t,a,'consumed') AND x.consumed_at>=m.enabled_at
 AND q.recipient_kind='private_sip' AND q.confirmed_at>=s.enrolled_at AND q.inbound_ended_at IS NOT NULL
 AND q.booking_cancelled_at IS NULL AND d.revoked_at IS NULL
 AND (q.booked_for IS NULL OR q.booking_admitted_at IS NOT NULL)
 AND v2_voice.callback_service_recipient(t,s.binding,s.queue_id)
 AND c.stop_reason IS NULL AND c.settled_at IS NULL
 AND l.enabled AND l.not_after>=x.deadline AND l.claim_proof_digest IS NOT NULL
 AND b.state='connected' AND i.state='callback_active'
 AND j.bridge_seq IS NOT NULL AND j.bridge_at>=x.consumed_at AND j.bridge_at<least(x.deadline,l.ready_until)
 AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
 AND least(x.deadline+interval '15 minutes',s.expires_at,u.expires_at)>clock_timestamp()
 AND v2_identity.lock_agent_session(t,b.agent_id,b.session_hash)
$limit$;
ALTER FUNCTION v2_voice.connected_limit_v2(uuid,uuid) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.connected_limit_v2(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.connected_limit_v2(uuid,uuid) TO v2_callback_deferral_source_definer;

CREATE FUNCTION v2_voice.connected_custody_v2(t uuid,s uuid,w uuid,a uuid,e bigint,core uuid,boot uuid,station uuid,recipient uuid)
RETURNS TABLE(connected_until timestamptz) LANGUAGE plpgsql SECURITY DEFINER
 SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $check$
BEGIN
 IF session_user<>'v2_callback_service_receiver' THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM FROM v2_voice.callback_service_outbox x JOIN v2_voice.callback_station_claims c USING(tenant_id,attempt_id)
 WHERE (x.tenant_id,x.station_id,x.worker_id,x.attempt_id,x.epoch,x.switch_core,c.adapter_boot,x.station_leg,x.recipient_leg)
  =(t,s,w,a,e,core,boot,station,recipient);
 IF NOT FOUND THEN RETURN; END IF;
 connected_until:=v2_voice.connected_limit_v2(t,a);
 IF connected_until>clock_timestamp() THEN RETURN NEXT; END IF;
END $check$;
ALTER FUNCTION v2_voice.connected_custody_v2(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,uuid) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.connected_custody_v2(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.connected_custody_v2(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,uuid) TO v2_callback_service_receiver;

-- Build separate entry points from the pinned C26 bodies. Admission and legacy
-- permissions remain unchanged. No renewal changes any original timestamps.
DO $derive$
DECLARE x record; ddl text; orig text;
BEGIN
 FOR x IN SELECT * FROM (VALUES
 ('private_station_connected','station_connected_v2','bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,bytea','v2_callback_service_definer','v2_callback_browser_link_runtime'),
 ('request_private_end','request_connected_end_v2','uuid,uuid,uuid,uuid,bigint,uuid,bytea','v2_callback_service_definer','v2_routing'),
 ('read_private_pause','read_connected_pause_v2','uuid,uuid,uuid,uuid,uuid,bigint,bytea','v2_callback_deferral_source_definer','v2_routing'),
 ('apply_private_pause','apply_connected_pause_v2','uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,bytea,text,uuid,text,text,integer','v2_callback_deferral_source_definer','v2_routing')
 ) AS names(oldname,newname,args,ownername,actor) LOOP
   SELECT pg_get_functiondef(oid) INTO STRICT orig FROM pg_proc WHERE oid=('v2_voice.'||x.oldname||'('||x.args||')')::regprocedure
    AND proowner=x.ownername::regrole AND prosecdef;
   ddl:=replace(orig,'CREATE OR REPLACE FUNCTION v2_voice.'||x.oldname,'CREATE FUNCTION v2_voice.'||x.newname);
   IF ddl=orig THEN RAISE EXCEPTION 'connected predecessor mismatch'; END IF;
   orig:=ddl;
   CASE x.newname
   WHEN 'station_connected_v2' THEN
     ddl:=replace(ddl,'IF NOT v2_voice.private_station_current(t,a,r) THEN RETURN; END IF;',
     'connected_until:=v2_voice.connected_limit_v2(t,a); IF connected_until IS NULL THEN RETURN; END IF;');
     ddl:=replace(ddl,'l.adapter_grant_id,x.deadline FROM','l.adapter_grant_id,connected_until FROM');
   WHEN 'request_connected_end_v2' THEN
     ddl:=replace(ddl,'limit_at:=least(limit_at,stamp+', 'limit_at:=v2_voice.connected_limit_v2(t,a); IF limit_at IS NULL THEN RETURN; END IF; limit_at:=least(limit_at,stamp+');
   WHEN 'read_connected_pause_v2' THEN
     ddl:=replace(ddl,'x.deadline>clock_timestamp()','v2_voice.connected_limit_v2(t,a)>clock_timestamp()');
   WHEN 'apply_connected_pause_v2' THEN
     ddl:=replace(ddl,'v2_voice.read_private_pause(','v2_voice.read_connected_pause_v2(');
     ddl:=replace(ddl,'v2_voice.request_private_end(','v2_voice.request_connected_end_v2(');
   END CASE;
   IF ddl=orig THEN RAISE EXCEPTION 'connected successor mismatch'; END IF;
   EXECUTE ddl;
   EXECUTE format('ALTER FUNCTION v2_voice.%I(%s) OWNER TO %I',x.newname,x.args,x.ownername);
   EXECUTE format('REVOKE ALL ON FUNCTION v2_voice.%I(%s) FROM PUBLIC',x.newname,x.args);
   EXECUTE format('GRANT EXECUTE ON FUNCTION v2_voice.%I(%s) TO %I',x.newname,x.args,x.actor);
 END LOOP;
END $derive$;
GRANT EXECUTE ON FUNCTION v2_voice.request_connected_end_v2(uuid,uuid,uuid,uuid,bigint,uuid,bytea) TO v2_callback_deferral_source_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_service_definer,v2_callback_deferral_source_definer;

-- Under the original serialization key, allow only a witnessed, still-owned
-- bridge to stay pending. Never recover an unknown outcome by calling again.
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_service_definer;
CREATE FUNCTION v2_voice.connected_reconcile_v2(t uuid,s uuid)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='500ms' AS $reconcile$
DECLARE a uuid;
BEGIN
 IF session_user<>'v2_callback_service_worker' THEN RAISE insufficient_privilege; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 SELECT x.attempt_id INTO a FROM v2_voice.callback_service_outbox x
 WHERE (x.tenant_id,x.station_id,x.state)=(t,s,'consumed') FOR UPDATE;
 IF FOUND AND v2_voice.connected_limit_v2(t,a)>clock_timestamp() THEN RETURN 'pending'; END IF;
 RETURN v2_voice.callback_service_reconcile(t,s);
END $reconcile$;
ALTER FUNCTION v2_voice.connected_reconcile_v2(uuid,uuid) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.connected_reconcile_v2(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.connected_reconcile_v2(uuid,uuid) TO v2_callback_service_worker;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_service_definer;
