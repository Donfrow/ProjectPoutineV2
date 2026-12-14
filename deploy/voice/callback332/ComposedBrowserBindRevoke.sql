-- Revoke only the independently committed scratch bind before its cutoff.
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
DO $$ BEGIN RAISE EXCEPTION 'composed Browser revocation requires its independent released database'; END $$;
\endif
UPDATE v2_voice.callback_enrollment_qa_authority a SET enabled=false
WHERE (a.tenant_id,a.station_generation)=(:'tenant'::uuid,:'generation'::uuid)
    AND a.enabled AND EXISTS (
        SELECT FROM v2_voice.callback_enrollment_qa_promotions p
        JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
        WHERE (p.tenant_id,p.station_generation,p.attempt_id)=(a.tenant_id,a.station_generation,:'attempt'::uuid)
            AND l.enabled AND l.bound_epoch=1 AND clock_timestamp()<p.deadline
    )
RETURNING tenant_id AS revoked_tenant \gset
SELECT NOT enabled AND bound_epoch=1 AND num_nonnulls(checkout_at,answer_at,ready_at)=0 AS fenced
FROM v2_voice.callback_browser_station_links WHERE (tenant_id,attempt_id)=(:'revoked_tenant'::uuid,:'attempt'::uuid);
COMMIT;
