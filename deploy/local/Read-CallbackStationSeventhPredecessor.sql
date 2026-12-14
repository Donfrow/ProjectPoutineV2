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
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd',
        '0285b03e-502b-439d-ac5a-d1094fef6e0a','20d31689-5279-4338-8f56-73fee540f4bb','1b3b71f8-196b-470d-8e2f-30394ed90054')
      AND o.plan_digest=decode('f2cf6492b27d7c24e7b56a0f91ed1a0a73b65ba67e3c3c0005bc65c08abfe755','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('acd2feb4-3fcd-48fd-90e0-dd05b49085d3',
        'cf57b71b-c882-4a31-8326-c3bc40189d21',2,'2026-12-13 21:28:18.879904+00')
      AND (r.binding,r.queue_id)=('9cc711c2-29b6-43d1-a412-e1c86bc832e6','8622d1a1-97f7-417a-b832-cafcebae5176')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','6785d9e1-1c54-42d5-906d-826a0a6e8642')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-13 21:27:59.843516+00',
          '2026-12-13 21:28:10.824661+00','2026-12-13 21:28:10.974421+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('82d611e3-311a-41ee-8659-8a3f47a6d4c3',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('f247026c-6531-4286-816a-58723e89ddd1','a3ff2923-c591-4f9a-a0b4-6b22dcf8bb32',
           '0407bceb-411d-4607-af6a-1d3163030d6b','2026-12-13 21:28:11.235483+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('e2b337f6ddc29ca885b5e6014e2b00d1e2c1e196d352533bc2a3359f382fb672','hex')
      AND NOT ep.enabled AND NOT cp.enabled
      AND v.retired_at='2026-12-13 21:36:02.627766+00' AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND i.claimed_at IS NULL
      AND (l.checkout_at,l.answer_at,l.ready_at,l.ready_until)=('2026-12-13 21:28:14.511508+00',
          '2026-12-13 21:28:14.8264+00','2026-12-13 21:28:15.234696+00',r.deadline)
      AND (l.lease_digest,l.answer_digest,l.claim_proof_digest)=(
          decode('0ed1d35ad95e5df1c0d1d9ca37839b79ed1acdd81765d3b29fd949eb9bd901d7','hex'),
          decode('1d7af81c5aed032877003d246e70c4338ac529f5e113b292714395a2d7ebaa61','hex'),
          decode('561b31c00ae99aecd254b7aeb63b8900c6275fa9fa05feb8c355863b3586b062','hex'))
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
