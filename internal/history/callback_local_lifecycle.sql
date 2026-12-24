-- Installed local V2, after 3.33. Apply in one transaction with the physical evidence helpers.
DO $roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() NOT IN ('poutine_v2','ppv2_334_qa') THEN
        RAISE EXCEPTION 'callback lifecycle History requires the local V2 database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_lifecycle_reader','v2_callback_lifecycle_definer'] LOOP
        login_role := role_name='v2_callback_lifecycle_reader';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
              AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
           OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
               ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback lifecycle History role privileges';
        END IF;
    END LOOP;
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO v2_callback_lifecycle_reader',current_database());
END;
$roles$;

GRANT USAGE ON SCHEMA v2_history TO v2_callback_lifecycle_reader;
GRANT USAGE ON SCHEMA v2_history,v2_identity,v2_operations,v2_routing,v2_voice TO v2_callback_lifecycle_definer;
GRANT SELECT (id,active) ON v2_identity.tenants TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,id,role,active) ON v2_identity.users TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,token_hash,user_id,expires_at) ON v2_identity.sessions TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,supervisor_id,queue_id) ON v2_operations.supervisor_queues TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,id) ON v2_routing.queues TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,id,work_kind,external_id,callback_source_id,voice_source_id) ON v2_routing.interactions
    TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest) ON v2_history.events TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,id,call_id,source_task,callback_task,queue_id,binding,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,state)
    ON v2_voice.callback_reservations TO v2_callback_lifecycle_definer;
GRANT SELECT (name) ON v2_routing.queues TO v2_callback_lifecycle_definer;
GRANT SELECT (queue_id,state,revision,assigned_agent_id,offer_expires_at,enqueued_at)
    ON v2_routing.interactions TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label)
    ON v2_routing.completion_receipts TO v2_callback_lifecycle_definer;
GRANT SELECT ON v2_voice.callback_local_deferral_episodes,v2_voice.callback_local_deferral_due,
    v2_voice.callback_local_deferral_transitions TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,agent_id,request_id,wrap_revision)
    ON v2_voice.callback_local_manual_deferral_receipts TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,agent_id,original_enqueued_at,customer_attempt_count,interaction_state,revision,due_at,occurred_at)
    ON v2_voice.callback_local_no_answer_outcomes TO v2_callback_lifecycle_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,agent_id,original_enqueued_at,platform_fault_count,interaction_state,revision,due_at,occurred_at,request_id)
    ON v2_voice.callback_local_preflight_faults TO v2_callback_lifecycle_definer;

DO $policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_identity.users'::regclass,'v2_operations.supervisor_queues'::regclass,
        'v2_routing.queues'::regclass,'v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass,
        'v2_history.events'::regclass,'v2_voice.callback_requests'::regclass,'v2_voice.callback_reservations'::regclass,
        'v2_routing.completion_receipts'::regclass,'v2_voice.callback_local_deferral_episodes'::regclass,
        'v2_voice.callback_local_deferral_due'::regclass,'v2_voice.callback_local_deferral_transitions'::regclass,
        'v2_voice.callback_local_manual_deferral_receipts'::regclass,'v2_voice.callback_local_no_answer_outcomes'::regclass,
        'v2_voice.callback_local_preflight_faults'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_lifecycle_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_lifecycle_read ON %s FOR SELECT TO v2_callback_lifecycle_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
END;
$policies$;

