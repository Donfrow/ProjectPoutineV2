-- Disposable scheduled callback deferral pilot. Apply after no-answer consume.
DO $roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback deferral pilot requires a disposable callback database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_deferral_scan_runtime_qa','v2_callback_deferral_mutate_runtime_qa','v2_callback_deferral_cancel_runtime_qa',
        'v2_callback_deferral_scan_executor','v2_callback_deferral_mutate_executor'] LOOP
        login_role := role_name IN ('v2_callback_deferral_scan_runtime_qa','v2_callback_deferral_mutate_runtime_qa','v2_callback_deferral_cancel_runtime_qa');
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname=role_name
                AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_auth_members AS m JOIN pg_roles AS r ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback deferral pilot role privileges';
        END IF;
    END LOOP;
END;
$roles$;

CREATE OR REPLACE FUNCTION v2_voice.callback_deferral_key_valid(
    p_due_at timestamptz,p_tenant uuid,p_interaction uuid,p_revision bigint
)
RETURNS boolean LANGUAGE sql IMMUTABLE SET search_path TO pg_catalog
AS $key$
    SELECT coalesce(p_due_at>'1970-01-01T00:00:00Z'::timestamptz AND p_due_at<'10000-01-01 00:00:00+00'::timestamptz
        AND p_tenant<>'00000000-0000-0000-0000-000000000000'::uuid
        AND p_interaction<>'00000000-0000-0000-0000-000000000000'::uuid
        AND p_revision BETWEEN 2 AND 9223372036854775806,false)
$key$;
REVOKE ALL ON FUNCTION v2_voice.callback_deferral_key_valid(timestamptz,uuid,uuid,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.callback_deferral_key_valid(timestamptz,uuid,uuid,bigint)
    TO v2_callback_deferral_scan_executor,v2_callback_deferral_mutate_executor,v2_schema_owner;

CREATE TABLE IF NOT EXISTS v2_voice.callback_deferral_pilot_registry (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('scan','resume','cancel')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,purpose),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_deferral_pilot_task_grants (
    role_oid oid NOT NULL,
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('resume','cancel')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (role_oid,tenant_id,interaction_id,purpose),
    FOREIGN KEY (tenant_id,interaction_id) REFERENCES v2_routing.interactions(tenant_id,id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after)
);

-- One typed source per scheduled episode. The due and transition rows keep
-- their established shape. The manual slice supplies its conditional FK.
CREATE TABLE IF NOT EXISTS v2_voice.callback_deferral_pilot_sources (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    source_kind text NOT NULL CHECK (source_kind IN ('no_answer','manual','platform_fault')),
    no_answer_attempt uuid GENERATED ALWAYS AS (CASE WHEN source_kind='no_answer' THEN attempt_id END) STORED,
    manual_attempt uuid GENERATED ALWAYS AS (CASE WHEN source_kind='manual' THEN attempt_id END) STORED,
    PRIMARY KEY (tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,no_answer_attempt) REFERENCES v2_voice.callback_no_answer_apply_pilot_consumptions(tenant_id,attempt_id)
);

INSERT INTO v2_voice.callback_deferral_pilot_sources (tenant_id,attempt_id,source_kind)
SELECT tenant_id,attempt_id,'no_answer' FROM v2_voice.callback_no_answer_apply_pilot_consumptions
WHERE interaction_state='callback_deferred'
ON CONFLICT (tenant_id,attempt_id) DO NOTHING;

CREATE TABLE IF NOT EXISTS v2_voice.callback_deferral_pilot_outstanding (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision>1),
    due_at timestamptz NOT NULL CHECK (isfinite(due_at)),
    attempt_id uuid NOT NULL,
    source_task uuid NOT NULL,
    queue_id uuid NOT NULL,
    binding uuid NOT NULL,
    original_enqueued_at timestamptz NOT NULL CHECK (isfinite(original_enqueued_at)),
    PRIMARY KEY (tenant_id,interaction_id),
    UNIQUE (tenant_id,attempt_id),
    CONSTRAINT callback_deferral_outstanding_source_fk FOREIGN KEY (tenant_id,attempt_id)
        REFERENCES v2_voice.callback_deferral_pilot_sources(tenant_id,attempt_id),
    CONSTRAINT callback_deferral_pilot_outstanding_key CHECK (v2_voice.callback_deferral_key_valid(due_at,tenant_id,interaction_id,revision)),
    CONSTRAINT callback_deferral_pilot_outstanding_scope CHECK ('00000000-0000-0000-0000-000000000000'::uuid
        <> ALL (ARRAY[attempt_id,source_task,queue_id,binding]))
);
DO $outstanding_constraints$
BEGIN
    -- Previously installed pilot tables may already contain a malformed old
    -- head. Fence new writes while the scanner skips any such retained key.
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_voice.callback_deferral_pilot_outstanding'::regclass
        AND conname='callback_deferral_pilot_outstanding_key') THEN
        ALTER TABLE v2_voice.callback_deferral_pilot_outstanding ADD CONSTRAINT callback_deferral_pilot_outstanding_key
            CHECK (v2_voice.callback_deferral_key_valid(due_at,tenant_id,interaction_id,revision)) NOT VALID;
    END IF;
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_voice.callback_deferral_pilot_outstanding'::regclass
        AND conname='callback_deferral_outstanding_source_fk') THEN
        ALTER TABLE v2_voice.callback_deferral_pilot_outstanding ADD CONSTRAINT callback_deferral_outstanding_source_fk
            FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_deferral_pilot_sources(tenant_id,attempt_id);
        ALTER TABLE v2_voice.callback_deferral_pilot_outstanding DROP CONSTRAINT IF EXISTS callback_deferral_pilot_outstanding_tenant_id_attempt_id_fkey;
    END IF;
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_voice.callback_deferral_pilot_outstanding'::regclass
        AND conname='callback_deferral_pilot_outstanding_scope') THEN
        ALTER TABLE v2_voice.callback_deferral_pilot_outstanding ADD CONSTRAINT callback_deferral_pilot_outstanding_scope
            CHECK ('00000000-0000-0000-0000-000000000000'::uuid <> ALL (ARRAY[attempt_id,source_task,queue_id,binding])) NOT VALID;
    END IF;
