-- Disposable-only connected End authority. Load after classic End, the connected broker and physical terminal settlement.
DO $scope$
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'connected callback End requires a disposable callback database';
    END IF;
END;
$scope$;

-- Read the promoted link and original pickup lineage with the same predicates
-- as the adapter's continuing lease read. The adapter keeps its inline query
-- on the setup deadline path. The End caller holds its tenant and session locks.
CREATE OR REPLACE FUNCTION v2_voice.callback_physical_connected_current(p_tenant uuid,p_attempt uuid)
RETURNS TABLE (lease_id uuid,scope_digest bytea,setup_until timestamptz,connected_until timestamptz,
    valid_until timestamptz,interaction_id uuid,agent_id uuid,session_hash bytea,pickup_revision bigint,pickup_event_id uuid,
    runtime_id uuid,bound_epoch bigint,bridge_grant_id uuid,switch_core uuid,adapter_boot uuid,station_leg uuid,recipient_leg uuid,
    token_digest bytea,bridge_sequence bigint,bridge_commit_at timestamptz)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $current$
    SELECT m.lease_id,m.scope_digest,m.setup_until,m.connected_until,
        least(l.not_after,r.deadline,m.connected_until),r.interaction_id,m.agent_id,m.session_hash,
        m.pickup_revision,m.pickup_event_id,m.runtime_id,m.browser_epoch,m.physical_grant_id,m.switch_core,
        m.adapter_boot,m.station_leg,m.recipient_leg,m.capability_digest,m.bridge_sequence,m.bridge_commit_at
    FROM v2_voice.callback_physical_connected_leases AS m
    JOIN v2_voice.callback_connected_broker_confirmations AS proof USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_station_links AS l USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_intents AS intent USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_service_intents AS service USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_browser_link_epochs AS epoch ON (epoch.tenant_id,epoch.epoch)=(l.tenant_id,l.bound_epoch)
    JOIN v2_voice.callback_station_runtimes AS native ON (native.tenant_id,native.runtime_id)=(m.tenant_id,m.runtime_id)
    JOIN v2_voice.observations AS observation ON (observation.tenant_id,observation.id)=(m.tenant_id,m.observation_id)
    JOIN v2_voice.bindings AS b ON (b.tenant_id,b.generation,b.queue_id)=(r.tenant_id,r.binding,r.queue_id)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id,m.pickup_revision)
    JOIN v2_routing.queue_members AS member ON (member.tenant_id,member.queue_id,member.agent_id)=(r.tenant_id,r.queue_id,r.agent_id)
    JOIN v2_routing.agent_state AS agent ON (agent.tenant_id,agent.agent_id)=(r.tenant_id,r.agent_id)
    WHERE (m.tenant_id,m.attempt_id)=(p_tenant,p_attempt)
      AND p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
      AND (l.runtime_id,l.browser_request_id,l.browser_revision,l.adapter_grant_id,l.adapter_boot,l.bound_epoch,l.leaf_fingerprint,
            l.lease_digest,l.offer_digest,l.answer_digest,l.ready_until)
        =(m.runtime_id,m.browser_request_id,m.browser_revision,m.adapter_grant_id,m.adapter_boot,m.browser_epoch,m.adapter_leaf,
            m.adapter_lease_digest,m.offer_digest,m.answer_digest,m.setup_until)
      AND (intent.request_id,intent.revision,intent.offer_digest,intent.session_hash,intent.agent_id)
        =(m.browser_request_id,m.browser_revision,m.offer_digest,m.session_hash,m.agent_id)
      AND (intent.binding,intent.queue_id,intent.interaction_id,intent.deadline)=(r.binding,r.queue_id,r.interaction_id,r.deadline)
      AND (r.session_hash,r.agent_id,r.offer_revision)=(m.session_hash,m.agent_id,m.browser_revision-1) AND r.state='connected'
      AND i.state='callback_active' AND i.work_kind='callback' AND agent.available
      AND (c.runtime_id,c.switch_core,c.adapter_boot,c.observation_id,c.binding,c.queue_id,c.token_digest,c.issued_at,c.deadline)
        =(m.runtime_id,m.switch_core,m.adapter_boot,m.observation_id,r.binding,r.queue_id,m.capability_digest,service.claimed_at,r.deadline)
      AND (native.switch_core,native.adapter_boot,native.observation_id,native.binding,native.queue_id)
        =(m.switch_core,m.adapter_boot,m.observation_id,r.binding,r.queue_id)
      AND (observation.binding,observation.queue_id)=(r.binding,r.queue_id)
      AND c.stop_reason IS NULL AND c.settled_at IS NULL AND native.retired_at IS NULL AND native.drained_at IS NULL
      AND observation.opened_at IS NOT NULL AND observation.retired_at IS NULL
      AND service.enabled AND service.claim_mode='browser' AND service.evidence_version=2
      AND (service.runtime_id,service.token_digest)=(m.runtime_id,m.capability_digest)
      AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
      AND l.enabled AND clock_timestamp()>=greatest(l.not_before,proof.recorded_at)
      AND proof.acknowledged_at>=m.minted_at AND proof.recorded_at<m.setup_until
      AND clock_timestamp()<least(l.not_after,r.deadline,m.connected_until)
      AND v2_voice.callback_browser_link_physical_hold(p_tenant,p_attempt,m.runtime_id,m.switch_core,m.adapter_boot,r.deadline)
      AND v2_identity.lock_agent_session(p_tenant,m.agent_id,m.session_hash)
    FOR SHARE OF l,b,native,observation;
