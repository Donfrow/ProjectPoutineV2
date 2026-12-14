-- Scratch-only History counts for callback pickups with verified native
-- bridge commitments. The public result contains no actor or call metadata.
DO $roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'qualified callback pickup History requires a disposable qualification database';
    END IF;
    FOREACH role_name IN ARRAY ARRAY['v2_callback_pickup_history_runtime_qa','v2_callback_pickup_history_definer'] LOOP
        login_role := role_name='v2_callback_pickup_history_runtime_qa';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name,CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
              AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
           OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS m JOIN pg_catalog.pg_roles AS r
               ON r.oid IN (m.roleid,m.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected qualified callback pickup History role privileges';
        END IF;
    END LOOP;
END;
$roles$;

GRANT USAGE ON SCHEMA v2_history TO v2_callback_pickup_history_runtime_qa;
GRANT USAGE ON SCHEMA v2_history,v2_identity,v2_operations,v2_routing,v2_voice TO v2_callback_pickup_history_definer;
GRANT SELECT (id,active) ON v2_identity.tenants TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,id,role,active) ON v2_identity.users TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,token_hash,user_id,expires_at) ON v2_identity.sessions TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,supervisor_id,queue_id) ON v2_operations.supervisor_queues TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,id) ON v2_routing.queues TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,id,work_kind,external_id,callback_source_id,voice_source_id) ON v2_routing.interactions
    TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at) ON v2_routing.outbox TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest) ON v2_history.events TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,id,call_id,source_task,callback_task,queue_id,binding,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,state)
    ON v2_voice.callback_reservations TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,binding,queue_id,runtime_id,adapter_boot,switch_core,observation_id,token_digest,issued_at,deadline)
    ON v2_voice.callback_station_claims TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at,bridge_claimed_at,bridge_seq,bridge_at,
    station_terminal_seq,recipient_terminal_seq,final_outcome) ON v2_voice.callback_joined_attempts TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body,stored_at)
    ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_pickup_history_definer;

DO $policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_identity.users'::regclass,'v2_operations.supervisor_queues'::regclass,
        'v2_routing.queues'::regclass,'v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass,
        'v2_history.events'::regclass,'v2_voice.callback_requests'::regclass,'v2_voice.callback_reservations'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,
        'v2_voice.callback_receipt_pilot_inbox'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_pickup_history_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_pickup_history_pilot_read ON %s FOR SELECT TO v2_callback_pickup_history_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
END;
$policies$;

