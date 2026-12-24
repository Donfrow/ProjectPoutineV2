-- Private Call Later. Install only in an idle, single transaction following C15.
-- Preserve the authenticated intent even when the owner logs out before hangup.
CREATE TABLE v2_voice.private_pause_requests(
 tenant_id uuid NOT NULL, attempt_id uuid NOT NULL, request_id uuid NOT NULL,
 revision bigint NOT NULL, payload_hash bytea NOT NULL CHECK(octet_length(payload_hash)=32),
 reason_kind text NOT NULL CHECK(reason_kind IN ('legacy','registry','free_text')),
 reason_id uuid, reason_label text NOT NULL CHECK(length(reason_label) BETWEEN 1 AND 200),
 note text NOT NULL CHECK(length(note)<=1000), minutes integer NOT NULL CHECK(minutes BETWEEN 1 AND 10080),
 ordinal integer NOT NULL CHECK(ordinal BETWEEN 1 AND 99),
 requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,attempt_id), UNIQUE(tenant_id,request_id),
 FOREIGN KEY(tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
 CHECK((reason_kind='registry')=(reason_id IS NOT NULL))
);
ALTER TABLE v2_voice.private_pause_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.private_pause_requests FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.private_pause_requests FROM PUBLIC;
GRANT SELECT,INSERT ON v2_voice.private_pause_requests TO v2_callback_deferral_source_definer;
GRANT INSERT ON v2_routing.callback_pauses TO v2_callback_deferral_source_definer;
GRANT SELECT(session_hash,offer_revision) ON v2_voice.callback_reservations TO v2_callback_deferral_source_definer;
GRANT SELECT(tenant_id,attempt_id,station_leg,recipient_leg,bridge_seq,bridge_claimed_at,finalized_at,final_outcome,
 station_terminal_seq,recipient_terminal_seq) ON v2_voice.callback_joined_attempts TO v2_callback_deferral_source_definer;
CREATE POLICY private_pause_read ON v2_voice.callback_joined_attempts FOR SELECT TO v2_callback_deferral_source_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY private_pause_intent ON v2_voice.private_pause_requests TO v2_callback_deferral_source_definer
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY private_pause_commit ON v2_routing.callback_pauses FOR INSERT TO v2_callback_deferral_source_definer
 WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND reason_kind<>'system' AND request_hash IS NOT NULL);
GRANT EXECUTE ON FUNCTION v2_voice.request_private_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) TO v2_callback_deferral_source_definer;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_deferral_source_definer;

CREATE FUNCTION v2_voice.read_private_pause(t uuid,r uuid,h uuid,a uuid,i uuid,rev bigint,d bytea)
RETURNS TABLE(delay_minutes integer,attempt_number integer,max_attempts integer)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $read$
DECLARE q uuid;
BEGIN
 IF session_user<>'v2_routing' OR octet_length(d) IS DISTINCT FROM 32 THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 IF NOT v2_identity.lock_agent_session(t,h,d) THEN RETURN; END IF;
 SELECT b.queue_id INTO q FROM v2_voice.callback_reservations b
 JOIN v2_routing.interactions z ON (z.tenant_id,z.id,z.queue_id,z.assigned_agent_id,z.revision,z.work_kind)=(t,i,b.queue_id,h,rev,'callback')
 JOIN v2_voice.callback_requests k ON (k.tenant_id,k.callback_task,k.queue_id,k.binding,k.source_task)=(t,i,b.queue_id,b.binding,z.callback_source_id)
 JOIN v2_voice.callback_service_stations n ON (n.tenant_id,n.runtime_id,n.queue_id,n.binding)=(t,r,b.queue_id,b.binding)
 JOIN v2_voice.callback_service_outbox x ON (x.tenant_id,x.attempt_id,x.station_id)=(t,a,n.station_id)
 JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.bridge_claimed_at)
  =(t,a,x.station_leg,x.recipient_leg,x.consumed_at)
 WHERE (b.tenant_id,b.attempt_id,b.agent_id,b.session_hash,b.interaction_id,b.state)=(t,a,h,d,i,'connected')
 AND k.recipient_kind='private_sip' AND j.bridge_seq IS NOT NULL
 AND NOT EXISTS(SELECT FROM v2_voice.private_pause_requests p WHERE (p.tenant_id,p.attempt_id)=(t,a))
 AND ((z.state='callback_active' AND rev=b.offer_revision+2 AND x.deadline>clock_timestamp()
 AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL)
 OR (z.state='callback_wrap_up' AND rev=b.offer_revision+3 AND j.final_outcome='bridged' AND j.finalized_at IS NOT NULL));
 IF NOT FOUND THEN RETURN; END IF;
 RETURN QUERY SELECT * FROM v2_voice.installed_callback_manual_deferral_policy(t,a,i,q);
