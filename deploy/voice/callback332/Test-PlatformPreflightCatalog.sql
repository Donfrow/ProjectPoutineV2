\set ON_ERROR_STOP on
-- Pass the independently provisioned PostgreSQL clone identity with -v clone_system_identifier=...
SELECT current_database()='poutine_v2' AND SESSION_USER='v2_bootstrap'
    AND system_identifier <> 7714077369538420775
    AND system_identifier::text = :'clone_system_identifier' AS exact_disposable_clone
FROM pg_control_system() \gset
\if :exact_disposable_clone
BEGIN;
ALTER ROLE v2_callback_station_service_executor LOGIN;
SET LOCAL session_replication_role='replica';
DO $fixture$
DECLARE
    t uuid:='333c0000-0000-0000-0000-000000000001'; q uuid:='333c0000-0000-0000-0000-000000000002';
    b uuid:='333c0000-0000-0000-0000-000000000003'; a uuid:='333c0000-0000-0000-0000-000000000004';
    i uuid:='333c0000-0000-0000-0000-000000000005'; s uuid:='333c0000-0000-0000-0000-000000000006';
    x uuid:='333c0000-0000-0000-0000-000000000007'; n uuid:='333c0000-0000-0000-0000-000000000008';
    r uuid:='333c0000-0000-0000-0000-000000000009'; c uuid:='333c0000-0000-0000-0000-000000000010';
    h uuid:=gen_random_uuid(); o uuid:=gen_random_uuid(); k uuid:=gen_random_uuid(); l uuid:=gen_random_uuid();
    p bytea:=decode(repeat('0f',32),'hex'); u bytea:=decode(repeat('1f',32),'hex');
    sample timestamptz:=clock_timestamp(); deadline timestamptz:=sample+interval '40 seconds';
BEGIN
    INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES (t,'deferral-c-qa','Deferral C clone',decode('01','hex'));
    INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
    VALUES (t,a,'deferral-c@example.invalid','Deferral C Agent','agent',decode(repeat('01',16),'hex'),p);
    INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES (t,a,u,deadline);
    INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES (t,q,'Deferral C queue');
    INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES (t,q,a);
    INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available) VALUES (t,a,true);
    INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
    VALUES (t,q,b,true,true,true,true,true);
    INSERT INTO v2_voice.callback_local_deferral_policy(tenant_id,queue_id,binding) VALUES (t,q,b);
    INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES (t,b,q,o,sample);
    INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg,
        closed_at,outcome,switched_end_at,switched_end_reason)
    VALUES (t,b,q,k,o,'closed',deadline,c,gen_random_uuid(),sample,'caller_hangup',sample,'caller_hangup');
    INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,state,voice_deadline,enqueued_at)
    VALUES (t,q,s,'voice:'||k,'Local voice call','callback_converted',deadline,sample);
    INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id,enqueued_at,assigned_agent_id,revision)
    VALUES (t,q,i,'callback:'||l,'Local queue callback','callback_reserved','callback',s,sample,a,3);
    INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
    VALUES (t,l,k,b,q,s,i,'local_fixture',sample,sample);
    INSERT INTO v2_voice.callback_reservations(tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline,state)
    VALUES (t,x,i,b,q,a,2,gen_random_uuid(),u,deadline,'reserved');
    INSERT INTO v2_voice.callback_station_runtimes(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
    VALUES (t,r,b,q,h,c,o);
    INSERT INTO v2_voice.callback_station_service_grants(role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after)
    VALUES ('v2_callback_station_service_executor'::regrole,p,t,x,r,'claim',true,sample,deadline);
    INSERT INTO v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled,evidence_version,claim_mode)
    VALUES (t,x,r,n,p,true,2,'browser');
    INSERT INTO v2_voice.callback_browser_link_epochs(tenant_id,epoch) VALUES (t,1);
    INSERT INTO v2_voice.callback_browser_intents(tenant_id,attempt_id,interaction_id,queue_id,binding,agent_id,session_hash,
        revision,request_id,deadline,offer_digest,issued_at) VALUES (t,x,i,q,b,a,u,3,n,deadline,p,sample);
    INSERT INTO v2_voice.callback_browser_station_links(tenant_id,attempt_id,runtime_id,adapter_grant_id,adapter_boot,leaf_fingerprint,
        enabled,not_before,not_after,browser_request_id,browser_revision,offer_digest,bound_epoch,checkout_at,lease_digest,
        answer_at,answer_digest,ready_at,ready_until,claim_proof_digest)
    VALUES (t,x,r,gen_random_uuid(),h,p,true,sample,deadline,n,3,p,1,sample,p,sample,p,
        sample,sample+interval '5 seconds',sha256(p));
