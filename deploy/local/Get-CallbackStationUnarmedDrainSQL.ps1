function Get-CallbackStationUnarmedDrainSQL([string] $PlanSQL) {
@"
    DECLARE
        unused record;
        touched integer;
    BEGIN
        WITH signed AS (SELECT $PlanSQL AS p)
        SELECT m.tenant_id,m.attempt_id,m.runtime_id,i.enabled,v.retired_at,v.drained_at
        INTO STRICT unused
        FROM signed
        JOIN v2_voice.callback_local_station_operator_plans op ON (op.tenant_id,op.station_generation,op.plan_digest)=
             ((p->>'tenant')::uuid,(p->>'generation')::uuid,sha256(convert_to(p::text,'UTF8')))
        JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
        JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation)
        JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation,attempt_id)
        JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
        JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
        JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
        JOIN v2_voice.callback_browser_link_epochs epoch USING (tenant_id)
        WHERE NOT a.enabled AND NOT l.enabled AND epoch.epoch=0 AND r.state='expired'
          AND (a.voice_pod,a.switch_core,a.adapter_boot,m.runtime_id,r.interaction_id,r.agent_id,r.request_id,r.session_hash,r.offer_revision)=
             ((p->>'voicePod')::uuid,(p->>'switchCore')::uuid,(p->>'adapterBoot')::uuid,(p->>'runtime')::uuid,
              (p->>'interaction')::uuid,(p->>'agent')::uuid,(p->>'reserveRequest')::uuid,decode(p->>'sessionFingerprint','hex'),(p->>'offerRevision')::bigint)
          AND (v.binding,v.queue_id,v.observation_id,v.switch_core,v.adapter_boot,e.request_id,i.request_id,i.token_digest,
              l.adapter_grant_id,l.leaf_fingerprint)=
             ((p->>'binding')::uuid,(p->>'queue')::uuid,(p->>'observation')::uuid,a.switch_core,a.adapter_boot,
              (p->>'prepareRequest')::uuid,(p->>'nativeRequest')::uuid,decode(p->>'tokenDigest','hex'),
              (p->>'adapterGrant')::uuid,decode(p->>'adapterLeaf','hex'))
          AND r.deadline=m.deadline AND r.deadline=e.deadline AND r.deadline=l.not_after
          AND clock_timestamp()>=greatest(r.deadline,a.not_after)
          AND i.claimed_at IS NULL AND i.evidence_version=2 AND i.claim_mode='browser'
          AND l.browser_request_id IS NULL AND l.browser_revision IS NULL AND l.offer_digest IS NULL
          AND l.bound_epoch IS NULL AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL
          AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_intents b WHERE (b.tenant_id,b.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_escrows x WHERE (x.tenant_id,x.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms h WHERE (h.tenant_id,h.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants g WHERE (g.tenant_id,g.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
        FOR UPDATE OF v,i;

        IF unused.enabled AND unused.retired_at IS NULL AND unused.drained_at IS NULL THEN
            UPDATE v2_voice.callback_station_service_intents
                SET enabled=false WHERE (tenant_id,attempt_id,runtime_id)=(unused.tenant_id,unused.attempt_id,unused.runtime_id) AND enabled;
            GET DIAGNOSTICS touched = ROW_COUNT;
            IF touched<>1 THEN RAISE EXCEPTION 'The exact unused Station intent changed'; END IF;
            UPDATE v2_voice.callback_station_runtimes SET retired_at=statement_timestamp(),drained_at=statement_timestamp()
                WHERE (tenant_id,runtime_id)=(unused.tenant_id,unused.runtime_id) AND retired_at IS NULL AND drained_at IS NULL;
            GET DIAGNOSTICS touched = ROW_COUNT;
            IF touched<>1 THEN RAISE EXCEPTION 'The exact unused Station runtime changed'; END IF;
        ELSIF unused.enabled OR unused.retired_at IS NULL OR unused.drained_at IS DISTINCT FROM unused.retired_at THEN
            RAISE EXCEPTION 'The unarmed Station recovery state is inconsistent';
        END IF;
    END;
"@
}