END;
$outstanding_constraints$;
CREATE INDEX IF NOT EXISTS callback_deferral_pilot_tenant_due ON v2_voice.callback_deferral_pilot_outstanding
    (tenant_id,due_at,interaction_id,revision);

CREATE TABLE IF NOT EXISTS v2_voice.callback_deferral_pilot_transitions (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    deferred_revision bigint NOT NULL CHECK (deferred_revision>1),
    due_at timestamptz NOT NULL CHECK (isfinite(due_at)),
    attempt_id uuid NOT NULL,
    source_task uuid NOT NULL,
    original_enqueued_at timestamptz NOT NULL CHECK (isfinite(original_enqueued_at)),
    action text NOT NULL CHECK (action IN ('resume','cancel')),
    interaction_state text NOT NULL,
    revision bigint NOT NULL CHECK (revision-1=deferred_revision),
    occurred_at timestamptz NOT NULL CHECK (isfinite(occurred_at)),
    scheduled_seconds bigint NOT NULL,
    PRIMARY KEY (tenant_id,interaction_id,deferred_revision),
    UNIQUE (tenant_id,attempt_id),
    CONSTRAINT callback_deferral_transition_source_fk FOREIGN KEY (tenant_id,attempt_id)
        REFERENCES v2_voice.callback_deferral_pilot_sources(tenant_id,attempt_id),
    CHECK ((action='resume' AND interaction_state='callback_waiting' AND occurred_at>=due_at AND scheduled_seconds BETWEEN 60 AND 604800)
        OR (action='cancel' AND interaction_state='callback_cancelled' AND scheduled_seconds=0))
);

DO $transition_source$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_voice.callback_deferral_pilot_transitions'::regclass
        AND conname='callback_deferral_transition_source_fk') THEN
        ALTER TABLE v2_voice.callback_deferral_pilot_transitions ADD CONSTRAINT callback_deferral_transition_source_fk
            FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_deferral_pilot_sources(tenant_id,attempt_id);
        ALTER TABLE v2_voice.callback_deferral_pilot_transitions DROP CONSTRAINT IF EXISTS callback_deferral_pilot_transitions_tenant_id_attempt_id_fkey;
    END IF;
END;
$transition_source$;

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_deferral_transitions() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $preserve$
BEGIN
    RAISE EXCEPTION 'callback deferral transition history is immutable' USING ERRCODE='42501';
END;
$preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_deferral_transitions() FROM PUBLIC;
DROP TRIGGER IF EXISTS preserve_callback_deferral_transitions ON v2_voice.callback_deferral_pilot_transitions;
CREATE TRIGGER preserve_callback_deferral_transitions BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_deferral_pilot_transitions FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_deferral_transitions();
DROP TRIGGER IF EXISTS preserve_callback_deferral_sources ON v2_voice.callback_deferral_pilot_sources;
CREATE TRIGGER preserve_callback_deferral_sources BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_deferral_pilot_sources FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_deferral_transitions();

