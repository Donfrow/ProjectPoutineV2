-- Disposable End authority for the physical pickup lineage. Install after P11b.
DO $roles$
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'physical callback End requires a disposable callback database';
    END IF;
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_callback_physical_end_worker_qa') THEN
        CREATE ROLE v2_callback_physical_end_worker_qa LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
    END IF;
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_callback_physical_end_definer') THEN
        CREATE ROLE v2_callback_physical_end_definer NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
    END IF;
    IF EXISTS (SELECT FROM pg_roles WHERE rolname IN ('v2_callback_physical_end_worker_qa','v2_callback_physical_end_definer')
        AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
            OR rolcanlogin<>(rolname='v2_callback_physical_end_worker_qa')))
        OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname IN ('v2_callback_physical_end_worker_qa','v2_callback_physical_end_definer')) THEN
        RAISE EXCEPTION 'unexpected physical callback End role privileges';
    END IF;
END;
$roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_end_pilot_workers (
    role_oid oid NOT NULL DEFAULT (pg_catalog.to_regrole('v2_callback_physical_end_worker_qa')::oid),
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32 AND leaf_fingerprint<>decode(repeat('00',32),'hex')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,attempt_id,runtime_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_end_pilot_intents (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    request_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    pickup_revision bigint NOT NULL,
    session_hash bytea NOT NULL CHECK (octet_length(session_hash)=32),
    runtime_id uuid NOT NULL,
    bound_epoch bigint NOT NULL,
    bridge_grant_id uuid NOT NULL REFERENCES v2_voice.callback_physical_bridge_grants(grant_id),
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    station_leg uuid NOT NULL,
    recipient_leg uuid NOT NULL,
    token_digest bytea NOT NULL CHECK (octet_length(token_digest)=32),
    bridge_sequence bigint NOT NULL CHECK (bridge_sequence>0),
    bridge_commit_at timestamptz NOT NULL,
    requested_at timestamptz NOT NULL,
    deadline timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    UNIQUE (tenant_id,attempt_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_pickups(tenant_id,attempt_id),
    CHECK ('00000000-0000-0000-0000-000000000000'::uuid NOT IN (request_id,station_leg,recipient_leg)),
    CHECK (station_leg<>recipient_leg AND pickup_revision>0 AND bound_epoch>0),
    CHECK (isfinite(bridge_commit_at) AND isfinite(requested_at) AND isfinite(deadline)
        AND bridge_commit_at<=requested_at AND requested_at<deadline AND deadline<=requested_at+interval '15 seconds')
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_end_pilot_claims (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    request_id uuid NOT NULL,
    role_oid oid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32),
    claimed_at timestamptz NOT NULL CHECK (isfinite(claimed_at)),
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,request_id) REFERENCES v2_voice.callback_physical_end_pilot_intents(tenant_id,attempt_id,request_id)
);

-- Connected fields are opt-in. Keep a single intent and claim slot across both phases.
ALTER TABLE v2_voice.callback_physical_end_pilot_workers
    ADD COLUMN IF NOT EXISTS connected_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE v2_voice.callback_physical_end_pilot_intents
    ADD COLUMN IF NOT EXISTS connected_lease_id uuid,
    ADD COLUMN IF NOT EXISTS connected_scope_digest bytea,
    ADD COLUMN IF NOT EXISTS setup_until timestamptz,
    ADD COLUMN IF NOT EXISTS connected_until timestamptz;
DO $end_scope_check$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_constraint
        WHERE conrelid='v2_voice.callback_physical_end_pilot_intents'::regclass
          AND conname='physical_end_connected_scope') THEN
        ALTER TABLE v2_voice.callback_physical_end_pilot_intents ADD CONSTRAINT physical_end_connected_scope CHECK (
            (num_nonnulls(connected_lease_id,connected_scope_digest,setup_until,connected_until)=0)
            OR (num_nonnulls(connected_lease_id,connected_scope_digest,setup_until,connected_until)=4
                AND connected_lease_id<>'00000000-0000-0000-0000-000000000000'::uuid
                AND octet_length(connected_scope_digest)=32 AND isfinite(setup_until) AND isfinite(connected_until)
                AND bridge_commit_at<setup_until AND setup_until<=requested_at AND deadline<=connected_until)
        );
    END IF;
