WITH scope AS (
    SELECT '7ce5d4e3-ef75-43ca-bb3d-4f1f38e6c791'::uuid AS tenant,
           '8a3e23a6-d712-47bd-97c4-426d7bb2f5fd'::uuid AS attempt,
           '8e01c5b2-db34-4228-98b7-275f8c3586d4'::uuid AS runtime,
           '2026-12-14 01:08:50.654481+00'::timestamptz AS deadline,
           '2026-12-14 01:25:35.684176+00'::timestamptz AS drain_stamp,
           '2026-12-14 01:25:35.696594+00'::timestamptz AS settle_stamp
), frozen(name, rows, digest) AS (
    VALUES
        ('callback_station_park_checkpoints',1::bigint,'bae6770da7fd77ee39dc8d902d0f967607e8cfeae1e948c2f6ee99ef4336e4f0'),
        ('callback_recipient_eligibilities',1::bigint,'461e888028085399269e6da2c1a684482542e373a65c0e8a30525024077afea8'),
        ('callback_custody_attestations',1::bigint,'73592a27a3fde0f78e25488c95d72d0a0bd6d46c8c3a8b2430b49f74c8a561a0'),
        ('callback_custody_transfers',1::bigint,'e586a4d9a3b496fae9f698d1d348a01ff75af4a15bdcb7546d8657f54b6561d6'),
        ('callback_custody_transfer_legs',2::bigint,'754666cb501a994b412bafaf5ab9c487d98d3575d0a2d3a2764546f1f1f68343'),
        ('callback_custody_execution_grants',1::bigint,'683694755bfcae7644e6b682e26189c80730f828e573cf208d2a70b5bacba03c'),
        ('callback_joined_attempts',1::bigint,'56e31ed38eba87320af327a4ae25297bf4e0333a8ec3e13cdcf10e90918a2b6d'),
        ('callback_physical_bridge_grant_preparations',1::bigint,'1bdf7fe11c1e6d0190ce7992bb4059d2f9498e05bec54cdd71fc3a44dbdfaaba'),
        ('callback_physical_park_proof_preparations',1::bigint,'6a4029c9de801bc88c3659c1c6d63219e8e55dc2d4d1fae6a5cec8ebfb05e5df'),
        ('callback_physical_connected_enrollments',1::bigint,'191c6e2f7976ba44e71b68cbeabefbfc901b998983e2a6d34bedbd5311ada361'),
        ('callback_connected_broker_workers',1::bigint,'b1e3ba5e276ece58c0624759e3ab23ac0f19328bc69359dfd6ae656a90ed0f3b'),
        ('callback_physical_end_pilot_workers',1::bigint,'5788771a7c913a4b41accf75ec7e50fbb7cd3a909d0cf0bdeccff7a17be104da'),
        ('callback_physical_pickup_registry',4::bigint,'a14b42a475cee0287eeb1e81aea373a132bfe5a851417469f4a82c4aa27d2c4a'),
        ('callback_physical_terminal_pilot_registry',2::bigint,'718e37609484efe4a906cf030edf30002e9c567d6fa70a38cf7171cc516a694c'),
        ('callback_physical_park_proofs',1::bigint,'528d565b596dd4eff78f5f9df0e7371ffe974ddb7ed681b6b6c18fde69b9f5a5'),
        ('callback_physical_park_proof_sequences',2::bigint,'c31302fcb2f158674aff809cfc98d2504bc3c788ddf70d4a5e900f80816f0839'),
        ('callback_physical_bridge_grants',1::bigint,'255e22091a3f6f77ef4d1ce962cbc34c004aa05cc04c584b92d90427e806b399'),
        ('callback_physical_pickup_evidence',1::bigint,'864e33d2ad321a5cb7abb97874a153bbf82a07e0cd4d20b5166110135873d6bc')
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
    WHERE (p.station_generation,p.request_id,p.prepared_at)=('73117f24-7bc7-482e-9bd8-6c0d067d999a',
        '50404ddd-d9dd-4e15-9089-beaa85bbdbc8','2026-12-14 01:08:30.290167+00')
      AND o.plan_digest=decode('36c8ea9d8a172855dfece62141b2ae10686304cbd2883f726f7d328e52077436','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.binding,r.queue_id,r.agent_id,r.state)=
        ('76137a8e-9846-420c-b642-3566c869de94','1393f728-bcb6-4af2-8eb5-f0801a0f8f80',2,
         'ffe77a52-0b57-40fd-8b82-0d42a6d8ddfc','aa7c16e8-735b-48fe-a930-be7c8b1dfc49',
         'e750e9ab-69bd-4b97-b1bb-fba78b4327e1','expired')
      AND (t.state,t.revision)=('callback_waiting',4) AND t.assigned_agent_id IS NULL AND NOT ag.available
      AND (v.runtime_id,v.switch_core,v.adapter_boot,z.voice_pod)=
        (s.runtime,'851d7c6b-801e-4396-ae3e-cb81e7048fc2','c2e7553f-79f5-4bb3-b81e-d4ae0067612a','a74384d5-c1a2-46c1-86ab-202b3bd889bd')
      AND (m.promoted_at,x.prepared_at,a.armed_at)=
        ('2026-12-14 01:08:30.537751+00','2026-12-14 01:08:36.657496+00','2026-12-14 01:08:36.92061+00')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND x.deadline=r.deadline AND a.deadline=r.deadline
      AND x.witness_report_until=r.deadline AND a.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (l.browser_request_id,l.browser_revision,e.epoch)=('6da1f236-7451-45ed-976b-9775e80279c5',3,1)
      AND x.bound_epoch=e.epoch AND l.bound_epoch=e.epoch
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND (l.checkout_at,l.answer_at,l.ready_at,l.ready_until)=('2026-12-14 01:08:39.835888+00',
          '2026-12-14 01:08:40.737213+00','2026-12-14 01:08:41.494513+00','2026-12-14 01:08:46.494513+00')
      AND (l.lease_digest,l.answer_digest,l.claim_proof_digest)=(
          decode('9dc024f3de05ca00a6b92fc41b03b5d2a1e816c9221b4a42a50ae189ec43d824','hex'),
          decode('21f00e5e6bfbddee487017bfce953df63cbe3a37acae33587444da6e410c7916','hex'),
          decode('d0662092f267ef7d153eb4c7813ee4993158e143689b46e82f7d4eeccf8f7dda','hex'))
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('9626ed4c-b769-4a78-a1a5-826f11d71f4f','9530e368-84ba-4222-a1ab-8369f71c784f',
           '3cc8c60a-4ee7-4b38-820f-17f403a0eeab','2026-12-14 01:08:37.245499+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('99b52b4f447efece4264dadab8d87d68c430b18861c18bddbeb314ae7b0cfe5c','hex')
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND NOT ep.enabled AND NOT cp.enabled
      AND i.request_id=x.native_request_id AND i.claimed_at='2026-12-14 01:08:42.491694+00'
      AND i.token_digest=decode('db2e275521f6a6cf476b568439da99896318c86595f73cff67a8520c9b8d4779','hex')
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
    AND EXISTS (
        SELECT FROM scope s JOIN v2_voice.callback_physical_bridge_grants b
            ON (b.tenant_id,b.attempt_id,b.runtime_id)=(s.tenant,s.attempt,s.runtime)
        JOIN v2_voice.callback_physical_pickup_evidence x
            ON (x.tenant_id,x.attempt_id,x.grant_id,x.switch_core)=(b.tenant_id,b.attempt_id,b.grant_id,b.switch_core)
        WHERE (b.grant_id,b.request_id,b.proof_digest,b.granted_at,b.execute_until)=(
            'eb1dabbc-678d-4c12-8024-17267d36cf4d','17b77fa8-4edb-439c-9508-f55246473c84',
            decode('e109d253f2460f673474edfc854e0751037f78e5383fa14875d460e3b9c92b89','hex'),
            '2026-12-14 01:08:45.443456+00','2026-12-14 01:08:45.848822+00')
          AND (x.kind,x.bridge_sequence,x.commit_at,x.recorded_at,octet_length(x.canonical_body))=(
              'native_bridge',650,'2026-12-14 01:08:45.535733+00','2026-12-14 01:08:45.756263+00',843)
          AND x.digest=sha256(x.canonical_body)
          AND x.digest=decode('5559deb81f59042fc85e6d91d5e4172b0533ebe305282c73bc8df8078eb6ae41','hex'))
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