DO $tables$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_deferral_pilot_registry'::regclass,'v2_voice.callback_deferral_pilot_task_grants'::regclass,
        'v2_voice.callback_deferral_pilot_outstanding'::regclass,'v2_voice.callback_deferral_pilot_transitions'::regclass,
        'v2_voice.callback_deferral_pilot_sources'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_deferral_scan_runtime_qa,
            v2_callback_deferral_mutate_runtime_qa,v2_callback_deferral_cancel_runtime_qa',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_deferral_pilot_outstanding'::regclass,'v2_voice.callback_deferral_pilot_transitions'::regclass,
        'v2_voice.callback_deferral_pilot_sources'::regclass,
        'v2_voice.callback_no_answer_apply_pilot_consumptions'::regclass,'v2_voice.callback_no_answer_apply_pilot_policy'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.callback_station_claims'::regclass,
        'v2_voice.callback_requests'::regclass,'v2_voice.bindings'::regclass,'v2_routing.interactions'::regclass,
        'v2_routing.outbox'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_deferral_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_deferral_pilot_read ON %s FOR SELECT TO v2_callback_deferral_mutate_executor USING (%s)',relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_deferral_pilot_outstanding'::regclass,'v2_voice.callback_deferral_pilot_transitions'::regclass,
        'v2_voice.callback_deferral_pilot_sources'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_deferral_pilot_insert ON %s',relation);
        EXECUTE format('CREATE POLICY callback_deferral_pilot_insert ON %s FOR INSERT TO v2_callback_deferral_mutate_executor WITH CHECK (%s)',relation,tenant_scope);
    END LOOP;
END;
$tables$;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_deferral_scan_runtime_qa,v2_callback_deferral_mutate_runtime_qa,v2_callback_deferral_cancel_runtime_qa,
    v2_callback_deferral_scan_executor,v2_callback_deferral_mutate_executor;
GRANT USAGE ON SCHEMA v2_routing TO v2_callback_deferral_mutate_executor;
GRANT SELECT ON v2_voice.callback_deferral_pilot_registry TO v2_callback_deferral_scan_executor,v2_callback_deferral_mutate_executor;
GRANT UPDATE (enabled) ON v2_voice.callback_deferral_pilot_registry TO v2_callback_deferral_mutate_executor;
DROP POLICY IF EXISTS callback_deferral_registry_read ON v2_voice.callback_deferral_pilot_registry;
CREATE POLICY callback_deferral_registry_read ON v2_voice.callback_deferral_pilot_registry FOR SELECT
    TO v2_callback_deferral_scan_executor,v2_callback_deferral_mutate_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS callback_deferral_registry_lock ON v2_voice.callback_deferral_pilot_registry;
CREATE POLICY callback_deferral_registry_lock ON v2_voice.callback_deferral_pilot_registry FOR UPDATE
    TO v2_callback_deferral_mutate_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);
GRANT SELECT,UPDATE (enabled) ON v2_voice.callback_deferral_pilot_task_grants TO v2_callback_deferral_mutate_executor;
DROP POLICY IF EXISTS callback_deferral_task_grant_read ON v2_voice.callback_deferral_pilot_task_grants;
CREATE POLICY callback_deferral_task_grant_read ON v2_voice.callback_deferral_pilot_task_grants FOR SELECT
    TO v2_callback_deferral_mutate_executor USING (role_oid=SESSION_USER::regrole::oid);
DROP POLICY IF EXISTS callback_deferral_task_grant_lock ON v2_voice.callback_deferral_pilot_task_grants;
CREATE POLICY callback_deferral_task_grant_lock ON v2_voice.callback_deferral_pilot_task_grants FOR UPDATE
    TO v2_callback_deferral_mutate_executor USING (role_oid=SESSION_USER::regrole::oid) WITH CHECK (false);

GRANT SELECT (due_at,tenant_id,interaction_id,revision) ON v2_voice.callback_deferral_pilot_outstanding TO v2_callback_deferral_scan_executor;
DROP POLICY IF EXISTS callback_deferral_scan_exact ON v2_voice.callback_deferral_pilot_outstanding;
CREATE POLICY callback_deferral_scan_exact ON v2_voice.callback_deferral_pilot_outstanding FOR SELECT TO v2_callback_deferral_scan_executor
    USING (EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_registry AS grant_row
        WHERE grant_row.tenant_id=callback_deferral_pilot_outstanding.tenant_id AND grant_row.role_oid=SESSION_USER::regrole::oid
          AND grant_row.purpose='scan' AND grant_row.enabled AND statement_timestamp()>=grant_row.not_before
          AND statement_timestamp()<grant_row.not_after));
GRANT SELECT,INSERT,DELETE ON v2_voice.callback_deferral_pilot_outstanding TO v2_callback_deferral_mutate_executor;
GRANT SELECT,INSERT ON v2_voice.callback_deferral_pilot_transitions TO v2_callback_deferral_mutate_executor;
GRANT SELECT,INSERT ON v2_voice.callback_deferral_pilot_sources TO v2_callback_deferral_mutate_executor;
DROP POLICY IF EXISTS callback_deferral_remove_exact ON v2_voice.callback_deferral_pilot_outstanding;
CREATE POLICY callback_deferral_remove_exact ON v2_voice.callback_deferral_pilot_outstanding FOR DELETE TO v2_callback_deferral_mutate_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

