WITH scope AS (
    SELECT 'a5842a37-8976-43c3-958a-863b1cfdba86'::uuid AS tenant,
           '04d1072d-5605-49b3-9dcf-93a4c35f8447'::uuid AS attempt,
           '8e01c5b2-db34-4228-98b7-275f8c3586d4'::uuid AS runtime,
           '2026-12-14 01:56:17.273934+00'::timestamptz AS deadline,
           '2026-12-14 02:16:38.807839+00'::timestamptz AS drain_stamp,
           '2026-12-14 02:16:38.818427+00'::timestamptz AS settle_stamp
), frozen(name, rows, digest) AS (
    VALUES
        ('callback_station_park_checkpoints',1::bigint,'ecec7b8875f70cfe9a534a5d9c07758e84a90909ab62fd3c4cec98ea8b07d1d8'),
        ('callback_recipient_eligibilities',1::bigint,'cacd6c36bb87e57b2c7e072fdfd8cea97c0e4e9a3397b8f7e89302f3e1d47832'),
        ('callback_custody_attestations',1::bigint,'c5ee3d098cc5ed06ef7e1175e8abdd0204b7cbd3cc921a6f6be7dae439ce561a'),
        ('callback_custody_transfers',1::bigint,'4cd3a65790f837d3163b263afbe7088cad5485c11a35f1eb5fd381cf114fd3a6'),
        ('callback_custody_transfer_legs',2::bigint,'66dc499efb45704ffaf65a4e959505c2070ec9f42f1a8e3bf3ad421316fe9182'),
        ('callback_custody_execution_grants',1::bigint,'81cab0c64e02bf83bc52f57b4cac65b1186642be471ec62f6bc595f012bbaac6'),
        ('callback_joined_attempts',1::bigint,'ce44b91c66281fdce6b4c2e9daa271293cb7b268a040d29b326a843ea293d4ae'),
        ('callback_physical_bridge_grant_preparations',1::bigint,'e9f4b058937f03c19ea891d5faf7824049cdba3787fc986fb169337bcc83ae80'),
        ('callback_physical_park_proof_preparations',1::bigint,'adc95d9ec11416f93d935aafb58121ab550de9c5fabc6a50092cfd097d3e360a'),
        ('callback_physical_connected_enrollments',1::bigint,'626a01ee6575e6f8d1f8ba9a6cc261c2ad42c90bdd91c8b9d3ef98849d50c7e0'),
        ('callback_connected_broker_workers',1::bigint,'129022c6e49c6bb827629c4be3868349562d9e20f96fa3cd522526999811250b'),
        ('callback_physical_end_pilot_workers',1::bigint,'60de210ed7b536eebe5c97bf3bcbca4f4b51ec906b65c74480d29e9323925e8d'),
        ('callback_physical_pickup_registry',4::bigint,'718890ce45660b6a59b929221632b035e63e6bd72dd7d835d79e8b44b7ee908a'),
        ('callback_physical_terminal_pilot_registry',2::bigint,'aeef5eaee2487362c266fadfc671635a530c8a9303267a58134a5b76d5f0ae9d'),
        ('callback_physical_park_proofs',1::bigint,'a8323fd4024c34ce8a1d369d43cb942b6872d1fbaf18cb3ad71c457cb74e68ea'),
        ('callback_physical_park_proof_sequences',2::bigint,'2f957957bb75ef77307fd9053f3d0bdefe3953838620d49abcc7876352227396'),
        ('callback_physical_bridge_grants',1::bigint,'d5063ae2a0e9f3638faa0a7d3193af742f4325e6050d7fa02f31a2c9e5923223'),
        ('callback_physical_pickup_evidence',3::bigint,'7d706893f88b4c904aee165a60939da05f9c0f652d1e30c43b456a33d05ecb90')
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
    UNION ALL
    SELECT 'callback_physical_park_proofs',to_jsonb(c) FROM v2_voice.callback_physical_park_proofs c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_park_proof_sequences',to_jsonb(c) FROM v2_voice.callback_physical_park_proof_sequences c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_bridge_grants',to_jsonb(c) FROM v2_voice.callback_physical_bridge_grants c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_physical_pickup_evidence',to_jsonb(c) FROM v2_voice.callback_physical_pickup_evidence c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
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
    WHERE (p.station_generation,p.request_id,p.prepared_at)=('6319a47a-3ed9-42f6-9153-310c23e3e6ed',
        'e145b8cb-349d-4c89-8c97-1c31018442b1','2026-12-14 01:55:56.871225+00')
      AND o.plan_digest=decode('cbfc1dfbf9fb8826a479459c7a276d8336c870c27e028608d766777212d6955e','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.binding,r.queue_id,r.agent_id,r.state)=
        ('e80f41c8-1a24-4750-b664-940379007143','d7588c77-dbfb-41b0-b385-5cc64fe8cc46',2,
         'b5714c08-fdb3-45f0-9b26-153490964e92','7fc32426-a28d-4a3a-af38-ddbc7c7725cc',
         '852f6e7a-7810-4202-8ffb-29193a41db09','expired')
      AND (t.state,t.revision)=('callback_waiting',4) AND t.assigned_agent_id IS NULL AND NOT ag.available
      AND (v.runtime_id,v.switch_core,v.adapter_boot,z.voice_pod)=
        (s.runtime,'4d2206a2-1b94-4fa7-9940-4bf5069a4b53','0688bbac-12c7-4b18-88ee-fe6fdd7dbc55','4dbbb50f-5435-4e46-8c81-cc46ac9d91bc')
      AND (m.promoted_at,x.prepared_at,a.armed_at)=
        ('2026-12-14 01:55:57.20039+00','2026-12-14 01:56:02.096607+00','2026-12-14 01:56:02.229272+00')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND x.deadline=r.deadline AND a.deadline=r.deadline
      AND x.witness_report_until=r.deadline AND a.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (l.browser_request_id,l.browser_revision,e.epoch)=('f94890a0-375e-4242-84e7-e58e73d3606d',3,1)
      AND x.bound_epoch=e.epoch AND l.bound_epoch=e.epoch
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND (l.checkout_at,l.answer_at,l.ready_at,l.ready_until)=('2026-12-14 01:56:04.392086+00',
          '2026-12-14 01:56:05.025721+00','2026-12-14 01:56:05.514283+00','2026-12-14 01:56:10.514283+00')
      AND (l.lease_digest,l.answer_digest,l.claim_proof_digest)=(
          decode('99f5abbedc890f6c992b39d23657367624ced88cb137394e21816f969bb91ae2','hex'),
          decode('db9261a6b0636e8677bb70995eef03156c9caa6dc7ac3b11c79ab6ef7ecdd867','hex'),
          decode('410bf8268fce998a896d842a8ea0f326113e09b6fd7aac285d1705b02dda19d0','hex'))
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('51a4b747-9dc6-4974-9910-3d1d71f69b1e','48adab43-1749-46d8-b40d-ca9901764e6f',
           '3d17b349-d05e-415b-bfb5-94afae292836','2026-12-14 01:56:02.40792+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('f690bad330674896ac2df7ad22c4707c9847453408d2afa51e89db865b349ce8','hex')
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND NOT ep.enabled AND NOT cp.enabled
      AND i.request_id=x.native_request_id AND i.claimed_at='2026-12-14 01:56:06.109169+00'
      AND i.token_digest=decode('7d9f385ac969cee59d0d3692fbbfa57d513f961a6dd4c104d5e997990e29b8d8','hex')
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
    AND EXISTS (SELECT FROM v2_routing.interactions t, scope s
        WHERE (t.tenant_id,t.id,t.queue_id,t.state,t.work_kind,t.revision)=(s.tenant,
            'b089f11e-c9ca-4ea3-a34e-9b7468d83c09','7fc32426-a28d-4a3a-af38-ddbc7c7725cc','pending','standard',1)
          AND t.assigned_agent_id IS NULL AND t.offer_expires_at IS NULL)
    AND (SELECT count(*) FROM scope s JOIN v2_voice.callback_physical_bridge_grants b
            ON (b.tenant_id,b.attempt_id,b.runtime_id)=(s.tenant,s.attempt,s.runtime)
        JOIN v2_voice.callback_physical_pickup_evidence x
            ON (x.tenant_id,x.attempt_id,x.grant_id,x.switch_core)=(b.tenant_id,b.attempt_id,b.grant_id,b.switch_core)
        WHERE (b.grant_id,b.request_id,b.proof_digest,b.granted_at,b.execute_until)=(
            '89b4a2c9-f1ff-4d0f-8b72-da3242cebbf5','d15042e8-0432-45bf-b067-502e4ac7b736',
            decode('dcccce6f2005145ea0ea86885fe329a018779cc7050bd3f4fc503951c7f5dfce','hex'),
            '2026-12-14 01:56:08.943242+00','2026-12-14 01:56:09.399167+00')
          AND (x.bridge_sequence,x.commit_at)=(632,'2026-12-14 01:56:08.999766+00')
          AND x.digest=sha256(x.canonical_body)
          AND (x.kind,x.recorded_at,octet_length(x.canonical_body),
               (convert_from(x.canonical_body,'UTF8')::jsonb->>'packets')::integer,encode(x.digest,'hex')) IN
              (('native_bridge','2026-12-14 01:56:09.213254+00',843,0,
                  'b106ac150078ccff5e9dbf20410a4c2f461aa0033e21a29cd5c22fdb040e9162'),
               ('recipient_media','2026-12-14 01:56:09.799892+00',848,12,
                  'd3acec41d62e73b0fac33bcf86742e396aee5eaa7955ae202eeea836c5570206'),
               ('station_media','2026-12-14 01:56:10.213502+00',847,12,
                  'a4fd02664c1ce4cb03475849a1aaa548b6e3844bc1ffb6ea8dc1175384d7b490')))=3
    AND NOT EXISTS (SELECT FROM v2_routing.outbox o, scope s
        WHERE (o.tenant_id,o.interaction_id)=(s.tenant,'e80f41c8-1a24-4750-b664-940379007143')
          AND o.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed'))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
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
