\set ON_ERROR_STOP on
-- Only for audited settlement of the already sealed 10 pair. Read both sides of due.
-- Both rows must be true, and observations must progress from before_due to resumed.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='4s';
SET LOCAL lock_timeout='250ms';
SET LOCAL join_collapse_limit=1;
SET LOCAL jit=off;
SET LOCAL TIME ZONE 'UTC';
WITH roles AS (
    SELECT oid,rolname,NOT rolcanlogin AND rolpassword IS NULL
        AND NOT EXISTS (SELECT FROM pg_stat_activity a WHERE a.usesysid=r.oid) AS sealed
    FROM pg_authid r WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
       'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility',
       'v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer',
       'v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
)
SELECT (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
    AND current_database()='poutine_v2' AS installed_v2,
    EXISTS (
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
      AND c.settled_at='2026-12-17T00:41:23.473207Z' AND c.settled_at=v.retired_at AND v.retired_at=v.drained_at) AS winner_332,
    count(*) FILTER (WHERE sealed AND rolname LIKE 'v2_callback_no_answer_%')=3 AS actors_sealed,
    count(*) FILTER (WHERE sealed AND rolname NOT LIKE 'v2_callback_no_answer_%')=7 AS receivers_sealed
FROM roles;

WITH proof AS (
SELECT f.attempt_id,f.interaction_id,d.source_task,i.enqueued_at,l.ready_at,l.ready_until,
    (convert_from(b.canonical_body,'UTF8')::jsonb->>'nativeProgressUtcMicros')::bigint
       -extract(epoch FROM l.ready_at)*1000000 AS progress_us,
    b.terminal_raw_at AS recipient_end,s.terminal_raw_at AS station_end,r.deadline,
    o.closed_at,o.apply_until,auth.authorization_id,auth.authorized_at,auth.expires_at,f.occurred_at,f.due_at,
    h.occurred_at AS resumed_at,i.state,i.revision,f.customer_attempt_count,f.max_attempts,
    g.available,g.idle_since,NOT EXISTS (SELECT FROM v2_voice.callback_reservations x
      WHERE x.tenant_id=f.tenant_id AND x.agent_id=f.agent_id AND x.state IN ('reserved','connected'))
      AND NOT EXISTS (SELECT FROM v2_routing.interactions x
      WHERE x.tenant_id=f.tenant_id AND x.assigned_agent_id=f.agent_id
      AND x.state IN ('offered','connecting','active','wrap_up')) AS capacity_free,
    NOT a.enabled AND (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipt_registry t
      WHERE (t.tenant_id,t.attempt_id,t.runtime_id,t.not_before,t.capture_until,t.not_after)=
      (f.tenant_id,f.attempt_id,f.runtime_id,o.acquired_at,o.capture_until,o.capture_until) AND NOT t.enabled
      AND (t.kind,t.role_oid,t.leaf_fingerprint) IN ((s.kind,s.role_oid,s.leaf_fingerprint),(b.kind,b.role_oid,b.leaf_fingerprint)))=2 AS registries_sealed,
    CASE
      WHEN transaction_timestamp()<f.due_at AND i.state='callback_deferred' AND i.revision=f.revision
        AND u.due_at=f.due_at AND u.revision=f.revision AND events.resumes=0 AND transitions.n=0 THEN 'before_due'
      WHEN transaction_timestamp()>=f.due_at AND i.state='callback_waiting' AND i.revision=f.revision+1
        AND u.interaction_id IS NULL AND transitions.n=1 AND h.occurred_at>=f.due_at AND events.resumes=1
        AND events.resume_at=h.occurred_at THEN 'resumed'
    END AS observed
FROM v2_voice.callback_local_no_answer_outcomes f
JOIN v2_voice.callback_333_10_live_intake k USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_333_10_live_commission m USING (cohort_id,tenant_id,runtime_id)
JOIN v2_voice.callback_local_no_answer_actor_ownership o USING (tenant_id,attempt_id,runtime_id,nonce,acquisition_token)
JOIN v2_voice.callback_333_10_pair_recovery auth ON
    (auth.tenant_id,auth.attempt_id,auth.runtime_id,auth.interaction_id,auth.station_digest,auth.recipient_digest,auth.applied_at,auth.due_at)=
    (f.tenant_id,f.attempt_id,f.runtime_id,f.interaction_id,f.station_digest,f.recipient_digest,f.occurred_at,f.due_at)
JOIN v2_voice.callback_local_no_answer_receipts s ON (s.tenant_id,s.attempt_id,s.runtime_id,s.kind,s.digest,s.role_oid,s.leaf_fingerprint)=
    (f.tenant_id,f.attempt_id,f.runtime_id,'station',f.station_digest,'v2_callback_no_answer_station_report'::regrole,m.leaves[1])
JOIN v2_voice.callback_local_no_answer_receipts b ON (b.tenant_id,b.attempt_id,b.runtime_id,b.kind,b.digest,b.role_oid,b.leaf_fingerprint)=
    (f.tenant_id,f.attempt_id,f.runtime_id,'recipient',f.recipient_digest,'v2_callback_no_answer_recipient_report'::regrole,m.leaves[2])
JOIN v2_voice.callback_local_no_answer_apply_registry a ON (a.tenant_id,a.attempt_id,a.runtime_id,a.role_oid,a.leaf_fingerprint)=
    (f.tenant_id,f.attempt_id,f.runtime_id,'v2_callback_no_answer_apply'::regrole,m.leaves[3])
JOIN v2_voice.callback_local_deferral_episodes d ON (d.tenant_id,d.attempt_id,d.interaction_id,d.queue_id,d.binding,d.source_kind,d.source_key)
    =(f.tenant_id,f.attempt_id,f.interaction_id,m.queue_id,m.binding,'no_answer',f.attempt_id)
LEFT JOIN v2_voice.callback_local_deferral_transitions h ON (h.tenant_id,h.interaction_id,h.deferred_revision,h.due_at,h.scheduled_seconds,h.action)
    =(d.tenant_id,d.interaction_id,d.deferred_revision,d.due_at,d.scheduled_seconds,'resume')
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.queue_id,r.binding)
    =(f.tenant_id,f.attempt_id,f.interaction_id,f.agent_id,d.queue_id,d.binding)
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.enqueued_at)
    =(f.tenant_id,f.interaction_id,d.queue_id,d.source_task,d.original_enqueued_at)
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
JOIN v2_routing.agent_state g ON (g.tenant_id,g.agent_id)=(f.tenant_id,f.agent_id)
LEFT JOIN v2_voice.callback_local_deferral_due u ON (u.tenant_id,u.interaction_id)=(i.tenant_id,i.id)
CROSS JOIN LATERAL (SELECT count(*) AS n FROM v2_voice.callback_local_deferral_transitions z
    WHERE (z.tenant_id,z.interaction_id)=(f.tenant_id,f.interaction_id)) transitions
