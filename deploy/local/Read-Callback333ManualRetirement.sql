SELECT c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.observation_id,c.binding,c.queue_id,
    t.station_leg,t.recipient_leg,k.commit_at AS station_commit_at,v.retired_at,v.drained_at
FROM v2_voice.callback_local_manual_deferral_receipts m
JOIN v2_voice.callback_local_deferral_episodes d ON (d.tenant_id,d.attempt_id,d.interaction_id,d.agent_id,d.source_kind,d.source_key,d.deferred_revision)
    =(m.tenant_id,m.attempt_id,m.interaction_id,m.agent_id,'manual',m.request_id,m.wrap_revision+1)
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash,r.offer_revision)
    =(m.tenant_id,m.attempt_id,m.interaction_id,d.binding,d.queue_id,m.agent_id,m.session_hash,m.wrap_revision-3)
JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.binding,c.queue_id,c.deadline,c.settled_at,c.settlement_kind)
    =(m.tenant_id,m.attempt_id,m.runtime_id,d.binding,d.queue_id,r.deadline,d.occurred_at,'station-terminal')
JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id,v.adapter_boot,v.switch_core,v.observation_id)
    =(c.tenant_id,c.runtime_id,c.binding,c.queue_id,c.adapter_boot,c.switch_core,c.observation_id)
JOIN v2_voice.callback_local_station_native_arms a ON (a.tenant_id,a.attempt_id,a.runtime_id,a.deadline)=(c.tenant_id,c.attempt_id,c.runtime_id,c.deadline)
JOIN v2_voice.callback_local_station_operator_plans p ON (p.tenant_id,p.station_generation)=(a.tenant_id,a.station_generation)
JOIN v2_voice.callback_enrollment_qa_authority e ON (e.tenant_id,e.station_generation,e.binding,e.queue_id,e.observation_id,e.switch_core,e.adapter_boot)
    =(a.tenant_id,a.station_generation,c.binding,c.queue_id,c.observation_id,c.switch_core,c.adapter_boot)
JOIN v2_voice.callback_physical_terminal_pilot_wraps w ON (w.tenant_id,w.attempt_id,w.interaction_id,w.agent_id,w.revision,w.receipt_digest)
    =(m.tenant_id,m.attempt_id,m.interaction_id,m.agent_id,m.wrap_revision,m.wrap_receipt_digest)
JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON (t.tenant_id,t.attempt_id,t.runtime_id,t.switch_core,t.digest,t.station_leg,t.station_raw_at)
    =(c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,w.receipt_digest,c.station_leg,c.evidence_at)
JOIN v2_voice.callback_custody_attestations z ON (z.tenant_id,z.attempt_id,z.station_leg)=(c.tenant_id,c.attempt_id,t.station_leg)
JOIN v2_voice.callback_station_park_checkpoints k ON (k.tenant_id,k.attempt_id,k.switch_core,k.station_leg,k.digest,k.sequence,k.raw_at,k.commit_at)
    =(c.tenant_id,c.attempt_id,c.switch_core,t.station_leg,z.park_digest,z.park_sequence,z.park_raw_at,z.park_commit_at)
JOIN v2_voice.callback_custody_execution_grants g ON (g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,
    g.custody_digest,g.eligibility_id,g.original_deadline)
    =(c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,t.station_leg,t.recipient_leg,z.digest,z.eligibility_id,c.deadline)
JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.claimed_at)
    =(c.tenant_id,c.attempt_id,t.station_leg,t.recipient_leg,k.sequence,k.commit_at,g.granted_at)
JOIN v2_voice.callback_local_deferral_transitions h ON (h.tenant_id,h.interaction_id,h.deferred_revision,h.due_at,h.scheduled_seconds,h.action)
    =(d.tenant_id,d.interaction_id,d.deferred_revision,d.due_at,d.scheduled_seconds,'resume')
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.enqueued_at,i.callback_source_id,i.revision,i.state)
    =(d.tenant_id,d.interaction_id,d.queue_id,d.original_enqueued_at,d.source_task,d.deferred_revision+1,'callback_waiting')
JOIN v2_routing.interactions s ON (s.tenant_id,s.id,s.queue_id,s.enqueued_at,s.state)
    =(d.tenant_id,d.source_task,d.queue_id,d.original_enqueued_at,'callback_converted')
WHERE (m.tenant_id,m.attempt_id,m.runtime_id,m.request_id,m.wrap_receipt_digest,d.binding,d.queue_id,e.voice_pod,e.switch_core,p.plan_digest)
    =(:'tenant'::uuid,:'attempt'::uuid,:'runtime'::uuid,:'request'::uuid,decode(:'terminal_digest','hex'),:'binding'::uuid,
       :'queue'::uuid,:'voice_pod'::uuid,:'core'::uuid,decode(:'plan_digest','hex'))
  AND r.state='manual_deferred' AND i.assigned_agent_id IS NULL AND c.stop_reason IS NULL
  AND NOT e.enabled AND e.not_after<=c.deadline AND clock_timestamp()>c.deadline
  AND clock_timestamp()>a.witness_report_until AND t.station_leg<>t.recipient_leg
  AND sha256(t.canonical_body)=t.digest AND sha256(k.canonical_body)=k.digest AND sha256(z.canonical_body)=z.digest
  AND k.commit_at>=c.issued_at AND k.commit_at<t.bridge_commit_at AND t.bridge_commit_at<=t.station_raw_at
  AND greatest(t.station_raw_at,t.recipient_raw_at)=w.occurred_at AND w.projected_at<=d.occurred_at
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due x WHERE (x.tenant_id,x.interaction_id)=(d.tenant_id,d.interaction_id))
  AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)
        =(d.tenant_id,d.interaction_id,d.deferred_revision,'interaction.callback_deferred',d.occurred_at) AND o.agent_id=d.agent_id)=1
  AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)
        =(d.tenant_id,d.interaction_id,d.deferred_revision+1,'interaction.callback_resumed',h.occurred_at) AND o.agent_id IS NULL)=1
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations rr WHERE rr.tenant_id=m.tenant_id AND rr.state IN ('reserved','connected'))
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
        'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility',
        'v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer') AND NOT rolcanlogin AND rolpassword IS NULL)=7
  AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
        'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility',
        'v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer'))
