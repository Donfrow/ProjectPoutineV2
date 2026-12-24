-- Installed local protected Station preflight fault. Apply after the due catalog.
DO $require$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_install WHERE version=1)
        OR to_regprocedure('v2_voice.callback_browser_station_link_allows_claim(uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,bytea)') IS NULL
        OR to_regprocedure('v2_voice.claim_callback_station_service_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea)') IS NULL THEN
        RAISE EXCEPTION 'station preflight fault requires the installed Browser Claim and deferral catalogs';
    END IF;
END;
$require$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_preflight_faults (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    request_id uuid NOT NULL,
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    browser_epoch bigint NOT NULL CHECK (browser_epoch>0),
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32),
    body_digest bytea NOT NULL CHECK (octet_length(body_digest)=32),
    stage text NOT NULL CHECK (stage='trunk_lookup_failed'),
    agent_id uuid NOT NULL,
    original_enqueued_at timestamptz NOT NULL CHECK (isfinite(original_enqueued_at)),
    observed_at timestamptz NOT NULL CHECK (isfinite(observed_at)),
    occurred_at timestamptz NOT NULL CHECK (isfinite(occurred_at) AND observed_at<=occurred_at),
    platform_fault_count integer NOT NULL CHECK (platform_fault_count BETWEEN 1 AND 100),
    max_platform_faults integer NOT NULL CHECK (max_platform_faults BETWEEN 1 AND 100 AND platform_fault_count<=max_platform_faults),
    interaction_state text NOT NULL CHECK (interaction_state IN ('callback_deferred','callback_platform_exhausted')),
    revision bigint NOT NULL CHECK (revision>=3),
    due_at timestamptz,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    UNIQUE (tenant_id,interaction_id,platform_fault_count),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_routing.interactions(tenant_id,id),
    CHECK ((interaction_state='callback_deferred')=(platform_fault_count<max_platform_faults)
        AND (interaction_state='callback_deferred')=(due_at IS NOT NULL)
        AND (due_at IS NULL OR (isfinite(due_at) AND due_at>occurred_at)))
);
ALTER TABLE v2_voice.callback_local_preflight_faults ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_local_preflight_faults FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_local_preflight_faults FROM PUBLIC;
DROP POLICY IF EXISTS installed_preflight_tenant ON v2_voice.callback_local_preflight_faults;
CREATE POLICY installed_preflight_tenant ON v2_voice.callback_local_preflight_faults TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP TRIGGER IF EXISTS preserve_local_callback_preflight_faults ON v2_voice.callback_local_preflight_faults;
CREATE TRIGGER preserve_local_callback_preflight_faults BEFORE UPDATE OR DELETE ON v2_voice.callback_local_preflight_faults
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_local_callback_deferral_history();
DROP TRIGGER IF EXISTS preserve_local_callback_preflight_faults_truncate ON v2_voice.callback_local_preflight_faults;
CREATE TRIGGER preserve_local_callback_preflight_faults_truncate BEFORE TRUNCATE ON v2_voice.callback_local_preflight_faults
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_local_callback_deferral_history();

GRANT USAGE ON SCHEMA v2_identity TO v2_callback_deferral_source_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea),
    v2_voice.callback_browser_station_link_allows_claim(uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,bytea)
    TO v2_callback_deferral_source_definer;
GRANT SELECT,INSERT ON v2_voice.callback_local_preflight_faults TO v2_callback_deferral_source_definer;
GRANT SELECT (role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after),UPDATE (enabled)
    ON v2_voice.callback_station_service_grants TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,request_id,claimed_at,claim_mode,enabled),UPDATE (enabled)
    ON v2_voice.callback_station_service_intents TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_station_claims,v2_voice.callback_joined_attempts TO v2_callback_deferral_source_definer;
GRANT SELECT (settled_at) ON v2_voice.callback_station_claims TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,adapter_boot,bound_epoch,ready_at,ready_until)
    ON v2_voice.callback_browser_station_links TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,runtime_id,binding,queue_id,switch_core,adapter_boot,observation_id,retired_at,drained_at),UPDATE (retired_at)
    ON v2_voice.callback_station_runtimes TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,binding,queue_id,id,opened_at,retired_at),UPDATE (retired_at) ON v2_voice.observations TO v2_callback_deferral_source_definer;
GRANT SELECT (offer_revision,session_hash,deadline),UPDATE (state) ON v2_voice.callback_reservations TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),UPDATE (enabled)
    ON v2_voice.bindings TO v2_callback_deferral_source_definer;
