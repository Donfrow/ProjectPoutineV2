-- Disposable no-answer application. Apply after no-answer classification.
DO $apply_roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback no-answer apply pilot requires a disposable callback database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_no_answer_apply_executor','v2_callback_no_answer_apply_runtime_qa'] LOOP
        login_role := role_name='v2_callback_no_answer_apply_runtime_qa';
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_auth_members AS m JOIN pg_roles AS r
                ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback no-answer apply pilot role privileges';
        END IF;
    END LOOP;
END;
$apply_roles$;

ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interactions_state_check;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT interactions_state_check
    CHECK (state IN ('pending','offered','connecting','active','wrap_up','completed','abandoned','voice_timed_out',
        'interrupted','transferred','callback_converted','callback_waiting','callback_offered','callback_reserved',
        'callback_active','callback_wrap_up','callback_completed','callback_deferred','callback_exhausted','callback_cancelled',
        'callback_platform_exhausted'));
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interactions_check;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT interactions_check
    CHECK ((state IN ('pending','abandoned','voice_timed_out','interrupted','callback_converted','callback_waiting',
        'callback_deferred','callback_exhausted','callback_cancelled','callback_platform_exhausted'))=(assigned_agent_id IS NULL));
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS callback_work_link;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT callback_work_link CHECK (
    (work_kind='callback')=(callback_source_id IS NOT NULL)
    AND (work_kind='callback')=(state IN ('callback_waiting','callback_offered','callback_reserved',
        'callback_active','callback_wrap_up','callback_completed','callback_deferred','callback_exhausted','callback_cancelled',
        'callback_platform_exhausted'))
    AND (callback_source_id IS NULL OR callback_source_id<>id)
    AND (state<>'callback_converted' OR (work_kind='standard' AND voice_deadline IS NOT NULL AND voice_source_id IS NULL))
);
ALTER TABLE v2_voice.callback_reservations DROP CONSTRAINT IF EXISTS callback_reservations_state_check;
ALTER TABLE v2_voice.callback_reservations ADD CONSTRAINT callback_reservations_state_check
    CHECK (state IN ('reserved','cancelled','expired','withdrawn','connected','completed','no_answer','manual_deferred','platform_fault'));

