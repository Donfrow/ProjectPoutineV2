-- Installed V2 callback deferral catalog. Apply as one transaction to a qualified clone first.
-- This module has no Agent entry point and provisions no credentials.
DO $prerequisite$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF to_regprocedure('v2_voice.installed_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)') IS NULL
       OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE version=1) THEN
        RAISE EXCEPTION 'callback deferral requires the installed physical owner catalog';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime',
        'v2_callback_deferral_cancel_runtime','v2_callback_deferral_scan_definer','v2_callback_deferral_mutate_definer',
        'v2_callback_deferral_source_definer'] LOOP
        login_role := role_name LIKE '%_runtime';
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',role_name);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname=role_name
            AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR (rolcanlogin AND NOT login_role)))
           OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected installed callback deferral role';
        END IF;
    END LOOP;
END;
$prerequisite$;

ALTER TABLE v2_routing.interactions
    DROP CONSTRAINT interactions_state_check,
    ADD CONSTRAINT interactions_state_check CHECK (state IN ('pending','offered','connecting','active','wrap_up','completed',
        'abandoned','voice_timed_out','interrupted','transferred','callback_converted','callback_waiting','callback_offered',
        'callback_reserved','callback_active','callback_wrap_up','callback_completed','callback_deferred','callback_cancelled',
        'callback_platform_exhausted','callback_exhausted')),
    DROP CONSTRAINT interactions_check,
    ADD CONSTRAINT interactions_check CHECK ((state IN ('pending','abandoned','voice_timed_out','interrupted',
        'callback_converted','callback_waiting','callback_deferred','callback_cancelled','callback_platform_exhausted','callback_exhausted'))
        =(assigned_agent_id IS NULL)),
    DROP CONSTRAINT callback_work_link,
    ADD CONSTRAINT callback_work_link CHECK (
        (work_kind='callback')=(callback_source_id IS NOT NULL)
        AND (work_kind='callback')=(state IN ('callback_waiting','callback_offered','callback_reserved','callback_active',
            'callback_wrap_up','callback_completed','callback_deferred','callback_cancelled','callback_platform_exhausted','callback_exhausted'))
        AND (callback_source_id IS NULL OR callback_source_id<>id)
        AND (state<>'callback_converted' OR (work_kind='standard' AND voice_deadline IS NOT NULL AND voice_source_id IS NULL))
    );