END;
$fixture$;
RESET session_replication_role;
SET LOCAL SESSION AUTHORIZATION v2_callback_station_service_executor;
SELECT set_config('app.current_tenant','333c0000-0000-0000-0000-000000000001',true);
DO $test$
DECLARE
    t uuid:='333c0000-0000-0000-0000-000000000001'; x uuid:='333c0000-0000-0000-0000-000000000007';
    n uuid:='333c0000-0000-0000-0000-000000000008'; r uuid:='333c0000-0000-0000-0000-000000000009';
    c uuid:='333c0000-0000-0000-0000-000000000010'; p bytea:=decode(repeat('0f',32),'hex');
    sample timestamptz:=clock_timestamp(); early timestamptz:=sample-interval '1 second';
    body bytea; early_body bytea; answer record;
BEGIN
    body:=convert_to(jsonb_build_object('tenant',t,'attempt',x,'runtime',r,'request',n,'switchCore',c,
        'observedAt',sample,'stage','trunk_lookup_failed')::text,'UTF8');
    early_body:=convert_to(jsonb_build_object('tenant',t,'attempt',x,'runtime',r,'request',n,'switchCore',c,
        'observedAt',early,'stage','trunk_lookup_failed')::text,'UTF8');
    PERFORM FROM v2_voice.installed_record_apply_callback_preflight_fault(p,t,x,r,n,c,early,early_body,1,p);
    IF FOUND THEN RAISE EXCEPTION 'pre-Ready observation spent a platform attempt'; END IF;
    PERFORM FROM v2_voice.installed_record_apply_callback_preflight_fault(decode(repeat('f0',32),'hex'),t,x,r,n,c,sample,body,1,p);
    IF FOUND THEN RAISE EXCEPTION 'different Executor leaf spent a platform attempt'; END IF;
    SELECT * INTO answer FROM v2_voice.installed_record_apply_callback_preflight_fault(p,t,x,r,n,c,sample,body,NULL,NULL);
    IF FOUND THEN RAISE EXCEPTION 'missing fresh Browser proof was accepted'; END IF;
    SELECT * INTO STRICT answer FROM v2_voice.installed_record_apply_callback_preflight_fault(p,t,x,r,n,c,sample,body,1,p);
    IF (answer.outcome,answer.platform_fault_count,answer.interaction_state,answer.revision,answer.due_at-answer.occurred_at)
        IS DISTINCT FROM ('stored',1,'callback_deferred',4::bigint,interval '5 minutes')
    THEN RAISE EXCEPTION 'unexpected stored preflight outcome %',answer; END IF;
    SELECT * INTO STRICT answer FROM v2_voice.installed_record_apply_callback_preflight_fault(p,t,x,r,n,c,sample,body,NULL,NULL);
    IF answer.outcome<>'replayed' THEN RAISE EXCEPTION 'exact fault replay was not confirmed'; END IF;
    IF EXISTS (SELECT 1 FROM v2_voice.claim_callback_station_service_v2(p,t,x,r,n,1,p) WHERE outcome='stored')
    THEN RAISE EXCEPTION 'Claim won after stored preflight'; END IF;
END;
$test$;
SET CONSTRAINTS ALL IMMEDIATE;
RESET SESSION AUTHORIZATION;
DO $readback$
DECLARE task uuid:='333c0000-0000-0000-0000-000000000005';
BEGIN
    IF (SELECT count(*) FROM v2_routing.interactions i
        JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.interaction_id)=(i.tenant_id,i.id)
        JOIN v2_voice.callback_local_deferral_due d ON (d.tenant_id,d.interaction_id,d.revision)=(i.tenant_id,i.id,i.revision)
        JOIN v2_voice.callback_local_deferral_episodes e ON (e.tenant_id,e.attempt_id)=(r.tenant_id,r.attempt_id)
        WHERE i.id=task AND i.assigned_agent_id IS NULL AND i.state='callback_deferred' AND e.source_kind='platform_fault'
        AND e.original_enqueued_at=i.enqueued_at AND r.state='platform_fault_deferred') <> 1
       OR (SELECT count(*) FROM v2_routing.outbox o
           WHERE o.interaction_id=task AND o.event_kind='interaction.callback_platform_fault_deferred') <> 1 THEN
        RAISE EXCEPTION 'Expected one platform-only retry at the original rank and one capacity release';
    END IF;
END;
$readback$;
ROLLBACK;
\else
DO $$ BEGIN RAISE EXCEPTION 'Platform preflight fixture requires the exact disposable clone'; END; $$;
\endif
