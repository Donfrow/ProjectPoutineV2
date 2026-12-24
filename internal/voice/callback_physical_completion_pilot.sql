-- Disposable completion for the original Agent and durable physical wrap-up.
DO $role$
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'physical callback completion requires a disposable qualification database';
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname='v2_callback_physical_completion_definer') THEN
        CREATE ROLE v2_callback_physical_completion_definer NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
    END IF;
    IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname='v2_callback_physical_completion_definer'
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin))
        OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname='v2_callback_physical_completion_definer') THEN
        RAISE EXCEPTION 'unexpected physical callback completion role privileges';
    END IF;
END;
$role$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_physical_completions (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    request_id uuid NOT NULL,
    wrap_revision bigint NOT NULL CHECK (wrap_revision BETWEEN 4 AND 9223372036854775806),
    completed_revision bigint NOT NULL CHECK (completed_revision-wrap_revision=1),
    pickup_event_id uuid NOT NULL,
    wrap_event_id uuid NOT NULL,
    event_id uuid NOT NULL,
    receipt_digest bytea NOT NULL CHECK (octet_length(receipt_digest)=32),
    completed_at timestamptz NOT NULL CHECK (isfinite(completed_at)),
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    UNIQUE (tenant_id,event_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_physical_terminal_pilot_wraps(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,receipt_digest) REFERENCES v2_voice.callback_physical_terminal_pilot_receipts(tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,request_id) REFERENCES v2_routing.completion_receipts(tenant_id,request_id),
    FOREIGN KEY (tenant_id,pickup_event_id) REFERENCES v2_routing.outbox(tenant_id,id),
    FOREIGN KEY (tenant_id,wrap_event_id) REFERENCES v2_routing.outbox(tenant_id,id),
    FOREIGN KEY (tenant_id,event_id) REFERENCES v2_routing.outbox(tenant_id,id)
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_physical_completion() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    RAISE EXCEPTION 'physical callback completion history is immutable' USING ERRCODE='23514';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_physical_completion() FROM PUBLIC;

ALTER TABLE v2_voice.callback_physical_completions OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_physical_completions ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_physical_completions FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_physical_completions FROM PUBLIC,v2_routing;
DROP TRIGGER IF EXISTS preserve_physical_completion ON v2_voice.callback_physical_completions;
CREATE TRIGGER preserve_physical_completion BEFORE UPDATE OR DELETE ON v2_voice.callback_physical_completions
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_physical_completion();
DROP TRIGGER IF EXISTS preserve_physical_completion_truncate ON v2_voice.callback_physical_completions;
CREATE TRIGGER preserve_physical_completion_truncate BEFORE TRUNCATE ON v2_voice.callback_physical_completions
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_physical_completion();

GRANT USAGE ON SCHEMA v2_voice,v2_identity,v2_routing TO v2_callback_physical_completion_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_physical_completion_definer;
GRANT SELECT,INSERT ON v2_voice.callback_physical_completions TO v2_callback_physical_completion_definer;
GRANT SELECT ON v2_voice.callback_physical_terminal_pilot_wraps TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,bridge_grant_id,switch_core,station_leg,recipient_leg,station_sequence,
    recipient_sequence,station_raw_at,recipient_raw_at,bridge_sequence,bridge_commit_at,pickup_event_id,pickup_revision,
    canonical_body,digest,recorded_at) ON v2_voice.callback_physical_terminal_pilot_receipts TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,attempt_id,switch_core,native_sequence,leg) ON v2_voice.callback_physical_terminal_pilot_sequences
    TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,attempt_id,grant_id,interaction_id,revision,event_id,bridge_sequence,commit_at,projected_at)
    ON v2_voice.callback_physical_pickups TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,attempt_id,grant_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg,original_deadline,granted_at)
    ON v2_voice.callback_physical_bridge_grants TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,station_leg,recipient_leg,granted_at)
    ON v2_voice.callback_custody_execution_grants TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,binding,queue_id,deadline,settled_at,
    settlement_kind,station_leg,evidence_at)
    ON v2_voice.callback_station_claims TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,runtime_id,retired_at,drained_at)
    ON v2_voice.callback_station_runtimes TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
    station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,session_hash,deadline,state),UPDATE (state)
    ON v2_voice.callback_reservations TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,id,queue_id,assigned_agent_id,work_kind,state,revision),UPDATE (state,revision)
    ON v2_routing.interactions TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,agent_id,idle_since),UPDATE (idle_since) ON v2_routing.agent_state TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at),
    INSERT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_physical_completion_definer;
