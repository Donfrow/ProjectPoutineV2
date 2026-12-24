-- Append after the base no-answer fixture through the original runtime insert.
    INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES(tenant,agent,token,cutoff);
    INSERT INTO v2_voice.callback_enrollment_qa_authority(tenant_id,binding,queue_id,observation_id,station_generation,voice_pod,
        switch_core,adapter_boot,launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,not_before,not_after,enabled)
    VALUES(tenant,binding,queue,obs,station,gen_random_uuid(),core,boot,decode(repeat('41',32),'hex'),decode(repeat('42',32),'hex'),
        decode(repeat('43',32),'hex'),decode(repeat('44',32),'hex'),issued,cutoff,true);
    INSERT INTO v2_voice.callback_enrollment_qa_promotions(tenant_id,attempt_id,station_generation,runtime_id,deadline,promoted_at)
    VALUES(tenant,attempt,station,runtime,cutoff,issued);
    INSERT INTO v2_voice.callback_local_station_native_arms(tenant_id,station_generation,attempt_id,runtime_id,claim_role,witness_role,
        claim_leaf,witness_leaf,armed_at,deadline,witness_report_until)
    VALUES(tenant,station,attempt,runtime,'v2_callback_station_service_executor'::regrole,'v2_callback_station_witness'::regrole,
        decode(repeat('43',32),'hex'),decode(repeat('44',32),'hex'),issued,cutoff,cutoff+interval '20 seconds');
    INSERT INTO v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled,evidence_version,claim_mode)
    VALUES(tenant,attempt,runtime,gen_random_uuid(),token,true,2,'browser');
    INSERT INTO v2_voice.callback_station_service_grants(role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after)
    VALUES('v2_callback_station_service_executor'::regrole,decode(repeat('43',32),'hex'),tenant,attempt,runtime,'claim',true,issued,cutoff);
    INSERT INTO v2_voice.callback_browser_link_epochs(tenant_id,epoch) VALUES(tenant,1);
    INSERT INTO v2_voice.callback_browser_station_links(tenant_id,attempt_id,runtime_id,adapter_grant_id,adapter_boot,leaf_fingerprint,
        enabled,not_before,not_after,browser_request_id,browser_revision,offer_digest,bound_epoch,checkout_at,lease_digest,answer_at,
        answer_digest,ready_at,ready_until,claim_proof_digest)
    VALUES(tenant,attempt,runtime,gen_random_uuid(),boot,decode(repeat('42',32),'hex'),true,issued,cutoff,gen_random_uuid(),3,token,
        1,issued,token,issued+interval '50 milliseconds',token,issued+interval '100 milliseconds',ready,token);
END;
$fixture$;
COMMIT;

CREATE FUNCTION pg_temp.acquire(p_token uuid,p_extend interval DEFAULT interval '0 seconds',p_alias boolean DEFAULT false) RETURNS boolean
LANGUAGE sql AS $fixture_acquire$
    SELECT v2_voice.acquire_callback_no_answer_actors(r.tenant_id,r.attempt_id,l.runtime_id,'333d0000-0000-0000-0000-00000000000c',
        p_token,l.ready_until-interval '1 second',l.ready_until,r.deadline,r.deadline+interval '15 seconds',r.deadline+interval '45 seconds'+p_extend,
        decode(repeat('51',32),'hex'),decode(repeat(CASE WHEN p_alias THEN '51' ELSE '52' END,32),'hex'),decode(repeat('53',32),'hex'),
        'SCRAM-SHA-256$4096:'||encode(decode(repeat('11',16),'hex'),'base64')||'$'||encode(decode(repeat('61',32),'hex'),'base64')||':'||encode(decode(repeat('71',32),'hex'),'base64'),
        'SCRAM-SHA-256$4096:'||encode(decode(repeat('22',16),'hex'),'base64')||'$'||encode(decode(repeat('62',32),'hex'),'base64')||':'||encode(decode(repeat('72',32),'hex'),'base64'),
        'SCRAM-SHA-256$4096:'||encode(decode(repeat('33',16),'hex'),'base64')||'$'||encode(decode(repeat('63',32),'hex'),'base64')||':'||encode(decode(repeat('73',32),'hex'),'base64'))
    FROM v2_voice.callback_reservations r JOIN v2_voice.callback_browser_station_links l USING(tenant_id,attempt_id)
    WHERE r.attempt_id='333d0000-0000-0000-0000-000000000006';
