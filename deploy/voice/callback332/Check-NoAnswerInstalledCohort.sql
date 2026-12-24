INSERT INTO v2_voice.callback_333_no_answer_installed_cohort
    (cohort_id,tenant_id,attempt_id,runtime_id,binding,queue_id,station_generation,voice_pod,switch_core,adapter_boot,
     station_leaf,recipient_leaf,apply_leaf,not_before,not_after)
SELECT '333d0000-0000-0000-0000-00000000008c',m.tenant_id,m.attempt_id,m.runtime_id,a.binding,a.queue_id,m.station_generation,
       a.voice_pod,a.switch_core,a.adapter_boot,decode(repeat('51',32),'hex'),decode(repeat('52',32),'hex'),decode(repeat('53',32),'hex'),
       a.not_before,m.deadline+interval '45 seconds'
FROM v2_voice.callback_enrollment_qa_promotions m
JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
WHERE m.attempt_id='333d0000-0000-0000-0000-000000000006';

DO $test$
BEGIN
    IF has_table_privilege('v2_routing','v2_voice.callback_333_no_answer_installed_cohort','SELECT')
       OR has_function_privilege('v2_routing','v2_voice.read_installed_callback_no_answer_actor_ownership(uuid,uuid,uuid,uuid)','EXECUTE') THEN
        RAISE EXCEPTION 'A product role can access the protected cohort';
    END IF;
    BEGIN
        UPDATE v2_voice.callback_333_no_answer_installed_cohort SET not_after=not_after+interval '1 second';
        RAISE EXCEPTION 'Cohort modification succeeded';
    EXCEPTION WHEN raise_exception THEN
        IF SQLERRM<>'The no-answer cohort is immutable' THEN RAISE; END IF;
    END;
    BEGIN
        INSERT INTO v2_voice.callback_333_no_answer_installed_cohort
        SELECT '333d0000-0000-0000-0000-00000000008d',tenant_id,attempt_id,runtime_id,binding,queue_id,station_generation,
           voice_pod,switch_core,adapter_boot,apply_leaf,station_leaf,recipient_leaf,not_before,not_after
        FROM v2_voice.callback_333_no_answer_installed_cohort;
        RAISE EXCEPTION 'Cross-purpose leaf reuse succeeded';
    EXCEPTION WHEN raise_exception THEN
        IF SQLERRM<>'A no-answer leaf already belongs to a cohort' THEN RAISE; END IF;
    END;
END;
$test$;
