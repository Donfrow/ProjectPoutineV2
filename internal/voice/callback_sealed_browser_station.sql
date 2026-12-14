-- The release runner supplies the audited target and unmodified Browser SQL.
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL synchronous_commit=on;
SET LOCAL client_min_messages=warning;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL idle_in_transaction_session_timeout='10s';
DO $target$
BEGIN
    IF current_database()<>'__DATABASE__' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier FROM pg_catalog.pg_control_system())<>__SYSTEM_IDENTIFIER__
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_database WHERE datname=current_database() AND oid=__DATABASE_OID__)
        -- Routing capacity changes overlap this schema and share the release lock.
        OR NOT pg_catalog.pg_try_advisory_xact_lock(332033) THEN
        RAISE EXCEPTION 'sealed Browser Station target or migration lock did not match';
    END IF;
END;
$target$;

SELECT to_regclass('v2_voice.callback_sealed_browser_station_install') IS NULL AS sealed_browser_first \gset
\if :sealed_browser_first
LOCK TABLE v2_voice.bindings,v2_voice.observations,v2_voice.callback_requests,v2_voice.callback_reservations,
    v2_voice.callback_station_runtimes,v2_voice.callback_station_claims,v2_voice.callback_joined_attempts,
    v2_voice.callback_station_service_intents IN ACCESS EXCLUSIVE MODE;
LOCK TABLE v2_voice.calls IN SHARE MODE;

DO $fresh$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_station_install WHERE (version,wrapper_sha256,module_sha256)=
        (1,'b96b856e6e592a55b3b17822ea3d74013089572d7d0045b8ce0bd93e95a37783',
           'bffebc2d71dce14124c1c18e51f5218b5a4777fbf35e6c575aec5bb0e2816b8d'))
        OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
        OR EXISTS (SELECT FROM v2_voice.callback_joined_attempts)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_evidence) THEN
        RAISE EXCEPTION 'sealed Browser Station requires the exact installed Station release and idle callback state';
    END IF;
    IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname IN ('v2_callback_browser_link_control',
            'v2_callback_browser_link_runtime','v2_callback_browser_link_definer'))
        OR to_regclass('v2_voice.callback_browser_intents') IS NOT NULL
        OR to_regclass('v2_voice.callback_browser_link_epochs') IS NOT NULL
        OR to_regclass('v2_voice.callback_browser_station_links') IS NOT NULL
        OR EXISTS (SELECT FROM pg_catalog.pg_proc AS p JOIN pg_catalog.pg_namespace AS n ON n.oid=p.pronamespace
            WHERE n.nspname='v2_voice' AND (p.proname LIKE 'callback_browser_%' OR p.proname IN
                ('guard_callback_browser_intent','preserve_callback_browser_link_epoch','preserve_callback_browser_station_link',
                 'prevent_callback_browser_link_truncate','advance_callback_browser_link_epoch','bind_callback_browser_station_link')))
        OR EXISTS (SELECT FROM pg_catalog.pg_policies WHERE schemaname='v2_voice'
            AND policyname IN ('callback_browser_intent_owner','callback_browser_link_read',
                               'callback_browser_link_update','callback_browser_link_lock')) THEN
        RAISE EXCEPTION 'sealed Browser Station found prior authority outside its release receipt';
    END IF;
END;
$fresh$;

SET LOCAL ROLE v2_schema_owner;
__BROWSER_INTENT_SLICE__
REVOKE ALL ON FUNCTION v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) FROM v2_routing;
RESET ROLE;

__BROWSER_LINK_MODULE__

