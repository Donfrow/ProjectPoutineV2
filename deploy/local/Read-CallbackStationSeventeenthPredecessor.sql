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
    JOIN v2_routing.interactions t ON (t.tenant_id,t.id,t.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
    JOIN v2_routing.agent_state ag ON (ag.tenant_id,ag.agent_id)=(r.tenant_id,r.agent_id)
    WHERE (r.agent_id,t.state,t.revision)=('63eae123-7b07-42d4-9c2c-b422ba71a5ae','callback_waiting',4)
      AND t.assigned_agent_id IS NULL AND NOT ag.available
      AND (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('2782439f-0041-47ea-9384-a5c9917efeb5',
        '2716ce1d-f59d-4adf-be9c-07a2a56dbbad','fd0884c9-3274-4dbf-8d7a-3b4aab2adaf9','d9cb83f5-9c40-439f-a8d4-c8cd95f4c994')
      AND o.plan_digest=decode('46ff1654c71ccc8a6161a5934e4bb78ff22432f2306d58b885942bf0f8b168eb','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('45e1bdf9-2ac8-4178-9e3e-9442b3ac169e',
        '1fced57b-4b1e-48d7-a6de-28d260fd34bd',2,'2026-12-14 01:37:25.216054+00')
      AND (r.binding,r.queue_id)=('7d9fe961-d781-4af6-a20d-c2336e44a267','1b8ee946-76d8-4483-88aa-2dace7932b59')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','8edec4a5-93c0-4461-8ca7-70236d1cbef7')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-14 01:37:06.406009+00',
          '2026-12-14 01:37:12.090673+00','2026-12-14 01:37:12.244078+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('b47f42f7-7f68-42ef-8c65-796d6661019d',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('4e6b96f3-e445-4d79-8d6b-933da182c211','7b336d9a-55a6-4363-8f48-0bc22f36f9cf',
           '4d4d8a68-ca1d-4395-9592-04e5c8c39b7b','2026-12-14 01:37:12.526254+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('eb44305fd26608cd770ab08b002d7b40c554192f61a1fd168a9ba19b8a9d1896','hex')
      AND NOT ep.enabled AND NOT cp.enabled
      AND v.retired_at='2026-12-14 01:44:17.218930+00'::timestamptz
      AND v.retired_at>r.deadline AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND i.claimed_at IS NULL
      AND z.voice_pod='b30c1ddd-7c17-4f9e-91c1-11e1c0e430f1' AND v.adapter_boot='d14b5d49-6d88-4b72-95b3-87d6fe62fe33'
      AND p.prepared_at='2026-12-14 01:37:05.847113+00'
      AND (l.checkout_at,l.answer_at)=('2026-12-14 01:37:14.485553+00','2026-12-14 01:37:15.008091+00')
      AND l.ready_at IS NULL AND l.ready_until IS NULL AND l.claim_proof_digest IS NULL
      AND (l.lease_digest,l.answer_digest)=(
          decode('3d3c16b8f3ac8ce6800128ff18d2d4e6f750eccd1d124c8070064b6ddca536dc','hex'),
          decode('2091de705e7c6f02420a169d00ae70eb59ac6cdaf353043d0bec89a76380fc76','hex'))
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
      AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibilities c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_attestations c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proofs c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_sequences c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_connected_leases c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_claims c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_confirmations c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_claims c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_sequences c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id)))=1;
