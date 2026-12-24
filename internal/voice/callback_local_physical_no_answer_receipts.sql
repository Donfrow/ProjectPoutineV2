-- Receipt-only qualification for physical no-answer. This catalog does not
-- settle the claim, release the reservation, or spend a customer attempt.
DO $roles$
DECLARE role_name text;
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE version=1)
        OR to_regclass('v2_voice.callback_custody_execution_grants') IS NULL
        OR to_regclass('v2_voice.callback_browser_station_links') IS NULL THEN
        RAISE EXCEPTION 'physical no-answer receipts require the installed custody and browser catalogs';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report',
        'v2_callback_no_answer_receipt_definer'] LOOP
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',role_name);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname=role_name AND
            (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
                OR (rolcanlogin AND role_name='v2_callback_no_answer_receipt_definer')))
            OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected physical no-answer receipt role';
        END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_no_answer_receipt_registry (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('station','recipient')),
    role_oid oid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32 AND leaf_fingerprint<>decode(repeat('00',32),'hex')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    capture_until timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id,kind),
    UNIQUE (tenant_id,attempt_id,role_oid),
    UNIQUE (tenant_id,attempt_id,leaf_fingerprint),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id),
    CHECK (isfinite(not_before) AND isfinite(capture_until) AND isfinite(not_after)
        AND not_before<capture_until AND capture_until<=not_after)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_local_no_answer_receipts (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('station','recipient')),
    role_oid oid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32),
    interaction_id uuid NOT NULL,
    reserved_revision bigint NOT NULL CHECK (reserved_revision>=2),
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL CHECK (recipient_leg<>station_leg),
    park_digest bytea NOT NULL CHECK (octet_length(park_digest)=32),
    custody_digest bytea NOT NULL CHECK (octet_length(custody_digest)=32),
    readiness_nonce uuid NOT NULL,
    original_deadline timestamptz NOT NULL CHECK (isfinite(original_deadline)),
    ready_until timestamptz NOT NULL CHECK (isfinite(ready_until) AND ready_until<=original_deadline),
    sequence bigint NOT NULL CHECK (sequence>0),
    terminal_raw_at timestamptz NOT NULL CHECK (isfinite(terminal_raw_at)),
    timer_at timestamptz CHECK (isfinite(timer_at)),
    progress_sequence bigint CHECK (progress_sequence>0 AND progress_sequence<sequence),
    observed_at timestamptz NOT NULL CHECK (isfinite(observed_at) AND terminal_raw_at<=observed_at),
    recorded_at timestamptz NOT NULL CHECK (isfinite(recorded_at) AND observed_at<=recorded_at),
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 4096),
    digest bytea NOT NULL CHECK (octet_length(digest)=32 AND digest=sha256(canonical_body)),
    PRIMARY KEY (tenant_id,attempt_id,kind),
    UNIQUE (switch_core,sequence),
    UNIQUE (tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,attempt_id,kind) REFERENCES v2_voice.callback_local_no_answer_receipt_registry(tenant_id,attempt_id,kind),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_custody_execution_grants(tenant_id,attempt_id),
    CHECK ((kind='recipient')=(timer_at IS NOT NULL) AND (kind='recipient')=(progress_sequence IS NOT NULL))
);
ALTER TABLE v2_voice.callback_local_no_answer_receipts
    DROP CONSTRAINT IF EXISTS no_answer_terminal_within_native_window,
    ADD CONSTRAINT no_answer_terminal_within_native_window CHECK (timer_at IS NULL
        OR (timer_at<=terminal_raw_at+interval '50 milliseconds' AND terminal_raw_at<ready_until AND observed_at>=timer_at));

