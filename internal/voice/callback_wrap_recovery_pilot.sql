-- Disposable same-Agent Wrap-up recovery. Apply after the authenticated
-- terminal settlement pilot as the scratch bootstrap administrator.
DO $recovery_roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback Wrap-up recovery requires a disposable callback database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_recover_executor','v2_callback_recover_identity',
        'v2_callback_recover_runtime_qa'] LOOP
        login_role := role_name='v2_callback_recover_runtime_qa';
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
                OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_auth_members AS m JOIN pg_roles AS r ON r.oid IN (m.roleid,m.member)
                WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback Wrap-up recovery pilot role privileges';
        END IF;
    END LOOP;
END;
$recovery_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_wrap_recovery_pilot_registry (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    successor_hash bytea NOT NULL CHECK (octet_length(successor_hash)=32),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,attempt_id,agent_id,successor_hash),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,agent_id) REFERENCES v2_identity.users(tenant_id,id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_wrap_recovery_pilot_audit (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    original_hash bytea NOT NULL CHECK (octet_length(original_hash)=32),
    successor_hash bytea NOT NULL CHECK (octet_length(successor_hash)=32),
    owner_status text NOT NULL CHECK (owner_status IN ('absent','expired')),
    switch_core uuid NOT NULL,
    bridge_seq bigint NOT NULL CHECK (bridge_seq>0),
    station_terminal_seq bigint NOT NULL CHECK (station_terminal_seq>bridge_seq),
    recipient_terminal_seq bigint NOT NULL CHECK (recipient_terminal_seq>bridge_seq),
    wrap_event_id uuid NOT NULL,
    completion_event_id uuid NOT NULL,
    request_id uuid NOT NULL,
    disposition_id text,
    disposition_label text CHECK (length(disposition_label) BETWEEN 1 AND 100),
    wrap_revision bigint NOT NULL CHECK (wrap_revision>0),
    completed_revision bigint NOT NULL CHECK (completed_revision=wrap_revision+1),
    completed_at timestamptz NOT NULL CHECK (isfinite(completed_at)),
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,request_id) REFERENCES v2_routing.completion_receipts(tenant_id,request_id),
    FOREIGN KEY (tenant_id,wrap_event_id) REFERENCES v2_routing.outbox(tenant_id,id),
    FOREIGN KEY (tenant_id,completion_event_id) REFERENCES v2_routing.outbox(tenant_id,id),
    CHECK (original_hash<>successor_hash AND station_terminal_seq<>recipient_terminal_seq),
    CHECK ((disposition_id IS NULL)=(disposition_label IS NULL))
);

ALTER TABLE v2_voice.callback_wrap_recovery_pilot_registry OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_wrap_recovery_pilot_audit OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_wrap_recovery_pilot_registry ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_wrap_recovery_pilot_audit ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_wrap_recovery_pilot_registry,v2_voice.callback_wrap_recovery_pilot_audit
    FROM PUBLIC,v2_routing,v2_callback_recover_runtime_qa;

DROP POLICY IF EXISTS wrap_recovery_registry_read ON v2_voice.callback_wrap_recovery_pilot_registry;
CREATE POLICY wrap_recovery_registry_read ON v2_voice.callback_wrap_recovery_pilot_registry
    FOR SELECT TO v2_callback_recover_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS wrap_recovery_registry_lock ON v2_voice.callback_wrap_recovery_pilot_registry;
CREATE POLICY wrap_recovery_registry_lock ON v2_voice.callback_wrap_recovery_pilot_registry
    FOR UPDATE TO v2_callback_recover_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);
DROP POLICY IF EXISTS wrap_recovery_audit_read ON v2_voice.callback_wrap_recovery_pilot_audit;
CREATE POLICY wrap_recovery_audit_read ON v2_voice.callback_wrap_recovery_pilot_audit
    FOR SELECT TO v2_callback_recover_executor USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS wrap_recovery_audit_insert ON v2_voice.callback_wrap_recovery_pilot_audit;
