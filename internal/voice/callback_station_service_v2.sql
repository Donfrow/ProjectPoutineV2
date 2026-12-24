-- Run in one transaction after C14 and the sealed browser/station modules.
-- No logins, credentials, route activation or capability tokens installed here.
DO $pre$
BEGIN
 IF session_user<>'v2_bootstrap' OR current_user<>session_user OR current_database()<>'poutine_v2'
 OR EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
 OR EXISTS(SELECT FROM v2_voice.callback_service_stations WHERE state<>'revoked')
 THEN RAISE EXCEPTION 'private station requires drained migration target'; END IF;
END $pre$;
CREATE ROLE v2_callback_native_witness NOLOGIN NOINHERIT;
GRANT USAGE ON SCHEMA v2_voice TO v2_callback_native_witness;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_service_definer,v2_callback_station_service_claim_definer;

-- Every private attempt must already belong to the outbox created by the
-- reservation trigger. Session, queue membership and lease checks remain in
-- the installed browser and claim functions.
CREATE FUNCTION v2_voice.private_station_current(t uuid,a uuid,r uuid)
RETURNS boolean LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $current$
 SELECT t=nullif(current_setting('app.current_tenant',true),'')::uuid AND EXISTS(
 SELECT FROM v2_voice.callback_service_stations s
 JOIN v2_voice.callback_service_outbox x USING(tenant_id,station_id)
 JOIN v2_voice.callback_reservations b ON (b.tenant_id,b.attempt_id,b.binding,b.queue_id,b.deadline)=(t,a,s.binding,s.queue_id,x.deadline)
 JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding,q.queue_id)=(t,b.interaction_id,s.binding,s.queue_id)
 WHERE (s.tenant_id,s.runtime_id,x.attempt_id)=(t,r,a) AND s.state='active' AND s.expires_at>=x.deadline
 AND x.deadline>clock_timestamp() AND x.state IN ('queued','leased','intent','consumed')
 AND q.recipient_kind='private_sip' AND q.confirmed_at>=s.enrolled_at AND q.inbound_ended_at IS NOT NULL
 AND q.booking_cancelled_at IS NULL AND (q.booked_for IS NULL OR q.booking_admitted_at IS NOT NULL)
 AND v2_voice.callback_service_recipient(t,s.binding,s.queue_id))