GRANT SELECT (tenant_id,attempt_id,interaction_id,source_task,agent_id,original_enqueued_at,from_revision,revision,
    attempt_count,deferral_minutes,max_attempts,due_at,interaction_state,applied_at)
    ON v2_voice.callback_no_answer_apply_pilot_consumptions TO v2_callback_deferral_mutate_executor;
GRANT SELECT ON v2_voice.callback_no_answer_apply_pilot_policy TO v2_callback_deferral_mutate_executor;
GRANT SELECT (tenant_id,attempt_id,interaction_id,agent_id,queue_id,binding,offer_revision,state)
    ON v2_voice.callback_reservations TO v2_callback_deferral_mutate_executor;
GRANT SELECT (tenant_id,attempt_id,queue_id,binding,settled_at,settlement_kind)
    ON v2_voice.callback_station_claims TO v2_callback_deferral_mutate_executor;
GRANT SELECT (tenant_id,id,queue_id,external_id,state,work_kind,callback_source_id,enqueued_at,revision,assigned_agent_id,offer_expires_at),
    UPDATE (state,revision) ON v2_routing.interactions TO v2_callback_deferral_mutate_executor;
GRANT SELECT (tenant_id,id,queue_id,binding,source_task,callback_task,call_id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_deferral_mutate_executor;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),
    UPDATE (enabled) ON v2_voice.bindings TO v2_callback_deferral_mutate_executor;
GRANT SELECT (tenant_id,interaction_id,revision,agent_id,event_kind,occurred_at),
    INSERT (tenant_id,interaction_id,revision,agent_id,event_kind,occurred_at) ON v2_routing.outbox TO v2_callback_deferral_mutate_executor;
DROP POLICY IF EXISTS callback_deferral_pilot_lock_binding ON v2_voice.bindings;
CREATE POLICY callback_deferral_pilot_lock_binding ON v2_voice.bindings FOR UPDATE TO v2_callback_deferral_mutate_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS callback_deferral_pilot_work ON v2_routing.interactions;
CREATE POLICY callback_deferral_pilot_work ON v2_routing.interactions FOR UPDATE TO v2_callback_deferral_mutate_executor
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND state='callback_deferred')
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND work_kind='callback'
        AND state IN ('callback_waiting','callback_cancelled') AND assigned_agent_id IS NULL AND offer_expires_at IS NULL);
DROP POLICY IF EXISTS callback_deferral_pilot_outbox ON v2_routing.outbox;
CREATE POLICY callback_deferral_pilot_outbox ON v2_routing.outbox FOR INSERT TO v2_callback_deferral_mutate_executor
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND agent_id IS NULL
        AND event_kind IN ('interaction.callback_resumed','interaction.callback_deferred_cancelled'));

