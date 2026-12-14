-- Exact physical callback modules. The renderer supplies the audited target mode.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL synchronous_commit=on;
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL client_min_messages=warning;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL idle_in_transaction_session_timeout='10s';

DO $physical_target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR ((SELECT system_identifier::text FROM pg_catalog.pg_control_system())='__INSTALLED_SYSTEM_IDENTIFIER__') IS DISTINCT FROM __INSTALLED_DARK__
        OR (__INSTALLED_DARK__ AND '__DATABASE_OID__'::oid<>16384)
        OR (SELECT system_identifier::text FROM pg_catalog.pg_control_system())<>'__SYSTEM_IDENTIFIER__'
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_database WHERE datname=current_database() AND oid='__DATABASE_OID__'::oid) THEN
        RAISE EXCEPTION 'physical callback target does not match the audited V2 database and mode';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(7468827104) THEN
        RAISE EXCEPTION 'voice route transition is busy' USING ERRCODE='55P03';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(332033) THEN
        RAISE EXCEPTION 'callback authority migration is busy' USING ERRCODE='55P03';
    END IF;
END;
$physical_target$;

SELECT to_regclass('v2_voice.callback_sealed_physical_install') IS NULL AS physical_first \gset
\if :physical_first
LOCK TABLE v2_voice.bindings,v2_voice.observations,v2_voice.calls,v2_voice.callback_requests,
    v2_voice.callback_station_service_intents,v2_voice.callback_station_service_grants,
    v2_voice.callback_browser_intents,v2_voice.callback_enrollment_qa_authority,
    v2_voice.callback_enrollment_qa_receipts,v2_voice.callback_enrollment_qa_source_plans,
    v2_voice.callback_enrollment_qa_promotions IN SHARE MODE NOWAIT;
LOCK TABLE v2_voice.callback_station_runtimes,v2_voice.callback_reservations,v2_voice.callback_station_claims,
    v2_voice.callback_joined_attempts,v2_voice.callback_station_service_evidence,v2_voice.callback_browser_link_epochs,
    v2_voice.callback_browser_station_links,v2_voice.callback_custody_execution_grants,v2_voice.callback_custody_attestations,
    v2_voice.callback_custody_preparations,v2_voice.callback_recipient_eligibility_preparations,
    v2_routing.agent_state,v2_routing.outbox,v2_routing.completion_receipts IN ACCESS EXCLUSIVE MODE NOWAIT;
LOCK TABLE v2_routing.interactions IN ACCESS EXCLUSIVE MODE NOWAIT;
\endif

DO $physical_baseline$
DECLARE
    sealed constant text[] := ARRAY[
        'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_recipient_eligibility_definer',
        'v2_callback_custody_witness','v2_callback_physical_custody_witness','v2_callback_custody_transfer',
        'v2_callback_physical_custody_transfer','v2_callback_custody_definer','v2_callback_browser_link_definer',
        'v2_callback_browser_link_runtime','v2_callback_browser_link_control','v2_callback_station_service_claim_definer',
        'v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_station_service_evidence_definer',
        'v2_callback_enrollment_executor_local','v2_callback_enrollment_definer'];