$current$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_physical_connected_current(uuid,uuid) OWNER TO v2_callback_browser_link_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_browser_link_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_physical_connected_current(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_connected_current(uuid,uuid) TO v2_callback_physical_end_definer;
GRANT SELECT (event_id) ON v2_voice.callback_physical_pickups TO v2_callback_physical_end_definer;

DO $terminal_rights$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_terminal_pilot_receipts'::regclass,
        'v2_voice.callback_physical_terminal_pilot_wraps'::regclass] LOOP
        EXECUTE format('GRANT SELECT (tenant_id,attempt_id) ON %s TO v2_callback_physical_end_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS physical_connected_end_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_connected_end_read ON %s FOR SELECT TO v2_callback_physical_end_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
END;
$terminal_rights$;

-- The tenant and original Agent session locks are already held by either caller.
-- Keep the adapter-only authentication path separate from this authority check.
CREATE OR REPLACE FUNCTION v2_voice.callback_physical_connected_end_current(p_tenant uuid,p_attempt uuid)
RETURNS TABLE (interaction_id uuid,agent_id uuid,pickup_revision bigint,session_hash bytea,runtime_id uuid,bound_epoch bigint,
    bridge_grant_id uuid,switch_core uuid,adapter_boot uuid,station_leg uuid,recipient_leg uuid,token_digest bytea,
    bridge_sequence bigint,bridge_commit_at timestamptz,valid_until timestamptz,
    lease_id uuid,scope_digest bytea,setup_until timestamptz,connected_until timestamptz)
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $scope$
BEGIN
    IF EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts AS r
        WHERE (r.tenant_id,r.attempt_id)=(p_tenant,p_attempt))
        OR EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps AS w
        WHERE (w.tenant_id,w.attempt_id)=(p_tenant,p_attempt)) THEN RETURN; END IF;
    IF to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NOT NULL THEN
        IF EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS x
            WHERE (x.tenant_id,x.attempt_id)=(p_tenant,p_attempt)
                AND x.kind IN ('station_terminal','recipient_terminal','recipient_no_answer')) THEN RETURN; END IF;
    END IF;

    RETURN QUERY
    SELECT s.interaction_id,s.agent_id,s.pickup_revision,s.session_hash,s.runtime_id,s.bound_epoch,s.bridge_grant_id,
        s.switch_core,s.adapter_boot,s.station_leg,s.recipient_leg,s.token_digest,s.bridge_sequence,s.bridge_commit_at,
        least(s.valid_until,g.original_deadline),s.lease_id,s.scope_digest,s.setup_until,s.connected_until
    FROM v2_voice.callback_physical_connected_current(p_tenant,p_attempt) AS s
    JOIN v2_voice.callback_physical_pickups AS p ON (p.tenant_id,p.attempt_id,p.grant_id,p.event_id,p.interaction_id,
            p.revision,p.bridge_sequence,p.commit_at)
        =(p_tenant,p_attempt,s.bridge_grant_id,s.pickup_event_id,s.interaction_id,s.pickup_revision,s.bridge_sequence,s.bridge_commit_at)
    JOIN v2_voice.callback_physical_bridge_grants AS g ON
        (g.tenant_id,g.attempt_id,g.grant_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg)
        =(p_tenant,p_attempt,s.bridge_grant_id,s.runtime_id,s.switch_core,s.adapter_boot,s.station_leg,s.recipient_leg)
    WHERE clock_timestamp()>=s.setup_until
      AND clock_timestamp()<least(s.valid_until,g.original_deadline);
END;
$scope$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_request_callback_physical_connected_end(p_tenant uuid,p_agent uuid,p_attempt uuid,
    p_interaction uuid,p_pickup_revision bigint,p_request uuid,p_session bytea)