CREATE OR REPLACE FUNCTION v2_voice.callback_deferral_pilot_current(p_tenant uuid,p_interaction uuid,p_attempt uuid)
RETURNS SETOF v2_voice.callback_deferral_pilot_outstanding
LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $exact$
BEGIN
    IF EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_sources AS p
        WHERE (p.tenant_id,p.attempt_id,p.source_kind)=(p_tenant,p_attempt,'platform_fault')) THEN
        IF to_regprocedure('v2_voice.callback_platform_retry_pilot_current(uuid,uuid,uuid)') IS NOT NULL THEN
            RETURN QUERY SELECT s.* FROM v2_voice.callback_platform_retry_pilot_current(p_tenant,p_interaction,p_attempt) AS s;
        END IF;
        RETURN;
    END IF;
    IF EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_sources AS p
        WHERE (p.tenant_id,p.attempt_id,p.source_kind)=(p_tenant,p_attempt,'manual')) THEN
        IF to_regprocedure('v2_voice.callback_manual_deferral_pilot_current(uuid,uuid,uuid)') IS NOT NULL THEN
            RETURN QUERY SELECT s.* FROM v2_voice.callback_manual_deferral_pilot_current(p_tenant,p_interaction,p_attempt) AS s;
        END IF;
        RETURN;
    END IF;
    RETURN QUERY SELECT a.tenant_id,a.interaction_id,a.revision,a.due_at,a.attempt_id,a.source_task,q.queue_id,q.binding,a.original_enqueued_at
    FROM v2_voice.callback_no_answer_apply_pilot_consumptions AS a
    JOIN v2_voice.callback_no_answer_apply_pilot_policy AS policy
      ON policy.tenant_id=a.tenant_id AND policy.interaction_id=a.interaction_id
    JOIN v2_routing.interactions AS i ON i.tenant_id=a.tenant_id AND i.id=a.interaction_id AND i.callback_source_id=a.source_task
    JOIN v2_voice.callback_reservations AS r ON r.tenant_id=a.tenant_id AND r.attempt_id=a.attempt_id AND r.interaction_id=i.id
      AND r.agent_id=a.agent_id AND r.queue_id=i.queue_id AND r.offer_revision+1=a.from_revision
    JOIN v2_voice.callback_station_claims AS c ON c.tenant_id=r.tenant_id AND c.attempt_id=r.attempt_id
      AND c.queue_id=r.queue_id AND c.binding=r.binding AND c.settled_at=a.applied_at AND c.settlement_kind='station-terminal'
    JOIN v2_voice.callback_requests AS q ON q.tenant_id=r.tenant_id AND q.callback_task=i.id AND q.source_task=a.source_task
      AND q.binding=r.binding AND q.queue_id=i.queue_id
    JOIN v2_routing.interactions AS src ON src.tenant_id=q.tenant_id AND src.id=q.source_task AND src.queue_id=q.queue_id
    WHERE (a.tenant_id,a.interaction_id,a.attempt_id)=(p_tenant,p_interaction,p_attempt)
      AND a.interaction_state='callback_deferred' AND v2_voice.callback_deferral_key_valid(a.due_at,a.tenant_id,a.interaction_id,a.revision)
      AND '00000000-0000-0000-0000-000000000000'::uuid <> ALL (ARRAY[a.attempt_id,a.source_task,q.queue_id,q.binding])
      AND (a.deferral_minutes,a.max_attempts)=(policy.deferral_minutes,policy.max_attempts) AND a.attempt_count<policy.max_attempts
      AND r.state='no_answer' AND i.state='callback_deferred' AND i.revision=a.revision AND i.work_kind='callback'
      AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL AND i.enqueued_at=a.original_enqueued_at
      AND src.state='callback_converted' AND src.work_kind='standard' AND src.enqueued_at=a.original_enqueued_at
      AND src.external_id='voice:' || q.call_id::text AND i.external_id='callback:' || q.id::text
      AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
      AND EXISTS (SELECT FROM v2_routing.outbox AS e
          WHERE (e.tenant_id,e.interaction_id,e.revision)=(a.tenant_id,a.interaction_id,a.revision)
            AND e.event_kind='interaction.callback_deferred' AND e.agent_id=a.agent_id AND e.occurred_at=a.applied_at);
END;
$exact$;

