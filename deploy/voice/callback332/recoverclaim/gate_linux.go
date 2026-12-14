package main

const claimGateSQL = `
SELECT v.drained_at,c.settled_at IS NOT NULL
FROM v2_voice.callback_local_station_operator_plans p
JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation,attempt_id)
JOIN v2_voice.callback_local_station_native_arms h USING (tenant_id,station_generation,attempt_id,runtime_id)
JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_browser_link_epochs ep USING (tenant_id)
JOIN v2_voice.callback_browser_intents b USING (tenant_id,attempt_id)
JOIN v2_voice.callback_recipient_eligibility_preparations pe USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_custody_preparations pc USING (tenant_id,attempt_id,runtime_id)
JOIN v2_routing.interactions w ON (w.tenant_id,w.id)=(r.tenant_id,r.interaction_id)
JOIN v2_routing.agent_state agent ON (agent.tenant_id,agent.agent_id)=(r.tenant_id,r.agent_id)
WHERE (p.tenant_id,p.station_generation,m.attempt_id,m.runtime_id)=
    (($2::jsonb->>'tenant')::uuid,($2::jsonb->>'generation')::uuid,
     ($2::jsonb->>'attempt')::uuid,($2::jsonb->>'runtime')::uuid)
  AND p.plan_digest=decode(($2::jsonb->>'planDigest'),'hex')
  AND p.plan_digest=sha256(convert_to(($1::jsonb)::text,'UTF8'))
  AND (a.voice_pod,a.switch_core,a.adapter_boot,v.observation_id,v.binding,v.queue_id)=
    (($2::jsonb->>'voicePod')::uuid,($2::jsonb->>'core')::uuid,
     ($2::jsonb->>'boot')::uuid,($2::jsonb->>'observation')::uuid,
     ($2::jsonb->>'binding')::uuid,($2::jsonb->>'queue')::uuid)
  AND (v.switch_core,v.adapter_boot,c.switch_core,c.adapter_boot,c.observation_id)=
    (a.switch_core,a.adapter_boot,a.switch_core,a.adapter_boot,v.observation_id)
  AND (r.interaction_id,r.agent_id,r.request_id,r.offer_revision,r.session_hash,r.binding,r.queue_id)=
    (($2::jsonb->>'interaction')::uuid,($2::jsonb->>'agent')::uuid,
     ($2::jsonb->>'reserveRequest')::uuid,2,decode($1::jsonb->>'sessionFingerprint','hex'),v.binding,v.queue_id)
  AND (e.request_id,i.request_id,l.adapter_grant_id,l.leaf_fingerprint)=
    (($1::jsonb->>'prepareRequest')::uuid,($1::jsonb->>'nativeRequest')::uuid,
     ($1::jsonb->>'adapterGrant')::uuid,decode($1::jsonb->>'adapterLeaf','hex'))
  AND (c.stop_reason,c.issued_at,c.token_digest,i.claimed_at,i.token_digest,i.evidence_version,i.claim_mode)=
    ('expired',($2::jsonb->>'issuedAt')::timestamptz,decode($1::jsonb->>'tokenDigest','hex'),
     c.issued_at,c.token_digest,2,'browser')
  AND c.station_leg IS NULL AND NOT x.enabled
  AND r.deadline=($2::jsonb->>'deadline')::timestamptz
  AND r.deadline=m.deadline AND r.deadline=e.deadline AND r.deadline=h.deadline AND r.deadline=c.deadline
  AND r.deadline=l.not_after AND r.deadline=b.deadline
  AND clock_timestamp()>=greatest(r.deadline,a.not_after,h.witness_report_until,pe.not_after,pc.not_after)
  AND (x.native_request_id,x.browser_request_id,x.browser_revision,x.bound_epoch,x.deadline,x.witness_report_until)=
    (i.request_id,l.browser_request_id,l.browser_revision,l.bound_epoch,h.deadline,h.witness_report_until)
  AND l.adapter_boot=a.adapter_boot
  AND (l.browser_request_id,l.browser_revision,l.bound_epoch,l.offer_digest)=
    (b.request_id,b.revision,ep.epoch,b.offer_digest)
  AND (b.interaction_id,b.queue_id,b.binding,b.agent_id,b.session_hash)=(r.interaction_id,r.queue_id,r.binding,r.agent_id,r.session_hash)
  AND (l.browser_request_id,l.browser_revision,l.bound_epoch,l.checkout_at,l.lease_digest,l.answer_at,l.answer_digest,
       l.ready_at,l.ready_until,l.claim_proof_digest)=
    (($2::jsonb->>'browserRequest')::uuid,3,1,($2::jsonb->>'checkoutAt')::timestamptz,
     decode(($2::jsonb->>'leaseDigest'),'hex'),($2::jsonb->>'answerAt')::timestamptz,
     decode(($2::jsonb->>'answerDigest'),'hex'),($2::jsonb->>'readyAt')::timestamptz,
     ($2::jsonb->>'readyUntil')::timestamptz,decode(($2::jsonb->>'claimProof'),'hex'))
  AND h.armed_at<l.checkout_at AND l.checkout_at<l.answer_at AND l.answer_at<l.ready_at
  AND l.ready_at<c.issued_at AND c.issued_at<l.ready_until AND l.ready_until<r.deadline
  AND (pe.switch_core,pe.adapter_boot,pe.observation_id,pe.browser_request_id,pe.browser_revision,pe.bound_epoch)=
    (v.switch_core,v.adapter_boot,v.observation_id,l.browser_request_id,l.browser_revision,l.bound_epoch)
  AND (pe.challenge,pe.recipient_id,pe.request_id,pe.not_before,pe.not_after)=
    (pc.challenge,pc.recipient_id,pc.request_id,pc.not_before,pc.not_after)
  AND (pe.challenge,pe.recipient_id,pe.request_id,pe.not_before,pe.not_after,pc.plan_digest,pc.proof_source)=
    (($2::jsonb->>'challenge')::uuid,($2::jsonb->>'recipient')::uuid,
     ($2::jsonb->>'preparationRequest')::uuid,($2::jsonb->>'preparationAt')::timestamptz,r.deadline,
     decode(($2::jsonb->>'custodyDigest'),'hex'),'physical-admission-v1')
  AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g WHERE (g.tenant_id,g.attempt_id)=(m.tenant_id,m.attempt_id))=2
  AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
       WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.not_before,g.enabled)=(m.tenant_id,m.attempt_id,m.runtime_id,h.armed_at,c.settled_at IS NULL)
         AND (g.role_oid,g.leaf_fingerprint,g.purpose,g.not_after) IN
           (('v2_callback_station_service_executor'::regrole::oid,h.claim_leaf,'claim',h.deadline),
            ('v2_callback_station_witness'::regrole::oid,h.witness_leaf,'witness',h.witness_report_until)))=2
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority o WHERE o.enabled AND (o.tenant_id,o.station_generation)<>(a.tenant_id,a.station_generation))
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims z WHERE z.settled_at IS NULL AND (z.tenant_id,z.attempt_id)<>(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes z WHERE z.drained_at IS NULL AND (z.tenant_id,z.runtime_id)<>(m.tenant_id,m.runtime_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations z WHERE z.state IN ('reserved','connected') AND (z.tenant_id,z.attempt_id)<>(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibilities z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_attestations z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfer_legs z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grant_preparations z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_preparations z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_registry z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_connected_enrollments z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_workers z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_workers z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_registry z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))
  AND ((c.settled_at IS NULL AND c.settlement_kind IS NULL AND c.evidence_at IS NULL
        AND v.retired_at IS NULL AND v.drained_at IS NULL AND a.enabled AND l.enabled AND i.enabled AND pe.enabled AND pc.enabled
        AND r.state='reserved' AND w.state='callback_reserved' AND w.revision=r.offer_revision+1
        AND w.assigned_agent_id=r.agent_id AND agent.available)
    OR (c.settled_at IS NOT NULL AND c.settlement_kind='runtime-drained' AND c.evidence_at=v.drained_at
        AND v.retired_at=v.drained_at AND NOT a.enabled AND NOT l.enabled AND NOT i.enabled AND NOT pe.enabled AND NOT pc.enabled
        AND r.state='expired' AND w.state='callback_waiting' AND w.revision=r.offer_revision+2
        AND w.assigned_agent_id IS NULL AND NOT agent.available))
FOR UPDATE OF a,l,v,c,i,r,pe,pc,w,agent
`

