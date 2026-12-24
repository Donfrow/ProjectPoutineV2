-- C26. Install atomically after the private station and deferral migrations.
-- A local hangup cause alone is insufficient to infer a remote SIP outcome.
CREATE TABLE v2_voice.private_sip_results (
 tenant_id uuid NOT NULL, attempt_id uuid NOT NULL,
 outcome text NOT NULL CHECK (outcome IN ('no_answer','platform_fault','busy','declined')),
 reported_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,attempt_id),
 FOREIGN KEY(tenant_id,attempt_id) REFERENCES v2_voice.callback_service_outbox(tenant_id,attempt_id)
);
REVOKE ALL ON v2_voice.private_sip_results FROM PUBLIC;
ALTER TABLE v2_voice.private_sip_results ENABLE ROW LEVEL SECURITY;
CREATE POLICY private_sip_read ON v2_voice.private_sip_results FOR SELECT
 TO v2_callback_service_definer,v2_callback_deferral_source_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY private_sip_insert ON v2_voice.private_sip_results FOR INSERT TO v2_callback_service_definer
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
GRANT SELECT ON v2_voice.private_sip_results TO v2_callback_service_definer,v2_callback_deferral_source_definer;
GRANT INSERT ON v2_voice.private_sip_results TO v2_callback_service_definer;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_service_definer;

CREATE FUNCTION v2_voice.report_sip_result(t uuid,s uuid,w uuid,a uuid,e bigint,core uuid,station uuid,recipient uuid,result text)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $report$
BEGIN
 IF session_user<>'v2_callback_service_receiver' OR result IS NULL OR result NOT IN ('no_answer','platform_fault','busy','declined')
 THEN RETURN false; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 PERFORM FROM v2_voice.callback_service_outbox x
 JOIN v2_voice.callback_joined_attempts j USING(tenant_id,attempt_id)
 JOIN v2_voice.callback_station_claims c USING(tenant_id,attempt_id)
 WHERE (x.tenant_id,x.station_id,x.worker_id,x.attempt_id,x.epoch,x.switch_core,x.station_leg,x.recipient_leg)
     =(t,s,w,a,e,core,station,recipient)
 AND x.state='consumed' AND x.consumed_at IS NOT NULL AND x.deadline>clock_timestamp()
 AND c.settled_at IS NULL AND c.stop_reason IS NULL AND c.switch_core=core
 AND (j.station_leg,j.recipient_leg)=(station,recipient)
 AND num_nonnulls(j.bridge_seq,j.finalized_at,j.station_terminal_seq,j.recipient_terminal_seq)=0 FOR UPDATE OF x;
 IF NOT FOUND THEN RETURN false; END IF;
 INSERT INTO v2_voice.private_sip_results(tenant_id,attempt_id,outcome)
 VALUES(t,a,result) ON CONFLICT DO NOTHING;
 RETURN FOUND;
END $report$;
ALTER FUNCTION v2_voice.report_sip_result(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text) OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.report_sip_result(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.report_sip_result(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text) TO v2_callback_service_receiver;

-- An explicit busy/decline terminates this callback without spending
-- either retry budget. Preserve the exact reason in private_sip_results.
CREATE POLICY private_decline_job ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_deferral_source_definer
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='reserved')
 WITH CHECK(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='cancelled'
 AND EXISTS(SELECT FROM v2_voice.private_sip_results d WHERE (d.tenant_id,d.attempt_id)=(callback_reservations.tenant_id,callback_reservations.attempt_id)
 AND d.outcome IN ('busy','declined')));