CREATE OR REPLACE FUNCTION v2_voice.enqueue_callback_deferral_pilot(p_tenant uuid,p_interaction uuid,p_attempt uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO ''
AS $enqueue$
DECLARE
    source_kind text;
BEGIN
    source_kind := CASE SESSION_USER WHEN 'v2_callback_no_answer_apply_runtime_qa' THEN 'no_answer'
        WHEN 'v2_callback_manual_deferral_runtime_qa' THEN 'manual'
        WHEN 'v2_callback_platform_fault_apply_runtime_qa' THEN 'platform_fault' END;
    IF source_kind IS NULL THEN RAISE EXCEPTION 'callback deferral requires original consumption authority' USING ERRCODE='42501'; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    INSERT INTO v2_voice.callback_deferral_pilot_sources (tenant_id,attempt_id,source_kind) VALUES (p_tenant,p_attempt,source_kind);
    INSERT INTO v2_voice.callback_deferral_pilot_outstanding
    SELECT q.* FROM v2_voice.callback_deferral_pilot_current(p_tenant,p_interaction,p_attempt) AS q;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'callback deferral did not match the original consumed attempt' USING ERRCODE='23514';
    END IF;
END;
$enqueue$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_scan_callback_deferrals(
    p_limit integer,p_due_at timestamptz,p_tenant uuid,p_interaction uuid,p_revision bigint
)
RETURNS TABLE(due_at timestamptz,tenant_id uuid,interaction_id uuid,revision bigint)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO ''
AS $scan$
DECLARE
    sampled_now timestamptz := clock_timestamp();
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    last_uuid constant uuid := 'ffffffff-ffff-ffff-ffff-ffffffffffff';
    active_tenants uuid[];
BEGIN
    IF SESSION_USER<>'v2_callback_deferral_scan_runtime_qa' OR current_setting('transaction_isolation')<>'read committed'
        OR coalesce(p_limit,0) NOT BETWEEN 1 AND 64
        OR num_nonnulls(p_due_at,p_tenant,p_interaction,p_revision) NOT IN (0,4)
        OR (p_due_at IS NOT NULL AND NOT v2_voice.callback_deferral_key_valid(p_due_at,p_tenant,p_interaction,p_revision)) THEN RETURN; END IF;
    active_tenants := ARRAY(SELECT g.tenant_id FROM v2_voice.callback_deferral_pilot_registry AS g
        WHERE g.role_oid=SESSION_USER::regrole::oid AND g.purpose='scan' AND g.enabled
          AND sampled_now>=g.not_before AND sampled_now<g.not_after LIMIT 65);
    IF cardinality(active_tenants)>64 THEN
        RAISE EXCEPTION 'callback deferral scan tenant scope exceeds its pilot bound' USING ERRCODE='54000';
    END IF;
    RETURN QUERY SELECT page.due_at,page.tenant_id,page.interaction_id,page.revision
        FROM unnest(active_tenants) AS permitted(tenant_id)
        CROSS JOIN LATERAL (
            SELECT q.due_at,q.tenant_id,q.interaction_id,q.revision
            FROM v2_voice.callback_deferral_pilot_outstanding AS q WHERE q.tenant_id=permitted.tenant_id AND q.due_at<=sampled_now
              AND v2_voice.callback_deferral_key_valid(q.due_at,q.tenant_id,q.interaction_id,q.revision)
              AND (q.due_at,q.interaction_id,q.revision)>(coalesce(p_due_at,'-infinity'::timestamptz),
                  CASE WHEN permitted.tenant_id<p_tenant THEN last_uuid WHEN permitted.tenant_id=p_tenant THEN p_interaction ELSE zero_uuid END,
                  CASE WHEN permitted.tenant_id<p_tenant THEN 9223372036854775807 WHEN permitted.tenant_id=p_tenant THEN p_revision ELSE 0 END)
            ORDER BY q.due_at,q.interaction_id,q.revision LIMIT p_limit
        ) AS page
        ORDER BY page.due_at,page.tenant_id,page.interaction_id,page.revision LIMIT p_limit;
END;
$scan$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_apply_callback_deferral(
    p_tenant uuid,p_interaction uuid,p_revision bigint,p_due_at timestamptz,p_action text
)
RETURNS TABLE(outcome text,interaction_state text,revision bigint,occurred_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $mutate$
DECLARE
    caller_oid oid := SESSION_USER::regrole::oid;
    grant_from timestamptz;
    grant_until timestamptz;
    queued v2_voice.callback_deferral_pilot_outstanding%ROWTYPE;
    exact_scope v2_voice.callback_deferral_pilot_outstanding%ROWTYPE;
    prior v2_voice.callback_deferral_pilot_transitions%ROWTYPE;
    next_state text;
    next_event text;
    sampled_now timestamptz;
    scheduled_seconds bigint := 0;
    interval_seconds bigint;
    original_attempt_count integer;
    prior_scheduled_seconds numeric;
    queued_source text;
BEGIN
    IF current_setting('transaction_isolation')<>'read committed'
       OR NOT v2_voice.callback_deferral_key_valid(p_due_at,p_tenant,p_interaction,p_revision)
       OR coalesce(p_action,'') NOT IN ('resume','cancel')
       OR (p_action='resume' AND SESSION_USER<>'v2_callback_deferral_mutate_runtime_qa')
       OR (p_action='cancel' AND SESSION_USER<>'v2_callback_deferral_cancel_runtime_qa') THEN RETURN; END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_registry AS g
        JOIN v2_voice.callback_deferral_pilot_task_grants AS t USING (role_oid,tenant_id,purpose)
        WHERE (g.role_oid,g.tenant_id,t.interaction_id,g.purpose)=(caller_oid,p_tenant,p_interaction,p_action) AND g.enabled AND t.enabled
          AND clock_timestamp()>=greatest(g.not_before,t.not_before) AND clock_timestamp()<least(g.not_after,t.not_after)) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT greatest(g.not_before,t.not_before),least(g.not_after,t.not_after) INTO grant_from,grant_until
        FROM v2_voice.callback_deferral_pilot_registry AS g
        JOIN v2_voice.callback_deferral_pilot_task_grants AS t USING (role_oid,tenant_id,purpose)
        WHERE (g.role_oid,g.tenant_id,t.interaction_id,g.purpose)=(caller_oid,p_tenant,p_interaction,p_action) AND g.enabled AND t.enabled
        FOR SHARE OF g,t;
    IF NOT FOUND OR clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);

    SELECT h.* INTO prior FROM v2_voice.callback_deferral_pilot_transitions AS h
        WHERE (h.tenant_id,h.interaction_id,h.deferred_revision,h.due_at)=(p_tenant,p_interaction,p_revision,p_due_at);
    IF FOUND THEN
        IF clock_timestamp()<grant_from OR clock_timestamp()>=grant_until THEN RETURN; END IF;
        IF prior.action<>p_action THEN
            RETURN QUERY SELECT 'conflict'::text,NULL::text,NULL::bigint,NULL::timestamptz;
        ELSIF EXISTS (SELECT FROM v2_routing.outbox AS e WHERE (e.tenant_id,e.interaction_id,e.revision)=(p_tenant,p_interaction,prior.revision)
            AND e.occurred_at=prior.occurred_at AND e.agent_id IS NULL
            AND e.event_kind=CASE WHEN p_action='resume' THEN 'interaction.callback_resumed' ELSE 'interaction.callback_deferred_cancelled' END) THEN
            RETURN QUERY SELECT 'replayed'::text,prior.interaction_state,prior.revision,prior.occurred_at;
        END IF;
        RETURN;
    END IF;

    SELECT d.* INTO queued FROM v2_voice.callback_deferral_pilot_outstanding AS d
        WHERE (d.tenant_id,d.interaction_id,d.revision,d.due_at)=(p_tenant,p_interaction,p_revision,p_due_at);
    IF NOT FOUND THEN RETURN; END IF;
    SELECT q.* INTO exact_scope FROM v2_voice.callback_deferral_pilot_current(p_tenant,p_interaction,queued.attempt_id) AS q;
    IF NOT FOUND OR exact_scope IS DISTINCT FROM queued THEN RETURN; END IF;
    SELECT s.source_kind INTO queued_source FROM v2_voice.callback_deferral_pilot_sources AS s
        WHERE (s.tenant_id,s.attempt_id)=(p_tenant,queued.attempt_id);
    IF NOT FOUND THEN RETURN; END IF;
    IF queued_source='platform_fault' THEN
        IF to_regprocedure('v2_voice.callback_platform_retry_pilot_schedule(uuid,uuid)') IS NULL THEN RETURN; END IF;
        SELECT h.interval_seconds,h.fault_count INTO interval_seconds,original_attempt_count
        FROM v2_voice.callback_platform_retry_pilot_schedule(p_tenant,queued.attempt_id) AS h;
    ELSIF queued_source='manual' THEN
        IF to_regprocedure('v2_voice.callback_manual_deferral_pilot_schedule(uuid,uuid)') IS NULL THEN RETURN; END IF;
        SELECT h.interval_seconds,h.attempt_count INTO interval_seconds,original_attempt_count
        FROM v2_voice.callback_manual_deferral_pilot_schedule(p_tenant,queued.attempt_id) AS h;
    ELSE
        SELECT a.deferral_minutes::bigint*60,a.attempt_count INTO interval_seconds,original_attempt_count
            FROM v2_voice.callback_no_answer_apply_pilot_consumptions AS a
            WHERE (a.tenant_id,a.attempt_id)=(p_tenant,queued.attempt_id) AND a.due_at=a.applied_at+make_interval(mins=>a.deferral_minutes);
    END IF;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT coalesce(sum(h.scheduled_seconds),0) INTO prior_scheduled_seconds FROM v2_voice.callback_deferral_pilot_transitions AS h
        JOIN v2_voice.callback_deferral_pilot_sources AS s USING (tenant_id,attempt_id)
        WHERE h.tenant_id=p_tenant AND h.interaction_id=p_interaction
          AND (s.source_kind='platform_fault')=(queued_source='platform_fault');
    IF prior_scheduled_seconds>(original_attempt_count-1)*interval_seconds THEN RETURN; END IF;

    IF p_action='resume' THEN
        IF clock_timestamp()<queued.due_at THEN RETURN; END IF;
        PERFORM FROM v2_voice.bindings AS b WHERE (b.tenant_id,b.generation,b.queue_id)=(p_tenant,queued.binding,queued.queue_id)
          AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations FOR SHARE OF b;
        IF NOT FOUND OR (SELECT count(*) FROM (SELECT FROM v2_routing.interactions AS i
            WHERE i.tenant_id=p_tenant AND i.state IN ('callback_waiting','callback_offered','callback_reserved') LIMIT 1000) AS dormant)>=1000 THEN RETURN; END IF;
        next_state := 'callback_waiting';
        next_event := 'interaction.callback_resumed';
        scheduled_seconds := interval_seconds;
    ELSE
        next_state := 'callback_cancelled';
        next_event := 'interaction.callback_deferred_cancelled';
    END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<grant_from OR sampled_now>=grant_until OR (p_action='resume' AND sampled_now<queued.due_at) THEN RETURN; END IF;

    BEGIN
        UPDATE v2_routing.interactions AS i SET state=next_state,revision=p_revision+1
            WHERE (i.tenant_id,i.id,i.revision,i.state)=(p_tenant,p_interaction,p_revision,'callback_deferred');
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        INSERT INTO v2_voice.callback_deferral_pilot_transitions (tenant_id,interaction_id,deferred_revision,due_at,attempt_id,source_task,
            original_enqueued_at,action,interaction_state,revision,occurred_at,scheduled_seconds)
        VALUES (p_tenant,p_interaction,p_revision,p_due_at,queued.attempt_id,queued.source_task,queued.original_enqueued_at,
            p_action,next_state,p_revision+1,sampled_now,scheduled_seconds);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
        VALUES (p_tenant,p_interaction,p_revision+1,next_event,NULL,sampled_now);
        IF NOT FOUND THEN RAISE SQLSTATE 'P1011'; END IF;
        DELETE FROM v2_voice.callback_deferral_pilot_outstanding AS d
            WHERE (d.tenant_id,d.interaction_id,d.revision,d.due_at)=(p_tenant,p_interaction,p_revision,p_due_at);
        IF NOT FOUND OR clock_timestamp()<sampled_now OR clock_timestamp()>=grant_until THEN RAISE SQLSTATE 'P1011'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1011' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,next_state,p_revision+1,sampled_now;
