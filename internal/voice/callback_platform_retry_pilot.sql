-- Disposable, confirmed pre-forward callback platform faults. Install after due deferral.
DO $roles$
DECLARE
    name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'platform callback retry requires a disposable callback database';
    END IF;
    FOREACH name IN ARRAY ARRAY['v2_callback_platform_fault_report_runtime_qa','v2_callback_platform_fault_apply_runtime_qa',
        'v2_callback_platform_fault_report_executor','v2_callback_platform_fault_apply_executor'] LOOP
        login_role := name IN ('v2_callback_platform_fault_report_runtime_qa','v2_callback_platform_fault_apply_runtime_qa');
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=name
                AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r ON r.oid IN (m.roleid,m.member)
                WHERE r.rolname=name) THEN RAISE EXCEPTION 'unexpected platform callback retry role privileges'; END IF;
    END LOOP;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_platform_retry_pilot_policy (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    retry_minutes integer NOT NULL DEFAULT 5 CHECK (retry_minutes BETWEEN 1 AND 10080),
    max_platform_faults integer NOT NULL DEFAULT 3 CHECK (max_platform_faults BETWEEN 1 AND 10),
    PRIMARY KEY (tenant_id,interaction_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_voice.callback_requests(tenant_id,callback_task)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_platform_retry_pilot_preparations (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    reserved_revision bigint NOT NULL CHECK (reserved_revision BETWEEN 2 AND 9223372036854775805),
    request_id uuid NOT NULL,
    stage text NOT NULL CHECK (stage IN ('trunk_lookup_failed','telephony_link_unavailable_before_forward','origination_rejected_before_forward')),
    report_leaf_fingerprint bytea NOT NULL CHECK (octet_length(report_leaf_fingerprint)=32),
    apply_leaf_fingerprint bytea NOT NULL CHECK (octet_length(apply_leaf_fingerprint)=32),
    report_role_oid oid NOT NULL DEFAULT (pg_catalog.to_regrole('v2_callback_platform_fault_report_runtime_qa')::oid),
    apply_role_oid oid NOT NULL DEFAULT (pg_catalog.to_regrole('v2_callback_platform_fault_apply_runtime_qa')::oid),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_voice.callback_platform_retry_pilot_policy(tenant_id,interaction_id),
    CHECK ('00000000-0000-0000-0000-000000000000'::uuid NOT IN (tenant_id,attempt_id,interaction_id,request_id)),
    CHECK (report_role_oid<>apply_role_oid AND report_leaf_fingerprint<>apply_leaf_fingerprint
        AND report_leaf_fingerprint<>decode(repeat('00',32),'hex') AND apply_leaf_fingerprint<>decode(repeat('00',32),'hex')),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_platform_fault_pilot_reports (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    reserved_revision bigint NOT NULL,
    request_id uuid NOT NULL,
    stage text NOT NULL CHECK (stage IN ('trunk_lookup_failed','telephony_link_unavailable_before_forward','origination_rejected_before_forward')),
    observed_at timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL,
    canonical_body bytea NOT NULL CHECK (octet_length(canonical_body) BETWEEN 1 AND 1024),
    digest bytea NOT NULL CHECK (octet_length(digest)=32 AND digest=sha256(canonical_body)),
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_platform_retry_pilot_preparations(tenant_id,attempt_id),
    CHECK (isfinite(observed_at) AND isfinite(recorded_at) AND observed_at<=recorded_at)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_platform_retry_pilot_episodes (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    source_task uuid NOT NULL,
    queue_id uuid NOT NULL,
    binding uuid NOT NULL,
    agent_id uuid NOT NULL,
    original_enqueued_at timestamptz NOT NULL CHECK (isfinite(original_enqueued_at)),
    with_report_digest bytea NOT NULL,
    from_revision bigint NOT NULL CHECK (from_revision BETWEEN 2 AND 9223372036854775805),
    revision bigint NOT NULL CHECK (revision-1=from_revision),
    platform_fault_count integer NOT NULL CHECK (platform_fault_count>0),
    max_platform_faults integer NOT NULL CHECK (max_platform_faults BETWEEN 1 AND 10 AND platform_fault_count<=max_platform_faults),
    retry_minutes integer NOT NULL CHECK (retry_minutes BETWEEN 1 AND 10080),
    reason_code text NOT NULL DEFAULT 'callback_platform_fault' CHECK (reason_code='callback_platform_fault'),
    delay_source text NOT NULL DEFAULT 'platform_fault' CHECK (delay_source='platform_fault'),
    interaction_state text NOT NULL CHECK (interaction_state IN ('callback_deferred','callback_platform_exhausted')),
    applied_at timestamptz NOT NULL CHECK (isfinite(applied_at)),
    due_at timestamptz,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,interaction_id,platform_fault_count),
    FOREIGN KEY (tenant_id,attempt_id,with_report_digest) REFERENCES v2_voice.callback_platform_fault_pilot_reports(tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_voice.callback_platform_retry_pilot_policy(tenant_id,interaction_id),
    CHECK ((interaction_state='callback_deferred')=(platform_fault_count<max_platform_faults)
        AND (due_at IS NOT NULL)=(interaction_state='callback_deferred')
        AND (due_at IS NULL OR due_at=applied_at+make_interval(mins=>retry_minutes)))
);

ALTER TABLE v2_voice.callback_deferral_pilot_sources DROP CONSTRAINT IF EXISTS callback_deferral_pilot_sources_source_kind_check;
ALTER TABLE v2_voice.callback_deferral_pilot_sources ADD CONSTRAINT callback_deferral_pilot_sources_source_kind_check
    CHECK (source_kind IN ('no_answer','manual','platform_fault'));
ALTER TABLE v2_voice.callback_deferral_pilot_sources ADD COLUMN IF NOT EXISTS platform_fault_attempt uuid
    GENERATED ALWAYS AS (CASE WHEN source_kind='platform_fault' THEN attempt_id END) STORED;
DO $source$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_voice.callback_deferral_pilot_sources'::regclass
        AND conname='callback_deferral_platform_fault_source_fk') THEN
        ALTER TABLE v2_voice.callback_deferral_pilot_sources ADD CONSTRAINT callback_deferral_platform_fault_source_fk
            FOREIGN KEY (tenant_id,platform_fault_attempt) REFERENCES v2_voice.callback_platform_retry_pilot_episodes(tenant_id,attempt_id);
    END IF;
END;
$source$;

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_platform_retry_pilot() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    IF TG_TABLE_NAME='callback_platform_retry_pilot_preparations' AND TG_OP='UPDATE'
        AND (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'platform callback retry evidence is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_platform_retry_pilot() FROM PUBLIC;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_platform_fault_report_runtime_qa,v2_callback_platform_fault_apply_runtime_qa,
    v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT USAGE ON SCHEMA v2_routing,v2_identity TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea)
    TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT EXECUTE ON FUNCTION v2_voice.enqueue_callback_deferral_pilot(uuid,uuid,uuid) TO v2_callback_platform_fault_apply_executor;

DO $tables$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_platform_retry_pilot_policy'::regclass,'v2_voice.callback_platform_retry_pilot_preparations'::regclass,
        'v2_voice.callback_platform_fault_pilot_reports'::regclass,'v2_voice.callback_platform_retry_pilot_episodes'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_platform_fault_report_runtime_qa,v2_callback_platform_fault_apply_runtime_qa',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_platform_retry_rows ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_platform_retry_rows BEFORE UPDATE OR DELETE ON %s FOR EACH ROW
            EXECUTE FUNCTION v2_voice.preserve_callback_platform_retry_pilot()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_platform_retry_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_platform_retry_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT
            EXECUTE FUNCTION v2_voice.preserve_callback_platform_retry_pilot()',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_platform_retry_pilot_policy'::regclass,'v2_voice.callback_platform_retry_pilot_preparations'::regclass,
        'v2_voice.callback_platform_fault_pilot_reports'::regclass,'v2_voice.callback_platform_retry_pilot_episodes'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.callback_requests'::regclass,'v2_voice.bindings'::regclass,
        'v2_voice.callback_deferral_pilot_sources'::regclass,'v2_voice.callback_deferral_pilot_transitions'::regclass,
        'v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass,'v2_routing.agent_state'::regclass,'v2_routing.queue_members'::regclass,
        to_regclass('v2_voice.callback_station_service_intents')] LOOP
        IF relation IS NULL THEN CONTINUE; END IF;
        EXECUTE format('DROP POLICY IF EXISTS platform_retry_read ON %s',relation);
        EXECUTE format('CREATE POLICY platform_retry_read ON %s FOR SELECT TO v2_callback_platform_fault_report_executor,
            v2_callback_platform_fault_apply_executor USING (%s)',relation,tenant_scope);
    END LOOP;
    IF to_regclass('v2_voice.callback_station_service_intents') IS NOT NULL THEN
        GRANT SELECT (tenant_id,attempt_id,claimed_at) ON v2_voice.callback_station_service_intents
            TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
    END IF;
END;
$tables$;

GRANT SELECT ON v2_voice.callback_platform_retry_pilot_policy,v2_voice.callback_platform_retry_pilot_preparations,
    v2_voice.callback_platform_fault_pilot_reports TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT UPDATE (enabled) ON v2_voice.callback_platform_retry_pilot_preparations
    TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT INSERT ON v2_voice.callback_platform_fault_pilot_reports TO v2_callback_platform_fault_report_executor;
GRANT SELECT,INSERT ON v2_voice.callback_platform_retry_pilot_episodes TO v2_callback_platform_fault_apply_executor;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_station_claims,v2_voice.callback_joined_attempts
    TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT SELECT (tenant_id,attempt_id,interaction_id,agent_id,queue_id,binding,offer_revision,session_hash,state,deadline)
    ON v2_voice.callback_reservations TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT SELECT (tenant_id,id,queue_id,binding,source_task,callback_task,call_id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),UPDATE (enabled)
    ON v2_voice.bindings TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT SELECT (tenant_id,id,queue_id,external_id,state,work_kind,callback_source_id,enqueued_at,revision,assigned_agent_id,offer_expires_at)
    ON v2_routing.interactions TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT SELECT (tenant_id,agent_id,available) ON v2_routing.agent_state TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT SELECT (tenant_id,queue_id,agent_id) ON v2_routing.queue_members TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
GRANT SELECT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_platform_fault_apply_executor;
GRANT UPDATE (state) ON v2_voice.callback_reservations TO v2_callback_platform_fault_apply_executor;
GRANT UPDATE (state,revision,assigned_agent_id) ON v2_routing.interactions TO v2_callback_platform_fault_apply_executor;
GRANT UPDATE (idle_since) ON v2_routing.agent_state TO v2_callback_platform_fault_apply_executor;
GRANT INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_platform_fault_apply_executor;
GRANT SELECT ON v2_voice.callback_deferral_pilot_sources,v2_voice.callback_deferral_pilot_transitions TO v2_callback_platform_fault_apply_executor;

DROP POLICY IF EXISTS platform_retry_preparation_lock ON v2_voice.callback_platform_retry_pilot_preparations;
CREATE POLICY platform_retry_preparation_lock ON v2_voice.callback_platform_retry_pilot_preparations FOR UPDATE
    TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS platform_retry_binding_lock ON v2_voice.bindings;
CREATE POLICY platform_retry_binding_lock ON v2_voice.bindings FOR UPDATE TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS platform_retry_report_write ON v2_voice.callback_platform_fault_pilot_reports;
CREATE POLICY platform_retry_report_write ON v2_voice.callback_platform_fault_pilot_reports FOR INSERT TO v2_callback_platform_fault_report_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS platform_retry_episode_write ON v2_voice.callback_platform_retry_pilot_episodes;
CREATE POLICY platform_retry_episode_write ON v2_voice.callback_platform_retry_pilot_episodes FOR INSERT TO v2_callback_platform_fault_apply_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS platform_retry_reservation_transition ON v2_voice.callback_reservations;
CREATE POLICY platform_retry_reservation_transition ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_platform_fault_apply_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='platform_fault');
DROP POLICY IF EXISTS platform_retry_work_transition ON v2_routing.interactions;
CREATE POLICY platform_retry_work_transition ON v2_routing.interactions FOR UPDATE TO v2_callback_platform_fault_apply_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback'
        AND state IN ('callback_deferred','callback_platform_exhausted') AND assigned_agent_id IS NULL AND offer_expires_at IS NULL);
DROP POLICY IF EXISTS platform_retry_agent_idle ON v2_routing.agent_state;
CREATE POLICY platform_retry_agent_idle ON v2_routing.agent_state FOR UPDATE TO v2_callback_platform_fault_apply_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND available)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND available);
DROP POLICY IF EXISTS platform_retry_event_write ON v2_routing.outbox;
CREATE POLICY platform_retry_event_write ON v2_routing.outbox FOR INSERT TO v2_callback_platform_fault_apply_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND agent_id IS NOT NULL
        AND event_kind IN ('interaction.callback_platform_fault_deferred','interaction.callback_platform_exhausted'));