CREATE POLICY private_decline_task ON v2_routing.interactions FOR UPDATE TO v2_callback_deferral_source_definer
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_reserved')
 WITH CHECK(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_cancelled' AND assigned_agent_id IS NULL);
CREATE POLICY private_decline_event ON v2_routing.outbox FOR INSERT TO v2_callback_deferral_source_definer
 WITH CHECK(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND agent_id IS NOT NULL AND event_kind='interaction.callback_cancelled');
DO $extend$
DECLARE
 guard regprocedure:='v2_voice.guard_installed_callback_deferral()';
 observer regprocedure:='v2_voice.observe_private_station(uuid,uuid,uuid,uuid,uuid,text,uuid,uuid,bigint,timestamptz,timestamptz)';
 projector regprocedure:='v2_voice.project_private_deferral()';
 body text;
BEGIN
 IF (SELECT encode(sha256(convert_to(replace(prosrc,chr(13),''),'UTF8')),'hex') FROM pg_proc WHERE oid=observer)
  IS DISTINCT FROM '372c99b0df6bb750221231ed8f5f64e76a60a19e8724d032c11d49c39ea026b8'
 OR (SELECT encode(sha256(convert_to(replace(prosrc,chr(13),''),'UTF8')),'hex') FROM pg_proc WHERE oid=projector)
  IS DISTINCT FROM '7e179d3aa9dd81fc4429a9d24463dfa548f0becadf5c54ed565c19efef26ae81'
 OR (SELECT encode(sha256(convert_to(replace(prosrc,chr(13),''),'UTF8')),'hex') FROM pg_proc WHERE oid=guard)
  IS DISTINCT FROM 'e59066c07ff989ae71c24d035f4c12a50902769dcbafd0b6b352f8fdfb93892d'
 THEN RAISE EXCEPTION 'unexpected private terminal projection'; END IF;
 EXECUTE replace(pg_get_functiondef(guard),
 $q$current_user='v2_callback_deferral_source_definer' AND NEW.state IN ('callback_platform_exhausted','callback_exhausted')$q$,
 $q$current_user='v2_callback_deferral_source_definer' AND NEW.state IN ('callback_platform_exhausted','callback_exhausted','callback_cancelled')$q$);
 body:=replace(pg_get_functiondef(observer),$q$IF kind='bridge' AND$q$,
 $q$IF kind='bridge' AND NOT EXISTS(SELECT FROM v2_voice.private_sip_results WHERE tenant_id=t AND attempt_id=a) AND$q$);
 body:=replace(body,$q$kind IN ('recipient','unanswered')$q$,$q$kind IN ('recipient','unanswered','failed','busy','declined')$q$);
 EXECUTE replace(body,$q$((kind='unanswered')=(j.bridge_seq IS NULL))$q$,
 $q$((kind='recipient' AND j.bridge_seq IS NOT NULL) OR (j.bridge_seq IS NULL AND EXISTS(
     SELECT FROM v2_voice.private_sip_results WHERE tenant_id=t AND attempt_id=a AND reported_at<=observed
     AND outcome=CASE kind WHEN 'unanswered' THEN 'no_answer' WHEN 'failed' THEN 'platform_fault'
       WHEN 'busy' THEN 'busy' WHEN 'declined' THEN 'declined' END)))$q$);
 EXECUTE replace(pg_get_functiondef(projector),$q$source:='no_answer'; ceiling:=p.max_customer_attempts;$q$,
 $q$SELECT outcome INTO STRICT source FROM v2_voice.private_sip_results
    WHERE tenant_id=t AND attempt_id=a;
    IF source IN ('busy','declined') THEN
      PERFORM set_config('synchronous_commit','on',true);
      instant:=clock_timestamp();
      UPDATE v2_voice.callback_reservations SET state='cancelled' WHERE (tenant_id,attempt_id,state)=(t,a,'reserved');
      IF NOT FOUND THEN RAISE EXCEPTION 'private reservation changed'; END IF;
      UPDATE v2_routing.interactions SET state='callback_cancelled',assigned_agent_id=NULL,revision=p.revision+1
       WHERE (tenant_id,id,revision,state,assigned_agent_id)=(t,p.interaction_id,p.revision,'callback_reserved',p.agent_id);
      IF NOT FOUND THEN RAISE EXCEPTION 'private assignment changed'; END IF;
      UPDATE v2_routing.agent_state SET idle_since=CASE WHEN available THEN instant ELSE idle_since END
       WHERE (tenant_id,agent_id)=(t,p.agent_id);
      IF NOT FOUND THEN RAISE EXCEPTION 'missing private agent'; END IF;
      INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
       VALUES(t,p.interaction_id,p.revision+1,'interaction.callback_cancelled',p.agent_id,instant);
      RETURN NEW;
    END IF;
    fault:=source='platform_fault';
    ceiling:=CASE WHEN fault THEN p.max_platform_faults ELSE p.max_customer_attempts END;$q$);
END $extend$;

-- The native replay ledger never recycles a permit within a switch boot.
-- Reserve conservatively before dispatch. Keep one slot in reserve and do
-- not refund cancelled reservations. Re-enrolling against the same core
-- must never reset the budget. A fresh switch boot has a different UUID.
CREATE TABLE v2_voice.private_boot_budget (
 switch_core uuid PRIMARY KEY, used bigint NOT NULL CHECK (used>0)
);
REVOKE ALL ON v2_voice.private_boot_budget FROM PUBLIC;
GRANT SELECT,INSERT,UPDATE(used) ON v2_voice.private_boot_budget TO v2_callback_service_definer;
LOCK TABLE v2_voice.callback_service_outbox IN SHARE ROW EXCLUSIVE MODE;
INSERT INTO v2_voice.private_boot_budget
 SELECT switch_core,count(*) FROM (
 SELECT r.switch_core,x.tenant_id,x.attempt_id FROM v2_voice.callback_service_outbox x
 JOIN v2_voice.callback_service_stations s USING(tenant_id,station_id)
 JOIN v2_voice.callback_station_runtimes r USING(tenant_id,runtime_id)
 UNION SELECT switch_core,tenant_id,attempt_id FROM v2_voice.callback_station_claims
 ) attempts GROUP BY switch_core;
CREATE FUNCTION v2_voice.reserve_private_boot_slot() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET lock_timeout='250ms' AS $reserve$
DECLARE core uuid;
BEGIN
 IF TG_RELID<>'v2_voice.callback_service_outbox'::regclass OR
 current_setting('app.current_tenant',true) IS DISTINCT FROM NEW.tenant_id::text THEN RAISE insufficient_privilege; END IF;
 SELECT r.switch_core INTO STRICT core FROM v2_voice.callback_service_stations s
 JOIN v2_voice.callback_station_runtimes r USING(tenant_id,runtime_id)
 WHERE (s.tenant_id,s.station_id)=(NEW.tenant_id,NEW.station_id) AND s.state='active';
 INSERT INTO v2_voice.private_boot_budget AS b VALUES(core,1)
 ON CONFLICT (switch_core) DO UPDATE SET used=b.used+1 WHERE b.used<63;
 IF NOT FOUND THEN
   RAISE EXCEPTION 'private station requires switch boot rotation' USING ERRCODE='23514',CONSTRAINT='callback_service_unavailable';
 END IF;
 RETURN NEW;
END $reserve$;
ALTER FUNCTION v2_voice.reserve_private_boot_slot() OWNER TO v2_callback_service_definer;
REVOKE ALL ON FUNCTION v2_voice.reserve_private_boot_slot() FROM PUBLIC;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_service_definer;
CREATE TRIGGER reserve_private_boot_slot BEFORE INSERT ON v2_voice.callback_service_outbox
 FOR EACH ROW EXECUTE FUNCTION v2_voice.reserve_private_boot_slot();