BEGIN
    -- Disabled, drained generations retain their original media/browser capabilities for history.
    IF EXISTS (SELECT FROM v2_voice.bindings
        WHERE enabled OR NOT drained OR disabled_at IS NULL OR local_callback_offers OR local_callback_reservations) THEN
        RAISE EXCEPTION 'physical callback release requires disabled and drained voice bindings with callback delivery off';
    END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_recipient_custody_install
            WHERE (version,wrapper_sha256,recipient_sha256,custody_sha256)=(1,'__CUSTODY_WRAPPER_SHA256__',
                'ac7f36c7c1f99b7702062d1d44d0085569dc7809137516fe5dd1fb0610026d1c',
                'bfecc05c52f9e01b32b69dc62efcf03014a1913eb5877083643670aa7479ba65'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install
            WHERE (version,wrapper_sha256,preparation_sha256,promotion_sha256)=(1,
                'fdbba140f1304bce8482c2be2bb91db609c8280626fb806286ac4fafc58c3084',
                '14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71',
                'adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc'))
        OR NOT EXISTS (SELECT FROM v2_routing.callback_offer_reservation_install
            WHERE (version,wrapper_sha256,module_sha256,catalog_sha256)=(1,
                'b374a1fc7135c6db55458798449cacd4b6a37a4bac966c03e7e6709b4b9ea685',
                '48815a6c9231bb9a2cd81308d1e04bd8216735ae4873616b5bee4d28b5176287',
                '76e8d54e654ec548e5a0575b9ca1bd676cbd949c70b5d88dbf3e8bc5f184344d'))
        OR (SELECT count(*) FROM pg_catalog.pg_authid WHERE rolname=ANY(sealed))<>cardinality(sealed)
        OR EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname=ANY(sealed)
            AND (rolcanlogin OR rolpassword IS NOT NULL OR rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit
                 OR rolreplication OR rolbypassrls))
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname=ANY(sealed))
        OR EXISTS (SELECT FROM v2_voice.observations WHERE opened_at IS NOT NULL AND retired_at IS NULL)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR EXISTS (SELECT FROM v2_routing.interactions WHERE state IN
            ('callback_offered','callback_reserved','callback_active','callback_wrap_up','callback_completed'))
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims)
        OR EXISTS (SELECT FROM v2_voice.callback_joined_attempts)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_evidence)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links)
        OR EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_receipts)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_source_plans)
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions)
        OR EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname='v2_callback_enrollment_executor_qa')
        OR to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NOT NULL
        OR to_regclass('v2_voice.callback_end_pilot_intents') IS NOT NULL
        OR to_regclass('v2_voice.callback_bridge_pilot_preparations') IS NOT NULL THEN
        RAISE EXCEPTION 'physical callback qualification requires exact idle custody and routing authority';
    END IF;
END;
$physical_baseline$;

\if :physical_first
DO $physical_fresh$
BEGIN
    IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=ANY(__NEW_ROLES__ || __SCRATCH_ACTORS__))
        OR EXISTS (SELECT FROM unnest(__NEW_TABLES__) AS candidate(name) WHERE to_regclass(name) IS NOT NULL)
        OR EXISTS (SELECT FROM pg_catalog.pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace
            AND p.proname=ANY(__NEW_FUNCTIONS__))
        OR EXISTS (SELECT FROM pg_catalog.pg_policy p
            WHERE p.polname ~ '^(physical_|connected_broker_)')
        OR EXISTS (SELECT FROM pg_catalog.pg_trigger t
            WHERE NOT t.tgisinternal AND t.tgname ~ '^(preserve_physical_|mint_callback_physical_)') THEN
        RAISE EXCEPTION 'physical callback authority exists outside its receipt';
    END IF;
END;
$physical_fresh$;

__PHYSICAL_MODULES__

DO $physical_seal$
DECLARE actor text;
BEGIN
    FOREACH actor IN ARRAY __NEW_ACTORS__ LOOP
        EXECUTE format('ALTER ROLE %I NOLOGIN PASSWORD NULL',actor);
    END LOOP;
END;
$physical_seal$;

REVOKE ALL ON FUNCTION v2_voice.pilot_request_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.pilot_request_callback_physical_connected_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.pilot_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.pilot_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea),
    v2_voice.pilot_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text) FROM v2_routing;
\endif

DO $physical_verify$
DECLARE
    actor text;
    relation regclass;
    candidate text;
    occupied boolean;
    access_mismatch boolean;