CREATE OR REPLACE FUNCTION v2_voice.lock_callback_platform_retry_pilot(p_leaf bytea,p_tenant uuid,p_attempt uuid)
RETURNS SETOF v2_voice.callback_platform_retry_pilot_preparations
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $lock$
DECLARE
    reporting boolean := SESSION_USER='v2_callback_platform_fault_report_runtime_qa';
    caller_oid oid;
BEGIN
    IF SESSION_USER NOT IN ('v2_callback_platform_fault_report_runtime_qa','v2_callback_platform_fault_apply_runtime_qa')
        OR current_setting('transaction_isolation')<>'read committed' OR coalesce(octet_length(p_leaf),0)<>32
        OR p_tenant IS NULL OR p_attempt IS NULL THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_platform_retry_pilot_preparations AS p
        WHERE (p.tenant_id,p.attempt_id)=(p_tenant,p_attempt) AND p.enabled
          AND (p_leaf,caller_oid)=(CASE WHEN reporting THEN p.report_leaf_fingerprint ELSE p.apply_leaf_fingerprint END,
                                  CASE WHEN reporting THEN p.report_role_oid ELSE p.apply_role_oid END)
          AND clock_timestamp()>=p.not_before AND clock_timestamp()<p.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    RETURN QUERY SELECT p.* FROM v2_voice.callback_platform_retry_pilot_preparations AS p
        WHERE (p.tenant_id,p.attempt_id)=(p_tenant,p_attempt) AND p.enabled
          AND (p_leaf,caller_oid)=(CASE WHEN reporting THEN p.report_leaf_fingerprint ELSE p.apply_leaf_fingerprint END,
                                  CASE WHEN reporting THEN p.report_role_oid ELSE p.apply_role_oid END)
          AND clock_timestamp()>=p.not_before AND clock_timestamp()<p.not_after FOR SHARE OF p;