CROSS JOIN LATERAL (SELECT count(*) FILTER (WHERE event_kind='interaction.callback_resumed') AS resumes,
    max(occurred_at) FILTER (WHERE event_kind='interaction.callback_resumed' AND revision=f.revision+1 AND agent_id IS NULL) AS resume_at,
    count(*) FILTER (WHERE event_kind='interaction.callback_deferred') AS deferrals,
    max(occurred_at) FILTER (WHERE event_kind='interaction.callback_deferred' AND revision=f.revision AND agent_id=f.agent_id) AS deferred_at
    FROM v2_routing.outbox z WHERE (z.tenant_id,z.interaction_id)=(f.tenant_id,f.interaction_id)) events
WHERE (m.scope,m.tenant_id,m.runtime_id,m.binding,m.queue_id,m.generation,f.agent_id)=
    ('333dec1610','50026b51-5001-4a3b-a9db-000a928e09f6','f1974792-7431-457b-b944-8ae40d493f79',
     'e9fcec79-d48b-4b37-9041-e611cfaf35be','4c7a8791-f720-4a1c-b3a5-0ab2101b9081',
     'df6cb345-251a-4ceb-a40c-6051e2d7c7f2','10bb5967-2ea1-4b2b-81bf-bc0daaa2c82e')
  AND events.deferrals=1 AND events.deferred_at=f.occurred_at
  AND o.leaves=m.leaves AND m.not_before<=o.acquired_at AND o.apply_until<=m.not_after
  AND (a.not_before,a.not_after)=(o.acquired_at,o.apply_until)
  AND (o.acquired_at,o.capture_until,o.apply_until,o.closed_at)=
      ('2026-12-21T21:58:09.544108Z','2026-12-21T21:58:31.399Z','2026-12-21T21:58:46.399Z','2026-12-21T21:58:22.4538Z')
  AND auth.authorization_id='33b167a5-8e52-4348-a04d-4428206ffdd6' AND auth.actor='v2_bootstrap'
  AND auth.authorized_at>o.apply_until AND auth.expires_at=auth.authorized_at+interval '15 seconds'
  AND f.occurred_at>=auth.authorized_at AND f.occurred_at<auth.expires_at
  AND (f.attempt_id,f.interaction_id,d.source_task,r.request_id,r.deadline,i.enqueued_at,f.revision)=
      ('c0966594-35ab-43ab-9636-e1a156fcd6e8','636ed8bc-af05-482e-977d-0c3621c5768e',
       'f2ce62d1-4eeb-4d7b-b9a8-764083e51859','0f83a221-f10c-4eef-88ec-d9b25bc0266f',
       '2026-12-21T21:58:21.39954Z','2026-12-21T21:57:36.388962Z',4)
  AND (s.digest,b.digest)=(decode('0206a2339d8a8c922aa19162404d5c82e6a02d43eb5481497b259edd74b274aa','hex'),
                           decode('4969e9821707fd24dedb891005b9a670acb717fd4f1b0b9e7adc17056625b48a','hex'))
  AND (m.cohort_id,m.voice_pod,m.core,c.adapter_boot,k.plan_digest)=
      ('ea7eb53c-692c-4fdd-af17-ea3bc12c418c','5080ef24-80e3-4605-8f44-7dd5d5f3a2c0',
       '7686240d-90a0-4a38-b66e-85f66f7a41d8','51b3e0f1-fd9b-49a7-ace2-deee436f72d3',
       decode('0fd398e4bcc937437b127984e9cec172e41551712f08d01d58236aa2dd351bfa','hex'))
  AND (pk.sequence,b.progress_sequence,b.sequence,s.sequence)=(607,626,632,643)
  AND (k.ready_at,k.ready_until)=('2026-12-21T21:58:09.438026Z','2026-12-21T21:58:14.438026Z')
  AND (s.recorded_at,b.recorded_at)=('2026-12-21T21:58:13.564870Z','2026-12-21T21:58:12.994660Z')
  AND s.recorded_at<o.closed_at AND b.recorded_at>=o.acquired_at
  AND (s.station_leg,s.recipient_leg,s.park_digest,s.custody_digest,s.readiness_nonce,s.reserved_revision)=
      (b.station_leg,b.recipient_leg,b.park_digest,b.custody_digest,b.readiness_nonce,b.reserved_revision)
  AND s.reserved_revision=r.offer_revision+1 AND b.terminal_raw_at<s.terminal_raw_at AND s.terminal_raw_at<l.ready_until
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups x WHERE (x.tenant_id,x.attempt_id)=(f.tenant_id,f.attempt_id))
  AND (b.original_deadline,s.original_deadline,b.ready_until,s.ready_until)=(r.deadline,r.deadline,l.ready_until,l.ready_until)
  AND b.recorded_at<o.capture_until AND s.recorded_at<o.capture_until AND f.occurred_at>=greatest(b.recorded_at,s.recorded_at,r.deadline)
  AND s.digest=sha256(s.canonical_body) AND b.digest=sha256(b.canonical_body) AND pk.digest=sha256(pk.canonical_body)
  AND j.bridge_at IS NULL AND j.bridge_claimed_at IS NULL AND i.external_id='callback:'||q.id::text
  AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL AND i.work_kind='callback' AND src.work_kind='standard'
  AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL AND src.external_id='voice:'||q.call_id::text
  AND r.state='no_answer_deferred' AND f.interaction_state='callback_deferred' AND f.customer_attempt_count=1 AND f.max_attempts=3
  AND (d.deferred_revision,d.due_at,d.occurred_at,d.original_enqueued_at,d.attempt_count,d.scheduled_seconds,d.agent_id)=
      (f.revision,f.due_at,f.occurred_at,f.original_enqueued_at,1,60,f.agent_id)
  AND f.revision=r.offer_revision+2 AND f.due_at=f.occurred_at+interval '1 minute'
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_episodes x WHERE (x.tenant_id,x.interaction_id)=(f.tenant_id,f.interaction_id))=1
  AND (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipts x WHERE (x.tenant_id,x.attempt_id)=(f.tenant_id,f.attempt_id))=2
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults x WHERE (x.tenant_id,x.interaction_id)=(f.tenant_id,f.interaction_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants x WHERE (x.tenant_id,x.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions x WHERE (x.tenant_id,x.attempt_id)=(f.tenant_id,f.attempt_id))
)
SELECT count(*)=1 AND bool_and(observed IS NOT NULL AND progress_us BETWEEN 0 AND 2650000
    AND capacity_free AND registries_sealed) AS phase_verified, json_agg(proof) AS evidence
FROM proof;
ROLLBACK;