$current$;
ALTER FUNCTION v2_voice.private_station_current(uuid,uuid,uuid) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.private_station_current(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.private_station_current(uuid,uuid,uuid) TO v2_callback_browser_link_definer,v2_callback_station_service_claim_definer;

-- The pinned browser projection retains its legacy path. Private claims use
-- distinct names, no unlinked overload and no fixture fallback.
DO $adapt$
DECLARE spec record; f record; ddl text;
BEGIN
 FOR spec IN SELECT * FROM (VALUES
 ('callback_browser_station_link_current_scope','uuid,uuid,uuid,bigint,boolean','v2_callback_browser_link_definer','19881ad6658f732e3ae66daf00aa041dbb63e9ab29c7f2d304671533977cbaff'),
 ('claim_callback_station_service','bytea,uuid,uuid,uuid,uuid,bigint,bytea','v2_callback_station_service_claim_definer','d4b5168ed758756a651371e87c53908f399c77030e135b4e350e7b61b6b504be'),
 ('claim_callback_station_service_v2','bytea,uuid,uuid,uuid,uuid,bigint,bytea','v2_callback_station_service_claim_definer','85fb918751b639edbdf1e354c80e1f30e564738edd6fb06e594f73ef93902eb6')
 ) AS m(name,args,owner_name,digest)
 LOOP
  SELECT p.* INTO STRICT f FROM pg_proc p WHERE p.oid=format('v2_voice.%s(%s)',spec.name,spec.args)::regprocedure;
  IF f.proowner<>spec.owner_name::regrole OR encode(sha256(convert_to(replace(f.prosrc,chr(13),''),'UTF8')),'hex')<>spec.digest THEN
    RAISE EXCEPTION 'unexpected protected station function %',spec.name;
  END IF;
  ddl:=pg_get_functiondef(f.oid);
  IF spec.name='callback_browser_station_link_current_scope' THEN
   ddl:=replace(ddl,'OR (p_owner_lease AND v2_voice.callback_browser_link_physical_hold', $q$OR (p_owner_lease AND q.recipient_kind='private_sip' AND v2_voice.private_station_current(p_tenant,p_attempt,p_runtime)) OR (p_owner_lease AND v2_voice.callback_browser_link_physical_hold$q$);
   ddl:=replace(ddl,$q$q.recipient_kind='local_fixture'$q$,$q$(q.recipient_kind='local_fixture' OR
       (q.recipient_kind='private_sip' AND v2_voice.private_station_current(p_tenant,p_attempt,p_runtime)))$q$);
  ELSE
   ddl:=replace(ddl,'CREATE OR REPLACE FUNCTION','CREATE FUNCTION');
   ddl:=replace(ddl,'v2_voice.claim_callback_station_service','v2_voice.claim_private_station');
   ddl:=replace(ddl,$q$q.recipient_kind='local_fixture'$q$,$q$q.recipient_kind='private_sip' AND provisioned.claim_mode='browser'
       AND v2_voice.private_station_current(p_tenant,p_attempt,p_runtime)$q$);
  END IF;
  EXECUTE ddl;
 END LOOP;
END $adapt$;
ALTER FUNCTION v2_voice.claim_private_station(bytea,uuid,uuid,uuid,uuid,bigint,bytea) OWNER TO v2_callback_station_service_claim_definer;
ALTER FUNCTION v2_voice.claim_private_station_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea) OWNER TO v2_callback_station_service_claim_definer;
REVOKE ALL ON FUNCTION v2_voice.claim_private_station(bytea,uuid,uuid,uuid,uuid,bigint,bytea),
 v2_voice.claim_private_station_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.claim_private_station_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea) TO v2_callback_station_service_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_station_service_claim_definer;

GRANT SELECT ON v2_voice.callback_browser_intents,v2_voice.callback_browser_station_links TO v2_callback_service_definer;
GRANT INSERT ON v2_voice.callback_station_service_intents,v2_voice.callback_station_service_grants,
 v2_voice.callback_browser_station_links,v2_voice.callback_joined_attempts TO v2_callback_service_definer;
GRANT UPDATE (station_leg,evidence_at,settled_at,settlement_kind) ON v2_voice.callback_station_claims TO v2_callback_service_definer;
GRANT UPDATE (bridge_claimed_at,bridge_seq,bridge_at,station_terminal_seq,station_terminal_at,
 recipient_terminal_seq,recipient_terminal_at,final_outcome) ON v2_voice.callback_joined_attempts TO v2_callback_service_definer;