CREATE OR REPLACE FUNCTION v2_voice.guard_no_answer_apply_pilot()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $apply_guard$
BEGIN
    IF TG_TABLE_NAME='interactions' THEN
        IF TG_OP='UPDATE' AND current_user='v2_callback_platform_fault_apply_executor'
           AND OLD.state='callback_reserved' AND NEW.state IN ('callback_deferred','callback_platform_exhausted')
           AND OLD.work_kind='callback' AND NEW.assigned_agent_id IS NULL AND NEW.offer_expires_at IS NULL
           AND NEW.revision-1=OLD.revision
           AND (to_jsonb(NEW)-'state'-'revision'-'assigned_agent_id')=(to_jsonb(OLD)-'state'-'revision'-'assigned_agent_id') THEN
            RETURN NEW;
        END IF;
        IF NEW.state='callback_platform_exhausted' OR (TG_OP='UPDATE' AND OLD.state='callback_platform_exhausted') THEN
            RAISE EXCEPTION 'platform callback exhaustion requires exact apply authority' USING ERRCODE='42501';
        END IF;
        IF TG_OP='UPDATE' AND current_user='v2_callback_manual_deferral_executor'
           AND OLD.state='callback_wrap_up' AND NEW.state='callback_deferred'
           AND OLD.work_kind='callback' AND NEW.assigned_agent_id IS NULL AND NEW.offer_expires_at IS NULL
           AND NEW.revision-1=OLD.revision
           AND (to_jsonb(NEW)-'state'-'revision'-'assigned_agent_id')=(to_jsonb(OLD)-'state'-'revision'-'assigned_agent_id') THEN
            RETURN NEW;
        END IF;
        IF TG_OP='UPDATE' AND OLD.state='callback_deferred' AND NEW.state IN ('callback_waiting','callback_cancelled')
           AND current_user='v2_callback_deferral_mutate_executor' AND NEW.revision-1=OLD.revision
           AND NEW.assigned_agent_id IS NULL AND NEW.offer_expires_at IS NULL
           AND (to_jsonb(NEW)-'state'-'revision')=(to_jsonb(OLD)-'state'-'revision') THEN
            RETURN NEW;
        END IF;
        IF NEW.state IN ('callback_deferred','callback_exhausted','callback_cancelled')
           OR (TG_OP='UPDATE' AND OLD.state IN ('callback_deferred','callback_exhausted','callback_cancelled')) THEN
            IF current_user<>'v2_callback_no_answer_apply_executor' OR TG_OP<>'UPDATE'
               OR OLD.state<>'callback_reserved' OR NEW.state NOT IN ('callback_deferred','callback_exhausted')
               OR NEW.assigned_agent_id IS NOT NULL OR NEW.revision-1<>OLD.revision THEN
                RAISE EXCEPTION 'callback no-answer lifecycle requires exact apply authority' USING ERRCODE='42501';
            END IF;
        END IF;
    ELSIF TG_TABLE_NAME='callback_reservations' THEN
        IF NEW.state='platform_fault' OR (TG_OP='UPDATE' AND OLD.state='platform_fault') THEN
            IF current_user<>'v2_callback_platform_fault_apply_executor' OR TG_OP<>'UPDATE'
               OR OLD.state<>'reserved' OR NEW.state<>'platform_fault' OR (to_jsonb(NEW)-'state')<>(to_jsonb(OLD)-'state') THEN
                RAISE EXCEPTION 'platform callback fault reservation requires exact authority' USING ERRCODE='42501';
            END IF;
        END IF;
        IF NEW.state='manual_deferred' OR (TG_OP='UPDATE' AND OLD.state='manual_deferred') THEN
            IF current_user<>'v2_callback_manual_deferral_executor' OR TG_OP<>'UPDATE'
               OR OLD.state<>'connected' OR NEW.state<>'manual_deferred'
               OR (to_jsonb(NEW)-'state')<>(to_jsonb(OLD)-'state') THEN
                RAISE EXCEPTION 'manual callback deferral reservation requires exact authority' USING ERRCODE='42501';
            END IF;
        END IF;
        IF NEW.state='no_answer' OR (TG_OP='UPDATE' AND OLD.state='no_answer') THEN
            IF current_user<>'v2_callback_no_answer_apply_executor' OR TG_OP<>'UPDATE'
               OR OLD.state<>'reserved' OR NEW.state<>'no_answer' THEN
                RAISE EXCEPTION 'callback no-answer reservation requires exact apply authority' USING ERRCODE='42501';
            END IF;
        END IF;
    ELSIF NEW.event_kind='interaction.callback_deferred' AND current_user='v2_callback_manual_deferral_executor' THEN
        RETURN NEW;
    ELSIF NEW.event_kind IN ('interaction.callback_platform_fault_deferred','interaction.callback_platform_exhausted')
        AND current_user<>'v2_callback_platform_fault_apply_executor' THEN
        RAISE EXCEPTION 'platform callback fault history requires exact apply authority' USING ERRCODE='42501';
    ELSIF NEW.event_kind IN ('interaction.callback_deferred','interaction.callback_exhausted')
        AND current_user<>'v2_callback_no_answer_apply_executor' THEN
        RAISE EXCEPTION 'callback no-answer history requires exact apply authority' USING ERRCODE='42501';
    ELSIF NEW.event_kind IN ('interaction.callback_resumed','interaction.callback_deferred_cancelled')
        AND current_user<>'v2_callback_deferral_mutate_executor' THEN
        RAISE EXCEPTION 'callback deferral history requires exact transition authority' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$apply_guard$;
REVOKE ALL ON FUNCTION v2_voice.guard_no_answer_apply_pilot() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_no_answer_apply_interactions ON v2_routing.interactions;
CREATE TRIGGER guard_no_answer_apply_interactions BEFORE INSERT OR UPDATE ON v2_routing.interactions
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_no_answer_apply_pilot();
DROP TRIGGER IF EXISTS guard_no_answer_apply_reservations ON v2_voice.callback_reservations;
CREATE TRIGGER guard_no_answer_apply_reservations BEFORE INSERT OR UPDATE ON v2_voice.callback_reservations
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_no_answer_apply_pilot();
DROP TRIGGER IF EXISTS guard_no_answer_apply_outbox ON v2_routing.outbox;
CREATE TRIGGER guard_no_answer_apply_outbox BEFORE INSERT ON v2_routing.outbox
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_no_answer_apply_pilot();