CREATE POLICY wrap_recovery_audit_insert ON v2_voice.callback_wrap_recovery_pilot_audit
    FOR INSERT TO v2_callback_recover_executor WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_recover_executor,v2_callback_recover_runtime_qa;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_recover_executor;
GRANT USAGE ON SCHEMA v2_identity TO v2_callback_recover_executor,v2_callback_recover_identity;
GRANT SELECT,UPDATE (enabled) ON v2_voice.callback_wrap_recovery_pilot_registry TO v2_callback_recover_executor;
GRANT SELECT,INSERT ON v2_voice.callback_wrap_recovery_pilot_audit TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,interaction_id,agent_id,offer_revision,state,session_hash),UPDATE (state)
    ON v2_voice.callback_reservations TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline,
    settled_at,settlement_kind,station_leg,evidence_at) ON v2_voice.callback_station_claims TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
    station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body,stored_at)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_recover_executor;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_read_callback_terminal_receipts(uuid,uuid,timestamptz)
    TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,id,queue_id,work_kind,state,revision,assigned_agent_id),UPDATE (state,revision)
    ON v2_routing.interactions TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,queue_id,agent_id) ON v2_routing.queue_members TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,agent_id),UPDATE (idle_since) ON v2_routing.agent_state TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,queue_id,group_id) ON v2_routing.queue_disposition_groups TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,group_id,disposition_id) ON v2_routing.disposition_group_members TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,id,label) ON v2_routing.dispositions TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label),
    INSERT (tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label)
    ON v2_routing.completion_receipts TO v2_callback_recover_executor;
GRANT SELECT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at),
    INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
    ON v2_routing.outbox TO v2_callback_recover_executor;

DO $recovery_reads$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_receipt_pilot_inbox'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS wrap_recovery_read ON %s',relation);
        EXECUTE format('CREATE POLICY wrap_recovery_read ON %s FOR SELECT TO v2_callback_recover_executor
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
    END LOOP;
END;
$recovery_reads$;
DROP POLICY IF EXISTS wrap_recovery_reservation_update ON v2_voice.callback_reservations;
CREATE POLICY wrap_recovery_reservation_update ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_recover_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='connected')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='completed');
DROP POLICY IF EXISTS wrap_recovery_work_update ON v2_routing.interactions;
CREATE POLICY wrap_recovery_work_update ON v2_routing.interactions AS RESTRICTIVE FOR UPDATE TO v2_callback_recover_executor
    USING (work_kind='callback' AND state='callback_wrap_up') WITH CHECK (work_kind='callback' AND state='callback_completed');
DROP POLICY IF EXISTS wrap_recovery_receipt_insert ON v2_routing.completion_receipts;
CREATE POLICY wrap_recovery_receipt_insert ON v2_routing.completion_receipts AS RESTRICTIVE FOR INSERT TO v2_callback_recover_executor
    WITH CHECK (EXISTS (SELECT FROM v2_routing.interactions AS i WHERE i.tenant_id=completion_receipts.tenant_id
        AND i.id=completion_receipts.interaction_id AND i.assigned_agent_id=completion_receipts.agent_id
        AND i.work_kind='callback' AND i.state='callback_completed' AND i.revision=completion_receipts.from_revision+1));
DROP POLICY IF EXISTS wrap_recovery_outbox_insert ON v2_routing.outbox;
CREATE POLICY wrap_recovery_outbox_insert ON v2_routing.outbox AS RESTRICTIVE FOR INSERT TO v2_callback_recover_executor
    WITH CHECK (event_kind='interaction.callback_completed');

GRANT SELECT (tenant_id,id,role,active) ON v2_identity.users TO v2_callback_recover_identity;
GRANT SELECT (id,active) ON v2_identity.tenants TO v2_callback_recover_identity;
-- FOR SHARE also needs an UPDATE column grant. The row policy blocks writes.
GRANT SELECT (tenant_id,token_hash,user_id,expires_at),UPDATE (expires_at)
    ON v2_identity.sessions TO v2_callback_recover_identity;