GRANT SELECT (offer_expires_at),UPDATE (state,assigned_agent_id,revision) ON v2_routing.interactions TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,agent_id,available,idle_since),UPDATE (idle_since) ON v2_routing.agent_state TO v2_callback_deferral_source_definer;
GRANT INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_deferral_source_definer;

DO $read_controls$
DECLARE relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_station_service_grants'::regclass,'v2_voice.callback_station_service_intents'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_browser_station_links'::regclass,
        'v2_voice.callback_station_runtimes'::regclass,'v2_voice.observations'::regclass,'v2_routing.agent_state'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS installed_preflight_read ON %s',relation);
        EXECUTE format('CREATE POLICY installed_preflight_read ON %s FOR SELECT TO v2_callback_deferral_source_definer
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_station_service_grants'::regclass,'v2_voice.callback_station_service_intents'::regclass,
        'v2_voice.callback_station_runtimes'::regclass,'v2_voice.observations'::regclass,'v2_voice.bindings'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS installed_preflight_lock ON %s',relation);
        EXECUTE format('CREATE POLICY installed_preflight_lock ON %s AS RESTRICTIVE FOR UPDATE TO v2_callback_deferral_source_definer
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid) WITH CHECK (false)',relation);
        EXECUTE format('DROP POLICY IF EXISTS installed_preflight_allow_lock ON %s',relation);
        EXECUTE format('CREATE POLICY installed_preflight_allow_lock ON %s FOR UPDATE TO v2_callback_deferral_source_definer
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid) WITH CHECK (false)',relation);
    END LOOP;
END;
$read_controls$;

DROP POLICY IF EXISTS installed_preflight_close_reservation ON v2_voice.callback_reservations;
CREATE POLICY installed_preflight_close_reservation ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
        AND state IN ('platform_fault_deferred','platform_fault_exhausted'));
DROP POLICY IF EXISTS installed_preflight_change_work ON v2_routing.interactions;
CREATE POLICY installed_preflight_change_work ON v2_routing.interactions FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback'
        AND state IN ('callback_deferred','callback_platform_exhausted'));
DROP POLICY IF EXISTS installed_preflight_release_agent ON v2_routing.agent_state;
CREATE POLICY installed_preflight_release_agent ON v2_routing.agent_state FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS installed_preflight_event ON v2_routing.outbox;
CREATE POLICY installed_preflight_event ON v2_routing.outbox FOR INSERT TO v2_callback_deferral_source_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND agent_id IS NOT NULL
        AND event_kind IN ('interaction.callback_platform_fault_deferred','interaction.callback_platform_exhausted'));

CREATE OR REPLACE FUNCTION v2_voice.installed_record_apply_callback_preflight_fault(p_leaf bytea,p_tenant uuid,p_attempt uuid,
    p_runtime uuid,p_request uuid,p_core uuid,p_observed_at timestamptz,p_body bytea,p_epoch bigint,p_proof bytea)
