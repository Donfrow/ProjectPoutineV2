-- Optional 3.33 extension. Run only as the installed due table owner.
DO $due$
BEGIN
 IF to_regclass('v2_voice.callback_local_deferral_due') IS NOT NULL THEN
    DROP POLICY IF EXISTS position_due ON v2_voice.callback_local_deferral_due;
    CREATE POLICY position_due ON v2_voice.callback_local_deferral_due FOR SELECT TO v2_routing
        USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
    GRANT SELECT (tenant_id,interaction_id,revision,due_at) ON v2_voice.callback_local_deferral_due TO v2_routing;
 END IF;
END;
$due$;
