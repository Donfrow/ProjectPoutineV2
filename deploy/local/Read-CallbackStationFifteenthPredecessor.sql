WITH scope AS (
    SELECT '2ea819eb-18aa-4b44-9167-0b0a26412452'::uuid AS tenant,
           '8dcb6ac6-2f5f-49b9-9388-6f29bfed1105'::uuid AS attempt,
           '8e01c5b2-db34-4228-98b7-275f8c3586d4'::uuid AS runtime,
           '2026-12-14 00:39:50.282455+00'::timestamptz AS deadline,
           '2026-12-14 00:58:16.350108+00'::timestamptz AS drain_stamp,
           '2026-12-14 00:58:16.360097+00'::timestamptz AS settle_stamp
), frozen(name, rows, digest) AS (
    VALUES
        ('callback_station_park_checkpoints',1::bigint,'ae193e1ca8ac3765735cc8dfdf2b155f2befb5231ce56b2abdced5c7aad5a3b5'),
        ('callback_recipient_eligibilities',1::bigint,'51309398e804d5cb7790e00b2bb24ed6955f9ec54e1d8107a69ab54a7a6eb221'),
        ('callback_custody_attestations',1::bigint,'63e47199ebed30664a2c03b3a7fbf46580a79c2fe2e12f711611ec9cfc5ad760'),
        ('callback_custody_transfers',1::bigint,'b33391ec4b2ce9ff292a912a4528ed72c677c1587cab86c1afa7deee370c02b3'),
        ('callback_custody_transfer_legs',2::bigint,'09330690a0548c20d1615e42c3f03c2f5530ebd7cd82b70881f8e1cdecff693c'),
        ('callback_custody_execution_grants',1::bigint,'862c4192172edbf6621c80ac7c8b30f4d09da730632ededa11a9e25968b96c1d'),
        ('callback_joined_attempts',1::bigint,'41a0cdb0556c896bac1d6263faae1aff1d72047b0517b1f7d02df48ffeef9f5f'),
        ('callback_physical_bridge_grant_preparations',1::bigint,'53e744120a067092ddd61c48d07b3d6cba42ae0a4ac6aeec75b0633a68ca9ba0'),
        ('callback_physical_park_proof_preparations',1::bigint,'cb00d360b63c99dad6ced4164fea4bc068857e729f6e3b1ddc0c2778b66de50e'),
        ('callback_physical_connected_enrollments',1::bigint,'a2ee7de849b3bf3db72847da17b361a352621ed3958a96e144cd1f57d7dc919d'),
        ('callback_connected_broker_workers',1::bigint,'1d9608c72bb2a0097317148cbfd02237862e89f75b0001057f300f6d9502b510'),
        ('callback_physical_end_pilot_workers',1::bigint,'f939e2657e349de30fb2fb2738439190e4827fd3f199100bdb451da641990981'),
        ('callback_physical_pickup_registry',4::bigint,'ac9dae1eb291e51667bf4fdd7a694221f317c986571a048588aa305a3539a989'),
        ('callback_physical_terminal_pilot_registry',2::bigint,'922392130e6f6161ed173dd75d50503c6425a05f9cfa612da2e4dbc344bb9096')
), immutable_rows(name, canonical) AS (
    SELECT 'callback_station_park_checkpoints',to_jsonb(c) FROM v2_voice.callback_station_park_checkpoints c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_recipient_eligibilities',to_jsonb(c) FROM v2_voice.callback_recipient_eligibilities c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_custody_attestations',to_jsonb(c) FROM v2_voice.callback_custody_attestations c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_custody_transfers',to_jsonb(c) FROM v2_voice.callback_custody_transfers c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_custody_transfer_legs',to_jsonb(c) FROM v2_voice.callback_custody_transfer_legs c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_custody_execution_grants',to_jsonb(c) FROM v2_voice.callback_custody_execution_grants c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_joined_attempts',to_jsonb(c) FROM v2_voice.callback_joined_attempts c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_bridge_grant_preparations',to_jsonb(c) FROM v2_voice.callback_physical_bridge_grant_preparations c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_park_proof_preparations',to_jsonb(c) FROM v2_voice.callback_physical_park_proof_preparations c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_connected_enrollments',to_jsonb(c) FROM v2_voice.callback_physical_connected_enrollments c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_connected_broker_workers',to_jsonb(c) FROM v2_voice.callback_connected_broker_workers c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_end_pilot_workers',to_jsonb(c) FROM v2_voice.callback_physical_end_pilot_workers c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_pickup_registry',to_jsonb(c) FROM v2_voice.callback_physical_pickup_registry c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_terminal_pilot_registry',to_jsonb(c) FROM v2_voice.callback_physical_terminal_pilot_registry c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
), fingerprint AS (
    SELECT name,count(*) AS rows,
           encode(sha256(convert_to(string_agg(canonical::text,E'\n' ORDER BY canonical::text),'UTF8')),'hex') AS digest
    FROM immutable_rows GROUP BY name
)
SELECT (SELECT count(*) FROM scope s
    JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.deadline)=(s.tenant,s.attempt,s.deadline)
    JOIN v2_voice.callback_enrollment_qa_receipts p USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_local_station_operator_plans o USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority z USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_local_station_native_arms a USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs e USING (tenant_id)
    JOIN v2_voice.callback_browser_intents b USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_recipient_eligibility_preparations ep USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_custody_preparations cp USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_routing.interactions t ON (t.tenant_id,t.id,t.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
    JOIN v2_routing.agent_state ag ON (ag.tenant_id,ag.agent_id)=(r.tenant_id,r.agent_id)
    WHERE (p.station_generation,p.request_id,p.prepared_at)=('7be81e3a-4ca4-4044-a101-9497af804e69',
        '471f2ed1-af22-48a2-afd9-f65e81f49cd0','2026-12-14 00:39:28.591697+00')
      AND o.plan_digest=decode('02a63a3b8fc97a466935bf48ff3f6e00c9dd7f921518acaf6023dcbf287a4522','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.binding,r.queue_id,r.agent_id,r.state)=
        ('a0e1ff0a-4dce-4b06-87b4-74233575f6ea','63abeb32-3bb2-408c-ac62-8730dd84e878',2,
         '87333b4f-d078-49e3-ad01-8d0c2eaef7eb','84bb1cdd-36dd-4213-a6dc-22f060616653',
         '7ca04bde-0341-41b9-848a-195ca092c86b','expired')
      AND (t.state,t.revision)=('callback_waiting',4) AND t.assigned_agent_id IS NULL AND NOT ag.available
      AND (v.runtime_id,v.switch_core,v.adapter_boot,z.voice_pod)=
        (s.runtime,'5ca51de1-7a16-49df-80a7-5ecef67d9701','0cb1222e-d246-42d4-aed9-e06f12967824','909ebb22-26b2-4723-9dc3-13ca2b83886d')
      AND (m.promoted_at,x.prepared_at,a.armed_at)=
        ('2026-12-14 00:39:28.897694+00','2026-12-14 00:39:33.740574+00','2026-12-14 00:39:33.901206+00')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND x.deadline=r.deadline AND a.deadline=r.deadline
      AND x.witness_report_until=r.deadline AND a.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (l.browser_request_id,l.browser_revision,e.epoch)=('192d0738-5ad2-4e4e-abdd-01e755e2030b',3,1)
      AND x.bound_epoch=e.epoch AND l.bound_epoch=e.epoch
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND (l.checkout_at,l.answer_at,l.ready_at,l.ready_until)=('2026-12-14 00:39:35.995784+00',
          '2026-12-14 00:39:36.795478+00','2026-12-14 00:39:37.946985+00','2026-12-14 00:39:42.946985+00')
      AND (l.lease_digest,l.answer_digest,l.claim_proof_digest)=(
          decode('f2b26834b3da7eac9ce3852e7b9953f416080db3be8bc77235fa56ace242edce','hex'),
          decode('87ab13ef117d5588e4df59345fd95b73efae67a96f9f03e2ec9fc725506fd43e','hex'),
          decode('eb2f1ac91c5a168f2b063eda0cdb95fd1096479eed65fdb2439c372cf0e6b566','hex'))
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('232d8dd6-0aac-4021-a034-44e169c17141','52531700-1cda-40c3-915c-b68cd6e7caa5',
           'a0ac152b-9512-42c9-ac0e-3e378faefaae','2026-12-14 00:39:34.150398+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('6d429ed8ca73b6f6dc7e4df32ac690388fba714846a7039d7fb410513f2cbff0','hex')
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND NOT ep.enabled AND NOT cp.enabled
      AND i.request_id=x.native_request_id AND i.claimed_at='2026-12-14 00:39:38.999775+00'
      AND i.token_digest=decode('08162bd69d73c964ddacc8fefe25ff2bd6d1410b189c8d1eae0e278108865a96','hex')
      AND (c.binding,c.queue_id,c.adapter_boot,c.switch_core,c.observation_id,c.token_digest,c.deadline,c.issued_at)=
          (r.binding,r.queue_id,v.adapter_boot,v.switch_core,v.observation_id,i.token_digest,r.deadline,i.claimed_at)
      AND l.ready_at<c.issued_at AND c.issued_at<l.ready_until AND l.ready_until<r.deadline
      AND c.stop_reason='expired' AND c.settlement_kind='runtime-drained' AND c.station_leg IS NULL
      AND r.deadline<s.drain_stamp AND s.drain_stamp<=s.settle_stamp
      AND (v.retired_at,v.drained_at,c.evidence_at,c.settled_at)=(s.drain_stamp,s.drain_stamp,s.drain_stamp,s.settle_stamp)
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(s.tenant,s.attempt,s.runtime))=2
      AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
          WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(s.tenant,s.attempt,s.runtime)
            AND NOT g.enabled AND g.not_before=a.armed_at AND g.not_after=r.deadline
            AND ((g.purpose,g.role_oid,g.leaf_fingerprint)=('claim',a.claim_role,a.claim_leaf)
                 OR (g.purpose,g.role_oid,g.leaf_fingerprint)=('witness',a.witness_role,a.witness_leaf)))=2)=1
    AND NOT EXISTS (SELECT * FROM frozen EXCEPT SELECT * FROM fingerprint)
    AND NOT EXISTS (SELECT * FROM fingerprint EXCEPT SELECT * FROM frozen)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proofs c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_sequences c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_connected_leases c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_claims c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_confirmations c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_intents c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_claims c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_sequences c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt));
