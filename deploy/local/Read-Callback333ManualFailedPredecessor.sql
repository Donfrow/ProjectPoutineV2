SELECT (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
  AND session_user='v2_bootstrap'
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN (
      'v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness',
      'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness',
      'v2_callback_physical_custody_transfer') AND NOT rolcanlogin AND rolpassword IS NULL)=7
  AND EXISTS (
    SELECT FROM v2_voice.callback_reservations r
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
    JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding)=(i.tenant_id,i.id,i.queue_id,r.binding)
    JOIN v2_voice.callback_enrollment_qa_promotions m ON (m.tenant_id,m.attempt_id)=(r.tenant_id,r.attempt_id)
    JOIN v2_voice.callback_enrollment_qa_authority a ON (a.tenant_id,a.station_generation)=(m.tenant_id,m.station_generation)
    JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id)=(m.tenant_id,m.attempt_id,m.runtime_id)
    JOIN v2_voice.callback_station_service_intents s ON (s.tenant_id,s.attempt_id,s.runtime_id)=(m.tenant_id,m.attempt_id,m.runtime_id)
    JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id)=(m.tenant_id,m.runtime_id)
    JOIN v2_voice.callback_local_deferral_policy p ON (p.tenant_id,p.queue_id,p.binding)=(r.tenant_id,r.queue_id,r.binding)
    WHERE (r.tenant_id,r.queue_id,r.binding,r.attempt_id,r.interaction_id,m.runtime_id,v.switch_core,a.voice_pod)=
      ('4a2495a6-a6a1-4d3d-9015-582e245dfd47','77b1273a-89be-4ecc-91a3-1bc90167a058','8e80eb1d-e619-45e3-951e-ddcef2c8cd35',
       '76bde832-5c31-4b29-ae22-a6f1f9ce443a','5e165613-def2-4975-9573-9140898da5b4','8e01c5b2-db34-4228-98b7-275f8c3586d4',
       'a6959177-1f61-4e1d-aa25-137d2068383d','37247408-28b3-4456-af81-fdbcd1a47a2f')
      AND (i.revision,i.state,r.state)=(4,'callback_waiting','expired') AND i.callback_source_id=q.source_task
      AND i.assigned_agent_id IS NULL AND v.retired_at IS NOT NULL AND v.drained_at=v.retired_at
      AND NOT a.enabled AND NOT l.enabled AND NOT s.enabled AND l.browser_request_id IS NULL AND l.bound_epoch IS NULL
      AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL
      AND (p.customer_minutes,p.max_customer_attempts,p.platform_minutes,p.max_platform_faults)=(1,3,5,3)
      AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_intents j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms h WHERE (h.tenant_id,h.attempt_id)=(r.tenant_id,r.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes e WHERE (e.tenant_id,e.attempt_id)=(r.tenant_id,r.attempt_id)));
