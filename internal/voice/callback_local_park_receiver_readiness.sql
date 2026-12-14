-- Apply as part of a separately qualified sealed receiver migration.
DO $park_scope$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE (version,wrapper_sha256,inputs_sha256)=(1,
            '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
            '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
        OR NOT EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install
            WHERE (version,wrapper_sha256,checks_sha256,guard_sha256)=(1,
                '4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d',
                '230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6',
                '92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261'))
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname='v2_callback_physical_park_proof_runtime_local'
            AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
            AND rolpassword IS NULL)
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members WHERE 'v2_callback_physical_park_proof_runtime_local'::regrole::oid IN (member,roleid)) THEN
        RAISE EXCEPTION 'Park receiver readiness requires the sealed local delivery release';
    END IF;
END;
$park_scope$;

SET LOCAL ROLE v2_schema_owner;
CREATE FUNCTION v2_voice.callback_local_park_receiver_ready()
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $park_ready$
    SELECT SESSION_USER='v2_callback_physical_park_proof_runtime_local' AND current_database()='poutine_v2'
        AND EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE (version,wrapper_sha256,inputs_sha256)=(1,
            '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
            '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
        AND EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install
            WHERE (version,wrapper_sha256,checks_sha256,guard_sha256)=(1,
                '4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d',
                '230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6',
                '92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261'))
$park_ready$;
REVOKE ALL ON FUNCTION v2_voice.callback_local_park_receiver_ready() FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.callback_local_park_receiver_ready() TO v2_callback_physical_park_proof_runtime_local;
RESET ROLE;