$fixture_acquire$;

BEGIN;
SAVEPOINT pending;
DO $test$ BEGIN
    IF pg_temp.acquire('333d0000-0000-0000-0000-000000000064',interval '30 seconds')
       OR pg_temp.acquire('333d0000-0000-0000-0000-000000000064',interval '0 seconds',true) THEN
        RAISE EXCEPTION 'Out-of-window or cross-role reused leaf acquired authority'; END IF;
    IF NOT pg_temp.acquire('333d0000-0000-0000-0000-000000000064') THEN RAISE EXCEPTION 'Scoped acquisition failed'; END IF;
END $test$;
ROLLBACK TO pending;
DO $test$ BEGIN
    IF EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry)
       OR EXISTS (SELECT FROM pg_roles WHERE rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report',
            'v2_callback_no_answer_apply') AND rolcanlogin) THEN RAISE EXCEPTION 'An aborted acquisition leaked authority'; END IF;
    IF NOT pg_temp.acquire('333d0000-0000-0000-0000-000000000064') THEN RAISE EXCEPTION 'Rollback consumed the owner token'; END IF;
END $test$;
COMMIT;

CREATE FUNCTION pg_temp.close_owner(token uuid) RETURNS boolean LANGUAGE sql AS $fixture_close$
    SELECT v2_voice.close_callback_no_answer_actors('333d0000-0000-0000-0000-000000000001','333d0000-0000-0000-0000-000000000006',
        '333d0000-0000-0000-0000-000000000007','333d0000-0000-0000-0000-00000000000c',token);
$fixture_close$;
DO $test$ BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.read_callback_no_answer_actor_ownership('333d0000-0000-0000-0000-000000000001',
        '333d0000-0000-0000-0000-000000000006','333d0000-0000-0000-0000-000000000007')
        WHERE acquisition_token='333d0000-0000-0000-0000-000000000064' AND closed_at IS NULL)
        OR pg_temp.acquire('333d0000-0000-0000-0000-000000000065')
        OR pg_temp.close_owner('333d0000-0000-0000-0000-000000000065') THEN
        RAISE EXCEPTION 'Exact acquisition recovery or loser isolation failed'; END IF;
END $test$;

BEGIN;
DO $test$ BEGIN
    IF NOT pg_temp.close_owner('333d0000-0000-0000-0000-000000000064') THEN RAISE EXCEPTION 'Exact close failed'; END IF;
END $test$;
ROLLBACK;
DO $test$ BEGIN
    IF (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipt_registry WHERE enabled)<>2
        OR (SELECT count(*) FROM v2_voice.callback_local_no_answer_apply_registry WHERE enabled)<>1
        OR NOT pg_temp.close_owner('333d0000-0000-0000-0000-000000000064') THEN RAISE EXCEPTION 'Close rollback leaked a partial seal'; END IF;
END $test$;

DO $test$ BEGIN
    IF NOT pg_temp.close_owner('333d0000-0000-0000-0000-000000000064') OR pg_temp.acquire('333d0000-0000-0000-0000-000000000066')
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry WHERE enabled)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry WHERE enabled)
       OR EXISTS (SELECT FROM pg_authid WHERE rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report',
          'v2_callback_no_answer_apply') AND (rolcanlogin OR rolpassword IS NOT NULL)) THEN
        RAISE EXCEPTION 'Reseal replay or immutable spent-attempt check failed'; END IF;
END $test$;
SELECT 'Exact no-answer acquisition, ownership readback, rollback, and three-role reseal passed.';
