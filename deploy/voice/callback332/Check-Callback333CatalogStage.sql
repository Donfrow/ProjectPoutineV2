DO $independent$
DECLARE
    role_name text;
    names constant text[] := ARRAY['v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime',
        'v2_callback_deferral_cancel_runtime','v2_callback_deferral_scan_definer','v2_callback_deferral_mutate_definer',
        'v2_callback_deferral_source_definer','v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report',
        'v2_callback_no_answer_receipt_definer','v2_callback_no_answer_apply'];
BEGIN
    FOREACH role_name IN ARRAY names LOOP
        IF NOT EXISTS (SELECT FROM pg_authid WHERE rolname=role_name AND rolpassword IS NULL
            AND NOT (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls))
            OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'Staged identity is not dark: %',role_name;
        END IF;
    END LOOP;
    IF has_function_privilege('v2_routing','v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea)','EXECUTE')
        OR has_function_privilege('v2_callback_no_answer_station_report','v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea)','EXECUTE')
        OR has_function_privilege('v2_callback_no_answer_apply','v2_voice.installed_record_callback_no_answer(bytea,uuid,uuid,uuid,text,bytea)','EXECUTE')
        OR has_function_privilege('v2_callback_deferral_scan_runtime','v2_voice.installed_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)','EXECUTE')
        OR has_function_privilege('v2_callback_deferral_mutate_runtime','v2_voice.installed_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint)','EXECUTE')
        OR NOT has_function_privilege('v2_routing','v2_voice.installed_apply_callback_call_later(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid)','EXECUTE')
        OR NOT has_function_privilege('v2_callback_no_answer_apply','v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea)','EXECUTE') THEN
        RAISE EXCEPTION 'Staged authorities do not match their independent capabilities';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy)
        OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
        OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes)
        OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_transitions)
        OR EXISTS (SELECT FROM v2_voice.callback_local_manual_deferral_receipts)
        OR EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults)
        OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry)
        OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts)
        OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry)
        OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes) THEN
        RAISE EXCEPTION 'A dark-staged table contains operational rows';
    END IF;
END;
$independent$;

BEGIN;
SET LOCAL SESSION AUTHORIZATION v2_callback_deferral_scan_runtime;
DO $sealed$
BEGIN
    IF v2_voice.installed_callback_deferral_role_ready() IS NOT FALSE THEN
        RAISE EXCEPTION 'A sealed scanner was accepted as operational';
    END IF;
END;
$sealed$;
ROLLBACK;