END $read$;

-- Run under the existing source role to retain the guarded revision, due and event writes.
CREATE FUNCTION v2_voice.commit_private_pause(t uuid,a uuid) RETURNS void
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $commit$
DECLARE p record; stamp timestamptz; due timestamptz;
BEGIN
 SELECT m.*,b.interaction_id,b.agent_id,b.queue_id,b.binding,z.callback_source_id,z.revision+1 AS next_rev,z.enqueued_at
 INTO STRICT p FROM v2_voice.private_pause_requests m
 JOIN v2_voice.callback_reservations b USING(tenant_id,attempt_id)
 JOIN v2_voice.callback_joined_attempts j USING(tenant_id,attempt_id)
 JOIN v2_routing.interactions z ON (z.tenant_id,z.id,z.queue_id,z.assigned_agent_id,z.revision)=(t,b.interaction_id,b.queue_id,b.agent_id,b.offer_revision+3)
 WHERE (m.tenant_id,m.attempt_id,b.state,z.state,j.final_outcome)=(t,a,'connected','callback_wrap_up','bridged')
 AND j.finalized_at IS NOT NULL AND j.station_terminal_seq IS NOT NULL AND j.recipient_terminal_seq IS NOT NULL
 AND m.revision IN (z.revision,z.revision-1)
 AND m.ordinal=(SELECT count(*)+1 FROM v2_voice.callback_local_deferral_episodes e
 WHERE (e.tenant_id,e.interaction_id)=(t,b.interaction_id) AND e.source_kind IN ('manual','no_answer'))
 FOR UPDATE OF b,z;
 stamp:=clock_timestamp();
 due:=stamp+make_interval(mins=>p.minutes);
 UPDATE v2_routing.interactions SET state='callback_deferred',assigned_agent_id=NULL,revision=p.next_rev
 WHERE (tenant_id,id)=(t,p.interaction_id);
 IF NOT FOUND THEN RAISE EXCEPTION 'private pause interaction unavailable'; END IF;
 UPDATE v2_voice.callback_reservations SET state='manual_deferred' WHERE (tenant_id,attempt_id)=(t,a);
 IF NOT FOUND THEN RAISE EXCEPTION 'private pause reservation unavailable'; END IF;
 UPDATE v2_routing.agent_state SET idle_since=CASE WHEN available THEN stamp ELSE idle_since END
 WHERE (tenant_id,agent_id)=(t,p.agent_id);
 IF NOT FOUND THEN RAISE EXCEPTION 'private pause agent unavailable'; END IF;
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
 VALUES(t,p.interaction_id,p.next_rev,'interaction.callback_deferred',p.agent_id,stamp);
 INSERT INTO v2_voice.callback_local_deferral_episodes(tenant_id,attempt_id,interaction_id,queue_id,binding,source_task,agent_id,
 source_kind,source_key,original_enqueued_at,deferred_revision,attempt_count,scheduled_seconds,occurred_at,due_at)
 VALUES(t,a,p.interaction_id,p.queue_id,p.binding,p.callback_source_id,p.agent_id,'manual',p.request_id,p.enqueued_at,
 p.next_rev,p.ordinal,p.minutes*60,stamp,due);
 INSERT INTO v2_voice.callback_local_deferral_due(due_at,tenant_id,interaction_id,revision) VALUES(due,t,p.interaction_id,p.next_rev);
 INSERT INTO v2_routing.callback_pauses(tenant_id,interaction_id,queue_id,revision,reason_kind,reason_id,reason_label,note,request_hash,deferred_at,due_at)
 VALUES(t,p.interaction_id,p.queue_id,p.next_rev,p.reason_kind,p.reason_id,p.reason_label,p.note,p.payload_hash,stamp,due);