END;
$end_scope_check$;

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_physical_end_pilot() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    IF TG_TABLE_NAME='callback_physical_end_pilot_workers' AND TG_OP='UPDATE'
        AND (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'physical callback End history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_physical_end_pilot() FROM PUBLIC;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_physical_end_definer,v2_callback_physical_end_worker_qa;
GRANT USAGE ON SCHEMA v2_routing,v2_identity TO v2_callback_physical_end_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_physical_end_definer;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_pickup_owner_current(uuid,uuid,uuid,bigint,bigint) TO v2_callback_physical_end_definer;

DO $grants$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_end_pilot_workers'::regclass,
        'v2_voice.callback_physical_end_pilot_intents'::regclass,'v2_voice.callback_physical_end_pilot_claims'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_physical_end_worker_qa',relation);
        EXECUTE format('GRANT SELECT ON %s TO v2_callback_physical_end_definer',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_end_history ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_end_history BEFORE UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_physical_end_pilot()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_physical_end_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_physical_end_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_physical_end_pilot()',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_end_pilot_workers'::regclass,
        'v2_voice.callback_physical_end_pilot_intents'::regclass,'v2_voice.callback_physical_end_pilot_claims'::regclass,
        'v2_voice.callback_physical_pickups'::regclass,'v2_voice.callback_physical_bridge_grants'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_station_runtimes'::regclass,'v2_voice.observations'::regclass,
        'v2_voice.callback_browser_station_links'::regclass,'v2_voice.callback_browser_link_epochs'::regclass,
        'v2_voice.callback_reservations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS physical_end_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_end_read ON %s FOR SELECT TO v2_callback_physical_end_definer USING (%s)',relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_end_pilot_intents'::regclass,'v2_voice.callback_physical_end_pilot_claims'::regclass] LOOP
        EXECUTE format('GRANT INSERT ON %s TO v2_callback_physical_end_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS physical_end_append ON %s',relation);
        EXECUTE format('CREATE POLICY physical_end_append ON %s FOR INSERT TO v2_callback_physical_end_definer WITH CHECK (%s)',relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_end_pilot_workers'::regclass,
        'v2_voice.callback_station_runtimes'::regclass,'v2_voice.observations'::regclass,
        'v2_voice.callback_browser_station_links'::regclass,'v2_voice.callback_browser_link_epochs'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS physical_end_lock ON %s',relation);
        EXECUTE format('CREATE POLICY physical_end_lock ON %s FOR UPDATE TO v2_callback_physical_end_definer USING (%s) WITH CHECK (false)',relation,tenant_scope);
    END LOOP;
    IF to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NOT NULL THEN
        EXECUTE 'GRANT SELECT (tenant_id,attempt_id,kind) ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_physical_end_definer';
        EXECUTE 'DROP POLICY IF EXISTS physical_end_read ON v2_voice.callback_receipt_pilot_inbox';
        EXECUTE format('CREATE POLICY physical_end_read ON v2_voice.callback_receipt_pilot_inbox FOR SELECT TO v2_callback_physical_end_definer USING (%s)',tenant_scope);
    END IF;
END;
$grants$;

GRANT SELECT (tenant_id,attempt_id,grant_id,interaction_id,revision,bridge_sequence,commit_at)
    ON v2_voice.callback_physical_pickups TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,attempt_id,grant_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg,original_deadline)
    ON v2_voice.callback_physical_bridge_grants TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,adapter_boot,switch_core,token_digest,deadline,binding,queue_id,observation_id)
    ON v2_voice.callback_station_claims TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,agent_id,session_hash,offer_revision,binding,queue_id,deadline)
    ON v2_voice.callback_reservations TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,runtime_id,adapter_boot,switch_core,binding,queue_id,observation_id,opened_at,retired_at,drained_at),UPDATE (retired_at)
    ON v2_voice.callback_station_runtimes TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,id,binding,queue_id,opened_at,retired_at),UPDATE (retired_at)
    ON v2_voice.observations TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,adapter_boot,bound_epoch,browser_revision,enabled,ready_at,ready_until,not_before,not_after),UPDATE (enabled)
    ON v2_voice.callback_browser_station_links TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,epoch),UPDATE (epoch) ON v2_voice.callback_browser_link_epochs TO v2_callback_physical_end_definer;
