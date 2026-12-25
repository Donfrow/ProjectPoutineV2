-- QM-1, D-19. Apply within the platform migration transaction.
SELECT pg_advisory_xact_lock(38210,7146);
CREATE SCHEMA IF NOT EXISTS v2_quality;

CREATE TABLE IF NOT EXISTS v2_quality.cards (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    head bigint NOT NULL DEFAULT 1 CHECK (head BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS quality_card_names ON v2_quality.cards (tenant_id, lower(name));

CREATE TABLE IF NOT EXISTS v2_quality.revisions (
    tenant_id uuid NOT NULL,
    card_id uuid NOT NULL,
    number bigint NOT NULL CHECK (number BETWEEN 1 AND 100),
    questions jsonb NOT NULL CHECK (jsonb_typeof(questions) = 'array' AND jsonb_array_length(questions) BETWEEN 1 AND 50),
    author_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, card_id, number),
    FOREIGN KEY (tenant_id, card_id) REFERENCES v2_quality.cards(tenant_id, id),
    FOREIGN KEY (tenant_id, author_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_quality.evaluations (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    scorecard_id uuid NOT NULL,
    version bigint NOT NULL,
    reviewer_id uuid NOT NULL,
    answers jsonb NOT NULL CHECK (jsonb_typeof(answers) = 'object'),
    earned integer NOT NULL CHECK (earned >= 0),
    possible integer NOT NULL CHECK (possible BETWEEN 1 AND 5000 AND earned <= possible),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, interaction_id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id),
    FOREIGN KEY (tenant_id, scorecard_id, version) REFERENCES v2_quality.revisions(tenant_id, card_id, number),
    FOREIGN KEY (tenant_id, reviewer_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_quality.evidence_audit (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    reviewer_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    accessed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, reviewer_id) REFERENCES v2_identity.users(tenant_id, id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id)
);

-- One append-only history for both calibration and the subsequent exchange.
-- The original evaluation and its pinned scorecard remain immutable.
CREATE TABLE IF NOT EXISTS v2_quality.feedback (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    revision integer NOT NULL CHECK (revision BETWEEN 1 AND 7),
    actor_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('calibrate','share','dispute','uphold','accept','withdraw','coach','acknowledge','finish')),
    note text NOT NULL DEFAULT '' CHECK (length(note) <= 1000),
    answers jsonb,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, interaction_id, revision),
    UNIQUE (tenant_id, interaction_id, action),
    CHECK ((action='calibrate') = (answers IS NOT NULL) AND (answers IS NULL OR jsonb_typeof(answers)='object')),
    CHECK ((action IN ('dispute','uphold','accept','coach','finish')) = (note <> '')),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_quality.evaluations(tenant_id, interaction_id),
    FOREIGN KEY (tenant_id, actor_id) REFERENCES v2_identity.users(tenant_id, id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id)
);
CREATE INDEX IF NOT EXISTS feedback_agent ON v2_quality.feedback(tenant_id,agent_id,action,created_at DESC);

DO $quality_rls$
DECLARE relation_name text;
BEGIN
    FOREACH relation_name IN ARRAY ARRAY['cards', 'revisions', 'evaluations', 'evidence_audit', 'feedback'] LOOP
        EXECUTE format('ALTER TABLE v2_quality.%I ENABLE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('ALTER TABLE v2_quality.%I FORCE ROW LEVEL SECURITY', relation_name);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_quality.%I', relation_name);
        EXECUTE format(
            'CREATE POLICY tenant_scope ON v2_quality.%I TO v2_quality
             USING (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)
             WITH CHECK (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)',
            relation_name
        );
    END LOOP;
END;
$quality_rls$;

DROP POLICY IF EXISTS quality_completed_chats ON v2_routing.interactions;
CREATE POLICY quality_completed_chats ON v2_routing.interactions AS RESTRICTIVE FOR SELECT TO v2_quality
    USING (state = 'completed' AND external_id LIKE 'chat:%');
DROP POLICY IF EXISTS quality_completion_events ON v2_routing.outbox;
CREATE POLICY quality_completion_events ON v2_routing.outbox AS RESTRICTIVE FOR SELECT TO v2_quality
    USING (event_kind = 'interaction.completed' AND EXISTS (
        SELECT FROM v2_routing.interactions AS work
        WHERE work.tenant_id = outbox.tenant_id AND work.id = outbox.interaction_id AND work.revision = outbox.revision
    ));
DROP POLICY IF EXISTS quality_completed_threads ON v2_chat.threads;
CREATE POLICY quality_completed_threads ON v2_chat.threads FOR SELECT TO v2_quality
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid AND EXISTS (
        SELECT FROM v2_routing.interactions AS work
        WHERE work.tenant_id = threads.tenant_id AND work.id = threads.interaction_id
    ));