RETURNS TABLE(outcome text,state text,revision bigint,requested_at timestamptz,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $request$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    saved v2_voice.callback_physical_end_pilot_intents%ROWTYPE;
    scope record;
    worker record;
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

    SELECT s.* INTO scope FROM v2_voice.callback_physical_connected_end_current(p_tenant,p_attempt) AS s;
    IF NOT FOUND OR (scope.agent_id,scope.session_hash,scope.interaction_id,scope.pickup_revision)
        IS DISTINCT FROM (p_agent,p_session,p_interaction,p_pickup_revision) THEN RETURN; END IF;
    SELECT w.not_before,w.not_after INTO worker
    FROM v2_voice.callback_physical_end_pilot_workers AS w
    WHERE (w.tenant_id,w.attempt_id,w.runtime_id,w.role_oid)
        =(p_tenant,p_attempt,scope.runtime_id,to_regrole('v2_callback_physical_end_worker_qa')::oid)
      AND w.enabled AND w.connected_enabled FOR SHARE OF w;
    IF NOT FOUND THEN RETURN; END IF;
    instant := clock_timestamp();
    cutoff := least(instant+interval '15 seconds',scope.valid_until,worker.not_after);
    IF instant<greatest(scope.setup_until,worker.not_before) OR instant>=cutoff THEN RETURN; END IF;

    BEGIN
        INSERT INTO v2_voice.callback_physical_end_pilot_intents (tenant_id,attempt_id,request_id,interaction_id,agent_id,pickup_revision,
            session_hash,runtime_id,bound_epoch,bridge_grant_id,switch_core,adapter_boot,station_leg,recipient_leg,token_digest,
            bridge_sequence,bridge_commit_at,requested_at,deadline,connected_lease_id,connected_scope_digest,setup_until,connected_until)
        VALUES (p_tenant,p_attempt,p_request,p_interaction,p_agent,p_pickup_revision,p_session,scope.runtime_id,scope.bound_epoch,
            scope.bridge_grant_id,scope.switch_core,scope.adapter_boot,scope.station_leg,scope.recipient_leg,scope.token_digest,
            scope.bridge_sequence,scope.bridge_commit_at,instant,cutoff,scope.lease_id,scope.scope_digest,scope.setup_until,scope.connected_until)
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

CREATE OR REPLACE FUNCTION v2_voice.pilot_dispatch_callback_physical_end(p_tenant uuid,p_agent uuid,p_attempt uuid,
    p_interaction uuid,p_pickup_revision bigint,p_request uuid,p_session bytea)
RETURNS TABLE(outcome text,state text,revision bigint,requested_at timestamptz,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $dispatch$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    saved v2_voice.callback_physical_end_pilot_intents%ROWTYPE;
    setup_cutoff timestamptz;
BEGIN
    IF current_setting('transaction_isolation')<>'read committed'
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_agent,zero_uuid),coalesce(p_attempt,zero_uuid),
            coalesce(p_interaction,zero_uuid),coalesce(p_request,zero_uuid))
       OR coalesce(p_pickup_revision,0)<1 OR octet_length(p_session) IS DISTINCT FROM 32
       OR p_session=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RETURN; END IF;

    SELECT i.* INTO saved FROM v2_voice.callback_physical_end_pilot_intents AS i
    WHERE (i.tenant_id,i.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF (saved.agent_id,saved.session_hash,saved.interaction_id,saved.pickup_revision)
            IS DISTINCT FROM (p_agent,p_session,p_interaction,p_pickup_revision) THEN RETURN; END IF;
        RETURN QUERY SELECT CASE WHEN saved.request_id=p_request THEN 'replayed' ELSE 'conflict' END,
            NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END IF;

    SELECT l.ready_until INTO setup_cutoff
    FROM v2_voice.callback_physical_pickups AS p
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id)=(p.tenant_id,p.attempt_id,p.interaction_id)
    JOIN v2_voice.callback_station_claims AS c ON (c.tenant_id,c.attempt_id)=(p.tenant_id,p.attempt_id)
    JOIN v2_voice.callback_browser_station_links AS l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot)
        =(c.tenant_id,c.attempt_id,c.runtime_id,c.adapter_boot)
    WHERE (p.tenant_id,p.attempt_id,p.interaction_id,p.revision,r.agent_id,r.session_hash)
        =(p_tenant,p_attempt,p_interaction,p_pickup_revision,p_agent,p_session)
      AND (p.revision,l.browser_revision)=(r.offer_revision+2,r.offer_revision+1);
    IF NOT FOUND OR setup_cutoff IS NULL THEN RETURN; END IF;

    -- The chosen procedure checks its own phase and authority at write time.
    -- An elapsed or denied choice never starts the other procedure.
    IF clock_timestamp()<setup_cutoff THEN
        RETURN QUERY SELECT e.* FROM v2_voice.pilot_request_callback_physical_end(
            p_tenant,p_agent,p_attempt,p_interaction,p_pickup_revision,p_request,p_session) AS e;
    ELSE
        RETURN QUERY SELECT e.* FROM v2_voice.pilot_request_callback_physical_connected_end(
            p_tenant,p_agent,p_attempt,p_interaction,p_pickup_revision,p_request,p_session) AS e;
    END IF;