END $commit$;

CREATE FUNCTION v2_voice.apply_private_pause(t uuid,r uuid,h uuid,a uuid,i uuid,rev bigint,d bytea,req uuid,payload_hash bytea,
 kind text,reason uuid,label text,note text,delay integer)
RETURNS TABLE(outcome text,interaction_id uuid,revision bigint,deferred_at timestamptz,due_at timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='250ms' AS $apply$
DECLARE old_request record; p record; ending text; active boolean; fresh boolean:=false;
BEGIN
 IF session_user<>'v2_routing' OR current_setting('transaction_isolation')<>'read committed' OR
 octet_length(payload_hash) IS DISTINCT FROM 32 OR octet_length(d) IS DISTINCT FROM 32 OR req IS NULL
 OR req='00000000-0000-0000-0000-000000000000' THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 IF NOT v2_identity.lock_agent_session(t,h,d) THEN RETURN; END IF;
 SELECT b.offer_revision+2=rev INTO active FROM v2_voice.callback_reservations b
 JOIN v2_voice.callback_service_outbox x ON (x.tenant_id,x.attempt_id)=(t,a)
 JOIN v2_voice.callback_service_stations n ON (n.tenant_id,n.station_id,n.runtime_id)=(t,x.station_id,r)
 WHERE (b.tenant_id,b.attempt_id,b.agent_id,b.session_hash,b.interaction_id)=(t,a,h,d,i);
 IF NOT FOUND THEN RETURN; END IF;
 SELECT m.* INTO old_request FROM v2_voice.private_pause_requests m
 WHERE m.tenant_id=t AND (m.attempt_id=a OR m.request_id=req);
 IF FOUND THEN
   IF (old_request.attempt_id,old_request.revision,old_request.request_id,old_request.payload_hash)
    IS DISTINCT FROM (a,rev,req,payload_hash) THEN outcome:='conflict'; RETURN NEXT; RETURN; END IF;
 ELSE
   IF kind IS NULL OR kind NOT IN ('legacy','registry','free_text') OR (kind='registry')<>(reason IS NOT NULL)
    OR length(btrim(coalesce(label,''))) NOT BETWEEN 1 AND 200 OR note IS NULL OR length(note)>1000
    OR delay NOT BETWEEN 1 AND 10080 THEN outcome:='conflict'; RETURN NEXT; RETURN; END IF;
   PERFORM FROM v2_voice.callback_reservations b WHERE (b.tenant_id,b.attempt_id,b.state)=(t,a,'connected') FOR UPDATE;
   IF NOT FOUND THEN outcome:='conflict'; RETURN NEXT; RETURN; END IF;
   SELECT * INTO p FROM v2_voice.read_private_pause(t,r,h,a,i,rev,d);
   IF NOT FOUND THEN outcome:='conflict'; RETURN NEXT; RETURN; END IF;
   IF p.attempt_number>=p.max_attempts THEN outcome:='exhausted'; RETURN NEXT; RETURN; END IF;
   IF delay IS NOT NULL AND NOT EXISTS(
     SELECT FROM (SELECT policy FROM v2_routing.callback_policy WHERE tenant_id=t ORDER BY callback_policy.revision DESC LIMIT 1) c
     CROSS JOIN LATERAL jsonb_array_elements(c.policy->'queues') q
     JOIN v2_voice.callback_reservations b ON b.queue_id::text=q->>'queueId'
     WHERE (b.tenant_id,b.attempt_id)=(t,a) AND q->>'allowCustomTime'='true' AND c.policy->'customTimeAgents' ? h::text
   ) THEN RAISE insufficient_privilege; END IF;
   PERFORM set_config('synchronous_commit','on',true);
   IF active THEN
    SELECT e.outcome INTO ending FROM v2_voice.request_private_end(t,h,a,i,rev,req,d) e;
    IF ending IS DISTINCT FROM 'stored' THEN outcome:='conflict'; RETURN NEXT; RETURN; END IF;
   END IF;
   INSERT INTO v2_voice.private_pause_requests(tenant_id,attempt_id,request_id,revision,payload_hash,reason_kind,reason_id,
     reason_label,note,minutes,ordinal) VALUES(t,a,req,rev,payload_hash,kind,reason,label,note,coalesce(delay,p.delay_minutes),p.attempt_number);
   IF NOT active THEN PERFORM v2_voice.commit_private_pause(t,a); END IF;
   fresh:=true;
 END IF;
 RETURN QUERY SELECT CASE WHEN fresh THEN 'stored' ELSE 'replayed' END,i,e.deferred_revision,e.occurred_at,e.due_at
 FROM v2_voice.callback_local_deferral_episodes e WHERE (e.tenant_id,e.attempt_id,e.source_kind,e.source_key)=(t,a,'manual',req);
 IF NOT FOUND THEN outcome:='pending'; RETURN NEXT; END IF;
END $apply$;

CREATE FUNCTION v2_voice.finalize_private_pause() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET lock_timeout='250ms' AS $finish$
BEGIN
 IF EXISTS(SELECT FROM v2_voice.private_pause_requests p WHERE (p.tenant_id,p.attempt_id)=(NEW.tenant_id,NEW.attempt_id)) THEN
   PERFORM v2_voice.commit_private_pause(NEW.tenant_id,NEW.attempt_id);
 END IF;
 RETURN NULL;
END $finish$;
-- Alphabetically follows private_callback_projection in the same transaction.
CREATE TRIGGER private_pause_settle AFTER UPDATE OF finalized_at ON v2_voice.callback_joined_attempts
 FOR EACH ROW WHEN (session_user='v2_callback_native_witness' AND OLD.finalized_at IS NULL AND NEW.finalized_at IS NOT NULL
 AND NEW.final_outcome='bridged') EXECUTE FUNCTION v2_voice.finalize_private_pause();

ALTER FUNCTION v2_voice.commit_private_pause(uuid,uuid) OWNER TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.finalize_private_pause() OWNER TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.read_private_pause(uuid,uuid,uuid,uuid,uuid,bigint,bytea) OWNER TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.apply_private_pause(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,bytea,text,uuid,text,text,integer)
 OWNER TO v2_callback_deferral_source_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_deferral_source_definer;
REVOKE ALL ON FUNCTION v2_voice.commit_private_pause(uuid,uuid),v2_voice.finalize_private_pause(),
 v2_voice.read_private_pause(uuid,uuid,uuid,uuid,uuid,bigint,bytea),
 v2_voice.apply_private_pause(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,bytea,text,uuid,text,text,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.read_private_pause(uuid,uuid,uuid,uuid,uuid,bigint,bytea),
 v2_voice.apply_private_pause(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,bytea,text,uuid,text,text,integer) TO v2_routing;

-- Outbox sidecar keyed by the existing immutable event identity. Invoker
-- privileges preserve the tenant policies on both inputs. Never delegate
-- private notes to generic log readers or the workflow executor.
CREATE VIEW v2_routing.callback_deferred_events WITH (security_invoker=true,security_barrier=true) AS
 SELECT o.tenant_id,o.id AS event_id,o.interaction_id,o.revision,o.occurred_at,
 'task.deferred'::text AS kind,p.reason_kind,p.reason_id,p.reason_label,p.note,
 (extract(epoch FROM p.due_at-p.deferred_at)/60)::integer AS minutes,
 CASE WHEN o.event_kind='interaction.callback_platform_fault_deferred' THEN 'platform_fault'
      WHEN p.reason_kind='system' THEN 'no_answer' ELSE 'manual' END AS source,
 o.event_kind='interaction.callback_platform_fault_deferred' AS platform_fault
 FROM v2_routing.outbox o JOIN v2_routing.callback_pauses p USING(tenant_id,interaction_id,revision)
 WHERE o.event_kind IN ('interaction.callback_deferred','interaction.callback_platform_fault_deferred')
 AND o.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid;
REVOKE ALL ON v2_routing.callback_deferred_events FROM PUBLIC;
GRANT SELECT ON v2_routing.callback_deferred_events TO v2_routing;