CREATE OR REPLACE FUNCTION v2_voice.preserve_physical_no_answer_receipts() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    IF TG_TABLE_NAME='callback_local_no_answer_receipt_registry' AND TG_OP='UPDATE'
        AND (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'physical no-answer receipt history is immutable' USING ERRCODE='42501';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_physical_no_answer_receipts() FROM PUBLIC;

DO $policies$
DECLARE relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_local_no_answer_receipt_registry'::regclass,
        'v2_voice.callback_local_no_answer_receipts'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_local_no_answer ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_local_no_answer BEFORE UPDATE OR DELETE ON %s
            FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_physical_no_answer_receipts()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_local_no_answer_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_local_no_answer_truncate BEFORE TRUNCATE ON %s
            FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_physical_no_answer_receipts()',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_local_no_answer_receipt_registry'::regclass,
        'v2_voice.callback_local_no_answer_receipts'::regclass,'v2_voice.callback_reservations'::regclass,
        'v2_routing.interactions'::regclass,'v2_voice.callback_station_claims'::regclass,
        'v2_voice.callback_station_park_checkpoints'::regclass,'v2_voice.callback_custody_attestations'::regclass,
        'v2_voice.callback_custody_execution_grants'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_browser_station_links'::regclass,'v2_voice.callback_physical_bridge_grants'::regclass,
        'v2_voice.callback_physical_pickups'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS local_no_answer_receipt_read ON %s',relation);
        EXECUTE format('CREATE POLICY local_no_answer_receipt_read ON %s FOR SELECT TO v2_callback_no_answer_receipt_definer
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
    END LOOP;
END;
$policies$;
DROP POLICY IF EXISTS local_no_answer_registry_lock ON v2_voice.callback_local_no_answer_receipt_registry;
CREATE POLICY local_no_answer_registry_lock ON v2_voice.callback_local_no_answer_receipt_registry FOR UPDATE
    TO v2_callback_no_answer_receipt_definer USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS local_no_answer_receipt_append ON v2_voice.callback_local_no_answer_receipts;
CREATE POLICY local_no_answer_receipt_append ON v2_voice.callback_local_no_answer_receipts FOR INSERT
    TO v2_callback_no_answer_receipt_definer WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_no_answer_station_report,v2_callback_no_answer_recipient_report,
    v2_callback_no_answer_receipt_definer;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_no_answer_receipt_definer;
GRANT SELECT,UPDATE (enabled) ON v2_voice.callback_local_no_answer_receipt_registry TO v2_callback_no_answer_receipt_definer;
GRANT SELECT,INSERT ON v2_voice.callback_local_no_answer_receipts TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,deadline,state)
    ON v2_voice.callback_reservations TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,id,queue_id,assigned_agent_id,work_kind,state,revision) ON v2_routing.interactions TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,binding,queue_id,switch_core,adapter_boot,issued_at,deadline,settled_at,stop_reason)
    ON v2_voice.callback_station_claims TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,attempt_id,switch_core,station_leg,sequence,raw_at,commit_at,digest)
    ON v2_voice.callback_station_park_checkpoints TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,attempt_id,park_digest,digest)
    ON v2_voice.callback_custody_attestations TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg,custody_digest,
    readiness_nonce,granted_at,original_deadline,execute_until)
    ON v2_voice.callback_custody_execution_grants TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
    station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,adapter_boot,ready_at,ready_until)
    ON v2_voice.callback_browser_station_links TO v2_callback_no_answer_receipt_definer;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_physical_bridge_grants,v2_voice.callback_physical_pickups
    TO v2_callback_no_answer_receipt_definer;

CREATE OR REPLACE FUNCTION v2_voice.physical_no_answer_receipt_fact(body json)
RETURNS TABLE(leg uuid,sequence bigint,raw_at timestamptz)
LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $fact$
BEGIN
    IF json_typeof(body) IS DISTINCT FROM 'object' OR (SELECT count(*) FROM json_object_keys(body))<>3
        OR json_typeof(body->'leg') IS DISTINCT FROM 'string' OR json_typeof(body->'sequence') IS DISTINCT FROM 'number'
        OR json_typeof(body->'rawAt') IS DISTINCT FROM 'string' OR body->>'sequence' !~ '^[1-9][0-9]{0,18}$'
        OR body->>'rawAt' !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?Z$' THEN RETURN; END IF;
    leg := (body->>'leg')::uuid;
    sequence := (body->>'sequence')::bigint;
    raw_at := (body->>'rawAt')::timestamptz;
    IF leg::text<>body->>'leg' OR leg='00000000-0000-0000-0000-000000000000'::uuid
        OR NOT isfinite(raw_at) OR raw_at<='epoch'::timestamptz THEN RETURN; END IF;
    RETURN NEXT;
EXCEPTION WHEN data_exception THEN RETURN;
END;
$fact$;
REVOKE ALL ON FUNCTION v2_voice.physical_no_answer_receipt_fact(json) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.physical_no_answer_receipt_fact(json) TO v2_callback_no_answer_receipt_definer;

