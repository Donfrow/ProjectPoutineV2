-- Promotion creates the exact Browser link. The original owner Start still claims epoch one.
DO $qualification$
DECLARE
    target constant regprocedure := 'v2_voice.pilot_promote_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid)';
    original constant text := 'ede3d3ed5fa5ec651bd97f2c0f6d315eddb44d096be948ca2268f62a8ce91151';
    revised constant text := '13a468d61f4ccffac45ad60712d0c21e57c2e52ca8d06ab186802368f8a6d81d';
    previous_gate constant text := 'AND s.available AND ep.epoch>0 AND ep.control_role_oid';
    revised_gate constant text := 'AND s.available AND (ep.epoch>0 OR (ep.epoch=0 AND EXISTS (
          SELECT FROM v2_voice.callback_local_station_operator_plans signed
          WHERE (signed.tenant_id,signed.station_generation)=(a.tenant_id,a.station_generation)
      ))) AND ep.control_role_oid';
    definition text;
    digest text;
    policy_ready boolean;
BEGIN
    IF current_database()<>'poutine_v2' OR session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_catalog.pg_control_system())<>'__OPERATOR_SYSTEM_IDENTIFIER__'
        OR (SELECT oid::text FROM pg_catalog.pg_database WHERE datname=current_database())<>'__OPERATOR_DATABASE_OID__'
        OR NOT pg_catalog.pg_try_advisory_xact_lock(332033)
        OR NOT pg_catalog.pg_try_advisory_xact_lock(332040)
        OR NOT pg_catalog.pg_try_advisory_xact_lock(963634)
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_proc p WHERE p.oid=target
            AND p.proowner='v2_callback_enrollment_definer'::regrole AND p.prosecdef
            AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp','app.current_tenant=','lock_timeout=250ms']
            AND (SELECT count(*) FROM pg_catalog.aclexplode(p.proacl))=2
            AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) x WHERE x.grantee NOT IN
                ('v2_callback_enrollment_definer'::regrole::oid,'v2_callback_enrollment_executor_local'::regrole::oid)
                OR x.privilege_type<>'EXECUTE' OR x.is_grantable))
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_class c WHERE c.oid='v2_voice.callback_local_station_operator_plans'::regclass
            AND c.relowner='v2_schema_owner'::regrole AND c.relrowsecurity AND c.relforcerowsecurity)
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_roles r WHERE r.rolname='v2_callback_enrollment_definer'
            AND NOT (r.rolcanlogin OR r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb))
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
        OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL) THEN
        RAISE EXCEPTION 'Expected the exact idle V2 Station promotion baseline';
    END IF;

    SELECT EXISTS (SELECT FROM pg_catalog.pg_policy p WHERE p.polrelid='v2_voice.callback_local_station_operator_plans'::regclass
        AND p.polname='local_station_promotion_signed_plan' AND p.polcmd='r'
        AND p.polroles=ARRAY['v2_callback_enrollment_definer'::regrole::oid]
        AND pg_catalog.pg_get_expr(p.polqual,p.polrelid)='(tenant_id = (NULLIF(current_setting(''app.current_tenant''::text, true), ''''::text))::uuid)'
        AND p.polwithcheck IS NULL) INTO policy_ready;
    definition := pg_catalog.pg_get_functiondef(target);
    digest := encode(sha256(convert_to(definition,'UTF8')),'hex');
    IF digest=original THEN
        IF policy_ready OR strpos(definition,previous_gate)=0 OR
            strpos(substr(definition,strpos(definition,previous_gate)+length(previous_gate)),previous_gate)>0 THEN
            RAISE EXCEPTION 'The installed promotion gate did not match the one expected predicate';
        END IF;
        definition := replace(definition,previous_gate,revised_gate);
        IF encode(sha256(convert_to(definition,'UTF8')),'hex')<>revised THEN
            RAISE EXCEPTION 'The revised Station promotion definition has an unexpected digest';
        END IF;
        GRANT SELECT (tenant_id,station_generation) ON v2_voice.callback_local_station_operator_plans TO v2_callback_enrollment_definer;
        CREATE POLICY local_station_promotion_signed_plan ON v2_voice.callback_local_station_operator_plans
            FOR SELECT TO v2_callback_enrollment_definer
            USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
        EXECUTE definition;
    ELSIF digest<>revised OR NOT policy_ready THEN
        RAISE EXCEPTION 'The exact pre-epoch Station promotion migration cannot be replayed';
    END IF;
    IF encode(sha256(convert_to(pg_catalog.pg_get_functiondef(target),'UTF8')),'hex')<>revised
        OR NOT has_column_privilege('v2_callback_enrollment_definer','v2_voice.callback_local_station_operator_plans','tenant_id','SELECT')
        OR NOT has_column_privilege('v2_callback_enrollment_definer','v2_voice.callback_local_station_operator_plans','station_generation','SELECT')
        OR has_column_privilege('v2_callback_enrollment_definer','v2_voice.callback_local_station_operator_plans','plan_digest','SELECT')
        OR has_any_column_privilege('v2_callback_enrollment_executor_local','v2_voice.callback_local_station_operator_plans','SELECT')
        OR has_any_column_privilege('v2_routing','v2_voice.callback_local_station_operator_plans','SELECT') THEN
        RAISE EXCEPTION 'Station promotion catalog readback failed';
    END IF;
END;
$qualification$;
