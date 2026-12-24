SELECT count(*)=1
FROM v2_voice.callback_local_manual_deferral_receipts m
JOIN v2_voice.callback_local_deferral_episodes d ON (d.tenant_id,d.attempt_id,d.interaction_id,d.agent_id,d.source_key,d.deferred_revision)
    =(m.tenant_id,m.attempt_id,m.interaction_id,m.agent_id,m.request_id,m.wrap_revision+1)
JOIN v2_voice.callback_local_deferral_transitions h ON (h.tenant_id,h.interaction_id,h.deferred_revision,h.due_at,h.scheduled_seconds)
    =(d.tenant_id,d.interaction_id,d.deferred_revision,d.due_at,d.scheduled_seconds)
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.binding,r.agent_id,r.session_hash)
    =(d.tenant_id,d.attempt_id,d.interaction_id,d.queue_id,d.binding,d.agent_id,m.session_hash)
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.enqueued_at,i.revision)
    =(d.tenant_id,d.interaction_id,d.queue_id,d.source_task,d.original_enqueued_at,d.deferred_revision+1)
JOIN v2_routing.interactions s ON (s.tenant_id,s.id,s.queue_id,s.enqueued_at,s.state)
    =(i.tenant_id,i.callback_source_id,i.queue_id,i.enqueued_at,'callback_converted')
JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON (t.tenant_id,t.attempt_id,t.runtime_id,t.digest)
    =(m.tenant_id,m.attempt_id,m.runtime_id,m.wrap_receipt_digest)
JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.station_leg,c.evidence_at,c.settled_at)
    =(t.tenant_id,t.attempt_id,t.runtime_id,t.switch_core,t.station_leg,t.station_raw_at,d.occurred_at)
JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.switch_core,v.adapter_boot,v.binding,v.queue_id)
    =(c.tenant_id,c.runtime_id,c.switch_core,c.adapter_boot,r.binding,r.queue_id)
WHERE (m.tenant_id,m.attempt_id,m.runtime_id,m.interaction_id,m.request_id,m.wrap_revision,m.wrap_receipt_digest,d.binding,d.queue_id,d.source_task,d.agent_id)
    =('3a02c610-cf7d-4d2e-b376-aef696e5f9fd','2b3e42eb-8e82-4197-9730-42eadc71c708','7950b76b-aef8-4841-a6e6-42348c914d6c',
      'a4a9bab4-0071-4132-b113-c525d1ddaa56','789882d4-31f7-4f23-a67f-4e566fa19b92',5,
      decode('4942d1706b0d3feafddc9e6dbd1a596716555370e3dc0d4d7a10563330befed1','hex'),
      '4d0c3643-2e38-4eb6-aa4d-c51140e3f5ed','1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4','abbe8930-5c60-483b-9abc-43ecc065b7e6','12ec4d4f-76bf-4744-b8ce-46f9e5f0234f')
  AND (d.source_kind,d.attempt_count,d.scheduled_seconds,d.original_enqueued_at,d.occurred_at,d.due_at,h.action,h.occurred_at)
    =('manual',1,60,'2026-12-17T03:40:34.600326Z','2026-12-17T03:41:13.229707Z','2026-12-17T03:42:13.229707Z','resume','2026-12-17T03:42:15.068047Z')
  AND (c.settlement_kind,c.station_leg,c.evidence_at,v.retired_at,v.drained_at)
    =('station-terminal','40fec341-ca7a-42ee-bef1-9a4b8c05493d','2026-12-17T03:41:11.888012Z','2026-12-17T03:42:54.170365Z','2026-12-17T03:42:54.170365Z')
  AND (r.state,i.state,i.revision)=('manual_deferred','callback_waiting',7) AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL
  AND t.digest=sha256(t.canonical_body)
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_episodes z WHERE (z.tenant_id,z.interaction_id)=(d.tenant_id,d.interaction_id))=1
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_transitions z WHERE (z.tenant_id,z.interaction_id)=(d.tenant_id,d.interaction_id))=1
  AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind)=(d.tenant_id,d.interaction_id,'interaction.callback_deferred'))=1
  AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind)=(d.tenant_id,d.interaction_id,'interaction.callback_resumed'))=1
  AND EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind,o.revision,o.occurred_at,o.agent_id)
      =(d.tenant_id,d.interaction_id,'interaction.callback_deferred',d.deferred_revision,d.occurred_at,d.agent_id))
  AND EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind,o.revision,o.occurred_at)
      =(d.tenant_id,d.interaction_id,'interaction.callback_resumed',d.deferred_revision+1,h.occurred_at) AND o.agent_id IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions z WHERE (z.tenant_id,z.attempt_id)=(d.tenant_id,d.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
    'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness',
    'v2_callback_physical_custody_transfer') AND NOT rolcanlogin AND rolpassword IS NULL)=7;