CREATE TABLE IF NOT EXISTS v2_voice.callback_no_answer_apply_pilot_registry (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_joined_attempts(tenant_id,attempt_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_no_answer_apply_pilot_policy (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    deferral_minutes integer NOT NULL CHECK (deferral_minutes BETWEEN 1 AND 10080),
    max_attempts integer NOT NULL CHECK (max_attempts BETWEEN 1 AND 10),
    PRIMARY KEY (tenant_id,interaction_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_routing.interactions(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS v2_voice.callback_no_answer_apply_pilot_consumptions (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    source_task uuid NOT NULL,
    agent_id uuid NOT NULL,
    original_enqueued_at timestamptz NOT NULL,
    from_revision bigint NOT NULL CHECK (from_revision>1),
    revision bigint NOT NULL CHECK (revision-1=from_revision),
    attempt_count integer NOT NULL CHECK (attempt_count BETWEEN 1 AND 10),
    deferral_minutes integer NOT NULL CHECK (deferral_minutes BETWEEN 1 AND 10080),
    max_attempts integer NOT NULL CHECK (max_attempts BETWEEN 1 AND 10),
    due_at timestamptz,
    interaction_state text NOT NULL CHECK (interaction_state IN ('callback_deferred','callback_exhausted')),
    reason text NOT NULL DEFAULT 'callback_unreachable' CHECK (reason='callback_unreachable'),
    scope_digest bytea NOT NULL CHECK (octet_length(scope_digest)=32),
    station_seq bigint NOT NULL CHECK (station_seq>0),
    station_digest bytea NOT NULL CHECK (octet_length(station_digest)=32),
    recipient_seq bigint NOT NULL CHECK (recipient_seq>0),
    recipient_digest bytea NOT NULL CHECK (octet_length(recipient_digest)=32),
    applied_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,interaction_id,attempt_count),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_no_answer_pilot_classifications(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_voice.callback_no_answer_apply_pilot_policy(tenant_id,interaction_id),
    CHECK (attempt_count<=max_attempts AND station_seq<>recipient_seq),
    CHECK ((interaction_state='callback_deferred')=(attempt_count<max_attempts)
        AND (due_at IS NOT NULL)=(interaction_state='callback_deferred')
        AND (due_at IS NULL OR due_at=applied_at+make_interval(mins=>deferral_minutes))),
    CHECK (isfinite(original_enqueued_at) AND isfinite(applied_at))
);

DO $apply_private$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_no_answer_apply_pilot_registry'::regclass,
        'v2_voice.callback_no_answer_apply_pilot_policy'::regclass,'v2_voice.callback_no_answer_apply_pilot_consumptions'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_no_answer_apply_runtime_qa',relation);
    END LOOP;
END;
$apply_private$;

CREATE OR REPLACE FUNCTION v2_voice.preserve_no_answer_apply_policy()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $apply_policy$
BEGIN
    RAISE EXCEPTION 'original callback no-answer policy is immutable' USING ERRCODE='42501';
END;
$apply_policy$;
REVOKE ALL ON FUNCTION v2_voice.preserve_no_answer_apply_policy() FROM PUBLIC;
DROP TRIGGER IF EXISTS preserve_no_answer_apply_policy ON v2_voice.callback_no_answer_apply_pilot_policy;
CREATE TRIGGER preserve_no_answer_apply_policy BEFORE UPDATE OR DELETE ON v2_voice.callback_no_answer_apply_pilot_policy
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_no_answer_apply_policy();

DROP POLICY IF EXISTS no_answer_apply_registry_read ON v2_voice.callback_no_answer_apply_pilot_registry;
CREATE POLICY no_answer_apply_registry_read ON v2_voice.callback_no_answer_apply_pilot_registry
    FOR SELECT TO v2_callback_no_answer_apply_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS no_answer_apply_registry_lock ON v2_voice.callback_no_answer_apply_pilot_registry;
CREATE POLICY no_answer_apply_registry_lock ON v2_voice.callback_no_answer_apply_pilot_registry
    FOR UPDATE TO v2_callback_no_answer_apply_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_no_answer_apply_executor,v2_callback_no_answer_apply_runtime_qa;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_no_answer_apply_executor;
GRANT SELECT (role_oid,tenant_id,attempt_id,enabled,not_before,not_after), UPDATE (enabled)
    ON v2_voice.callback_no_answer_apply_pilot_registry TO v2_callback_no_answer_apply_executor;
GRANT SELECT ON v2_voice.callback_no_answer_apply_pilot_policy TO v2_callback_no_answer_apply_executor;
GRANT SELECT, INSERT ON v2_voice.callback_no_answer_apply_pilot_consumptions TO v2_callback_no_answer_apply_executor;
GRANT SELECT ON v2_voice.callback_no_answer_pilot_classifications TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,canonical_body,digest,stored_at)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,deadline,
              issued_at,stop_reason,settled_at,settlement_kind,station_leg,evidence_at),
    UPDATE (settled_at,settlement_kind,station_leg,evidence_at) ON v2_voice.callback_station_claims TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
              station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at),
    UPDATE (station_terminal_seq,station_terminal_at,recipient_terminal_seq,recipient_terminal_at,final_outcome,finalized_at)
    ON v2_voice.callback_joined_attempts TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,interaction_id,agent_id,offer_revision,deadline,state), UPDATE (state)
    ON v2_voice.callback_reservations TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,id,queue_id,binding,callback_task,source_task,call_id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_end_pilot_intents TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,id,queue_id,external_id,work_kind,state,revision,enqueued_at,assigned_agent_id,
              callback_source_id,voice_source_id,voice_deadline), UPDATE (state,assigned_agent_id,revision)
    ON v2_routing.interactions TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,agent_id), UPDATE (idle_since) ON v2_routing.agent_state TO v2_callback_no_answer_apply_executor;
