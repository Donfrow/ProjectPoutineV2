BEGIN READ ONLY;
SET LOCAL statement_timeout='4s';
SELECT current_database()='poutine_v2' AND SESSION_USER='v2_bootstrap'
    AND (SELECT system_identifier::text FROM pg_control_system())=:'scratch_system'
    AND :'scratch_system'<>'7714077369538420775'
    AND :'digest' ~ '^[a-f0-9]{64}$'
    AND (SELECT count(*) FROM v2_voice.callback_browser_link_epochs)=1
    AND (SELECT count(*) FROM v2_voice.callback_enrollment_qa_promotions)=1
    AND (SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts)=1
    AND (SELECT count(*) FROM v2_voice.callback_browser_intents)=1
    AND (SELECT count(*) FROM v2_voice.callback_browser_station_links)=1
    AND EXISTS (
        SELECT FROM v2_voice.callback_reservations r
        JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_enrollment_qa_promotions p USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_browser_intents i USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_browser_link_epochs epoch USING (tenant_id)
        JOIN v2_voice.callback_station_service_intents s USING (tenant_id,attempt_id)
        JOIN v2_routing.interactions work ON (work.tenant_id,work.id)=(r.tenant_id,r.interaction_id)
        WHERE (r.tenant_id,r.agent_id,r.interaction_id,r.attempt_id,r.request_id,r.deadline)=
            (:'tenant'::uuid,:'agent'::uuid,:'interaction'::uuid,:'attempt'::uuid,:'reserve_request'::uuid,:'deadline'::timestamptz)
          AND r.state='reserved' AND work.state='callback_reserved' AND work.assigned_agent_id=r.agent_id
          AND (e.agent_id,e.interaction_id,e.session_hash,e.reserved_revision,e.deadline)=
              (r.agent_id,r.interaction_id,r.session_hash,work.revision,r.deadline)
          AND e.request_id=:'prepare_request' AND p.deadline=r.deadline AND p.runtime_id=:'runtime'
          AND (i.agent_id,i.interaction_id,i.session_hash,i.revision,i.deadline)=(r.agent_id,r.interaction_id,r.session_hash,work.revision,r.deadline)
          AND i.request_id=:'browser_request' AND i.offer_digest=decode(:'digest','hex')
          AND (l.browser_request_id,l.browser_revision,l.offer_digest,l.not_after,l.runtime_id)=
              (i.request_id,i.revision,i.offer_digest,r.deadline,p.runtime_id)
          AND epoch.epoch=1 AND l.bound_epoch=epoch.epoch AND l.enabled AND s.enabled AND s.runtime_id=p.runtime_id
          AND num_nonnulls(l.checkout_at,l.answer_at,l.ready_at,s.claimed_at)=0
    )
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_claims)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts) AS exact_binding;
ROLLBACK;