const releaseGateSQL = `
SELECT EXISTS (
  SELECT FROM v2_voice.callback_reservations r
  JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
  JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
  JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
  JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
  JOIN v2_voice.callback_recipient_eligibility_preparations pe USING (tenant_id,attempt_id,runtime_id)
  JOIN v2_voice.callback_custody_preparations pc USING (tenant_id,attempt_id,runtime_id)
  JOIN v2_routing.interactions w ON (w.tenant_id,w.id)=(r.tenant_id,r.interaction_id)
  JOIN v2_routing.agent_state agent ON (agent.tenant_id,agent.agent_id)=(r.tenant_id,r.agent_id)
  WHERE (r.tenant_id,r.attempt_id)=($1,$2)
    AND r.state='expired' AND w.state='callback_waiting' AND w.revision=r.offer_revision+2
    AND w.assigned_agent_id IS NULL AND w.offer_expires_at IS NULL AND NOT agent.available
    AND c.settlement_kind='runtime-drained' AND c.station_leg IS NULL AND c.settled_at>=c.evidence_at
    AND c.evidence_at=v.drained_at AND v.retired_at=v.drained_at
    AND NOT l.enabled AND NOT i.enabled AND NOT pe.enabled AND NOT pc.enabled
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants g
                    WHERE (g.tenant_id,g.attempt_id)=(r.tenant_id,r.attempt_id) AND g.enabled)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority a WHERE a.tenant_id=r.tenant_id AND a.enabled)
)
`