END;
$lock$;

-- Both callers hold the same routing tenant lock as reserve and claim.
-- No station claim is necessary but never sufficient evidence of a fault.
CREATE OR REPLACE FUNCTION v2_voice.callback_platform_retry_pilot_held(p v2_voice.callback_platform_retry_pilot_preparations)
RETURNS TABLE(agent_id uuid,session_hash bytea,queue_id uuid,binding uuid,source_task uuid,original_enqueued_at timestamptz,
    reservation_deadline timestamptz,inbound_ended_at timestamptz,retry_minutes integer,max_platform_faults integer)
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $held$
BEGIN
    IF (p).tenant_id IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN RETURN; END IF;
    IF to_regclass('v2_voice.callback_station_service_intents') IS NOT NULL THEN
        IF EXISTS (SELECT FROM v2_voice.callback_station_service_intents AS i
            WHERE (i.tenant_id,i.attempt_id)=((p).tenant_id,(p).attempt_id) AND i.claimed_at IS NOT NULL) THEN RETURN; END IF;
    END IF;
    RETURN QUERY SELECT r.agent_id,r.session_hash,r.queue_id,r.binding,q.source_task,i.enqueued_at,r.deadline,q.inbound_ended_at,
        policy.retry_minutes,policy.max_platform_faults
    FROM v2_voice.callback_reservations AS r
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
    JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.binding,i.callback_source_id)
    JOIN v2_routing.interactions AS src ON (src.tenant_id,src.id,src.queue_id)=(r.tenant_id,q.source_task,r.queue_id)
    JOIN v2_voice.callback_platform_retry_pilot_policy AS policy ON (policy.tenant_id,policy.interaction_id)=(r.tenant_id,r.interaction_id)
    JOIN v2_voice.bindings AS b ON (b.tenant_id,b.generation,b.queue_id)=(r.tenant_id,r.binding,r.queue_id)
    JOIN v2_routing.agent_state AS a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
    JOIN v2_routing.queue_members AS m ON (m.tenant_id,m.queue_id,m.agent_id)=(r.tenant_id,r.queue_id,r.agent_id)
    WHERE (r.tenant_id,r.attempt_id,r.interaction_id,i.revision)=((p).tenant_id,(p).attempt_id,(p).interaction_id,(p).reserved_revision)
      AND r.state='reserved' AND i.state='callback_reserved' AND i.work_kind='callback' AND i.offer_expires_at IS NULL
      AND r.offer_revision=i.revision-1 AND clock_timestamp()<r.deadline AND a.available
      AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
      AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL AND i.external_id='callback:' || q.id::text
      AND src.state='callback_converted' AND src.work_kind='standard' AND src.external_id='voice:' || q.call_id::text
      AND src.enqueued_at=i.enqueued_at AND isfinite(src.enqueued_at)
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims AS c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts AS j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
      AND v2_identity.lock_agent_session(r.tenant_id,r.agent_id,r.session_hash)
    FOR SHARE OF b;
