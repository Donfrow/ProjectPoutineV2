BEGIN ISOLATION LEVEL READ COMMITTED __ACCESS_MODE__;
SET LOCAL synchronous_commit=on;
SET LOCAL client_min_messages=warning;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL idle_in_transaction_session_timeout='10s';
SET LOCAL search_path TO pg_catalog,pg_temp;

DO $browser_binding_target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_control_system())<>'__SYSTEM_ID__'
        OR ((SELECT system_identifier::text FROM pg_control_system())='7714077369538420775') IS DISTINCT FROM __INSTALLED_DARK__
        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database() AND oid=__DATABASE_OID__) THEN
        RAISE EXCEPTION 'sealed Browser binding target did not match';
    END IF;
    IF NOT pg_try_advisory_xact_lock(7468827104) OR NOT pg_try_advisory_xact_lock(332033)
        OR NOT pg_try_advisory_xact_lock(332039) THEN
        RAISE EXCEPTION 'sealed Browser binding transition is busy' USING ERRCODE='55P03';
    END IF;
END;
$browser_binding_target$;

SELECT to_regclass('v2_voice.callback_sealed_browser_binding_install') IS NULL AS browser_binding_first \gset
SELECT __READBACK__ AS browser_binding_readback \gset
\if :browser_binding_first
\if :browser_binding_readback
DO $$ BEGIN RAISE EXCEPTION 'sealed Browser binding receipt is absent'; END $$;
\endif
LOCK TABLE v2_voice.bindings,v2_voice.observations,v2_voice.calls,v2_voice.callback_reservations,
    v2_voice.callback_station_claims,v2_voice.callback_station_service_grants,v2_voice.callback_station_runtimes,
    v2_voice.callback_station_service_intents,v2_voice.callback_custody_execution_grants,
    v2_voice.callback_enrollment_qa_receipts,v2_voice.callback_enrollment_qa_source_plans,
    v2_voice.callback_enrollment_qa_promotions,v2_routing.interactions IN SHARE MODE NOWAIT;
LOCK TABLE v2_voice.callback_enrollment_qa_authority,v2_voice.callback_browser_link_epochs,
    v2_voice.callback_browser_intents,v2_voice.callback_browser_station_links IN ACCESS EXCLUSIVE MODE NOWAIT;
\endif

DO $browser_binding_baseline$
DECLARE
    actors constant text[] := ARRAY[
        'v2_callback_browser_link_control','v2_callback_browser_link_runtime','v2_callback_browser_link_definer',
        'v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_station_service_claim_definer',
        'v2_callback_station_service_evidence_definer','v2_callback_enrollment_executor_local','v2_callback_enrollment_definer',
        'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_recipient_eligibility_definer',
        'v2_callback_custody_witness','v2_callback_physical_custody_witness','v2_callback_custody_transfer',
        'v2_callback_physical_custody_transfer','v2_callback_custody_definer','v2_callback_connected_broker_definer',
        'v2_callback_physical_bridge_grant_definer','v2_callback_physical_completion_definer',
        'v2_callback_physical_end_definer','v2_callback_physical_park_proof_definer','v2_callback_physical_pickup_definer',
        'v2_callback_physical_terminal_report_definer','v2_callback_physical_terminal_wrap_definer',
        'v2_callback_connected_broker_local','v2_callback_physical_bridge_grant_runtime_local',
        'v2_callback_physical_end_worker_local','v2_callback_physical_park_proof_runtime_local',
        'v2_callback_physical_terminal_report_runtime_local','v2_callback_physical_terminal_wrap_runtime_local',
        'v2_callback_pickup_native_witness_local','v2_callback_pickup_physical_runtime_local',
        'v2_callback_pickup_recipient_media_local','v2_callback_pickup_station_media_local'];
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_receiver_readiness_install WHERE
        (version,wrapper_sha256,defs_sha256)=(1,
        '9b500e1454be9182e14262f4161f594c799ede5b7a8543e290b15d524a811afa',
        '468cfe79f471be24812d25bfc833a9c739bddda8f2c85290718aa00c59c34ce2'))
       OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE
        (version,wrapper_sha256,inputs_sha256,catalog_sha256)=(1,
        '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
        '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4','__PHYSICAL_CATALOG_SHA256__'))
       OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE
        (version,wrapper_sha256,preparation_sha256,promotion_sha256)=(1,
        'fdbba140f1304bce8482c2be2bb91db609c8280626fb806286ac4fafc58c3084',
        '14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71',
        'adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc'))
       OR (SELECT count(*) FROM pg_authid WHERE rolname::text=ANY(actors) AND rolpassword IS NULL
           AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))<>cardinality(actors)
       OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname::text=ANY(actors))
       OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_routing' AND rolcanlogin
           AND NOT (rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))
       OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR disabled_at IS NULL
           OR local_callback_offers OR local_callback_reservations)
       OR EXISTS (SELECT FROM v2_voice.observations WHERE opened_at IS NOT NULL AND retired_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_routing.interactions WHERE state IN
           ('callback_offered','callback_reserved','callback_active','callback_wrap_up','callback_completed'))
       OR EXISTS (SELECT FROM v2_voice.callback_reservations)
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims)
       OR EXISTS (SELECT FROM v2_voice.callback_station_service_intents)
       OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
       OR EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants)
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority)
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_receipts)
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_source_plans)
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions)
       OR EXISTS (SELECT FROM v2_voice.callback_browser_intents)
       OR EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs)
       OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links) THEN
        RAISE EXCEPTION 'sealed Browser binding requires the exact idle, sealed receiver baseline';
    END IF;
