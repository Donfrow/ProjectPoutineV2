\set ON_ERROR_STOP on
BEGIN;
SELECT set_config('qa.clone_system_id',:'clone_system_id',true);
\set QUIET 1
SELECT set_config('qa.salt',:'qa_salt',true) IS NOT NULL AS quiet_one,set_config('qa.password_hash',:'qa_password_hash',true) IS NOT NULL AS quiet_two,set_config('qa.session_hash',:'qa_session_hash',true) IS NOT NULL AS quiet_three \gset
DO $clone$
BEGIN
    IF inet_server_addr() IS NOT NULL OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775
        OR (SELECT system_identifier::text FROM pg_control_system())<>current_setting('qa.clone_system_id') THEN
        RAISE EXCEPTION 'wrong disposable Call Later clone';
    END IF;
END;
$clone$;
DO $seed$
DECLARE
    tenant uuid:='333a0000-0000-0000-0000-000000000001';
    binding uuid:='333a0000-0000-0000-0000-000000000002';
    agent uuid:='333a0000-0000-0000-0000-000000000003';
    q uuid:='333a0000-0000-0000-0000-000000000004';
    task uuid:='333a0000-0000-0000-0000-000000000015';
    attempt uuid:='333a0000-0000-0000-0000-000000000025';
    wf uuid:=gen_random_uuid(); obs uuid:=gen_random_uuid(); native_call uuid:=gen_random_uuid();
    src uuid:=gen_random_uuid(); request uuid:=gen_random_uuid();
    entered timestamptz:=clock_timestamp()-interval '5 minutes'; due timestamptz:=clock_timestamp()+interval '15 minutes';
    snapshot bytea:=convert_to('{"channel":"voice"}','UTF8'); digest text:=repeat('a',64);
    fingerprint bytea:=decode(current_setting('qa.session_hash'),'hex');
