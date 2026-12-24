SELECT (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
  AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp())
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND EXISTS (
    SELECT FROM v2_voice.callback_reservations r
    JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON (t.tenant_id,t.attempt_id,t.runtime_id,t.switch_core)=
      (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core)
    JOIN v2_voice.callback_physical_terminal_pilot_wraps w ON (w.tenant_id,w.attempt_id,w.receipt_digest)=(t.tenant_id,t.attempt_id,t.digest)
    JOIN v2_voice.callback_physical_completions k ON (k.tenant_id,k.attempt_id,k.receipt_digest,k.wrap_event_id)=
      (w.tenant_id,w.attempt_id,w.receipt_digest,w.event_id)
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
    JOIN v2_routing.outbox o ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)=
      (k.tenant_id,k.event_id,k.interaction_id,k.completed_revision,'interaction.callback_completed',r.agent_id,k.completed_at)
    WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.binding,c.runtime_id)=
      ('f11a134e-a45b-4e7c-b30e-dd50bade68f1','2593a43f-6d51-496d-ba2f-7525ece6fb5f','8ac4d576-63b8-421d-8e58-64f0e66bbfa4',
       'bb9729d1-90c0-41cf-9f73-5001611a58ae','8e01c5b2-db34-4228-98b7-275f8c3586d4')
      AND r.state='completed' AND (i.state,i.revision,k.completed_revision)=('callback_completed',6,6)
      AND (t.digest,sha256(t.canonical_body))=(decode('185be9bfab2a631a299bdeaaac0eca39d83af6b474d135413dfc428d24b497bc','hex'),t.digest)
      AND (o.id,k.request_id)=('cf89819a-8668-494e-9085-11f262a16150','9a50dae1-f06f-43bb-b134-582e8b02347a')
      AND (c.settlement_kind,c.station_leg,c.evidence_at)=('station-terminal',t.station_leg,t.station_raw_at)
      AND c.settled_at='2026-12-17T00:41:23.473207Z' AND c.settled_at=v.retired_at AND v.retired_at=v.drained_at);
