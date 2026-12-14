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
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('3056064b-320d-45b2-a918-5678790372e4',
        'c02f97ba-6aa7-4874-a4ad-25bfdf0b0199','f0c810c7-d315-486d-b736-a72ac400e108','b60938fb-6275-43e6-bb8f-c3f69e7ba174')
      AND o.plan_digest=decode('6113a2cfc729914efb4d3f52c912ca968322cc8d4e0ba7a07b2790ab7d912de7','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('b9d078bb-3d88-4bfc-afaa-db1941e4d5e2',
        '10b544b7-3679-44d1-8283-3acecbbeaa86',2,'2026-12-13 22:35:26.421121+00')
      AND (r.binding,r.queue_id)=('8e3fe81b-5b7e-4442-88cb-e7cd93c1fe64','1914d44d-16ec-4b9a-8574-0b0e9f5daac8')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','c06289c7-9372-4a65-a201-ed7c8d22f70f')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-13 22:35:07.206396+00',
          '2026-12-13 22:35:12.152455+00','2026-12-13 22:35:12.324136+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('ba7c0fe2-df3c-4fab-b0be-4f2577f64725',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('4404dbd1-a427-4687-af3f-6ec9a463d904','5d79b603-145d-4ce6-b0b9-30df1bd47a15',
           '2355bd7b-c512-4d43-8fde-fd6c154ad4fc','2026-12-13 22:35:12.553812+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('8eb5015edfefc2d37c75e275d759e8cb9cbb19ee427ce0dc99d85c624a119e9d','hex')
      AND NOT ep.enabled AND NOT cp.enabled
      AND v.retired_at='2026-12-13 22:52:06.431911+00' AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled
      AND i.claimed_at='2026-12-13 22:35:16.245016+00'
      AND z.voice_pod='bbef7c9f-976b-4927-9bf2-e32bb2a56a80' AND v.adapter_boot='7f85887a-a82b-47d5-93a4-acc786295c0e'
      AND p.prepared_at='2026-12-13 22:35:06.707151+00'
      AND (l.checkout_at,l.answer_at,l.ready_at,l.ready_until)=('2026-12-13 22:35:14.21465+00',
          '2026-12-13 22:35:14.731114+00','2026-12-13 22:35:15.593036+00','2026-12-13 22:35:20.593036+00')
      AND (l.lease_digest,l.answer_digest,l.claim_proof_digest)=(
          decode('5a737751458659bf024cccea1565a4853bf2b80604450f416f72ea7178dcb281','hex'),
          decode('a3b00477193665ba0ec0467e7db517975ee2d19d1673f816f82b3ccbd234d14e','hex'),
          decode('e384461373dbcb3766eee86941cc3743da740f303a1c8899a5da4c38ea604685','hex'))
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