GRANT UPDATE (enabled) ON v2_voice.callback_physical_end_pilot_workers TO v2_callback_physical_end_definer;

-- The tenant advisory lock and original session are already held here. Lock
-- the observations and link gate, then corroborate the existing pickup proof.
CREATE OR REPLACE FUNCTION v2_voice.callback_physical_end_pilot_current(p_tenant uuid,p_attempt uuid)
RETURNS TABLE (interaction_id uuid,agent_id uuid,pickup_revision bigint,session_hash bytea,runtime_id uuid,bound_epoch bigint,
    bridge_grant_id uuid,switch_core uuid,adapter_boot uuid,station_leg uuid,recipient_leg uuid,token_digest bytea,
    bridge_sequence bigint,bridge_commit_at timestamptz,valid_until timestamptz)
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $scope$
DECLARE
    scope record;
BEGIN
    IF to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NOT NULL THEN
        IF EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS x
            WHERE (x.tenant_id,x.attempt_id)=(p_tenant,p_attempt)
              AND x.kind IN ('station_terminal','recipient_terminal','recipient_no_answer')) THEN RETURN; END IF;
    END IF;
    SELECT p.interaction_id,r.agent_id,p.revision AS pickup_revision,r.session_hash,c.runtime_id,l.bound_epoch,
        g.grant_id AS bridge_grant_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,c.token_digest,
        p.bridge_sequence,p.commit_at AS bridge_commit_at,l.browser_revision,
        least(l.ready_until,l.not_after,g.original_deadline) AS valid_until
    INTO scope
    FROM v2_voice.callback_physical_pickups AS p
    JOIN v2_voice.callback_physical_bridge_grants AS g ON (g.tenant_id,g.attempt_id,g.grant_id)=(p.tenant_id,p.attempt_id,p.grant_id)
    JOIN v2_voice.callback_station_claims AS c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.deadline)
        =(g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.original_deadline)
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.binding,r.queue_id,r.deadline)
        =(c.tenant_id,c.attempt_id,p.interaction_id,c.binding,c.queue_id,c.deadline)
    JOIN v2_voice.callback_station_runtimes AS n ON (n.tenant_id,n.runtime_id,n.binding,n.queue_id,n.observation_id,n.switch_core,n.adapter_boot)
        =(c.tenant_id,c.runtime_id,c.binding,c.queue_id,c.observation_id,c.switch_core,c.adapter_boot)
    JOIN v2_voice.observations AS o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(c.tenant_id,c.binding,c.queue_id,c.observation_id)
    JOIN v2_voice.callback_browser_station_links AS l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot)
        =(c.tenant_id,c.attempt_id,c.runtime_id,c.adapter_boot)
    JOIN v2_voice.callback_browser_link_epochs AS e ON (e.tenant_id,e.epoch)=(l.tenant_id,l.bound_epoch)
    WHERE (p.tenant_id,p.attempt_id)=(p_tenant,p_attempt) AND p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
      AND (p.revision,l.browser_revision)=(r.offer_revision+2,r.offer_revision+1)
      AND n.retired_at IS NULL AND n.drained_at IS NULL AND n.opened_at<=p.commit_at
      AND o.retired_at IS NULL AND o.opened_at<=p.commit_at
      AND l.enabled AND l.ready_at<=p.commit_at AND p.commit_at<=clock_timestamp()
      AND clock_timestamp()>=l.not_before AND clock_timestamp()<least(l.ready_until,l.not_after,g.original_deadline)
    FOR SHARE OF n,o,l,e;
    IF NOT FOUND OR NOT v2_voice.callback_physical_pickup_owner_current(p_tenant,p_attempt,scope.runtime_id,scope.bound_epoch,scope.browser_revision) THEN
        RETURN;
    END IF;
    RETURN QUERY SELECT scope.interaction_id,scope.agent_id,scope.pickup_revision,scope.session_hash,scope.runtime_id,scope.bound_epoch,
        scope.bridge_grant_id,scope.switch_core,scope.adapter_boot,scope.station_leg,scope.recipient_leg,scope.token_digest,
        scope.bridge_sequence,scope.bridge_commit_at,scope.valid_until;