DROP POLICY IF EXISTS quality_completed_messages ON v2_chat.messages;
CREATE POLICY quality_completed_messages ON v2_chat.messages FOR SELECT TO v2_quality
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid AND EXISTS (
        SELECT FROM v2_chat.threads AS thread
        WHERE thread.tenant_id = messages.tenant_id AND thread.id = messages.thread_id
    ));

REVOKE ALL ON SCHEMA v2_quality FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_quality FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_quality, v2_routing, v2_chat TO v2_quality;
GRANT SELECT ON v2_quality.cards, v2_quality.revisions, v2_quality.evaluations TO v2_quality;
GRANT INSERT (tenant_id, name), UPDATE (head) ON v2_quality.cards TO v2_quality;
GRANT INSERT (tenant_id, card_id, number, questions, author_id) ON v2_quality.revisions TO v2_quality;
GRANT INSERT (tenant_id, interaction_id, scorecard_id, version, reviewer_id, answers, earned, possible)
    ON v2_quality.evaluations TO v2_quality;
GRANT INSERT (tenant_id, reviewer_id, interaction_id) ON v2_quality.evidence_audit TO v2_quality;
GRANT SELECT, INSERT (tenant_id, interaction_id, revision, actor_id, agent_id, action, note, answers)
    ON v2_quality.feedback TO v2_quality;
GRANT SELECT (tenant_id, id, queue_id, revision, assigned_agent_id, external_id) ON v2_routing.interactions TO v2_quality;
GRANT SELECT (tenant_id, interaction_id, revision, event_kind, occurred_at, agent_id) ON v2_routing.outbox TO v2_quality;
GRANT SELECT (tenant_id, id, interaction_id) ON v2_chat.threads TO v2_quality;
GRANT SELECT (tenant_id, thread_id, id, author, body, ordinal, created_at) ON v2_chat.messages TO v2_quality;

-- FOR SHARE requires a row-lock policy even when the owner has forced RLS.
-- No new update can pass these policies' checks.
DROP POLICY IF EXISTS quality_lock ON v2_identity.users;
CREATE POLICY quality_lock ON v2_identity.users FOR UPDATE TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
DROP POLICY IF EXISTS quality_lock ON v2_chat.threads;
CREATE POLICY quality_lock ON v2_chat.threads FOR UPDATE TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);

-- Reauthorize under the same lifecycle fence as the operator and Identity.
-- Only the relevant limits leave the function. No access to session rows,
-- operator configuration or user records is granted to the runtime role.
CREATE OR REPLACE FUNCTION v2_quality.lock_session(t uuid,u uuid,r text,fingerprint bytea)
RETURNS TABLE(note_limit integer,coaching_limit integer)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
BEGIN
    IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
        OR r NOT IN ('agent','quality') OR octet_length(fingerprint) IS DISTINCT FROM 32 THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock_shared(hashtextextended(t::text,963634));
    RETURN QUERY SELECT coalesce((c.limits->>'quality.note_characters')::integer,1000),
                        coalesce((c.limits->>'quality.open_followups_per_agent')::integer,20)
        FROM v2_identity.sessions s
        JOIN v2_identity.tenants org ON org.id=s.tenant_id
        JOIN v2_identity.console_tenants c ON c.tenant_id=s.tenant_id
        JOIN v2_identity.users account ON account.tenant_id=s.tenant_id AND account.id=s.user_id
        WHERE s.tenant_id=t AND s.user_id=u AND s.token_hash=fingerprint AND s.expires_at>clock_timestamp()
          AND org.active AND c.quality AND NOT c.archived AND account.active AND account.role=r
        FOR SHARE OF org,c,account,s;
