-- The local installer renders this exact installed transaction against a pinned PostgreSQL identity.
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL synchronous_commit=on;
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL client_min_messages=warning;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='5s';
SET LOCAL idle_in_transaction_session_timeout='10s';

DO $callback_routing_target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
       OR (SELECT system_identifier FROM pg_catalog.pg_control_system())<>__SYSTEM_IDENTIFIER__
       OR NOT EXISTS (SELECT FROM pg_catalog.pg_database WHERE datname=current_database() AND oid=__DATABASE_OID__) THEN
        RAISE EXCEPTION 'callback routing installation target does not match the reviewed V2 database';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(7468827104) THEN
        RAISE EXCEPTION 'installed voice route transition is busy' USING ERRCODE='55P03';
    END IF;
    IF NOT pg_catalog.pg_try_advisory_xact_lock(332033) THEN
        RAISE EXCEPTION 'installed callback authority migration is busy' USING ERRCODE='55P03';
    END IF;
END;
$callback_routing_target$;

-- Fence admission before reading idle state, and acquire the exclusive routing lock last.
LOCK TABLE v2_voice.bindings,v2_voice.calls,v2_voice.callback_station_claims IN SHARE MODE NOWAIT;
LOCK TABLE v2_voice.callback_reservations,v2_routing.outbox,v2_routing.completion_receipts IN SHARE ROW EXCLUSIVE MODE NOWAIT;
LOCK TABLE v2_routing.interactions IN ACCESS EXCLUSIVE MODE NOWAIT;

DO $callback_routing_idle$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_base_compatibility_install
           WHERE (version,sha256)=(1,'aad96a17a972804f636bf194b1e51c51aa2c4c7ed842ad0bc7c60fc8e362020d'))
       OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_station_install WHERE (version,wrapper_sha256,module_sha256)=
           (1,'b96b856e6e592a55b3b17822ea3d74013089572d7d0045b8ce0bd93e95a37783',
              'bffebc2d71dce14124c1c18e51f5218b5a4777fbf35e6c575aec5bb0e2816b8d'))
       OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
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
       OR to_regclass('v2_voice.callback_browser_intents') IS NOT NULL
       OR to_regclass('v2_voice.callback_browser_station_links') IS NOT NULL
       OR to_regclass('v2_voice.callback_physical_end_pilot_intents') IS NOT NULL
       OR to_regclass('v2_voice.callback_physical_terminal_pilot_registry') IS NOT NULL
       OR (SELECT count(*) FROM pg_catalog.pg_authid WHERE rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness')
           AND NOT rolcanlogin AND rolpassword IS NULL)<>2 THEN
        RAISE EXCEPTION 'installed callback routing requires the exact sealed Station baseline and no admitted callbacks';
    END IF;
END;
$callback_routing_idle$;

CREATE TEMP VIEW pg_temp.callback_routing_rows AS
    SELECT 'interactions' AS kind,to_jsonb(r)::text AS row_data FROM v2_routing.interactions r
    UNION ALL SELECT 'outbox',to_jsonb(r)::text FROM v2_routing.outbox r
    UNION ALL SELECT 'completion',to_jsonb(r)::text FROM v2_routing.completion_receipts r
    UNION ALL SELECT 'bindings',to_jsonb(r)::text FROM v2_voice.bindings r
    UNION ALL SELECT 'calls',to_jsonb(r)::text FROM v2_voice.calls r
    UNION ALL SELECT 'reservations',to_jsonb(r)::text FROM v2_voice.callback_reservations r
    UNION ALL SELECT 'claims',to_jsonb(r)::text FROM v2_voice.callback_station_claims r;
CREATE TEMP TABLE callback_routing_rows_before ON COMMIT DROP AS
    SELECT count(*) AS row_count,encode(sha256(convert_to(string_agg(kind||row_data,E'\n' ORDER BY kind,row_data),'UTF8')),'hex') AS hash
    FROM pg_temp.callback_routing_rows;