GRANT SELECT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at),
    INSERT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
    ON v2_routing.outbox TO v2_callback_no_answer_apply_executor;

DO $apply_read_policies$
DECLARE
    relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_no_answer_apply_pilot_policy'::regclass,
        'v2_voice.callback_no_answer_apply_pilot_consumptions'::regclass,'v2_voice.callback_no_answer_pilot_classifications'::regclass,
        'v2_voice.callback_receipt_pilot_inbox'::regclass,'v2_voice.callback_end_pilot_intents'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.callback_requests'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS no_answer_apply_read ON %s',relation);
        EXECUTE format('CREATE POLICY no_answer_apply_read ON %s FOR SELECT TO v2_callback_no_answer_apply_executor
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
    END LOOP;
END;
$apply_read_policies$;
DROP POLICY IF EXISTS no_answer_apply_record ON v2_voice.callback_no_answer_apply_pilot_consumptions;
CREATE POLICY no_answer_apply_record ON v2_voice.callback_no_answer_apply_pilot_consumptions
    FOR INSERT TO v2_callback_no_answer_apply_executor WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS no_answer_apply_claim ON v2_voice.callback_station_claims;
CREATE POLICY no_answer_apply_claim ON v2_voice.callback_station_claims FOR UPDATE TO v2_callback_no_answer_apply_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND settlement_kind='station-terminal'
        AND settled_at IS NOT NULL AND station_leg IS NOT NULL AND evidence_at IS NOT NULL);
DROP POLICY IF EXISTS no_answer_apply_join ON v2_voice.callback_joined_attempts;
CREATE POLICY no_answer_apply_join ON v2_voice.callback_joined_attempts FOR UPDATE TO v2_callback_no_answer_apply_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND bridge_claimed_at IS NULL AND finalized_at IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND bridge_claimed_at IS NULL
        AND final_outcome='no-bridge' AND finalized_at IS NOT NULL);
DROP POLICY IF EXISTS no_answer_apply_reservation ON v2_voice.callback_reservations;
CREATE POLICY no_answer_apply_reservation ON v2_voice.callback_reservations FOR UPDATE TO v2_callback_no_answer_apply_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='reserved')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='no_answer');
DROP POLICY IF EXISTS no_answer_apply_work ON v2_routing.interactions;
CREATE POLICY no_answer_apply_work ON v2_routing.interactions AS RESTRICTIVE FOR UPDATE TO v2_callback_no_answer_apply_executor
    USING (work_kind='callback' AND state='callback_reserved')
    WITH CHECK (work_kind='callback' AND state IN ('callback_deferred','callback_exhausted') AND assigned_agent_id IS NULL);
DROP POLICY IF EXISTS no_answer_apply_history ON v2_routing.outbox;
CREATE POLICY no_answer_apply_history ON v2_routing.outbox AS RESTRICTIVE FOR INSERT TO v2_callback_no_answer_apply_executor
    WITH CHECK (event_kind IN ('interaction.callback_deferred','interaction.callback_exhausted'));