GRANT SELECT,INSERT ON v2_routing.completion_receipts TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,id,label) ON v2_routing.dispositions TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,group_id,disposition_id) ON v2_routing.disposition_group_members TO v2_callback_physical_completion_definer;
GRANT SELECT (tenant_id,queue_id,group_id) ON v2_routing.queue_disposition_groups TO v2_callback_physical_completion_definer;

DO $policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_physical_completions'::regclass,
        'v2_voice.callback_physical_terminal_pilot_wraps'::regclass,'v2_voice.callback_physical_terminal_pilot_receipts'::regclass,
        'v2_voice.callback_physical_terminal_pilot_sequences'::regclass,'v2_voice.callback_physical_pickups'::regclass,
        'v2_voice.callback_physical_bridge_grants'::regclass,'v2_voice.callback_custody_execution_grants'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_station_runtimes'::regclass,
        'v2_voice.callback_joined_attempts'::regclass,'v2_voice.callback_reservations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS physical_completion_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_completion_read ON %s FOR SELECT TO v2_callback_physical_completion_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
END;
$policies$;

DROP POLICY IF EXISTS physical_completion_insert ON v2_voice.callback_physical_completions;
CREATE POLICY physical_completion_insert ON v2_voice.callback_physical_completions
    FOR INSERT TO v2_callback_physical_completion_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS physical_completion_reservation ON v2_voice.callback_reservations;
CREATE POLICY physical_completion_reservation ON v2_voice.callback_reservations
    FOR UPDATE TO v2_callback_physical_completion_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='connected')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='completed');
DROP POLICY IF EXISTS physical_completion_work ON v2_routing.interactions;
CREATE POLICY physical_completion_work ON v2_routing.interactions AS RESTRICTIVE
    FOR UPDATE TO v2_callback_physical_completion_definer
    USING (work_kind='callback' AND state='callback_wrap_up') WITH CHECK (work_kind='callback' AND state='callback_completed');
DROP POLICY IF EXISTS physical_completion_outbox ON v2_routing.outbox;
CREATE POLICY physical_completion_outbox ON v2_routing.outbox AS RESTRICTIVE
    FOR INSERT TO v2_callback_physical_completion_definer WITH CHECK (event_kind='interaction.callback_completed');

CREATE OR REPLACE FUNCTION v2_voice.lock_callback_physical_completion_owner(p_tenant uuid,p_agent uuid,p_session bytea)
RETURNS boolean LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp AS $owner$
BEGIN
    IF current_setting('transaction_isolation')<>'read committed' OR p_tenant IS NULL OR p_agent IS NULL
       OR octet_length(p_session) IS DISTINCT FROM 32 OR p_session=decode(repeat('00',32),'hex') THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    RETURN v2_identity.lock_agent_session(p_tenant,p_agent,p_session);
END;
$owner$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_completion_options(p_tenant uuid,p_queue uuid)
RETURNS TABLE(id text,label text) LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $menu$
    WITH assigned AS (
        SELECT q.group_id FROM v2_routing.queue_disposition_groups AS q WHERE (q.tenant_id,q.queue_id)=(p_tenant,p_queue)
    )
    SELECT d.id,d.label FROM v2_routing.dispositions AS d
    WHERE d.tenant_id=p_tenant AND (NOT EXISTS (SELECT FROM assigned) OR EXISTS (
        SELECT FROM v2_routing.disposition_group_members AS m JOIN assigned AS a ON a.group_id=m.group_id
        WHERE m.tenant_id=d.tenant_id AND m.disposition_id=d.id))
    ORDER BY lower(d.label),d.id LIMIT 100
