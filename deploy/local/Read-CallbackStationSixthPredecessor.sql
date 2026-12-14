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
    JOIN v2_voice.callback_recipient_eligibility_preparations ep USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_custody_preparations cp USING (tenant_id,attempt_id,runtime_id)
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('f917bb00-4b49-41b2-9547-d00e0c2d394f',
        'd27f29c1-d453-49c3-85d5-bddb621eddae','4e213c54-6db3-4cd9-bcda-04e1d91626c1','b4eb32e0-fbec-4acf-b027-a38e7bf321b4')
      AND o.plan_digest=decode('0602f2b8c7a67c4f93d8284c4d2145ab67f1d5b88185b3e83be01793d7fc30d5','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('8330b5be-a113-4fae-be49-21ed4cdee5e4',
        '52096c57-89d1-4731-8599-f46f01296128',2,'2026-12-13 21:02:12.579656+00')
      AND (r.binding,r.queue_id)=('99f886e1-f162-4782-b238-05d2084482af','a349baa4-ea1d-4071-a7ef-c16071fa3e6f')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','84621909-ef39-4c3e-9dbd-dd43e9f33905')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-13 21:01:51.903236+00',
          '2026-12-13 21:02:00.70001+00','2026-12-13 21:02:00.872165+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('7b564180-1127-4b63-bbe0-c7a89e951468',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('88c8acf4-d7f6-41da-bea1-7a110c4822cc','6c29dc3a-014b-4335-a410-eb9d26f68844',
           'a853876e-4216-4fa1-a0fe-a3b2a7efa6a2','2026-12-13 21:02:01.092872+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('c25a5bb4d895ad07715fb82dd29c4291e26407df6e02913b979d91b23dcbdf9f','hex')
      AND NOT ep.enabled AND NOT cp.enabled
      AND v.retired_at='2026-12-13 21:10:30.409482+00' AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND i.claimed_at IS NULL
      AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id))=2
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id)
            AND NOT g.enabled AND g.not_before=a.armed_at AND g.not_after=r.deadline
            AND ((g.purpose,g.role_oid,g.leaf_fingerprint)=('claim',a.claim_role,a.claim_leaf)
                 OR (g.purpose,g.role_oid,g.leaf_fingerprint)=('witness',a.witness_role,a.witness_leaf)))=2
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_intents c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id)))=1;