END;
$$;
REVOKE ALL ON FUNCTION v2_quality.lock_session(uuid,uuid,text,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_quality.lock_session(uuid,uuid,text,bytea) TO v2_quality;

-- Bind the completed interaction to its actual thread. A retention or
-- reassignment operation must serialize with the current review.
CREATE OR REPLACE FUNCTION v2_quality.lock_chat(t uuid,i uuid)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
BEGIN
    IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN RETURN false; END IF;
    PERFORM FROM v2_routing.interactions w
        JOIN v2_routing.outbox d ON d.tenant_id=w.tenant_id AND d.interaction_id=w.id AND d.revision=w.revision
        JOIN v2_chat.threads chat ON chat.tenant_id=w.tenant_id AND chat.interaction_id=w.id
        WHERE w.tenant_id=t AND w.id=i AND w.state='completed' AND w.assigned_agent_id IS NOT NULL
          AND d.event_kind='interaction.completed' AND d.agent_id=w.assigned_agent_id AND w.external_id='chat:'||chat.id::text
        FOR SHARE OF w,d,chat;
    RETURN FOUND;
END;
$$;
REVOKE ALL ON FUNCTION v2_quality.lock_chat(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_quality.lock_chat(uuid,uuid) TO v2_quality;

CREATE OR REPLACE FUNCTION v2_quality.lock_participant(t uuid,u uuid,r text)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
BEGIN
    IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
        OR r NOT IN ('agent','quality') THEN RETURN false; END IF;
    PERFORM FROM v2_identity.users account
        WHERE account.tenant_id=t AND account.id=u AND account.role=r AND account.active FOR SHARE;
    RETURN FOUND;
END;
$$;
REVOKE ALL ON FUNCTION v2_quality.lock_participant(uuid,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_quality.lock_participant(uuid,uuid,text) TO v2_quality;

-- QMG-13. Install the dependency check with the evidence tables, including
-- on a gateway with an older remove_workspace function. Feature suspension
-- must not hide unfinished work. Submitted grades alone never block removal.
DROP POLICY IF EXISTS quality_dependency ON v2_quality.feedback;
CREATE POLICY quality_dependency ON v2_quality.feedback FOR SELECT TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS quality_dependency ON v2_quality.evaluations;
CREATE POLICY quality_dependency ON v2_quality.evaluations FOR SELECT TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE INDEX IF NOT EXISTS feedback_reviewer ON v2_quality.evaluations(tenant_id,reviewer_id,interaction_id);
CREATE OR REPLACE FUNCTION v2_quality.guard_participant() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $guard$
DECLARE
    previous text:=current_setting('app.current_tenant',true);
    disputes bigint;
    coaching bigint;
BEGIN
    IF current_setting('transaction_isolation') IN ('repeatable read','serializable') THEN
        RAISE EXCEPTION 'current quality dependencies required' USING ERRCODE='40001';
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(OLD.tenant_id::text,963634));
    PERFORM set_config('app.current_tenant',OLD.tenant_id::text,true);
    SELECT count(*) FILTER (WHERE f.action='dispute'), count(*) FILTER (WHERE f.action='coach')
      INTO disputes,coaching
      FROM v2_quality.feedback f JOIN v2_quality.evaluations e USING(tenant_id,interaction_id)
     WHERE f.tenant_id=OLD.tenant_id AND OLD.id IN (f.agent_id,e.reviewer_id)
       AND f.action IN ('dispute','coach') AND NOT EXISTS (
           SELECT FROM v2_quality.feedback done WHERE done.tenant_id=f.tenant_id
             AND done.interaction_id=f.interaction_id
             AND (done.action='accept' OR (f.action='dispute' AND done.action IN ('uphold','withdraw'))
                  OR (f.action='coach' AND done.action='finish')));
    PERFORM set_config('app.current_tenant',coalesce(previous,''),true);
    IF disputes+coaching>0 THEN
        RAISE EXCEPTION 'open quality work' USING ERRCODE='P7146', DETAIL=disputes::text||','||coaching::text;
    END IF;
    RETURN NEW;
END;
$guard$;
REVOKE ALL ON FUNCTION v2_quality.guard_participant() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_quality_work ON v2_identity.users;
CREATE TRIGGER guard_quality_work BEFORE UPDATE OF active,role ON v2_identity.users
    FOR EACH ROW WHEN (OLD.active AND OLD.role IN ('agent','quality') AND (NOT NEW.active OR OLD.role<>NEW.role))
    EXECUTE FUNCTION v2_quality.guard_participant();