$menu$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_completion_scope(p_tenant uuid,p_agent uuid,p_attempt uuid,p_session bytea)
RETURNS TABLE(linked_interaction uuid,original_queue uuid,work_revision bigint,work_state text,
    wrap_revision bigint,pickup_event uuid,wrap_event uuid,receipt_digest bytea)
LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $scope$
DECLARE
    work record;
    wrap_record v2_voice.callback_physical_terminal_pilot_wraps%ROWTYPE;
    evidence record;
    pickup record;
    bridge record;
BEGIN
    SELECT r.interaction_id,r.queue_id,r.binding,r.offer_revision,r.deadline,r.state AS reservation_state,i.state,i.revision
        INTO work
    FROM v2_voice.callback_reservations AS r
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
    WHERE (r.tenant_id,r.agent_id,r.attempt_id,r.session_hash)=(p_tenant,p_agent,p_attempt,p_session)
      AND i.work_kind='callback' AND r.offer_revision BETWEEN 1 AND 9223372036854775803
      AND ((i.state='callback_wrap_up' AND r.state='connected' AND i.revision-3=r.offer_revision)
           OR (i.state='callback_completed' AND r.state='completed' AND i.revision-4=r.offer_revision));
    IF NOT FOUND THEN RETURN; END IF;

    SELECT w.* INTO wrap_record FROM v2_voice.callback_physical_terminal_pilot_wraps AS w
    WHERE (w.tenant_id,w.attempt_id,w.interaction_id,w.agent_id,w.revision)=(p_tenant,p_attempt,work.interaction_id,p_agent,work.offer_revision+3);
    IF NOT FOUND THEN RETURN; END IF;
    SELECT t.runtime_id,t.bridge_grant_id,t.switch_core,t.station_leg,t.recipient_leg,t.station_sequence,t.recipient_sequence,
        t.station_raw_at,t.recipient_raw_at,t.bridge_sequence,t.bridge_commit_at,t.pickup_event_id,t.pickup_revision,t.recorded_at
    INTO evidence FROM v2_voice.callback_physical_terminal_pilot_receipts AS t
    WHERE (t.tenant_id,t.attempt_id,t.digest)=(p_tenant,p_attempt,wrap_record.receipt_digest)
        AND sha256(t.canonical_body)=t.digest;
    IF NOT FOUND OR wrap_record.occurred_at<>greatest(evidence.station_raw_at,evidence.recipient_raw_at)
        OR least(evidence.station_raw_at,evidence.recipient_raw_at)<evidence.bridge_commit_at
        OR wrap_record.projected_at<evidence.recorded_at OR wrap_record.projected_at>statement_timestamp() THEN RETURN; END IF;
    IF (SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_sequences AS s
        WHERE (s.tenant_id,s.attempt_id,s.switch_core)=(p_tenant,p_attempt,evidence.switch_core)
         AND (s.leg,s.native_sequence) IN ((evidence.station_leg,evidence.station_sequence),
                                          (evidence.recipient_leg,evidence.recipient_sequence)))<>2 THEN RETURN; END IF;

    SELECT p.event_id,p.revision,p.bridge_sequence,p.commit_at,p.projected_at INTO pickup
    FROM v2_voice.callback_physical_pickups AS p
    WHERE (p.tenant_id,p.attempt_id,p.grant_id,p.interaction_id,p.event_id,p.revision,p.bridge_sequence,p.commit_at)
        =(p_tenant,p_attempt,evidence.bridge_grant_id,work.interaction_id,evidence.pickup_event_id,evidence.pickup_revision,
          evidence.bridge_sequence,evidence.bridge_commit_at);
    IF NOT FOUND OR pickup.revision<>wrap_record.revision-1 OR pickup.projected_at>evidence.recorded_at THEN RETURN; END IF;
    SELECT g.adapter_boot,g.granted_at INTO bridge FROM v2_voice.callback_physical_bridge_grants AS g
    WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.grant_id,g.switch_core,g.station_leg,g.recipient_leg,g.original_deadline)
        =(p_tenant,p_attempt,evidence.runtime_id,evidence.bridge_grant_id,evidence.switch_core,evidence.station_leg,evidence.recipient_leg,work.deadline);
    IF NOT FOUND OR pickup.commit_at<bridge.granted_at THEN RETURN; END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_station_claims AS c
        WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.binding,c.queue_id,c.deadline)
            =(p_tenant,p_attempt,evidence.runtime_id,evidence.switch_core,bridge.adapter_boot,work.binding,work.queue_id,work.deadline)
          AND (c.settled_at IS NULL OR (
              work.state='callback_completed' AND work.reservation_state='completed'
              AND c.settlement_kind='station-terminal'
              AND (c.station_leg,c.evidence_at)=(evidence.station_leg,evidence.station_raw_at)
              AND EXISTS (SELECT FROM v2_voice.callback_station_runtimes AS v
                  WHERE (v.tenant_id,v.runtime_id,v.retired_at,v.drained_at)=(p_tenant,evidence.runtime_id,c.settled_at,c.settled_at))
              AND EXISTS (SELECT FROM v2_voice.callback_physical_completion_receipt(p_tenant,p_agent,p_attempt,
                  work.interaction_id,work.queue_id,wrap_record.revision,pickup.event_id,wrap_record.event_id,wrap_record.receipt_digest) AS h
                  WHERE h.revision=work.revision AND h.completed_at>=evidence.recorded_at AND h.completed_at<=c.settled_at)
          ))) OR NOT EXISTS (
        SELECT FROM v2_voice.callback_joined_attempts AS j
        JOIN v2_voice.callback_custody_execution_grants AS v ON (v.tenant_id,v.attempt_id,v.station_leg,v.recipient_leg,v.granted_at)
            =(j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.claimed_at)
        WHERE (j.tenant_id,j.attempt_id,v.runtime_id,j.station_leg,j.recipient_leg)
            =(p_tenant,p_attempt,evidence.runtime_id,evidence.station_leg,evidence.recipient_leg)
          AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
              j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0)
        THEN RETURN; END IF;

    IF NOT EXISTS (SELECT FROM v2_routing.outbox AS o
        WHERE (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
            =(p_tenant,pickup.event_id,work.interaction_id,pickup.revision,'interaction.callback_bridged',p_agent,pickup.commit_at))
       OR NOT EXISTS (SELECT FROM v2_routing.outbox AS o
        WHERE (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
            =(p_tenant,wrap_record.event_id,work.interaction_id,wrap_record.revision,'interaction.callback_wrap_up',p_agent,wrap_record.occurred_at))
       THEN RETURN; END IF;
    RETURN QUERY SELECT work.interaction_id,work.queue_id,work.revision,work.state,wrap_record.revision,
        pickup.event_id,wrap_record.event_id,wrap_record.receipt_digest;
END;
$scope$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_completion_receipt(
    p_tenant uuid,p_agent uuid,p_attempt uuid,p_interaction uuid,p_queue uuid,
    p_wrap_revision bigint,p_pickup_event uuid,p_wrap_event uuid,p_receipt_digest bytea
) RETURNS TABLE(request_id uuid,revision bigint,completed_at timestamptz,disposition_id text,disposition_label text)
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $receipt$
    SELECT c.request_id,c.completed_revision,c.completed_at,d.disposition_id,d.disposition_label
    FROM v2_voice.callback_physical_completions AS c
    JOIN v2_routing.completion_receipts AS d ON (d.tenant_id,d.request_id,d.interaction_id,d.agent_id,d.from_revision)
        =(c.tenant_id,c.request_id,c.interaction_id,c.agent_id,c.wrap_revision)
    JOIN v2_routing.outbox AS o ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
        =(c.tenant_id,c.event_id,c.interaction_id,c.completed_revision,'interaction.callback_completed',c.agent_id,c.completed_at)
    WHERE (c.tenant_id,c.attempt_id,c.agent_id,c.interaction_id,c.queue_id,c.wrap_revision,c.pickup_event_id,c.wrap_event_id,c.receipt_digest)
        =(p_tenant,p_attempt,p_agent,p_interaction,p_queue,p_wrap_revision,p_pickup_event,p_wrap_event,p_receipt_digest)
$receipt$;

-- An internal predicate for authenticated terminal reporters and Wrap-up
-- workers. It verifies historical completion without the old browser session.
CREATE OR REPLACE FUNCTION v2_voice.callback_physical_completion_confirms_terminal_history(
    p_tenant uuid,p_attempt uuid,p_runtime uuid
) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $historical$
    SELECT EXISTS (
        SELECT FROM v2_voice.callback_physical_completions AS c
        JOIN v2_voice.callback_physical_terminal_pilot_wraps AS w
            ON (w.tenant_id,w.attempt_id,w.interaction_id,w.agent_id,w.revision,w.event_id,w.receipt_digest)
                =(c.tenant_id,c.attempt_id,c.interaction_id,c.agent_id,c.wrap_revision,c.wrap_event_id,c.receipt_digest)
        JOIN v2_voice.callback_physical_terminal_pilot_receipts AS t
            ON (t.tenant_id,t.attempt_id,t.pickup_event_id,t.digest)=(c.tenant_id,c.attempt_id,c.pickup_event_id,c.receipt_digest)
        JOIN v2_voice.callback_physical_pickups AS p
            ON (p.tenant_id,p.attempt_id,p.grant_id,p.event_id,p.interaction_id,p.revision,p.bridge_sequence,p.commit_at)
                =(t.tenant_id,t.attempt_id,t.bridge_grant_id,t.pickup_event_id,c.interaction_id,t.pickup_revision,t.bridge_sequence,t.bridge_commit_at)
        JOIN v2_voice.callback_reservations AS r
            ON (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.agent_id,r.offer_revision)
                =(c.tenant_id,c.attempt_id,c.interaction_id,c.queue_id,c.agent_id,c.wrap_revision-3)
        JOIN v2_routing.interactions AS i
            ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)
                =(c.tenant_id,c.interaction_id,c.queue_id,c.agent_id,c.completed_revision)
        JOIN v2_routing.outbox AS o
            ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(w.tenant_id,w.event_id,w.interaction_id,w.revision,'interaction.callback_wrap_up',w.agent_id,w.occurred_at)
        WHERE p_tenant=nullif(current_setting('app.current_tenant',true),'')::uuid
          AND SESSION_USER IN ('v2_callback_physical_terminal_report_runtime_qa','v2_callback_physical_terminal_wrap_runtime_qa')
          AND (c.tenant_id,c.attempt_id,t.runtime_id)=(p_tenant,p_attempt,p_runtime)
          AND p.revision=w.revision-1 AND c.completed_revision-1=w.revision
          AND (i.work_kind,i.state,r.state)=('callback','callback_completed','completed')
          AND w.occurred_at=greatest(t.station_raw_at,t.recipient_raw_at)
          AND sha256(t.canonical_body)=t.digest AND t.recorded_at<=w.projected_at AND w.projected_at<=c.completed_at
          AND c.completed_at<=statement_timestamp()
          AND EXISTS (SELECT FROM v2_voice.callback_physical_completion_receipt(
              c.tenant_id,c.agent_id,c.attempt_id,c.interaction_id,c.queue_id,c.wrap_revision,c.pickup_event_id,c.wrap_event_id,c.receipt_digest))
    )
$historical$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_read_callback_physical_wrap_up(p_tenant uuid,p_agent uuid,p_attempt uuid,p_session bytea)
RETURNS TABLE(attempt_id uuid,interaction_id uuid,queue_id uuid,revision bigint,state text,dispositions jsonb)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $read$
DECLARE
    selected_attempt uuid := p_attempt;
    candidates uuid[];
    scope record;
    menu jsonb := '[]'::jsonb;
BEGIN
    IF NOT v2_voice.lock_callback_physical_completion_owner(p_tenant,p_agent,p_session) THEN RETURN; END IF;
    IF p_attempt IS NULL THEN
        SELECT array_agg(candidate.id) INTO candidates FROM (
            SELECT r.attempt_id AS id
            FROM v2_voice.callback_reservations AS r
            JOIN v2_voice.callback_physical_terminal_pilot_wraps AS w ON (w.tenant_id,w.attempt_id,w.interaction_id,w.agent_id)
                =(r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id)
            JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)
                =(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id,w.revision)
            WHERE (r.tenant_id,r.agent_id,r.session_hash)=(p_tenant,p_agent,p_session) AND r.state='connected'
              AND i.work_kind='callback' AND i.state='callback_wrap_up'
            ORDER BY r.attempt_id LIMIT 2
        ) AS candidate;
        IF cardinality(candidates) IS DISTINCT FROM 1 THEN RETURN; END IF;
        selected_attempt := candidates[1];
    END IF;

    SELECT s.* INTO scope FROM v2_voice.callback_physical_completion_scope(p_tenant,p_agent,selected_attempt,p_session) AS s;
    IF NOT FOUND THEN RETURN; END IF;
    IF scope.work_state='callback_wrap_up' THEN
        SELECT coalesce(jsonb_agg(jsonb_build_object('id',d.id,'label',d.label) ORDER BY lower(d.label),d.id),'[]'::jsonb)
        INTO menu FROM v2_voice.callback_physical_completion_options(p_tenant,scope.original_queue) AS d;
    ELSIF NOT EXISTS (SELECT FROM v2_voice.callback_physical_completion_receipt(
        p_tenant,p_agent,selected_attempt,scope.linked_interaction,scope.original_queue,scope.wrap_revision,
        scope.pickup_event,scope.wrap_event,scope.receipt_digest) AS c WHERE c.revision=scope.work_revision) THEN
        RETURN;
    END IF;
    IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RETURN; END IF;
    RETURN QUERY SELECT selected_attempt,scope.linked_interaction,scope.original_queue,scope.work_revision,scope.work_state,menu;
