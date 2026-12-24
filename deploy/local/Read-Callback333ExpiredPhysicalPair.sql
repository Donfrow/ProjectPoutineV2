SELECT r.attempt_id,t.station_leg,t.recipient_leg
FROM v2_voice.callback_reservations r
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.binding,c.queue_id,c.deadline)=(r.tenant_id,r.attempt_id,r.binding,r.queue_id,r.deadline)
JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.switch_core,v.adapter_boot)=(c.tenant_id,c.runtime_id,c.switch_core,c.adapter_boot)
JOIN v2_voice.callback_local_station_native_arms n ON (n.tenant_id,n.attempt_id,n.runtime_id,n.deadline)=(c.tenant_id,c.attempt_id,c.runtime_id,c.deadline)
JOIN v2_voice.callback_local_station_operator_plans p ON (p.tenant_id,p.station_generation)=(n.tenant_id,n.station_generation)
JOIN v2_voice.callback_enrollment_qa_authority a ON (a.tenant_id,a.station_generation,a.voice_pod,a.switch_core,a.adapter_boot)=(p.tenant_id,p.station_generation,'a2f43c4c-db4f-4f9f-83d5-d38133f2c256',c.switch_core,c.adapter_boot)
JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON (t.tenant_id,t.attempt_id,t.runtime_id,t.switch_core,t.pickup_revision)=(c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,i.revision)
WHERE (r.tenant_id,r.attempt_id,r.interaction_id,c.runtime_id,c.switch_core)=(
  '1248ef6c-2b59-4a36-b496-772549d4ac45','17ab01da-f83e-43c3-a7ef-12771359dc48','0c4db951-7f25-4feb-a6c6-e3aa3ed3b4f9',
  '58de509d-1f5d-4838-ba43-fe9712ebaef8','90928bd8-9914-4ea4-8c56-296edc71b3f9')
  AND (r.state,i.state,i.revision)=('connected','callback_active',4)
  AND c.settled_at IS NULL AND v.drained_at IS NULL AND v.retired_at IS NULL
  AND p.plan_digest=sha256(convert_to((__PLAN__)::text,'UTF8'))
  AND (t.digest,sha256(t.canonical_body))=(decode('ff4beba5351e5c3aa498ee89c114965c27c0352c6bceaf9d62b060b6c069b8e3','hex'),t.digest)
  AND (t.station_leg,t.recipient_leg)=('df679561-1351-4bb7-be65-4101092d56ab','4202b0c4-9b81-40a2-bb97-8c8fc47341f3')
  AND clock_timestamp()>greatest(c.deadline,a.not_after,n.witness_report_until,t.capture_until)
  AND (SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_registry x
    WHERE (x.tenant_id,x.attempt_id)=(c.tenant_id,c.attempt_id) AND x.not_after<=clock_timestamp())=2
  AND (SELECT count(*) FROM v2_voice.callback_physical_end_pilot_claims x WHERE (x.tenant_id,x.attempt_id)=(c.tenant_id,c.attempt_id))=1
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps w WHERE (w.tenant_id,w.attempt_id)=(c.tenant_id,c.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes x WHERE (x.tenant_id,x.attempt_id)=(c.tenant_id,c.attempt_id))