CREATE TEMP VIEW pg_temp.callback_routing_authority AS
    SELECT jsonb_build_array('table',c.oid::regclass::text,pg_get_userbyid(c.relowner),c.relacl,c.relrowsecurity,c.relforcerowsecurity)::text AS item
    FROM pg_class c WHERE c.oid IN ('v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass,
        'v2_routing.completion_receipts'::regclass,'v2_voice.callback_reservations'::regclass)
    UNION ALL SELECT jsonb_build_array('column',a.attrelid::regclass::text,a.attname,a.attacl)::text
    FROM pg_attribute a WHERE a.attnum>0 AND NOT a.attisdropped AND a.attrelid IN
        ('v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass,'v2_routing.completion_receipts'::regclass,'v2_voice.callback_reservations'::regclass)
    UNION ALL SELECT jsonb_build_array('policy',schemaname,tablename,policyname,permissive,roles,cmd,qual,with_check)::text
    FROM pg_policies WHERE (schemaname,tablename) IN (('v2_routing','interactions'),('v2_routing','outbox'),
        ('v2_routing','completion_receipts'),('v2_voice','callback_reservations'));
CREATE TEMP TABLE callback_routing_authority_before ON COMMIT DROP AS SELECT item FROM pg_temp.callback_routing_authority;

CREATE TEMP VIEW pg_temp.callback_routing_catalog AS
    SELECT jsonb_build_array('check',c.conname,c.convalidated,pg_get_constraintdef(c.oid))::text AS item
    FROM pg_constraint c WHERE c.conrelid='v2_routing.interactions'::regclass AND c.contype='c'
    UNION ALL SELECT jsonb_build_array('index',c.relname,i.indisvalid,i.indisready,i.indisunique,pg_get_indexdef(c.oid))::text
    FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid WHERE i.indrelid='v2_routing.interactions'::regclass
    UNION ALL SELECT jsonb_build_array('trigger',t.tgrelid::regclass::text,t.tgname,t.tgenabled,t.tgdeferrable,t.tginitdeferred,pg_get_triggerdef(t.oid))::text
    FROM pg_trigger t WHERE NOT t.tgisinternal AND t.tgrelid IN ('v2_routing.interactions'::regclass,
        'v2_routing.outbox'::regclass,'v2_routing.completion_receipts'::regclass,'v2_voice.callback_reservations'::regclass)
    UNION ALL SELECT jsonb_build_array('function',p.oid::regprocedure::text,pg_get_userbyid(p.proowner),p.proacl,pg_get_functiondef(p.oid))::text
    FROM pg_proc p WHERE p.oid IN (to_regprocedure('v2_routing.guard_callback_offer_reservation_work()'),
        to_regprocedure('v2_voice.guard_callback_reservation_lineage()'),to_regprocedure('v2_routing.check_callback_reservation_pair()'),
        to_regprocedure('v2_routing.guard_callback_offer_reservation_output()'))
    UNION ALL SELECT item FROM pg_temp.callback_routing_authority;

SELECT to_regclass('v2_routing.callback_offer_reservation_install') IS NULL AS callback_routing_first \gset
\if :callback_routing_first
DO $callback_routing_original$
BEGIN
    IF (SELECT array_agg(c.conname::text ORDER BY c.conname) FROM pg_constraint c
        WHERE c.conrelid='v2_routing.interactions'::regclass AND c.contype='c' AND c.convalidated
          AND (c.conname,pg_get_constraintdef(c.oid)) IN (
            ('interactions_state_check', 'CHECK ((state = ANY (ARRAY[''pending''::text, ''offered''::text, ''connecting''::text, ''active''::text, ''wrap_up''::text, ''completed''::text, ''abandoned''::text, ''voice_timed_out''::text, ''interrupted''::text, ''transferred''::text, ''callback_converted''::text, ''callback_waiting''::text])))'),
            ('interactions_check1', 'CHECK (((state = ''offered''::text) = (offer_expires_at IS NOT NULL)))'),
            ('callback_work_link', 'CHECK ((((work_kind = ''callback''::text) = (callback_source_id IS NOT NULL)) AND ((work_kind = ''callback''::text) = (state = ''callback_waiting''::text)) AND ((callback_source_id IS NULL) OR (callback_source_id <> id)) AND ((state <> ''callback_converted''::text) OR ((work_kind = ''standard''::text) AND (voice_deadline IS NOT NULL) AND (voice_source_id IS NULL)))))')
          )) IS DISTINCT FROM ARRAY['callback_work_link','interactions_check1','interactions_state_check'] THEN
        RAISE EXCEPTION 'installed callback routing constraint baseline changed';
    END IF;
END;
$callback_routing_original$;
SET LOCAL ROLE v2_schema_owner;
__REVIEWED_ROUTING_BODY__
CREATE TABLE v2_routing.callback_offer_reservation_install (
    version integer PRIMARY KEY CHECK (version=1),
    wrapper_sha256 text NOT NULL CHECK (wrapper_sha256 ~ '^[a-f0-9]{64}$'),
    module_sha256 text NOT NULL CHECK (module_sha256 ~ '^[a-f0-9]{64}$'),
    catalog_sha256 text NOT NULL CHECK (catalog_sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_routing.callback_offer_reservation_install FROM PUBLIC;
RESET ROLE;
INSERT INTO v2_routing.callback_offer_reservation_install (version,wrapper_sha256,module_sha256,catalog_sha256)
SELECT 1,'__WRAPPER_SHA256__','__MODULE_SHA256__',encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item),'UTF8')),'hex')
FROM pg_temp.callback_routing_catalog;
\endif