ALTER TABLE v2_voice.callback_reservations
    DROP CONSTRAINT callback_reservations_state_check,
    ADD CONSTRAINT callback_reservations_state_check CHECK (state IN ('reserved','cancelled','expired','withdrawn','connected',
        'completed','manual_deferred','no_answer_deferred','no_answer_exhausted','platform_fault_deferred','platform_fault_exhausted'));

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_deferral_policy (
    tenant_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    binding uuid NOT NULL,
    customer_minutes integer NOT NULL DEFAULT 30 CHECK (customer_minutes BETWEEN 1 AND 10080),
    max_customer_attempts integer NOT NULL DEFAULT 3 CHECK (max_customer_attempts BETWEEN 1 AND 100),
    platform_minutes integer NOT NULL DEFAULT 5 CHECK (platform_minutes BETWEEN 1 AND 10080),
    max_platform_faults integer NOT NULL DEFAULT 3 CHECK (max_platform_faults BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id,queue_id,binding),
    FOREIGN KEY (tenant_id,queue_id) REFERENCES v2_routing.queues(tenant_id,id),
    FOREIGN KEY (tenant_id,binding,queue_id) REFERENCES v2_voice.bindings(tenant_id,generation,queue_id)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_deferral_episodes (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    binding uuid NOT NULL,
    source_task uuid NOT NULL,
    agent_id uuid NOT NULL,
    source_kind text NOT NULL CHECK (source_kind IN ('manual','no_answer','platform_fault')),
    source_key uuid NOT NULL CHECK (source_key<>'00000000-0000-0000-0000-000000000000'),
    original_enqueued_at timestamptz NOT NULL CHECK (isfinite(original_enqueued_at)),
    deferred_revision bigint NOT NULL CHECK (deferred_revision BETWEEN 2 AND 9223372036854775806),
    attempt_count integer NOT NULL CHECK (attempt_count BETWEEN 1 AND 99),
    scheduled_seconds integer NOT NULL CHECK (scheduled_seconds BETWEEN 60 AND 604800 AND scheduled_seconds % 60=0),
    occurred_at timestamptz NOT NULL CHECK (isfinite(occurred_at)),
    due_at timestamptz NOT NULL CHECK (isfinite(due_at) AND due_at=occurred_at+make_interval(secs=>scheduled_seconds)),
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,source_kind,source_key),
    UNIQUE (tenant_id,interaction_id,deferred_revision,due_at),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_routing.interactions(tenant_id,id),
    FOREIGN KEY (tenant_id,source_task) REFERENCES v2_routing.interactions(tenant_id,id),
    FOREIGN KEY (tenant_id,queue_id,binding) REFERENCES v2_voice.callback_local_deferral_policy(tenant_id,queue_id,binding)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_deferral_due (
    due_at timestamptz NOT NULL,
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (due_at,tenant_id,interaction_id,revision),
    UNIQUE (tenant_id,interaction_id),
    FOREIGN KEY (tenant_id,interaction_id,revision,due_at)
        REFERENCES v2_voice.callback_local_deferral_episodes(tenant_id,interaction_id,deferred_revision,due_at)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_deferral_transitions (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    deferred_revision bigint NOT NULL,
    due_at timestamptz NOT NULL,
    action text NOT NULL CHECK (action IN ('resume','cancel')),
    occurred_at timestamptz NOT NULL CHECK (isfinite(occurred_at) AND (action<>'resume' OR occurred_at>=due_at)),
    scheduled_seconds integer NOT NULL CHECK ((action='cancel' AND scheduled_seconds=0)
        OR (action='resume' AND scheduled_seconds BETWEEN 60 AND 604800)),
    PRIMARY KEY (tenant_id,interaction_id,deferred_revision),
    FOREIGN KEY (tenant_id,interaction_id,deferred_revision,due_at)
        REFERENCES v2_voice.callback_local_deferral_episodes(tenant_id,interaction_id,deferred_revision,due_at)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_local_deferral_install (
    version integer PRIMARY KEY CHECK (version=1)
);

CREATE OR REPLACE FUNCTION v2_voice.preserve_local_callback_deferral_history() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $immutable$
BEGIN
    RAISE EXCEPTION 'installed callback deferral history is immutable' USING ERRCODE='42501';
END;
$immutable$;
REVOKE ALL ON FUNCTION v2_voice.preserve_local_callback_deferral_history() FROM PUBLIC;

DO $row_security$
DECLARE relation regclass;
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_local_deferral_policy'::regclass,
        'v2_voice.callback_local_deferral_episodes'::regclass,'v2_voice.callback_local_deferral_due'::regclass,
        'v2_voice.callback_local_deferral_transitions'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC',relation);
        EXECUTE format('DROP POLICY IF EXISTS local_callback_deferral_tenant ON %s',relation);
        EXECUTE format('CREATE POLICY local_callback_deferral_tenant ON %s TO v2_callback_deferral_source_definer,v2_callback_deferral_mutate_definer
             USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)
             WITH CHECK (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
        IF relation<>'v2_voice.callback_local_deferral_due'::regclass THEN
            EXECUTE format('DROP TRIGGER IF EXISTS preserve_local_deferral_rows ON %s',relation);
            EXECUTE format('CREATE TRIGGER preserve_local_deferral_rows BEFORE UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_local_callback_deferral_history()',relation);
            EXECUTE format('DROP TRIGGER IF EXISTS preserve_local_deferral_truncate ON %s',relation);
            EXECUTE format('CREATE TRIGGER preserve_local_deferral_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_local_callback_deferral_history()',relation);
        END IF;
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_requests'::regclass,'v2_voice.callback_reservations'::regclass,
        'v2_voice.bindings'::regclass,'v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS installed_callback_deferral_read ON %s',relation);
        EXECUTE format('CREATE POLICY installed_callback_deferral_read ON %s FOR SELECT TO v2_callback_deferral_source_definer,v2_callback_deferral_mutate_definer
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',relation);
    END LOOP;
END;
$row_security$;

DROP POLICY IF EXISTS installed_callback_deferral_index_read ON v2_voice.callback_local_deferral_due;
CREATE POLICY installed_callback_deferral_index_read ON v2_voice.callback_local_deferral_due FOR SELECT
    TO v2_callback_deferral_scan_definer USING (true);
DROP POLICY IF EXISTS installed_callback_deferral_resume_write ON v2_routing.interactions;
CREATE POLICY installed_callback_deferral_resume_write ON v2_routing.interactions FOR UPDATE TO v2_callback_deferral_mutate_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback' AND state='callback_deferred')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback'
        AND state IN ('callback_waiting','callback_cancelled'));
DROP POLICY IF EXISTS installed_callback_deferral_binding_lock ON v2_voice.bindings;
CREATE POLICY installed_callback_deferral_binding_lock ON v2_voice.bindings FOR UPDATE TO v2_callback_deferral_mutate_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS installed_callback_deferral_event_write ON v2_routing.outbox;
CREATE POLICY installed_callback_deferral_event_write ON v2_routing.outbox FOR INSERT TO v2_callback_deferral_mutate_definer
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND agent_id IS NULL
        AND event_kind IN ('interaction.callback_resumed','interaction.callback_deferred_cancelled'));

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_deferral_scan_runtime,v2_callback_deferral_mutate_runtime,
    v2_callback_deferral_cancel_runtime,v2_callback_deferral_scan_definer,v2_callback_deferral_mutate_definer,
    v2_callback_deferral_source_definer;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_deferral_mutate_definer,v2_callback_deferral_source_definer;
GRANT SELECT ON v2_voice.callback_local_deferral_install TO v2_callback_deferral_scan_definer;
GRANT SELECT ON v2_voice.callback_local_deferral_due TO v2_callback_deferral_scan_definer;
GRANT SELECT ON v2_voice.callback_local_deferral_policy,v2_voice.callback_local_deferral_episodes,
    v2_voice.callback_local_deferral_due,v2_voice.callback_local_deferral_transitions TO v2_callback_deferral_mutate_definer;
GRANT SELECT ON v2_voice.callback_local_deferral_policy,v2_voice.callback_local_deferral_episodes TO v2_callback_deferral_source_definer;
GRANT INSERT ON v2_voice.callback_local_deferral_episodes,v2_voice.callback_local_deferral_due TO v2_callback_deferral_source_definer;
GRANT INSERT ON v2_voice.callback_local_deferral_transitions TO v2_callback_deferral_mutate_definer;
GRANT DELETE ON v2_voice.callback_local_deferral_due TO v2_callback_deferral_mutate_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,queue_id,binding,agent_id,state) ON v2_voice.callback_reservations
    TO v2_callback_deferral_source_definer,v2_callback_deferral_mutate_definer;
GRANT SELECT (tenant_id,callback_task,queue_id,binding,source_task,id,call_id,recipient_kind,inbound_ended_at) ON v2_voice.callback_requests
    TO v2_callback_deferral_source_definer,v2_callback_deferral_mutate_definer;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
    ON v2_voice.bindings TO v2_callback_deferral_mutate_definer;
GRANT UPDATE (enabled) ON v2_voice.bindings TO v2_callback_deferral_mutate_definer;
GRANT SELECT (tenant_id,id,queue_id,assigned_agent_id,callback_source_id,state,revision,enqueued_at,work_kind,external_id)
    ON v2_routing.interactions TO v2_callback_deferral_source_definer,v2_callback_deferral_mutate_definer;
GRANT UPDATE (state,revision) ON v2_routing.interactions TO v2_callback_deferral_mutate_definer;
GRANT SELECT (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox
    TO v2_callback_deferral_source_definer,v2_callback_deferral_mutate_definer;
GRANT INSERT (tenant_id,interaction_id,revision,event_kind,occurred_at) ON v2_routing.outbox TO v2_callback_deferral_mutate_definer;

CREATE OR REPLACE FUNCTION v2_voice.guard_installed_callback_deferral() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $guard$
BEGIN
    IF TG_TABLE_SCHEMA='v2_routing' AND TG_TABLE_NAME='interactions' THEN
        IF NEW.state IN ('callback_deferred','callback_cancelled','callback_platform_exhausted','callback_exhausted')
            OR (TG_OP='UPDATE' AND OLD.state IN ('callback_deferred','callback_cancelled','callback_platform_exhausted','callback_exhausted')) THEN
            IF TG_OP<>'UPDATE' THEN
                RAISE EXCEPTION 'new interaction cannot be deferred' USING ERRCODE='42501';
            END IF;
            IF NOT ((current_user='v2_callback_deferral_source_definer' AND NEW.state='callback_deferred'
                       AND OLD.state IN ('callback_reserved','callback_wrap_up'))
                OR (current_user='v2_callback_deferral_source_definer' AND NEW.state IN ('callback_platform_exhausted','callback_exhausted')
                       AND OLD.state='callback_reserved')
                OR (current_user='v2_callback_deferral_mutate_definer' AND OLD.state='callback_deferred'
                       AND NEW.state IN ('callback_waiting','callback_cancelled')))
                OR (NEW.tenant_id,NEW.id,NEW.queue_id,NEW.enqueued_at,NEW.callback_source_id)
                   IS DISTINCT FROM (OLD.tenant_id,OLD.id,OLD.queue_id,OLD.enqueued_at,OLD.callback_source_id)
                OR NEW.revision-1<>OLD.revision THEN
                RAISE EXCEPTION 'callback deferral transition requires scoped authority' USING ERRCODE='42501';
            END IF;
        END IF;
    ELSIF TG_TABLE_SCHEMA='v2_voice' AND TG_TABLE_NAME='callback_reservations' THEN
        IF TG_OP='UPDATE' AND OLD.state IN ('manual_deferred','no_answer_deferred','no_answer_exhausted','platform_fault_deferred','platform_fault_exhausted') THEN
            RAISE EXCEPTION 'deferred callback reservation is closed' USING ERRCODE='42501';
        END IF;
        IF NEW.state IN ('manual_deferred','no_answer_deferred','no_answer_exhausted','platform_fault_deferred','platform_fault_exhausted') THEN
            IF TG_OP<>'UPDATE' OR current_user<>'v2_callback_deferral_source_definer' THEN
                RAISE EXCEPTION 'callback deferral reservation requires scoped authority' USING ERRCODE='42501';
            END IF;
            IF (OLD.state,NEW.state) NOT IN (('connected','manual_deferred'),('reserved','no_answer_deferred'),
                    ('reserved','no_answer_exhausted'),('reserved','platform_fault_deferred'),('reserved','platform_fault_exhausted')) THEN
                RAISE EXCEPTION 'callback reservation cannot enter deferral from this state' USING ERRCODE='42501';
            END IF;
        END IF;
    ELSIF TG_TABLE_SCHEMA='v2_routing' AND TG_TABLE_NAME='outbox' THEN
        IF (NEW.event_kind IN ('interaction.callback_deferred','interaction.callback_platform_fault_deferred',
                 'interaction.callback_platform_exhausted','interaction.callback_exhausted')
            AND current_user<>'v2_callback_deferral_source_definer')
            OR (NEW.event_kind IN ('interaction.callback_resumed','interaction.callback_deferred_cancelled')
            AND current_user<>'v2_callback_deferral_mutate_definer') THEN
            RAISE EXCEPTION 'callback deferral event requires scoped authority' USING ERRCODE='42501';
        END IF;
    END IF;
    RETURN NEW;
END;
$guard$;
REVOKE ALL ON FUNCTION v2_voice.guard_installed_callback_deferral() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_installed_callback_deferral_interaction ON v2_routing.interactions;
CREATE TRIGGER guard_installed_callback_deferral_interaction BEFORE INSERT OR UPDATE ON v2_routing.interactions
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_installed_callback_deferral();
DROP TRIGGER IF EXISTS guard_installed_callback_deferral_reservation ON v2_voice.callback_reservations;
CREATE TRIGGER guard_installed_callback_deferral_reservation BEFORE INSERT OR UPDATE ON v2_voice.callback_reservations
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_installed_callback_deferral();
DROP TRIGGER IF EXISTS guard_installed_callback_deferral_event ON v2_routing.outbox;
CREATE TRIGGER guard_installed_callback_deferral_event BEFORE INSERT ON v2_routing.outbox
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_installed_callback_deferral();

-- Internal source entry point. A future source wrapper must prove its outcome,
-- establish the same tenant lock before changing the interaction, close the
-- original reservation and insert the original event in its transaction.
CREATE OR REPLACE FUNCTION v2_voice.append_installed_callback_deferral(p_tenant uuid,p_attempt uuid,p_interaction uuid,
    p_revision bigint,p_source_kind text,p_source_key uuid,p_occurred_at timestamptz)
RETURNS TABLE(attempt_count integer,due_at timestamptz)
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' AS $append$
DECLARE
    scope record;
    ordinal integer;
    delay_minutes integer;
    scheduled_due timestamptz;
BEGIN
    IF current_user<>'v2_callback_deferral_source_definer' OR p_tenant IS NULL OR p_attempt IS NULL OR p_interaction IS NULL
        OR p_source_key IS NULL OR NOT coalesce(isfinite(p_occurred_at),false) OR p_occurred_at>clock_timestamp()
        OR coalesce(p_source_kind,'') NOT IN ('manual','no_answer','platform_fault')
        OR current_setting('transaction_isolation')<>'read committed'
        OR current_setting('app.current_tenant',true) IS DISTINCT FROM p_tenant::text THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT r.queue_id,r.binding,r.agent_id,q.source_task,i.enqueued_at,p.customer_minutes,p.max_customer_attempts,
        p.platform_minutes,p.max_platform_faults INTO scope
    FROM v2_voice.callback_reservations AS r
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
    JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)
        =(r.tenant_id,r.interaction_id,r.queue_id,r.binding,i.callback_source_id)
    JOIN v2_routing.interactions AS original ON (original.tenant_id,original.id,original.queue_id)
        =(q.tenant_id,q.source_task,q.queue_id)
    JOIN v2_voice.callback_local_deferral_policy AS p ON (p.tenant_id,p.queue_id,p.binding)=(r.tenant_id,r.queue_id,r.binding)
    WHERE (r.tenant_id,r.attempt_id,r.interaction_id,i.revision)=(p_tenant,p_attempt,p_interaction,p_revision)
        AND i.state='callback_deferred' AND i.work_kind='callback' AND i.assigned_agent_id IS NULL
        AND r.state=p_source_kind || '_deferred' AND i.external_id='callback:' || q.id::text
        AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
        AND original.state='callback_converted' AND original.work_kind='standard'
        AND original.external_id='voice:' || q.call_id::text AND original.enqueued_at=i.enqueued_at
        AND EXISTS (SELECT FROM v2_routing.outbox AS o
            WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(p_tenant,p_interaction,p_revision,CASE WHEN p_source_kind='platform_fault'
                    THEN 'interaction.callback_platform_fault_deferred' ELSE 'interaction.callback_deferred' END,
                    r.agent_id,p_occurred_at));
    IF NOT FOUND THEN RETURN; END IF;
    SELECT coalesce(max(e.attempt_count),0)+1 INTO ordinal FROM v2_voice.callback_local_deferral_episodes AS e
    WHERE (e.tenant_id,e.interaction_id)=(p_tenant,p_interaction)
        AND (e.source_kind='platform_fault')=(p_source_kind='platform_fault');
    IF ordinal>=(CASE WHEN p_source_kind='platform_fault' THEN scope.max_platform_faults ELSE scope.max_customer_attempts END)
        THEN RETURN; END IF;
    delay_minutes := CASE WHEN p_source_kind='platform_fault' THEN scope.platform_minutes ELSE scope.customer_minutes END;
    scheduled_due := p_occurred_at+make_interval(mins=>delay_minutes);
    INSERT INTO v2_voice.callback_local_deferral_episodes(tenant_id,attempt_id,interaction_id,queue_id,binding,source_task,agent_id,
        source_kind,source_key,original_enqueued_at,deferred_revision,attempt_count,scheduled_seconds,occurred_at,due_at)
    VALUES (p_tenant,p_attempt,p_interaction,scope.queue_id,scope.binding,scope.source_task,scope.agent_id,p_source_kind,
        p_source_key,scope.enqueued_at,p_revision,ordinal,delay_minutes*60,p_occurred_at,scheduled_due);
    INSERT INTO v2_voice.callback_local_deferral_due(due_at,tenant_id,interaction_id,revision)
    VALUES (scheduled_due,p_tenant,p_interaction,p_revision);
    RETURN QUERY SELECT ordinal,scheduled_due;
END;
$append$;

CREATE OR REPLACE FUNCTION v2_voice.installed_scan_callback_deferrals(p_limit integer,p_due_at timestamptz,p_tenant uuid,
    p_interaction uuid,p_revision bigint) RETURNS TABLE(due_at timestamptz,tenant_id uuid,interaction_id uuid,revision bigint)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $scan$
BEGIN
    IF SESSION_USER<>'v2_callback_deferral_scan_runtime'
        OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname=SESSION_USER AND rolcanlogin)
        OR p_limit IS NULL OR p_limit NOT BETWEEN 1 AND 64
        OR num_nonnulls(p_due_at,p_tenant,p_interaction,p_revision) NOT IN (0,4)
        OR (p_due_at IS NOT NULL AND (NOT isfinite(p_due_at) OR p_revision NOT BETWEEN 2 AND 9223372036854775806)) THEN
        RETURN;
    END IF;
    RETURN QUERY SELECT d.due_at,d.tenant_id,d.interaction_id,d.revision FROM v2_voice.callback_local_deferral_due AS d
    WHERE d.due_at<=statement_timestamp()
        AND (p_due_at IS NULL OR (d.due_at,d.tenant_id,d.interaction_id,d.revision)>(p_due_at,p_tenant,p_interaction,p_revision))
    ORDER BY d.due_at,d.tenant_id,d.interaction_id,d.revision LIMIT p_limit;