CREATE OR REPLACE FUNCTION v2_voice.pilot_apply_callback_no_answer(p_tenant uuid,p_attempt uuid)
RETURNS TABLE (attempt_count integer,due_at timestamptz,interaction_state text,revision bigint,applied_at timestamptz,outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp
SET lock_timeout TO '250ms'
SET app.current_tenant TO ''
AS $apply_no_answer$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    grant_from timestamptz;
    grant_until timestamptz;
    sampled_now timestamptz;
    audit record;
    saved record;
    proof record;
    canonical_times text[];
    expected_scope json;
    expected_station json;
    expected_recipient json;
    previous_count integer;
    highest_count integer;
    history_matches boolean;
    charged_count integer;
    next_state text;
    next_event text;
    next_due timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_no_answer_apply_runtime_qa'
       OR current_setting('transaction_isolation')<>'read committed'
       OR coalesce(p_tenant,zero_uuid)=zero_uuid OR coalesce(p_attempt,zero_uuid)=zero_uuid THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_no_answer_apply_pilot_registry AS auth
        WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.enabled
          AND clock_timestamp()>=auth.not_before AND clock_timestamp()<auth.not_after) THEN RETURN; END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT auth.not_before,auth.not_after INTO grant_from,grant_until
    FROM v2_voice.callback_no_answer_apply_pilot_registry AS auth
    WHERE auth.role_oid=caller_oid AND auth.tenant_id=p_tenant AND auth.attempt_id=p_attempt AND auth.enabled
    FOR SHARE OF auth;
    IF NOT FOUND THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    PERFORM FROM v2_voice.callback_station_claims AS c WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt FOR UPDATE OF c;
    IF NOT FOUND THEN RETURN; END IF;

    SELECT a.* INTO audit FROM v2_voice.callback_no_answer_pilot_classifications AS a
    WHERE a.tenant_id=p_tenant AND a.attempt_id=p_attempt;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT c.binding,c.runtime_id,c.adapter_boot,c.switch_core,c.observation_id,c.token_digest,c.deadline,c.issued_at,c.stop_reason,
           c.settled_at,c.settlement_kind,c.station_leg AS settled_leg,c.evidence_at,
           j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.claimed_at,j.station_terminal_seq,j.station_terminal_at,
           j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at,
           r.state AS reservation_state,i.state AS work_state,i.revision AS work_revision,i.assigned_agent_id,
           policy.deferral_minutes,policy.max_attempts
    INTO proof
    FROM v2_voice.callback_station_claims AS c
    JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
    JOIN v2_voice.callback_requests AS q ON q.tenant_id=r.tenant_id AND q.callback_task=i.id AND q.queue_id=r.queue_id
      AND q.binding=r.binding AND q.source_task=i.callback_source_id
    JOIN v2_routing.interactions AS src ON src.tenant_id=q.tenant_id AND src.id=q.source_task AND src.queue_id=q.queue_id
    JOIN v2_voice.callback_no_answer_apply_pilot_policy AS policy ON policy.tenant_id=r.tenant_id AND policy.interaction_id=i.id
    WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.binding=r.binding AND c.queue_id=r.queue_id
      AND c.deadline=r.deadline AND c.switch_core=audit.switch_core AND r.queue_id=audit.queue_id
      AND r.agent_id=audit.agent_id AND i.id=audit.interaction_id AND r.offer_revision=audit.reserved_revision-1
      AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.bridge_at IS NULL
      AND i.work_kind='callback' AND i.enqueued_at=audit.enqueued_at AND src.enqueued_at=audit.enqueued_at
      AND q.id=audit.callback_request_id AND q.call_id=audit.call_id AND q.source_task=audit.source_task
      AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL AND i.external_id='callback:' || q.id::text
      AND src.work_kind='standard' AND src.state='callback_converted' AND src.external_id='voice:' || q.call_id::text
      AND src.voice_source_id IS NULL AND src.voice_deadline IS NOT NULL
      AND NOT EXISTS (SELECT FROM v2_voice.callback_end_pilot_intents AS e WHERE e.tenant_id=p_tenant AND e.attempt_id=p_attempt);
    IF NOT FOUND THEN RETURN; END IF;

    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until OR audit.classified_at>sampled_now
       OR audit.classified_at<proof.deadline OR audit.station_seq<=proof.park_seq OR audit.recipient_seq<=proof.park_seq
       OR audit.station_seq=audit.recipient_seq OR audit.station_raw_at<proof.issued_at
       OR audit.station_raw_at<proof.claimed_at OR audit.recipient_raw_at<proof.claimed_at
       OR audit.timer_utc_micros<extract(epoch FROM proof.claimed_at)*1000000
       OR audit.timer_utc_micros>=extract(epoch FROM proof.deadline)*1000000 THEN RETURN; END IF;

    SELECT array_agg(to_char(t.at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
                coalesce('.' || nullif(rtrim(to_char(t.at AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z' ORDER BY t.ordinality)
    INTO canonical_times FROM unnest(ARRAY[proof.deadline,proof.park_at,audit.station_raw_at,audit.recipient_raw_at])
        WITH ORDINALITY AS t(at,ordinality);
    expected_scope := json_build_object('tenant',p_tenant,'binding',proof.binding,'observation',proof.observation_id,
        'runtime',proof.runtime_id,'adapterBoot',proof.adapter_boot,'switchCore',proof.switch_core,'attempt',p_attempt,
        'station',proof.station_leg,'recipient',proof.recipient_leg,'tokenDigest',encode(proof.token_digest,'hex'),
        'deadline',canonical_times[1],'parkAt',canonical_times[2],'parkSequence',proof.park_seq);
    IF sha256(convert_to(regexp_replace(expected_scope::text,'[[:space:]]','','g'),'UTF8'))<>audit.scope_digest THEN RETURN; END IF;
    expected_station := json_build_object('scope',expected_scope,'kind','station_terminal','leg',proof.station_leg,
        'sequence',audit.station_seq,'at',canonical_times[3]);
    expected_recipient := json_build_object('scope',expected_scope,'kind','recipient_no_answer','leg',proof.recipient_leg,
        'sequence',audit.recipient_seq,'at',canonical_times[4],'timerUtcMicros',audit.timer_utc_micros);
    IF (SELECT count(*) FROM v2_voice.callback_receipt_pilot_inbox AS b WHERE b.tenant_id=p_tenant AND b.attempt_id=p_attempt)<>2
       OR NOT EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS b
           WHERE b.tenant_id=p_tenant AND b.attempt_id=p_attempt AND b.switch_core=proof.switch_core AND b.kind='station_terminal'
             AND b.sequence=audit.station_seq AND b.digest=audit.station_digest AND sha256(b.canonical_body)=b.digest
             AND audit.station_raw_at<=b.stored_at AND b.stored_at<=audit.classified_at
             AND b.canonical_body=convert_to(regexp_replace(expected_station::text,'[[:space:]]','','g'),'UTF8'))
       OR NOT EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS b
           WHERE b.tenant_id=p_tenant AND b.attempt_id=p_attempt AND b.switch_core=proof.switch_core AND b.kind='recipient_no_answer'
             AND b.sequence=audit.recipient_seq AND b.digest=audit.recipient_digest AND sha256(b.canonical_body)=b.digest
             AND audit.recipient_raw_at<=b.stored_at AND b.stored_at<=audit.classified_at
             AND audit.timer_utc_micros<=extract(epoch FROM b.stored_at)*1000000
             AND b.canonical_body=convert_to(regexp_replace(expected_recipient::text,'[[:space:]]','','g'),'UTF8')) THEN RETURN; END IF;

    SELECT result.* INTO saved FROM v2_voice.callback_no_answer_apply_pilot_consumptions AS result
    WHERE result.tenant_id=p_tenant AND result.attempt_id=p_attempt;
    IF FOUND THEN
        IF (saved.interaction_id,saved.source_task,saved.agent_id,saved.original_enqueued_at,saved.from_revision,
            saved.scope_digest,saved.station_seq,saved.station_digest,saved.recipient_seq,saved.recipient_digest,
            saved.deferral_minutes,saved.max_attempts)
           IS NOT DISTINCT FROM
           (audit.interaction_id,audit.source_task,audit.agent_id,audit.enqueued_at,audit.reserved_revision,
            audit.scope_digest,audit.station_seq,audit.station_digest,audit.recipient_seq,audit.recipient_digest,
            proof.deferral_minutes,proof.max_attempts)
           AND proof.settlement_kind='station-terminal' AND proof.settled_leg=proof.station_leg
           AND proof.evidence_at=audit.station_raw_at AND proof.settled_at=saved.applied_at
           AND proof.final_outcome='no-bridge' AND proof.finalized_at=saved.applied_at
           AND proof.station_terminal_seq=audit.station_seq AND proof.station_terminal_at=audit.station_raw_at
           AND proof.recipient_terminal_seq=audit.recipient_seq AND proof.recipient_terminal_at=audit.recipient_raw_at
           AND proof.reservation_state='no_answer' AND proof.work_revision>=saved.revision
           AND (proof.work_revision>saved.revision OR proof.work_state=saved.interaction_state)
           AND EXISTS (SELECT FROM v2_routing.outbox AS o WHERE o.tenant_id=p_tenant AND o.interaction_id=saved.interaction_id
               AND o.revision=saved.revision AND o.event_kind='interaction.' || saved.interaction_state
               AND o.agent_id=saved.agent_id AND o.occurred_at=saved.applied_at)
           AND clock_timestamp()>=grant_from AND clock_timestamp()<grant_until THEN
            RETURN QUERY SELECT saved.attempt_count,saved.due_at,saved.interaction_state,saved.revision,saved.applied_at,'replayed'::text;
        END IF;
        RETURN;
    END IF;

    IF (proof.stop_reason IS NOT NULL AND proof.stop_reason<>'expired') OR proof.settled_at IS NOT NULL
       OR proof.finalized_at IS NOT NULL OR proof.station_terminal_seq IS NOT NULL OR proof.recipient_terminal_seq IS NOT NULL
       OR proof.reservation_state<>'reserved' OR proof.work_state<>'callback_reserved'
       OR proof.work_revision<>audit.reserved_revision OR proof.assigned_agent_id IS DISTINCT FROM audit.agent_id
       OR EXISTS (SELECT FROM v2_routing.outbox AS o WHERE o.tenant_id=p_tenant AND o.interaction_id=audit.interaction_id
           AND o.revision>audit.reserved_revision) THEN RETURN; END IF;

    IF to_regprocedure('v2_voice.callback_manual_deferral_unexplained_events(uuid,uuid,bigint,text)') IS NOT NULL THEN
        IF v2_voice.callback_manual_deferral_unexplained_events(p_tenant,audit.interaction_id,audit.reserved_revision,'interaction.callback_bridged')<>0
            OR v2_voice.callback_manual_deferral_unexplained_events(p_tenant,audit.interaction_id,audit.reserved_revision,'interaction.callback_wrap_up')<>0
            OR v2_voice.callback_manual_deferral_unexplained_events(p_tenant,audit.interaction_id,audit.reserved_revision,'interaction.callback_completed')<>0
            THEN RETURN; END IF;
        SELECT h.previous_count,h.highest_count,h.history_matches INTO previous_count,highest_count,history_matches
        FROM v2_voice.callback_manual_deferral_budget(p_tenant,audit.interaction_id,audit.source_task,audit.enqueued_at,
            proof.max_attempts,proof.deferral_minutes,audit.reserved_revision) AS h;
        IF NOT FOUND THEN RETURN; END IF;
    ELSE
        IF EXISTS (SELECT FROM v2_routing.outbox AS o WHERE o.tenant_id=p_tenant AND o.interaction_id=audit.interaction_id
            AND o.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed')) THEN RETURN; END IF;
        SELECT count(*)::integer,coalesce(max(result.attempt_count),0),
           coalesce(bool_and(result.source_task=audit.source_task AND result.original_enqueued_at=audit.enqueued_at
               AND result.max_attempts=proof.max_attempts AND result.deferral_minutes=proof.deferral_minutes
               AND result.interaction_state='callback_deferred' AND result.revision<audit.reserved_revision),true)
    INTO previous_count,highest_count,history_matches
    FROM v2_voice.callback_no_answer_apply_pilot_consumptions AS result
        WHERE result.tenant_id=p_tenant AND result.interaction_id=audit.interaction_id;
    END IF;
    IF NOT history_matches OR previous_count<>highest_count OR previous_count>=proof.max_attempts THEN RETURN; END IF;
    charged_count := previous_count+1;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until OR sampled_now<audit.classified_at THEN RETURN; END IF;
    IF charged_count<proof.max_attempts THEN
        next_state := 'callback_deferred';
        next_due := sampled_now+make_interval(mins=>proof.deferral_minutes);
    ELSE
        next_state := 'callback_exhausted';
    END IF;
    next_event := 'interaction.' || next_state;

    BEGIN
        UPDATE v2_voice.callback_station_claims AS c
        SET settled_at=sampled_now,settlement_kind='station-terminal',station_leg=proof.station_leg,evidence_at=audit.station_raw_at
        WHERE c.tenant_id=p_tenant AND c.attempt_id=p_attempt AND c.settled_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback no-answer claim could not settle' USING ERRCODE='P1004'; END IF;
        UPDATE v2_voice.callback_joined_attempts AS j
        SET station_terminal_seq=audit.station_seq,station_terminal_at=audit.station_raw_at,
            recipient_terminal_seq=audit.recipient_seq,recipient_terminal_at=audit.recipient_raw_at,
            final_outcome='no-bridge',finalized_at=sampled_now
        WHERE j.tenant_id=p_tenant AND j.attempt_id=p_attempt AND j.finalized_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback no-answer join could not settle' USING ERRCODE='P1004'; END IF;
        UPDATE v2_voice.callback_reservations AS r SET state='no_answer'
        WHERE r.tenant_id=p_tenant AND r.attempt_id=p_attempt AND r.state='reserved';
        IF NOT FOUND THEN RAISE EXCEPTION 'callback no-answer reservation could not release' USING ERRCODE='P1004'; END IF;
        UPDATE v2_routing.interactions AS i SET state=next_state,assigned_agent_id=NULL,revision=i.revision+1
        WHERE i.tenant_id=p_tenant AND i.id=audit.interaction_id AND i.state='callback_reserved'
          AND i.revision=audit.reserved_revision AND i.assigned_agent_id=audit.agent_id;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback no-answer interaction could not advance' USING ERRCODE='P1004'; END IF;
        UPDATE v2_routing.agent_state AS a SET idle_since=sampled_now WHERE a.tenant_id=p_tenant AND a.agent_id=audit.agent_id;
        IF NOT FOUND THEN RAISE EXCEPTION 'callback no-answer Agent could not release' USING ERRCODE='P1004'; END IF;
        INSERT INTO v2_voice.callback_no_answer_apply_pilot_consumptions (tenant_id,attempt_id,interaction_id,source_task,agent_id,
            original_enqueued_at,from_revision,revision,attempt_count,deferral_minutes,max_attempts,due_at,interaction_state,
            scope_digest,station_seq,station_digest,recipient_seq,recipient_digest,applied_at)
        VALUES (p_tenant,p_attempt,audit.interaction_id,audit.source_task,audit.agent_id,audit.enqueued_at,audit.reserved_revision,
            audit.reserved_revision+1,charged_count,proof.deferral_minutes,proof.max_attempts,next_due,next_state,audit.scope_digest,
            audit.station_seq,audit.station_digest,audit.recipient_seq,audit.recipient_digest,sampled_now);
        IF NOT FOUND THEN RAISE EXCEPTION 'callback no-answer charge could not persist' USING ERRCODE='P1004'; END IF;
        INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,audit.interaction_id,audit.reserved_revision+1,next_event,audit.agent_id,sampled_now);
        IF NOT FOUND OR clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN
            RAISE EXCEPTION 'callback no-answer history or authority could not commit' USING ERRCODE='P1004';
        END IF;
        IF next_state='callback_deferred' AND to_regprocedure('v2_voice.enqueue_callback_deferral_pilot(uuid,uuid,uuid)') IS NOT NULL THEN
            PERFORM v2_voice.enqueue_callback_deferral_pilot(p_tenant,audit.interaction_id,p_attempt);
            IF clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN
                RAISE EXCEPTION 'callback no-answer authority expired during deferral enqueue' USING ERRCODE='P1004';
            END IF;
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1004' THEN
        RETURN;
    END;
    RETURN QUERY SELECT charged_count,next_due,next_state,audit.reserved_revision+1,sampled_now,'stored'::text;
END;
$apply_no_answer$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_no_answer_apply_executor;
ALTER FUNCTION v2_voice.pilot_apply_callback_no_answer(uuid,uuid) OWNER TO v2_callback_no_answer_apply_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_no_answer_apply_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_apply_callback_no_answer(uuid,uuid)
    FROM PUBLIC,v2_routing,v2_callback_no_answer_runtime_qa,v2_callback_receipt_runtime_qa,v2_callback_timer_receipt_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_apply_callback_no_answer(uuid,uuid) TO v2_callback_no_answer_apply_runtime_qa;