CREATE OR REPLACE FUNCTION v2_voice.installed_record_callback_no_answer(p_leaf bytea,p_tenant uuid,p_attempt uuid,
    p_runtime uuid,p_kind text,p_body bytea) RETURNS TABLE(outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $record$
DECLARE
    caller_oid oid;
    grant_window record;
    scope record;
    prior record;
    other record;
    payload json;
    expected_keys text[];
    parked record;
    progress record;
    terminal record;
    native_progress_wall bigint;
    native_progress_mono bigint;
    timer_wall bigint;
    timer_mono bigint;
    timer_at timestamptz;
    observed_at timestamptz;
    observed_number text;
    sampled_now timestamptz;
    body_digest bytea;
    event_progress_sequence bigint;
BEGIN
    IF p_kind IS NULL OR NOT ((p_kind='station' AND SESSION_USER='v2_callback_no_answer_station_report')
        OR (p_kind='recipient' AND SESSION_USER='v2_callback_no_answer_recipient_report'))
        OR current_setting('transaction_isolation')<>'read committed'
        OR p_tenant IS NULL OR p_attempt IS NULL OR p_runtime IS NULL
        OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=decode(repeat('00',32),'hex')
        OR NOT coalesce(octet_length(p_body) BETWEEN 1 AND 4096,false) THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM pg_roles WHERE oid=caller_oid AND rolcanlogin) THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry AS a
        WHERE (a.tenant_id,a.attempt_id,a.runtime_id,a.kind,a.role_oid,a.leaf_fingerprint)
            =(p_tenant,p_attempt,p_runtime,p_kind,caller_oid,p_leaf)
            AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT a.not_before,a.capture_until,a.not_after INTO grant_window FROM v2_voice.callback_local_no_answer_receipt_registry AS a
    WHERE (a.tenant_id,a.attempt_id,a.runtime_id,a.kind,a.role_oid,a.leaf_fingerprint)
        =(p_tenant,p_attempt,p_runtime,p_kind,caller_oid,p_leaf)
        AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after FOR SHARE OF a;
    IF NOT FOUND OR NOT EXISTS (SELECT FROM pg_roles WHERE oid=caller_oid AND rolcanlogin) THEN RETURN; END IF;

    body_digest := sha256(p_body);
    SELECT t.role_oid,t.leaf_fingerprint,t.runtime_id,t.digest,t.recorded_at INTO prior FROM v2_voice.callback_local_no_answer_receipts AS t
    WHERE (t.tenant_id,t.attempt_id,t.kind)=(p_tenant,p_attempt,p_kind);
    IF FOUND THEN
        IF (prior.role_oid,prior.leaf_fingerprint,prior.runtime_id) IS DISTINCT FROM (caller_oid,p_leaf,p_runtime) THEN RETURN; END IF;
        IF prior.digest<>body_digest THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        ELSE
            RETURN QUERY SELECT 'replayed'::text,prior.digest,prior.recorded_at;
        END IF;
        RETURN;
    END IF;

    SELECT c.issued_at,c.deadline,c.switch_core,c.adapter_boot,g.station_leg,g.recipient_leg,g.custody_digest,
        g.readiness_nonce,g.granted_at,l.ready_at,l.ready_until,k.sequence AS park_sequence,k.raw_at AS park_at,
        k.commit_at,k.digest AS park_digest,r.interaction_id,i.revision INTO scope
    FROM v2_voice.callback_station_claims AS c
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.binding,r.queue_id,r.deadline)
        =(c.tenant_id,c.attempt_id,c.binding,c.queue_id,c.deadline)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
    JOIN v2_voice.callback_custody_execution_grants AS g ON (g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.original_deadline)
        =(c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.deadline)
    JOIN v2_voice.callback_custody_attestations AS a ON (a.tenant_id,a.attempt_id,a.digest)=(g.tenant_id,g.attempt_id,g.custody_digest)
    JOIN v2_voice.callback_station_park_checkpoints AS k ON (k.tenant_id,k.attempt_id,k.digest,k.switch_core,k.station_leg)
        =(g.tenant_id,g.attempt_id,a.park_digest,g.switch_core,g.station_leg)
    JOIN v2_voice.callback_joined_attempts AS j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.claimed_at)
        =(g.tenant_id,g.attempt_id,g.station_leg,g.recipient_leg,k.sequence,k.commit_at,g.granted_at)
    JOIN v2_voice.callback_browser_station_links AS l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot)
        =(c.tenant_id,c.attempt_id,c.runtime_id,c.adapter_boot)
    WHERE (c.tenant_id,c.attempt_id,c.runtime_id)=(p_tenant,p_attempt,p_runtime)
        AND c.settled_at IS NULL AND (c.stop_reason IS NULL OR c.stop_reason='expired')
        AND r.state='reserved' AND i.work_kind='callback' AND i.state='callback_reserved' AND i.revision-1=r.offer_revision
        AND l.ready_at<=c.issued_at AND c.issued_at<l.ready_until AND l.ready_until<=c.deadline
        AND c.issued_at<=k.commit_at AND k.commit_at<=g.granted_at AND g.granted_at<g.execute_until
        AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
            j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
        AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants AS b WHERE (b.tenant_id,b.attempt_id)=(c.tenant_id,c.attempt_id))
        AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups AS u WHERE (u.tenant_id,u.attempt_id)=(c.tenant_id,c.attempt_id));
    IF NOT FOUND OR grant_window.capture_until>scope.deadline+interval '30 seconds' THEN RETURN; END IF;

    expected_keys := ARRAY['tenant','attempt','runtime','switchCore','adapterBoot','terminal','observedAt'];
    IF p_kind='station' THEN
        expected_keys := expected_keys || ARRAY['park','commitAt'];
    ELSE
        expected_keys := expected_keys || ARRAY['station','recipient','readinessNonce','originalDeadline','readyUntil','progress',
            'nativeProgressUtcMicros','nativeProgressMonoMicros','timerUtcMicros','timerMonoMicros','branch','cseq'];
    END IF;
    BEGIN
        payload := convert_from(p_body,'UTF8')::json;
        IF json_typeof(payload) IS DISTINCT FROM 'object'
            OR (SELECT count(*) FROM json_object_keys(payload))<>cardinality(expected_keys)
            OR NOT (payload::jsonb ?& expected_keys)
            OR (payload->>'tenant',payload->>'attempt',payload->>'runtime') IS DISTINCT FROM (p_tenant::text,p_attempt::text,p_runtime::text)
            OR (payload->>'switchCore',payload->>'adapterBoot') IS DISTINCT FROM (scope.switch_core::text,scope.adapter_boot::text)
            OR payload->>'observedAt' !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?Z$'
            THEN RETURN; END IF;
        observed_at := (payload->>'observedAt')::timestamptz;
        SELECT f.* INTO terminal FROM v2_voice.physical_no_answer_receipt_fact(payload->'terminal') AS f;
        IF NOT FOUND OR terminal.sequence<=scope.park_sequence OR terminal.raw_at<scope.granted_at
            OR observed_at IS NULL OR terminal.raw_at>observed_at OR observed_at<grant_window.not_before
            OR observed_at>=grant_window.capture_until OR observed_at>clock_timestamp() THEN RETURN; END IF;
        IF p_kind='station' THEN
            SELECT f.* INTO parked FROM v2_voice.physical_no_answer_receipt_fact(payload->'park') AS f;
            IF NOT FOUND OR json_typeof(payload->'commitAt') IS DISTINCT FROM 'string'
                OR (parked.leg,parked.sequence,parked.raw_at,(payload->>'commitAt')::timestamptz)
                IS DISTINCT FROM (scope.station_leg,scope.park_sequence,scope.park_at,scope.commit_at)
                OR terminal.leg<>scope.station_leg THEN RETURN; END IF;
        ELSE
            SELECT f.* INTO progress FROM v2_voice.physical_no_answer_receipt_fact(payload->'progress') AS f;
            IF NOT FOUND OR json_typeof(payload->'originalDeadline') IS DISTINCT FROM 'string'
                OR json_typeof(payload->'readyUntil') IS DISTINCT FROM 'string'
                OR (payload->>'station',payload->>'recipient',payload->>'readinessNonce',
                    (payload->>'originalDeadline')::timestamptz,(payload->>'readyUntil')::timestamptz)
                IS DISTINCT FROM (scope.station_leg::text,scope.recipient_leg::text,scope.readiness_nonce::text,scope.deadline,scope.ready_until)
                OR progress.leg<>scope.recipient_leg OR terminal.leg<>scope.recipient_leg
                OR progress.sequence<=scope.park_sequence OR progress.sequence>=terminal.sequence
                OR json_typeof(payload->'branch') IS DISTINCT FROM 'string' OR payload->>'branch' !~ '^z9hG4bK[A-Za-z0-9._-]{1,121}$'
                OR json_typeof(payload->'cseq') IS DISTINCT FROM 'number' OR payload->>'cseq' !~ '^[1-9][0-9]{0,9}$'
                OR (payload->>'cseq')::bigint>4294967295 THEN RETURN; END IF;
            FOREACH observed_number IN ARRAY ARRAY['nativeProgressUtcMicros','nativeProgressMonoMicros','timerUtcMicros','timerMonoMicros'] LOOP
                IF json_typeof(payload->observed_number) IS DISTINCT FROM 'number'
                    OR payload->>observed_number !~ '^[1-9][0-9]{0,18}$' THEN RETURN; END IF;
            END LOOP;
            native_progress_wall := (payload->>'nativeProgressUtcMicros')::bigint;
            native_progress_mono := (payload->>'nativeProgressMonoMicros')::bigint;
            timer_wall := (payload->>'timerUtcMicros')::bigint;
            timer_mono := (payload->>'timerMonoMicros')::bigint;
            IF native_progress_wall<extract(epoch FROM greatest(scope.granted_at,scope.ready_at))*1000000
                OR native_progress_wall>=extract(epoch FROM least(scope.deadline,scope.ready_until))*1000000-2350000
                OR timer_wall>=extract(epoch FROM least(scope.deadline,scope.ready_until))*1000000
                OR timer_mono-native_progress_mono<2000000
                OR abs((timer_wall-native_progress_wall)::numeric-(timer_mono-native_progress_mono))>2000
                OR extract(epoch FROM progress.raw_at)*1000000>timer_wall
                OR extract(epoch FROM terminal.raw_at)*1000000<greatest(native_progress_wall,timer_wall-50000)
                OR terminal.raw_at>=scope.ready_until OR extract(epoch FROM observed_at)*1000000<timer_wall THEN RETURN; END IF;
            timer_at := 'epoch'::timestamptz + (timer_wall / 1000000) * interval '1 second'
                + (timer_wall % 1000000) * interval '1 microsecond';
            event_progress_sequence := progress.sequence;
        END IF;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    SELECT t.sequence,t.terminal_raw_at,t.progress_sequence,t.timer_at,t.switch_core,t.adapter_boot,t.station_leg,t.recipient_leg,
        t.park_digest,t.custody_digest,t.readiness_nonce,t.original_deadline,t.ready_until INTO other
    FROM v2_voice.callback_local_no_answer_receipts AS t
    WHERE (t.tenant_id,t.attempt_id)=(p_tenant,p_attempt) AND t.kind<>p_kind;
    IF FOUND AND (
        (other.switch_core,other.adapter_boot,other.station_leg,other.recipient_leg,other.park_digest,other.custody_digest,
            other.readiness_nonce,other.original_deadline,other.ready_until)
            IS DISTINCT FROM (scope.switch_core,scope.adapter_boot,scope.station_leg,scope.recipient_leg,scope.park_digest,scope.custody_digest,
                scope.readiness_nonce,scope.deadline,scope.ready_until)
        OR (p_kind='station' AND (terminal.raw_at<other.timer_at OR terminal.sequence<=other.progress_sequence))
        OR (p_kind='recipient' AND (other.terminal_raw_at<timer_at OR other.sequence<=event_progress_sequence))) THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        RETURN;
    END IF;

    PERFORM set_config('synchronous_commit','on',true);
    sampled_now := clock_timestamp();
    IF sampled_now<observed_at OR sampled_now<grant_window.not_before OR sampled_now>=grant_window.not_after
        OR NOT EXISTS (SELECT FROM pg_roles WHERE oid=caller_oid AND rolcanlogin) THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_local_no_answer_receipts (tenant_id,attempt_id,runtime_id,kind,role_oid,leaf_fingerprint,
            interaction_id,reserved_revision,switch_core,adapter_boot,station_leg,recipient_leg,park_digest,custody_digest,readiness_nonce,
            original_deadline,ready_until,sequence,terminal_raw_at,timer_at,progress_sequence,observed_at,recorded_at,canonical_body,digest)
        VALUES (p_tenant,p_attempt,p_runtime,p_kind,caller_oid,p_leaf,scope.interaction_id,scope.revision,scope.switch_core,scope.adapter_boot,
            scope.station_leg,scope.recipient_leg,scope.park_digest,scope.custody_digest,scope.readiness_nonce,scope.deadline,scope.ready_until,
            terminal.sequence,terminal.raw_at,timer_at,event_progress_sequence,observed_at,sampled_now,p_body,body_digest);
    EXCEPTION WHEN unique_violation THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,body_digest,sampled_now;
END;
$record$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_no_answer_receipt_definer;
ALTER FUNCTION v2_voice.installed_record_callback_no_answer(bytea,uuid,uuid,uuid,text,bytea) OWNER TO v2_callback_no_answer_receipt_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_no_answer_receipt_definer;
REVOKE ALL ON FUNCTION v2_voice.installed_record_callback_no_answer(bytea,uuid,uuid,uuid,text,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.installed_record_callback_no_answer(bytea,uuid,uuid,uuid,text,bytea)
    TO v2_callback_no_answer_station_report,v2_callback_no_answer_recipient_report;