END;
$read$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_complete_callback_physical_wrap_up(
    p_tenant uuid,p_agent uuid,p_attempt uuid,p_interaction uuid,p_wrap_revision bigint,p_session bytea,p_request uuid,p_disposition text DEFAULT NULL
) RETURNS TABLE(outcome text,interaction_id uuid,revision bigint,completed_at timestamptz,disposition_id text,disposition_label text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $complete$
DECLARE
    scope record;
    saved record;
    choice text := nullif(p_disposition,'');
    label text;
    new_revision bigint;
    instant timestamptz;
    event uuid;
BEGIN
    IF p_attempt IS NULL OR p_interaction IS NULL OR p_request IS NULL OR p_request='00000000-0000-0000-0000-000000000000'::uuid
       OR coalesce(p_wrap_revision,0)<4 OR p_wrap_revision=9223372036854775807
       OR NOT v2_voice.lock_callback_physical_completion_owner(p_tenant,p_agent,p_session) THEN RETURN; END IF;
    SELECT s.* INTO scope FROM v2_voice.callback_physical_completion_scope(p_tenant,p_agent,p_attempt,p_session) AS s;
    IF NOT FOUND OR scope.linked_interaction<>p_interaction THEN RETURN; END IF;
    IF scope.wrap_revision<>p_wrap_revision THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::text,NULL::text;
        RETURN;
    END IF;

    IF scope.work_state='callback_completed' THEN
        SELECT c.* INTO saved FROM v2_voice.callback_physical_completion_receipt(p_tenant,p_agent,p_attempt,
            p_interaction,scope.original_queue,p_wrap_revision,scope.pickup_event,scope.wrap_event,scope.receipt_digest) AS c;
        IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RETURN; END IF;
        IF saved.request_id=p_request AND saved.revision=scope.work_revision AND saved.disposition_id IS NOT DISTINCT FROM choice THEN
            RETURN QUERY SELECT 'replayed'::text,p_interaction,saved.revision,saved.completed_at,saved.disposition_id,saved.disposition_label;
        ELSE
            RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::text,NULL::text;
        END IF;
        RETURN;
    END IF;
    IF EXISTS (SELECT FROM v2_routing.completion_receipts AS d
        WHERE d.tenant_id=p_tenant AND (d.request_id=p_request OR d.interaction_id=p_interaction)) THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::text,NULL::text;
        RETURN;
    END IF;
    IF choice IS NOT NULL THEN
        IF choice COLLATE "C" !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$' OR lower(choice COLLATE "C") LIKE 'dgrp-%' THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::text,NULL::text;
            RETURN;
        END IF;
        SELECT d.label INTO label FROM v2_voice.callback_physical_completion_options(p_tenant,scope.original_queue) AS d WHERE d.id=choice;
        IF NOT FOUND THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::text,NULL::text;
            RETURN;
        END IF;
    END IF;

    PERFORM set_config('synchronous_commit','on',true);
    instant := clock_timestamp();
    event := gen_random_uuid();
    new_revision := p_wrap_revision+1;
    BEGIN
        UPDATE v2_routing.interactions AS i SET state='callback_completed',revision=new_revision
        WHERE (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.work_kind,i.state,i.revision)
            =(p_tenant,p_interaction,scope.original_queue,p_agent,'callback','callback_wrap_up',p_wrap_revision);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1018'; END IF;
        UPDATE v2_voice.callback_reservations AS r SET state='completed'
        WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.agent_id,r.session_hash,r.state)
            =(p_tenant,p_attempt,p_interaction,scope.original_queue,p_agent,p_session,'connected');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1018'; END IF;
        UPDATE v2_routing.agent_state AS a SET idle_since=instant WHERE (a.tenant_id,a.agent_id)=(p_tenant,p_agent);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1018'; END IF;
        INSERT INTO v2_routing.completion_receipts (tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label)
        VALUES (p_tenant,p_interaction,p_agent,p_request,p_wrap_revision,choice,label);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1018'; END IF;
        INSERT INTO v2_routing.outbox (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,event,p_interaction,new_revision,'interaction.callback_completed',p_agent,instant);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1018'; END IF;
        INSERT INTO v2_voice.callback_physical_completions (tenant_id,attempt_id,interaction_id,queue_id,agent_id,request_id,
            wrap_revision,completed_revision,pickup_event_id,wrap_event_id,event_id,receipt_digest,completed_at)
        VALUES (p_tenant,p_attempt,p_interaction,scope.original_queue,p_agent,p_request,p_wrap_revision,new_revision,
            scope.pickup_event,scope.wrap_event,event,scope.receipt_digest,instant);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1018'; END IF;
        IF clock_timestamp()<instant OR NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) THEN RAISE SQLSTATE 'P1018'; END IF;
    EXCEPTION WHEN unique_violation OR SQLSTATE 'P1018' THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::bigint,NULL::timestamptz,NULL::text,NULL::text;
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,p_interaction,new_revision,instant,choice,label;
END;
$complete$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_completion_definer;
DO $functions$
DECLARE
    fn regprocedure;
BEGIN
    FOREACH fn IN ARRAY ARRAY['v2_voice.lock_callback_physical_completion_owner(uuid,uuid,bytea)'::regprocedure,
        'v2_voice.callback_physical_completion_options(uuid,uuid)'::regprocedure,
        'v2_voice.callback_physical_completion_scope(uuid,uuid,uuid,bytea)'::regprocedure,
        'v2_voice.callback_physical_completion_receipt(uuid,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bytea)'::regprocedure,
        'v2_voice.callback_physical_completion_confirms_terminal_history(uuid,uuid,uuid)'::regprocedure,
        'v2_voice.pilot_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea)'::regprocedure,
        'v2_voice.pilot_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)'::regprocedure] LOOP
        EXECUTE format('ALTER FUNCTION %s OWNER TO v2_callback_physical_completion_definer',fn);
        EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC,v2_routing',fn);
    END LOOP;
END;
$functions$;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_completion_definer;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea),
    v2_voice.pilot_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text) TO v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.callback_physical_completion_confirms_terminal_history(uuid,uuid,uuid)
    TO v2_callback_physical_terminal_report_definer,v2_callback_physical_terminal_wrap_definer;