RETURNS TABLE(outcome text,platform_fault_count integer,interaction_state text,revision bigint,due_at timestamptz,occurred_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $apply$
DECLARE
    payload jsonb;
    digest bytea;
    caller_oid oid;
    saved record;
    scope record;
    policy_max integer;
    result_count integer;
    highest_count integer;
    next_state text;
    next_reservation text;
    next_event text;
    instant timestamptz;
    schedule record;
    scheduled_due timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_station_service_executor' OR current_setting('transaction_isolation')<>'read committed'
        OR num_nonnulls(p_tenant,p_attempt,p_runtime,p_request,p_core)<>5 OR octet_length(p_leaf) IS DISTINCT FROM 32
        OR p_leaf=decode(repeat('00',32),'hex') OR NOT coalesce(isfinite(p_observed_at),false)
        OR NOT coalesce(octet_length(p_body) BETWEEN 1 AND 1024,false) THEN RETURN; END IF;
    BEGIN
        payload := convert_from(p_body,'UTF8')::jsonb;
        IF jsonb_typeof(payload) IS DISTINCT FROM 'object'
            OR (SELECT count(*) FROM jsonb_object_keys(payload))<>7
            OR (payload->>'tenant',payload->>'attempt',payload->>'runtime',payload->>'request',payload->>'switchCore',
                (payload->>'observedAt')::timestamptz,payload->>'stage')
               IS DISTINCT FROM (p_tenant::text,p_attempt::text,p_runtime::text,p_request::text,p_core::text,p_observed_at,'trunk_lookup_failed'::text)
            THEN RETURN; END IF;
    EXCEPTION WHEN data_exception THEN RETURN;
    END;
    caller_oid := SESSION_USER::regrole::oid;
    digest := sha256(p_body);
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    IF NOT EXISTS (SELECT FROM pg_roles WHERE oid=caller_oid AND rolcanlogin) THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);

    SELECT f.* INTO saved FROM v2_voice.callback_local_preflight_faults AS f
        WHERE (f.tenant_id,f.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF (saved.leaf_fingerprint,saved.runtime_id,saved.request_id) IS DISTINCT FROM (p_leaf,p_runtime,p_request) THEN RETURN; END IF;
        IF saved.body_digest<>digest THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::integer,NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        ELSIF EXISTS (SELECT FROM v2_routing.outbox AS o
            WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(p_tenant,saved.interaction_id,saved.revision,CASE WHEN saved.due_at IS NULL THEN 'interaction.callback_platform_exhausted'
                    ELSE 'interaction.callback_platform_fault_deferred' END,saved.agent_id,saved.occurred_at)) THEN
            RETURN QUERY SELECT 'replayed'::text,saved.platform_fault_count,saved.interaction_state,saved.revision,saved.due_at,saved.occurred_at;
        END IF;
        RETURN;
    END IF;
    IF coalesce(p_epoch,0)<=0 OR octet_length(p_proof) IS DISTINCT FROM 32
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims AS c WHERE (c.tenant_id,c.attempt_id)=(p_tenant,p_attempt))
        OR EXISTS (SELECT FROM v2_voice.callback_joined_attempts AS j WHERE (j.tenant_id,j.attempt_id)=(p_tenant,p_attempt)) THEN RETURN; END IF;

    SELECT r.interaction_id,r.agent_id,r.session_hash,r.deadline,r.binding,r.queue_id,i.revision,i.enqueued_at,
        g.not_before,g.not_after,v.adapter_boot,l.ready_at,l.ready_until INTO scope
    FROM v2_voice.callback_reservations AS r
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
    JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.binding,i.callback_source_id)
    JOIN v2_routing.interactions AS original ON (original.tenant_id,original.id,original.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
    JOIN v2_voice.bindings AS b ON (b.tenant_id,b.generation,b.queue_id)=(r.tenant_id,r.binding,r.queue_id)
    JOIN v2_voice.callback_station_service_grants AS g ON (g.tenant_id,g.attempt_id,g.runtime_id)=(r.tenant_id,r.attempt_id,p_runtime)
    JOIN v2_voice.callback_station_service_intents AS x ON (x.tenant_id,x.attempt_id,x.runtime_id,x.request_id)
        =(r.tenant_id,r.attempt_id,p_runtime,p_request)
    JOIN v2_voice.callback_station_runtimes AS v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id)
        =(r.tenant_id,p_runtime,r.binding,r.queue_id)
    JOIN v2_voice.callback_browser_station_links AS l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot,l.bound_epoch)
        =(r.tenant_id,r.attempt_id,p_runtime,v.adapter_boot,p_epoch)
    JOIN v2_voice.observations AS o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(v.tenant_id,v.binding,v.queue_id,v.observation_id)
    WHERE (r.tenant_id,r.attempt_id)=(p_tenant,p_attempt) AND r.state='reserved' AND i.state='callback_reserved' AND i.work_kind='callback'
        AND i.revision-1=r.offer_revision AND i.revision BETWEEN 2 AND 9223372036854775805 AND i.offer_expires_at IS NULL
        AND i.external_id='callback:' || q.id::text AND original.state='callback_converted' AND original.work_kind='standard'
        AND original.external_id='voice:' || q.call_id::text AND original.enqueued_at=i.enqueued_at
        AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
        AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
        AND (g.role_oid,g.leaf_fingerprint,g.purpose)=(caller_oid,p_leaf,'claim') AND g.enabled
        AND x.enabled AND x.claim_mode='browser' AND x.claimed_at IS NULL AND v.switch_core=p_core
        AND v.retired_at IS NULL AND v.drained_at IS NULL AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
        AND l.ready_at IS NOT NULL AND l.ready_until IS NOT NULL
    FOR SHARE OF b,g,x,v,o;
    IF NOT FOUND OR NOT v2_identity.lock_agent_session(p_tenant,scope.agent_id,scope.session_hash) THEN RETURN; END IF;
    instant := clock_timestamp();
    IF p_observed_at<greatest(scope.not_before,scope.ready_at) OR p_observed_at>=scope.ready_until
        OR p_observed_at>instant OR p_observed_at<instant-interval '5 seconds'
        OR instant>=least(scope.deadline,scope.not_after)
        OR NOT v2_voice.callback_browser_station_link_allows_claim(p_tenant,p_attempt,p_runtime,p_request,scope.adapter_boot,
            scope.deadline,p_epoch,p_proof) THEN RETURN; END IF;

    SELECT p.max_platform_faults INTO policy_max FROM v2_voice.callback_local_deferral_policy AS p
        WHERE (p.tenant_id,p.queue_id,p.binding)=(p_tenant,scope.queue_id,scope.binding);
    IF NOT FOUND THEN RETURN; END IF;
    SELECT count(*)::integer,coalesce(max(f.platform_fault_count),0) INTO result_count,highest_count
        FROM v2_voice.callback_local_preflight_faults AS f WHERE (f.tenant_id,f.interaction_id)=(p_tenant,scope.interaction_id);
    IF result_count<>highest_count OR result_count>=policy_max THEN RETURN; END IF;
    result_count := result_count+1;
    IF result_count<policy_max THEN
        next_state := 'callback_deferred';
        next_reservation := 'platform_fault_deferred';
        next_event := 'interaction.callback_platform_fault_deferred';
    ELSE
        next_state := 'callback_platform_exhausted';
        next_reservation := 'platform_fault_exhausted';
        next_event := 'interaction.callback_platform_exhausted';
    END IF;
    PERFORM set_config('synchronous_commit','on',true);
    instant := clock_timestamp();
    IF instant>=least(scope.deadline,scope.not_after,scope.ready_until) OR p_observed_at>instant THEN RETURN; END IF;
    BEGIN
        UPDATE v2_routing.interactions AS i SET state=next_state,assigned_agent_id=NULL,revision=scope.revision+1
        WHERE (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.work_kind,i.state,i.revision)
            =(p_tenant,scope.interaction_id,scope.queue_id,scope.agent_id,'callback','callback_reserved',scope.revision);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1034'; END IF;
        UPDATE v2_voice.callback_reservations AS r SET state=next_reservation
        WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.agent_id,r.session_hash,r.state)
            =(p_tenant,p_attempt,scope.interaction_id,scope.queue_id,scope.agent_id,scope.session_hash,'reserved');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1034'; END IF;
        UPDATE v2_routing.agent_state AS a SET idle_since=CASE WHEN a.available THEN instant ELSE a.idle_since END
        WHERE (a.tenant_id,a.agent_id)=(p_tenant,scope.agent_id);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1034'; END IF;
        INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,scope.interaction_id,scope.revision+1,next_event,scope.agent_id,instant);
        IF next_state='callback_deferred' THEN
            SELECT d.* INTO schedule FROM v2_voice.append_installed_callback_deferral(p_tenant,p_attempt,scope.interaction_id,scope.revision+1,
                'platform_fault',p_request,instant) AS d;
            IF NOT FOUND OR schedule.attempt_count<>result_count THEN RAISE SQLSTATE 'P1034'; END IF;
            scheduled_due := schedule.due_at;
        END IF;
        INSERT INTO v2_voice.callback_local_preflight_faults(tenant_id,attempt_id,interaction_id,runtime_id,request_id,switch_core,adapter_boot,
            browser_epoch,leaf_fingerprint,body_digest,stage,agent_id,original_enqueued_at,observed_at,occurred_at,platform_fault_count,
            max_platform_faults,interaction_state,revision,due_at)
        VALUES(p_tenant,p_attempt,scope.interaction_id,p_runtime,p_request,p_core,scope.adapter_boot,p_epoch,p_leaf,digest,'trunk_lookup_failed',
            scope.agent_id,scope.enqueued_at,p_observed_at,instant,result_count,policy_max,next_state,scope.revision+1,scheduled_due);
        IF clock_timestamp()<instant OR clock_timestamp()>=least(scope.deadline,scope.not_after,scope.ready_until)
            OR NOT EXISTS (SELECT FROM pg_roles WHERE oid=caller_oid AND rolcanlogin)
            OR NOT v2_identity.lock_agent_session(p_tenant,scope.agent_id,scope.session_hash) THEN RAISE SQLSTATE 'P1034'; END IF;
    EXCEPTION WHEN unique_violation OR SQLSTATE 'P1034' THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::integer,NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,result_count,next_state,scope.revision+1,scheduled_due,instant;
END;
$apply$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.installed_record_apply_callback_preflight_fault(bytea,uuid,uuid,uuid,uuid,uuid,timestamptz,bytea,bigint,bytea)
    OWNER TO v2_callback_deferral_source_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_deferral_source_definer;
REVOKE ALL ON FUNCTION v2_voice.installed_record_apply_callback_preflight_fault(bytea,uuid,uuid,uuid,uuid,uuid,timestamptz,bytea,bigint,bytea)
    FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.installed_record_apply_callback_preflight_fault(bytea,uuid,uuid,uuid,uuid,uuid,timestamptz,bytea,bigint,bytea)
    TO v2_callback_station_service_executor;
