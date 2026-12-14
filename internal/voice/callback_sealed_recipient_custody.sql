-- The release runner supplies the audited database and exact ordered modules.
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
        RAISE EXCEPTION 'sealed recipient custody target or migration lock did not match';
    END IF;
END;
$target$;

SELECT to_regclass('v2_voice.callback_sealed_recipient_custody_install') IS NULL AS recipient_custody_first \gset
\if :recipient_custody_first
LOCK TABLE v2_voice.bindings,v2_voice.observations,v2_voice.calls,v2_voice.callback_reservations,
    v2_voice.callback_station_runtimes,v2_voice.callback_station_service_grants,v2_voice.callback_browser_intents,
    v2_voice.callback_browser_link_epochs,v2_voice.callback_browser_station_links IN SHARE MODE NOWAIT;
LOCK TABLE v2_voice.callback_station_claims,v2_voice.callback_station_service_intents,
    v2_voice.callback_station_service_evidence,v2_voice.callback_joined_attempts IN ACCESS EXCLUSIVE MODE NOWAIT;
\endif

DO $baseline$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_station_install WHERE
        (version,wrapper_sha256,intent_sha256,link_sha256)=(1,
        'f260dc097bdfa1d64fcf48a870dc07ef05e1037cdeee5e319ae5062fc5f81e96',
        'fb1564d749150db673eb0df78188e12e32a87a6114566f942dcf036c57fe4720',
        '91dc45372036719199e4a12ea7436e0b517f8b09dabd0097efdd34c36e6c7ace'))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_station_install WHERE (version,wrapper_sha256,module_sha256)=
        (1,'b96b856e6e592a55b3b17822ea3d74013089572d7d0045b8ce0bd93e95a37783',
           'bffebc2d71dce14124c1c18e51f5218b5a4777fbf35e6c575aec5bb0e2816b8d'))
        OR NOT EXISTS (SELECT FROM v2_routing.callback_offer_reservation_install
            WHERE (version,wrapper_sha256,module_sha256,catalog_sha256)=(1,
            'b374a1fc7135c6db55458798449cacd4b6a37a4bac966c03e7e6709b4b9ea685',
            '48815a6c9231bb9a2cd81308d1e04bd8216735ae4873616b5bee4d28b5176287',
            '76e8d54e654ec548e5a0575b9ca1bd676cbd949c70b5d88dbf3e8bc5f184344d'))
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
        OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links) THEN
        RAISE EXCEPTION 'sealed recipient custody requires the exact idle Browser Station and routing baseline';
    END IF;
END;
$baseline$;

\if :recipient_custody_first
DO $fresh$
BEGIN
    IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname IN (
        'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_recipient_eligibility_definer',
        'v2_callback_custody_witness','v2_callback_physical_custody_witness','v2_callback_custody_transfer',
        'v2_callback_physical_custody_transfer','v2_callback_custody_definer'))
        OR has_schema_privilege('v2_callback_browser_link_definer','v2_voice','CREATE')
        OR EXISTS (SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
            WHERE n.nspname='v2_voice' AND (c.relname LIKE 'callback_custody_%'
                OR c.relname LIKE 'callback_recipient_eligibilit%' OR c.relname='callback_station_park_checkpoints'))
        OR EXISTS (SELECT FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace
            WHERE n.nspname='v2_voice' AND (p.proname LIKE '%callback_custody%'
                OR p.proname LIKE '%callback_recipient_%' OR p.proname='record_callback_station_park_checkpoint'))
        OR EXISTS (SELECT FROM pg_catalog.pg_policies WHERE schemaname='v2_voice'
            AND (policyname LIKE 'callback_custody_%' OR policyname LIKE 'recipient_eligibility_%'))
        OR EXISTS (SELECT FROM pg_catalog.pg_trigger WHERE tgrelid='v2_voice.callback_joined_attempts'::regclass
            AND tgname='guard_callback_custody_join') THEN
        RAISE EXCEPTION 'sealed recipient custody found prior authority outside its receipt';
    END IF;
END;
$fresh$;

__RECIPIENT_MODULE__

__CUSTODY_MODULE__

