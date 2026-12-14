-- Transaction template. The local runner supplies the exact target and pinned SQL.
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
        RAISE EXCEPTION 'sealed Station target or migration lock did not match';
    END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_base_compatibility_install
            WHERE (version,sha256)=(1,'aad96a17a972804f636bf194b1e51c51aa2c4c7ed842ad0bc7c60fc8e362020d'))
        OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims) THEN
        RAISE EXCEPTION 'sealed Station requires the exact installed base and an idle unconfigured callback runtime';
    END IF;
END;
$target$;

SELECT to_regclass('v2_voice.callback_sealed_station_install') IS NULL AS sealed_station_first \gset
\if :sealed_station_first
-- Take bounded locks before any global role creation.
LOCK TABLE v2_identity.users,v2_routing.queue_members,v2_routing.agent_state,
    v2_voice.bindings,v2_voice.observations,v2_voice.callback_requests,v2_voice.callback_reservations,
    v2_voice.callback_station_runtimes,v2_voice.callback_station_claims IN ACCESS EXCLUSIVE MODE;
LOCK TABLE v2_voice.calls IN SHARE MODE;
DO $fresh$
BEGIN
    IF EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims) THEN
        RAISE EXCEPTION 'sealed Station runtime changed before locking the fresh release';
    END IF;
    IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname IN (
            'v2_callback_station_service_executor','v2_callback_station_witness',
            'v2_callback_station_service_claim_definer','v2_callback_station_service_evidence_definer'))
        OR to_regclass('v2_voice.callback_joined_attempts') IS NOT NULL
        OR to_regclass('v2_voice.callback_station_service_intents') IS NOT NULL
        OR to_regclass('v2_voice.callback_station_service_grants') IS NOT NULL
        OR to_regclass('v2_voice.callback_station_service_evidence') IS NOT NULL
        OR EXISTS (SELECT FROM pg_catalog.pg_proc AS p JOIN pg_catalog.pg_namespace AS n ON n.oid=p.pronamespace
                   WHERE n.nspname='v2_voice' AND p.proname IN ('claim_callback_station_service','claim_callback_station_service_v2',
                       'record_callback_station_evidence','record_callback_station_pair','preserve_callback_station_service_intent')) THEN
        RAISE EXCEPTION 'sealed Station found pre-existing authority outside its migration receipt';
    END IF;
END;
$fresh$;

SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_joined_attempts (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    park_seq bigint NOT NULL CHECK (park_seq>0),
    park_at timestamptz NOT NULL,
    claimed_at timestamptz NOT NULL,
    bridge_claimed_at timestamptz,
    bridge_seq bigint,
    bridge_at timestamptz,
    station_terminal_seq bigint,
    station_terminal_at timestamptz,
    recipient_terminal_seq bigint,
    recipient_terminal_at timestamptz,
    final_outcome text CHECK (final_outcome IN ('bridged','no-bridge')),
    finalized_at timestamptz,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_station_claims(tenant_id,attempt_id),
    CHECK (station_leg<>recipient_leg AND station_leg<>attempt_id AND recipient_leg<>attempt_id),
    CHECK (claimed_at>=park_at AND bridge_claimed_at>=claimed_at),
    CHECK ((bridge_seq IS NULL)=(bridge_at IS NULL) AND
        (bridge_seq IS NULL OR (bridge_claimed_at IS NOT NULL AND bridge_seq>park_seq AND bridge_at>=bridge_claimed_at))),
    CHECK ((station_terminal_seq IS NULL)=(station_terminal_at IS NULL) AND
        (station_terminal_seq IS NULL OR (station_terminal_seq>park_seq AND station_terminal_at>=claimed_at))),
    CHECK ((recipient_terminal_seq IS NULL)=(recipient_terminal_at IS NULL) AND
        (recipient_terminal_seq IS NULL OR (recipient_terminal_seq>park_seq AND recipient_terminal_at>=claimed_at))),
    CHECK (station_terminal_seq<>recipient_terminal_seq),
    CHECK (station_terminal_seq>bridge_seq AND station_terminal_at>=bridge_at),
    CHECK (recipient_terminal_seq>bridge_seq AND recipient_terminal_at>=bridge_at),
    CHECK ((final_outcome IS NULL)=(finalized_at IS NULL)),
    CHECK (final_outcome IS NULL OR (station_terminal_at IS NOT NULL AND recipient_terminal_at IS NOT NULL AND
        finalized_at>=greatest(station_terminal_at,recipient_terminal_at) AND (final_outcome='bridged')=(bridge_seq IS NOT NULL)))
);
ALTER TABLE v2_voice.callback_joined_attempts ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_joined_attempts FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_joined_attempts FROM PUBLIC,v2_routing;
RESET ROLE;

__STATION_SERVICE_MODULE__

