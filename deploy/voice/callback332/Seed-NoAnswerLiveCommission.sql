INSERT INTO v2_voice.callback_333_06_live_commission
SELECT '333dec1606','333d0000-0000-0000-0000-00000000008c',a.tenant_id,a.queue_id,a.binding,m.runtime_id,a.station_generation,
    a.voice_pod,'333d0000-0000-0000-0000-00000000008d',a.switch_core,
    ARRAY[decode(repeat('51',32),'hex'),decode(repeat('52',32),'hex'),decode(repeat('53',32),'hex')],a.not_before,m.deadline+interval '60 seconds'
FROM v2_voice.callback_enrollment_qa_authority a JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation)
WHERE m.attempt_id='333d0000-0000-0000-0000-000000000006';
BEGIN;
SET LOCAL session_replication_role='replica';
INSERT INTO v2_voice.callback_local_station_operator_plans
SELECT tenant_id,generation,decode(repeat('57',32),'hex') FROM v2_voice.callback_333_06_live_commission;
COMMIT;
