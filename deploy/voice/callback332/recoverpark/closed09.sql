SELECT (SELECT EXISTS (
 SELECT FROM v2_voice.callback_333_09_live_intake k
 JOIN v2_voice.callback_local_no_answer_actor_ownership o USING (tenant_id,attempt_id,runtime_id,nonce,acquisition_token)
 JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
 WHERE (k.tenant_id,k.attempt_id,k.runtime_id,k.plan_digest,k.ready_at,k.ready_until,o.closed_at)=
 ('c0992620-b20f-491d-9cc2-783e89778a4e','ca60efd2-2bae-4d4f-bac8-38b4436449f2','8f309fc0-c0c8-4d42-821d-10e6a987d5da',
 decode('3aa6c73bce6a4c3c3a2c6c2b3b849d3bc1c702643d5951d871672f0b4d2f284f','hex'),
 '2026-12-21T21:47:18.22637Z','2026-12-21T21:47:23.22637Z','2026-12-21T21:47:21.045166Z')
 AND (c.switch_core,c.adapter_boot,c.issued_at,c.deadline,c.stop_reason,c.token_digest)=
 ('dae2ada0-f3f0-4eb2-983d-51586fc4f4e1','8b77a428-f99a-4c65-8f3b-fc2a01686b35','2026-12-21T21:47:18.587053Z',
  '2026-12-21T21:47:30.132652Z','expired',decode('e7987c45973e3593a259d855f9407c81efed36dac10cb11811aa2443c153dce9','hex'))
 AND (i.id,i.callback_source_id,i.enqueued_at,r.agent_id,r.binding,r.queue_id)=
 ('ebe82247-05af-4c0d-84fd-84c8db2bf674','6d677ee4-d068-4d22-9cfd-db0fec674abb','2026-12-21T21:46:44.824929Z',
 'ed0a09ad-4820-436a-95b0-0b3265501a17','ec8c27bf-52c0-4590-8e41-adec7863d9de','446848b8-4fa9-44d0-88de-c6f945d8b5c9')
 AND clock_timestamp()>o.apply_until AND c.station_leg IS NULL
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults z WHERE z.tenant_id=k.tenant_id)
 AND EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints z
   WHERE (z.tenant_id,z.attempt_id,z.switch_core,z.station_leg,z.sequence,z.commit_at,z.digest)=
       (k.tenant_id,k.attempt_id,c.switch_core,'da8fbd07-d5a8-45ab-b4dc-f4a2c0899626',616,'2026-12-21T21:47:18.920663Z',
        decode('37bfe701d366856b691aaf368e68f6f349dc309321ef71d44ccd6a556d775b03','hex'))
     AND z.digest=sha256(z.canonical_body))
 AND (SELECT count(*) FROM v2_voice.callback_recipient_eligibilities z WHERE z.tenant_id=k.tenant_id)=1
 AND EXISTS (SELECT FROM v2_voice.callback_recipient_eligibilities z
   WHERE (z.tenant_id,z.attempt_id,z.eligibility_id,z.recipient_id,z.request_id,z.park_digest,z.issued_at,z.expires_at)=
   (k.tenant_id,k.attempt_id,'a12ad6eb-3cab-43dc-9af4-3d4df553c70b','e54dde69-4ff8-4f23-8b75-8246b2e88ea8',
    '28cd5977-b80d-4d52-b21a-4a7f3f8df2d7',decode('37bfe701d366856b691aaf368e68f6f349dc309321ef71d44ccd6a556d775b03','hex'),
    '2026-12-21T21:47:19.326768Z','2026-12-21T21:47:20.9427Z') AND z.expires_at<clock_timestamp())
 AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfer_legs z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_attestations z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry z WHERE z.tenant_id=k.tenant_id AND z.enabled)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry z WHERE z.tenant_id=k.tenant_id AND z.enabled)
 AND (SELECT count(*) FROM v2_voice.callback_reservations z WHERE z.tenant_id=k.tenant_id)=1
 AND (SELECT count(*) FROM pg_authid a WHERE a.rolname IN (
  'v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness',
  'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness',
  'v2_callback_physical_custody_transfer','v2_callback_no_answer_station_report',
  'v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
  AND NOT a.rolcanlogin AND a.rolpassword IS NULL AND NOT EXISTS (SELECT FROM pg_stat_activity s WHERE s.usesysid=a.oid))=10
)
) AND EXISTS (
 SELECT FROM v2_voice.callback_reservations r
 JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
 JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
 JOIN v2_voice.callback_station_service_intents n USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_recipient_eligibility_preparations e USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_custody_preparations p USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
 JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
 WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.settlement_kind,r.state,i.state,i.revision)=
 ('c0992620-b20f-491d-9cc2-783e89778a4e','ca60efd2-2bae-4d4f-bac8-38b4436449f2','8f309fc0-c0c8-4d42-821d-10e6a987d5da',
 'runtime-drained','expired','callback_waiting',4)
 AND c.settled_at>=c.evidence_at AND c.evidence_at=v.drained_at AND v.retired_at=v.drained_at AND v.drained_at>c.deadline
 AND NOT a.available AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL
 AND NOT n.enabled AND NOT l.enabled AND NOT e.enabled AND NOT p.enabled
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants g WHERE g.tenant_id=c.tenant_id AND g.enabled)
 AND NOT EXISTS (SELECT FROM v2_identity.sessions s WHERE s.tenant_id=c.tenant_id AND s.expires_at>clock_timestamp()))
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
 AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
 AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
 AND session_user='v2_bootstrap' AND inet_server_addr() IS NULL AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
 AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
