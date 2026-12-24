-- Apply atomically after callback_station_service_v2. The source definer
-- already owns the guarded reservation, agent, interaction and event writes.
DO $pre$
BEGIN
 IF session_user<>'v2_bootstrap' OR current_user<>session_user OR current_database()<>'poutine_v2'
 OR EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
 OR EXISTS(SELECT FROM v2_voice.callback_service_stations WHERE state<>'revoked')
 OR NOT EXISTS(SELECT FROM pg_roles WHERE rolname='v2_callback_native_witness' AND NOT rolcanlogin)
 THEN RAISE EXCEPTION 'private retry requires a drained, sealed station'; END IF;
END $pre$;

GRANT SELECT (tenant_id,station_id,runtime_id,binding,queue_id,enrolled_at)
 ON v2_voice.callback_service_stations TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,station_id,attempt_id,deadline,state,station_leg,recipient_leg,switch_core,intent_at,consumed_at)
 ON v2_voice.callback_service_outbox TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
 ON v2_voice.private_station_custody TO v2_callback_deferral_source_definer;
GRANT SELECT (binding,queue_id,issued_at,station_leg,evidence_at,settlement_kind)
 ON v2_voice.callback_station_claims TO v2_callback_deferral_source_definer;
GRANT SELECT (confirmed_at,booking_cancelled_at,booked_for,booking_admitted_at)
 ON v2_voice.callback_requests TO v2_callback_deferral_source_definer;
GRANT SELECT (callback_return_route) ON v2_voice.callback_requests TO v2_callback_deferral_mutate_definer;
GRANT SELECT (tenant_id,binding,queue_id,route_id,revoked_at)
 ON v2_voice.callback_return_routes TO v2_callback_deferral_mutate_definer;
GRANT EXECUTE ON FUNCTION v2_voice.callback_service_recipient(uuid,uuid,uuid) TO v2_callback_deferral_mutate_definer;
CREATE POLICY private_retry_read ON v2_voice.callback_return_routes FOR SELECT TO v2_callback_deferral_mutate_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY private_retry_read ON v2_voice.callback_service_stations FOR SELECT TO v2_callback_deferral_source_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY private_retry_read ON v2_voice.callback_service_outbox FOR SELECT TO v2_callback_deferral_source_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY private_retry_read ON v2_voice.private_station_custody FOR SELECT TO v2_callback_deferral_source_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

-- Preserve both the baseline scheduler and its installed custom-time revision.
-- Cancellation still works while drained. Resume requires the original route.
DO $extend$
DECLARE f record;
BEGIN
 SELECT * INTO STRICT f FROM pg_proc WHERE oid='v2_voice.append_installed_callback_deferral(uuid,uuid,uuid,bigint,text,uuid,timestamptz)'::regprocedure;
 IF f.proowner<>'v2_callback_deferral_source_definer'::regrole OR f.prosecdef OR
 encode(sha256(convert_to(replace(f.prosrc,chr(13),''),'UTF8')),'hex') NOT IN
 ('80e6be11529cbde2d77608f12160ee46680d0b0c54d3ca1570e9e51b2470b67d','03c11430ec938bb04c04ac718086619b82b8381a3cbd81800f61794d6380655d')
 THEN RAISE EXCEPTION 'unexpected deferral scheduler'; END IF;
 EXECUTE replace(pg_get_functiondef(f.oid),$q$q.recipient_kind='local_fixture'$q$,
 $q$(q.recipient_kind='local_fixture' OR (q.recipient_kind='private_sip' AND session_user='v2_callback_native_witness'
 AND p_source_kind IN ('no_answer','platform_fault') AND p_source_key=p_attempt))$q$);

 SELECT * INTO STRICT f FROM pg_proc WHERE oid='v2_voice.installed_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)'::regprocedure;
 IF f.proowner<>'v2_callback_deferral_mutate_definer'::regrole OR NOT f.prosecdef OR
 encode(sha256(convert_to(replace(f.prosrc,chr(13),''),'UTF8')),'hex')<>'32eab6b578d3bc779b3cd93ab6a221584fa8b059f1487333c46f1a9733f25272'
 THEN RAISE EXCEPTION 'unexpected deferral transition'; END IF;
 EXECUTE replace(pg_get_functiondef(f.oid),$q$q.recipient_kind='local_fixture'$q$,
 $q$(q.recipient_kind='local_fixture' OR (q.recipient_kind='private_sip' AND
 (p_action='cancel' OR (v2_voice.callback_service_recipient(p_tenant,r.binding,r.queue_id)
 AND EXISTS(SELECT FROM v2_voice.callback_return_routes d2
 WHERE (d2.tenant_id,d2.binding,d2.queue_id,d2.route_id)=(p_tenant,r.binding,r.queue_id,q.callback_return_route)
 AND d2.revoked_at IS NULL)))))$q$);
