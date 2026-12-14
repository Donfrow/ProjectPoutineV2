WITH expected(tenant, generation, attempt, interaction, prepare, plan, cutoff) AS (
    VALUES
        ('f5bbc6f9-e004-477e-8953-0788632f00cc'::uuid,'b83171ca-eb53-4d78-94bd-c28e85f83401'::uuid,
         '29a8a6c4-a9cb-46b9-ac9f-f898b50ef2b4'::uuid,'371a79ac-83fc-4122-abbc-ff3bcbcdc2aa'::uuid,
         '1ecb6b42-022a-4c5a-bcc4-055faa16e0e4'::uuid,'f1a0ce3a8675edf729f51ba78f2db001164f52910d2b427ded4e6099ea9c54e8',
         '2026-12-13 19:33:16.704674+00'::timestamptz),
        ('bbbf2e8f-fdf9-452b-9be5-f7c761376812','f885106c-afa3-4781-9541-8502d91cf672',
         '7f88e6ea-2958-49ab-af78-5ac4d1217a83','af4f4a77-f05c-4787-9acb-ac6f1afcb93c',
         'cdf41d5c-3e64-4855-8869-6c3b9c6abf29','3504a17a4611e3afcc7a1ae70ee8ac9cbfe9e8c0e19c99d14dcf45841d3c626e',
         '2026-12-13 20:02:49.199039+00')
), history AS (
    SELECT e.tenant,e.attempt FROM expected e
    JOIN v2_voice.callback_local_station_operator_plans p
        ON (p.tenant_id,p.station_generation,p.plan_digest)=(e.tenant,e.generation,decode(e.plan,'hex'))
    JOIN v2_voice.callback_enrollment_qa_authority a
        ON (a.tenant_id,a.station_generation)=(e.tenant,e.generation)
    JOIN v2_voice.callback_enrollment_qa_receipts q
        ON (q.tenant_id,q.station_generation,q.attempt_id,q.request_id,q.deadline)=(e.tenant,e.generation,e.attempt,e.prepare,e.cutoff)
    JOIN v2_voice.callback_reservations r
        ON (r.tenant_id,r.attempt_id,r.interaction_id,r.deadline)=(e.tenant,e.attempt,e.interaction,e.cutoff)
    WHERE NOT a.enabled AND a.not_after<=clock_timestamp() AND r.state='expired'
), second AS (
    SELECT h.attempt FROM history h
    JOIN v2_voice.callback_enrollment_qa_promotions m ON (m.tenant_id,m.attempt_id)=(h.tenant,h.attempt)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs ep USING (tenant_id)
    WHERE m.attempt_id='7f88e6ea-2958-49ab-af78-5ac4d1217a83' AND ep.epoch=0
      AND (m.station_generation,m.runtime_id,m.promoted_at,m.deadline)=
          ('f885106c-afa3-4781-9541-8502d91cf672','8e01c5b2-db34-4228-98b7-275f8c3586d4',
           '2026-12-13 20:02:28.002974+00','2026-12-13 20:02:49.199039+00')
      AND NOT l.enabled AND l.browser_request_id IS NULL AND l.bound_epoch IS NULL
      AND NOT i.enabled AND i.claimed_at IS NULL
      AND v.retired_at='2026-12-13 20:11:40.636748+00' AND v.drained_at=v.retired_at
)
SELECT session_user='v2_bootstrap' AND current_user='v2_bootstrap' AND current_database()='poutine_v2'
  AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
  AND (SELECT count(*) FROM history)=2 AND (SELECT count(*) FROM second)=1
  AND (SELECT count(*) FROM v2_voice.callback_enrollment_qa_promotions m JOIN expected e ON e.tenant=m.tenant_id)=1
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms a JOIN expected e ON e.tenant=a.tenant_id)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c JOIN expected e ON e.tenant=c.tenant_id)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed');
