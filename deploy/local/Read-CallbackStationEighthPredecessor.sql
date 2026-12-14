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
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('a6506e23-9ce8-4842-aa44-740ebe9198f4',
        '6cf8d115-df62-4a89-9657-df1a4e19d7b1','dc0760fc-c23b-4a25-9edb-20f362dda9d8','d525c07d-7694-4f54-b043-347549717674')
      AND o.plan_digest=decode('2a8b1cd0345a9014b1a9324e770bcdffd88b3d3258301e754ff73e9f9f23722a','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('3075477f-b797-486f-b04e-ca7369b33bb0',
        '64c8eaf4-b425-4ef4-a852-c2c586a0697c',2,'2026-12-13 21:47:48.388993+00')
      AND (r.binding,r.queue_id)=('0e50babf-6c09-44fb-8ee0-8df68ccb1857','87155bf2-d923-4b5a-9714-f81d69123b1a')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','70836e1c-c459-4711-9573-ea44e10ebf4b')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-13 21:47:29.153833+00',
          '2026-12-13 21:47:35.455602+00','2026-12-13 21:47:35.596305+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('f0678e2c-ce0a-414e-b6d0-7f30c5447af7',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('283071c4-4fc4-4fa9-a929-eb3ce1001b35','b8ec810b-e24a-4bea-b9f8-eaa39a8fab2e',
           '1990c1a5-3426-4b82-8f09-ebc94d0748e5','2026-12-13 21:47:35.801005+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('f332ad4ff0ea86221b07cb12e18c0777516cf7925f8a01c4d652eeb5a1a1027d','hex')
      AND NOT ep.enabled AND NOT cp.enabled
      AND v.retired_at='2026-12-13 22:10:09.496006+00' AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled
      AND i.claimed_at='2026-12-13 21:47:39.25135+00'
      AND z.voice_pod='ced81145-4674-4c48-854e-1856505a0e56' AND v.adapter_boot='714175fe-4809-4588-9af6-f9352bb2d033'
      AND p.prepared_at='2026-12-13 21:47:28.582379+00'
      AND (l.checkout_at,l.answer_at,l.ready_at,l.ready_until)=('2026-12-13 21:47:37.72672+00',
          '2026-12-13 21:47:38.156255+00','2026-12-13 21:47:38.651996+00','2026-12-13 21:47:43.651996+00')
      AND (l.lease_digest,l.answer_digest,l.claim_proof_digest)=(
          decode('cbfe27a262acb06de3382e26bd77c277370527231d87e3be1d8b0323a4b3b4fc','hex'),
          decode('fbb712fd54cd85932046454a562e77721035ccbab5aed33287910778081989c7','hex'),
          decode('12def5a5f7336d87f50b5fafc0db03ce6517163f590b443b52ff9d7d6a22f4a0','hex'))
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id))=2
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id)
            AND NOT g.enabled AND g.not_before=a.armed_at AND g.not_after=r.deadline
            AND ((g.purpose,g.role_oid,g.leaf_fingerprint)=('claim',a.claim_role,a.claim_leaf)
                 OR (g.purpose,g.role_oid,g.leaf_fingerprint)=('witness',a.witness_role,a.witness_leaf)))=2
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibilities c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_attestations c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfer_legs c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grant_preparations c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_preparations c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_connected_enrollments c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_intents c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND (SELECT count(*) FROM v2_voice.callback_station_claims c
          WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.binding,c.queue_id,c.adapter_boot,c.switch_core,c.observation_id,c.token_digest,c.deadline,c.issued_at)=
          (p.tenant_id,p.attempt_id,v.runtime_id,r.binding,r.queue_id,v.adapter_boot,v.switch_core,v.observation_id,i.token_digest,r.deadline,i.claimed_at)
            AND c.stop_reason='expired' AND c.settlement_kind='runtime-drained' AND c.station_leg IS NULL
            AND c.evidence_at=v.drained_at AND c.settled_at>=c.evidence_at)=1
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id)))=1;
