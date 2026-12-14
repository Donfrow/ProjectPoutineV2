WITH scope AS (
    SELECT '7b6416af-d990-4052-a2c2-e1312a18bcad'::uuid AS tenant,
           'f84b001b-1e64-4ab3-8783-0c1175e4b218'::uuid AS attempt,
           '8e01c5b2-db34-4228-98b7-275f8c3586d4'::uuid AS runtime,
           '2026-12-14 02:27:06.034943+00'::timestamptz AS deadline,
           '2026-12-14 02:42:32.746473+00'::timestamptz AS drain_stamp,
           '2026-12-14 02:42:32.764765+00'::timestamptz AS settle_stamp
), frozen(name, rows, digest) AS (
    VALUES
        ('callback_station_park_checkpoints',1::bigint,'af85a231935bd21259fb11df19e00e0982d2707543ea37f31593bd2decc0cf0d'),
        ('callback_recipient_eligibilities',1::bigint,'fdf2b0659839cc91b1aba309dad87fd9cb64cda01125d227dec1c9371087279a'),
        ('callback_custody_attestations',1::bigint,'c74de16f1e21d001f65e1f2b4bbba53c0416296dd89449e731233a1b51a35ef8')
), immutable_rows(name, canonical) AS (
    SELECT 'callback_station_park_checkpoints',to_jsonb(c) FROM v2_voice.callback_station_park_checkpoints c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_recipient_eligibilities',to_jsonb(c) FROM v2_voice.callback_recipient_eligibilities c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
    UNION ALL
    SELECT 'callback_custody_attestations',to_jsonb(c) FROM v2_voice.callback_custody_attestations c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt)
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
    WHERE (p.station_generation,p.request_id,p.prepared_at)=('8a44d429-8271-4729-8d59-679f7a7480b9',
        '9acc2dc1-2bc3-44a4-bc24-a43c092a6d8d','2026-12-14 02:26:44.342688+00')
      AND o.plan_digest=decode('dce405206130198c9b69984f522555ade3c2cbb66d0659cbca915e8b1fab7ac0','hex')
      AND (r.interaction_id,r.request_id,r.offer_revision,r.binding,r.queue_id,r.agent_id,r.state)=
        ('b2ef859b-f584-4535-8e24-2fc5e16d2f49','e7a0e736-7348-4d2f-a0ac-b86db93f6c1f',2,
         '08f0bc49-b99c-42a0-b0a6-245a9c7eaeb4','4b9add8d-a88f-45c8-b39d-ad54d8ec568b',
         '722b48ac-1af5-44c9-a89e-b9728e642a94','expired')
      AND (t.state,t.revision)=('callback_waiting',4) AND t.assigned_agent_id IS NULL AND NOT ag.available
      AND (v.runtime_id,v.switch_core,v.adapter_boot,z.voice_pod)=
        (s.runtime,'0fedbbad-06c9-4bba-a10a-63999ec3e6ff','294989cf-88a6-43e7-819c-68581ad84f7d','7401fede-456c-4ed9-9154-bb2eef8fe1a1')
      AND (m.promoted_at,x.prepared_at,a.armed_at)=
        ('2026-12-14 02:26:44.581504+00','2026-12-14 02:26:49.19725+00','2026-12-14 02:26:49.40526+00')
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND x.deadline=r.deadline AND a.deadline=r.deadline
      AND x.witness_report_until=r.deadline AND a.witness_report_until=r.deadline AND b.deadline=r.deadline
      AND l.not_after=r.deadline AND z.not_after<=r.deadline
      AND (b.request_id,b.revision,b.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
      AND (b.request_id,b.revision)=(x.browser_request_id,x.browser_revision)
      AND (l.browser_request_id,l.browser_revision,e.epoch)=('102769e4-2911-4edd-be04-6e057b693b5c',3,1)
      AND x.bound_epoch=e.epoch AND l.bound_epoch=e.epoch
      AND (b.interaction_id,b.binding,b.queue_id,b.agent_id,b.session_hash)=
          (r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash)
      AND (l.checkout_at,l.answer_at,l.ready_at,l.ready_until)=('2026-12-14 02:26:51.210828+00',
          '2026-12-14 02:26:51.578839+00','2026-12-14 02:26:52.025584+00','2026-12-14 02:26:57.025584+00')
      AND (l.lease_digest,l.answer_digest,l.claim_proof_digest)=(
          decode('a41b33ae0b3462f22217247abb6b883e30b58d63826192567d6c725201ecf908','hex'),
          decode('efdc25a303560de445844705b2b69d42c2b618f0314ad87772fc854058c71c8a','hex'),
          decode('c9803bca87a8bd1e0cc3a2387e4df6a4018ee9dc3c23cb26254779bb11b0e89c','hex'))
      AND (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)=
          ('07336664-5df1-45c4-8980-9b8c9725b574','54128d37-5b67-46d6-90e4-236242ca05cf',
           'c95a9178-d093-41c1-bde6-045600b89d0d','2026-12-14 02:26:49.706441+00',r.deadline)
      AND (cp.challenge,cp.recipient_id,cp.request_id,cp.not_before,cp.not_after)=
          (ep.challenge,ep.recipient_id,ep.request_id,ep.not_before,ep.not_after)
      AND cp.proof_source='physical-admission-v1'
      AND cp.plan_digest=decode('1e2a28f4e8eeddb2461998539ba246e0db33df5830f1c80a713409e360b4cba5','hex')
      AND NOT z.enabled AND NOT x.enabled AND NOT l.enabled AND NOT i.enabled AND NOT ep.enabled AND NOT cp.enabled
      AND i.request_id=x.native_request_id AND i.claimed_at='2026-12-14 02:26:52.79988+00'
      AND i.token_digest=decode('4627f3cc433f4f4682987d7cfef60db74c23aab996323927f4501a34283558d1','hex')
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
        SELECT FROM scope s JOIN v2_voice.callback_station_park_checkpoints k
            ON (k.tenant_id,k.attempt_id)=(s.tenant,s.attempt)
        JOIN v2_voice.callback_recipient_eligibilities e
            ON (e.tenant_id,e.attempt_id,e.park_digest)=(k.tenant_id,k.attempt_id,k.digest)
        JOIN v2_voice.callback_custody_attestations h
            ON (h.tenant_id,h.attempt_id,h.eligibility_id,h.park_digest)=(e.tenant_id,e.attempt_id,e.eligibility_id,e.park_digest)
        WHERE (k.switch_core,k.station_leg,k.sequence,k.commit_at,k.digest)=(
            '0fedbbad-06c9-4bba-a10a-63999ec3e6ff','dab46052-bda7-40f5-9bb8-b5591c0085f8',606,
            '2026-12-14 02:26:53.989331+00',decode('dd14c434504ccdd841cbed97e463eb738c45cdad85d5008e7b438702f4d65742','hex'))
          AND (e.eligibility_id,e.recipient_id,e.issued_at,e.expires_at)=(
            '1275256b-c582-440d-a7eb-6b0cc9c120f0','54128d37-5b67-46d6-90e4-236242ca05cf',
            '2026-12-14 02:26:54.813220+00','2026-12-14 02:26:56.007669+00')
          AND (h.bound_at,h.recorded_at,h.expires_at,octet_length(h.canonical_body))=(
            '2026-12-14 02:26:54.890958+00','2026-12-14 02:26:55.250662+00','2026-12-14 02:26:55.890958+00',819)
          AND h.digest=sha256(h.canonical_body)
          AND h.digest=decode('aa30c9381fcd2ce54f92c5e83ca8c84a0eb168786e5b4fa7b53c20e70fcf8b3e','hex'))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfer_legs c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grant_preparations c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_preparations c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_connected_enrollments c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_workers c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_workers c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_registry c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_registry c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proofs c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_sequences c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence c, scope s WHERE (c.tenant_id,c.attempt_id)=(s.tenant,s.attempt))
    AND NOT EXISTS (SELECT FROM v2_routing.outbox o, scope s
        WHERE (o.tenant_id,o.interaction_id)=(s.tenant,'b2ef859b-f584-4535-8e24-2fc5e16d2f49')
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
