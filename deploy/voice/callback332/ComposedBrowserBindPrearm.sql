-- Run while the unmodified Chrome Reserve request is paused at request stage.
BEGIN;
SET LOCAL lock_timeout='250ms';
SET LOCAL statement_timeout='3s';
SELECT current_database()='poutine_v2' AND current_user='v2_bootstrap' AND SESSION_USER='v2_bootstrap'
    AND (SELECT system_identifier::text FROM pg_control_system())=:'scratch_system'
    AND :'scratch_system'<>'7714077369538420775'
    AND EXISTS (SELECT FROM v2_voice.callback_sealed_browser_binding_install
        WHERE wrapper_sha256='b629c8d39bcf7acfe513ca4026eda30d0839a0a2504ee4973507f11cfef8fa60')
    AS exact_target \gset
\if :exact_target
\else
DO $$ BEGIN RAISE EXCEPTION 'composed Browser prearm requires its independent released database'; END $$;
\endif
WITH offered AS (
    SELECT a.tenant_id,a.station_generation,i.id,i.assigned_agent_id,i.offer_expires_at
    FROM v2_voice.callback_enrollment_qa_authority a
    JOIN v2_voice.callback_browser_link_epochs e ON e.tenant_id=a.tenant_id AND e.epoch=1
    JOIN v2_voice.callback_requests q ON (q.tenant_id,q.binding,q.queue_id)=(a.tenant_id,a.binding,a.queue_id)
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(q.tenant_id,q.callback_task)
    WHERE a.tenant_id=:'tenant' AND a.enabled AND clock_timestamp()>=a.not_before
        AND (i.id,i.assigned_agent_id,i.state)=(:'interaction'::uuid,:'agent'::uuid,'callback_offered')
        AND clock_timestamp()<i.offer_expires_at AND i.offer_expires_at<=a.not_after
        AND q.recipient_kind='local_fixture' AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_source_plans p
            WHERE (p.tenant_id,p.station_generation)=(a.tenant_id,a.station_generation))
    FOR UPDATE OF i
)
INSERT INTO v2_voice.callback_enrollment_qa_source_plans(tenant_id,station_generation,interaction_id,agent_id,reserve_request_id,
    prepare_request_id,runtime_id,native_request_id,adapter_grant_id,token_digest,not_before,not_after)
SELECT tenant_id,station_generation,id,assigned_agent_id,:'reserve_request',:'prepare_request',:'runtime',:'native_request',:'adapter_grant',
    sha256(gen_random_uuid()::text::bytea),clock_timestamp(),offer_expires_at
FROM offered RETURNING reserve_request_id \gset
COMMIT;
SELECT :'reserve_request_id';