END;
$held$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_record_callback_platform_fault(p_leaf bytea,p_body bytea,p_digest bytea)
RETURNS TABLE(outcome text,digest bytea,recorded_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $report$
DECLARE
    body jsonb;
    tenant uuid;
    attempt uuid;
    interaction uuid;
    revision bigint;
    report_request uuid;
    fault_stage text;
    observed timestamptz;
    clock_text text;
    expected bytea;
    now_at timestamptz;
    cutoff timestamptz;
    prep v2_voice.callback_platform_retry_pilot_preparations%ROWTYPE;
    saved v2_voice.callback_platform_fault_pilot_reports%ROWTYPE;
    held record;
BEGIN
    IF SESSION_USER<>'v2_callback_platform_fault_report_runtime_qa' OR coalesce(octet_length(p_body),0) NOT BETWEEN 1 AND 1024
        OR p_digest IS DISTINCT FROM sha256(p_body) THEN RETURN; END IF;
    BEGIN
        body := convert_from(p_body,'UTF8')::jsonb;
        tenant := (body->>'tenant')::uuid;
        attempt := (body->>'attempt')::uuid;
        interaction := (body->>'interaction')::uuid;
        revision := (body->>'revision')::bigint;
        report_request := (body->>'request')::uuid;
        fault_stage := body->>'stage';
        observed := (body->>'observedAt')::timestamptz;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    IF tenant IS NULL OR attempt IS NULL OR interaction IS NULL OR report_request IS NULL OR coalesce(revision,0)<2
        OR coalesce(fault_stage,'') NOT IN ('trunk_lookup_failed','telephony_link_unavailable_before_forward','origination_rejected_before_forward')
        OR observed IS NULL OR NOT isfinite(observed) OR observed<='1970-01-01T00:00:00Z'::timestamptz
        OR observed>='10000-01-01 00:00:00+00'::timestamptz THEN RETURN; END IF;
    clock_text := rtrim(rtrim(to_char(observed AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US'),'0'),'.') || 'Z';
    expected := convert_to(regexp_replace(json_build_object('tenant',tenant,'attempt',attempt,'interaction',interaction,'revision',revision,
        'request',report_request,'stage',fault_stage,'observedAt',clock_text)::text,'[[:space:]]','','g'),'UTF8');
    IF p_body<>expected THEN RETURN; END IF;

    SELECT a.* INTO prep FROM v2_voice.lock_callback_platform_retry_pilot(p_leaf,tenant,attempt) AS a;
    IF NOT FOUND OR (prep.interaction_id,prep.reserved_revision,prep.request_id,prep.stage)
        IS DISTINCT FROM (interaction,revision,report_request,fault_stage) OR observed<prep.not_before THEN RETURN; END IF;
    SELECT r.* INTO saved FROM v2_voice.callback_platform_fault_pilot_reports AS r WHERE (r.tenant_id,r.attempt_id)=(tenant,attempt);
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after THEN RETURN; END IF;
        IF (saved.canonical_body,saved.digest)=(p_body,p_digest) THEN
            RETURN QUERY SELECT 'replayed'::text,saved.digest,saved.recorded_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::bytea,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;
    SELECT h.* INTO held FROM v2_voice.callback_platform_retry_pilot_held(prep) AS h;
    IF NOT FOUND OR observed<held.inbound_ended_at THEN RETURN; END IF;
    now_at := clock_timestamp();
    cutoff := least(prep.not_after,held.reservation_deadline);
    IF now_at<observed OR now_at<prep.not_before OR now_at>=cutoff THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_platform_fault_pilot_reports(tenant_id,attempt_id,interaction_id,reserved_revision,request_id,stage,
            observed_at,recorded_at,canonical_body,digest)
        VALUES (tenant,attempt,interaction,revision,report_request,fault_stage,observed,now_at,p_body,p_digest);
        IF NOT FOUND OR clock_timestamp()<now_at OR clock_timestamp()>=cutoff THEN RAISE SQLSTATE 'P1011'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1011' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,p_digest,now_at;
END;
$report$;

CREATE OR REPLACE FUNCTION v2_voice.callback_platform_retry_pilot_episode_exact(h v2_voice.callback_platform_retry_pilot_episodes)
RETURNS boolean LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $episode$
    SELECT (h).tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND EXISTS (
        SELECT FROM v2_voice.callback_reservations AS r
        JOIN v2_voice.callback_platform_fault_pilot_reports AS w USING (tenant_id,attempt_id)
        JOIN v2_routing.outbox AS o ON (o.tenant_id,o.interaction_id,o.revision,o.agent_id,o.occurred_at)
            =((h).tenant_id,(h).interaction_id,(h).revision,(h).agent_id,(h).applied_at)
        WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.binding,r.agent_id,r.offer_revision)
            =((h).tenant_id,(h).attempt_id,(h).interaction_id,(h).queue_id,(h).binding,(h).agent_id,(h).from_revision-1)
          AND r.state='platform_fault' AND w.digest=(h).with_report_digest AND w.reserved_revision=(h).from_revision
          AND o.event_kind=CASE WHEN (h).interaction_state='callback_deferred' THEN 'interaction.callback_platform_fault_deferred'
                               ELSE 'interaction.callback_platform_exhausted' END
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims AS c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id)))
$episode$;

CREATE OR REPLACE FUNCTION v2_voice.callback_platform_retry_pilot_current(p_tenant uuid,p_interaction uuid,p_attempt uuid)
RETURNS SETOF v2_voice.callback_deferral_pilot_outstanding
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $exact$
    SELECT h.tenant_id,h.interaction_id,h.revision,h.due_at,h.attempt_id,h.source_task,h.queue_id,h.binding,h.original_enqueued_at
    FROM v2_voice.callback_platform_retry_pilot_episodes AS h
    JOIN v2_voice.callback_platform_retry_pilot_policy AS p USING (tenant_id,interaction_id)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id)=(h.tenant_id,h.interaction_id,h.queue_id,h.source_task)
    JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)
        =(h.tenant_id,h.interaction_id,h.queue_id,h.binding,h.source_task)
    JOIN v2_routing.interactions AS src ON (src.tenant_id,src.id,src.queue_id)=(h.tenant_id,h.source_task,h.queue_id)
    WHERE (h.tenant_id,h.interaction_id,h.attempt_id)=(p_tenant,p_interaction,p_attempt) AND h.interaction_state='callback_deferred'
      AND (h.retry_minutes,h.max_platform_faults)=(p.retry_minutes,p.max_platform_faults)
      AND i.state='callback_deferred' AND i.work_kind='callback' AND i.revision=h.revision AND i.assigned_agent_id IS NULL
      AND i.offer_expires_at IS NULL AND i.enqueued_at=h.original_enqueued_at AND i.external_id='callback:' || q.id::text
      AND src.state='callback_converted' AND src.work_kind='standard' AND src.external_id='voice:' || q.call_id::text
      AND src.enqueued_at=h.original_enqueued_at AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
      AND v2_voice.callback_platform_retry_pilot_episode_exact(h)