END;
$scope$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_request_callback_physical_end(p_tenant uuid,p_agent uuid,p_attempt uuid,
    p_interaction uuid,p_pickup_revision bigint,p_request uuid,p_session bytea)
RETURNS TABLE(outcome text,state text,revision bigint,requested_at timestamptz,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $request$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    saved v2_voice.callback_physical_end_pilot_intents%ROWTYPE;
    scope record;
    instant timestamptz;
    cutoff timestamptz;
BEGIN
    IF current_setting('transaction_isolation')<>'read committed'
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_agent,zero_uuid),coalesce(p_attempt,zero_uuid),
            coalesce(p_interaction,zero_uuid),coalesce(p_request,zero_uuid))
       OR coalesce(p_pickup_revision,0)<1 OR octet_length(p_session) IS DISTINCT FROM 32
       OR p_session=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RETURN; END IF;

    -- Replays only identify an already accepted request. They carry no current
    -- call state, clock, token, or authority to execute the original End.
    SELECT i.* INTO saved FROM v2_voice.callback_physical_end_pilot_intents AS i
    WHERE (i.tenant_id,i.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF (saved.agent_id,saved.session_hash,saved.interaction_id,saved.pickup_revision)
            IS DISTINCT FROM (p_agent,p_session,p_interaction,p_pickup_revision) THEN RETURN; END IF;
        RETURN QUERY SELECT CASE WHEN saved.request_id=p_request THEN 'replayed' ELSE 'conflict' END,
            NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;

    SELECT s.* INTO scope FROM v2_voice.callback_physical_end_pilot_current(p_tenant,p_attempt) AS s;
    IF NOT FOUND OR (scope.agent_id,scope.session_hash,scope.interaction_id,scope.pickup_revision)
        IS DISTINCT FROM (p_agent,p_session,p_interaction,p_pickup_revision) THEN RETURN; END IF;
    instant := clock_timestamp();
    cutoff := least(instant+interval '15 seconds',scope.valid_until);
    IF instant<scope.bridge_commit_at OR instant>=cutoff THEN RETURN; END IF;

    BEGIN
        INSERT INTO v2_voice.callback_physical_end_pilot_intents (tenant_id,attempt_id,request_id,interaction_id,agent_id,pickup_revision,
            session_hash,runtime_id,bound_epoch,bridge_grant_id,switch_core,adapter_boot,station_leg,recipient_leg,token_digest,
            bridge_sequence,bridge_commit_at,requested_at,deadline)
        VALUES (p_tenant,p_attempt,p_request,p_interaction,p_agent,p_pickup_revision,p_session,scope.runtime_id,scope.bound_epoch,
            scope.bridge_grant_id,scope.switch_core,scope.adapter_boot,scope.station_leg,scope.recipient_leg,scope.token_digest,
            scope.bridge_sequence,scope.bridge_commit_at,instant,cutoff)
        ON CONFLICT DO NOTHING;
        IF NOT FOUND THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
            RETURN;
        END IF;
        IF clock_timestamp()<instant OR clock_timestamp()>=cutoff THEN RAISE SQLSTATE 'P1015'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1015' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,'end_requested'::text,p_pickup_revision,instant,cutoff;
END;
$request$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_claim_callback_physical_end(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid)
RETURNS TABLE(outcome text,tenant_id uuid,attempt_id uuid,runtime_id uuid,request_id uuid,bridge_grant_id uuid,switch_core uuid,
    adapter_boot uuid,station_leg uuid,recipient_leg uuid,token_digest bytea,bridge_sequence bigint,bridge_commit_at timestamptz,
    requested_at timestamptz,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $claim$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    auth record;
    saved v2_voice.callback_physical_end_pilot_intents%ROWTYPE;
    acquired v2_voice.callback_physical_end_pilot_claims%ROWTYPE;
    scope record;
    instant timestamptz;
    cutoff timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_physical_end_worker_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_attempt,zero_uuid),coalesce(p_runtime,zero_uuid),coalesce(p_request,zero_uuid))
       OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_workers AS w
        WHERE (w.tenant_id,w.attempt_id,w.runtime_id,w.role_oid,w.leaf_fingerprint)=(p_tenant,p_attempt,p_runtime,caller_oid,p_leaf)
          AND w.enabled AND clock_timestamp()>=w.not_before AND clock_timestamp()<w.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT w.not_before,w.not_after INTO auth FROM v2_voice.callback_physical_end_pilot_workers AS w
    WHERE (w.tenant_id,w.attempt_id,w.runtime_id,w.role_oid,w.leaf_fingerprint)=(p_tenant,p_attempt,p_runtime,caller_oid,p_leaf)
      AND w.enabled AND clock_timestamp()>=w.not_before AND clock_timestamp()<w.not_after FOR SHARE OF w;
    IF NOT FOUND THEN RETURN; END IF;

    SELECT i.* INTO saved FROM v2_voice.callback_physical_end_pilot_intents AS i
    WHERE (i.tenant_id,i.attempt_id,i.runtime_id,i.request_id)=(p_tenant,p_attempt,p_runtime,p_request);
    IF NOT FOUND OR saved.connected_lease_id IS NOT NULL THEN RETURN; END IF;
    SELECT c.* INTO acquired FROM v2_voice.callback_physical_end_pilot_claims AS c
    WHERE (c.tenant_id,c.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF (acquired.request_id,acquired.role_oid,acquired.leaf_fingerprint)=(p_request,caller_oid,p_leaf)
            AND acquired.claimed_at>=saved.requested_at AND acquired.claimed_at<saved.deadline
            AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after THEN
            RETURN QUERY SELECT 'replayed'::text,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,
                NULL::uuid,NULL::uuid,NULL::bytea,NULL::bigint,NULL::timestamptz,NULL::timestamptz,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    IF NOT v2_identity.lock_agent_session(p_tenant,saved.agent_id,saved.session_hash) THEN RETURN; END IF;
    SELECT s.* INTO scope FROM v2_voice.callback_physical_end_pilot_current(p_tenant,p_attempt) AS s;
    IF NOT FOUND OR (saved.interaction_id,saved.agent_id,saved.pickup_revision,saved.session_hash,saved.runtime_id,saved.bound_epoch,
        saved.bridge_grant_id,saved.switch_core,saved.adapter_boot,saved.station_leg,saved.recipient_leg,saved.token_digest,
        saved.bridge_sequence,saved.bridge_commit_at) IS DISTINCT FROM
        (scope.interaction_id,scope.agent_id,scope.pickup_revision,scope.session_hash,scope.runtime_id,scope.bound_epoch,
         scope.bridge_grant_id,scope.switch_core,scope.adapter_boot,scope.station_leg,scope.recipient_leg,scope.token_digest,
         scope.bridge_sequence,scope.bridge_commit_at) THEN RETURN; END IF;
    instant := clock_timestamp();
    cutoff := least(scope.valid_until,auth.not_after);
    IF instant<greatest(saved.requested_at,auth.not_before) OR instant>=saved.deadline OR saved.deadline>cutoff THEN RETURN; END IF;

    BEGIN
        INSERT INTO v2_voice.callback_physical_end_pilot_claims (tenant_id,attempt_id,request_id,role_oid,leaf_fingerprint,claimed_at)
        VALUES (p_tenant,p_attempt,p_request,caller_oid,p_leaf,instant)
        ON CONFLICT DO NOTHING;
        IF NOT FOUND THEN RETURN; END IF;
        IF clock_timestamp()<instant OR clock_timestamp()>=saved.deadline THEN RAISE SQLSTATE 'P1015'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1015' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,saved.tenant_id,saved.attempt_id,saved.runtime_id,saved.request_id,saved.bridge_grant_id,
        saved.switch_core,saved.adapter_boot,saved.station_leg,saved.recipient_leg,saved.token_digest,saved.bridge_sequence,
        saved.bridge_commit_at,saved.requested_at,saved.deadline;
END;
$claim$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.callback_physical_end_pilot_current(uuid,uuid) OWNER TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.pilot_request_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) OWNER TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.pilot_claim_callback_physical_end(bytea,uuid,uuid,uuid,uuid) OWNER TO v2_callback_physical_end_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_end_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_physical_end_pilot_current(uuid,uuid),
    v2_voice.pilot_request_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.pilot_claim_callback_physical_end(bytea,uuid,uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_request_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) TO v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_claim_callback_physical_end(bytea,uuid,uuid,uuid,uuid) TO v2_callback_physical_end_worker_qa;