-- The event relay and native witness both use exact UTC RFC3339 microsecond
-- formatting with trailing fractional zeros omitted.
CREATE OR REPLACE FUNCTION v2_history.callback_pickup_history_pilot_time(p_value timestamptz)
RETURNS text LANGUAGE sql IMMUTABLE STRICT SET search_path TO pg_catalog,pg_temp AS $utc$
    SELECT to_char(p_value AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
        coalesce('.' || nullif(rtrim(to_char(p_value AT TIME ZONE 'UTC','US'),'0'),''),'') || 'Z'
$utc$;
REVOKE ALL ON FUNCTION v2_history.callback_pickup_history_pilot_time(timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_history.callback_pickup_history_pilot_time(timestamptz) TO v2_callback_pickup_history_definer;

-- A database without the optional physical History migration still counts
-- legacy receipt-backed pickups through this same reporting entry point.
CREATE OR REPLACE FUNCTION v2_history.callback_pickup_history_pilot_origin(
    p_tenant uuid,p_attempt uuid,p_event uuid,p_revision bigint,p_occurred timestamptz
) RETURNS text LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $origin$
BEGIN
    IF to_regprocedure('v2_history.callback_pickup_history_physical_origin(uuid,uuid,uuid,bigint,timestamptz)') IS NULL THEN
        RETURN 'legacy';
    END IF;
    RETURN v2_history.callback_pickup_history_physical_origin(p_tenant,p_attempt,p_event,p_revision,p_occurred);
END;
$origin$;
REVOKE ALL ON FUNCTION v2_history.callback_pickup_history_pilot_origin(uuid,uuid,uuid,bigint,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_history.callback_pickup_history_pilot_origin(uuid,uuid,uuid,bigint,timestamptz)
    TO v2_callback_pickup_history_definer;

CREATE OR REPLACE FUNCTION v2_history.pilot_count_qualified_callback_pickups(
    p_tenant uuid,p_session_hash bytea,p_queue uuid,p_from timestamptz,p_to timestamptz
)
RETURNS TABLE(outcome text,pickup_visits bigint,logical_callbacks bigint)
LANGUAGE plpgsql SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO ''
AS $count$
BEGIN
    IF SESSION_USER <> 'v2_callback_pickup_history_runtime_qa'
       OR current_setting('transaction_isolation') <> 'read committed'
       OR p_tenant IS NULL OR p_queue IS NULL OR p_session_hash IS NULL OR octet_length(p_session_hash)<>32
       OR p_from IS NULL OR p_to IS NULL OR NOT isfinite(p_from) OR NOT isfinite(p_to)
       OR p_from < timestamptz '0001-01-01 00:00:00+00' OR p_to >= timestamptz '10000-01-01 00:00:00+00'
       OR p_from >= p_to THEN
        RETURN;
    END IF;
    IF p_to-p_from > interval '744 hours' THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);

    RETURN QUERY
    WITH authorized AS MATERIALIZED (
        SELECT q.id
        FROM v2_identity.sessions AS s
        JOIN v2_identity.users AS u ON u.tenant_id=s.tenant_id AND u.id=s.user_id AND u.active
        JOIN v2_identity.tenants AS t ON t.id=s.tenant_id AND t.active
        JOIN v2_routing.queues AS q ON q.tenant_id=s.tenant_id AND q.id=p_queue
        WHERE s.tenant_id=p_tenant AND s.token_hash=p_session_hash AND s.expires_at>statement_timestamp()
          AND (u.role='reporting' OR (u.role='supervisor' AND EXISTS (
              SELECT 1 FROM v2_operations.supervisor_queues AS sq
              WHERE sq.tenant_id=s.tenant_id AND sq.supervisor_id=u.id AND sq.queue_id=q.id
          )))
    ), candidates AS MATERIALIZED (
        SELECT h.event_id,h.interaction_id,h.revision,h.kind,h.occurred_at,h.digest,
               q.id AS request_id,q.binding,q.queue_id,q.source_task,q.call_id
        FROM authorized AS a
        JOIN v2_voice.callback_requests AS q ON q.tenant_id=p_tenant AND q.queue_id=a.id
        JOIN v2_history.events AS h ON h.tenant_id=q.tenant_id AND h.interaction_id=q.callback_task
        WHERE q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
          AND h.kind='interaction.callback_bridged' AND h.occurred_at>=p_from AND h.occurred_at<p_to
        ORDER BY h.occurred_at,h.event_id
        LIMIT 513
    ), cohort_size AS MATERIALIZED (
        SELECT count(*) AS n FROM candidates
    ), bounded AS MATERIALIZED (
        SELECT h.* FROM candidates AS h WHERE (SELECT n FROM cohort_size)<=512
    ), lineage AS MATERIALIZED (
        SELECT h.*,r.attempt_id,r.agent_id,r.state AS reservation_state,c.issued_at,c.deadline,c.observation_id,c.runtime_id,
            c.adapter_boot,c.switch_core,c.token_digest,
            v2_history.callback_pickup_history_pilot_origin(p_tenant,r.attempt_id,h.event_id,h.revision,h.occurred_at) AS origin
        FROM bounded AS h
        JOIN v2_routing.outbox AS o ON o.tenant_id=p_tenant AND o.id=h.event_id AND o.interaction_id=h.interaction_id
            AND o.revision=h.revision AND o.event_kind=h.kind AND o.occurred_at=h.occurred_at
        JOIN v2_routing.interactions AS i ON i.tenant_id=p_tenant AND i.id=h.interaction_id
            AND i.work_kind='callback' AND i.callback_source_id=h.source_task AND i.external_id='callback:'||h.request_id::text
        JOIN v2_routing.interactions AS source ON source.tenant_id=p_tenant AND source.id=h.source_task
            AND source.work_kind='standard' AND source.voice_source_id IS NULL AND source.external_id='voice:'||h.call_id::text
        JOIN v2_voice.callback_reservations AS r ON r.tenant_id=p_tenant AND r.interaction_id=h.interaction_id
            AND r.queue_id=h.queue_id AND r.binding=h.binding AND r.agent_id=o.agent_id
            AND r.offer_revision=CASE WHEN h.revision>2 THEN h.revision-2 END AND r.state IN ('connected','completed','manual_deferred')
        JOIN v2_voice.callback_station_claims AS c ON c.tenant_id=r.tenant_id AND c.attempt_id=r.attempt_id
            AND c.queue_id=r.queue_id AND c.binding=r.binding
        WHERE sha256(convert_to(regexp_replace(json_build_object(
                  'version',1,'eventId',h.event_id,'tenantId',p_tenant,'interactionId',h.interaction_id,
                  'revision',h.revision,'kind',h.kind,'occurredAt',v2_history.callback_pickup_history_pilot_time(h.occurred_at)
              )::text,'[[:space:]]','','g'),'UTF8'))=h.digest
    ), qualified AS (
        SELECT h.source_task FROM lineage AS h WHERE h.origin='qualified'
        UNION ALL
        SELECT h.source_task FROM lineage AS h
        JOIN v2_voice.callback_joined_attempts AS j ON j.tenant_id=p_tenant AND j.attempt_id=h.attempt_id
            AND j.bridge_at=h.occurred_at AND j.bridge_seq>j.park_seq AND j.park_seq>0
            AND j.bridge_at>=j.bridge_claimed_at AND j.bridge_claimed_at>=j.claimed_at
            AND j.claimed_at>=j.park_at AND j.park_at>=h.issued_at AND j.bridge_at<h.deadline
            AND j.station_leg<>j.recipient_leg AND j.final_outcome IS DISTINCT FROM 'no-bridge'
            AND (j.station_terminal_seq IS NULL OR j.station_terminal_seq>j.bridge_seq)
            AND (j.recipient_terminal_seq IS NULL OR j.recipient_terminal_seq>j.bridge_seq)
        JOIN v2_voice.callback_receipt_pilot_inbox AS b ON b.tenant_id=p_tenant AND b.attempt_id=h.attempt_id
            AND b.switch_core=h.switch_core AND b.sequence=j.bridge_seq AND b.kind='bridge'
            AND b.stored_at>=j.bridge_at AND b.stored_at<=statement_timestamp()
        WHERE h.origin='legacy'
          AND octet_length(b.canonical_body) BETWEEN 1 AND 2048 AND sha256(b.canonical_body)=b.digest
          AND convert_to(regexp_replace(json_build_object(
              'scope',json_build_object(
                  'tenant',p_tenant,'binding',h.binding,'observation',h.observation_id,'runtime',h.runtime_id,
                  'adapterBoot',h.adapter_boot,'switchCore',h.switch_core,'attempt',h.attempt_id,
                  'station',j.station_leg,'recipient',j.recipient_leg,'tokenDigest',encode(h.token_digest,'hex'),
                  'deadline',v2_history.callback_pickup_history_pilot_time(h.deadline),
                  'parkAt',v2_history.callback_pickup_history_pilot_time(j.park_at),'parkSequence',j.park_seq
              ),
              'kind','bridge','leg',j.station_leg,'peer',j.recipient_leg,'sequence',j.bridge_seq,
              'at',v2_history.callback_pickup_history_pilot_time(j.bridge_at)
          )::text,'[[:space:]]','','g'),'UTF8')=b.canonical_body
          AND (h.reservation_state<>'manual_deferred' OR (j.final_outcome='bridged' AND j.station_terminal_seq IS NOT NULL
               AND j.recipient_terminal_seq IS NOT NULL AND EXISTS (
                   SELECT 1 FROM v2_routing.outbox AS wrap
                   JOIN v2_routing.outbox AS pause ON pause.tenant_id=wrap.tenant_id AND pause.interaction_id=wrap.interaction_id
                       AND pause.revision>wrap.revision AND pause.revision-wrap.revision=1
                       AND pause.event_kind='interaction.callback_deferred' AND pause.agent_id=h.agent_id AND pause.occurred_at>=wrap.occurred_at
                   WHERE wrap.tenant_id=p_tenant AND wrap.interaction_id=h.interaction_id AND wrap.revision>h.revision
                     AND wrap.revision-h.revision=1 AND wrap.event_kind='interaction.callback_wrap_up'
                     AND wrap.agent_id=h.agent_id AND wrap.occurred_at>=h.occurred_at
               )))
          AND NOT EXISTS (
              SELECT 1 FROM v2_voice.callback_receipt_pilot_inbox AS terminal
              WHERE terminal.tenant_id=p_tenant AND terminal.attempt_id=h.attempt_id
                AND (terminal.kind='recipient_no_answer' OR (terminal.kind IN ('station_terminal','recipient_terminal')
                     AND (terminal.switch_core<>h.switch_core OR terminal.sequence<=j.bridge_seq
                          OR sha256(terminal.canonical_body)<>terminal.digest
                          OR (terminal.kind='station_terminal' AND j.station_terminal_seq IS NOT NULL
                              AND terminal.sequence<>j.station_terminal_seq)
                          OR (terminal.kind='recipient_terminal' AND j.recipient_terminal_seq IS NOT NULL
                              AND terminal.sequence<>j.recipient_terminal_seq))))
          )
    ), counts AS (
        SELECT count(*) AS visits,count(DISTINCT source_task) AS callbacks FROM qualified
    )
    SELECT CASE WHEN cohort_size.n>512 THEN 'overflow' ELSE 'ok' END,
           CASE WHEN cohort_size.n<=512 THEN counts.visits END,
           CASE WHEN cohort_size.n<=512 THEN counts.callbacks END
    FROM authorized CROSS JOIN cohort_size CROSS JOIN counts;
END;
$count$;

GRANT CREATE ON SCHEMA v2_history TO v2_callback_pickup_history_definer;
ALTER FUNCTION v2_history.pilot_count_qualified_callback_pickups(uuid,bytea,uuid,timestamptz,timestamptz)
    OWNER TO v2_callback_pickup_history_definer;
REVOKE CREATE ON SCHEMA v2_history FROM v2_callback_pickup_history_definer;
REVOKE ALL ON FUNCTION v2_history.pilot_count_qualified_callback_pickups(uuid,bytea,uuid,timestamptz,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_history.pilot_count_qualified_callback_pickups(uuid,bytea,uuid,timestamptz,timestamptz)
    TO v2_callback_pickup_history_runtime_qa;
