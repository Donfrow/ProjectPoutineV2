-- Run in the sealed receiver migration transaction before opening any actor login.
DO $delivery_preflight$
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
        OR (SELECT count(*) FROM pg_catalog.pg_authid r
            WHERE r.rolname IN ('v2_callback_physical_bridge_grant_runtime_local',
                'v2_callback_pickup_native_witness_local',
                'v2_callback_pickup_station_media_local',
                'v2_callback_pickup_recipient_media_local',
                'v2_callback_pickup_physical_runtime_local')
                AND NOT (r.rolcanlogin OR r.rolinherit OR r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
                AND r.rolpassword IS NULL
                AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members m WHERE r.oid IN (m.member,m.roleid)))<>5 THEN
        RAISE EXCEPTION 'physical callback delivery readiness requires the sealed local release and roles';
    END IF;
END;
$delivery_preflight$;

SET LOCAL ROLE v2_schema_owner;

CREATE FUNCTION v2_voice.callback_local_physical_delivery_receiver_ready()
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp AS $delivery_ready$
    SELECT current_database()='poutine_v2'
        AND EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE (version,wrapper_sha256,inputs_sha256)=(1,
            '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
            '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
        AND EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install
            WHERE (version,wrapper_sha256,checks_sha256,guard_sha256)=(1,
                '4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d',
                '230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6',
                '92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261'))
        AND EXISTS (
            SELECT FROM pg_roles r
            WHERE r.rolname=SESSION_USER AND r.rolcanlogin
                AND NOT (r.rolinherit OR r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
                AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE r.oid IN (m.member,m.roleid)))
        AND NOT EXISTS (
            SELECT FROM (VALUES
                ('v2_voice.pilot_issue_callback_physical_bridge_grant(bytea,uuid,uuid,uuid,uuid,bytea,bytea,bytea,bytea)',
                    SESSION_USER='v2_callback_physical_bridge_grant_runtime_local'),
                ('v2_voice.pilot_record_callback_physical_pickup_evidence(bytea,bytea,bytea)',
                    SESSION_USER IN ('v2_callback_pickup_native_witness_local','v2_callback_pickup_station_media_local','v2_callback_pickup_recipient_media_local')),
                ('v2_voice.pilot_project_callback_physical_pickup(bytea,uuid,uuid,uuid,uuid)',
                    SESSION_USER='v2_callback_pickup_physical_runtime_local')
            ) AS api(signature,expected)
            WHERE to_regprocedure(api.signature) IS NULL
                OR has_function_privilege(SESSION_USER,to_regprocedure(api.signature),'EXECUTE') IS DISTINCT FROM api.expected)
        AND SESSION_USER IN ('v2_callback_physical_bridge_grant_runtime_local',
                'v2_callback_pickup_native_witness_local',
                'v2_callback_pickup_station_media_local',
                'v2_callback_pickup_recipient_media_local',
                'v2_callback_pickup_physical_runtime_local')
$delivery_ready$;

REVOKE ALL ON FUNCTION v2_voice.callback_local_physical_delivery_receiver_ready() FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.callback_local_physical_delivery_receiver_ready()
    TO v2_callback_physical_bridge_grant_runtime_local,
       v2_callback_pickup_native_witness_local,
       v2_callback_pickup_station_media_local,
       v2_callback_pickup_recipient_media_local,
       v2_callback_pickup_physical_runtime_local;

RESET ROLE;
