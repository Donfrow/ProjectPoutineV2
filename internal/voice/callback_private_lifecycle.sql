-- Install atomically with callback_station_service_v2.sql. The witness has no table grants.
CREATE ROLE v2_callback_private_lifecycle NOLOGIN NOINHERIT;
GRANT USAGE ON SCHEMA v2_routing,v2_voice,v2_identity TO v2_callback_private_lifecycle;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_private_lifecycle;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_private_lifecycle;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_completion_options(uuid,uuid) TO v2_callback_private_lifecycle;
DO $rights$
DECLARE rel regclass;
BEGIN
 FOREACH rel IN ARRAY ARRAY['v2_voice.callback_reservations'::regclass,'v2_voice.callback_requests',
 'v2_voice.callback_service_outbox','v2_voice.callback_joined_attempts','v2_voice.callback_station_claims',
 'v2_voice.callback_service_stations','v2_routing.interactions','v2_routing.outbox','v2_routing.completion_receipts',
 'v2_routing.agent_state','v2_routing.dispositions','v2_routing.disposition_group_members','v2_routing.queue_disposition_groups']
 LOOP
 EXECUTE format('GRANT SELECT ON %s TO v2_callback_private_lifecycle',rel);
 EXECUTE format('CREATE POLICY private_lifecycle ON %s TO v2_callback_private_lifecycle
 USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)
 WITH CHECK (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
END $rights$;
GRANT UPDATE(state,revision) ON v2_routing.interactions TO v2_callback_private_lifecycle;
GRANT UPDATE(state) ON v2_voice.callback_reservations TO v2_callback_private_lifecycle;
GRANT UPDATE(idle_since) ON v2_routing.agent_state TO v2_callback_private_lifecycle;
GRANT INSERT ON v2_routing.outbox,v2_routing.completion_receipts TO v2_callback_private_lifecycle;

CREATE FUNCTION v2_voice.project_private_callback() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $project$
DECLARE t uuid:=NEW.tenant_id; a uuid:=NEW.attempt_id; r record;
 pickup boolean:=OLD.bridge_seq IS NULL AND NEW.bridge_seq IS NOT NULL;
 rev bigint; stamp timestamptz;
BEGIN
 IF session_user<>'v2_callback_native_witness' OR NOT (pickup OR
   (OLD.finalized_at IS NULL AND NEW.finalized_at IS NOT NULL AND NEW.final_outcome IS NOT DISTINCT FROM 'bridged'))
 THEN RETURN NULL; END IF;
 SELECT b.* INTO STRICT r FROM v2_voice.callback_reservations b
 JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding,q.queue_id)=(t,b.interaction_id,b.binding,b.queue_id)
 JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.binding,c.queue_id,c.deadline)=(t,a,b.binding,b.queue_id,b.deadline)
 JOIN v2_voice.callback_service_stations n ON (n.tenant_id,n.runtime_id,n.queue_id,n.binding)=(t,c.runtime_id,b.queue_id,b.binding)
 JOIN v2_voice.callback_service_outbox x ON (x.tenant_id,x.attempt_id,x.station_id,x.station_leg,x.recipient_leg,x.switch_core,x.consumed_at)
   =(t,a,n.station_id,NEW.station_leg,NEW.recipient_leg,c.switch_core,NEW.bridge_claimed_at)
 WHERE (b.tenant_id,b.attempt_id)=(t,a) AND q.recipient_kind='private_sip'
 AND x.state IN ('consumed','unknown') AND NEW.bridge_at>=x.consumed_at AND NEW.bridge_at<b.deadline
 AND ((pickup AND b.state='reserved' AND c.settled_at IS NULL)
 OR (NOT pickup AND b.state='connected' AND c.settled_at=NEW.finalized_at AND c.station_leg=NEW.station_leg
 AND NEW.station_terminal_seq>NEW.bridge_seq AND NEW.recipient_terminal_seq>NEW.bridge_seq))
 FOR UPDATE OF b;
 rev:=r.offer_revision+CASE WHEN pickup THEN 2 ELSE 3 END;
 stamp:=CASE WHEN pickup THEN NEW.bridge_at ELSE greatest(NEW.station_terminal_at,NEW.recipient_terminal_at) END;
 UPDATE v2_routing.interactions i SET revision=rev,state=CASE WHEN pickup THEN 'callback_active' ELSE 'callback_wrap_up' END
 WHERE (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.work_kind,i.revision,i.state)=
 (t,r.interaction_id,r.queue_id,r.agent_id,'callback',rev-1,CASE WHEN pickup THEN 'callback_reserved' ELSE 'callback_active' END);
 IF NOT FOUND THEN RAISE EXCEPTION 'private callback transition conflict'; END IF;
 IF pickup THEN
 UPDATE v2_voice.callback_reservations SET state='connected' WHERE tenant_id=t AND attempt_id=a AND state='reserved';
 IF NOT FOUND THEN RAISE EXCEPTION 'private callback reservation conflict'; END IF;
 END IF;
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
 VALUES(t,r.interaction_id,rev,CASE WHEN pickup THEN 'interaction.callback_bridged' ELSE 'interaction.callback_wrap_up' END,r.agent_id,stamp);
 RETURN NULL;