END;
$browser_binding_baseline$;

\if :browser_binding_first
DO $browser_binding_fresh$
BEGIN
    IF to_regprocedure('v2_voice.claim_callback_browser_binding_epoch(uuid,uuid)') IS NOT NULL
       OR EXISTS (SELECT FROM pg_policy WHERE polrelid='v2_voice.callback_enrollment_qa_authority'::regclass
           AND polname='callback_enrollment_binding_read')
       OR has_function_privilege('v2_routing','v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE')
       OR has_function_privilege('v2_routing','v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE') THEN
        RAISE EXCEPTION 'found Browser binding authority outside its receipt';
    END IF;
END;
$browser_binding_fresh$;

__EPOCH_SQL__

GRANT EXECUTE ON FUNCTION v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) TO v2_routing;
REVOKE EXECUTE ON FUNCTION v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)
    FROM v2_callback_browser_link_runtime;

SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_sealed_browser_binding_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    epoch_sha256 text NOT NULL CHECK (epoch_sha256 ~ '^[a-f0-9]{64}$'),
    catalog_sha256 text NOT NULL CHECK (catalog_sha256 ~ '^[a-f0-9]{64}$')
);
REVOKE ALL ON v2_voice.callback_sealed_browser_binding_install FROM PUBLIC;
RESET ROLE;
\endif

DO $browser_binding_verify$
DECLARE
    item record;
    actor text;
    relation text;
    schema_owner constant oid := 'v2_schema_owner'::regrole::oid;