END;
$mutate$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_deferral_scan_executor,v2_callback_deferral_mutate_executor;
ALTER FUNCTION v2_voice.callback_deferral_pilot_current(uuid,uuid,uuid) OWNER TO v2_callback_deferral_mutate_executor;
ALTER FUNCTION v2_voice.enqueue_callback_deferral_pilot(uuid,uuid,uuid) OWNER TO v2_callback_deferral_mutate_executor;
ALTER FUNCTION v2_voice.pilot_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint) OWNER TO v2_callback_deferral_scan_executor;
ALTER FUNCTION v2_voice.pilot_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text) OWNER TO v2_callback_deferral_mutate_executor;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_deferral_scan_executor,v2_callback_deferral_mutate_executor;
REVOKE ALL ON FUNCTION v2_voice.callback_deferral_pilot_current(uuid,uuid,uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.enqueue_callback_deferral_pilot(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.enqueue_callback_deferral_pilot(uuid,uuid,uuid) TO v2_callback_no_answer_apply_executor;
REVOKE ALL ON FUNCTION v2_voice.pilot_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.pilot_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint) TO v2_callback_deferral_scan_runtime_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)
    TO v2_callback_deferral_mutate_runtime_qa,v2_callback_deferral_cancel_runtime_qa;

-- Install only current deferrals with their original no-answer outcome. Take
-- tenant locks in one order and reread state only after each lock is held.
DO $backfill$
DECLARE
    work_tenant uuid;
    previous_tenant text := current_setting('app.current_tenant',true);
