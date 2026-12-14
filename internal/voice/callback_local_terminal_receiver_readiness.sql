-- Attest to the committed release from either exact terminal receiver role.
DO $terminal_receiver_scope$
DECLARE
    receivers constant text[] := ARRAY[
        'v2_callback_physical_terminal_report_runtime_local',
        'v2_callback_physical_terminal_wrap_runtime_local'
    ];
BEGIN
    IF current_database()<>'poutine_v2' OR current_user<>'v2_bootstrap' OR SESSION_USER<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE version=1)
        OR (SELECT count(*) FROM pg_catalog.pg_authid WHERE rolname::text=ANY(receivers)
            AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
            AND rolpassword IS NULL)<>cardinality(receivers)
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS membership
            JOIN pg_catalog.pg_roles AS actor ON actor.oid IN (membership.member,membership.roleid)
            WHERE actor.rolname::text=ANY(receivers)) THEN
        RAISE EXCEPTION 'local terminal readiness requires the sealed physical release';
    END IF;
END;
$terminal_receiver_scope$;

SET LOCAL ROLE v2_schema_owner;
CREATE FUNCTION v2_voice.callback_local_terminal_receiver_ready(p_wrapper text,p_inputs text)
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $terminal_receiver_ready$
    SELECT SESSION_USER IN ('v2_callback_physical_terminal_report_runtime_local','v2_callback_physical_terminal_wrap_runtime_local')
        AND current_database()='poutine_v2'
        AND EXISTS (
            SELECT FROM v2_voice.callback_sealed_physical_install AS release
            WHERE (release.version, release.wrapper_sha256, release.inputs_sha256)=(1,p_wrapper,p_inputs)
        )
$terminal_receiver_ready$;
REVOKE ALL ON FUNCTION v2_voice.callback_local_terminal_receiver_ready(text,text) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.callback_local_terminal_receiver_ready(text,text)
    TO v2_callback_physical_terminal_report_runtime_local,v2_callback_physical_terminal_wrap_runtime_local;
RESET ROLE;