BEGIN
    FOR item IN SELECT * FROM (VALUES
        ('v2_voice.claim_callback_browser_binding_epoch(uuid,uuid)'::regprocedure,'v2_callback_browser_link_definer','v2_callback_browser_link_control'),
        ('v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)'::regprocedure,'v2_callback_enrollment_definer','v2_routing')
    ) AS expected(proc,owner,executor) LOOP
        IF NOT EXISTS (SELECT FROM pg_proc p WHERE p.oid=item.proc AND p.proowner=item.owner::regrole::oid AND p.prosecdef
            AND has_function_privilege(item.executor,p.oid,'EXECUTE')
            AND (SELECT count(*) FROM aclexplode(p.proacl) a WHERE a.grantee<>p.proowner)=1
            AND NOT EXISTS (SELECT FROM aclexplode(p.proacl) a WHERE a.grantee<>p.proowner
                AND (a.grantee<>item.executor::regrole::oid OR a.privilege_type<>'EXECUTE' OR a.is_grantable))) THEN
            RAISE EXCEPTION 'sealed Browser binding function or ACL drift: %',item.proc;
        END IF;
    END LOOP;
    IF has_function_privilege('v2_routing','v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE')
        OR has_function_privilege('v2_callback_browser_link_control','v2_voice.advance_callback_browser_link_epoch(uuid)','EXECUTE')
        OR NOT has_function_privilege('v2_callback_browser_link_control',
            'v2_voice.bind_callback_browser_station_link(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bigint)','EXECUTE')
        OR has_schema_privilege('v2_callback_browser_link_definer','v2_voice','CREATE')
        OR NOT EXISTS (SELECT FROM pg_policy WHERE polname='callback_enrollment_binding_read'
            AND polrelid='v2_voice.callback_enrollment_qa_authority'::regclass AND polcmd='r'
            AND polroles=ARRAY['v2_callback_browser_link_definer'::regrole::oid])
        OR NOT EXISTS (SELECT FROM pg_class c WHERE c.oid='v2_voice.callback_sealed_browser_binding_install'::regclass
            AND c.relowner=schema_owner AND NOT EXISTS
                (SELECT FROM aclexplode(coalesce(c.relacl,acldefault('r',schema_owner))) a WHERE a.grantee<>schema_owner)) THEN
        RAISE EXCEPTION 'sealed Browser binding legacy or protected privileges drifted';
    END IF;
    FOREACH actor IN ARRAY ARRAY['v2_routing','v2_callback_browser_link_control','v2_callback_browser_link_runtime'] LOOP
        IF has_function_privilege(actor,'v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)','EXECUTE')
            OR has_function_privilege(actor,'v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE') THEN
            RAISE EXCEPTION 'sealed Browser binding exposed canonical or media authority to %',actor;
        END IF;
        FOREACH relation IN ARRAY ARRAY['v2_voice.callback_enrollment_qa_authority','v2_voice.callback_enrollment_qa_source_plans',
            'v2_voice.callback_enrollment_qa_promotions','v2_voice.callback_browser_link_epochs','v2_voice.callback_browser_station_links'] LOOP
            IF has_table_privilege(actor,relation,'DELETE,TRUNCATE,TRIGGER')
                OR has_any_column_privilege(actor,relation,'SELECT,INSERT,UPDATE,REFERENCES') THEN
                RAISE EXCEPTION 'sealed Browser binding exposed private ledger % to %',relation,actor;
            END IF;
        END LOOP;
    END LOOP;
END;
$browser_binding_verify$;

WITH inventory(kind,name,definition) AS (
    SELECT 'function',p.oid::regprocedure::text,jsonb_build_array(pg_get_functiondef(p.oid),p.proowner::regrole::text,
        (SELECT jsonb_agg(jsonb_build_array(a.grantor::regrole::text,a.grantee::regrole::text,a.privilege_type,a.is_grantable)
            ORDER BY a.grantee::regrole::text,a.privilege_type,a.grantor::regrole::text)
         FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a))::text
    FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname IN (
        'claim_callback_browser_binding_epoch','pilot_callback_browser_intent','callback_browser_intent',
        'advance_callback_browser_link_epoch','bind_callback_browser_station_link','callback_browser_station_link')
    UNION ALL SELECT 'policy',p.polname,pg_get_expr(p.polqual,p.polrelid) FROM pg_policy p
        WHERE p.polrelid='v2_voice.callback_enrollment_qa_authority'::regclass AND p.polname='callback_enrollment_binding_read'
    UNION ALL SELECT 'column',a.attname,a.attacl::text FROM pg_attribute a
        WHERE a.attrelid='v2_voice.callback_enrollment_qa_authority'::regclass AND a.attnum>0 AND NOT a.attisdropped
)
SELECT encode(sha256(convert_to(string_agg(jsonb_build_array(kind,name,definition)::text,E'\n'
    ORDER BY kind,name,definition),'UTF8')),'hex') AS browser_binding_catalog FROM inventory
\gset

\if :browser_binding_first
SET LOCAL ROLE v2_schema_owner;
INSERT INTO v2_voice.callback_sealed_browser_binding_install VALUES (1,'__WRAPPER_SHA256__','__EPOCH_SHA256__',:'browser_binding_catalog');
RESET ROLE;
\endif
SELECT set_config('app.browser_binding_catalog',:'browser_binding_catalog',true) AS checked_browser_binding_catalog \gset
DO $browser_binding_receipt$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_binding_install WHERE
        (version,wrapper_sha256,epoch_sha256,catalog_sha256)=(1,'__WRAPPER_SHA256__','__EPOCH_SHA256__',
            current_setting('app.browser_binding_catalog'))) THEN
        RAISE EXCEPTION 'sealed Browser binding receipt or catalog drift';
    END IF;
END;
$browser_binding_receipt$;
__LATE_FAULT__
SELECT concat_ws('|',wrapper_sha256,epoch_sha256,catalog_sha256) FROM v2_voice.callback_sealed_browser_binding_install WHERE version=1;
COMMIT;