END $project$;
CREATE TRIGGER private_callback_projection AFTER UPDATE OF bridge_seq,finalized_at ON v2_voice.callback_joined_attempts
 FOR EACH ROW EXECUTE FUNCTION v2_voice.project_private_callback();
ALTER FUNCTION v2_voice.project_private_callback() OWNER TO v2_callback_private_lifecycle;
REVOKE ALL ON FUNCTION v2_voice.project_private_callback() FROM PUBLIC;

CREATE FUNCTION v2_voice.read_private_callback(t uuid,h uuid,d bytea)
RETURNS TABLE(attempt_id uuid,interaction_id uuid,queue_id uuid,revision bigint,state text,dispositions jsonb)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='300ms' AS $read$
BEGIN
 IF session_user<>'v2_routing' THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 IF NOT v2_identity.lock_agent_session(t,h,d) THEN RETURN; END IF;
 RETURN QUERY SELECT r.attempt_id,i.id,i.queue_id,i.revision,i.state,
 (SELECT coalesce(jsonb_agg(to_jsonb(m)),'[]'::jsonb) FROM v2_voice.callback_physical_completion_options(t,i.queue_id) m)
 FROM v2_voice.callback_reservations r
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)=(t,r.interaction_id,r.queue_id,h,r.offer_revision+3)
 JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding,q.queue_id)=(t,i.id,r.binding,i.queue_id)
 JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id)=(t,r.attempt_id)
 JOIN v2_voice.callback_service_outbox x ON (x.tenant_id,x.attempt_id,x.station_leg,x.recipient_leg,x.consumed_at)
 =(t,r.attempt_id,j.station_leg,j.recipient_leg,j.bridge_claimed_at)
 WHERE (r.tenant_id,r.agent_id,r.session_hash,r.state)=(t,h,d,'connected')
 AND q.recipient_kind='private_sip' AND i.state='callback_wrap_up' AND j.final_outcome='bridged' AND j.finalized_at IS NOT NULL;
END $read$;

