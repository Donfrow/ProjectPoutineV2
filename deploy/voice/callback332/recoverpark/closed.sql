SELECT (SELECT EXISTS (
 SELECT FROM v2_voice.callback_333_08_live_intake k
 JOIN v2_voice.callback_local_no_answer_actor_ownership o USING (tenant_id,attempt_id,runtime_id,nonce,acquisition_token)
 JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
 WHERE (k.tenant_id,k.attempt_id,k.runtime_id,k.plan_digest,k.ready_at,k.ready_until,o.closed_at)=
 ('f4a62238-19d4-418c-9228-cf6876564821','c792676c-9c82-43cc-8abb-ebec8e604f09','0975fa9e-4ad2-4131-b470-39b14d312fb9',
 decode('e7a7ac05e6d34694d33c03655676b362d176e536b4a4e765a7f5935c8ef4280a','hex'),
 '2026-12-21T21:32:20.639697Z','2026-12-21T21:32:25.639697Z','2026-12-21T21:32:21.884103Z')
 AND (c.switch_core,c.adapter_boot,c.issued_at,c.deadline,c.stop_reason,c.token_digest)=
 ('5d7da9c5-9adf-4720-8ffd-47d7caefc9f5','fbdbab48-522b-45f8-8fe9-3f8ef2323851','2026-12-21T21:32:21.026837Z',
  '2026-12-21T21:32:30.921647Z','expired',decode('903f2545d53116efb3fb8ace83675706fe02509187a49d1bc11c77825e03bb1e','hex'))
 AND (i.id,i.callback_source_id,i.enqueued_at,r.agent_id,r.binding,r.queue_id)=
 ('7413f2d6-bffd-4d33-865e-b85a43c5d170','5dc3912c-2a63-4bdf-881a-ff5cd619080d','2026-12-21T21:31:44.613306Z',
 '8350342c-a80a-4ebf-a6c1-202862851bd1','5c95ea84-b614-4802-b672-6ebec4425a4a','a31a7ca1-3388-4ce6-8338-e5cd8051c950')
 AND clock_timestamp()>o.apply_until AND c.station_leg IS NULL
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults z WHERE z.tenant_id=k.tenant_id)
 AND EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints z
   WHERE (z.tenant_id,z.attempt_id,z.switch_core,z.station_leg,z.sequence,z.commit_at,z.digest)=
       (k.tenant_id,k.attempt_id,c.switch_core,'d7d95778-7248-4cdb-8968-58a198ba3908',620,'2026-12-21T21:32:21.416514Z',
        decode('eb7bc7193b663285366328abc133039691fa6535aff93c016f104e1c05e09db6','hex'))
     AND z.digest=sha256(z.canonical_body))
 AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibilities z WHERE z.tenant_id=k.tenant_id)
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
 ('f4a62238-19d4-418c-9228-cf6876564821','c792676c-9c82-43cc-8abb-ebec8e604f09','0975fa9e-4ad2-4131-b470-39b14d312fb9',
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