DROP POLICY IF EXISTS wrap_recovery_identity_user ON v2_identity.users;
CREATE POLICY wrap_recovery_identity_user ON v2_identity.users FOR SELECT TO v2_callback_recover_identity
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS wrap_recovery_identity_lock ON v2_identity.sessions;
CREATE POLICY wrap_recovery_identity_lock ON v2_identity.sessions AS RESTRICTIVE FOR UPDATE TO v2_callback_recover_identity
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);

CREATE OR REPLACE FUNCTION v2_identity.pilot_lock_callback_recovery_sessions(
    p_tenant uuid,p_agent uuid,p_original_hash bytea,p_successor_hash bytea
)
RETURNS TABLE (owner_status text,successor_expires_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
AS $recovery_identity$
DECLARE
    identity_session record;
    original_expires_at timestamptz;
    sampled_now timestamptz;
BEGIN
    IF p_tenant IS NULL OR p_agent IS NULL
       OR p_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
       OR octet_length(p_original_hash) IS DISTINCT FROM 32 OR octet_length(p_successor_hash) IS DISTINCT FROM 32
       OR p_original_hash=decode(repeat('00',32),'hex') OR p_successor_hash=decode(repeat('00',32),'hex')
       OR p_original_hash=p_successor_hash THEN RETURN; END IF;

    -- Look up by fingerprint before checking ownership. Logout deletes this
    -- row, and login mints a new random token without restoring an old hash.
    FOR identity_session IN SELECT s.token_hash,s.user_id,s.expires_at
        FROM v2_identity.sessions AS s
        WHERE s.tenant_id=p_tenant AND s.token_hash IN (p_original_hash,p_successor_hash)
        ORDER BY s.token_hash FOR SHARE OF s LOOP
        IF identity_session.user_id<>p_agent OR NOT isfinite(identity_session.expires_at) THEN RETURN; END IF;
        IF identity_session.token_hash=p_original_hash THEN
            original_expires_at := identity_session.expires_at;
        ELSE
            successor_expires_at := identity_session.expires_at;
        END IF;
    END LOOP;
    sampled_now := clock_timestamp();
    IF successor_expires_at IS NULL OR successor_expires_at<=sampled_now OR original_expires_at>sampled_now
       OR NOT EXISTS (SELECT FROM v2_identity.users AS u JOIN v2_identity.tenants AS t ON t.id=u.tenant_id
           WHERE u.tenant_id=p_tenant AND u.id=p_agent AND u.active AND u.role='agent' AND t.active) THEN RETURN; END IF;
    owner_status := CASE WHEN original_expires_at IS NULL THEN 'absent' ELSE 'expired' END;
    RETURN NEXT;
END;
$recovery_identity$;
GRANT CREATE ON SCHEMA v2_identity TO v2_callback_recover_identity;
ALTER FUNCTION v2_identity.pilot_lock_callback_recovery_sessions(uuid,uuid,bytea,bytea) OWNER TO v2_callback_recover_identity;
REVOKE CREATE ON SCHEMA v2_identity FROM v2_callback_recover_identity;
REVOKE ALL ON FUNCTION v2_identity.pilot_lock_callback_recovery_sessions(uuid,uuid,bytea,bytea) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_identity.pilot_lock_callback_recovery_sessions(uuid,uuid,bytea,bytea) TO v2_callback_recover_executor;

CREATE OR REPLACE FUNCTION v2_voice.pilot_recover_callback_wrap_up(
    p_tenant uuid,p_agent uuid,p_attempt uuid,p_interaction uuid,p_wrap_revision bigint,
    p_successor_hash bytea,p_request uuid,p_disposition text DEFAULT NULL
)
RETURNS TABLE (revision bigint,completed_at timestamptz,outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $recover_wrap$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_window record;
    proof record;
    receipts record;
    identity_state record;
    sampled_now timestamptz;
    choice_label text;
    wrap_event uuid;
    completion_event uuid;
BEGIN
    IF SESSION_USER<>'v2_callback_recover_runtime_qa'
       OR coalesce(p_tenant,zero_uuid)=zero_uuid OR coalesce(p_agent,zero_uuid)=zero_uuid
       OR coalesce(p_attempt,zero_uuid)=zero_uuid OR coalesce(p_interaction,zero_uuid)=zero_uuid
       OR coalesce(p_request,zero_uuid)=zero_uuid OR coalesce(p_wrap_revision,0)<1
       OR p_wrap_revision=9223372036854775807 OR octet_length(p_successor_hash) IS DISTINCT FROM 32
       OR p_successor_hash=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    p_disposition := nullif(p_disposition,'');
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_wrap_recovery_pilot_registry AS a
        WHERE a.role_oid=caller_oid AND a.tenant_id=p_tenant AND a.attempt_id=p_attempt AND a.agent_id=p_agent
          AND a.successor_hash=p_successor_hash AND a.enabled
          AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT a.not_before,a.not_after INTO grant_window
    FROM v2_voice.callback_wrap_recovery_pilot_registry AS a
    WHERE a.role_oid=caller_oid AND a.tenant_id=p_tenant AND a.attempt_id=p_attempt AND a.agent_id=p_agent
      AND a.successor_hash=p_successor_hash AND a.enabled
    FOR SHARE OF a;
    IF NOT FOUND THEN RETURN; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_window.not_before OR sampled_now>=grant_window.not_after THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT r.queue_id,r.session_hash,r.state AS reservation_state,i.state AS work_state,i.revision AS work_revision,
           c.switch_core,c.settled_at,c.settlement_kind,c.station_leg AS settled_leg,c.evidence_at,
           j.station_leg,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
           j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at
    INTO proof
    FROM v2_voice.callback_reservations AS r
    JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
    JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
      AND i.assigned_agent_id=r.agent_id AND i.work_kind='callback'
    WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.agent_id=p_agent AND r.interaction_id=p_interaction
      AND r.session_hash<>p_successor_hash AND r.offer_revision=p_wrap_revision-3 AND c.binding=r.binding AND c.queue_id=r.queue_id;
    IF NOT FOUND OR proof.final_outcome IS DISTINCT FROM 'bridged' OR proof.finalized_at IS NULL
       OR proof.settled_at IS NULL OR proof.settlement_kind IS DISTINCT FROM 'station-terminal'
       OR proof.settled_leg IS DISTINCT FROM proof.station_leg THEN RETURN; END IF;

    SELECT s.owner_status,s.successor_expires_at INTO identity_state
    FROM v2_identity.pilot_lock_callback_recovery_sessions(p_tenant,p_agent,proof.session_hash,p_successor_hash) AS s;
    IF NOT FOUND THEN RETURN; END IF;

    sampled_now := clock_timestamp();
    SELECT b.native_station_seq,b.native_station_at,b.native_recipient_seq,b.native_recipient_at INTO receipts
    FROM v2_voice.pilot_read_callback_terminal_receipts(p_tenant,p_attempt,sampled_now) AS b;
    IF NOT FOUND OR proof.station_terminal_seq IS DISTINCT FROM receipts.native_station_seq
       OR proof.station_terminal_at IS DISTINCT FROM receipts.native_station_at
       OR proof.recipient_terminal_seq IS DISTINCT FROM receipts.native_recipient_seq
       OR proof.recipient_terminal_at IS DISTINCT FROM receipts.native_recipient_at
       OR proof.evidence_at IS DISTINCT FROM receipts.native_station_at
       OR proof.settled_at>sampled_now OR proof.finalized_at>sampled_now
       OR proof.settled_at<greatest(receipts.native_station_at,receipts.native_recipient_at)
       OR proof.finalized_at<greatest(receipts.native_station_at,receipts.native_recipient_at) THEN RETURN; END IF;

    IF NOT EXISTS (SELECT FROM v2_routing.outbox AS e WHERE e.tenant_id=p_tenant AND e.interaction_id=p_interaction
        AND e.revision=p_wrap_revision-1 AND e.event_kind='interaction.callback_bridged'
        AND e.agent_id=p_agent AND e.occurred_at=proof.bridge_at) THEN RETURN; END IF;
    SELECT e.id INTO wrap_event FROM v2_routing.outbox AS e WHERE e.tenant_id=p_tenant AND e.interaction_id=p_interaction
        AND e.revision=p_wrap_revision AND e.event_kind='interaction.callback_wrap_up' AND e.agent_id=p_agent
        AND e.occurred_at=greatest(receipts.native_station_at,receipts.native_recipient_at);
    IF NOT FOUND THEN RETURN; END IF;

    IF proof.work_state='callback_completed' AND proof.reservation_state='completed' AND proof.work_revision=p_wrap_revision+1 THEN
        SELECT a.completed_revision,a.completed_at INTO revision,completed_at
        FROM v2_voice.callback_wrap_recovery_pilot_audit AS a
        JOIN v2_routing.completion_receipts AS d USING (tenant_id,request_id)
        JOIN v2_routing.outbox AS e ON e.tenant_id=a.tenant_id AND e.id=a.completion_event_id
        WHERE a.tenant_id=p_tenant AND a.attempt_id=p_attempt AND a.interaction_id=p_interaction AND a.queue_id=proof.queue_id
          AND a.agent_id=p_agent AND a.original_hash=proof.session_hash AND a.successor_hash=p_successor_hash
          AND a.switch_core=proof.switch_core AND a.bridge_seq=proof.bridge_seq AND a.station_terminal_seq=receipts.native_station_seq
          AND a.recipient_terminal_seq=receipts.native_recipient_seq AND a.wrap_event_id=wrap_event
          AND a.request_id=p_request AND a.wrap_revision=p_wrap_revision AND a.completed_revision=proof.work_revision
          AND a.disposition_id IS NOT DISTINCT FROM p_disposition
          AND d.interaction_id=p_interaction AND d.agent_id=p_agent AND d.from_revision=p_wrap_revision
          AND d.disposition_id IS NOT DISTINCT FROM a.disposition_id AND d.disposition_label IS NOT DISTINCT FROM a.disposition_label
          AND e.interaction_id=p_interaction AND e.agent_id=p_agent AND e.revision=a.completed_revision
          AND e.event_kind='interaction.callback_completed' AND e.occurred_at=a.completed_at;
        IF FOUND THEN
            sampled_now := clock_timestamp();
            IF sampled_now>=grant_window.not_before AND sampled_now<grant_window.not_after
               AND sampled_now<identity_state.successor_expires_at THEN
                outcome := 'replayed';
                RETURN NEXT;
            END IF;
        END IF;
        RETURN;
    END IF;

    IF proof.work_state<>'callback_wrap_up' OR proof.reservation_state<>'connected' OR proof.work_revision<>p_wrap_revision
       OR NOT EXISTS (SELECT FROM v2_routing.queue_members AS m WHERE m.tenant_id=p_tenant AND m.queue_id=proof.queue_id AND m.agent_id=p_agent)
       OR EXISTS (SELECT FROM v2_routing.completion_receipts AS d WHERE d.tenant_id=p_tenant
           AND (d.request_id=p_request OR d.interaction_id=p_interaction)) THEN RETURN; END IF;

    IF p_disposition IS NOT NULL THEN
        IF p_disposition COLLATE "C" !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$' OR lower(p_disposition) LIKE 'dgrp-%' THEN RETURN; END IF;
        -- Apply the same queue groups and bounded menu as dispositionOptions.
        WITH assigned AS (
            SELECT q.group_id FROM v2_routing.queue_disposition_groups AS q WHERE q.tenant_id=p_tenant AND q.queue_id=proof.queue_id
        ), allowed AS (
            SELECT d.id,d.label FROM v2_routing.dispositions AS d WHERE d.tenant_id=p_tenant AND (
                NOT EXISTS (SELECT FROM assigned) OR EXISTS (
                    SELECT FROM v2_routing.disposition_group_members AS m JOIN assigned AS a ON a.group_id=m.group_id
                    WHERE m.tenant_id=d.tenant_id AND m.disposition_id=d.id))
            ORDER BY lower(d.label),d.id LIMIT 100
        )
        SELECT d.label INTO choice_label FROM allowed AS d WHERE d.id=p_disposition;
        IF NOT FOUND THEN RETURN; END IF;
    END IF;

    sampled_now := clock_timestamp();
    IF sampled_now<grant_window.not_before OR sampled_now>=grant_window.not_after
       OR sampled_now>=identity_state.successor_expires_at THEN RETURN; END IF;
    revision := p_wrap_revision+1;
    completed_at := sampled_now;

    BEGIN
        UPDATE v2_routing.interactions AS i SET state='callback_completed',revision=p_wrap_revision+1
        WHERE i.tenant_id=p_tenant AND i.id=p_interaction AND i.queue_id=proof.queue_id AND i.assigned_agent_id=p_agent
          AND i.work_kind='callback' AND i.state='callback_wrap_up' AND i.revision=p_wrap_revision;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback recovery assignment unavailable' USING ERRCODE='P1004'; END IF;
        UPDATE v2_voice.callback_reservations AS r SET state='completed'
        WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.interaction_id=p_interaction AND r.queue_id=proof.queue_id
          AND r.agent_id=p_agent AND r.session_hash=proof.session_hash AND r.state='connected';
        IF NOT FOUND THEN RAISE EXCEPTION 'callback recovery reservation unavailable' USING ERRCODE='P1004'; END IF;
        UPDATE v2_routing.agent_state AS a SET idle_since=completed_at WHERE a.tenant_id=p_tenant AND a.agent_id=p_agent;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback recovery Agent unavailable' USING ERRCODE='P1004'; END IF;
        INSERT INTO v2_routing.completion_receipts (tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label)
        VALUES (p_tenant,p_interaction,p_agent,p_request,p_wrap_revision,p_disposition,choice_label);
        IF NOT FOUND THEN RAISE EXCEPTION 'callback recovery completion receipt unavailable' USING ERRCODE='P1004'; END IF;
        INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,p_interaction,p_wrap_revision+1,'interaction.callback_completed',p_agent,completed_at)
        RETURNING id INTO completion_event;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback recovery outbox unavailable' USING ERRCODE='P1004'; END IF;
        INSERT INTO v2_voice.callback_wrap_recovery_pilot_audit (tenant_id,attempt_id,interaction_id,queue_id,agent_id,
            original_hash,successor_hash,owner_status,switch_core,bridge_seq,station_terminal_seq,recipient_terminal_seq,
            wrap_event_id,completion_event_id,request_id,disposition_id,disposition_label,wrap_revision,completed_revision,completed_at)
        VALUES (p_tenant,p_attempt,p_interaction,proof.queue_id,p_agent,proof.session_hash,p_successor_hash,identity_state.owner_status,
            proof.switch_core,proof.bridge_seq,receipts.native_station_seq,receipts.native_recipient_seq,
            wrap_event,completion_event,p_request,p_disposition,choice_label,p_wrap_revision,p_wrap_revision+1,completed_at);
        IF NOT FOUND THEN RAISE EXCEPTION 'callback recovery audit unavailable' USING ERRCODE='P1004'; END IF;
        sampled_now := clock_timestamp();
        IF sampled_now<grant_window.not_before OR sampled_now>=grant_window.not_after
           OR sampled_now>=identity_state.successor_expires_at THEN
            RAISE EXCEPTION 'callback recovery authorization unavailable' USING ERRCODE='P1004';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1004' THEN
        RETURN;
    END;
    outcome := 'stored';
    RETURN NEXT;
END;
$recover_wrap$;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_recover_executor;
ALTER FUNCTION v2_voice.pilot_recover_callback_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)
    OWNER TO v2_callback_recover_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_recover_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_recover_callback_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_recover_callback_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)
    TO v2_callback_recover_runtime_qa;
