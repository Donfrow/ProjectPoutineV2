-- Read the sealed enrollment receipt without exposing it to the launcher.
DO $enrollment_receiver_scope$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1)
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname='v2_callback_enrollment_executor_local'
            AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
            AND rolpassword IS NULL)
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m
            WHERE 'v2_callback_enrollment_executor_local'::regrole::oid IN (m.member,m.roleid)) THEN
        RAISE EXCEPTION 'local enrollment readiness requires the sealed enrollment release';
    END IF;
END;
$enrollment_receiver_scope$;

SET LOCAL ROLE v2_schema_owner;
CREATE FUNCTION v2_voice.callback_local_enrollment_receiver_ready(p_wrapper text,p_preparation text,p_promotion text)
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $enrollment_receiver_ready$
    SELECT SESSION_USER='v2_callback_enrollment_executor_local'
        AND current_database()='poutine_v2'
        AND EXISTS (
            SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install AS release
            WHERE (release.version, release.wrapper_sha256, release.preparation_sha256, release.promotion_sha256)
                =(1,p_wrapper,p_preparation,p_promotion)
        )
$enrollment_receiver_ready$;
REVOKE ALL ON FUNCTION v2_voice.callback_local_enrollment_receiver_ready(text,text,text) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.callback_local_enrollment_receiver_ready(text,text,text) TO v2_callback_enrollment_executor_local;
RESET ROLE;
