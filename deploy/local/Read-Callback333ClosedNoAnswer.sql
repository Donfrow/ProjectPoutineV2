SELECT count(*)=1
FROM v2_voice.callback_local_no_answer_outcomes f
JOIN v2_voice.callback_333_06_live_intake k USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_333_06_live_commission m USING (cohort_id,tenant_id,runtime_id)
JOIN v2_voice.callback_local_no_answer_actor_ownership o USING (tenant_id,attempt_id,runtime_id,nonce,acquisition_token)
JOIN v2_voice.callback_local_no_answer_receipts s ON (s.tenant_id,s.attempt_id,s.runtime_id,s.kind,s.digest,s.role_oid,s.leaf_fingerprint)=
    (f.tenant_id,f.attempt_id,f.runtime_id,'station',f.station_digest,'v2_callback_no_answer_station_report'::regrole,m.leaves[1])
JOIN v2_voice.callback_local_no_answer_receipts b ON (b.tenant_id,b.attempt_id,b.runtime_id,b.kind,b.digest,b.role_oid,b.leaf_fingerprint)=
    (f.tenant_id,f.attempt_id,f.runtime_id,'recipient',f.recipient_digest,'v2_callback_no_answer_recipient_report'::regrole,m.leaves[2])
JOIN v2_voice.callback_local_no_answer_apply_registry a ON (a.tenant_id,a.attempt_id,a.runtime_id,a.role_oid,a.leaf_fingerprint)=
    (f.tenant_id,f.attempt_id,f.runtime_id,'v2_callback_no_answer_apply'::regrole,m.leaves[3])
JOIN v2_voice.callback_local_deferral_episodes d ON (d.tenant_id,d.attempt_id,d.interaction_id,d.queue_id,d.binding,d.source_kind,d.source_key)
    =(f.tenant_id,f.attempt_id,f.interaction_id,m.queue_id,m.binding,'no_answer',f.attempt_id)
JOIN v2_voice.callback_local_deferral_transitions h ON (h.tenant_id,h.interaction_id,h.deferred_revision,h.due_at,h.scheduled_seconds,h.action)
    =(d.tenant_id,d.interaction_id,d.deferred_revision,d.due_at,d.scheduled_seconds,'resume')
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.queue_id,r.binding)
    =(f.tenant_id,f.attempt_id,f.interaction_id,f.agent_id,d.queue_id,d.binding)
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.enqueued_at,i.revision,i.state)
    =(f.tenant_id,f.interaction_id,d.queue_id,d.source_task,d.original_enqueued_at,d.deferred_revision+1,'callback_waiting')
JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)
    =(f.tenant_id,f.interaction_id,d.queue_id,d.binding,d.source_task)
JOIN v2_routing.interactions src ON (src.tenant_id,src.id,src.queue_id,src.enqueued_at,src.state)
    =(d.tenant_id,d.source_task,d.queue_id,d.original_enqueued_at,'callback_converted')
JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.binding,c.queue_id,c.switch_core,c.adapter_boot,c.deadline,
      c.station_leg,c.evidence_at,c.settled_at,c.settlement_kind)
    =(f.tenant_id,f.attempt_id,f.runtime_id,d.binding,d.queue_id,s.switch_core,s.adapter_boot,r.deadline,
      s.station_leg,s.terminal_raw_at,f.occurred_at,'station-terminal')
JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id,v.switch_core,v.adapter_boot,v.observation_id)
    =(c.tenant_id,c.runtime_id,c.binding,c.queue_id,c.switch_core,c.adapter_boot,c.observation_id)
JOIN v2_voice.callback_local_station_operator_plans p ON (p.tenant_id,p.station_generation,p.plan_digest)=(k.tenant_id,m.generation,k.plan_digest)
JOIN v2_voice.callback_enrollment_qa_authority e ON (e.tenant_id,e.station_generation,e.voice_pod,e.switch_core,e.adapter_boot)
    =(p.tenant_id,p.station_generation,m.voice_pod,m.core,c.adapter_boot)
JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.ready_at,l.ready_until,l.claim_proof_digest)
    =(k.tenant_id,k.attempt_id,k.runtime_id,k.ready_at,k.ready_until,k.ready_digest)
JOIN v2_voice.callback_station_park_checkpoints pk ON (pk.tenant_id,pk.attempt_id,pk.station_leg,pk.switch_core,pk.digest)
    =(c.tenant_id,c.attempt_id,s.station_leg,c.switch_core,s.park_digest)
JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.park_seq,j.park_at,
      j.station_terminal_seq,j.station_terminal_at,j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)
    =(c.tenant_id,c.attempt_id,s.station_leg,b.recipient_leg,pk.sequence,pk.commit_at,
      s.sequence,s.terminal_raw_at,b.sequence,b.terminal_raw_at,'no-bridge',f.occurred_at)
WHERE (f.tenant_id,f.attempt_id,f.runtime_id,f.interaction_id,f.station_digest,f.recipient_digest,d.binding,d.queue_id,d.source_task)
    =('__TENANT__','__ATTEMPT__','__RUNTIME__','__INTERACTION__',decode('__STATION_DIGEST__','hex'),decode('__RECIPIENT_DIGEST__','hex'),
      '__BINDING__','__QUEUE__','__SOURCE__')
  AND (m.scope,m.generation,m.voice_pod,m.core,c.adapter_boot,p.plan_digest,r.request_id,r.agent_id,r.offer_revision)=
    ('333dec1606','__GENERATION__','__VOICE_POD__','__CORE__','__ADAPTER_BOOT__',sha256(convert_to((__PLAN__)::text,'UTF8')),
     '__REQUEST__','__AGENT__',__OFFER_REVISION__)
  AND m.leaves=ARRAY[decode('__STATION_LEAF__','hex'),decode('__RECIPIENT_LEAF__','hex'),decode('__APPLY_LEAF__','hex')]
  AND o.leaves=m.leaves AND /*exact-ownership*/ o.closed_at>=f.occurred_at AND NOT a.enabled AND a.not_before=o.acquired_at AND a.not_after=o.apply_until
  AND (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipt_registry g
      WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.not_before,g.capture_until,g.not_after)=
      (f.tenant_id,f.attempt_id,f.runtime_id,o.acquired_at,o.capture_until,o.capture_until) AND NOT g.enabled
      AND (g.kind,g.role_oid,g.leaf_fingerprint) IN ((s.kind,s.role_oid,s.leaf_fingerprint),(b.kind,b.role_oid,b.leaf_fingerprint)))=2
  AND v.retired_at>=f.occurred_at AND v.drained_at=v.retired_at AND NOT e.enabled AND NOT l.enabled
  AND j.bridge_at IS NULL AND j.bridge_claimed_at IS NULL AND i.external_id='callback:'||q.id::text
  AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL AND i.work_kind='callback' AND src.work_kind='standard'
  AND r.state='no_answer_deferred' AND f.interaction_state='callback_deferred' AND f.customer_attempt_count=1 AND f.max_attempts=3
  AND (f.revision,f.due_at,f.occurred_at,f.original_enqueued_at,h.occurred_at,i.revision)=
      (__DEFERRED_REVISION__,'__DUE_AT__','__OCCURRED_AT__','__ENQUEUED_AT__','__RESUMED_AT__',__RESUMED_REVISION__)
  AND (d.deferred_revision,d.due_at,d.occurred_at,d.original_enqueued_at,d.attempt_count,d.scheduled_seconds,d.agent_id)=
      (f.revision,f.due_at,f.occurred_at,f.original_enqueued_at,1,60,f.agent_id)
  AND f.revision=r.offer_revision+2 AND f.occurred_at>=r.deadline AND f.due_at=f.occurred_at+interval '1 minute' AND h.occurred_at>=f.due_at
  AND s.digest=sha256(s.canonical_body) AND b.digest=sha256(b.canonical_body) AND pk.digest=sha256(pk.canonical_body)
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_episodes x WHERE (x.tenant_id,x.interaction_id)=(f.tenant_id,f.interaction_id))=1
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_transitions x WHERE (x.tenant_id,x.interaction_id)=(f.tenant_id,f.interaction_id))=1
  AND (SELECT count(*) FROM v2_routing.outbox x WHERE (x.tenant_id,x.interaction_id,x.revision,x.event_kind,x.agent_id,x.occurred_at)=
      (f.tenant_id,f.interaction_id,f.revision,'interaction.callback_deferred',f.agent_id,f.occurred_at))=1
  AND (SELECT count(*) FROM v2_routing.outbox x WHERE (x.tenant_id,x.interaction_id,x.revision,x.event_kind,x.occurred_at)=
      (f.tenant_id,f.interaction_id,i.revision,'interaction.callback_resumed',h.occurred_at) AND x.agent_id IS NULL)=1
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults x WHERE (x.tenant_id,x.interaction_id)=(f.tenant_id,f.interaction_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants x WHERE (x.tenant_id,x.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN (__ROLES__) AND NOT rolcanlogin AND rolpassword IS NULL)=10
  AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN (__ROLES__));
