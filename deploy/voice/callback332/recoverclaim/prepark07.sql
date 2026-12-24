SELECT EXISTS (
 SELECT FROM v2_voice.callback_333_07_live_intake k
 JOIN v2_voice.callback_local_no_answer_actor_ownership o USING (tenant_id,attempt_id,runtime_id,nonce,acquisition_token)
 JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
 WHERE (k.tenant_id,k.attempt_id,k.runtime_id,k.plan_digest,k.ready_at,k.ready_until,o.closed_at)=
 ('c7f6483a-b1a1-42fe-8e0e-823160274055','d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b','96fc19eb-f513-4bf6-af0b-70aa1b6ee287',
 decode('16f39ac9ca929db23b5d16cfa14940620252bfa8ed4354a1c2642320dd421a2f','hex'),
 '2026-12-21T21:14:00.072918Z','2026-12-21T21:14:05.072918Z','2026-12-21T21:14:02.891859Z')
 AND (c.switch_core,c.adapter_boot,c.issued_at,c.deadline,c.stop_reason,c.token_digest)=
 ('ca1a2b98-bb37-480e-93e4-1267a64dd961','e137107a-82de-4800-a18a-9b33cd3c19b0','2026-12-21T21:14:00.852068Z',
  '2026-12-21T21:14:06.316831Z','expired',decode('c09a211c61d1976ec4b6be277ee85b7d35affa70977dd51fd161837c77d9e49e','hex'))
 AND (i.id,i.callback_source_id,i.enqueued_at,r.agent_id,r.binding,r.queue_id)=
 ('cadbfc4f-7dc3-4b0a-813f-4d591bd90d1d','9c3804cb-5f76-4c2f-b904-9f36f995187d','2026-12-21T21:13:09.523504Z',
 '6e0722ea-bbcc-4315-a163-0fec9c35ce69','eb0d3651-d71c-4101-ab23-3977f0b31e73','2e5912fb-116a-46bc-8fd6-a2b9cab1ac8c')
 AND clock_timestamp()>o.apply_until AND c.station_leg IS NULL
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults z WHERE z.tenant_id=k.tenant_id)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints z WHERE z.tenant_id=k.tenant_id)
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