BEGIN
    INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES (tenant,'deferral-a-qa','Deferral clone QA',decode('00','hex'));
    INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash)
    VALUES (tenant,agent,'agent@example.invalid','Deferral clone QA','agent',decode(current_setting('qa.salt'),'hex'),decode(current_setting('qa.password_hash'),'hex'));
    INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES(tenant,agent,fingerprint,clock_timestamp()+interval '30 minutes');
    INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES (tenant,q,'Deferral clone QA');
    INSERT INTO v2_routing.queue_members (tenant_id,queue_id,agent_id) VALUES (tenant,q,agent);
    INSERT INTO v2_routing.agent_state (tenant_id,agent_id,available) VALUES (tenant,agent,true);
    INSERT INTO v2_voice.bindings (tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
    VALUES (tenant,q,binding,true,true,true,true,true);
    INSERT INTO v2_voice.callback_local_deferral_policy(tenant_id,queue_id,binding,customer_minutes) VALUES(tenant,q,binding,1);
    INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active) VALUES (tenant,wf,'Deferral clone QA','voice','standard',1,1);
    INSERT INTO v2_workflow.revisions (tenant_id,workflow_id,number,digest,snapshot,author_id) VALUES (tenant,wf,1,digest,snapshot,agent);
    INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id) VALUES (tenant,wf,1,0,agent);
    INSERT INTO v2_voice.workflow_bindings (tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
    VALUES (tenant,binding,q,wf,1,digest,snapshot,true,true);
    INSERT INTO v2_voice.observations (tenant_id,binding,queue_id,id,opened_at) VALUES (tenant,binding,q,obs,clock_timestamp());
    INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
    VALUES (tenant,binding,q,native_call,obs,'parked',due,gen_random_uuid(),gen_random_uuid());
    INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,voice_deadline,enqueued_at)
    VALUES (tenant,q,src,'voice:'||native_call,'Local voice call','callback_converted',due,entered);
    INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id,enqueued_at,assigned_agent_id,revision)
    VALUES (tenant,q,task,'callback:'||request,'Local queue callback','callback_wrap_up','callback',src,entered,agent,5);
    UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',
        switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup' WHERE tenant_id=tenant AND id=native_call;
    INSERT INTO v2_voice.callback_requests (tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
    VALUES (tenant,request,native_call,binding,q,src,task,'local_fixture',clock_timestamp()-interval '1 second',clock_timestamp());
    INSERT INTO v2_voice.callback_reservations(tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline,state)
    VALUES (tenant,attempt,task,binding,q,agent,2,gen_random_uuid(),fingerprint,due,'connected');
END;
$seed$;
SET LOCAL session_replication_role='replica';
DO $evidence$
DECLARE
    tenant uuid:='333a0000-0000-0000-0000-000000000001'; binding uuid:='333a0000-0000-0000-0000-000000000002';
    agent uuid:='333a0000-0000-0000-0000-000000000003'; q uuid:='333a0000-0000-0000-0000-000000000004';
    task uuid:='333a0000-0000-0000-0000-000000000015'; attempt uuid:='333a0000-0000-0000-0000-000000000025';
    native_runtime uuid:='333a0000-0000-0000-0000-000000000031';
    station uuid:=gen_random_uuid(); recipient uuid:=gen_random_uuid(); core uuid:=gen_random_uuid(); boot uuid:=gen_random_uuid();
    anchor uuid:=gen_random_uuid(); grant_id uuid:=gen_random_uuid(); pickup_id uuid:=gen_random_uuid(); wrap_id uuid:=gen_random_uuid();
    issued timestamptz:=clock_timestamp()-interval '30 seconds'; admitted timestamptz:=issued+interval '2 seconds';
    bridged timestamptz:=admitted+interval '250 milliseconds'; ended timestamptz:=bridged+interval '3 seconds';
    deadline timestamptz; token bytea:=decode(repeat('21',32),'hex'); other bytea:=decode(repeat('22',32),'hex');
    body bytea:=convert_to('synthetic SQL-only terminal receipt','UTF8'); digest bytea:=sha256(body);
BEGIN
    SELECT r.deadline INTO STRICT deadline FROM v2_voice.callback_reservations r WHERE (r.tenant_id,r.attempt_id)=(tenant,attempt);
    INSERT INTO v2_voice.callback_station_claims(tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,
        token_digest,deadline,issued_at) VALUES(tenant,attempt,native_runtime,binding,q,boot,core,anchor,token,deadline,issued);
    INSERT INTO v2_voice.callback_joined_attempts(tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
    VALUES(tenant,attempt,station,recipient,1,issued+interval '1 second',admitted);
    INSERT INTO v2_voice.callback_custody_execution_grants(tenant_id,attempt_id,runtime_id,request_id,eligibility_id,switch_core,adapter_boot,
        station_leg,recipient_leg,custody_digest,readiness_nonce,readiness_digest,granted_at,original_deadline,execute_until)
    VALUES(tenant,attempt,native_runtime,gen_random_uuid(),gen_random_uuid(),core,boot,station,recipient,token,gen_random_uuid(),other,
        admitted,deadline,admitted+interval '1 second');
    INSERT INTO v2_voice.callback_physical_bridge_grants(tenant_id,attempt_id,grant_id,runtime_id,request_id,switch_core,adapter_boot,
        station_leg,recipient_leg,proof_digest,anchor_digest,v4_grant_digest,envelope_digest,granted_at,original_deadline,execute_until)
    VALUES(tenant,attempt,grant_id,native_runtime,gen_random_uuid(),core,boot,station,recipient,token,other,token,other,
        admitted,deadline,admitted+interval '1 second');
    INSERT INTO v2_routing.outbox(tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at) VALUES
        (tenant,pickup_id,task,4,'interaction.callback_bridged',agent,bridged),(tenant,wrap_id,task,5,'interaction.callback_wrap_up',agent,ended);
    INSERT INTO v2_voice.callback_physical_pickups(tenant_id,attempt_id,grant_id,interaction_id,revision,event_id,native_digest,
        station_digest,recipient_digest,bridge_sequence,commit_at,projected_at)
    VALUES(tenant,attempt,grant_id,task,4,pickup_id,token,token,other,2,bridged,bridged+interval '20 milliseconds');
    INSERT INTO v2_voice.callback_physical_terminal_pilot_receipts(tenant_id,attempt_id,runtime_id,bridge_grant_id,switch_core,station_leg,
        recipient_leg,station_sequence,recipient_sequence,station_raw_at,recipient_raw_at,station_observed_at,recipient_observed_at,
        bridge_sequence,bridge_commit_at,pickup_event_id,pickup_revision,capture_until,anchor_digest,station_digest,recipient_digest,
        canonical_body,digest,reporter_role_oid,reporter_leaf_fingerprint,recorded_at)
    VALUES(tenant,attempt,native_runtime,grant_id,core,station,recipient,3,4,ended-interval '10 milliseconds',ended,ended,ended,
        2,bridged,pickup_id,4,ended+interval '2 seconds',token,token,other,body,digest,current_user::regrole,other,ended+interval '10 milliseconds');
    INSERT INTO v2_voice.callback_physical_terminal_pilot_sequences(switch_core,native_sequence,tenant_id,attempt_id,leg) VALUES
        (core,3,tenant,attempt,station),(core,4,tenant,attempt,recipient);
    INSERT INTO v2_voice.callback_physical_terminal_pilot_wraps(tenant_id,attempt_id,receipt_digest,interaction_id,agent_id,revision,event_id,
        occurred_at,projected_at) VALUES(tenant,attempt,digest,task,agent,5,wrap_id,ended,ended+interval '20 milliseconds');
END;
$evidence$;
SET LOCAL session_replication_role='origin';
COMMIT;
