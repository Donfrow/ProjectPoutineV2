SELECT r.attempt_id,r.deadline,(v.retired_at IS NOT NULL) AS cleaned
FROM v2_voice.callback_local_station_operator_plans op
JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation,attempt_id)
JOIN v2_voice.callback_local_station_native_arms h USING (tenant_id,station_generation,attempt_id,runtime_id)
JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
JOIN v2_voice.callback_station_service_intents n USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
JOIN v2_voice.callback_browser_intents b USING (tenant_id,attempt_id)
JOIN v2_routing.interactions i ON (i.tenant_id,i.queue_id,i.id)=(r.tenant_id,r.queue_id,r.interaction_id)
JOIN v2_voice.callback_requests q ON (q.tenant_id,q.queue_id,q.callback_task,q.binding)=(r.tenant_id,r.queue_id,r.interaction_id,r.binding)
JOIN v2_routing.agent_state ag ON (ag.tenant_id,ag.agent_id)=(r.tenant_id,r.agent_id)
JOIN v2_voice.callback_local_deferral_policy policy ON (policy.tenant_id,policy.queue_id,policy.binding)=(r.tenant_id,r.queue_id,r.binding)
WHERE (r.tenant_id,r.queue_id,r.binding,r.attempt_id,r.interaction_id,r.agent_id,r.request_id,m.runtime_id,m.station_generation)
    =('ca715421-25df-4076-9a3e-359b29984e04','21a34ac9-6c4a-42a7-aa71-b940e20beb0c','1b4eee28-0d0d-4ea7-ad15-1e3462f3de46',
      'b48cd7e0-cf60-4458-9081-791c63eb3ea3','19e1feed-47bd-474e-ac9f-d0abb0363f1a','c8d7c4c6-3e12-41d1-979d-46dd02e32c28',
      '76f08469-26a7-4041-89f0-0ac06aa5a8ac','cbce5d8c-2868-4133-bab5-4b6bf56abe39','cb653ce5-e874-4765-a658-d74f9cd06ddf')
  AND (a.voice_pod,a.switch_core,a.adapter_boot,v.observation_id,e.request_id,n.request_id)=
      ('630845d6-e869-4d60-b3ed-bddfd8f45998','e43395d4-92b1-4904-a21a-95c3fe19abb6','7d1c7a85-bc5a-4c56-9099-57ff4a7d421c',
       'c4407e85-331d-4f7a-ba3b-56312600bc42','80996b54-455d-4729-9445-1cf7103b6198','0747d30c-c3f3-4746-8129-d65f960a948a')
  AND (v.binding,v.queue_id,v.switch_core,v.adapter_boot,e.voice_pod,e.switch_core,e.adapter_boot,e.observation_id)=
      (r.binding,r.queue_id,a.switch_core,a.adapter_boot,a.voice_pod,a.switch_core,a.adapter_boot,v.observation_id)
  AND op.plan_digest=decode('e064068bf9636e201728116e3cf96d2ce7e654285e26cbec90fd064905f28873','hex')
  AND r.state='expired' AND r.offer_revision=6 AND i.revision=8 AND i.state='callback_waiting' AND NOT ag.available
  AND i.work_kind='callback' AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL
  AND q.id='372249fa-5c70-44aa-96fb-9c9e02c09945' AND q.source_task='f4a4502d-5c96-44d1-a40a-25e8dcffc043'
  AND i.callback_source_id=q.source_task AND i.external_id='callback:'||q.id::text
  AND i.enqueued_at='2026-12-17 04:09:10.457786+00'
  AND (policy.customer_minutes,policy.max_customer_attempts,policy.platform_minutes,policy.max_platform_faults)=(1,3,5,3)
  AND r.deadline='2026-12-17 04:15:15.381571+00' AND clock_timestamp()>r.deadline
  AND r.deadline=a.not_after AND r.deadline=m.deadline AND r.deadline=e.deadline AND r.deadline=h.deadline
  AND r.deadline=h.witness_report_until AND r.deadline=b.deadline AND r.deadline=l.not_after
  AND NOT x.enabled AND (x.native_request_id,x.browser_request_id,x.browser_revision,x.bound_epoch,x.deadline,x.witness_report_until)=
      (n.request_id,l.browser_request_id,l.browser_revision,l.bound_epoch,h.deadline,h.witness_report_until)
  AND (b.request_id,b.revision,b.offer_digest,b.session_hash,b.agent_id,b.interaction_id,b.binding,b.queue_id)=
      (l.browser_request_id,l.browser_revision,l.offer_digest,r.session_hash,r.agent_id,r.interaction_id,r.binding,r.queue_id)
  AND h.armed_at='2026-12-17 04:15:03.26104+00' AND l.adapter_boot=a.adapter_boot
  AND (l.browser_request_id,l.browser_revision,l.bound_epoch)=('98b7fcbb-b11d-4b88-bd37-fd3a2da334f0',7,1)
  AND (l.checkout_at,l.lease_digest,l.answer_at,l.answer_digest,l.ready_at,l.ready_until,l.claim_proof_digest)=
      ('2026-12-17 04:15:04.460666+00',decode('f021d44cc23ed3912a643d395fadbdea0a137c51fa2c57b34c072a568c1dc1a6','hex'),
       '2026-12-17 04:15:04.535619+00',decode('7ee0f5a643bdb1fb584318b7c1ed0dd1f1be2d20bad33a84ab26b943d0453188','hex'),
       '2026-12-17 04:15:04.858833+00','2026-12-17 04:15:09.858833+00',decode('ff1dd8293505b04bf9a5b82a683b5755317f57d2c17d7a2e0a2dbef1b2e12a80','hex'))
  AND n.claimed_at IS NULL AND n.evidence_version=2 AND n.claim_mode='browser'
  AND ((v.retired_at IS NULL AND v.drained_at IS NULL AND a.enabled AND n.enabled AND l.enabled)
       OR (v.retired_at>r.deadline AND v.drained_at=v.retired_at AND NOT a.enabled AND NOT n.enabled AND NOT l.enabled))
  AND (h.claim_role,h.witness_role)=('v2_callback_station_service_executor'::regrole::oid,'v2_callback_station_witness'::regrole::oid)
  AND (SELECT count(*) FROM v2_voice.callback_station_service_grants j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))=2
  AND (SELECT count(*) FROM v2_voice.callback_station_service_grants j WHERE (j.tenant_id,j.attempt_id,j.runtime_id,j.not_before,j.not_after,j.enabled)=
         (r.tenant_id,r.attempt_id,m.runtime_id,h.armed_at,r.deadline,a.enabled)
         AND (j.role_oid,j.leaf_fingerprint,j.purpose) IN ((h.claim_role,h.claim_leaf,'claim'),(h.witness_role,h.witness_leaf,'witness')))=2
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations j WHERE j.state IN ('reserved','connected'))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority j WHERE j.enabled AND (j.tenant_id,j.station_generation)<>(r.tenant_id,m.station_generation))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes j WHERE j.drained_at IS NULL AND (j.tenant_id,j.runtime_id)<>(r.tenant_id,m.runtime_id))
  AND NOT EXISTS (SELECT FROM v2_voice.calls j WHERE j.state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims j WHERE j.settled_at IS NULL OR (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibility_preparations j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_preparations j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes j WHERE (j.tenant_id,j.interaction_id)=(r.tenant_id,r.interaction_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
  AND NOT EXISTS (SELECT FROM v2_routing.outbox j WHERE (j.tenant_id,j.interaction_id)=(r.tenant_id,r.interaction_id)
                  AND j.event_kind<>'interaction.callback_queued')
  AND (SELECT count(*) FROM v2_routing.outbox j WHERE (j.tenant_id,j.interaction_id,j.revision,j.event_kind)=
         (r.tenant_id,r.interaction_id,1,'interaction.callback_queued'))=1;