BEGIN
    IF (SELECT count(*) FROM pg_catalog.pg_authid WHERE rolname=ANY(__NEW_ROLES__))<>cardinality(__NEW_ROLES__)
        OR EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname=ANY(__NEW_ROLES__)
            AND (rolcanlogin OR rolpassword IS NOT NULL OR rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit
                 OR rolreplication OR rolbypassrls))
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname=ANY(__NEW_ROLES__))
        OR EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=ANY(__SCRATCH_ACTORS__))
        OR EXISTS (SELECT FROM pg_catalog.pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname=ANY(__NEW_FUNCTIONS__)
             AND (p.prosrc ~ '\mv2_[a-z0-9_]+_qa\M|\mppv2_offer_qa_'
                  OR has_function_privilege('v2_routing',p.oid,'EXECUTE')
                  OR EXISTS (SELECT FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a
                      WHERE a.grantee=0 OR (a.is_grantable AND a.grantee<>p.proowner))))
        OR (SELECT count(DISTINCT p.proname) FROM pg_catalog.pg_proc p
            WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname=ANY(__NEW_FUNCTIONS__))<>cardinality(__NEW_FUNCTIONS__)
        OR has_function_privilege('v2_routing','v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE') THEN
        RAISE EXCEPTION 'physical callback roles or function scope is not sealed';
    END IF;
    WITH expected(function_name,actor_name) AS (VALUES
        ('resolve_callback_physical_park_proof','v2_callback_physical_park_proof_runtime_local'),
        ('pilot_record_callback_physical_park_proof','v2_callback_physical_park_proof_runtime_local'),
        ('pilot_issue_callback_physical_bridge_grant','v2_callback_physical_bridge_grant_runtime_local'),
        ('pilot_record_callback_physical_pickup_evidence','v2_callback_pickup_native_witness_local'),
        ('pilot_record_callback_physical_pickup_evidence','v2_callback_pickup_station_media_local'),
        ('pilot_record_callback_physical_pickup_evidence','v2_callback_pickup_recipient_media_local'),
        ('pilot_project_callback_physical_pickup','v2_callback_pickup_physical_runtime_local'),
        ('pilot_callback_connected_broker_key','v2_callback_connected_broker_local'),
        ('pilot_claim_callback_physical_connected','v2_callback_connected_broker_local'),
        ('pilot_confirm_callback_physical_connected','v2_callback_connected_broker_local'),
        ('pilot_read_callback_physical_connected','v2_callback_browser_link_runtime'),
        ('pilot_claim_callback_physical_end','v2_callback_physical_end_worker_local'),
        ('pilot_claim_callback_physical_connected_end','v2_callback_physical_end_worker_local'),
        ('pilot_next_callback_physical_end','v2_callback_physical_end_worker_local'),
        ('resolve_callback_physical_terminal_signer','v2_callback_physical_terminal_report_runtime_local'),
        ('pilot_record_callback_physical_terminal_pair','v2_callback_physical_terminal_report_runtime_local'),
        ('pilot_project_callback_physical_wrap_up','v2_callback_physical_terminal_wrap_runtime_local')
    )
    SELECT EXISTS (
        SELECT FROM pg_catalog.pg_proc p CROSS JOIN unnest(__NEW_ACTORS__ ||
            ARRAY['v2_callback_browser_link_runtime','v2_callback_browser_link_control']) AS runtime(actor_name)
        WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname=ANY(__NEW_FUNCTIONS__)
          AND has_function_privilege(runtime.actor_name,p.oid,'EXECUTE') IS DISTINCT FROM
              (p.prosecdef AND EXISTS (SELECT FROM expected e WHERE (e.function_name,e.actor_name)=(p.proname,runtime.actor_name)))
    ) INTO access_mismatch;
    IF access_mismatch THEN RAISE EXCEPTION 'physical callback actor entrypoint privileges changed'; END IF;
    FOREACH actor IN ARRAY __NEW_ROLES__ || ARRAY['v2_callback_browser_link_definer'] LOOP
        IF has_schema_privilege(actor,'v2_voice','CREATE') THEN
            RAISE EXCEPTION 'physical callback authority can create objects: %',actor;
        END IF;
    END LOOP;
    FOREACH candidate IN ARRAY __NEW_TABLES__ LOOP
        relation := to_regclass(candidate);
        -- The reviewed Park module enables RLS but leaves its dedicated
        -- table owner able to provision the three Park relations.
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_class c WHERE c.oid=relation AND c.relkind='r'
                AND c.relowner='v2_schema_owner'::regrole AND c.relrowsecurity
                AND c.relforcerowsecurity=(candidate NOT IN ('v2_voice.callback_physical_park_proof_preparations',
                    'v2_voice.callback_physical_park_proofs','v2_voice.callback_physical_park_proof_sequences'))
                AND NOT EXISTS (SELECT FROM aclexplode(c.relacl) a WHERE a.grantee=0)
                AND NOT EXISTS (SELECT FROM pg_catalog.pg_attribute col, LATERAL aclexplode(col.attacl) a
                    WHERE col.attrelid=c.oid AND a.grantee=0)) THEN
            RAISE EXCEPTION 'physical callback relation scope is not sealed: %',candidate;
        END IF;
        EXECUTE format('SELECT EXISTS (SELECT FROM %s)',relation) INTO occupied;
        IF occupied THEN RAISE EXCEPTION 'physical callback relation is occupied: %',candidate; END IF;
        FOREACH actor IN ARRAY __NEW_ACTORS__ || ARRAY['v2_routing'] LOOP
            IF has_any_column_privilege(actor,relation,'SELECT,INSERT,UPDATE,REFERENCES')
                OR has_table_privilege(actor,relation,'TRUNCATE,DELETE,TRIGGER') THEN
                RAISE EXCEPTION 'physical callback actor has direct access: % on %',actor,candidate;
            END IF;
        END LOOP;
    END LOOP;
