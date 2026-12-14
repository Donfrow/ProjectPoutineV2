SELECT (SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts p
    JOIN v2_voice.callback_local_station_operator_plans o USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority z USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_local_station_native_arms a USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs e USING (tenant_id)
    JOIN v2_voice.callback_browser_intents b USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_recipient_eligibility_preparations ep USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_custody_preparations cp USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_park_checkpoints k USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_recipient_eligibilities g USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_custody_attestations h USING (tenant_id,attempt_id,eligibility_id)
    JOIN v2_voice.callback_custody_transfers f USING (tenant_id,attempt_id,eligibility_id)
    JOIN v2_voice.callback_custody_execution_grants y USING (tenant_id,attempt_id,eligibility_id,runtime_id)
    JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id)=('c8c8aeac-9827-4370-82ad-925944d740a8',
        'f1a4bef5-7576-4ba2-97f7-18d6c0eb27c4','14423cdf-2ce9-4613-acca-9d31f127902d','649eb25e-d5a7-43b4-aed8-646f585e3032')
      AND o.plan_digest=decode('1aa17a3a8ae2def4a107a28ddcf3daa306ad2e260508330e97d8cd55e27b6964','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.deadline)=('110db11d-0695-49d0-981e-079a20be27a5',
        '0fdf7a5e-708c-462d-a87e-feffebb1b574',2,'2026-12-13 23:44:41.239008+00')
      AND (r.binding,r.queue_id)=('9d6948cc-99c5-4593-ac22-35a9ba051150','28fcc411-124f-4543-960d-7c0b75b5051f')
      AND (v.runtime_id,v.switch_core)=('8e01c5b2-db34-4228-98b7-275f8c3586d4','2c35d348-ff45-4e02-bf3f-c5cfc264c795')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND a.deadline=r.deadline AND x.deadline=r.deadline
      AND a.witness_report_until=r.deadline AND x.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline AND r.deadline<clock_timestamp() AND r.state='expired'
      AND (m.promoted_at,x.prepared_at,a.armed_at)=('2026-12-13 23:44:20.913038+00',
          '2026-12-13 23:44:25.934121+00','2026-12-13 23:44:26.140585+00')
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (b.request_id,b.revision)=('d1018bbf-8042-4abc-8cae-e37b472764cc',3)
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND x.native_request_id=i.request_id
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('faacef7c-df21-433e-b6e5-14a4ed0633eb','8cdaa874-90c6-4071-bd34-a600dcfd4ae5',
           'a2c0c34a-4098-4eb3-9d03-b868943f93a6','2026-12-13 23:44:26.416234+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('db146b8791896d07f0313d6467f2c2990877622fab4798715ee959121fabed2d','hex')
      AND NOT ep.enabled AND NOT cp.enabled
      AND v.retired_at='2026-12-14 00:04:09.31819+00' AND v.drained_at=v.retired_at
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled
      AND i.claimed_at='2026-12-13 23:44:29.552135+00'
      AND z.voice_pod='e6806498-2b3a-4649-a64c-293671f0a9e7' AND v.adapter_boot='daf60e71-6791-4034-af3f-54d0454417cd'
      AND p.prepared_at='2026-12-13 23:44:20.339696+00'
      AND (l.checkout_at,l.answer_at,l.ready_at,l.ready_until)=('2026-12-13 23:44:28.134002+00',
          '2026-12-13 23:44:28.52214+00','2026-12-13 23:44:29.155453+00','2026-12-13 23:44:34.155453+00')
      AND (l.lease_digest,l.answer_digest,l.claim_proof_digest)=(
          decode('22afa56c68025571617d7030356b4f7ef50a1b6463af7e62581c22d13f450982','hex'),
          decode('a299389975fb7872952c2110be6a9c8d3d75a370317af1dd3cf499d1e229b4a6','hex'),
          decode('2f0704e0fc7ebf0b2ff5afcd230f1768093a4e094fb4992b54c19df8df063985','hex'))
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id))=2
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id)
            AND NOT g.enabled AND g.not_before=a.armed_at AND g.not_after=r.deadline
            AND ((g.purpose,g.role_oid,g.leaf_fingerprint)=('claim',a.claim_role,a.claim_leaf)
                 OR (g.purpose,g.role_oid,g.leaf_fingerprint)=('witness',a.witness_role,a.witness_leaf)))=2
      AND (k.switch_core,k.station_leg,k.sequence,k.raw_at,k.commit_at,k.observed_at,k.digest)=
          (v.switch_core,'50f7cb92-7818-41c9-9448-e77152fa337e',625,'2026-12-13 23:44:30.83845+00',
           '2026-12-13 23:44:30.846845+00','2026-12-13 23:44:30.853249+00',
           decode('dba3e216f89fa7ea3dee49bedf7aaf20fc1e1498567cc79c9dc9ed60a43f8cbd','hex'))
      AND (g.eligibility_id,g.issued_at,g.expires_at,g.park_digest)=
          ('5044ada6-ee08-4bcc-83ea-7fb10846d65a','2026-12-13 23:44:31.612491+00','2026-12-13 23:44:32.853249+00',k.digest)
      AND (h.station_leg,h.park_digest,h.park_sequence,h.park_commit_at,h.bound_at,h.expires_at,h.digest)=
          (k.station_leg,k.digest,k.sequence,k.commit_at,'2026-12-13 23:44:31.812335+00','2026-12-13 23:44:32.812335+00',
           decode('940d45ca1f0935a901ad2842f6bb1e1eb2b361e99b5f1494397b8142da074f50','hex'))
      AND (f.request_id,f.custody_digest,f.switch_core,f.station_leg,f.recipient_leg,f.park_sequence,f.park_commit_at,f.transferred_at)=
          (ep.request_id,h.digest,v.switch_core,k.station_leg,ep.recipient_id,k.sequence,k.commit_at,'2026-12-13 23:44:32.234671+00')
      AND (y.request_id,y.custody_digest,y.switch_core,y.adapter_boot,y.station_leg,y.recipient_leg,y.granted_at,y.original_deadline,y.execute_until)=
          (f.request_id,h.digest,v.switch_core,v.adapter_boot,f.station_leg,f.recipient_leg,f.transferred_at,r.deadline,h.expires_at)
      AND (SELECT count(*) FROM v2_voice.callback_custody_transfer_legs ll
          WHERE (ll.tenant_id,ll.attempt_id,ll.switch_core)=(p.tenant_id,p.attempt_id,v.switch_core)
            AND ll.leg IN (f.station_leg,f.recipient_leg))=2
      AND (j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.claimed_at)=(f.station_leg,f.recipient_leg,k.sequence,k.commit_at,f.transferred_at)
      AND j.final_outcome IS NULL AND j.finalized_at IS NULL
      AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.bridge_at IS NULL
      AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL
      AND j.station_terminal_at IS NULL AND j.recipient_terminal_at IS NULL
      AND (SELECT (count(*),encode(sha256(convert_to(string_agg(to_jsonb(c)::text,E'\n' ORDER BY to_jsonb(c)::text),'UTF8')),'hex'))
          FROM v2_voice.callback_physical_bridge_grant_preparations c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))=
          (1::bigint,'2d35f6620c30899997e3a4fef9808329be4c1b56324b15d2b83bbfc570314828'::text)
      AND (SELECT (count(*),encode(sha256(convert_to(string_agg(to_jsonb(c)::text,E'\n' ORDER BY to_jsonb(c)::text),'UTF8')),'hex'))
          FROM v2_voice.callback_physical_park_proof_preparations c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))=
          (1::bigint,'0c48889ccb415870415882eacba1fab9e81c528237e213493f3d9513dc65ba20'::text)
      AND (SELECT (count(*),encode(sha256(convert_to(string_agg(to_jsonb(c)::text,E'\n' ORDER BY to_jsonb(c)::text),'UTF8')),'hex'))
          FROM v2_voice.callback_physical_connected_enrollments c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))=
          (1::bigint,'accb89232bbc0b757d6f10346b96d1193dad8f5fb5bb7ca1776b460df2aee9df'::text)
      AND (SELECT (count(*),encode(sha256(convert_to(string_agg(to_jsonb(c)::text,E'\n' ORDER BY to_jsonb(c)::text),'UTF8')),'hex'))
          FROM v2_voice.callback_connected_broker_workers c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))=
          (1::bigint,'84ff86b4ee9eb9b073011887cb584656ee0dfb9ade42486de74f22f20aff56fd'::text)
      AND (SELECT (count(*),encode(sha256(convert_to(string_agg(to_jsonb(c)::text,E'\n' ORDER BY to_jsonb(c)::text),'UTF8')),'hex'))
          FROM v2_voice.callback_physical_end_pilot_workers c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))=
          (1::bigint,'75ba6a475071d58bc5284b879f21764f2c41a12210901d84dd67a6093e567f2f'::text)
      AND (SELECT (count(*),encode(sha256(convert_to(string_agg(to_jsonb(c)::text,E'\n' ORDER BY to_jsonb(c)::text),'UTF8')),'hex'))
          FROM v2_voice.callback_physical_pickup_registry c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))=
          (4::bigint,'aaf917d4fdad562fb099753f5a11e3250f4ea77910cd2e9dfde3b805ee16f99b'::text)
      AND (SELECT (count(*),encode(sha256(convert_to(string_agg(to_jsonb(c)::text,E'\n' ORDER BY to_jsonb(c)::text),'UTF8')),'hex'))
          FROM v2_voice.callback_physical_terminal_pilot_registry c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))=
          (2::bigint,'8d940a456729cfc551b753abd4292687d04b84c30a362df0f13428660ed8e62a'::text)
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_sequences c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proofs c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_claims c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_confirmations c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_connected_leases c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_intents c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_claims c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_sequences c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND (SELECT count(*) FROM v2_voice.callback_station_claims c
          WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.binding,c.queue_id,c.adapter_boot,c.switch_core,c.observation_id,c.token_digest,c.deadline,c.issued_at)=
          (p.tenant_id,p.attempt_id,v.runtime_id,r.binding,r.queue_id,v.adapter_boot,v.switch_core,v.observation_id,i.token_digest,r.deadline,i.claimed_at)
            AND c.stop_reason='expired' AND c.settlement_kind='runtime-drained' AND c.station_leg IS NULL
            AND c.evidence_at=v.drained_at AND c.settled_at='2026-12-14 00:04:09.327354+00')=1
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts c WHERE (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id)))=1;