ALTER ROLE v2_callback_station_service_executor NOLOGIN PASSWORD NULL;
ALTER ROLE v2_callback_station_witness NOLOGIN PASSWORD NULL;
SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_sealed_station_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    module_sha256 text NOT NULL CHECK (module_sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_voice.callback_sealed_station_install FROM PUBLIC;
INSERT INTO v2_voice.callback_sealed_station_install (version,wrapper_sha256,module_sha256)
    VALUES (1,'__WRAPPER_SHA256__','__MODULE_SHA256__');
RESET ROLE;
\endif

DO $verify$
DECLARE
    claim_role constant text := 'v2_callback_station_service_executor';
    evidence_role constant text := 'v2_callback_station_witness';
    claim_definer constant text := 'v2_callback_station_service_claim_definer';
    evidence_definer constant text := 'v2_callback_station_service_evidence_definer';
    private_roles constant text[] := ARRAY[claim_role,evidence_role,claim_definer,evidence_definer];
    definition record;
    actor text;
    relation regclass;
BEGIN
    IF (SELECT count(*) FROM pg_catalog.pg_roles WHERE rolname=ANY(private_roles))<>4
        OR EXISTS (SELECT FROM pg_catalog.pg_authid WHERE rolname=ANY(private_roles)
            AND (rolcanlogin OR rolpassword IS NOT NULL OR rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls))
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname=ANY(private_roles))
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_station_install WHERE (version,wrapper_sha256,module_sha256)
            =(1,'__WRAPPER_SHA256__','__MODULE_SHA256__'))
        OR EXISTS (SELECT FROM v2_voice.callback_joined_attempts)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_intents)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_evidence) THEN
        RAISE EXCEPTION 'sealed Station role, receipt or empty enrollment verification failed';
    END IF;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_joined_attempts'::regclass,'v2_voice.callback_station_service_intents'::regclass,
        'v2_voice.callback_station_service_grants'::regclass,'v2_voice.callback_station_service_evidence'::regclass] LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_class WHERE oid=relation AND relowner='v2_schema_owner'::regrole AND relrowsecurity)
            OR EXISTS (SELECT FROM pg_catalog.pg_class AS c, LATERAL pg_catalog.aclexplode(c.relacl) AS a
                       WHERE c.oid=relation AND a.grantee=0) THEN
            RAISE EXCEPTION 'sealed Station table ownership or row security changed';
        END IF;
        FOREACH actor IN ARRAY ARRAY[claim_role,evidence_role,'v2_routing'] LOOP
            IF has_any_column_privilege(actor,relation,'SELECT,INSERT,UPDATE,REFERENCES')
                OR has_table_privilege(actor,relation,'TRUNCATE,DELETE,TRIGGER') THEN
                RAISE EXCEPTION 'sealed Station actor has direct protected table privileges';
            END IF;
        END LOOP;
    END LOOP;
    FOR definition IN SELECT * FROM (VALUES
        ('v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid)',claim_role,evidence_role,claim_definer),
        ('v2_voice.claim_callback_station_service(bytea,uuid,uuid,uuid,uuid,bigint,bytea)',claim_role,evidence_role,claim_definer),
        ('v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid)',claim_role,evidence_role,claim_definer),
        ('v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea)',claim_role,evidence_role,claim_definer),
        ('v2_voice.record_callback_station_evidence(bytea,uuid,uuid,uuid,text,uuid,bigint,timestamptz,bytea)',evidence_role,claim_role,evidence_definer),
        ('v2_voice.record_callback_station_pair(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,timestamptz,bigint,timestamptz,bytea)',evidence_role,claim_role,evidence_definer)
    ) AS rights(signature,allowed,denied,owner_name) LOOP
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_proc AS p WHERE p.oid=to_regprocedure(definition.signature)
                AND pg_get_userbyid(p.proowner)=definition.owner_name AND p.prosecdef
                AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) AS a WHERE a.grantee=0))
            OR NOT has_function_privilege(definition.allowed,definition.signature,'EXECUTE')
            OR has_function_privilege(definition.denied,definition.signature,'EXECUTE')
            OR has_function_privilege('v2_routing',definition.signature,'EXECUTE') THEN
            RAISE EXCEPTION 'sealed Station function owner or privileges changed';
        END IF;
    END LOOP;
    IF NOT (SELECT relforcerowsecurity FROM pg_catalog.pg_class WHERE oid='v2_voice.callback_joined_attempts'::regclass)
        OR has_schema_privilege(claim_definer,'v2_voice','CREATE') OR has_schema_privilege(evidence_definer,'v2_voice','CREATE') THEN
        RAISE EXCEPTION 'sealed Station forced isolation or temporary schema grant changed';
    END IF;
END;
$verify$;
__BEFORE_COMMIT__
COMMIT;