END;
$physical_verify$;

-- The receipt includes definitions and grants for physical objects and the exact
-- shared relations referenced by their checked module bodies.
WITH relations AS (
    SELECT c.*, n.nspname||'.'||c.relname::text AS qualified_name
    FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
    WHERE n.nspname||'.'||c.relname::text=ANY(__REFERENCED_RELATIONS__)
), catalog AS (
    SELECT 'relation', qualified_name, jsonb_build_array(relkind,relowner::regrole::text,relacl,relrowsecurity,relforcerowsecurity)::text
    FROM relations
    UNION ALL
    SELECT 'column',qualified_name||'.'||a.attname::text,
        jsonb_build_array(a.attnum,a.atttypid::regtype::text,a.atttypmod,a.attnotnull,a.attacl,a.attidentity,a.attgenerated,
                          pg_get_expr(d.adbin,d.adrelid))::text
    FROM relations r JOIN pg_catalog.pg_attribute a ON a.attrelid=r.oid AND a.attnum>0 AND NOT a.attisdropped
    LEFT JOIN pg_catalog.pg_attrdef d ON (d.adrelid,d.adnum)=(a.attrelid,a.attnum)
    UNION ALL
    SELECT 'constraint',qualified_name||'.'||c.conname::text,
        jsonb_build_array(pg_get_constraintdef(c.oid),c.convalidated)::text
    FROM relations r JOIN pg_catalog.pg_constraint c ON c.conrelid=r.oid
    UNION ALL
    SELECT 'trigger',qualified_name||'.'||t.tgname::text,jsonb_build_array(pg_get_triggerdef(t.oid),t.tgenabled)::text
    FROM relations r JOIN pg_catalog.pg_trigger t ON t.tgrelid=r.oid AND NOT t.tgisinternal
    UNION ALL
    SELECT 'index',qualified_name||'.'||i.indexrelid::regclass::text,
        jsonb_build_array(pg_get_indexdef(i.indexrelid),i.indisvalid,i.indisready)::text
    FROM relations r JOIN pg_catalog.pg_index i ON i.indrelid=r.oid
    UNION ALL
    SELECT 'policy',qualified_name||'.'||p.polname::text,
        jsonb_build_array(p.polcmd,p.polpermissive,p.polroles,pg_get_expr(p.polqual,p.polrelid),
                          pg_get_expr(p.polwithcheck,p.polrelid))::text
    FROM relations r JOIN pg_catalog.pg_policy p ON p.polrelid=r.oid
    UNION ALL
    SELECT 'function',p.oid::regprocedure::text,jsonb_build_array(pg_get_functiondef(p.oid),p.proowner::regrole::text,p.proacl)::text
    FROM pg_catalog.pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname=ANY(__NEW_FUNCTIONS__)
)
SELECT encode(sha256(convert_to(string_agg(jsonb_build_array(kind,name,definition)::text,E'\n' ORDER BY kind,name,definition),'UTF8')),'hex')
    AS physical_catalog_sha256
FROM catalog AS c(kind,name,definition)
\gset

\if :physical_first
SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_sealed_physical_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    inputs_sha256 text NOT NULL CHECK (inputs_sha256 ~ '^[a-f0-9]{64}$'),
    catalog_sha256 text NOT NULL CHECK (catalog_sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_voice.callback_sealed_physical_install FROM PUBLIC,v2_routing;
INSERT INTO v2_voice.callback_sealed_physical_install(version,wrapper_sha256,inputs_sha256,catalog_sha256)
    VALUES (1,'__WRAPPER_SHA256__','__INPUTS_SHA256__',:'physical_catalog_sha256');
RESET ROLE;
\endif

SELECT set_config('app.physical_qualification_catalog',:'physical_catalog_sha256',true) AS captured_catalog \gset
DO $physical_receipt$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install
        WHERE (version,wrapper_sha256,inputs_sha256,catalog_sha256)=(1,'__WRAPPER_SHA256__','__INPUTS_SHA256__',
            current_setting('app.physical_qualification_catalog')))
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_class c WHERE c.oid='v2_voice.callback_sealed_physical_install'::regclass
            AND c.relowner='v2_schema_owner'::regrole AND NOT EXISTS (
                SELECT FROM aclexplode(c.relacl) a WHERE a.grantee<>c.relowner)) THEN
        RAISE EXCEPTION 'physical callback receipt or catalog drift';
    END IF;
END;
$physical_receipt$;
COMMIT;
