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
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('02f4f2c2-e127-4db6-b809-b19752288857',
        'a233adc6-1ef4-4666-a5d1-1009d27c8531','400b490b-f0c1-4f41-9e88-91a6442c3b1e','4f4bd001-7c56-44b1-ab48-b01e4136ec72')
      AND o.plan_digest=decode('22cdb8dd7501e1fd637aa8c5d3d899c041b590d45a691b57f078577ac8bda7c4','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('43fdd832-6f08-4960-8a1e-ff16044ad064',
        'c0679a0a-c992-49ab-8d01-ce194ece64d9',2,'2026-12-13 23:20:45.39586+00')
      AND (r.binding,r.queue_id)=('0b8ff675-7146-469a-82e4-5ca0253d6b12','d7f9487d-fdad-4c5a-a992-6c345ea4104e')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','87e41f04-0887-41a2-be66-6166ccbe108c')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-13 23:20:23.734131+00',
          '2026-12-13 23:20:28.295171+00','2026-12-13 23:20:28.442453+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('444a6f14-4286-48fa-b6a3-6c7d531e5a7f',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('1de128fa-7c3f-46a1-9518-afb0a195000c','ab9060c0-fb67-41f3-aafe-c97a537df137',
           '729d4bfa-c3fb-4844-9061-1a8da735967c','2026-12-13 23:20:28.6003+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('d9f02d6af3066234d6070c3e754b06cd764cb2c538b12a0035d189a69ba92883','hex')
      AND NOT ep.enabled AND NOT cp.enabled
      AND v.retired_at='2026-12-13 23:26:58.303837+00' AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND i.claimed_at IS NULL
      AND z.voice_pod='6e4a1b5a-6f92-4fbd-8539-c50015cad38e' AND v.adapter_boot='d60c08f0-db86-44f4-8f8c-6006a299922a'
      AND p.prepared_at='2026-12-13 23:20:23.429231+00'
      AND (l.checkout_at,l.answer_at)=('2026-12-13 23:20:30.41303+00','2026-12-13 23:20:31.433222+00')
      AND l.ready_at IS NULL AND l.ready_until IS NULL AND l.claim_proof_digest IS NULL
      AND (l.lease_digest,l.answer_digest)=(
          decode('7e27786c6cc3b98eeece03b597d57ffc6a89f317a0ef97668bb00473c2d690ac','hex'),
          decode('d250417799faa38315d8d818374caab80911c0140ba24ef9540e8931839a5018','hex'))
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
