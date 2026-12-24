-- Run with psql -X -v ON_ERROR_STOP=1 as the local bootstrap owner.
-- No password or bearer token is issued. QA identities never become visible
-- outside this connection. Exercise both entry points as the actual reader.
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL statement_timeout = '15s';
SET LOCAL lock_timeout = '1s';
SET LOCAL work_mem = '2MB';
SET LOCAL jit = off;
SET LOCAL join_collapse_limit = 1;
SET LOCAL from_collapse_limit = 1;
DO $guard$
BEGIN
    IF current_database()<>'poutine_v2' OR session_user<>'v2_bootstrap' THEN
        RAISE EXCEPTION 'requires V2 installed local owner';
    END IF;
    IF (SELECT count(*) FROM pg_roles r WHERE rolname IN ('v2_callback_lifecycle_reader','v2_callback_lifecycle_definer')
        AND rolcanlogin=(rolname='v2_callback_lifecycle_reader')
        AND NOT (rolsuper OR rolbypassrls OR rolcreatedb OR rolcreaterole OR rolreplication OR rolinherit)
        AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid)))<>2 THEN
        RAISE EXCEPTION 'unexpected lifecycle role or membership';
    END IF;
END;
$guard$;

CREATE TEMP TABLE installed_334 ON COMMIT DROP AS
WITH origins AS (
    (SELECT DISTINCT ON (source_kind) source_kind,tenant_id,queue_id,occurred_at
    FROM v2_voice.callback_local_deferral_episodes
    WHERE source_kind IN ('manual','platform_fault','no_answer')
    ORDER BY source_kind,occurred_at DESC)
    UNION ALL
    SELECT 'completed',q.tenant_id,q.queue_id,o.occurred_at
    FROM v2_voice.callback_requests q
    JOIN v2_routing.outbox o ON (o.tenant_id,o.interaction_id)=(q.tenant_id,q.callback_task)
    WHERE q.callback_task='8ac4d576-63b8-421d-8e58-64f0e66bbfa4' AND o.event_kind='interaction.callback_completed'
)
SELECT origins.*,staff_role,gen_random_uuid() AS actor,sha256(uuid_send(gen_random_uuid())) AS session_hash
FROM origins CROSS JOIN (VALUES ('reporting'),('supervisor')) roles(staff_role);
ALTER TABLE installed_334 ADD PRIMARY KEY(source_kind,staff_role);
GRANT SELECT ON pg_temp.installed_334 TO v2_callback_lifecycle_reader;
INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
SELECT tenant_id,actor,actor::text||'@callback.invalid','Rollback check',staff_role,
    uuid_send(gen_random_uuid()),sha256(uuid_send(gen_random_uuid()))
FROM pg_temp.installed_334;
INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
SELECT tenant_id,actor,session_hash,statement_timestamp()+interval '2 minutes' FROM pg_temp.installed_334;
INSERT INTO v2_operations.supervisor_queues(tenant_id,supervisor_id,queue_id)
SELECT tenant_id,actor,queue_id FROM pg_temp.installed_334 WHERE staff_role='supervisor';

SET LOCAL SESSION AUTHORIZATION v2_callback_lifecycle_reader;
DO $check$
DECLARE
    x record;
    got record;
    foreign_scope record;
    retry integer;
BEGIN
    IF (SELECT count(*) FROM pg_temp.installed_334)<>8 THEN RAISE EXCEPTION 'missing installed cohort'; END IF;
    IF EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
        WHERE left(n.nspname,3)='v2_' AND c.relkind IN ('r','p','v','m','f')
        AND (has_any_column_privilege(c.oid,'SELECT,INSERT,UPDATE,REFERENCES')
            OR has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER')))
        OR EXISTS (SELECT FROM pg_proc p WHERE p.pronamespace='v2_history'::regnamespace
           AND p.proname LIKE 'callback_lifecycle_%' AND has_function_privilege(p.oid,'EXECUTE')) THEN
        RAISE EXCEPTION 'reader privileges exceed the two lifecycle entry points';
    END IF;
    FOR x IN SELECT * FROM pg_temp.installed_334 LOOP
        SELECT * INTO STRICT foreign_scope FROM pg_temp.installed_334 WHERE tenant_id<>x.tenant_id LIMIT 1;
        IF NOT EXISTS (SELECT FROM v2_history.list_callback_lifecycle_queues(x.tenant_id,x.session_hash)
                       WHERE outcome='ok' AND queue_id=x.queue_id)
           OR EXISTS (SELECT FROM v2_history.list_callback_lifecycle_queues(foreign_scope.tenant_id,x.session_hash))
           OR EXISTS (SELECT FROM v2_history.count_callback_lifecycle(x.tenant_id,x.session_hash,foreign_scope.queue_id,
                       x.occurred_at,x.occurred_at+interval '1 hour')) THEN
            RAISE EXCEPTION 'scope check failed for % %',x.staff_role,x.source_kind;
        END IF;
        SELECT * INTO STRICT got FROM v2_history.count_callback_lifecycle(x.tenant_id,x.session_hash,x.queue_id,
            x.occurred_at-interval '1 hour',x.occurred_at+interval '1 hour');
        retry := (x.source_kind<>'completed')::integer;
        IF (got.outcome,got.waiting,got.deferred,got.deferred_in_period,got.resumed_in_period,
            got.physical_pickups,got.completed_in_period,got.distinct_sources)
            IS DISTINCT FROM ('ok'::text,retry,0,retry,retry,(x.source_kind IN ('manual','completed'))::integer,1-retry,1)
            THEN RAISE EXCEPTION 'unexpected installed totals for % %',x.staff_role,x.source_kind;
        END IF;
        IF x.source_kind='completed' THEN
            SELECT * INTO STRICT got FROM v2_history.count_callback_lifecycle(x.tenant_id,x.session_hash,x.queue_id,
                x.occurred_at,x.occurred_at+interval '1 hour');
            IF (got.outcome,got.physical_pickups,got.completed_in_period,got.distinct_sources)
                IS DISTINCT FROM ('ok'::text,0,1,1) THEN RAISE EXCEPTION 'completion window mismatch'; END IF;
        END IF;
    END LOOP;
END;
$check$;

SET LOCAL SESSION AUTHORIZATION DEFAULT;
DELETE FROM v2_operations.supervisor_queues q USING pg_temp.installed_334 x
WHERE x.staff_role='supervisor' AND (q.tenant_id,q.supervisor_id,q.queue_id)=(x.tenant_id,x.actor,x.queue_id);
UPDATE v2_identity.sessions s SET expires_at=statement_timestamp() FROM pg_temp.installed_334 x
WHERE x.staff_role='reporting' AND (s.tenant_id,s.user_id,s.token_hash)=(x.tenant_id,x.actor,x.session_hash);
SET LOCAL SESSION AUTHORIZATION v2_callback_lifecycle_reader;
DO $denied$
DECLARE x record;
BEGIN
    FOR x IN SELECT * FROM pg_temp.installed_334 LOOP
        IF EXISTS (SELECT FROM v2_history.list_callback_lifecycle_queues(x.tenant_id,x.session_hash)
                   WHERE queue_id=x.queue_id)
           OR EXISTS (SELECT FROM v2_history.count_callback_lifecycle(x.tenant_id,x.session_hash,x.queue_id,
                   x.occurred_at,x.occurred_at+interval '1 hour')) THEN
            RAISE EXCEPTION 'revoked grant or expired session retained access';
        END IF;
    END LOOP;
END;
$denied$;
SELECT 'Installed 3.34 passed for both roles, four cohorts, completion window, foreign scope, revocation and expiry' AS result;
ROLLBACK;