DO $policies$
DECLARE rel regclass;
BEGIN
 FOREACH rel IN ARRAY ARRAY['v2_voice.callback_station_service_intents'::regclass,'v2_voice.callback_station_service_grants',
 'v2_voice.callback_browser_station_links','v2_voice.callback_joined_attempts'] LOOP
 EXECUTE format('CREATE POLICY private_station_insert ON %s FOR INSERT TO v2_callback_service_definer
 WITH CHECK(tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
 FOREACH rel IN ARRAY ARRAY['v2_voice.callback_browser_intents'::regclass,'v2_voice.callback_browser_station_links'] LOOP
 EXECUTE format('CREATE POLICY private_station_read ON %s FOR SELECT TO v2_callback_service_definer
 USING(tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
 FOREACH rel IN ARRAY ARRAY['v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'] LOOP
 EXECUTE format('CREATE POLICY private_station_write ON %s FOR UPDATE TO v2_callback_service_definer
 USING(tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)
 WITH CHECK(tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
END $policies$;

CREATE FUNCTION v2_voice.prepare_private_station(t uuid,a uuid,r uuid,agent uuid,session_digest bytea,req uuid,
  token_hash bytea,adapter_pin bytea,executor_pin bytea)
RETURNS TABLE(core uuid,observation uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $prepare$
DECLARE p record; stamp timestamptz;
BEGIN
 IF session_user<>'v2_callback_browser_link_control' OR adapter_pin=executor_pin OR octet_length(token_hash)<>32
 OR octet_length(adapter_pin)<>32 OR octet_length(executor_pin)<>32 THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 IF NOT v2_voice.private_station_current(t,a,r) OR NOT v2_identity.lock_agent_session(t,agent,session_digest) THEN RETURN; END IF;
 SELECT v.switch_core,v.adapter_boot,v.observation_id,b.deadline INTO p
 FROM v2_voice.callback_reservations b
 JOIN v2_voice.callback_browser_intents x ON (x.tenant_id,x.attempt_id,x.agent_id,x.session_hash,x.request_id,x.deadline)=(t,a,agent,session_digest,req,b.deadline)
 JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id)=(t,r,b.binding,b.queue_id)
 WHERE (b.tenant_id,b.attempt_id,b.agent_id,b.session_hash)=(t,a,agent,session_digest) AND b.state='reserved'
 AND v.retired_at IS NULL AND v.drained_at IS NULL FOR SHARE OF b,v;
 IF NOT FOUND THEN RETURN; END IF;
 stamp:=clock_timestamp();
 IF p.deadline<=stamp THEN RETURN; END IF;
 INSERT INTO v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled,evidence_version,claim_mode)
 VALUES(t,a,r,gen_random_uuid(),token_hash,true,2,'browser');
 INSERT INTO v2_voice.callback_station_service_grants(role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after)
 VALUES('v2_callback_station_service_executor'::regrole,executor_pin,t,a,r,'claim',true,stamp,p.deadline);
 INSERT INTO v2_voice.callback_browser_station_links(tenant_id,attempt_id,runtime_id,adapter_grant_id,adapter_boot,leaf_fingerprint,enabled,not_before,not_after)
 VALUES(t,a,r,gen_random_uuid(),p.adapter_boot,adapter_pin,true,stamp,p.deadline);
 RETURN QUERY SELECT p.switch_core,p.observation_id;
END $prepare$;
ALTER FUNCTION v2_voice.prepare_private_station(uuid,uuid,uuid,uuid,bytea,uuid,bytea,bytea,bytea) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.prepare_private_station(uuid,uuid,uuid,uuid,bytea,uuid,bytea,bytea,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.prepare_private_station(uuid,uuid,uuid,uuid,bytea,uuid,bytea,bytea,bytea) TO v2_callback_browser_link_control;
-- The independent read-only ESL observer obtains only the digest needed for
-- a signed guard-status request. It cannot mint a station or dial intent.
CREATE FUNCTION v2_voice.private_station_guard(t uuid,s uuid,a uuid,boot uuid,core uuid)
RETURNS TABLE(runtime uuid,digest text,ready_until timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' AS $guard$
BEGIN
 IF session_user NOT IN ('v2_callback_native_witness','v2_callback_service_receiver') THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 RETURN QUERY SELECT c.runtime_id,encode(c.token_digest,'hex'),l.ready_until
 FROM v2_voice.callback_station_claims c JOIN v2_voice.callback_service_stations n USING(tenant_id,runtime_id)
 JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot)=(t,a,c.runtime_id,boot)
 WHERE (c.tenant_id,c.attempt_id,c.adapter_boot,c.switch_core,n.station_id)=(t,a,boot,core,s)
 AND l.enabled AND l.ready_until>clock_timestamp() AND l.claim_proof_digest IS NOT NULL
 AND c.settled_at IS NULL AND c.stop_reason IS NULL AND v2_voice.private_station_current(t,a,c.runtime_id)
 AND (session_user='v2_callback_native_witness' OR EXISTS(
 SELECT FROM v2_voice.callback_service_outbox x WHERE (x.tenant_id,x.station_id,x.attempt_id,x.switch_core,x.state)
 =(t,s,a,core,'consumed') AND x.consumed_at IS NOT NULL));
END $guard$;

CREATE FUNCTION v2_voice.observe_private_station(t uuid,s uuid,a uuid,boot uuid,core uuid,kind text,
 leg uuid,peer uuid,seq bigint,observed timestamptz,commit_at timestamptz)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $observe$
DECLARE p record; j v2_voice.callback_joined_attempts; stamp timestamptz; recipient uuid;
BEGIN
 IF session_user<>'v2_callback_native_witness' OR seq IS NULL OR seq<=0 OR leg IS NULL OR leg=a OR
 leg='00000000-0000-0000-0000-000000000000' OR observed IS NULL OR NOT isfinite(observed) OR observed>clock_timestamp() THEN RETURN false; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 SELECT c.issued_at,c.deadline,c.stop_reason,c.runtime_id,c.settled_at,x.state,x.consumed_at,x.station_leg,x.recipient_leg,x.switch_core
 INTO p FROM v2_voice.callback_station_claims c
 JOIN v2_voice.callback_service_stations n ON (n.tenant_id,n.station_id,n.runtime_id,n.binding,n.queue_id)=(t,s,c.runtime_id,c.binding,c.queue_id)
 JOIN v2_voice.callback_service_outbox x ON (x.tenant_id,x.station_id,x.attempt_id,x.deadline)=(t,s,a,c.deadline)
 WHERE (c.tenant_id,c.attempt_id,c.switch_core,c.adapter_boot)=(t,a,core,boot)
 AND c.issued_at>=n.enrolled_at FOR UPDATE OF c,x;
 IF NOT FOUND OR p.settled_at IS NOT NULL OR observed<p.issued_at THEN RETURN false; END IF;
 stamp:=clock_timestamp();
 IF kind='park' THEN
   IF p.state<>'queued' OR p.stop_reason IS NOT NULL OR commit_at IS NULL OR NOT isfinite(commit_at)
    OR commit_at<p.issued_at OR commit_at>stamp OR stamp>=p.deadline OR peer IS NOT NULL
    OR NOT v2_voice.private_station_current(t,a,p.runtime_id)
    OR NOT EXISTS(SELECT FROM v2_voice.callback_browser_station_links l
      WHERE (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot)=(t,a,p.runtime_id,boot)
      AND l.enabled AND l.ready_at<=p.issued_at AND l.ready_until>stamp AND l.claim_proof_digest IS NOT NULL)
    THEN RETURN false; END IF;
   recipient:=gen_random_uuid();
   INSERT INTO v2_voice.private_station_custody VALUES(t,a,leg,recipient,seq,observed,stamp,commit_at);
   INSERT INTO v2_voice.callback_joined_attempts(tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
   VALUES(t,a,leg,recipient,seq,observed,stamp);
   RETURN FOUND;
 END IF;
 SELECT * INTO j FROM v2_voice.callback_joined_attempts WHERE tenant_id=t AND attempt_id=a FOR UPDATE;
 IF NOT FOUND OR j.finalized_at IS NOT NULL OR seq<=j.park_seq OR observed<j.claimed_at OR commit_at IS NOT NULL THEN RETURN false; END IF;
 IF p.consumed_at IS NULL THEN
   -- Before durable send intent only the parked station can exist. No
   -- recipient evidence may be fabricated to clear a lost send.
   IF kind='station' AND leg=j.station_leg AND p.state IN ('queued','leased','cancelled') AND j.bridge_seq IS NULL THEN
     UPDATE v2_voice.callback_joined_attempts SET station_terminal_seq=seq,station_terminal_at=observed WHERE tenant_id=t AND attempt_id=a;
     UPDATE v2_voice.callback_station_claims SET station_leg=leg,evidence_at=observed,settled_at=stamp,settlement_kind='station-terminal'
       WHERE tenant_id=t AND attempt_id=a;
     RETURN FOUND;
   END IF;
   RETURN false;
 END IF;
 IF p.state NOT IN ('consumed','unknown') OR (p.station_leg,p.recipient_leg,p.switch_core) IS DISTINCT FROM (j.station_leg,j.recipient_leg,core)
 OR observed<p.consumed_at THEN RETURN false; END IF;
 IF kind='bridge' AND ((leg,peer)=(j.station_leg,j.recipient_leg) OR (peer,leg)=(j.station_leg,j.recipient_leg))
   AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.bridge_seq IS NULL AND observed<p.deadline THEN
   UPDATE v2_voice.callback_joined_attempts SET bridge_claimed_at=p.consumed_at,bridge_seq=seq,bridge_at=observed
     WHERE tenant_id=t AND attempt_id=a;
   RETURN FOUND;
 END IF;
 IF peer IS NOT NULL OR seq<=j.bridge_seq OR observed<j.bridge_at THEN RETURN false; END IF;
 IF kind='station' AND leg=j.station_leg AND j.station_terminal_seq IS NULL THEN
    j.station_terminal_seq:=seq; j.station_terminal_at:=observed;
 ELSIF kind IN ('recipient','unanswered') AND leg=j.recipient_leg AND j.recipient_terminal_seq IS NULL
  AND ((kind='unanswered')=(j.bridge_seq IS NULL)) THEN
    j.recipient_terminal_seq:=seq; j.recipient_terminal_at:=observed;
 ELSE RETURN false; END IF;
 IF j.station_terminal_seq IS NOT NULL AND j.recipient_terminal_seq IS NOT NULL THEN
    j.final_outcome:=CASE WHEN j.bridge_seq IS NULL THEN 'no-bridge' ELSE 'bridged' END;
    j.finalized_at:=stamp;
    UPDATE v2_voice.callback_station_claims SET station_leg=j.station_leg,evidence_at=j.station_terminal_at,
       settled_at=stamp,settlement_kind='station-terminal' WHERE tenant_id=t AND attempt_id=a;
 END IF;
 UPDATE v2_voice.callback_joined_attempts SET station_terminal_seq=j.station_terminal_seq,station_terminal_at=j.station_terminal_at,
  recipient_terminal_seq=j.recipient_terminal_seq,recipient_terminal_at=j.recipient_terminal_at,
  final_outcome=j.final_outcome,finalized_at=j.finalized_at WHERE tenant_id=t AND attempt_id=a;
 RETURN FOUND;
END $observe$;
ALTER FUNCTION v2_voice.private_station_guard(uuid,uuid,uuid,uuid,uuid) OWNER TO v2_callback_service_definer;
ALTER FUNCTION v2_voice.observe_private_station(uuid,uuid,uuid,uuid,uuid,text,uuid,uuid,bigint,timestamptz,timestamptz) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.private_station_guard(uuid,uuid,uuid,uuid,uuid),
 v2_voice.observe_private_station(uuid,uuid,uuid,uuid,uuid,text,uuid,uuid,bigint,timestamptz,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.private_station_guard(uuid,uuid,uuid,uuid,uuid),
 v2_voice.observe_private_station(uuid,uuid,uuid,uuid,uuid,text,uuid,uuid,bigint,timestamptz,timestamptz) TO v2_callback_native_witness;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_service_definer;
GRANT EXECUTE ON FUNCTION v2_voice.private_station_guard(uuid,uuid,uuid,uuid,uuid) TO v2_callback_service_receiver;
-- Read-only owner and adapter continuations share the original checkout secret.
-- Private reads never extend the reservation deadline.
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_service_definer,v2_callback_browser_link_definer;
GRANT SELECT,INSERT,UPDATE(epoch) ON v2_voice.callback_browser_link_epochs TO v2_callback_service_definer;
CREATE POLICY private_epoch ON v2_voice.callback_browser_link_epochs TO v2_callback_service_definer
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE FUNCTION v2_voice.private_station_epoch(t uuid,r uuid,a uuid)
RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $epoch$
DECLARE n bigint;
BEGIN
 IF session_user<>'v2_callback_browser_link_control' THEN RETURN NULL; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 IF NOT v2_voice.private_station_current(t,a,r) OR EXISTS(SELECT FROM v2_voice.callback_service_outbox
   WHERE tenant_id=t AND state IN ('intent','consumed','unknown')) THEN RETURN NULL; END IF;
 INSERT INTO v2_voice.callback_browser_link_epochs AS e(tenant_id,epoch) VALUES(t,1)
 ON CONFLICT(tenant_id) DO UPDATE SET epoch=e.epoch+1 WHERE e.control_role_oid=session_user::regrole
 RETURNING epoch INTO n;
 RETURN n;
END $epoch$;
ALTER FUNCTION v2_voice.private_station_epoch(uuid,uuid,uuid) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.private_station_epoch(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.private_station_epoch(uuid,uuid,uuid) TO v2_callback_browser_link_control;

CREATE FUNCTION v2_voice.private_station_media(pin bytea,t uuid,a uuid,r uuid,req uuid,rev bigint,g uuid,boot uuid,
 generation bigint,action text,lease bytea,digest bytea,agent uuid,owner_hash bytea,interaction uuid)
RETURNS TABLE(outcome text,ready_until timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $media$
BEGIN
 IF session_user<>'v2_callback_browser_link_runtime' OR action NOT IN ('authorize','checkout','answer','ready','lease','owner-lease') THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 IF NOT v2_voice.private_station_current(t,a,r) THEN RETURN; END IF;
 IF action='owner-lease' AND NOT EXISTS(SELECT FROM v2_voice.callback_browser_intents i WHERE
  (i.tenant_id,i.attempt_id,i.agent_id,i.session_hash,i.interaction_id)=(t,a,agent,owner_hash,interaction)) THEN RETURN; END IF;
 RETURN QUERY SELECT * FROM v2_voice.callback_browser_station_link(pin,t,a,r,req,rev,g,boot,generation,action,lease,digest);
END $media$;
ALTER FUNCTION v2_voice.private_station_media(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid) OWNER TO v2_callback_browser_link_definer;
REVOKE ALL ON FUNCTION v2_voice.private_station_media(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.private_station_media(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid) TO v2_callback_browser_link_runtime;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_browser_link_definer;

CREATE FUNCTION v2_voice.private_station_connected(pin bytea,t uuid,a uuid,r uuid,req uuid,rev bigint,g uuid,boot uuid,
 generation bigint,lease bytea)
RETURNS TABLE(lease_id uuid,connected_until timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $connected$
BEGIN
 IF session_user<>'v2_callback_browser_link_runtime' OR octet_length(lease)<>32 THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 IF NOT v2_voice.private_station_current(t,a,r) THEN RETURN; END IF;
 RETURN QUERY SELECT l.adapter_grant_id,x.deadline FROM v2_voice.callback_browser_station_links l
 JOIN v2_voice.callback_browser_link_epochs e ON e.tenant_id=t AND e.epoch=generation
 JOIN v2_voice.callback_service_outbox x ON (x.tenant_id,x.attempt_id)=(t,a)
 JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg)=(t,a,x.station_leg,x.recipient_leg)
 JOIN v2_voice.callback_reservations b ON (b.tenant_id,b.attempt_id,b.deadline)=(t,a,x.deadline)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.assigned_agent_id,i.revision)=(t,b.interaction_id,b.agent_id,rev+1)
 WHERE (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot,l.adapter_grant_id,l.browser_request_id,l.browser_revision,l.bound_epoch,
 l.leaf_fingerprint,l.lease_digest)=(t,a,r,boot,g,req,rev,generation,pin,sha256(lease)) AND l.enabled AND l.not_after>=x.deadline
 AND b.state='connected' AND i.state='callback_active' AND x.state='consumed' AND j.bridge_at<l.ready_until
 AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
 AND v2_identity.lock_agent_session(t,b.agent_id,b.session_hash);
END $connected$;
ALTER FUNCTION v2_voice.private_station_connected(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,bytea) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.private_station_connected(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.private_station_connected(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,bytea) TO v2_callback_browser_link_runtime;
DO $private_intent$
DECLARE f record; ddl text;
BEGIN
 SELECT * INTO STRICT f FROM pg_proc WHERE oid='v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)'::regprocedure;
 IF f.proowner<>'v2_schema_owner'::regrole OR encode(sha256(convert_to(replace(f.prosrc,chr(13),''),'UTF8')),'hex')<>'b404462519295743a5f279744e5ba77053ccf5c447bbace6f484d184a9b86e6e'
 THEN RAISE EXCEPTION 'unexpected browser intent definition'; END IF;
 ddl:=replace(pg_get_functiondef(f.oid),'CREATE OR REPLACE FUNCTION v2_voice.callback_browser_intent(',
     'CREATE FUNCTION v2_voice.private_browser_intent(');
 ddl:=replace(ddl,$q$q.recipient_kind='local_fixture'$q$,$q$q.recipient_kind='private_sip' AND session_user='v2_routing'
    AND v2_voice.callback_service_recipient(p_tenant,r.binding,r.queue_id)$q$);
 EXECUTE ddl;
END $private_intent$;
ALTER FUNCTION v2_voice.private_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.private_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.private_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) TO v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.callback_service_recipient(uuid,uuid,uuid) TO v2_schema_owner;
-- Keep the original custody trigger and its immutable transfer checks. Private
-- joins have their own immutable receipt, written only by the verified witness.
CREATE TABLE v2_voice.private_station_custody(
 tenant_id uuid NOT NULL,attempt_id uuid NOT NULL,station_leg uuid NOT NULL,recipient_leg uuid NOT NULL,
 park_seq bigint NOT NULL,park_at timestamptz NOT NULL,claimed_at timestamptz NOT NULL,commit_at timestamptz NOT NULL,
 PRIMARY KEY(tenant_id,attempt_id), UNIQUE(station_leg),UNIQUE(recipient_leg),
 FOREIGN KEY(tenant_id,attempt_id) REFERENCES v2_voice.callback_station_claims(tenant_id,attempt_id));
ALTER TABLE v2_voice.private_station_custody ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.private_station_custody FROM PUBLIC;
GRANT INSERT ON v2_voice.private_station_custody TO v2_callback_service_definer;
GRANT SELECT ON v2_voice.private_station_custody TO v2_callback_custody_definer;
CREATE POLICY private_custody_write ON v2_voice.private_station_custody FOR INSERT TO v2_callback_service_definer
 WITH CHECK(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY private_custody_read ON v2_voice.private_station_custody FOR SELECT TO v2_callback_custody_definer
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DO $custody$
DECLARE f record; ddl text;
BEGIN
 SELECT * INTO STRICT f FROM pg_proc WHERE oid='v2_voice.guard_callback_custody_join()'::regprocedure;
 IF f.proowner<>'v2_callback_custody_definer'::regrole OR encode(sha256(convert_to(replace(f.prosrc,chr(13),''),'UTF8')),'hex')<>'2f375ee3085d48077add5ebc3a8e105ece25bc1224f901117b35c41798074a7d'
 THEN RAISE EXCEPTION 'unexpected custody guard'; END IF;
 ddl:=replace(pg_get_functiondef(f.oid),$q$IF TG_OP<>'INSERT' OR NOT EXISTS$q$,$q$
 IF session_user='v2_callback_native_witness' AND TG_OP IN ('INSERT','UPDATE')
 AND NOT EXISTS(SELECT FROM v2_voice.callback_custody_transfers m WHERE (m.tenant_id,m.attempt_id)=(NEW.tenant_id,NEW.attempt_id))
 AND EXISTS(SELECT FROM v2_voice.private_station_custody pc WHERE
 (pc.tenant_id,pc.attempt_id,pc.station_leg,pc.recipient_leg,pc.park_seq,pc.park_at,pc.claimed_at)=
 (NEW.tenant_id,NEW.attempt_id,NEW.station_leg,NEW.recipient_leg,NEW.park_seq,NEW.park_at,NEW.claimed_at))
 THEN RETURN NEW; END IF;
 IF TG_OP<>'INSERT' OR NOT EXISTS$q$);
 EXECUTE ddl;
END $custody$;
CREATE TABLE v2_voice.private_station_ends(
 tenant_id uuid NOT NULL,attempt_id uuid NOT NULL,request_id uuid NOT NULL,requested_at timestamptz NOT NULL,
 cutoff timestamptz NOT NULL,claimed_at timestamptz,
 PRIMARY KEY(tenant_id,attempt_id), UNIQUE(tenant_id,request_id),
 FOREIGN KEY(tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
 CHECK(cutoff>requested_at AND cutoff<=requested_at+interval '15 seconds' AND claimed_at<cutoff));
ALTER TABLE v2_voice.private_station_ends ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.private_station_ends FROM PUBLIC;
GRANT SELECT,INSERT,UPDATE(claimed_at) ON v2_voice.private_station_ends TO v2_callback_service_definer;
CREATE POLICY private_end ON v2_voice.private_station_ends TO v2_callback_service_definer
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE FUNCTION v2_voice.request_private_end(t uuid,h uuid,a uuid,i uuid,rev bigint,req uuid,d bytea)
RETURNS TABLE(outcome text,state text,revision bigint,requested_at timestamptz,deadline timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $end$
DECLARE stamp timestamptz; limit_at timestamptz; prior uuid;
BEGIN
 IF session_user<>'v2_routing' OR req IS NULL OR req='00000000-0000-0000-0000-000000000000' THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 IF NOT v2_identity.lock_agent_session(t,h,d) THEN RETURN; END IF;
 SELECT x.deadline,e.request_id INTO limit_at,prior
 FROM v2_voice.callback_reservations b
 JOIN v2_voice.callback_service_outbox x ON (x.tenant_id,x.attempt_id,x.deadline)=(t,a,b.deadline)
 JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg)=(t,a,x.station_leg,x.recipient_leg)
 LEFT JOIN v2_voice.private_station_ends e ON (e.tenant_id,e.attempt_id)=(t,a)
 WHERE (b.tenant_id,b.attempt_id,b.interaction_id,b.agent_id,b.session_hash,b.offer_revision+2)=(t,a,i,h,d,rev)
 AND j.bridge_seq IS NOT NULL AND (e.request_id IS NOT NULL OR
 (b.state='connected' AND x.state IN ('consumed','unknown') AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL
 AND EXISTS(SELECT FROM v2_routing.interactions z WHERE (z.tenant_id,z.id,z.assigned_agent_id,z.revision,z.state)=(t,i,h,rev,'callback_active'))));
 IF NOT FOUND THEN RETURN; END IF;
 IF prior IS NOT NULL THEN
   RETURN QUERY SELECT CASE WHEN prior=req THEN 'replayed' ELSE 'conflict' END,NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
   RETURN;
 END IF;
 stamp:=clock_timestamp();
 limit_at:=least(limit_at,stamp+interval '10 seconds');
 IF limit_at<=stamp THEN RETURN; END IF;
 INSERT INTO v2_voice.private_station_ends VALUES(t,a,req,stamp,limit_at,NULL) ON CONFLICT DO NOTHING;
 IF FOUND THEN RETURN QUERY SELECT 'stored'::text,'end_requested'::text,rev,stamp,limit_at; END IF;
END $end$;

CREATE FUNCTION v2_voice.claim_private_end(t uuid,s uuid,boot uuid)
RETURNS TABLE(attempt uuid,station uuid,recipient uuid,core uuid,deadline timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $take$
BEGIN
 IF session_user<>'v2_callback_service_receiver' THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 RETURN QUERY UPDATE v2_voice.private_station_ends e SET claimed_at=clock_timestamp()
 FROM v2_voice.callback_service_outbox x
 JOIN v2_voice.callback_station_claims c USING(tenant_id,attempt_id)
 JOIN v2_voice.callback_joined_attempts j USING(tenant_id,attempt_id)
 WHERE (x.tenant_id,x.station_id,c.adapter_boot,c.switch_core)=(t,s,boot,x.switch_core)
 AND (x.tenant_id,x.attempt_id,x.station_leg,x.recipient_leg)=(e.tenant_id,e.attempt_id,j.station_leg,j.recipient_leg)
 AND x.state IN ('consumed','unknown') AND e.cutoff>clock_timestamp() AND e.claimed_at IS NULL
 AND j.bridge_seq IS NOT NULL AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND c.settled_at IS NULL
 RETURNING e.attempt_id,x.station_leg,x.recipient_leg,x.switch_core,e.cutoff;
END $take$;
ALTER FUNCTION v2_voice.request_private_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) OWNER TO v2_callback_service_definer;
ALTER FUNCTION v2_voice.claim_private_end(uuid,uuid,uuid) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.request_private_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea),
 v2_voice.claim_private_end(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.request_private_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) TO v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.claim_private_end(uuid,uuid,uuid) TO v2_callback_service_receiver;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_service_definer;