END;
$scan$;

CREATE OR REPLACE FUNCTION v2_voice.installed_apply_callback_deferral(p_tenant uuid,p_interaction uuid,p_revision bigint,
    p_due_at timestamptz,p_action text) RETURNS TABLE(outcome text,interaction_state text,revision bigint,occurred_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $transition$
DECLARE
    prior record;
    episode record;
    next_state text;
    next_event_kind text;
    instant timestamptz;
BEGIN
    IF NOT coalesce((SESSION_USER,p_action) IN (('v2_callback_deferral_mutate_runtime','resume'),
        ('v2_callback_deferral_cancel_runtime','cancel')),false)
        OR current_setting('transaction_isolation')<>'read committed'
        OR p_tenant IS NULL OR p_interaction IS NULL OR NOT coalesce(isfinite(p_due_at),false)
        OR coalesce(p_revision,0) NOT BETWEEN 2 AND 9223372036854775806 THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=SESSION_USER AND rolcanlogin) THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    next_state := CASE WHEN p_action='resume' THEN 'callback_waiting' ELSE 'callback_cancelled' END;
    next_event_kind := CASE WHEN p_action='resume' THEN 'interaction.callback_resumed' ELSE 'interaction.callback_deferred_cancelled' END;
    SELECT h.action,h.occurred_at,h.due_at INTO prior FROM v2_voice.callback_local_deferral_transitions AS h
    WHERE (h.tenant_id,h.interaction_id,h.deferred_revision)=(p_tenant,p_interaction,p_revision);
    IF FOUND THEN
        IF (prior.action,prior.due_at) IS DISTINCT FROM (p_action,p_due_at) THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::text,NULL::bigint,NULL::timestamptz;
        ELSIF EXISTS (SELECT FROM v2_routing.outbox AS o
            WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)
                =(p_tenant,p_interaction,p_revision+1,next_event_kind,prior.occurred_at) AND o.agent_id IS NULL) THEN
            RETURN QUERY SELECT 'replayed'::text,next_state,p_revision+1,prior.occurred_at;
        END IF;
        RETURN;
    END IF;
    SELECT e.tenant_id,e.interaction_id,e.queue_id,e.binding,e.source_task,e.original_enqueued_at,e.scheduled_seconds INTO episode
    FROM v2_voice.callback_local_deferral_due AS d
    JOIN v2_voice.callback_local_deferral_episodes AS e ON (e.tenant_id,e.interaction_id,e.deferred_revision,e.due_at)
        =(d.tenant_id,d.interaction_id,d.revision,d.due_at)
    JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.revision,i.enqueued_at)
        =(e.tenant_id,e.interaction_id,e.queue_id,e.source_task,e.deferred_revision,e.original_enqueued_at)
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.binding,r.agent_id)
        =(e.tenant_id,e.attempt_id,e.interaction_id,e.queue_id,e.binding,e.agent_id)
    JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)
        =(e.tenant_id,e.interaction_id,e.queue_id,e.binding,e.source_task)
    JOIN v2_routing.interactions AS original ON (original.tenant_id,original.id,original.queue_id,original.enqueued_at)
        =(e.tenant_id,e.source_task,e.queue_id,e.original_enqueued_at)
    WHERE (d.tenant_id,d.interaction_id,d.revision,d.due_at)=(p_tenant,p_interaction,p_revision,p_due_at)
        AND i.state='callback_deferred' AND i.work_kind='callback' AND i.assigned_agent_id IS NULL
        AND r.state=e.source_kind || '_deferred' AND i.external_id='callback:' || q.id::text
        AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
        AND original.state='callback_converted' AND original.work_kind='standard' AND original.external_id='voice:' || q.call_id::text
        AND EXISTS (SELECT FROM v2_routing.outbox AS o
            WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(e.tenant_id,e.interaction_id,e.deferred_revision,CASE WHEN e.source_kind='platform_fault'
                    THEN 'interaction.callback_platform_fault_deferred' ELSE 'interaction.callback_deferred' END,
                    e.agent_id,e.occurred_at));
    IF NOT FOUND THEN RETURN; END IF;
    IF p_action='resume' THEN
        IF clock_timestamp()<p_due_at THEN RETURN; END IF;
        PERFORM FROM v2_voice.bindings AS b WHERE (b.tenant_id,b.generation,b.queue_id)=(episode.tenant_id,episode.binding,episode.queue_id)
            AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
            FOR SHARE OF b;
        IF NOT FOUND OR (SELECT count(*) FROM (SELECT FROM v2_routing.interactions AS i
            WHERE i.tenant_id=p_tenant AND i.state IN ('callback_waiting','callback_offered','callback_reserved') LIMIT 1000) AS dormant)>=1000 THEN
            RETURN;
        END IF;
    END IF;
    PERFORM set_config('synchronous_commit','on',true);
    instant := clock_timestamp();
    IF (p_action='resume' AND instant<p_due_at)
        OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname=SESSION_USER AND rolcanlogin) THEN RETURN; END IF;
    UPDATE v2_routing.interactions AS i SET state=next_state,revision=p_revision+1
    WHERE (i.tenant_id,i.id,i.revision,i.state)=(p_tenant,p_interaction,p_revision,'callback_deferred');
    IF NOT FOUND THEN RETURN; END IF;
    INSERT INTO v2_voice.callback_local_deferral_transitions(tenant_id,interaction_id,deferred_revision,due_at,action,occurred_at,scheduled_seconds)
    VALUES (p_tenant,p_interaction,p_revision,p_due_at,p_action,instant,CASE WHEN p_action='resume' THEN episode.scheduled_seconds ELSE 0 END);
    INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,occurred_at)
    VALUES (p_tenant,p_interaction,p_revision+1,next_event_kind,instant);
    DELETE FROM v2_voice.callback_local_deferral_due AS d
        WHERE (d.tenant_id,d.interaction_id,d.revision,d.due_at)=(p_tenant,p_interaction,p_revision,p_due_at);
    IF NOT FOUND THEN RAISE EXCEPTION 'callback deferral due row changed under tenant lock'; END IF;
    RETURN QUERY SELECT 'stored'::text,next_state,p_revision+1,instant;