$exact$;

CREATE OR REPLACE FUNCTION v2_voice.callback_platform_retry_pilot_schedule(p_tenant uuid,p_attempt uuid)
RETURNS TABLE(interval_seconds bigint,fault_count integer)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $schedule$
    SELECT h.retry_minutes::bigint*60,h.platform_fault_count FROM v2_voice.callback_platform_retry_pilot_episodes AS h
    WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid AND (h.tenant_id,h.attempt_id)=(p_tenant,p_attempt)
      AND h.interaction_state='callback_deferred' AND h.due_at=h.applied_at+make_interval(mins=>h.retry_minutes)
$schedule$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_apply_callback_platform_fault(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_digest bytea)
RETURNS TABLE(outcome text,platform_fault_count integer,interaction_state text,revision bigint,due_at timestamptz,occurred_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $apply$
DECLARE
    prep v2_voice.callback_platform_retry_pilot_preparations%ROWTYPE;
    report v2_voice.callback_platform_fault_pilot_reports%ROWTYPE;
    saved v2_voice.callback_platform_retry_pilot_episodes%ROWTYPE;
    held record;
    previous_count integer;
    highest_count integer;
    history_ok boolean;
    next_count integer;
    next_state text;
    next_event text;
    now_at timestamptz;
    next_due timestamptz;
    cutoff timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_platform_fault_apply_runtime_qa' OR coalesce(octet_length(p_digest),0)<>32 THEN RETURN; END IF;
    SELECT p.* INTO prep FROM v2_voice.lock_callback_platform_retry_pilot(p_leaf,p_tenant,p_attempt) AS p;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT e.* INTO saved FROM v2_voice.callback_platform_retry_pilot_episodes AS e WHERE (e.tenant_id,e.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF clock_timestamp()<prep.not_before OR clock_timestamp()>=prep.not_after
            OR NOT v2_voice.callback_platform_retry_pilot_episode_exact(saved) THEN RETURN; END IF;
        IF saved.with_report_digest=p_digest THEN
            RETURN QUERY SELECT 'replayed'::text,saved.platform_fault_count,saved.interaction_state,saved.revision,saved.due_at,saved.applied_at;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::integer,NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;
    SELECT r.* INTO report FROM v2_voice.callback_platform_fault_pilot_reports AS r WHERE (r.tenant_id,r.attempt_id)=(p_tenant,p_attempt);
    IF NOT FOUND OR (report.interaction_id,report.reserved_revision,report.request_id,report.stage)
        IS DISTINCT FROM (prep.interaction_id,prep.reserved_revision,prep.request_id,prep.stage)
        OR report.digest IS DISTINCT FROM p_digest OR report.digest IS DISTINCT FROM sha256(report.canonical_body) THEN RETURN; END IF;
    SELECT h.* INTO held FROM v2_voice.callback_platform_retry_pilot_held(prep) AS h;
    IF NOT FOUND OR EXISTS (SELECT FROM v2_routing.outbox AS o WHERE (o.tenant_id,o.interaction_id)=(p_tenant,prep.interaction_id)
        AND o.revision>prep.reserved_revision) THEN RETURN; END IF;

    SELECT count(*)::integer,coalesce(max(e.platform_fault_count),0),coalesce(bool_and(
        (e.source_task,e.original_enqueued_at,e.retry_minutes,e.max_platform_faults)=(held.source_task,held.original_enqueued_at,
            held.retry_minutes,held.max_platform_faults) AND e.interaction_state='callback_deferred' AND e.revision<prep.reserved_revision
        AND v2_voice.callback_platform_retry_pilot_episode_exact(e) AND EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_transitions AS d
            JOIN v2_voice.callback_deferral_pilot_sources AS s USING (tenant_id,attempt_id)
            JOIN v2_routing.outbox AS o ON (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)
                =(d.tenant_id,d.interaction_id,d.revision,'interaction.callback_resumed',d.occurred_at)
            WHERE (d.tenant_id,d.attempt_id,d.interaction_id,d.deferred_revision,d.due_at,d.action)
                =(e.tenant_id,e.attempt_id,e.interaction_id,e.revision,e.due_at,'resume') AND s.source_kind='platform_fault'
              AND d.revision<prep.reserved_revision AND o.agent_id IS NULL)),true)
    INTO previous_count,highest_count,history_ok
    FROM v2_voice.callback_platform_retry_pilot_episodes AS e WHERE (e.tenant_id,e.interaction_id)=(p_tenant,prep.interaction_id);
    IF NOT history_ok OR previous_count<>highest_count OR previous_count>=held.max_platform_faults THEN RETURN; END IF;
    next_count := previous_count+1;
    now_at := clock_timestamp();
    cutoff := least(prep.not_after,held.reservation_deadline);
    IF now_at<prep.not_before OR now_at<report.recorded_at OR now_at>=cutoff THEN RETURN; END IF;
    IF next_count<held.max_platform_faults THEN
        next_state := 'callback_deferred';
        next_event := 'interaction.callback_platform_fault_deferred';
        next_due := now_at+make_interval(mins=>held.retry_minutes);
    ELSE
        next_state := 'callback_platform_exhausted';
        next_event := 'interaction.callback_platform_exhausted';
    END IF;
    BEGIN
        UPDATE v2_voice.callback_reservations AS r SET state='platform_fault'
        WHERE (r.tenant_id,r.attempt_id,r.agent_id,r.interaction_id,r.session_hash,r.state)
            =(p_tenant,p_attempt,held.agent_id,prep.interaction_id,held.session_hash,'reserved');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        UPDATE v2_routing.interactions AS i SET state=next_state,assigned_agent_id=NULL,revision=prep.reserved_revision+1
        WHERE (i.tenant_id,i.id,i.assigned_agent_id,i.state,i.revision)
            =(p_tenant,prep.interaction_id,held.agent_id,'callback_reserved',prep.reserved_revision);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        UPDATE v2_routing.agent_state AS a SET idle_since=now_at WHERE (a.tenant_id,a.agent_id)=(p_tenant,held.agent_id) AND a.available;
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        INSERT INTO v2_voice.callback_platform_retry_pilot_episodes(tenant_id,attempt_id,interaction_id,source_task,queue_id,binding,agent_id,
            original_enqueued_at,with_report_digest,from_revision,revision,platform_fault_count,max_platform_faults,retry_minutes,
            interaction_state,applied_at,due_at)
        VALUES (p_tenant,p_attempt,prep.interaction_id,held.source_task,held.queue_id,held.binding,held.agent_id,held.original_enqueued_at,
            p_digest,prep.reserved_revision,prep.reserved_revision+1,next_count,held.max_platform_faults,held.retry_minutes,
            next_state,now_at,next_due);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,prep.interaction_id,prep.reserved_revision+1,next_event,held.agent_id,now_at);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        IF next_due IS NOT NULL THEN PERFORM v2_voice.enqueue_callback_deferral_pilot(p_tenant,prep.interaction_id,p_attempt); END IF;
        IF clock_timestamp()<now_at OR clock_timestamp()>=cutoff OR NOT v2_identity.lock_agent_session(p_tenant,held.agent_id,held.session_hash)
            THEN RAISE SQLSTATE 'P1011'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1011' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,next_count,next_state,prep.reserved_revision+1,next_due,now_at;
