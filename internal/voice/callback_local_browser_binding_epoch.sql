-- Source for the isolated control-only qualification. The shared owner
-- intent API stays sealed until its independent grant is approved.
DO $browser_binding_scope$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1)
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE version=1)
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname='v2_callback_browser_link_control'
            AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
            AND rolpassword IS NULL)
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m
            WHERE 'v2_callback_browser_link_control'::regrole::oid IN (m.member,m.roleid)) THEN
        RAISE EXCEPTION 'local Browser binding requires the sealed release';
    END IF;
END;
$browser_binding_scope$;

SET LOCAL ROLE v2_schema_owner;
GRANT SELECT (tenant_id,station_generation,enabled,not_before,not_after)
    ON v2_voice.callback_enrollment_qa_authority TO v2_callback_browser_link_definer;
CREATE POLICY callback_enrollment_binding_read ON v2_voice.callback_enrollment_qa_authority
    FOR SELECT TO v2_callback_browser_link_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
RESET ROLE;
CREATE FUNCTION v2_voice.claim_callback_browser_binding_epoch(p_tenant uuid,p_generation uuid)
RETURNS bigint LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $browser_binding_epoch$
DECLARE claimed bigint;
BEGIN
    IF SESSION_USER<>'v2_callback_browser_link_control' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed' OR p_tenant IS NULL OR p_generation IS NULL THEN
        RETURN NULL;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    UPDATE v2_voice.callback_browser_link_epochs e SET epoch=1
    WHERE e.tenant_id=p_tenant AND e.epoch=0 AND e.control_role_oid=SESSION_USER::regrole::oid
        AND EXISTS (
            SELECT FROM v2_voice.callback_enrollment_qa_authority AS enrollment
            WHERE (enrollment.tenant_id,enrollment.station_generation)=(p_tenant,p_generation) AND enrollment.enabled
                AND clock_timestamp()>=enrollment.not_before AND clock_timestamp()<enrollment.not_after
        )
    RETURNING e.epoch INTO claimed;
    RETURN claimed;
END;
$browser_binding_epoch$;
REVOKE ALL ON FUNCTION v2_voice.claim_callback_browser_binding_epoch(uuid,uuid) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.claim_callback_browser_binding_epoch(uuid,uuid) TO v2_callback_browser_link_control;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.claim_callback_browser_binding_epoch(uuid,uuid) OWNER TO v2_callback_browser_link_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_browser_link_definer;
REVOKE EXECUTE ON FUNCTION v2_voice.advance_callback_browser_link_epoch(uuid) FROM v2_callback_browser_link_control;
