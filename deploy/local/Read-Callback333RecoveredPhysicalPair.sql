SELECT count(*)=1
FROM v2_voice.callback_333_expired_pair_release a
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id)=(a.tenant_id,a.attempt_id,a.interaction_id)
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
JOIN v2_routing.agent_state g ON (g.tenant_id,g.agent_id)=(r.tenant_id,r.agent_id)
JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id)
JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.switch_core,v.adapter_boot)=(c.tenant_id,c.runtime_id,c.switch_core,c.adapter_boot)
JOIN v2_voice.bindings b ON (b.tenant_id,b.queue_id,b.generation)=(r.tenant_id,r.queue_id,r.binding)
JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON (t.tenant_id,t.attempt_id,t.runtime_id,t.switch_core,t.digest,t.station_leg,t.station_raw_at)
    =(c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,a.terminal_digest,a.station_leg,a.station_raw_at)
JOIN v2_voice.callback_physical_end_pilot_intents e ON (e.tenant_id,e.attempt_id,e.runtime_id,e.request_id,e.station_leg,e.recipient_leg)
    =(t.tenant_id,t.attempt_id,t.runtime_id,a.end_request_id,t.station_leg,t.recipient_leg)
JOIN v2_voice.callback_physical_end_pilot_claims x ON (x.tenant_id,x.attempt_id,x.request_id)=(e.tenant_id,e.attempt_id,e.request_id)
WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.binding,r.queue_id,r.agent_id,c.runtime_id,c.switch_core)
    =('1248ef6c-2b59-4a36-b496-772549d4ac45','17ab01da-f83e-43c3-a7ef-12771359dc48','0c4db951-7f25-4feb-a6c6-e3aa3ed3b4f9',
      '29a3e4f4-f570-469b-a58c-9297babc6184','2657b2fa-2ca7-47d3-89a5-8284f88a9b9b','28310f5f-74f3-4702-b56d-1e33f9421f4d',
      '58de509d-1f5d-4838-ba43-fe9712ebaef8','90928bd8-9914-4ea4-8c56-296edc71b3f9')
  AND (r.state,i.state,i.revision,i.callback_source_id,i.enqueued_at)=('withdrawn','callback_waiting',5,'51ea478d-0b86-47ce-b56b-e9e03b98475e','2026-12-17T02:58:52.395982Z')
  AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL AND NOT g.available AND NOT b.enabled AND b.drained
  AND (a.plan_digest,a.terminal_digest,a.end_request_id,a.station_leg,a.station_raw_at,a.released_at)
    =(decode('2012066437011ce367000566a9ff1586ac96f57fe4937491a3c6358c0e62d099','hex'),
      decode('ff4beba5351e5c3aa498ee89c114965c27c0352c6bceaf9d62b060b6c069b8e3','hex'),
      '5450db2e-5846-42fc-8cff-f2a9b82d5d1b','df679561-1351-4bb7-be65-4101092d56ab','2026-12-17T03:01:12.861189Z','2026-12-17T03:16:09.611715Z')
  AND (c.settled_at,c.settlement_kind,c.station_leg,c.evidence_at,v.drained_at,v.retired_at,b.disabled_at)
    =(a.released_at,'station-terminal',a.station_leg,a.station_raw_at,a.released_at,a.released_at,a.released_at)
  AND t.digest=sha256(t.canonical_body) AND x.claimed_at BETWEEN e.requested_at AND least(t.station_raw_at,t.recipient_raw_at)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps w WHERE (w.tenant_id,w.attempt_id)=(a.tenant_id,a.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions w WHERE (w.tenant_id,w.attempt_id)=(a.tenant_id,a.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes w WHERE (w.tenant_id,w.attempt_id)=(a.tenant_id,a.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
    'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness',
    'v2_callback_physical_custody_transfer') AND NOT rolcanlogin AND rolpassword IS NULL)=7;
