BEGIN;
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL statement_timeout='5s';
SELECT set_config('app.arm_qa_system',:'scratch_system',true),set_config('app.arm_qa_tenant',:'tenant',true),
    set_config('app.arm_qa_generation',:'generation',true),set_config('app.arm_qa_attempt',:'attempt',true),
    set_config('app.arm_qa_mode',:'mode',true) \gset
DO $verify$
DECLARE
    tenant uuid := current_setting('app.arm_qa_tenant')::uuid;
    generation uuid := current_setting('app.arm_qa_generation')::uuid;
    attempt uuid := current_setting('app.arm_qa_attempt')::uuid;
    mode text := current_setting('app.arm_qa_mode');
BEGIN
    IF current_user<>'v2_bootstrap' OR SESSION_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR NOT EXISTS (SELECT FROM pg_control_system() WHERE system_identifier::text<>'7714077369538420775'
            AND system_identifier::text=current_setting('app.arm_qa_system')) THEN
        RAISE EXCEPTION 'native arm fixture requires its independent target';
    END IF;
    IF NOT v2_voice.callback_local_native_arm_sealed()
        OR has_function_privilege('v2_routing','v2_voice.arm_local_callback_station_native_escrow(uuid,uuid,uuid)','EXECUTE')
        OR has_function_privilege('v2_callback_enrollment_executor_local','v2_voice.arm_local_callback_station_native_escrow(uuid,uuid,uuid)','EXECUTE')
        OR has_function_privilege('v2_callback_browser_link_runtime','v2_voice.arm_local_callback_station_native_escrow(uuid,uuid,uuid)','EXECUTE')
        OR has_table_privilege('v2_routing','v2_voice.callback_local_station_native_arms','SELECT,INSERT,UPDATE,DELETE')
        OR has_table_privilege('v2_callback_station_service_executor','v2_voice.callback_local_station_native_arms','SELECT,INSERT,UPDATE,DELETE')
        OR v2_voice.arm_local_callback_station_native_escrow(gen_random_uuid(),generation,attempt) IS NOT NULL
        OR v2_voice.arm_local_callback_station_native_escrow(tenant,gen_random_uuid(),attempt) IS NOT NULL
        OR v2_voice.arm_local_callback_station_native_escrow(tenant,generation,gen_random_uuid()) IS NOT NULL THEN
        RAISE EXCEPTION 'native arm scope or actor fences changed';
    END IF;

    CASE mode
    WHEN 'unarmed' THEN
        BEGIN
            ALTER ROLE v2_callback_station_service_executor LOGIN;
            IF v2_voice.arm_local_callback_station_native_escrow(tenant,generation,attempt) IS NOT NULL THEN
                RAISE EXCEPTION 'opened Station role allowed first arm';
            END IF;
            RAISE SQLSTATE 'P1043';
        EXCEPTION WHEN SQLSTATE 'P1043' THEN NULL;
        END;
        BEGIN
            UPDATE v2_voice.callback_enrollment_qa_authority a SET enabled=false WHERE a.tenant_id=tenant AND a.station_generation=generation;
            IF NOT FOUND OR v2_voice.arm_local_callback_station_native_escrow(tenant,generation,attempt) IS NOT NULL THEN
                RAISE EXCEPTION 'revoked authority allowed first arm';
            END IF;
            RAISE SQLSTATE 'P1043';
        EXCEPTION WHEN SQLSTATE 'P1043' THEN NULL;
        END;
        BEGIN
            UPDATE v2_voice.callback_reservations r SET state='cancelled' WHERE (r.tenant_id,r.attempt_id)=(tenant,attempt);
            IF NOT FOUND OR v2_voice.arm_local_callback_station_native_escrow(tenant,generation,attempt) IS NOT NULL THEN
                RAISE EXCEPTION 'cancelled reservation allowed first arm';
            END IF;
            RAISE SQLSTATE 'P1043';
        EXCEPTION WHEN SQLSTATE 'P1043' THEN NULL;
        END;
        IF EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms) OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants) THEN
            RAISE EXCEPTION 'arm refusals left retained authority';
        END IF;
    WHEN 'armed','revoked' THEN
        IF v2_voice.arm_local_callback_station_native_escrow(tenant,generation,attempt) IS DISTINCT FROM 'replayed'
            OR (SELECT count(*) FROM v2_voice.callback_local_station_native_arms)<>1
            OR (SELECT count(*) FROM v2_voice.callback_station_service_grants)<>2
            OR (SELECT count(*) FROM v2_voice.callback_station_service_grants g
                JOIN v2_voice.callback_local_station_native_arms h USING (tenant_id,attempt_id,runtime_id)
                JOIN v2_voice.callback_local_station_native_escrows e USING (tenant_id,attempt_id,runtime_id,station_generation)
                JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
                WHERE (h.tenant_id,h.station_generation,h.attempt_id)=(tenant,generation,attempt) AND NOT e.enabled
                    AND a.enabled=(mode='armed') AND g.enabled=a.enabled AND g.not_before=h.armed_at
                    AND (g.role_oid,g.leaf_fingerprint,g.purpose,g.not_after) IN
                        (('v2_callback_station_service_executor'::regrole::oid,a.claim_leaf,'claim',e.deadline),
                         ('v2_callback_station_witness'::regrole::oid,a.witness_leaf,'witness',e.witness_report_until)))<>2 THEN
            RAISE EXCEPTION 'exact arm grant pair, cutoff, or inert replay changed';
        END IF;
        BEGIN
            DELETE FROM v2_voice.callback_local_station_native_arms;
            RAISE EXCEPTION 'arm receipt could be deleted';
        EXCEPTION WHEN check_violation THEN NULL;
        END;
        IF mode='armed' THEN
            BEGIN
                UPDATE v2_voice.callback_browser_station_links l SET checkout_at=clock_timestamp(),lease_digest=sha256('probe'::bytea)
                    WHERE (l.tenant_id,l.attempt_id)=(tenant,attempt);
                RAISE EXCEPTION 'grant-only arm bypassed the Browser proof fence';
            EXCEPTION WHEN check_violation THEN
                IF SQLERRM<>'callback enrollment promotion permits Browser binding only' THEN RAISE; END IF;
            END;
        END IF;
    ELSE RAISE EXCEPTION 'unknown native arm fixture mode';
    END CASE;
    IF EXISTS (SELECT FROM v2_voice.callback_station_claims)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links l WHERE (l.tenant_id,l.attempt_id)=(tenant,attempt)
            AND num_nonnulls(l.checkout_at,l.answer_at,l.ready_at)<>0) THEN
        RAISE EXCEPTION 'grant-only arm yielded native or Browser setup authority';
    END IF;
END;
$verify$;
COMMIT;
SELECT 'NATIVE_ARM '||:'mode';
