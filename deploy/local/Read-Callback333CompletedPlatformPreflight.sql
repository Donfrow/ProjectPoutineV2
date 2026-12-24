SELECT count(*)=1
FROM v2_voice.callback_local_preflight_faults f
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id)=
    (f.tenant_id,f.attempt_id,f.interaction_id,f.agent_id)
JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id,v.switch_core,v.adapter_boot)=
    (f.tenant_id,f.runtime_id,r.binding,r.queue_id,f.switch_core,f.adapter_boot)
JOIN v2_voice.callback_local_station_native_arms a ON (a.tenant_id,a.attempt_id,a.runtime_id,a.deadline)=
    (f.tenant_id,f.attempt_id,f.runtime_id,r.deadline)
JOIN v2_voice.callback_local_station_operator_plans p ON (p.tenant_id,p.station_generation)=(a.tenant_id,a.station_generation)
JOIN v2_voice.callback_enrollment_qa_authority u ON (u.tenant_id,u.station_generation,u.switch_core,u.adapter_boot,u.binding,u.queue_id)=
    (a.tenant_id,a.station_generation,f.switch_core,f.adapter_boot,r.binding,r.queue_id)
JOIN v2_voice.callback_station_service_intents n ON (n.tenant_id,n.attempt_id,n.runtime_id,n.request_id)=
    (f.tenant_id,f.attempt_id,f.runtime_id,f.request_id)
JOIN v2_voice.callback_station_service_grants g ON (g.tenant_id,g.attempt_id,g.runtime_id,g.leaf_fingerprint,g.purpose,g.role_oid)=
    (f.tenant_id,f.attempt_id,f.runtime_id,f.leaf_fingerprint,'claim','v2_callback_station_service_executor'::regrole)
JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot,l.bound_epoch)=
    (f.tenant_id,f.attempt_id,f.runtime_id,f.adapter_boot,f.browser_epoch)
JOIN v2_voice.callback_local_deferral_episodes d ON
    (d.tenant_id,d.attempt_id,d.interaction_id,d.queue_id,d.binding,d.agent_id,d.source_kind,d.source_key,d.original_enqueued_at,
        d.deferred_revision,d.attempt_count,d.occurred_at,d.due_at)=
    (f.tenant_id,f.attempt_id,f.interaction_id,r.queue_id,r.binding,f.agent_id,'platform_fault',f.request_id,f.original_enqueued_at,
        f.revision,f.platform_fault_count,f.occurred_at,f.due_at)
JOIN v2_voice.callback_local_deferral_transitions t ON (t.tenant_id,t.interaction_id,t.deferred_revision,t.due_at,t.scheduled_seconds)=
    (d.tenant_id,d.interaction_id,d.deferred_revision,d.due_at,d.scheduled_seconds)
JOIN v2_voice.callback_local_deferral_policy q ON (q.tenant_id,q.queue_id,q.binding)=(d.tenant_id,d.queue_id,d.binding)
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.enqueued_at,i.revision)=
    (d.tenant_id,d.interaction_id,d.queue_id,d.source_task,d.original_enqueued_at,d.deferred_revision+1)
JOIN v2_routing.interactions source ON (source.tenant_id,source.id,source.queue_id,source.enqueued_at,source.state)=
    (i.tenant_id,i.callback_source_id,i.queue_id,i.enqueued_at,'callback_converted')
JOIN v2_voice.callback_requests input ON (input.tenant_id,input.callback_task,input.source_task,input.queue_id,input.binding)=
    (i.tenant_id,i.id,source.id,i.queue_id,d.binding)
WHERE (f.tenant_id,f.attempt_id,f.runtime_id,f.interaction_id,f.request_id,f.switch_core,f.adapter_boot,
    f.body_digest,f.leaf_fingerprint,a.station_generation,r.binding,r.queue_id,u.voice_pod,d.source_task,f.agent_id)=
    ('__TENANT__','__ATTEMPT__','__RUNTIME__','__INTERACTION__',
      '__REQUEST__','__CORE__','__BOOT__',decode('__BODY_DIGEST__','hex'),decode('__CLAIM_LEAF__','hex'),
      '__GENERATION__','__BINDING__','__QUEUE__',
      '__VOICE_POD__','__SOURCE__','__AGENT__')
  AND p.plan_digest=sha256(convert_to((__PLAN__)::text,'UTF8'))
  AND (f.stage,f.platform_fault_count,f.max_platform_faults,f.interaction_state,r.state)=
    ('trunk_lookup_failed',1,3,'callback_deferred','platform_fault_deferred')
  AND (f.observed_at,f.occurred_at,f.due_at,f.revision,d.original_enqueued_at,t.occurred_at,t.action)=
    ('__OBSERVED__','__OCCURRED__','__DUE__',__REVISION__,'__ORIGINAL_ENQUEUED__','__RESUMED__','resume')
  AND f.revision=r.offer_revision+2 AND f.observed_at>=greatest(l.ready_at,g.not_before)
  AND f.observed_at<=f.occurred_at AND f.occurred_at<least(l.ready_until,r.deadline,g.not_after)
  AND f.due_at=f.occurred_at+interval '5 minutes' AND t.occurred_at>=d.due_at
  AND d.scheduled_seconds=300 AND (q.customer_minutes,q.max_customer_attempts,q.platform_minutes,q.max_platform_faults)=(1,3,5,3)
  AND i.state='callback_waiting' AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL
  AND input.recipient_kind='local_fixture' AND input.inbound_ended_at IS NOT NULL
  AND NOT u.enabled AND NOT l.enabled AND NOT g.enabled AND NOT n.enabled AND n.claimed_at IS NULL
  AND v.retired_at=v.drained_at AND a.deadline<v.retired_at AND f.occurred_at<=v.retired_at
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_episodes other
      WHERE (other.tenant_id,other.interaction_id)=(d.tenant_id,d.interaction_id))=1
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_transitions other
      WHERE (other.tenant_id,other.interaction_id)=(d.tenant_id,d.interaction_id))=1
  AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
      =(d.tenant_id,d.interaction_id,d.deferred_revision,'interaction.callback_platform_fault_deferred',d.agent_id,d.occurred_at))=1
  AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)
      =(d.tenant_id,d.interaction_id,i.revision,'interaction.callback_resumed',t.occurred_at) AND o.agent_id IS NULL)=1
  AND NOT EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id)=(d.tenant_id,d.interaction_id)
      AND o.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed','interaction.callback_deferred'))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints c WHERE (c.tenant_id,c.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts j WHERE (j.tenant_id,j.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants j WHERE (j.tenant_id,j.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants b WHERE (b.tenant_id,b.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups x WHERE (x.tenant_id,x.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts z WHERE (z.tenant_id,z.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp())
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
     'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility',
     'v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer') AND NOT rolcanlogin AND rolpassword IS NULL)=7
  AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor'))
