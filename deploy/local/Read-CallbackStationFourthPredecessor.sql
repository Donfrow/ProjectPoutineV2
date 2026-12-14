SELECT (SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts p
    JOIN v2_voice.callback_local_station_operator_plans o USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority z USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_local_station_native_arms a USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs e USING (tenant_id)
    JOIN v2_voice.callback_browser_intents b USING (tenant_id,attempt_id)
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('8bf73100-da1c-4427-9864-1129c14bb619',
        '458b185a-a83a-4c9c-b51a-83292620eabb','a728a7f2-bf2e-44ee-86dc-df080d2536f3','3c004bee-e5fa-41a1-84de-602da95edca3')
      AND o.plan_digest=decode('ab94cd9a486482986d569fd194ee844265fecafd56ad61b478a1ae5f4465ac24','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('0cdfd7a8-f8ab-47ba-9fc7-a7366fde3552',
        '828be348-3c21-43cf-a943-8cf962c74d47',2,'2026-12-13 20:25:16.882918+00')
      AND (r.binding,r.queue_id)=('8c3b3fda-e91c-4a3b-87fc-51b8ffcf89d6','0e4965da-5b82-48e6-ad93-4d993b67ee6b')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','ade1dd8f-4ae8-40e6-9b63-25c7babbd710')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-13 20:24:53.915893+00',
          '2026-12-13 20:24:59.025501+00','2026-12-13 20:24:59.175229+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('fa53b1cb-f6b5-44c3-bd25-a80b8ef89028',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND v.retired_at>=r.deadline AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND i.claimed_at IS NULL
      AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id))=2
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id)
            AND NOT g.enabled AND g.not_before=a.armed_at AND g.not_after=r.deadline
            AND ((g.purpose,g.role_oid,g.leaf_fingerprint)=('claim',a.claim_role,a.claim_leaf)
                 OR (g.purpose,g.role_oid,g.leaf_fingerprint)=('witness',a.witness_role,a.witness_leaf)))=2
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id)))=1;