END;
$dispatch$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_claim_callback_physical_connected_end(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_request uuid)
RETURNS TABLE(outcome text,tenant_id uuid,attempt_id uuid,runtime_id uuid,request_id uuid,bridge_grant_id uuid,switch_core uuid,
    adapter_boot uuid,station_leg uuid,recipient_leg uuid,token_digest bytea,bridge_sequence bigint,bridge_commit_at timestamptz,
    requested_at timestamptz,deadline timestamptz,connected_lease_id uuid,connected_scope_digest bytea,
    setup_until timestamptz,connected_until timestamptz)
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
          AND w.enabled AND w.connected_enabled AND clock_timestamp()>=w.not_before AND clock_timestamp()<w.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT w.not_before,w.not_after INTO auth FROM v2_voice.callback_physical_end_pilot_workers AS w
    WHERE (w.tenant_id,w.attempt_id,w.runtime_id,w.role_oid,w.leaf_fingerprint)=(p_tenant,p_attempt,p_runtime,caller_oid,p_leaf)
      AND w.enabled AND w.connected_enabled AND clock_timestamp()>=w.not_before AND clock_timestamp()<w.not_after FOR SHARE OF w;
    IF NOT FOUND THEN RETURN; END IF;

    SELECT i.* INTO saved FROM v2_voice.callback_physical_end_pilot_intents AS i
    WHERE (i.tenant_id,i.attempt_id,i.runtime_id,i.request_id)=(p_tenant,p_attempt,p_runtime,p_request);
    IF NOT FOUND OR saved.connected_lease_id IS NULL THEN RETURN; END IF;
    SELECT c.* INTO acquired FROM v2_voice.callback_physical_end_pilot_claims AS c
    WHERE (c.tenant_id,c.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF (acquired.request_id,acquired.role_oid,acquired.leaf_fingerprint)=(p_request,caller_oid,p_leaf)
            AND acquired.claimed_at>=saved.requested_at AND acquired.claimed_at<saved.deadline
            AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after THEN
            RETURN QUERY SELECT 'replayed'::text,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,
                NULL::uuid,NULL::uuid,NULL::bytea,NULL::bigint,NULL::timestamptz,NULL::timestamptz,NULL::timestamptz,
                NULL::uuid,NULL::bytea,NULL::timestamptz,NULL::timestamptz;
        END IF;
        RETURN;
    END IF;

    IF NOT v2_identity.lock_agent_session(p_tenant,saved.agent_id,saved.session_hash) THEN RETURN; END IF;
    SELECT s.* INTO scope FROM v2_voice.callback_physical_connected_end_current(p_tenant,p_attempt) AS s;
    IF NOT FOUND OR (saved.interaction_id,saved.agent_id,saved.pickup_revision,saved.session_hash,saved.runtime_id,saved.bound_epoch,
        saved.bridge_grant_id,saved.switch_core,saved.adapter_boot,saved.station_leg,saved.recipient_leg,saved.token_digest,
        saved.bridge_sequence,saved.bridge_commit_at,saved.connected_lease_id,saved.connected_scope_digest,saved.setup_until,saved.connected_until) IS DISTINCT FROM
        (scope.interaction_id,scope.agent_id,scope.pickup_revision,scope.session_hash,scope.runtime_id,scope.bound_epoch,
         scope.bridge_grant_id,scope.switch_core,scope.adapter_boot,scope.station_leg,scope.recipient_leg,scope.token_digest,
         scope.bridge_sequence,scope.bridge_commit_at,scope.lease_id,scope.scope_digest,scope.setup_until,scope.connected_until) THEN RETURN; END IF;
    instant := clock_timestamp();
    cutoff := least(scope.valid_until,auth.not_after);
    IF instant<greatest(saved.requested_at,scope.setup_until,auth.not_before) OR instant>=saved.deadline OR saved.deadline>cutoff THEN RETURN; END IF;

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
        saved.bridge_commit_at,saved.requested_at,saved.deadline,saved.connected_lease_id,saved.connected_scope_digest,saved.setup_until,saved.connected_until;
END;
$claim$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.callback_physical_connected_end_current(uuid,uuid) OWNER TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.pilot_request_callback_physical_connected_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) OWNER TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.pilot_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) OWNER TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.pilot_claim_callback_physical_connected_end(bytea,uuid,uuid,uuid,uuid) OWNER TO v2_callback_physical_end_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_end_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_physical_connected_end_current(uuid,uuid),
    v2_voice.pilot_request_callback_physical_connected_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.pilot_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.pilot_claim_callback_physical_connected_end(bytea,uuid,uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_request_callback_physical_connected_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) TO v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea) TO v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_claim_callback_physical_connected_end(bytea,uuid,uuid,uuid,uuid) TO v2_callback_physical_end_worker_qa;