DO $callback_routing_verify$
DECLARE before_rows record;
DECLARE after_rows record;
DECLARE actual_catalog text;
BEGIN
    SELECT * INTO STRICT before_rows FROM pg_temp.callback_routing_rows_before;
    SELECT count(*) AS row_count,encode(sha256(convert_to(string_agg(kind||row_data,E'\n' ORDER BY kind,row_data),'UTF8')),'hex') AS hash
        INTO STRICT after_rows FROM pg_temp.callback_routing_rows;
    SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item),'UTF8')),'hex') INTO actual_catalog
        FROM pg_temp.callback_routing_catalog;
    IF before_rows IS DISTINCT FROM after_rows
       OR EXISTS (SELECT item FROM pg_temp.callback_routing_authority EXCEPT SELECT item FROM pg_temp.callback_routing_authority_before)
       OR EXISTS (SELECT item FROM pg_temp.callback_routing_authority_before EXCEPT SELECT item FROM pg_temp.callback_routing_authority)
       OR NOT EXISTS (SELECT FROM v2_routing.callback_offer_reservation_install WHERE (version,wrapper_sha256,module_sha256,catalog_sha256)
           =(1,'__WRAPPER_SHA256__','__MODULE_SHA256__',actual_catalog))
       OR NOT EXISTS (SELECT FROM pg_class WHERE oid='v2_routing.callback_offer_reservation_install'::regclass AND relowner='v2_schema_owner'::regrole)
       OR EXISTS (SELECT FROM pg_class c, LATERAL aclexplode(c.relacl) a
           WHERE c.oid='v2_routing.callback_offer_reservation_install'::regclass AND a.grantee<>'v2_schema_owner'::regrole)
       OR (SELECT count(*) FROM pg_constraint WHERE conrelid='v2_routing.interactions'::regclass AND convalidated
           AND conname IN ('interactions_state_check','interaction_offer_deadline','callback_work_link')
           AND strpos(pg_get_constraintdef(oid),'callback_offered')>0
           AND strpos(pg_get_constraintdef(oid),'callback_active')=0)<>3
       OR EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_routing.interactions'::regclass AND conname='interactions_check1')
       OR (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid
          WHERE i.indrelid='v2_routing.interactions'::regclass AND i.indisvalid AND i.indisready AND
            ((c.relname IN ('agent_one_open_including_connecting','agent_one_open_with_callback_delivery') AND i.indisunique)
            OR c.relname IN ('dormant_callback_work','callback_work_for_routing')))<>4
       OR (SELECT count(*) FROM pg_proc p WHERE NOT p.prosecdef AND p.proowner='v2_schema_owner'::regrole AND
          p.oid IN (to_regprocedure('v2_routing.guard_callback_offer_reservation_work()'),
            to_regprocedure('v2_voice.guard_callback_reservation_lineage()'),to_regprocedure('v2_routing.check_callback_reservation_pair()'),
            to_regprocedure('v2_routing.guard_callback_offer_reservation_output()')) AND NOT EXISTS
                (SELECT FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a WHERE a.grantee=0))<>4
       OR (SELECT count(*) FROM pg_trigger t WHERE t.tgenabled='O' AND NOT t.tgisinternal
           AND (t.tgrelid,t.tgname,t.tgdeferrable,t.tginitdeferred) IN (
             ('v2_routing.interactions'::regclass,'guard_callback_offer_reservation_work',false,false),
             ('v2_routing.interactions'::regclass,'check_callback_reserved_work',true,true),
             ('v2_voice.callback_reservations'::regclass,'guard_callback_reservation_lineage',false,false),
             ('v2_voice.callback_reservations'::regclass,'check_callback_live_reservation',true,true),
             ('v2_routing.outbox'::regclass,'guard_callback_offer_reservation_event',false,false),
             ('v2_routing.completion_receipts'::regclass,'guard_callback_offer_reservation_completion',false,false)))<>6 THEN
        RAISE EXCEPTION 'installed callback routing changed protected data or did not match its exact catalog';
    END IF;
END;
$callback_routing_verify$;

COMMIT;