BEGIN
    FOR work_tenant IN
        SELECT tenants.tenant_id FROM (
            SELECT a.tenant_id FROM v2_voice.callback_no_answer_apply_pilot_consumptions AS a WHERE a.interaction_state='callback_deferred'
            UNION
            SELECT d.tenant_id FROM v2_voice.callback_deferral_pilot_outstanding AS d
            WHERE v2_voice.callback_deferral_key_valid(d.due_at,d.tenant_id,d.interaction_id,d.revision)
        ) AS tenants ORDER BY tenants.tenant_id
    LOOP
        PERFORM pg_advisory_xact_lock(hashtextextended(work_tenant::text,963634));
        PERFORM set_config('app.current_tenant',work_tenant::text,true);
        WITH candidates AS MATERIALIZED (
            SELECT a.tenant_id,a.interaction_id,a.attempt_id,a.revision
            FROM v2_voice.callback_no_answer_apply_pilot_consumptions AS a
            JOIN v2_routing.interactions AS i ON i.tenant_id=a.tenant_id AND i.id=a.interaction_id
            WHERE a.tenant_id=work_tenant AND a.interaction_state='callback_deferred'
              AND i.state='callback_deferred' AND i.revision=a.revision
            FOR SHARE OF i
        )
        INSERT INTO v2_voice.callback_deferral_pilot_outstanding
        SELECT q.* FROM candidates AS a
        CROSS JOIN LATERAL v2_voice.callback_deferral_pilot_current(a.tenant_id,a.interaction_id,a.attempt_id) AS q
        WHERE NOT EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_transitions AS h
            WHERE h.tenant_id=a.tenant_id AND (h.attempt_id=a.attempt_id OR
                (h.interaction_id,h.deferred_revision)=(a.interaction_id,a.revision)))
        ON CONFLICT (tenant_id,interaction_id) DO NOTHING;

        IF EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_outstanding AS saved
            WHERE saved.tenant_id=work_tenant
              AND v2_voice.callback_deferral_key_valid(saved.due_at,saved.tenant_id,saved.interaction_id,saved.revision)
              AND NOT EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_current(saved.tenant_id,saved.interaction_id,saved.attempt_id) AS exact_scope
                  WHERE exact_scope IS NOT DISTINCT FROM saved)
        ) THEN
            RAISE EXCEPTION 'existing callback deferral slot differs from its exact current outcome' USING ERRCODE='23514';
        END IF;
    END LOOP;
    PERFORM set_config('app.current_tenant',coalesce(previous_tenant,''),true);
END;
$backfill$;
