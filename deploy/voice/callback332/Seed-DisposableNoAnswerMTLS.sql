-- Synthetic pre-bridge evidence for the exact isolated mTLS qualification.
BEGIN;
DO $guard$ BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775 THEN
        RAISE EXCEPTION 'no-answer fixture requires an isolated PostgreSQL clone';
    END IF;
END $guard$;
SELECT set_config('qa.station_leaf','1111111111111111111111111111111111111111111111111111111111111111',true),
       set_config('qa.recipient_leaf','2222222222222222222222222222222222222222222222222222222222222222',true),
       set_config('qa.apply_leaf','3333333333333333333333333333333333333333333333333333333333333333',true),
       set_config('qa.max_attempts','3',true),
       set_config('qa.native_witnesses',convert_from(decode('','hex'),'UTF8'),true);
CREATE FUNCTION pg_temp.wire_clock(p timestamptz) RETURNS text LANGUAGE sql IMMUTABLE AS $clock$
    SELECT to_char(p AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
      coalesce('.'||nullif(rtrim(to_char(p AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z'
$clock$;
CREATE TEMP TABLE fixture_payload(kind text,body text);
SET LOCAL session_replication_role='replica';
DO $fixture$
DECLARE
    tenant uuid:='333d0000-0000-0000-0000-000000000001'; queue uuid:='333d0000-0000-0000-0000-000000000002';
    binding uuid:='333d0000-0000-0000-0000-000000000003'; agent uuid:='333d0000-0000-0000-0000-000000000004';
    work uuid:='333d0000-0000-0000-0000-000000000005'; attempt uuid:='333d0000-0000-0000-0000-000000000006';
    runtime uuid:='333d0000-0000-0000-0000-000000000007'; core uuid:='333d0000-0000-0000-0000-000000000008';
    boot uuid:='333d0000-0000-0000-0000-000000000009'; station uuid:='333d0000-0000-0000-0000-00000000000a';
    recipient uuid:='333d0000-0000-0000-0000-00000000000b'; ready_nonce uuid:='333d0000-0000-0000-0000-00000000000c';
    obs uuid:=gen_random_uuid(); source uuid:=gen_random_uuid(); call uuid:=gen_random_uuid(); request uuid:=gen_random_uuid();
    reservation_request uuid:=gen_random_uuid(); eligible uuid:=gen_random_uuid(); transfer_request uuid:=gen_random_uuid();
    issued timestamptz:=date_trunc('seconds',clock_timestamp())-interval '30 seconds';
    entered timestamptz:=issued-interval '3 minutes'; cutoff timestamptz:=issued+interval '8 seconds'; ready timestamptz:=issued+interval '4 seconds';
    park_commit timestamptz:=issued+interval '100 milliseconds'; park_at timestamptz:=issued+interval '99 milliseconds';
    granted timestamptz:=issued+interval '400 milliseconds'; progress timestamptz:=issued+interval '650 milliseconds';
    timer timestamptz:=progress+interval '2010 milliseconds'; remote_end timestamptz:=timer+interval '20 milliseconds';
    local_end timestamptz:=timer+interval '50 milliseconds';
    token bytea:=decode(repeat('06',32),'hex'); park_body bytea:=convert_to('synthetic initial Park','UTF8');
    custody_body bytea:=convert_to('synthetic exact custody','UTF8'); scope json;
    witnesses json; station_witness json; recipient_witness json; park_sequence bigint:=101;
BEGIN
    IF current_setting('qa.native_witnesses')<>'' THEN
        witnesses:=current_setting('qa.native_witnesses')::json;
        station_witness:=witnesses->'station';
        recipient_witness:=witnesses->'recipient';
        tenant:=(station_witness->>'tenant')::uuid;
        attempt:=(station_witness->>'attempt')::uuid;
        runtime:=(station_witness->>'runtime')::uuid;
        core:=(station_witness->>'switchCore')::uuid;
        boot:=(station_witness->>'adapterBoot')::uuid;
        station:=(recipient_witness->>'station')::uuid;
        recipient:=(recipient_witness->>'recipient')::uuid;
        ready_nonce:=(recipient_witness->>'readinessNonce')::uuid;
        cutoff:=(recipient_witness->>'originalDeadline')::timestamptz;
        ready:=(recipient_witness->>'readyUntil')::timestamptz;
        park_sequence:=(station_witness->'park'->>'sequence')::bigint;
        park_at:=(station_witness->'park'->>'rawAt')::timestamptz;
        park_commit:=(station_witness->>'commitAt')::timestamptz;
        local_end:=(station_witness->'terminal'->>'rawAt')::timestamptz;
        remote_end:=(recipient_witness->'terminal'->>'rawAt')::timestamptz;
        progress:='epoch'::timestamptz+(recipient_witness->>'nativeProgressUtcMicros')::bigint*interval '1 microsecond';
        issued:=(witnesses->>'claimIssuedAt')::timestamptz;
        granted:=(witnesses->>'grantAt')::timestamptz;
        entered:=issued-interval '3 minutes';
        IF issued IS NULL OR granted IS NULL OR cutoff>=clock_timestamp() OR issued>park_commit
            OR park_commit>granted OR granted>progress OR ready>cutoff THEN
            RAISE EXCEPTION 'native evidence has no consistent expired Platform authority';
        END IF;
    END IF;
    INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES(tenant,'physical-no-answer-d','Physical no-answer SQL fixture',token);
    INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
    VALUES(tenant,agent,'no-answer@example.invalid','Physical no-answer Agent','agent',decode(repeat('05',16),'hex'),token);
    INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES(tenant,queue,'Physical no-answer');
    INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available) VALUES(tenant,agent,true);
    INSERT INTO v2_voice.bindings(generation,tenant_id,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
    VALUES(binding,tenant,queue,true,true,true,true,true);
    INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES(tenant,binding,queue,obs,issued-interval '1 second');
    INSERT INTO v2_voice.callback_local_deferral_policy(tenant_id,queue_id,binding,customer_minutes,max_customer_attempts)
    VALUES(tenant,queue,binding,1,current_setting('qa.max_attempts')::integer);
    INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,voice_deadline)
    VALUES(tenant,source,queue,'voice:'||call,'Local voice call','callback_converted',entered,issued);
    INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,revision,assigned_agent_id,work_kind,callback_source_id)
    VALUES(tenant,work,queue,'callback:'||request,'Local queue callback','callback_reserved',entered,3,agent,'callback',source);
    INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
    VALUES(tenant,request,call,binding,queue,source,work,'local_fixture',issued-interval '2 seconds',issued-interval '1 second');
    INSERT INTO v2_voice.callback_reservations(tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline,state)
    VALUES(tenant,attempt,work,binding,queue,agent,2,reservation_request,token,cutoff,'reserved');
    INSERT INTO v2_voice.callback_station_runtimes(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
    VALUES(tenant,runtime,binding,queue,boot,core,obs);
    INSERT INTO v2_voice.callback_station_claims(tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,deadline,issued_at)
    VALUES(tenant,attempt,runtime,binding,queue,boot,core,obs,token,cutoff,issued);
    INSERT INTO v2_voice.callback_station_park_checkpoints(tenant_id,attempt_id,switch_core,station_leg,sequence,raw_at,commit_at,observed_at,canonical_body,digest,recorded_at)
    VALUES(tenant,attempt,core,station,park_sequence,park_at,park_commit,greatest(park_at,park_commit)+interval '5 milliseconds',park_body,sha256(park_body),greatest(park_at,park_commit)+interval '15 milliseconds');
    INSERT INTO v2_voice.callback_custody_attestations(tenant_id,attempt_id,eligibility_id,park_digest,station_leg,park_sequence,park_raw_at,park_commit_at,bound_at,expires_at,canonical_body,digest,recorded_at)
    VALUES(tenant,attempt,eligible,sha256(park_body),station,park_sequence,park_at,park_commit,greatest(park_at,park_commit)+interval '30 milliseconds',greatest(park_at,park_commit)+interval '1 second',custody_body,sha256(custody_body),greatest(park_at,park_commit)+interval '50 milliseconds');
    INSERT INTO v2_voice.callback_joined_attempts(tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
    VALUES(tenant,attempt,station,recipient,park_sequence,park_commit,granted);
    -- A real handoff retains its transfer. Without this row the join guard
    -- would never require the paired terminal settlement at apply time.
    INSERT INTO v2_voice.callback_custody_transfers(tenant_id,attempt_id,request_id,eligibility_id,custody_digest,
        switch_core,station_leg,recipient_leg,park_sequence,park_commit_at,transferred_at)
    VALUES(tenant,attempt,transfer_request,eligible,sha256(custody_body),core,station,recipient,park_sequence,park_commit,granted);
    INSERT INTO v2_voice.callback_custody_execution_grants(tenant_id,attempt_id,runtime_id,request_id,eligibility_id,switch_core,adapter_boot,station_leg,recipient_leg,
        custody_digest,readiness_nonce,readiness_digest,granted_at,original_deadline,execute_until)
    VALUES(tenant,attempt,runtime,transfer_request,eligible,core,boot,station,recipient,sha256(custody_body),ready_nonce,token,granted,cutoff,
        coalesce((witnesses->>'admissionDeadline')::timestamptz,least(cutoff,granted+interval '900 milliseconds')));
    INSERT INTO v2_voice.callback_browser_station_links(tenant_id,attempt_id,runtime_id,adapter_grant_id,adapter_boot,leaf_fingerprint,
        not_before,not_after,browser_request_id,browser_revision,offer_digest,bound_epoch,checkout_at,lease_digest,answer_at,answer_digest,ready_at,ready_until,claim_proof_digest)
    VALUES(tenant,attempt,runtime,gen_random_uuid(),boot,token,issued-interval '1 second',cutoff,gen_random_uuid(),3,token,1,
        issued-interval '400 milliseconds',token,issued-interval '300 milliseconds',token,
        coalesce((witnesses->>'readyAt')::timestamptz,issued-interval '100 milliseconds'),ready,token);
    INSERT INTO v2_voice.callback_local_no_answer_receipt_registry(tenant_id,attempt_id,runtime_id,kind,role_oid,leaf_fingerprint,enabled,not_before,capture_until,not_after)
    VALUES(tenant,attempt,runtime,'station','v2_callback_no_answer_station_report'::regrole,decode(current_setting('qa.station_leaf'),'hex'),true,issued-interval '1 second',cutoff+interval '15 seconds',clock_timestamp()+interval '3 hours'),
      (tenant,attempt,runtime,'recipient','v2_callback_no_answer_recipient_report'::regrole,decode(current_setting('qa.recipient_leaf'),'hex'),true,issued-interval '1 second',cutoff+interval '15 seconds',clock_timestamp()+interval '3 hours');
    INSERT INTO v2_voice.callback_local_no_answer_apply_registry(tenant_id,attempt_id,runtime_id,role_oid,leaf_fingerprint,enabled,not_before,not_after)
    VALUES(tenant,attempt,runtime,'v2_callback_no_answer_apply'::regrole,decode(current_setting('qa.apply_leaf'),'hex'),true,issued-interval '1 second',clock_timestamp()+interval '3 hours');

    IF witnesses IS NOT NULL THEN
        INSERT INTO fixture_payload(kind,body) VALUES ('station',station_witness::text),('recipient',recipient_witness::text);
        RETURN;
    END IF;
    scope:=json_build_object('tenant',tenant,'attempt',attempt,'runtime',runtime,'switchCore',core,'adapterBoot',boot);
    INSERT INTO fixture_payload(kind,body) VALUES ('station',regexp_replace((left(scope::text,-1) || ',' ||
      substr(json_build_object('park',json_build_object('leg',station,'sequence',101,'rawAt',pg_temp.wire_clock(park_at)),
        'terminal',json_build_object('leg',station,'sequence',104,'rawAt',pg_temp.wire_clock(local_end)),
        'commitAt',pg_temp.wire_clock(park_commit),'observedAt',pg_temp.wire_clock(local_end+interval '1 millisecond'))::text,2)),'[[:space:]]','','g')),
    ('recipient',regexp_replace((left(scope::text,-1) || ',' || substr(json_build_object('station',station,'recipient',recipient,'readinessNonce',ready_nonce,
        'originalDeadline',pg_temp.wire_clock(cutoff),'readyUntil',pg_temp.wire_clock(ready),
        'progress',json_build_object('leg',recipient,'sequence',102,'rawAt',pg_temp.wire_clock(progress+interval '1 millisecond')),
        'terminal',json_build_object('leg',recipient,'sequence',103,'rawAt',pg_temp.wire_clock(remote_end)),
        'observedAt',pg_temp.wire_clock(remote_end+interval '1 millisecond'),'nativeProgressUtcMicros',(extract(epoch FROM progress)*1000000)::bigint,
        'nativeProgressMonoMicros',5000000,'timerUtcMicros',(extract(epoch FROM timer)*1000000)::bigint,'timerMonoMicros',7010000,
        'branch','z9hG4bKreceipt','cseq',17)::text,2)),'[[:space:]]','','g'));
END;
$fixture$;
SET LOCAL session_replication_role='origin';
DO $retained$
DECLARE
    moved v2_voice.callback_custody_transfers%ROWTYPE;
BEGIN
    SELECT * INTO STRICT moved FROM v2_voice.callback_custody_transfers;
    BEGIN
        UPDATE v2_voice.callback_joined_attempts
        SET station_terminal_seq=moved.park_sequence+2,recipient_terminal_seq=moved.park_sequence+1,
            station_terminal_at=moved.transferred_at,recipient_terminal_at=moved.transferred_at,
            final_outcome='no-bridge',finalized_at=clock_timestamp()
        WHERE (tenant_id,attempt_id)=(moved.tenant_id,moved.attempt_id);
        RAISE EXCEPTION 'unwitnessed settlement of transferred custody was accepted';
    EXCEPTION WHEN check_violation THEN
        IF SQLERRM<>'transferred callback custody is retained' THEN RAISE; END IF;
    END;
    BEGIN
        DELETE FROM v2_voice.callback_joined_attempts WHERE (tenant_id,attempt_id)=(moved.tenant_id,moved.attempt_id);
        RAISE EXCEPTION 'transferred custody could be deleted';
    EXCEPTION WHEN check_violation THEN
        IF SQLERRM<>'transferred callback custody is retained' THEN RAISE; END IF;
    END;
END $retained$;
CREATE TABLE public.callback_no_answer_test_payload AS SELECT
    convert_to((SELECT body FROM fixture_payload WHERE kind='station'),'UTF8') AS station_body,
    convert_to((SELECT body FROM fixture_payload WHERE kind='recipient'),'UTF8') AS recipient_body;
COMMIT;