CREATE FUNCTION v2_voice.complete_private_callback(t uuid,h uuid,a uuid,iid uuid,rev bigint,d bytea,req uuid,choice text)
RETURNS TABLE(outcome text,interaction_id uuid,revision bigint,completed_at timestamptz,disposition_id text,disposition_label text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET app.current_tenant='' SET lock_timeout='300ms' AS $complete$
DECLARE menu jsonb; selected_label text; stamp timestamptz;
BEGIN
 IF session_user<>'v2_routing' OR req IS NULL OR rev IS NULL OR rev<1 THEN RETURN; END IF;
 PERFORM set_config('app.current_tenant',t::text,true);
 IF NOT v2_identity.lock_agent_session(t,h,d) THEN RETURN; END IF;
 PERFORM FROM v2_voice.callback_reservations r JOIN v2_voice.callback_service_outbox x
 ON (x.tenant_id,x.attempt_id)=(r.tenant_id,r.attempt_id)
 WHERE (r.tenant_id,r.attempt_id,r.agent_id,r.session_hash,r.interaction_id)=(t,a,h,d,iid)
 AND r.state IN ('connected','completed') FOR UPDATE OF r;
 IF NOT FOUND THEN RETURN; END IF;
 RETURN QUERY SELECT 'replayed'::text,iid,e.revision,e.occurred_at,c.disposition_id,c.disposition_label
 FROM v2_routing.completion_receipts c JOIN v2_routing.outbox e
 ON (e.tenant_id,e.interaction_id,e.revision,e.agent_id,e.event_kind)=(t,iid,rev+1,h,'interaction.callback_completed')
 WHERE (c.tenant_id,c.interaction_id,c.agent_id,c.request_id,c.from_revision)=(t,iid,h,req,rev)
 AND c.disposition_id IS NOT DISTINCT FROM choice;
 IF FOUND THEN RETURN; END IF;
 SELECT w.dispositions INTO menu FROM v2_voice.read_private_callback(t,h,d) w
 WHERE (w.attempt_id,w.interaction_id,w.revision)=(a,iid,rev);
 IF choice IS NOT NULL THEN
 SELECT x->>'label' INTO selected_label FROM jsonb_array_elements(menu) x WHERE x->>'id'=choice;
 END IF;
 IF menu IS NULL OR (choice IS NOT NULL AND selected_label IS NULL) THEN
 RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::text,NULL::text;
 RETURN;
 END IF;
 PERFORM set_config('synchronous_commit','on',true);
 stamp:=clock_timestamp();
 INSERT INTO v2_routing.completion_receipts(tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label)
 VALUES(t,iid,h,req,rev,choice,selected_label) ON CONFLICT DO NOTHING;
 IF NOT FOUND THEN
 RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::text,NULL::text;
 RETURN;
 END IF;
 UPDATE v2_routing.interactions i SET state='callback_completed',revision=rev+1
 WHERE (i.tenant_id,i.id,i.assigned_agent_id,i.state,i.revision)=(t,iid,h,'callback_wrap_up',rev);
 IF NOT FOUND THEN RAISE EXCEPTION 'private callback completion conflict'; END IF;
 UPDATE v2_voice.callback_reservations r SET state='completed' WHERE (r.tenant_id,r.attempt_id,r.state)=(t,a,'connected');
 IF NOT FOUND THEN RAISE EXCEPTION 'private callback reservation conflict'; END IF;
 UPDATE v2_routing.agent_state z SET idle_since=stamp WHERE (z.tenant_id,z.agent_id)=(t,h);
 IF NOT FOUND THEN RAISE EXCEPTION 'private callback agent unavailable'; END IF;
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
 VALUES(t,iid,rev+1,'interaction.callback_completed',h,stamp);
 RETURN QUERY SELECT 'stored'::text,iid,rev+1,stamp,choice,selected_label;
END $complete$;
ALTER FUNCTION v2_voice.read_private_callback(uuid,uuid,bytea) OWNER TO v2_callback_private_lifecycle;
ALTER FUNCTION v2_voice.complete_private_callback(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text) OWNER TO v2_callback_private_lifecycle;
REVOKE ALL ON FUNCTION v2_voice.read_private_callback(uuid,uuid,bytea),
 v2_voice.complete_private_callback(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.read_private_callback(uuid,uuid,bytea),
 v2_voice.complete_private_callback(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text) TO v2_routing;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_private_lifecycle;
