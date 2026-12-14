BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '3s';
SET LOCAL TIME ZONE 'UTC';
WITH scope AS (
    SELECT :'tenant'::uuid AS tenant, :'binding'::uuid AS binding, :'interaction'::uuid AS interaction,
        :'attempt'::uuid AS attempt, :'voice_pod'::uuid AS voice_pod, :'voice_core'::uuid AS voice_core,
        :'completion'::uuid AS completion, :'next_work'::uuid AS next_work
), reserved AS (
    SELECT r.*, q.station_generation, a.runtime_id, u.switch_core, u.adapter_boot, u.enabled AS authority_enabled
    FROM scope s JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.binding)=(s.tenant,s.attempt,s.interaction,s.binding)
    JOIN v2_voice.callback_enrollment_qa_receipts q USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,attempt_id,station_generation)
    JOIN v2_voice.callback_local_station_operator_plans p USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority u USING (tenant_id,station_generation)
    JOIN v2_voice.callback_local_station_native_arms a USING (tenant_id,station_generation,attempt_id)
    WHERE (u.voice_pod,u.switch_core,u.binding)=(s.voice_pod,s.voice_core,s.binding)
      AND (q.deadline,m.deadline,a.deadline,m.runtime_id)=(r.deadline,r.deadline,r.deadline,a.runtime_id)
      AND q.prepared_at<=m.promoted_at AND m.promoted_at<r.deadline
      AND (NOT :'strict_ready'::boolean OR EXISTS (
          SELECT FROM v2_voice.callback_browser_station_links l
          WHERE (l.tenant_id,l.attempt_id,l.runtime_id)=(r.tenant_id,r.attempt_id,a.runtime_id)
            AND a.armed_at<=l.checkout_at AND l.checkout_at<=l.answer_at AND l.answer_at<=l.ready_at
            AND l.ready_at<l.ready_until AND l.ready_until<r.deadline))
), park AS (
    SELECT k.*, e.issued_at AS eligibility_at, e.expires_at AS eligibility_expires,
        g.granted_at AS custody_at, g.execute_until AS custody_until, p.recipient_leg,
        p.native_sent_us, p.kernel_rx_ns, p.native_commit_us, p.answer_sequence,p.answer_raw_at,
        p.park_sequence AS recipient_park_sequence, p.park_raw_at AS recipient_park_at, p.recorded_at AS recipient_park_recorded,
        p.digest AS recipient_park_digest, p.anchor_digest
    FROM reserved r JOIN v2_voice.callback_station_park_checkpoints k USING (tenant_id,attempt_id,switch_core)
    JOIN v2_voice.callback_recipient_eligibilities e USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_custody_attestations a USING (tenant_id,attempt_id,eligibility_id)
    JOIN v2_voice.callback_custody_execution_grants g USING (tenant_id,attempt_id,eligibility_id,switch_core,runtime_id)
    JOIN v2_voice.callback_physical_park_proofs p USING (tenant_id,attempt_id,switch_core)
    WHERE k.digest=e.park_digest AND k.digest=a.park_digest AND a.digest=g.custody_digest AND a.digest=p.anchor_digest
      AND (k.station_leg,k.station_leg,g.recipient_leg,k.sequence,k.raw_at,k.commit_at)=
          (g.station_leg,p.station_leg,p.recipient_leg,a.park_sequence,a.park_raw_at,a.park_commit_at)
      AND k.recorded_at<=e.issued_at AND e.issued_at<=g.granted_at AND g.granted_at<e.expires_at
      AND g.original_deadline=r.deadline AND g.granted_at<g.execute_until AND g.execute_until<=r.deadline
      AND extract(epoch FROM g.granted_at)*1000000<=p.native_sent_us AND p.native_sent_us<=p.kernel_rx_ns/1000
      AND p.kernel_rx_ns/1000<=p.native_commit_us AND e.issued_at<=least(p.answer_raw_at,p.park_raw_at)
      AND greatest(k.raw_at,k.commit_at)<least(p.answer_raw_at,p.park_raw_at)
      AND k.sequence<p.answer_sequence AND p.answer_sequence<p.park_sequence AND p.answer_raw_at<=p.park_raw_at
      AND (SELECT count(*) FROM v2_voice.callback_physical_park_proof_sequences z
          WHERE (z.tenant_id,z.attempt_id,z.switch_core)=(r.tenant_id,r.attempt_id,r.switch_core)
            AND z.sequence IN (p.answer_sequence,p.park_sequence))=2
), pickup AS (
    SELECT p.*, g.runtime_id, g.switch_core, g.adapter_boot, g.station_leg, g.recipient_leg,
        n.recorded_at AS native_recorded, st.recorded_at AS station_recorded, re.recorded_at AS recipient_recorded,
        (convert_from(st.canonical_body,'UTF8')::jsonb->>'packets')::integer AS station_packets,
        (convert_from(re.canonical_body,'UTF8')::jsonb->>'packets')::integer AS recipient_packets
    FROM reserved r JOIN park k USING (tenant_id,attempt_id,switch_core)
    JOIN v2_voice.callback_physical_bridge_grants g USING (tenant_id,attempt_id,switch_core,runtime_id,adapter_boot)
    JOIN v2_voice.callback_physical_pickups p USING (tenant_id,attempt_id,grant_id)
    JOIN v2_voice.callback_physical_pickup_evidence n ON (n.tenant_id,n.attempt_id,n.grant_id,n.switch_core,n.bridge_sequence,n.commit_at,n.kind,n.digest)=
        (p.tenant_id,p.attempt_id,p.grant_id,g.switch_core,p.bridge_sequence,p.commit_at,'native_bridge',p.native_digest)
    JOIN v2_voice.callback_physical_pickup_evidence st ON (st.tenant_id,st.attempt_id,st.grant_id,st.switch_core,st.bridge_sequence,st.commit_at,st.kind,st.digest)=
        (p.tenant_id,p.attempt_id,p.grant_id,g.switch_core,p.bridge_sequence,p.commit_at,'station_media',p.station_digest)
    JOIN v2_voice.callback_physical_pickup_evidence re ON (re.tenant_id,re.attempt_id,re.grant_id,re.switch_core,re.bridge_sequence,re.commit_at,re.kind,re.digest)=
        (p.tenant_id,p.attempt_id,p.grant_id,g.switch_core,p.bridge_sequence,p.commit_at,'recipient_media',p.recipient_digest)
    WHERE (g.station_leg,g.recipient_leg,g.anchor_digest,g.proof_digest,g.original_deadline)=
          (k.station_leg,k.recipient_leg,k.anchor_digest,k.recipient_park_digest,r.deadline)
      AND k.recipient_park_sequence<p.bridge_sequence AND k.recipient_park_recorded<=g.granted_at
      AND g.granted_at<=p.commit_at AND p.commit_at<g.execute_until
      AND greatest(n.recorded_at,st.recorded_at,re.recorded_at)<=p.projected_at
      AND p.projected_at<least(r.deadline,p.commit_at+interval '2 seconds')
      AND p.interaction_id=r.interaction_id AND p.revision=r.offer_revision+2
      AND (convert_from(st.canonical_body,'UTF8')::jsonb->>'packets')::integer BETWEEN 12 AND 256
      AND (convert_from(re.canonical_body,'UTF8')::jsonb->>'packets')::integer BETWEEN 12 AND 256
), ending AS (
    SELECT e.*, h.claimed_at, l.minted_at, b.acknowledged_at, b.recorded_at AS broker_recorded_at
    FROM reserved r JOIN pickup p USING (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot)
    JOIN v2_voice.callback_physical_connected_leases l USING (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot)
    JOIN v2_voice.callback_connected_broker_claims bc USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_connected_broker_confirmations b USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_physical_end_pilot_intents e USING (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot)
    JOIN v2_voice.callback_physical_end_pilot_claims h ON (h.tenant_id,h.attempt_id,h.request_id)=(e.tenant_id,e.attempt_id,e.request_id)
    WHERE (l.physical_grant_id,l.pickup_event_id,l.pickup_revision,l.bridge_sequence,l.bridge_commit_at)=(p.grant_id,p.event_id,p.revision,p.bridge_sequence,p.commit_at)
      AND (e.bridge_grant_id,e.interaction_id,e.pickup_revision,e.agent_id,e.station_leg,e.recipient_leg,e.bridge_sequence,e.bridge_commit_at)=
          (p.grant_id,p.interaction_id,p.revision,r.agent_id,p.station_leg,p.recipient_leg,p.bridge_sequence,p.commit_at)
      AND (l.station_leg,l.recipient_leg,l.agent_id,l.session_hash,l.browser_epoch)=(e.station_leg,e.recipient_leg,e.agent_id,e.session_hash,e.bound_epoch)
      AND (l.lease_id,l.scope_digest,l.setup_until,l.connected_until)=
          (e.connected_lease_id,e.connected_scope_digest,e.setup_until,e.connected_until)
      AND p.projected_at<=l.minted_at AND l.minted_at<=bc.claimed_at AND bc.claimed_at<=b.acknowledged_at
      AND b.acknowledged_at<=b.recorded_at AND b.recorded_at<l.setup_until AND l.setup_until<=e.requested_at
      AND e.requested_at<=h.claimed_at
      AND h.claimed_at<e.deadline AND e.deadline<=l.connected_until
), terminal AS (
    SELECT t.* FROM reserved r JOIN pickup p USING (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot)
    JOIN ending e USING (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot)
    JOIN v2_voice.callback_physical_terminal_pilot_receipts t USING (tenant_id,attempt_id,runtime_id,switch_core)
    WHERE (t.bridge_grant_id,t.station_leg,t.recipient_leg,t.bridge_sequence,t.bridge_commit_at,t.pickup_event_id,t.pickup_revision)=
          (p.grant_id,e.station_leg,e.recipient_leg,p.bridge_sequence,p.commit_at,p.event_id,p.revision)
      AND t.station_sequence<>t.recipient_sequence AND t.station_digest<>t.recipient_digest
      AND least(t.station_raw_at,t.recipient_raw_at)>=p.commit_at
      AND greatest(t.station_observed_at,t.recipient_observed_at)<t.capture_until
      AND t.capture_until=r.deadline+interval '20 seconds'
      AND (SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_sequences x
          WHERE (x.tenant_id,x.attempt_id,x.switch_core)=(t.tenant_id,t.attempt_id,t.switch_core)
          AND (x.leg,x.native_sequence) IN ((t.station_leg,t.station_sequence),(t.recipient_leg,t.recipient_sequence)))=2
), finished AS (
    SELECT c.*, w.projected_at AS wrap_projected_at, w.occurred_at AS wrap_occurred_at,
        a.idle_since, a.available, s.next_work,
        (SELECT count(*) FROM v2_routing.interactions o WHERE (o.tenant_id,o.assigned_agent_id)=(r.tenant_id,r.agent_id)
         AND o.state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up')
         AND o.id<>s.next_work) AS unrelated_open_capacity
    FROM reserved r JOIN scope s ON s.tenant=r.tenant_id AND s.attempt=r.attempt_id
    JOIN pickup p USING (tenant_id,attempt_id)
    JOIN terminal t USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_physical_terminal_pilot_wraps w USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_physical_completions c USING (tenant_id,attempt_id)
    JOIN v2_routing.completion_receipts q ON (q.tenant_id,q.request_id,q.interaction_id,q.agent_id)=
        (c.tenant_id,c.request_id,c.interaction_id,c.agent_id)
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(c.tenant_id,c.interaction_id,c.queue_id,c.agent_id)
    JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(c.tenant_id,c.agent_id)
    WHERE (c.interaction_id,c.queue_id,c.agent_id)=(r.interaction_id,r.queue_id,r.agent_id)
      AND (s.completion='00000000-0000-0000-0000-000000000000'::uuid OR c.request_id=s.completion)
      AND (c.receipt_digest,w.receipt_digest,c.pickup_event_id,c.wrap_event_id)=(t.digest,t.digest,p.event_id,w.event_id)
      AND (w.interaction_id,w.agent_id,w.revision,q.from_revision,c.wrap_revision,c.completed_revision)=
          (c.interaction_id,c.agent_id,p.revision+1,w.revision,w.revision,w.revision+1)
      AND (i.work_kind,i.state,i.revision,r.state)=('callback','callback_completed',c.completed_revision,'completed')
      AND t.recorded_at<=w.projected_at AND w.projected_at<=c.completed_at
      AND EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id)=
          (p.tenant_id,p.event_id,p.interaction_id,p.revision,'interaction.callback_bridged',c.agent_id))
      AND EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)=
          (w.tenant_id,w.event_id,w.interaction_id,w.revision,'interaction.callback_wrap_up',w.agent_id,w.occurred_at))
      AND EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)=
          (c.tenant_id,c.event_id,c.interaction_id,c.completed_revision,'interaction.callback_completed',c.agent_id,c.completed_at))
      AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id)=(c.tenant_id,c.interaction_id)
          AND o.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed'))=3
      AND (s.next_work='00000000-0000-0000-0000-000000000000'::uuid OR EXISTS (SELECT FROM v2_routing.interactions n
          WHERE (n.tenant_id,n.id,n.assigned_agent_id)=(c.tenant_id,s.next_work,c.agent_id)
          AND n.id<>c.interaction_id AND n.work_kind='standard' AND n.state='offered'))
), sealed AS (
    SELECT count(*) AS roles FROM pg_authid r WHERE r.rolname IN ('v2_callback_browser_link_runtime',
        'v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_park_witness',
        'v2_callback_recipient_eligibility','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer')
      AND NOT (r.rolcanlogin OR r.rolinherit OR r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
      AND r.rolpassword IS NULL AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE r.oid IN (m.roleid,m.member))
      AND NOT EXISTS (SELECT FROM pg_stat_activity c WHERE c.usename=r.rolname)
), retired AS (
    SELECT count(*) AS matched FROM v2_voice.callback_enrollment_qa_receipts p
    JOIN v2_voice.callback_local_station_operator_plans o USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    WHERE p.tenant_id='f5bbc6f9-e004-477e-8953-0788632f00cc' AND r.state='expired' AND p.deadline=r.deadline
      AND a.not_after<=r.deadline AND r.deadline<clock_timestamp() AND NOT a.enabled
      AND (SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts x WHERE x.tenant_id=p.tenant_id)=1
      AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions x WHERE x.tenant_id=p.tenant_id)
      AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms x WHERE x.tenant_id=p.tenant_id)
), retired_second AS (
    SELECT count(*) AS matched FROM v2_voice.callback_enrollment_qa_receipts p
    JOIN v2_voice.callback_local_station_operator_plans o USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs e USING (tenant_id)
    WHERE (p.tenant_id,p.attempt_id,p.station_generation)=('bbbf2e8f-fdf9-452b-9be5-f7c761376812',
        '7f88e6ea-2958-49ab-af78-5ac4d1217a83','f885106c-afa3-4781-9541-8502d91cf672')
      AND encode(o.plan_digest,'hex')='3504a17a4611e3afcc7a1ae70ee8ac9cbfe9e8c0e19c99d14dcf45841d3c626e'
      AND r.state='expired' AND r.deadline='2026-12-13 20:02:49.199039+00' AND p.deadline=r.deadline AND m.deadline=r.deadline
      AND m.promoted_at='2026-12-13 20:02:28.002974+00' AND v.drained_at='2026-12-13 20:11:40.636748+00'
      AND v.retired_at=v.drained_at AND NOT a.enabled AND NOT i.enabled AND NOT l.enabled AND e.epoch=0
      AND l.browser_request_id IS NULL AND l.bound_epoch IS NULL AND i.claimed_at IS NULL
      AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms x WHERE (x.tenant_id,x.attempt_id)=(m.tenant_id,m.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims x WHERE (x.tenant_id,x.attempt_id)=(m.tenant_id,m.attempt_id))
), retired_third AS (
    SELECT count(*) AS matched FROM v2_voice.callback_enrollment_qa_receipts p
    JOIN v2_voice.callback_local_station_operator_plans o USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs e USING (tenant_id)
    JOIN v2_voice.callback_local_station_native_arms h USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
    WHERE (p.tenant_id,p.attempt_id,p.station_generation)=('8bf73100-da1c-4427-9864-1129c14bb619',
        '458b185a-a83a-4c9c-b51a-83292620eabb','a728a7f2-bf2e-44ee-86dc-df080d2536f3')
      AND encode(o.plan_digest,'hex')='ab94cd9a486482986d569fd194ee844265fecafd56ad61b478a1ae5f4465ac24'
      AND r.state='expired' AND r.deadline='2026-12-13 20:25:16.882918+00' AND p.deadline=r.deadline AND m.deadline=r.deadline
      AND m.promoted_at='2026-12-13 20:24:53.915893+00' AND v.drained_at='2026-12-13 20:33:26.782418+00'
      AND h.armed_at='2026-12-13 20:24:59.175229+00' AND x.prepared_at='2026-12-13 20:24:59.025501+00'
      AND r.deadline=h.deadline AND h.witness_report_until=x.witness_report_until AND h.deadline=x.deadline
      AND v.retired_at=v.drained_at AND NOT a.enabled AND NOT i.enabled AND NOT l.enabled AND e.epoch=1 AND l.bound_epoch=1
      AND l.browser_request_id='fa53b1cb-f6b5-44c3-bd25-a80b8ef89028' AND l.browser_request_id=x.browser_request_id
      AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL AND i.claimed_at IS NULL
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
), retired_fourth AS (
    SELECT count(*) AS matched FROM v2_voice.callback_enrollment_qa_receipts p
    JOIN v2_voice.callback_local_station_operator_plans o USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs e USING (tenant_id)
    JOIN v2_voice.callback_local_station_native_arms h USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_recipient_eligibility_preparations pe USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_custody_preparations pc USING (tenant_id,attempt_id,runtime_id)
    WHERE (p.tenant_id,p.attempt_id,p.station_generation)=('67349c79-87c7-431d-bf04-d27844c603d7',
        '4e0f538e-f479-4b40-81e5-98b5f1cc686c','18122985-b95e-4de6-9344-5a8a61f8452b')
      AND encode(o.plan_digest,'hex')='02ab2ebe05e7ead423703cd5d1b7e8b3780b6c2f26b5e1c3d0a6c3e83c2c9220'
      AND r.state='expired' AND r.deadline='2026-12-13 20:41:47.827062+00' AND p.deadline=r.deadline AND m.deadline=r.deadline
      AND m.promoted_at='2026-12-13 20:41:25.944640+00' AND v.drained_at='2026-12-13 20:54:29.884913+00'
      AND h.armed_at='2026-12-13 20:41:34.406145+00' AND x.prepared_at='2026-12-13 20:41:34.201263+00'
      AND r.deadline=h.deadline AND h.witness_report_until=x.witness_report_until AND h.deadline=x.deadline
      AND v.retired_at=v.drained_at AND NOT a.enabled AND NOT i.enabled AND NOT l.enabled AND e.epoch=1 AND l.bound_epoch=1
      AND l.browser_request_id='a2e64fd6-c8c8-46a8-8481-0583f51e9df7' AND l.browser_request_id=x.browser_request_id
      AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL AND i.claimed_at IS NULL
      AND NOT pe.enabled AND NOT pc.enabled AND encode(pc.plan_digest,'hex')='9de0f51256c7262f95532adff31ff9055d117e5f3d203eb5070683617b4f4f07'
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
), retired_fifth AS (
    SELECT count(*) AS matched FROM v2_voice.callback_enrollment_qa_receipts p
    JOIN v2_voice.callback_local_station_operator_plans o USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs e USING (tenant_id)
    JOIN v2_voice.callback_local_station_native_arms h USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_recipient_eligibility_preparations pe USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_custody_preparations pc USING (tenant_id,attempt_id,runtime_id)
    WHERE (p.tenant_id,p.attempt_id,p.station_generation,p.request_id,r.interaction_id)=('f917bb00-4b49-41b2-9547-d00e0c2d394f',
        'd27f29c1-d453-49c3-85d5-bddb621eddae','4e213c54-6db3-4cd9-bcda-04e1d91626c1',
        'b4eb32e0-fbec-4acf-b027-a38e7bf321b4','8330b5be-a113-4fae-be49-21ed4cdee5e4')
      AND o.plan_digest=decode('0602f2b8c7a67c4f93d8284c4d2145ab67f1d5b88185b3e83be01793d7fc30d5','hex')
      AND r.state='expired' AND r.deadline='2026-12-13 21:02:12.579656+00' AND r.deadline<clock_timestamp()
      AND p.deadline=r.deadline AND m.deadline=r.deadline AND h.deadline=r.deadline AND x.deadline=r.deadline
      AND h.witness_report_until=r.deadline AND x.witness_report_until=r.deadline
      AND (p.prepared_at,m.promoted_at,x.prepared_at,h.armed_at)=('2026-12-13 21:01:51.535305+00',
          '2026-12-13 21:01:51.903236+00','2026-12-13 21:02:00.700010+00','2026-12-13 21:02:00.872165+00')
      AND v.retired_at='2026-12-13 21:10:30.409482+00' AND v.drained_at=v.retired_at
      AND NOT a.enabled AND NOT x.enabled AND NOT i.enabled AND NOT l.enabled AND i.claimed_at IS NULL
      AND e.epoch=1 AND l.bound_epoch=e.epoch AND x.bound_epoch=e.epoch
      AND (l.browser_request_id,l.browser_revision)=('7b564180-1127-4b63-bbe0-c7a89e951468',3)
      AND (x.browser_request_id,x.browser_revision)=(l.browser_request_id,l.browser_revision)
      AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL
      AND (pe.challenge,pe.recipient_id,pe.request_id,pe.not_before,pe.not_after)=
          ('88c8acf4-d7f6-41da-bea1-7a110c4822cc','6c29dc3a-014b-4335-a410-eb9d26f68844',
           'a853876e-4216-4fa1-a0fe-a3b2a7efa6a2','2026-12-13 21:02:01.092872+00',r.deadline)
      AND (pc.challenge,pc.recipient_id,pc.request_id,pc.not_before,pc.not_after)=
          (pe.challenge,pe.recipient_id,pe.request_id,pe.not_before,pe.not_after)
      AND NOT pe.enabled AND NOT pc.enabled AND pc.proof_source='physical-admission-v1'
      AND pc.plan_digest=decode('c25a5bb4d895ad07715fb82dd29c4291e26407df6e02913b979d91b23dcbdf9f','hex')
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
)
SELECT json_build_object('reservation',(SELECT row_to_json(x) FROM (SELECT deadline,authority_enabled FROM reserved) x),
    'park',(SELECT row_to_json(x) FROM (SELECT raw_at AS station_raw_at,commit_at AS station_commit_at,recorded_at AS station_recorded_at,
        eligibility_at,custody_at,custody_until,native_sent_us,kernel_rx_ns,native_commit_us,answer_raw_at,recipient_park_at,recipient_park_recorded FROM park) x),
    'pickup',(SELECT row_to_json(x) FROM (SELECT commit_at,projected_at,native_recorded,station_recorded,recipient_recorded,
        station_packets,recipient_packets,event_id,revision FROM pickup) x),
    'end',(SELECT row_to_json(x) FROM (SELECT request_id,requested_at,claimed_at,deadline,minted_at,acknowledged_at,
        broker_recorded_at,setup_until,connected_until FROM ending) x),
    'terminal',(SELECT row_to_json(x) FROM (SELECT station_leg,recipient_leg,station_sequence,recipient_sequence,station_raw_at,recipient_raw_at,
        station_observed_at,recipient_observed_at,capture_until,recorded_at,encode(digest,'hex') AS digest FROM terminal) x),
    'completion',(SELECT row_to_json(x) FROM (SELECT request_id,wrap_event_id,wrap_revision,wrap_projected_at,wrap_occurred_at,
        event_id,completed_revision,completed_at,idle_since,available,next_work,unrelated_open_capacity FROM finished) x),
    'sealed_roles',(SELECT roles FROM sealed),'retired_original_attempts',(SELECT matched FROM retired),
    'retired_second_attempts',(SELECT matched FROM retired_second),'retired_third_attempts',(SELECT matched FROM retired_third),
    'retired_fourth_attempts',(SELECT matched FROM retired_fourth),'retired_fifth_attempts',(SELECT matched FROM retired_fifth));
ROLLBACK;
