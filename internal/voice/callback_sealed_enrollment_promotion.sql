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
        OR NOT pg_catalog.pg_try_advisory_xact_lock(332033) THEN
        RAISE EXCEPTION 'sealed enrollment promotion target or migration lock did not match';
    END IF;
END;
$target$;

SELECT to_regclass('v2_voice.callback_sealed_enrollment_promotion_install') IS NULL AS enrollment_first \gset
\if :enrollment_first
LOCK TABLE v2_voice.bindings,v2_voice.calls,v2_voice.callback_browser_intents,v2_voice.callback_joined_attempts,
    v2_voice.callback_station_service_grants,v2_voice.callback_station_service_evidence IN SHARE MODE NOWAIT;
LOCK TABLE v2_voice.observations,v2_voice.callback_reservations,v2_voice.callback_requests,v2_voice.callback_station_claims,
    v2_voice.callback_station_runtimes,v2_voice.callback_station_service_intents,v2_voice.callback_browser_link_epochs,
    v2_voice.callback_browser_station_links IN ACCESS EXCLUSIVE MODE NOWAIT;
\endif

DO $baseline$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_recipient_custody_install WHERE
        (version,wrapper_sha256,recipient_sha256,custody_sha256)=(1,
        '2ccf6b50225fb870a0dce4d12084190afe1834fbfd2c12d61272484947a68170',
        'ac7f36c7c1f99b7702062d1d44d0085569dc7809137516fe5dd1fb0610026d1c',
        'bfecc05c52f9e01b32b69dc62efcf03014a1913eb5877083643670aa7479ba65'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_station_install WHERE
            (version,wrapper_sha256,intent_sha256,link_sha256)=(1,
            'f260dc097bdfa1d64fcf48a870dc07ef05e1037cdeee5e319ae5062fc5f81e96',
            'fb1564d749150db673eb0df78188e12e32a87a6114566f942dcf036c57fe4720',
            '91dc45372036719199e4a12ea7436e0b517f8b09dabd0097efdd34c36e6c7ace'))
        OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.observations WHERE opened_at IS NOT NULL AND retired_at IS NULL)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
        OR EXISTS (SELECT FROM v2_voice.callback_joined_attempts)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_evidence)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links)
        OR EXISTS (SELECT FROM v2_voice.callback_recipient_eligibility_preparations)
        OR EXISTS (SELECT FROM v2_voice.callback_custody_preparations)
        OR EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants) THEN
        RAISE EXCEPTION 'sealed enrollment promotion requires the exact idle post-custody baseline';
    END IF;
END;
$baseline$;

\if :enrollment_first
DO $fresh$
BEGIN
    IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname IN (
        'v2_callback_enrollment_executor_qa','v2_callback_enrollment_executor_local','v2_callback_enrollment_definer'))
        OR EXISTS (SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
            WHERE n.nspname='v2_voice' AND c.relname LIKE 'callback_enrollment_qa_%')
        OR EXISTS (SELECT FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace
            WHERE n.nspname='v2_voice' AND (p.proname LIKE '%callback%enrollment%' OR p.proname='pilot_callback_browser_intent'))
        OR EXISTS (SELECT FROM pg_catalog.pg_policies WHERE schemaname='v2_voice'
            AND (policyname LIKE 'enrollment_qa_%' OR policyname LIKE 'enrollment_promotion_%'))
        OR EXISTS (SELECT FROM pg_catalog.pg_trigger WHERE tgrelid='v2_voice.callback_browser_station_links'::regclass
            AND tgname='preserve_callback_enrollment_promoted_link') THEN
        RAISE EXCEPTION 'sealed enrollment promotion found prior authority outside its receipt';
    END IF;
END;
$fresh$;

__PREPARATION_MODULE__
__PROMOTION_MODULE__

SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_sealed_enrollment_promotion_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    preparation_sha256 text NOT NULL CHECK (preparation_sha256 ~ '^[a-f0-9]{64}$'),
    promotion_sha256 text NOT NULL CHECK (promotion_sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_voice.callback_sealed_enrollment_promotion_install FROM PUBLIC,v2_routing;
INSERT INTO v2_voice.callback_sealed_enrollment_promotion_install(version,wrapper_sha256,preparation_sha256,promotion_sha256)
    VALUES (1,'__WRAPPER_SHA256__','__PREPARATION_SHA256__','__PROMOTION_SHA256__');
RESET ROLE;
\endif

DO $verify$
DECLARE
    executor constant text := 'v2_callback_enrollment_executor_local';
    definer constant text := 'v2_callback_enrollment_definer';
    sealed constant text[] := ARRAY[executor,definer,
        'v2_callback_browser_link_control','v2_callback_browser_link_runtime','v2_callback_browser_link_definer',
        'v2_callback_station_service_claim_definer','v2_callback_station_service_executor','v2_callback_station_witness',
        'v2_callback_station_service_evidence_definer','v2_callback_park_witness','v2_callback_recipient_eligibility',
        'v2_callback_recipient_eligibility_definer','v2_callback_custody_witness','v2_callback_physical_custody_witness',
        'v2_callback_custody_transfer','v2_callback_physical_custody_transfer','v2_callback_custody_definer'];
    relation regclass;
    actor text;
    occupied boolean;
    definition record;
BEGIN
    IF (SELECT count(*) FROM pg_catalog.pg_authid WHERE rolname=ANY(sealed))<>17
        OR EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname='v2_callback_enrollment_executor_qa'
            OR (rolname=ANY(sealed) AND (rolcanlogin OR rolpassword IS NOT NULL OR rolsuper OR rolcreatedb OR rolcreaterole
                OR rolinherit OR rolreplication OR rolbypassrls)))
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname=ANY(sealed))
        OR has_schema_privilege(definer,'v2_voice','CREATE')
        OR has_schema_privilege(executor,'v2_voice','CREATE')
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE
            (version,wrapper_sha256,preparation_sha256,promotion_sha256)=
            (1,'__WRAPPER_SHA256__','__PREPARATION_SHA256__','__PROMOTION_SHA256__'))
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_class c
            WHERE c.oid='v2_voice.callback_sealed_enrollment_promotion_install'::regclass AND c.relowner='v2_schema_owner'::regrole
                AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(c.relacl) a WHERE a.grantee<>c.relowner))
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_trigger WHERE tgrelid='v2_voice.callback_browser_station_links'::regclass
            AND tgname='preserve_callback_enrollment_promoted_link' AND tgenabled='O' AND tgtype=19
            AND tgfoid='v2_voice.preserve_callback_enrollment_qa_promoted_link()'::regprocedure)
        OR has_function_privilege('v2_routing','v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE')
        OR NOT has_function_privilege(definer,'v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE') THEN
        RAISE EXCEPTION 'sealed enrollment roles, receipt, Browser intent isolation or link guard changed';
    END IF;

    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_enrollment_qa_authority'::regclass,
        'v2_voice.callback_enrollment_qa_receipts'::regclass,'v2_voice.callback_enrollment_qa_source_plans'::regclass,
        'v2_voice.callback_enrollment_qa_promotions'::regclass] LOOP
        EXECUTE format('SELECT EXISTS (SELECT FROM %s)',relation) INTO occupied;
        IF occupied OR NOT EXISTS (SELECT FROM pg_catalog.pg_class WHERE oid=relation AND relowner='v2_schema_owner'::regrole
            AND relrowsecurity AND relforcerowsecurity) THEN
            RAISE EXCEPTION 'sealed enrollment ledger is occupied or its ownership or forced row isolation changed';
        END IF;
        FOREACH actor IN ARRAY ARRAY[executor,'v2_routing','v2_callback_browser_link_control','v2_callback_station_service_executor'] LOOP
            IF has_any_column_privilege(actor,relation,'SELECT,INSERT,UPDATE,REFERENCES')
                OR has_table_privilege(actor,relation,'TRUNCATE,DELETE,TRIGGER') THEN
                RAISE EXCEPTION 'sealed enrollment actor can access a protected ledger directly';
            END IF;
        END LOOP;
    END LOOP;
    FOR definition IN SELECT * FROM (VALUES
        ('preserve_callback_enrollment_qa()','v2_bootstrap',false,false),
        ('pilot_prepare_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid)',definer,true,true),
        ('pilot_lookup_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid)',definer,true,true),
        ('pilot_promote_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid)',definer,true,true),
        ('pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)',definer,true,false),
        ('revoke_callback_enrollment_qa_promotion()',definer,true,false),
        ('preserve_callback_enrollment_qa_promoted_link()',definer,true,false)
    ) rights(signature,owner_name,is_definer,executor_allowed) LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_proc p WHERE p.oid=to_regprocedure('v2_voice.'||definition.signature)
                AND pg_get_userbyid(p.proowner)=definition.owner_name AND p.prosecdef=definition.is_definer
                AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a
                    WHERE a.privilege_type='EXECUTE' AND a.grantee<>p.proowner
                        AND (NOT definition.executor_allowed OR a.grantee<>executor::regrole::oid OR a.is_grantable)))
            OR has_function_privilege('v2_routing','v2_voice.'||definition.signature,'EXECUTE')
            OR has_function_privilege(executor,'v2_voice.'||definition.signature,'EXECUTE')<>definition.executor_allowed THEN
            RAISE EXCEPTION 'sealed enrollment function ownership or privileges changed: %',definition.signature;
        END IF;
    END LOOP;
END;
$verify$;
__BEFORE_COMMIT__
COMMIT;
