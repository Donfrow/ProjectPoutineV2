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
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('f381ea77-909e-4e73-a975-32107cfbbfa0',
        '4e111a5e-6c8d-4eda-9ce2-173d783f1716','78a97d58-d728-4968-8a01-f540299a26d6','d1ae5153-f285-42dc-a4d6-2c6094c0e532')
      AND o.plan_digest=decode('5abed7e65c41451f407c258d2797c67e8d331bea6774138a0ed9d4228e512859','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('2be043f8-3fc7-4388-a2aa-590217b2092a',
        '29a705fb-bea5-4d54-8029-56ae3bfd558e',2,'2026-12-14 00:14:20.247708+00')
      AND (r.binding,r.queue_id)=('eeabe93b-8a29-4ea4-a952-c08ed8ce56ed','a253eec4-efce-4778-982a-7ecf277576e1')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','c6c49dd9-a398-4b5a-a87c-3dd090aa6623')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-14 00:13:58.354882+00',
          '2026-12-14 00:14:03.42923+00','2026-12-14 00:14:03.827258+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('9c6719dc-d148-42fa-a12c-b12e0c3c8bca',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('0f0e5e41-c3d5-4fdc-993f-ea09e8059c4f','49d48d09-e907-4f8d-b0ed-bfdfdb4d1053',
           'b3ab2842-74d0-49de-8354-e75bb4a917d6','2026-12-14 00:14:04.196096+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('a0d35a78a319be7c0a7e5d8faf26c8c65620125da51db80c6a7b1e5600f29b77','hex')
      AND NOT ep.enabled AND NOT cp.enabled
      AND v.retired_at='2026-12-14 00:23:50.161178+00' AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND i.claimed_at IS NULL
      AND z.voice_pod='0e3c9beb-311c-4bbe-92a7-f82ec74cef8a' AND v.adapter_boot='11658708-8ad1-4171-8fb6-96c38974bf87'
      AND p.prepared_at='2026-12-14 00:13:58.061459+00'
      AND (l.checkout_at,l.answer_at)=('2026-12-14 00:14:06.42552+00','2026-12-14 00:14:07.244469+00')
      AND (l.ready_at,l.ready_until,l.claim_proof_digest)=('2026-12-14 00:14:08.493462+00','2026-12-14 00:14:13.493462+00',
          decode('4d56c6a2d5cbaa44e3ad341c6bb8b768ef1dbe2fe82e92be0a00e7d5f75eee8e','hex'))
      AND l.answer_at<=l.ready_at AND l.ready_at<l.ready_until AND l.ready_until<r.deadline
      AND (l.lease_digest,l.answer_digest)=(
          decode('20dc1c3f06e637f3b2b8810b9ad626900ec16322179e4ac885c845c844672382','hex'),
          decode('505f683dc0c3549b929237cb76616485d3b64baafd70f5e9bb85d0263aed6b4d','hex'))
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
