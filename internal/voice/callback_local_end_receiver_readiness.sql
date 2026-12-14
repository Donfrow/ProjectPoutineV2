-- Apply in the audited physical-release transaction or a separate sealed
-- migration. This probe only attests to the committed release receipt.
DO $end_receiver_scope$
BEGIN
    IF current_database()<>'poutine_v2' OR current_user<>'v2_bootstrap' OR SESSION_USER<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE version=1)
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname='v2_callback_physical_end_worker_local'
            AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
            AND rolpassword IS NULL)
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m
            WHERE 'v2_callback_physical_end_worker_local'::regrole::oid IN (m.member,m.roleid)) THEN
        RAISE EXCEPTION 'local End readiness requires the sealed physical release';
    END IF;
END;
$end_receiver_scope$;

SET LOCAL ROLE v2_schema_owner;
CREATE FUNCTION v2_voice.callback_local_end_receiver_ready(p_wrapper text,p_inputs text)
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $end_receiver_ready$
    SELECT SESSION_USER='v2_callback_physical_end_worker_local'
        AND current_database()='poutine_v2'
        AND EXISTS (
            SELECT FROM v2_voice.callback_sealed_physical_install AS release
            WHERE (release.version, release.wrapper_sha256, release.inputs_sha256)=(1,p_wrapper,p_inputs)
        )
$end_receiver_ready$;
REVOKE ALL ON FUNCTION v2_voice.callback_local_end_receiver_ready(text,text) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.callback_local_end_receiver_ready(text,text) TO v2_callback_physical_end_worker_local;
RESET ROLE;