ALTER ROLE v2_callback_browser_link_control NOLOGIN PASSWORD NULL;
ALTER ROLE v2_callback_browser_link_runtime NOLOGIN PASSWORD NULL;
SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_sealed_browser_station_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    intent_sha256 text NOT NULL CHECK (intent_sha256 ~ '^[a-f0-9]{64}$'),
    link_sha256 text NOT NULL CHECK (link_sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_voice.callback_sealed_browser_station_install FROM PUBLIC,v2_routing;
INSERT INTO v2_voice.callback_sealed_browser_station_install (version,wrapper_sha256,intent_sha256,link_sha256)
    VALUES (1,'__WRAPPER_SHA256__','__INTENT_SHA256__','__LINK_SHA256__');
RESET ROLE;
\endif

DO $verify$
DECLARE
    browser_control constant text := 'v2_callback_browser_link_control';
    browser_runtime constant text := 'v2_callback_browser_link_runtime';
    browser_definer constant text := 'v2_callback_browser_link_definer';
    station_definer constant text := 'v2_callback_station_service_claim_definer';
    sealed_roles constant text[] := ARRAY[browser_control,browser_runtime,browser_definer,station_definer,
        'v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_station_service_evidence_definer'];
    actor text;
    relation regclass;
    definition record;
BEGIN
    IF (SELECT count(*) FROM pg_catalog.pg_authid WHERE rolname=ANY(sealed_roles))<>7
        OR EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname=ANY(sealed_roles)
            AND (rolcanlogin OR rolpassword IS NOT NULL OR rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls))
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname=ANY(sealed_roles))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_station_install WHERE
            (version,wrapper_sha256,intent_sha256,link_sha256)=(1,'__WRAPPER_SHA256__','__INTENT_SHA256__','__LINK_SHA256__'))
        OR EXISTS (SELECT FROM v2_voice.callback_browser_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links)
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
        OR EXISTS (SELECT FROM v2_voice.callback_joined_attempts)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_evidence)
        OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed') THEN
        RAISE EXCEPTION 'sealed Browser Station receipt, prior roles or idle state changed';
    END IF;

    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_browser_intents'::regclass,
        'v2_voice.callback_browser_link_epochs'::regclass,'v2_voice.callback_browser_station_links'::regclass] LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_class WHERE oid=relation AND relowner='v2_schema_owner'::regrole AND relrowsecurity)
            OR EXISTS (SELECT FROM pg_catalog.pg_class AS c, LATERAL pg_catalog.aclexplode(c.relacl) AS a
                       WHERE c.oid=relation AND a.grantee=0) THEN
            RAISE EXCEPTION 'sealed Browser Station table ownership or row security changed';
        END IF;
        FOREACH actor IN ARRAY ARRAY[browser_control,browser_runtime,station_definer,'v2_routing'] LOOP
            IF has_any_column_privilege(actor,relation,'SELECT,INSERT,UPDATE,REFERENCES')
                OR has_table_privilege(actor,relation,'TRUNCATE,DELETE,TRIGGER') THEN
                RAISE EXCEPTION 'sealed Browser Station actor has direct protected table privileges';
            END IF;
        END LOOP;
    END LOOP;
    IF NOT (SELECT relforcerowsecurity FROM pg_catalog.pg_class WHERE oid='v2_voice.callback_browser_intents'::regclass)
        OR has_schema_privilege(browser_definer,'v2_voice','CREATE')
        OR NOT has_column_privilege(browser_definer,'v2_voice.bindings','drained','UPDATE')
        OR EXISTS (SELECT FROM pg_catalog.pg_attribute AS a WHERE a.attrelid='v2_voice.bindings'::regclass
            AND a.attnum>0 AND NOT a.attisdropped AND a.attname<>'drained'
            AND has_column_privilege(browser_definer,a.attrelid,a.attnum,'UPDATE')) THEN
        RAISE EXCEPTION 'sealed Browser Station forced isolation or row-lock privileges changed';
    END IF;
    -- The existing bindings table is not RLS-enabled. Its column grant is for the
    -- canonical FOR SHARE only. Neither Browser actor receives that grant.
    FOR definition IN SELECT * FROM (VALUES
        ('v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)',NULL::text,'v2_schema_owner',true),
        ('v2_voice.advance_callback_browser_link_epoch(uuid)',browser_control,browser_definer,true),
        ('v2_voice.bind_callback_browser_station_link(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bigint)',browser_control,browser_definer,true),
        ('v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)',browser_runtime,browser_definer,true),
        ('v2_voice.callback_browser_station_link_allows_claim(uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,bytea)',station_definer,browser_definer,true),
        ('v2_voice.callback_browser_station_link_current_scope(uuid,uuid,uuid,bigint,boolean)',NULL,browser_definer,false),
        ('v2_voice.callback_browser_station_link_current(uuid,uuid,uuid,bigint)',NULL,browser_definer,false),
        ('v2_voice.callback_browser_link_physical_hold(uuid,uuid,uuid,uuid,uuid,timestamptz)',NULL,browser_definer,false),
        ('v2_voice.callback_browser_link_physical_active(uuid,uuid,uuid,bigint,bigint)',NULL,browser_definer,false)
    ) AS rights(signature,allowed,owner_name,is_definer) LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_proc AS p WHERE p.oid=to_regprocedure(definition.signature)
                AND pg_get_userbyid(p.proowner)=definition.owner_name AND p.prosecdef=definition.is_definer
                AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) AS a
                    WHERE a.privilege_type='EXECUTE' AND a.grantee<>p.proowner
                      AND a.grantee IS DISTINCT FROM to_regrole(definition.allowed)::oid))
            OR (definition.allowed IS NOT NULL AND NOT has_function_privilege(definition.allowed,definition.signature,'EXECUTE'))
            OR has_function_privilege('v2_routing',definition.signature,'EXECUTE') THEN
            RAISE EXCEPTION 'sealed Browser Station function ownership or privileges changed';
        END IF;
    END LOOP;
END;
$verify$;
__BEFORE_COMMIT__
COMMIT;