-- The event relay and native witness both use exact UTC RFC3339 microsecond
-- formatting with trailing fractional zeros omitted.
CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_time(p_value timestamptz)
RETURNS text LANGUAGE sql IMMUTABLE STRICT SET search_path TO pg_catalog,pg_temp AS $utc$
    SELECT to_char(p_value AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
        coalesce('.' || nullif(rtrim(to_char(p_value AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z'
$utc$;
CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_staff(p_tenant uuid,p_session_hash bytea)
RETURNS TABLE(user_id uuid,staff_role text)
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $staff$
    SELECT u.id,u.role
    FROM v2_identity.sessions AS s
    JOIN v2_identity.users AS u ON (u.tenant_id,u.id)=(s.tenant_id,s.user_id)
    JOIN v2_identity.tenants AS t ON t.id=s.tenant_id
    WHERE s.tenant_id=p_tenant AND s.token_hash=p_session_hash AND s.expires_at>statement_timestamp()
      AND u.active AND t.active AND u.role IN ('reporting','supervisor')
$staff$;

CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_queue_visible(p_tenant uuid,p_queue uuid,p_user uuid,p_role text)
RETURNS boolean LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $queue$
    SELECT p_role='reporting' OR (p_role='supervisor' AND EXISTS (
        SELECT FROM v2_operations.supervisor_queues AS q WHERE (q.tenant_id,q.supervisor_id,q.queue_id)=(p_tenant,p_user,p_queue)))
$queue$;

CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_history_exact(p_tenant uuid,p_event uuid,p_interaction uuid,
    p_revision bigint,p_kind text,p_at timestamptz) RETURNS boolean
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $exact$
    SELECT EXISTS (SELECT FROM v2_history.events AS h WHERE (h.tenant_id,h.event_id,h.interaction_id,h.revision,h.kind,h.occurred_at)
        =(p_tenant,p_event,p_interaction,p_revision,p_kind,p_at)
        AND h.digest=sha256(convert_to(regexp_replace(json_build_object(
            'version',1,'eventId',p_event,'tenantId',p_tenant,'interactionId',p_interaction,
            'revision',p_revision,'kind',p_kind,'occurredAt',v2_history.callback_lifecycle_time(p_at)
        )::text,'[[:space:]]','','g'),'UTF8')))
$exact$;

-- The typed source is the historical authority. A later resume, configuration
-- edit, or new reservation does not erase an earlier committed deferral.
CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_deferral(p_tenant uuid,p_interaction uuid,p_revision bigint,
    p_source uuid,p_queue uuid,p_binding uuid,p_enqueued timestamptz)
RETURNS TABLE(agent_id uuid,kind text,deferred_at timestamptz,due_at timestamptz,scheduled_seconds integer)
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $deferred$
    SELECT e.agent_id,CASE WHEN e.source_kind='platform_fault' THEN 'interaction.callback_platform_fault_deferred'
        ELSE 'interaction.callback_deferred' END,e.occurred_at,e.due_at,e.scheduled_seconds
    FROM v2_voice.callback_local_deferral_episodes AS e
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.binding,r.agent_id)
        =(e.tenant_id,e.attempt_id,e.interaction_id,e.queue_id,e.binding,e.agent_id)
    WHERE (e.tenant_id,e.interaction_id,e.deferred_revision,e.source_task,e.queue_id,e.binding,e.original_enqueued_at)
        =(p_tenant,p_interaction,p_revision,p_source,p_queue,p_binding,p_enqueued)
      AND r.offer_revision=p_revision-CASE WHEN e.source_kind='manual' THEN 4 ELSE 2 END
      AND r.state=e.source_kind||'_deferred'
      AND CASE e.source_kind
        WHEN 'manual' THEN EXISTS (
            SELECT FROM v2_voice.callback_local_manual_deferral_receipts AS m
            WHERE (m.tenant_id,m.attempt_id,m.interaction_id,m.agent_id,m.request_id,m.wrap_revision)
                =(p_tenant,e.attempt_id,p_interaction,e.agent_id,e.source_key,p_revision-1))
        WHEN 'no_answer' THEN e.source_key=e.attempt_id AND EXISTS (
            SELECT FROM v2_voice.callback_local_no_answer_outcomes AS n
            WHERE (n.tenant_id,n.attempt_id,n.interaction_id,n.agent_id,n.original_enqueued_at,n.customer_attempt_count,
                n.interaction_state,n.revision,n.due_at,n.occurred_at)
                =(p_tenant,e.attempt_id,p_interaction,e.agent_id,p_enqueued,e.attempt_count,'callback_deferred',p_revision,e.due_at,e.occurred_at))
        WHEN 'platform_fault' THEN EXISTS (
            SELECT FROM v2_voice.callback_local_preflight_faults AS f
            WHERE (f.tenant_id,f.attempt_id,f.interaction_id,f.agent_id,f.original_enqueued_at,f.platform_fault_count,
                f.interaction_state,f.revision,f.due_at,f.occurred_at,f.request_id)
                =(p_tenant,e.attempt_id,p_interaction,e.agent_id,p_enqueued,e.attempt_count,'callback_deferred',p_revision,e.due_at,e.occurred_at,e.source_key))
        ELSE false END
$deferred$;

CREATE OR REPLACE FUNCTION v2_history.list_callback_lifecycle_queues(p_tenant uuid,p_session_hash bytea)
RETURNS TABLE(outcome text,queue_id uuid,queue_name text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO '' AS $list$
BEGIN
    IF SESSION_USER<>'v2_callback_lifecycle_reader' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS NULL OR octet_length(p_session_hash) IS DISTINCT FROM 32 THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    RETURN QUERY WITH staff AS MATERIALIZED (
        SELECT s.* FROM v2_history.callback_lifecycle_staff(p_tenant,p_session_hash) AS s
    ), queue_options AS MATERIALIZED (
        SELECT q.id,q.name FROM v2_routing.queues AS q CROSS JOIN staff AS s
        WHERE q.tenant_id=p_tenant AND v2_history.callback_lifecycle_queue_visible(p_tenant,q.id,s.user_id,s.staff_role)
        ORDER BY lower(q.name),q.id LIMIT 513
    ), size AS (
        SELECT count(*) AS n FROM queue_options
    )
    SELECT CASE WHEN size.n>512 THEN 'overflow' ELSE 'ok' END,q.id,q.name
    FROM staff CROSS JOIN size LEFT JOIN queue_options AS q ON size.n<=512
    ORDER BY lower(q.name),q.id;
END;
$list$;

CREATE OR REPLACE FUNCTION v2_history.count_callback_lifecycle(
    p_tenant uuid,p_session_hash bytea,p_queue uuid,p_from timestamptz,p_to timestamptz
) RETURNS TABLE(outcome text,as_of timestamptz,queue_name text,waiting bigint,deferred bigint,deferred_in_period bigint,
    resumed_in_period bigint,physical_pickups bigint,legacy_pickups bigint,completed_in_period bigint,distinct_sources bigint)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO '' SET work_mem TO '2MB' SET jit TO off SET join_collapse_limit TO 1 SET from_collapse_limit TO 1 AS $count$
BEGIN
    IF SESSION_USER<>'v2_callback_lifecycle_reader' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS NULL OR p_queue IS NULL OR octet_length(p_session_hash) IS DISTINCT FROM 32
       OR p_from IS NULL OR p_to IS NULL OR NOT isfinite(p_from) OR NOT isfinite(p_to)
       OR p_from<timestamptz '0001-01-01 00:00:00+00' OR p_to>=timestamptz '10000-01-01 00:00:00+00'
       OR p_from>=p_to THEN RETURN; END IF;
    IF p_to-p_from>interval '744 hours' THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);

    RETURN QUERY WITH authorized AS MATERIALIZED (
        SELECT q.id,q.name FROM v2_routing.queues AS q
        CROSS JOIN v2_history.callback_lifecycle_staff(p_tenant,p_session_hash) AS s
        WHERE (q.tenant_id,q.id)=(p_tenant,p_queue)
          AND v2_history.callback_lifecycle_queue_visible(p_tenant,q.id,s.user_id,s.staff_role)
    ), current_candidates AS MATERIALIZED (
        SELECT q.callback_task,q.source_task,q.id AS request_id,q.binding,q.call_id,i.state,i.revision,i.queue_id,
            i.enqueued_at,i.assigned_agent_id,i.offer_expires_at,i.work_kind,i.callback_source_id,i.external_id
        FROM authorized AS a JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.queue_id)=(p_tenant,a.id)
        JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id)=(q.tenant_id,q.callback_task)
        WHERE q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
          AND i.state IN ('callback_waiting','callback_deferred')
        ORDER BY i.enqueued_at,q.source_task,i.id LIMIT 513
    ), period_candidates AS MATERIALIZED (
        SELECT h.event_id,h.interaction_id,h.revision,h.kind,h.occurred_at,q.id AS request_id,q.binding,q.source_task,q.call_id
        FROM authorized AS a JOIN v2_voice.callback_requests AS q ON (q.tenant_id,q.queue_id)=(p_tenant,a.id)
        JOIN v2_history.events AS h ON (h.tenant_id,h.interaction_id)=(q.tenant_id,q.callback_task)
        WHERE q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
          AND h.kind IN ('interaction.callback_deferred','interaction.callback_platform_fault_deferred','interaction.callback_resumed',
              'interaction.callback_bridged','interaction.callback_completed')
          AND h.occurred_at>=p_from AND h.occurred_at<p_to AND h.occurred_at<=statement_timestamp()
        ORDER BY h.occurred_at,h.event_id LIMIT (SELECT 513-count(*) FROM current_candidates)
    ), cohort AS MATERIALIZED (
        SELECT (SELECT count(*) FROM current_candidates)+(SELECT count(*) FROM period_candidates)>512 AS too_many
    ), current_lineage AS MATERIALIZED (
        SELECT x.* FROM current_candidates AS x
        JOIN v2_routing.interactions AS src ON (src.tenant_id,src.id,src.queue_id)=(p_tenant,x.source_task,p_queue)
        WHERE NOT (SELECT too_many FROM cohort) AND x.queue_id=p_queue AND x.work_kind='callback'
          AND x.callback_source_id=x.source_task AND x.external_id='callback:'||x.request_id::text
          AND x.assigned_agent_id IS NULL AND x.offer_expires_at IS NULL
          AND src.work_kind='standard' AND src.state='callback_converted' AND src.voice_source_id IS NULL
          AND src.external_id='voice:'||x.call_id::text AND src.enqueued_at=x.enqueued_at AND isfinite(x.enqueued_at)
          AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations AS r
              WHERE (r.tenant_id,r.interaction_id)=(p_tenant,x.callback_task) AND r.state IN ('reserved','connected'))
    ), live_totals AS (
        SELECT count(*) FILTER (WHERE x.state='callback_waiting' AND NOT EXISTS (
            SELECT FROM v2_voice.callback_local_deferral_due AS d WHERE (d.tenant_id,d.interaction_id)=(p_tenant,x.callback_task))) AS waiting_count,
          count(*) FILTER (WHERE x.state='callback_deferred' AND EXISTS (
            SELECT FROM v2_voice.callback_local_deferral_due AS d
            CROSS JOIN LATERAL v2_history.callback_lifecycle_deferral(p_tenant,x.callback_task,d.revision,
                x.source_task,p_queue,x.binding,x.enqueued_at) AS f
            JOIN v2_routing.outbox AS o ON (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(p_tenant,x.callback_task,d.revision,f.kind,f.agent_id,f.deferred_at)
            WHERE (d.tenant_id,d.interaction_id,d.revision,d.due_at)=(p_tenant,x.callback_task,x.revision,f.due_at)
              AND f.deferred_at<=statement_timestamp()
              AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_transitions AS t
                  WHERE (t.tenant_id,t.interaction_id,t.deferred_revision)=(p_tenant,x.callback_task,d.revision))
          )) AS deferred_count
        FROM current_lineage AS x
    ), event_lineage AS MATERIALIZED (
        SELECT h.*,o.agent_id,src.enqueued_at AS original_enqueued_at
        FROM period_candidates AS h
        JOIN v2_routing.outbox AS o ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)
            =(p_tenant,h.event_id,h.interaction_id,h.revision,h.kind,h.occurred_at)
        JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id)=(p_tenant,h.interaction_id)
        JOIN v2_routing.interactions AS src ON (src.tenant_id,src.id,src.queue_id)=(p_tenant,h.source_task,p_queue)
        WHERE NOT (SELECT too_many FROM cohort) AND i.work_kind='callback' AND i.callback_source_id=h.source_task
          AND i.external_id='callback:'||h.request_id::text AND src.work_kind='standard' AND src.state='callback_converted'
          AND src.voice_source_id IS NULL AND src.external_id='voice:'||h.call_id::text AND isfinite(src.enqueued_at)
          AND v2_history.callback_lifecycle_history_exact(p_tenant,h.event_id,h.interaction_id,h.revision,h.kind,h.occurred_at)
    ), verified_period AS MATERIALIZED (
        SELECT h.source_task,CASE
            WHEN h.kind='interaction.callback_bridged' AND EXISTS (
                SELECT 1
                FROM v2_voice.callback_reservations AS r
                WHERE (r.tenant_id,r.interaction_id,r.queue_id,r.binding,r.agent_id,r.offer_revision)
                    =(p_tenant,h.interaction_id,p_queue,h.binding,h.agent_id,h.revision-2)
                  AND v2_history.callback_lifecycle_pickup(p_tenant,r.attempt_id,h.event_id,h.revision,h.occurred_at)
            ) THEN 'qualified'
            WHEN h.kind IN ('interaction.callback_deferred','interaction.callback_platform_fault_deferred') AND EXISTS (
                SELECT FROM v2_history.callback_lifecycle_deferral(p_tenant,h.interaction_id,h.revision,
                    h.source_task,p_queue,h.binding,h.original_enqueued_at) AS f
                WHERE (f.kind,f.deferred_at,f.agent_id)=(h.kind,h.occurred_at,h.agent_id)
            ) THEN 'deferred'
            WHEN h.kind='interaction.callback_resumed' AND h.agent_id IS NULL AND EXISTS (
                SELECT FROM v2_voice.callback_local_deferral_transitions AS t
                CROSS JOIN LATERAL v2_history.callback_lifecycle_deferral(p_tenant,h.interaction_id,t.deferred_revision,
                    h.source_task,p_queue,h.binding,h.original_enqueued_at) AS f
                JOIN v2_routing.outbox AS d ON (d.tenant_id,d.interaction_id,d.agent_id,d.revision,d.event_kind,d.occurred_at)
                    =(p_tenant,h.interaction_id,f.agent_id,t.deferred_revision,f.kind,f.deferred_at)
                WHERE (t.tenant_id,t.interaction_id,t.deferred_revision,t.occurred_at,t.action,t.due_at,t.scheduled_seconds)
                    =(p_tenant,h.interaction_id,h.revision-1,h.occurred_at,'resume',f.due_at,f.scheduled_seconds)
                  AND t.occurred_at>=f.due_at
                  AND v2_history.callback_lifecycle_history_exact(p_tenant,d.id,h.interaction_id,d.revision,d.event_kind,d.occurred_at)
            ) THEN 'resumed'
            WHEN h.kind='interaction.callback_completed' AND EXISTS (
                SELECT FROM v2_voice.callback_reservations AS r
                WHERE (r.tenant_id,r.interaction_id,r.queue_id,r.binding,r.agent_id,r.offer_revision)
                    =(p_tenant,h.interaction_id,p_queue,h.binding,h.agent_id,h.revision-4)
                  AND v2_history.callback_lifecycle_completed(p_tenant,r.attempt_id,h.interaction_id,h.agent_id,h.revision,h.occurred_at)
            ) THEN 'completed'
        END AS classification FROM event_lineage AS h
    ), period_totals AS (
        SELECT count(*) FILTER (WHERE v.classification='deferred') AS deferred_count,
            count(*) FILTER (WHERE v.classification='resumed') AS resumed_count,
            count(*) FILTER (WHERE v.classification='qualified') AS physical_count,
            count(DISTINCT v.source_task) FILTER (WHERE v.classification IS NOT NULL) AS source_count,
            count(*) FILTER (WHERE v.classification='completed') AS completed_count
        FROM verified_period AS v
    )
    SELECT CASE WHEN cohort.too_many THEN 'overflow' ELSE 'ok' END,
        CASE WHEN NOT cohort.too_many THEN statement_timestamp() END,CASE WHEN NOT cohort.too_many THEN a.name END,
        CASE WHEN NOT cohort.too_many THEN live.waiting_count END,CASE WHEN NOT cohort.too_many THEN live.deferred_count END,
        CASE WHEN NOT cohort.too_many THEN period.deferred_count END,CASE WHEN NOT cohort.too_many THEN period.resumed_count END,
        CASE WHEN NOT cohort.too_many THEN period.physical_count END,CASE WHEN NOT cohort.too_many THEN 0::bigint END,
        CASE WHEN NOT cohort.too_many THEN period.completed_count END,
        CASE WHEN NOT cohort.too_many THEN period.source_count END
    FROM authorized AS a CROSS JOIN cohort CROSS JOIN live_totals AS live CROSS JOIN period_totals AS period;