END $extend$;

CREATE FUNCTION v2_voice.project_private_deferral() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET lock_timeout='250ms' AS $project$
DECLARE
 t uuid:=NEW.tenant_id; a uuid:=NEW.attempt_id; p record; fault boolean;
 source text; ceiling integer; prior integer; highest integer; exhausted boolean;
 next_state text; event text; instant timestamptz; scheduled integer;
BEGIN
 IF session_user<>'v2_callback_native_witness' OR current_setting('app.current_tenant',true) IS DISTINCT FROM t::text
 OR current_setting('transaction_isolation')<>'read committed' OR TG_RELID<>'v2_voice.callback_joined_attempts'::regclass
 THEN RAISE insufficient_privilege; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 SELECT r.interaction_id,r.agent_id,i.revision,x.state,x.intent_at,x.consumed_at,x.station_leg,x.recipient_leg,
 x.switch_core,c.switch_core AS claim_core,c.settled_at,c.settlement_kind,c.station_leg AS claim_leg,c.evidence_at,
 policy.max_customer_attempts,policy.max_platform_faults INTO STRICT p
 FROM v2_voice.callback_reservations r
 JOIN v2_voice.callback_service_outbox x ON (x.tenant_id,x.attempt_id,x.deadline)=(t,a,r.deadline)
 JOIN v2_voice.callback_service_stations n ON (n.tenant_id,n.station_id,n.binding,n.queue_id)=(t,x.station_id,r.binding,r.queue_id)
 JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.binding,c.queue_id,c.deadline)
   =(t,a,n.runtime_id,n.binding,n.queue_id,r.deadline)
 JOIN v2_voice.private_station_custody pc ON (pc.tenant_id,pc.attempt_id,pc.station_leg,pc.recipient_leg,pc.park_seq,pc.park_at,pc.claimed_at)
   =(t,a,NEW.station_leg,NEW.recipient_leg,NEW.park_seq,NEW.park_at,NEW.claimed_at)
 JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding)=(t,r.interaction_id,r.queue_id,r.binding)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.assigned_agent_id)
   =(t,r.interaction_id,r.queue_id,q.source_task,r.agent_id)
 JOIN v2_routing.interactions original ON (original.tenant_id,original.id,original.queue_id,original.enqueued_at)
   =(t,q.source_task,r.queue_id,i.enqueued_at)
 JOIN v2_voice.callback_local_deferral_policy policy ON (policy.tenant_id,policy.queue_id,policy.binding)=(t,r.queue_id,r.binding)
 WHERE (r.tenant_id,r.attempt_id,r.state)=(t,a,'reserved')
 AND c.issued_at>=n.enrolled_at AND pc.park_at>=c.issued_at AND q.confirmed_at>=n.enrolled_at
 AND q.recipient_kind='private_sip' AND q.inbound_ended_at IS NOT NULL AND q.booking_cancelled_at IS NULL
 AND (q.booked_for IS NULL OR q.booking_admitted_at IS NOT NULL)
 AND (i.work_kind,i.state,i.external_id)=('callback','callback_reserved','callback:'||q.id::text)
 AND (original.work_kind,original.state,original.external_id)=('standard','callback_converted','voice:'||q.call_id::text)
 AND i.revision BETWEEN 2 AND 9223372036854775805 AND i.revision-1=r.offer_revision
 AND NOT EXISTS(SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id)=(t,i.id) AND o.revision>i.revision);

 -- A single station hangup after consumption cannot establish no-answer.
 fault:=p.consumed_at IS NULL;
 IF fault THEN
   IF p.state NOT IN ('queued','leased','cancelled') OR num_nonnulls(p.intent_at,p.settled_at,NEW.recipient_terminal_seq,
     NEW.recipient_terminal_at,NEW.final_outcome,NEW.finalized_at,OLD.station_terminal_seq)>0
   THEN RAISE EXCEPTION 'ambiguous private pre-send failure'; END IF;
   source:='platform_fault'; ceiling:=p.max_platform_faults;
 ELSE
   IF NEW.finalized_at IS NULL THEN RETURN NEW; END IF;
   IF p.state NOT IN ('consumed','unknown') OR NEW.final_outcome IS DISTINCT FROM 'no-bridge'
   OR (p.station_leg,p.recipient_leg,p.switch_core,p.settlement_kind,p.claim_leg,p.evidence_at,p.settled_at)
      IS DISTINCT FROM (NEW.station_leg,NEW.recipient_leg,p.claim_core,'station-terminal'::text,NEW.station_leg,NEW.station_terminal_at,NEW.finalized_at)
   OR NEW.recipient_terminal_seq IS NULL OR NEW.recipient_terminal_at IS NULL
   OR least(NEW.station_terminal_at,NEW.recipient_terminal_at)<p.consumed_at
   THEN RAISE EXCEPTION 'incomplete private no-answer evidence'; END IF;
   source:='no_answer'; ceiling:=p.max_customer_attempts;
 END IF;
 SELECT count(*),coalesce(max(e.attempt_count),0) INTO prior,highest
 FROM v2_voice.callback_local_deferral_episodes e WHERE (e.tenant_id,e.interaction_id)=(t,p.interaction_id)
 AND (e.source_kind='platform_fault')=fault;
 IF prior<>highest OR prior>=ceiling THEN RAISE EXCEPTION 'invalid private retry history'; END IF;
 exhausted:=prior+1=ceiling;
 next_state:=CASE WHEN NOT exhausted THEN 'callback_deferred' WHEN fault THEN 'callback_platform_exhausted' ELSE 'callback_exhausted' END;
 event:=CASE WHEN fault AND NOT exhausted THEN 'interaction.callback_platform_fault_deferred' ELSE 'interaction.'||next_state END;
 PERFORM set_config('synchronous_commit','on',true);
 instant:=clock_timestamp();
 UPDATE v2_voice.callback_reservations SET state=source||CASE WHEN exhausted THEN '_exhausted' ELSE '_deferred' END
 WHERE (tenant_id,attempt_id,state)=(t,a,'reserved');
 IF NOT FOUND THEN RAISE EXCEPTION 'private retry reservation changed'; END IF;
 UPDATE v2_routing.interactions SET state=next_state,assigned_agent_id=NULL,revision=p.revision+1
 WHERE (tenant_id,id,revision,state,assigned_agent_id)=(t,p.interaction_id,p.revision,'callback_reserved',p.agent_id);
 IF NOT FOUND THEN RAISE EXCEPTION 'private retry assignment changed'; END IF;
 UPDATE v2_routing.agent_state SET idle_since=CASE WHEN available THEN instant ELSE idle_since END
 WHERE (tenant_id,agent_id)=(t,p.agent_id);
 IF NOT FOUND THEN RAISE EXCEPTION 'missing private retry agent'; END IF;
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
 VALUES(t,p.interaction_id,p.revision+1,event,p.agent_id,instant);
 IF NOT exhausted THEN
   SELECT d.attempt_count INTO STRICT scheduled FROM v2_voice.append_installed_callback_deferral(
     t,a,p.interaction_id,p.revision+1,source,a,instant) d;
   IF scheduled<>prior+1 THEN RAISE EXCEPTION 'private retry schedule mismatch'; END IF;
 END IF;
 RETURN NEW;
END $project$;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.project_private_deferral() OWNER TO v2_callback_deferral_source_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_deferral_source_definer;
REVOKE ALL ON FUNCTION v2_voice.project_private_deferral() FROM PUBLIC;
CREATE TRIGGER private_deferral AFTER UPDATE ON v2_voice.callback_joined_attempts FOR EACH ROW
 WHEN (session_user='v2_callback_native_witness' AND OLD.finalized_at IS NULL
 AND NEW.bridge_claimed_at IS NULL AND NEW.bridge_seq IS NULL AND NEW.bridge_at IS NULL
 AND NEW.station_terminal_seq IS NOT NULL AND NEW.station_terminal_at IS NOT NULL
 AND (OLD.station_terminal_seq IS NULL OR NEW.final_outcome='no-bridge'))
 EXECUTE FUNCTION v2_voice.project_private_deferral();
