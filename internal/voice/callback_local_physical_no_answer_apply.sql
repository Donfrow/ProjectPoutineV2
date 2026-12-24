-- Apply installed physical no-answer only after both independent stored receipts.
-- Requires callback_local_deferral.sql and callback_local_physical_no_answer_receipts.sql.
DO $role$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_install WHERE version=1)
        OR to_regclass('v2_voice.callback_local_no_answer_receipts') IS NULL THEN
        RAISE EXCEPTION 'physical no-answer application requires the deferral and receipt catalogs';
    END IF;
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_callback_no_answer_apply') THEN
        CREATE ROLE v2_callback_no_answer_apply NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
    END IF;
    IF EXISTS (SELECT FROM pg_roles WHERE rolname='v2_callback_no_answer_apply'
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls))
        OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname='v2_callback_no_answer_apply') THEN RAISE EXCEPTION 'unexpected physical no-answer apply role'; END IF;
END;
$role$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_no_answer_apply_registry (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    role_oid oid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32 AND leaf_fingerprint<>decode(repeat('00',32),'hex')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_local_no_answer_outcomes (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    original_enqueued_at timestamptz NOT NULL CHECK (isfinite(original_enqueued_at)),
    station_digest bytea NOT NULL CHECK (octet_length(station_digest)=32),
    recipient_digest bytea NOT NULL CHECK (octet_length(recipient_digest)=32 AND station_digest<>recipient_digest),
    customer_attempt_count integer NOT NULL CHECK (customer_attempt_count BETWEEN 1 AND 100),
    max_attempts integer NOT NULL CHECK (max_attempts BETWEEN 1 AND 100 AND customer_attempt_count<=max_attempts),
    interaction_state text NOT NULL CHECK (interaction_state IN ('callback_deferred','callback_exhausted')),
    revision bigint NOT NULL CHECK (revision>=3),
    due_at timestamptz,
    occurred_at timestamptz NOT NULL CHECK (isfinite(occurred_at)),
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,interaction_id,customer_attempt_count),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_local_no_answer_apply_registry(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id,station_digest) REFERENCES v2_voice.callback_local_no_answer_receipts(tenant_id,attempt_id,digest),
    FOREIGN KEY (tenant_id,attempt_id,recipient_digest) REFERENCES v2_voice.callback_local_no_answer_receipts(tenant_id,attempt_id,digest),
    CHECK ((interaction_state='callback_deferred')=(customer_attempt_count<max_attempts)
        AND (interaction_state='callback_deferred')=(due_at IS NOT NULL) AND (due_at IS NULL OR (isfinite(due_at) AND due_at>occurred_at)))
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_physical_no_answer_outcome() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    IF TG_TABLE_NAME='callback_local_no_answer_apply_registry' AND TG_OP='UPDATE'
        AND (to_jsonb(NEW)-'enabled')=(to_jsonb(OLD)-'enabled') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'physical no-answer outcome history is immutable' USING ERRCODE='42501';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_physical_no_answer_outcome() FROM PUBLIC;

DO $policies$
DECLARE relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_local_no_answer_apply_registry'::regclass,
        'v2_voice.callback_local_no_answer_outcomes'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_local_no_answer_apply ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_local_no_answer_apply BEFORE UPDATE OR DELETE ON %s
            FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_physical_no_answer_outcome()',relation);
        EXECUTE format('DROP TRIGGER IF EXISTS preserve_local_no_answer_apply_truncate ON %s',relation);
        EXECUTE format('CREATE TRIGGER preserve_local_no_answer_apply_truncate BEFORE TRUNCATE ON %s
            FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_physical_no_answer_outcome()',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_local_no_answer_apply_registry'::regclass,
        'v2_voice.callback_local_no_answer_outcomes'::regclass,'v2_voice.callback_local_no_answer_receipts'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,'v2_voice.callback_physical_bridge_grants'::regclass,
        'v2_voice.callback_physical_pickups'::regclass,'v2_voice.callback_physical_end_pilot_intents'::regclass,'v2_routing.agent_state'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS local_no_answer_apply_read ON %s',relation);
        EXECUTE format('CREATE POLICY local_no_answer_apply_read ON %s FOR SELECT TO v2_callback_deferral_source_definer
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
    END LOOP;
END;
$policies$;
DROP POLICY IF EXISTS local_no_answer_apply_registry_lock ON v2_voice.callback_local_no_answer_apply_registry;
CREATE POLICY local_no_answer_apply_registry_lock ON v2_voice.callback_local_no_answer_apply_registry FOR UPDATE
    TO v2_callback_deferral_source_definer USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS local_no_answer_apply_outcome_append ON v2_voice.callback_local_no_answer_outcomes;
CREATE POLICY local_no_answer_apply_outcome_append ON v2_voice.callback_local_no_answer_outcomes FOR INSERT
    TO v2_callback_deferral_source_definer WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS local_no_answer_apply_claim_settle ON v2_voice.callback_station_claims;
CREATE POLICY local_no_answer_apply_claim_settle ON v2_voice.callback_station_claims FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND settled_at IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND settled_at IS NOT NULL AND settlement_kind='station-terminal');
DROP POLICY IF EXISTS local_no_answer_apply_join_settle ON v2_voice.callback_joined_attempts;
CREATE POLICY local_no_answer_apply_join_settle ON v2_voice.callback_joined_attempts FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND finalized_at IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND finalized_at IS NOT NULL AND final_outcome='no-bridge');
DROP POLICY IF EXISTS local_no_answer_apply_close ON v2_voice.callback_reservations;
CREATE POLICY local_no_answer_apply_close ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state IN ('no_answer_deferred','no_answer_exhausted'));
DROP POLICY IF EXISTS local_no_answer_apply_work ON v2_routing.interactions;
CREATE POLICY local_no_answer_apply_work ON v2_routing.interactions FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state IN ('callback_deferred','callback_exhausted'));
DROP POLICY IF EXISTS local_no_answer_apply_agent ON v2_routing.agent_state;
CREATE POLICY local_no_answer_apply_agent ON v2_routing.agent_state FOR UPDATE TO v2_callback_deferral_source_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS local_no_answer_apply_event ON v2_routing.outbox;
CREATE POLICY local_no_answer_apply_event ON v2_routing.outbox FOR INSERT TO v2_callback_deferral_source_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND agent_id IS NOT NULL
        AND event_kind IN ('interaction.callback_deferred','interaction.callback_exhausted'));

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_no_answer_apply;
GRANT SELECT,UPDATE (enabled) ON v2_voice.callback_local_no_answer_apply_registry TO v2_callback_deferral_source_definer;
GRANT SELECT,INSERT ON v2_voice.callback_local_no_answer_outcomes TO v2_callback_deferral_source_definer;
GRANT SELECT ON v2_voice.callback_local_no_answer_receipts TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,deadline,settled_at,stop_reason),
    UPDATE (settled_at,settlement_kind,station_leg,evidence_at) ON v2_voice.callback_station_claims TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,bridge_claimed_at,bridge_seq,bridge_at,
    station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at),
    UPDATE (station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_physical_pickups,v2_voice.callback_physical_bridge_grants,
    v2_voice.callback_physical_end_pilot_intents TO v2_callback_deferral_source_definer;
GRANT SELECT (offer_revision,deadline),UPDATE (state) ON v2_voice.callback_reservations TO v2_callback_deferral_source_definer;
GRANT UPDATE (state,assigned_agent_id,revision) ON v2_routing.interactions TO v2_callback_deferral_source_definer;
GRANT SELECT (tenant_id,agent_id,available,idle_since),UPDATE (idle_since) ON v2_routing.agent_state TO v2_callback_deferral_source_definer;
GRANT INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_deferral_source_definer;

CREATE OR REPLACE FUNCTION v2_voice.installed_apply_callback_no_answer(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,
    p_station_digest bytea,p_recipient_digest bytea)
RETURNS TABLE(outcome text,interaction_id uuid,customer_attempt_count integer,interaction_state text,revision bigint,due_at timestamptz,occurred_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $apply$
DECLARE
    caller_oid oid;
    grant_window record;
    prior record;
    scope record;
    policy_max integer;
    previous_count integer;
    highest_count integer;
    next_state text;
    next_reservation text;
    next_event text;
    applied_at timestamptz;
    schedule record;
    scheduled_due timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_no_answer_apply' OR current_setting('transaction_isolation')<>'read committed'
        OR p_tenant IS NULL OR p_attempt IS NULL OR p_runtime IS NULL OR octet_length(p_leaf) IS DISTINCT FROM 32
        OR p_leaf=decode(repeat('00',32),'hex') OR octet_length(p_station_digest) IS DISTINCT FROM 32
        OR octet_length(p_recipient_digest) IS DISTINCT FROM 32 OR p_station_digest=p_recipient_digest THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM pg_roles WHERE oid=caller_oid AND rolcanlogin) THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry AS a
        WHERE (a.tenant_id,a.attempt_id,a.runtime_id,a.role_oid,a.leaf_fingerprint)=(p_tenant,p_attempt,p_runtime,caller_oid,p_leaf)
          AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT a.not_before,a.not_after INTO grant_window FROM v2_voice.callback_local_no_answer_apply_registry AS a
    WHERE (a.tenant_id,a.attempt_id,a.runtime_id,a.role_oid,a.leaf_fingerprint)=(p_tenant,p_attempt,p_runtime,caller_oid,p_leaf)
      AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after FOR SHARE OF a;
    IF NOT FOUND OR NOT EXISTS (SELECT FROM pg_roles WHERE oid=caller_oid AND rolcanlogin) THEN RETURN; END IF;

    SELECT result.* INTO prior FROM v2_voice.callback_local_no_answer_outcomes AS result
        WHERE (result.tenant_id,result.attempt_id)=(p_tenant,p_attempt);
    IF FOUND THEN
        IF prior.runtime_id<>p_runtime THEN RETURN; END IF;
        IF (prior.station_digest,prior.recipient_digest) IS DISTINCT FROM (p_station_digest,p_recipient_digest) THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::integer,NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        ELSIF EXISTS (SELECT FROM v2_routing.outbox AS o
            WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(p_tenant,prior.interaction_id,prior.revision,'interaction.' || prior.interaction_state,prior.agent_id,prior.occurred_at)) THEN
            RETURN QUERY SELECT 'replayed'::text,prior.interaction_id,prior.customer_attempt_count,prior.interaction_state,
                prior.revision,prior.due_at,prior.occurred_at;
        END IF;
        RETURN;
    END IF;

    SELECT i.id AS work_id,i.revision AS work_revision,i.enqueued_at,r.agent_id,r.queue_id,r.binding,c.deadline,
        s.station_leg,s.recipient_leg,s.sequence AS station_sequence,s.terminal_raw_at AS station_terminal,
        b.sequence AS recipient_sequence,b.terminal_raw_at AS recipient_terminal,
        greatest(s.recorded_at,b.recorded_at) AS last_receipt_at INTO scope
    FROM v2_voice.callback_local_no_answer_receipts AS s
    JOIN v2_voice.callback_local_no_answer_receipts AS b ON (b.tenant_id,b.attempt_id,b.runtime_id,b.kind)
        =(s.tenant_id,s.attempt_id,s.runtime_id,'recipient')
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id)=(s.tenant_id,s.attempt_id,s.interaction_id)
    JOIN v2_voice.callback_station_claims AS c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.deadline)
        =(s.tenant_id,s.attempt_id,s.runtime_id,s.switch_core,s.adapter_boot,r.deadline)
    JOIN v2_voice.callback_joined_attempts AS j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg)
        =(s.tenant_id,s.attempt_id,s.station_leg,s.recipient_leg)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id,s.reserved_revision)
    WHERE (s.tenant_id,s.attempt_id,s.runtime_id,s.kind,s.digest,b.digest)=(p_tenant,p_attempt,p_runtime,'station',p_station_digest,p_recipient_digest)
        AND (b.interaction_id,b.reserved_revision,b.switch_core,b.adapter_boot,b.station_leg,b.recipient_leg,b.park_digest,b.custody_digest,
            b.readiness_nonce,b.original_deadline,b.ready_until)
            =(s.interaction_id,s.reserved_revision,s.switch_core,s.adapter_boot,s.station_leg,s.recipient_leg,s.park_digest,s.custody_digest,
                s.readiness_nonce,s.original_deadline,s.ready_until)
        AND s.digest=sha256(s.canonical_body) AND b.digest=sha256(b.canonical_body)
        AND s.role_oid<>b.role_oid AND s.leaf_fingerprint<>b.leaf_fingerprint AND p_leaf NOT IN (s.leaf_fingerprint,b.leaf_fingerprint)
        AND s.sequence>b.progress_sequence AND s.sequence<>b.sequence AND s.terminal_raw_at>=b.timer_at
        AND b.timer_at<=b.terminal_raw_at+interval '50 milliseconds'
        AND b.terminal_raw_at<b.ready_until AND c.deadline=b.original_deadline
        AND c.settled_at IS NULL AND (c.stop_reason IS NULL OR c.stop_reason='expired')
        AND i.work_kind='callback' AND i.state='callback_reserved' AND r.state='reserved' AND i.revision-1=r.offer_revision
        AND i.revision BETWEEN 2 AND 9223372036854775805
        AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
            j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
        AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants AS n WHERE (n.tenant_id,n.attempt_id)=(p_tenant,p_attempt))
        AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups AS n WHERE (n.tenant_id,n.attempt_id)=(p_tenant,p_attempt))
        AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_intents AS n WHERE (n.tenant_id,n.attempt_id)=(p_tenant,p_attempt))
        AND NOT EXISTS (SELECT FROM v2_routing.outbox AS o WHERE (o.tenant_id,o.interaction_id)=(p_tenant,i.id) AND o.revision>i.revision);
    IF NOT FOUND OR clock_timestamp()<greatest(scope.deadline,scope.last_receipt_at) THEN RETURN; END IF;

    SELECT p.max_customer_attempts INTO policy_max FROM v2_voice.callback_local_deferral_policy AS p
        WHERE (p.tenant_id,p.queue_id,p.binding)=(p_tenant,scope.queue_id,scope.binding);
    IF NOT FOUND THEN RETURN; END IF;
    SELECT count(*)::integer,coalesce(max(e.attempt_count),0) INTO previous_count,highest_count
        FROM v2_voice.callback_local_deferral_episodes AS e
        WHERE (e.tenant_id,e.interaction_id)=(p_tenant,scope.work_id) AND e.source_kind IN ('manual','no_answer');
    IF previous_count<>highest_count OR previous_count>=policy_max THEN RETURN; END IF;
    previous_count := previous_count+1;
    IF previous_count<policy_max THEN
        next_state := 'callback_deferred';
        next_reservation := 'no_answer_deferred';
    ELSE
        next_state := 'callback_exhausted';
        next_reservation := 'no_answer_exhausted';
    END IF;
    next_event := 'interaction.' || next_state;
    PERFORM set_config('synchronous_commit','on',true);
    applied_at := clock_timestamp();
    IF applied_at<greatest(grant_window.not_before,scope.deadline,scope.last_receipt_at) OR applied_at>=grant_window.not_after THEN RETURN; END IF;
    BEGIN
        UPDATE v2_voice.callback_station_claims AS c SET settled_at=applied_at,settlement_kind='station-terminal',
            station_leg=scope.station_leg,evidence_at=scope.station_terminal
        WHERE (c.tenant_id,c.attempt_id,c.runtime_id)=(p_tenant,p_attempt,p_runtime) AND c.settled_at IS NULL
            AND (c.stop_reason IS NULL OR c.stop_reason='expired');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1035'; END IF;
        UPDATE v2_voice.callback_joined_attempts AS j SET station_terminal_seq=scope.station_sequence,station_terminal_at=scope.station_terminal,
            recipient_terminal_seq=scope.recipient_sequence,recipient_terminal_at=scope.recipient_terminal,final_outcome='no-bridge',finalized_at=applied_at
        WHERE (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg)=(p_tenant,p_attempt,scope.station_leg,scope.recipient_leg)
            AND j.finalized_at IS NULL AND j.bridge_at IS NULL;
        IF NOT FOUND THEN RAISE SQLSTATE 'P1035'; END IF;
        UPDATE v2_voice.callback_reservations AS r SET state=next_reservation
        WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.agent_id,r.state)
            =(p_tenant,p_attempt,scope.work_id,scope.queue_id,scope.agent_id,'reserved');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1035'; END IF;
        UPDATE v2_routing.interactions AS i SET state=next_state,assigned_agent_id=NULL,revision=scope.work_revision+1
        WHERE (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.work_kind,i.state,i.revision)
            =(p_tenant,scope.work_id,scope.queue_id,scope.agent_id,'callback','callback_reserved',scope.work_revision);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1035'; END IF;
        UPDATE v2_routing.agent_state AS a SET idle_since=CASE WHEN a.available THEN applied_at ELSE a.idle_since END
        WHERE (a.tenant_id,a.agent_id)=(p_tenant,scope.agent_id);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1035'; END IF;
        INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,scope.work_id,scope.work_revision+1,next_event,scope.agent_id,applied_at);
        IF next_state='callback_deferred' THEN
            SELECT d.* INTO schedule FROM v2_voice.append_installed_callback_deferral(p_tenant,p_attempt,scope.work_id,scope.work_revision+1,
                'no_answer',p_attempt,applied_at) AS d;
            IF NOT FOUND OR schedule.attempt_count<>previous_count THEN RAISE SQLSTATE 'P1035'; END IF;
            scheduled_due := schedule.due_at;
        END IF;
        INSERT INTO v2_voice.callback_local_no_answer_outcomes(tenant_id,attempt_id,runtime_id,interaction_id,agent_id,original_enqueued_at,
            station_digest,recipient_digest,customer_attempt_count,max_attempts,interaction_state,revision,due_at,occurred_at)
        VALUES(p_tenant,p_attempt,p_runtime,scope.work_id,scope.agent_id,scope.enqueued_at,p_station_digest,p_recipient_digest,
            previous_count,policy_max,next_state,scope.work_revision+1,scheduled_due,applied_at);
        IF clock_timestamp()<applied_at OR clock_timestamp()>=grant_window.not_after
            OR NOT EXISTS (SELECT FROM pg_roles WHERE oid=caller_oid AND rolcanlogin) THEN RAISE SQLSTATE 'P1035'; END IF;
    EXCEPTION WHEN unique_violation OR SQLSTATE 'P1035' THEN
        RETURN QUERY SELECT 'conflict'::text,NULL::uuid,NULL::integer,NULL::text,NULL::bigint,NULL::timestamptz,NULL::timestamptz;
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,scope.work_id,previous_count,next_state,scope.work_revision+1,scheduled_due,applied_at;
END;
$apply$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea) OWNER TO v2_callback_deferral_source_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_deferral_source_definer;
REVOKE ALL ON FUNCTION v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea) TO v2_callback_no_answer_apply;