END;
$apply$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
ALTER FUNCTION v2_voice.pilot_record_callback_platform_fault(bytea,bytea,bytea) OWNER TO v2_callback_platform_fault_report_executor;
ALTER FUNCTION v2_voice.pilot_apply_callback_platform_fault(bytea,uuid,uuid,bytea) OWNER TO v2_callback_platform_fault_apply_executor;
ALTER FUNCTION v2_voice.lock_callback_platform_retry_pilot(bytea,uuid,uuid) OWNER TO v2_callback_platform_fault_apply_executor;
ALTER FUNCTION v2_voice.callback_platform_retry_pilot_held(v2_voice.callback_platform_retry_pilot_preparations) OWNER TO v2_callback_platform_fault_apply_executor;
ALTER FUNCTION v2_voice.callback_platform_retry_pilot_episode_exact(v2_voice.callback_platform_retry_pilot_episodes) OWNER TO v2_callback_platform_fault_apply_executor;
ALTER FUNCTION v2_voice.callback_platform_retry_pilot_current(uuid,uuid,uuid) OWNER TO v2_callback_platform_fault_apply_executor;
ALTER FUNCTION v2_voice.callback_platform_retry_pilot_schedule(uuid,uuid) OWNER TO v2_callback_platform_fault_apply_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_platform_fault_report_executor,v2_callback_platform_fault_apply_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_record_callback_platform_fault(bytea,bytea,bytea),
    v2_voice.pilot_apply_callback_platform_fault(bytea,uuid,uuid,bytea),v2_voice.lock_callback_platform_retry_pilot(bytea,uuid,uuid),
    v2_voice.callback_platform_retry_pilot_held(v2_voice.callback_platform_retry_pilot_preparations),
    v2_voice.callback_platform_retry_pilot_episode_exact(v2_voice.callback_platform_retry_pilot_episodes),
    v2_voice.callback_platform_retry_pilot_current(uuid,uuid,uuid),v2_voice.callback_platform_retry_pilot_schedule(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_record_callback_platform_fault(bytea,bytea,bytea) TO v2_callback_platform_fault_report_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_apply_callback_platform_fault(bytea,uuid,uuid,bytea) TO v2_callback_platform_fault_apply_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.lock_callback_platform_retry_pilot(bytea,uuid,uuid),
    v2_voice.callback_platform_retry_pilot_held(v2_voice.callback_platform_retry_pilot_preparations) TO v2_callback_platform_fault_report_executor;
GRANT EXECUTE ON FUNCTION v2_voice.callback_platform_retry_pilot_current(uuid,uuid,uuid),
    v2_voice.callback_platform_retry_pilot_schedule(uuid,uuid) TO v2_callback_deferral_mutate_executor;