END;
$transition$;

CREATE OR REPLACE FUNCTION v2_voice.installed_callback_deferral_role_ready() RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $ready$
    SELECT SESSION_USER IN ('v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime')
        AND EXISTS (SELECT FROM pg_roles WHERE rolname=SESSION_USER AND rolcanlogin)
        AND EXISTS (SELECT FROM v2_voice.callback_local_deferral_install WHERE version=1)
        AND to_regprocedure('v2_voice.installed_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)') IS NOT NULL
$ready$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_deferral_scan_definer,v2_callback_deferral_mutate_definer,v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.append_installed_callback_deferral(uuid,uuid,uuid,bigint,text,uuid,timestamptz)
    OWNER TO v2_callback_deferral_source_definer;
ALTER FUNCTION v2_voice.installed_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint)
    OWNER TO v2_callback_deferral_scan_definer;
ALTER FUNCTION v2_voice.installed_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)
    OWNER TO v2_callback_deferral_mutate_definer;
ALTER FUNCTION v2_voice.installed_callback_deferral_role_ready() OWNER TO v2_callback_deferral_scan_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_deferral_scan_definer,v2_callback_deferral_mutate_definer,v2_callback_deferral_source_definer;
REVOKE ALL ON FUNCTION v2_voice.append_installed_callback_deferral(uuid,uuid,uuid,bigint,text,uuid,timestamptz),
    v2_voice.installed_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint),
    v2_voice.installed_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text),
    v2_voice.installed_callback_deferral_role_ready() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.installed_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint)
    TO v2_callback_deferral_scan_runtime;
GRANT EXECUTE ON FUNCTION v2_voice.installed_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)
    TO v2_callback_deferral_mutate_runtime,v2_callback_deferral_cancel_runtime;
GRANT EXECUTE ON FUNCTION v2_voice.installed_callback_deferral_role_ready()
    TO v2_callback_deferral_scan_runtime,v2_callback_deferral_mutate_runtime;
INSERT INTO v2_voice.callback_local_deferral_install(version) VALUES (1) ON CONFLICT DO NOTHING;