END;
$count$;

GRANT CREATE ON SCHEMA v2_history TO v2_callback_lifecycle_definer;
DO $functions$
DECLARE
    fn regprocedure;
BEGIN
    FOREACH fn IN ARRAY ARRAY[
        'v2_history.callback_lifecycle_staff(uuid,bytea)'::regprocedure,
        'v2_history.callback_lifecycle_queue_visible(uuid,uuid,uuid,text)'::regprocedure,
        'v2_history.callback_lifecycle_history_exact(uuid,uuid,uuid,bigint,text,timestamptz)'::regprocedure,
        'v2_history.callback_lifecycle_deferral(uuid,uuid,bigint,uuid,uuid,uuid,timestamptz)'::regprocedure,
        'v2_history.callback_lifecycle_time(timestamptz)'::regprocedure,
        'v2_history.list_callback_lifecycle_queues(uuid,bytea)'::regprocedure,
        'v2_history.count_callback_lifecycle(uuid,bytea,uuid,timestamptz,timestamptz)'::regprocedure] LOOP
        EXECUTE format('ALTER FUNCTION %s OWNER TO v2_callback_lifecycle_definer',fn);
        EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC,v2_callback_lifecycle_reader',fn);
    END LOOP;
END;
$functions$;
REVOKE CREATE ON SCHEMA v2_history FROM v2_callback_lifecycle_definer;
GRANT EXECUTE ON FUNCTION v2_history.list_callback_lifecycle_queues(uuid,bytea),
    v2_history.count_callback_lifecycle(uuid,bytea,uuid,timestamptz,timestamptz) TO v2_callback_lifecycle_reader;
