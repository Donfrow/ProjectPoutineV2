BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='5s';
SELECT set_config('app.escrow_qa_tenant',:'tenant',true),
    set_config('app.escrow_qa_generation',:'generation',true),
    set_config('app.escrow_qa_attempt',:'attempt',true),
    set_config('app.escrow_qa_mode',:'mode',true),
    set_config('app.escrow_qa_system',:'scratch_system',true) \gset
DO $test$
DECLARE
    tenant uuid := current_setting('app.escrow_qa_tenant')::uuid;
    generation uuid := current_setting('app.escrow_qa_generation')::uuid;
    attempt uuid := current_setting('app.escrow_qa_attempt')::uuid;
    mode text := current_setting('app.escrow_qa_mode');
    before text;
BEGIN
    IF current_user<>'v2_bootstrap' OR SESSION_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR NOT EXISTS (SELECT FROM pg_control_system() WHERE system_identifier::text<>'7714077369538420775'
            AND system_identifier::text=current_setting('app.escrow_qa_system')) THEN
        RAISE EXCEPTION 'escrow proof requires the exact independent fixture';
    END IF;
    IF has_function_privilege('v2_routing','v2_voice.prepare_local_callback_station_native_escrow(uuid,uuid,uuid)','EXECUTE')
        OR has_function_privilege('v2_callback_enrollment_executor_local','v2_voice.prepare_local_callback_station_native_escrow(uuid,uuid,uuid)','EXECUTE')
        OR has_function_privilege('v2_callback_browser_link_control','v2_voice.prepare_local_callback_station_native_escrow(uuid,uuid,uuid)','EXECUTE')
        OR has_table_privilege('v2_routing','v2_voice.callback_local_station_native_escrows','SELECT,INSERT,UPDATE,DELETE')
        OR has_table_privilege('v2_callback_station_service_executor','v2_voice.callback_local_station_native_escrows','SELECT,INSERT,UPDATE,DELETE') THEN
        RAISE EXCEPTION 'escrow authority reached an ordinary actor';
    END IF;
    SELECT to_jsonb(l)::text INTO before FROM v2_voice.callback_browser_station_links l WHERE (l.tenant_id,l.attempt_id)=(tenant,attempt);
    IF v2_voice.prepare_local_callback_station_native_escrow(tenant,gen_random_uuid(),attempt) IS NOT NULL
        OR v2_voice.prepare_local_callback_station_native_escrow(gen_random_uuid(),generation,attempt) IS NOT NULL
        OR v2_voice.prepare_local_callback_station_native_escrow(tenant,generation,gen_random_uuid()) IS NOT NULL THEN
        RAISE EXCEPTION 'escrow accepted an altered selector';
    END IF;
    CASE mode
    WHEN 'unbound' THEN
        IF v2_voice.prepare_local_callback_station_native_escrow(tenant,generation,attempt) IS NOT NULL
            OR EXISTS (SELECT FROM v2_voice.callback_local_station_native_escrows) THEN
            RAISE EXCEPTION 'escrow accepted an unbound promotion';
        END IF;
    WHEN 'bound' THEN
        BEGIN
            UPDATE v2_voice.callback_enrollment_qa_authority a SET enabled=false WHERE a.tenant_id=tenant;
            IF NOT FOUND OR v2_voice.prepare_local_callback_station_native_escrow(tenant,generation,attempt) IS NOT NULL THEN
                RAISE EXCEPTION 'revoked authority allowed a first escrow preparation';
            END IF;
            RAISE SQLSTATE 'P1041';
        EXCEPTION WHEN SQLSTATE 'P1041' THEN NULL;
        END;
        BEGIN
            UPDATE v2_voice.callback_reservations r SET state='cancelled' WHERE (r.tenant_id,r.attempt_id)=(tenant,attempt);
            IF NOT FOUND OR v2_voice.prepare_local_callback_station_native_escrow(tenant,generation,attempt) IS NOT NULL THEN
                RAISE EXCEPTION 'cancelled reservation allowed a first escrow preparation';
            END IF;
            RAISE SQLSTATE 'P1041';
        EXCEPTION WHEN SQLSTATE 'P1041' THEN NULL;
        END;
        IF v2_voice.prepare_local_callback_station_native_escrow(tenant,generation,attempt) IS DISTINCT FROM 'prepared' THEN
            RAISE EXCEPTION 'committed Browser bind did not prepare escrow';
        END IF;
        IF NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_escrows h
            JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id,runtime_id)
            JOIN v2_voice.callback_enrollment_qa_source_plans p USING (tenant_id,station_generation,runtime_id)
            JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
            JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
            WHERE (h.tenant_id,h.station_generation,h.attempt_id)=(tenant,generation,attempt) AND NOT h.enabled
                AND (h.native_request_id,h.browser_request_id,h.bound_epoch,h.browser_revision,h.deadline,h.witness_report_until)
                   =(p.native_request_id,l.browser_request_id,l.bound_epoch,l.browser_revision,m.deadline,least(a.not_after,p.not_after))) THEN
            RAISE EXCEPTION 'escrow did not retain exact immutable canonical scope';
        END IF;
        BEGIN
            UPDATE v2_voice.callback_local_station_native_escrows SET enabled=true;
            RAISE EXCEPTION 'escrow could be armed directly';
        EXCEPTION WHEN check_violation THEN NULL;
        END;
        BEGIN
            DELETE FROM v2_voice.callback_local_station_native_escrows;
            RAISE EXCEPTION 'escrow could be deleted directly';
        EXCEPTION WHEN check_violation THEN NULL;
        END;
    WHEN 'revoked' THEN
        IF v2_voice.prepare_local_callback_station_native_escrow(tenant,generation,attempt) IS DISTINCT FROM 'replayed'
            OR NOT EXISTS (SELECT FROM v2_voice.callback_browser_station_links l
                WHERE (l.tenant_id,l.attempt_id)=(tenant,attempt) AND NOT l.enabled)
            OR (SELECT count(*) FROM v2_voice.callback_local_station_native_escrows)<>1 THEN
            RAISE EXCEPTION 'escrow historical replay after revocation was not inert';
        END IF;
    ELSE
        RAISE EXCEPTION 'unknown escrow fixture mode';
    END CASE;
    IF before IS DISTINCT FROM (SELECT to_jsonb(l)::text FROM v2_voice.callback_browser_station_links l
        WHERE (l.tenant_id,l.attempt_id)=(tenant,attempt)) OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims) THEN
        RAISE EXCEPTION 'escrow modified native authority or the sealed Browser link';
    END IF;
END;
$test$;
COMMIT;
SELECT 'NATIVE_ESCROW '||:'mode';