DO $seal$
DECLARE actor text;
BEGIN
    FOREACH actor IN ARRAY ARRAY['v2_callback_park_witness','v2_callback_recipient_eligibility',
        'v2_callback_recipient_eligibility_definer','v2_callback_custody_witness','v2_callback_physical_custody_witness',
        'v2_callback_custody_transfer','v2_callback_physical_custody_transfer','v2_callback_custody_definer'] LOOP
        EXECUTE format('ALTER ROLE %I NOLOGIN PASSWORD NULL',actor);
    END LOOP;
END;
$seal$;

SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_sealed_recipient_custody_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    recipient_sha256 text NOT NULL CHECK (recipient_sha256 ~ '^[a-f0-9]{64}$'),
    custody_sha256 text NOT NULL CHECK (custody_sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_voice.callback_sealed_recipient_custody_install FROM PUBLIC,v2_routing;
INSERT INTO v2_voice.callback_sealed_recipient_custody_install(version,wrapper_sha256,recipient_sha256,custody_sha256)
    VALUES (1,'__WRAPPER_SHA256__','__RECIPIENT_SHA256__','__CUSTODY_SHA256__');
RESET ROLE;
\endif

DO $verify$
DECLARE
    recipient_definer constant text := 'v2_callback_recipient_eligibility_definer';
    custody_definer constant text := 'v2_callback_custody_definer';
    browser_definer constant text := 'v2_callback_browser_link_definer';
    witness constant text := 'v2_callback_park_witness';
    eligibility constant text := 'v2_callback_recipient_eligibility';
    custody_witness constant text := 'v2_callback_custody_witness';
    physical_witness constant text := 'v2_callback_physical_custody_witness';
    transfer constant text := 'v2_callback_custody_transfer';
    physical_transfer constant text := 'v2_callback_physical_custody_transfer';
    actors constant text[] := ARRAY[witness,eligibility,custody_witness,physical_witness,transfer,physical_transfer,'v2_routing'];
    sealed constant text[] := ARRAY[recipient_definer,custody_definer,browser_definer,witness,eligibility,custody_witness,
        physical_witness,transfer,physical_transfer,'v2_callback_browser_link_runtime','v2_callback_browser_link_control',
        'v2_callback_station_service_claim_definer','v2_callback_station_service_executor','v2_callback_station_witness',
        'v2_callback_station_service_evidence_definer'];
    relation regclass;
    actor text;
    definition record;
    occupied boolean;
BEGIN
    IF (SELECT count(*) FROM pg_catalog.pg_authid WHERE rolname=ANY(sealed))<>15
        OR EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname=ANY(sealed)
            AND (rolcanlogin OR rolpassword IS NOT NULL OR rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls))
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname=ANY(sealed))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_recipient_custody_install WHERE
            (version,wrapper_sha256,recipient_sha256,custody_sha256)=(1,'__WRAPPER_SHA256__','__RECIPIENT_SHA256__','__CUSTODY_SHA256__'))
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_class c WHERE c.oid='v2_voice.callback_sealed_recipient_custody_install'::regclass
            AND c.relowner='v2_schema_owner'::regrole AND NOT EXISTS (
                SELECT FROM pg_catalog.aclexplode(c.relacl) a WHERE a.grantee<>c.relowner))
        OR NOT EXISTS (SELECT FROM pg_catalog.pg_trigger WHERE tgrelid='v2_voice.callback_joined_attempts'::regclass
            AND tgname='guard_callback_custody_join' AND tgenabled='O'
            AND tgfoid='v2_voice.guard_callback_custody_join()'::regprocedure)
        OR has_function_privilege('v2_routing',
            'v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE') THEN
        RAISE EXCEPTION 'sealed recipient custody receipt, role isolation or join guard changed';
    END IF;
    FOREACH actor IN ARRAY sealed LOOP
        IF has_schema_privilege(actor,'v2_voice','CREATE') THEN
            RAISE EXCEPTION 'sealed callback role can create voice schema objects';
        END IF;
    END LOOP;

    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_recipient_eligibility_preparations'::regclass,
        'v2_voice.callback_station_park_checkpoints'::regclass,'v2_voice.callback_recipient_eligibilities'::regclass,
        'v2_voice.callback_custody_preparations'::regclass,'v2_voice.callback_custody_attestations'::regclass,
        'v2_voice.callback_custody_transfers'::regclass,'v2_voice.callback_custody_transfer_legs'::regclass,
        'v2_voice.callback_custody_execution_grants'::regclass] LOOP
        EXECUTE format('SELECT EXISTS (SELECT FROM %s)',relation) INTO occupied;
        IF occupied OR NOT EXISTS (SELECT FROM pg_catalog.pg_class WHERE oid=relation
            AND relowner='v2_schema_owner'::regrole AND relrowsecurity)
            OR EXISTS (SELECT FROM pg_catalog.pg_class c, LATERAL pg_catalog.aclexplode(c.relacl) a
                       WHERE c.oid=relation AND a.grantee=0) THEN
            RAISE EXCEPTION 'sealed recipient custody ledger is occupied or table isolation changed';
        END IF;
        FOREACH actor IN ARRAY actors LOOP
            IF has_any_column_privilege(actor,relation,'SELECT,INSERT,UPDATE,REFERENCES')
                OR has_table_privilege(actor,relation,'TRUNCATE,DELETE,TRIGGER') THEN
                RAISE EXCEPTION 'sealed recipient custody actor can access a protected table directly';
            END IF;
        END LOOP;
    END LOOP;

    FOR definition IN SELECT * FROM (VALUES
        ('preserve_callback_recipient_eligibility_history()','v2_bootstrap',false,ARRAY[]::text[]),
        ('preserve_callback_custody_history()','v2_bootstrap',false,ARRAY[]::text[]),
        ('callback_recipient_live_browser_scope(uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,bigint)',browser_definer,true,
            ARRAY[recipient_definer,custody_definer]),
        ('lock_callback_recipient_preparation(bytea,uuid,uuid,uuid)',recipient_definer,false,ARRAY[]::text[]),
        ('record_callback_station_park_checkpoint(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,uuid,bigint,timestamptz,timestamptz,timestamptz,bytea)',
            recipient_definer,true,ARRAY[witness]),
        ('issue_callback_recipient_eligibility(bytea,uuid,uuid,uuid,uuid,uuid,bytea)',recipient_definer,true,ARRAY[eligibility]),
        ('guard_callback_custody_join()',custody_definer,true,ARRAY[]::text[]),
        ('lock_callback_custody_preparation(bytea,uuid,uuid,uuid)',custody_definer,false,ARRAY[]::text[]),
        ('callback_custody_current(v2_voice.callback_custody_preparations,uuid)',custody_definer,false,ARRAY[]::text[]),
        ('record_callback_custody_attestation(bytea,bytea,bytea)',custody_definer,true,ARRAY[custody_witness,physical_witness]),
        ('insert_callback_custody_transfer_rows(uuid,uuid,uuid,uuid,bytea,uuid,uuid,uuid,bigint,timestamptz,timestamptz)',
            custody_definer,false,ARRAY[]::text[]),
        ('transfer_callback_custody(bytea,uuid,uuid,uuid,uuid,uuid,bytea)',custody_definer,true,ARRAY[transfer]),
        ('transfer_callback_custody_physical(bytea,uuid,uuid,uuid,uuid,uuid,bytea,uuid,bytea)',custody_definer,true,ARRAY[physical_transfer])
    ) rights(signature,owner_name,is_definer,allowed) LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_proc p WHERE p.oid=to_regprocedure('v2_voice.'||definition.signature)
                AND pg_get_userbyid(p.proowner)=definition.owner_name AND p.prosecdef=definition.is_definer
                AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a
                    WHERE a.privilege_type='EXECUTE' AND a.grantee<>p.proowner AND
                        (a.grantee=0 OR a.is_grantable OR NOT (pg_get_userbyid(a.grantee)=ANY(definition.allowed)))))
            OR has_function_privilege('v2_routing','v2_voice.'||definition.signature,'EXECUTE') THEN
            RAISE EXCEPTION 'sealed recipient custody function ownership or privileges changed: %',definition.signature;
        END IF;
        FOREACH actor IN ARRAY definition.allowed LOOP
            IF NOT has_function_privilege(actor,'v2_voice.'||definition.signature,'EXECUTE') THEN
                RAISE EXCEPTION 'sealed recipient custody function lacks its exact caller: %',definition.signature;
            END IF;
        END LOOP;
    END LOOP;
END;
$verify$;
__BEFORE_COMMIT__
COMMIT;
