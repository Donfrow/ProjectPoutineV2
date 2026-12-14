-- Disposable callback lifecycle summaries. Install after qualified History and 3.33 core deferral.
DO $installation$
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback lifecycle History requires a disposable qualification database';
    END IF;
END;
$installation$;

GRANT SELECT (name) ON v2_routing.queues TO v2_callback_pickup_history_definer;
GRANT SELECT (queue_id,state,revision,assigned_agent_id,offer_expires_at,enqueued_at)
    ON v2_routing.interactions TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label)
    ON v2_routing.completion_receipts TO v2_callback_pickup_history_definer;
GRANT SELECT (settled_at,settlement_kind,station_leg,evidence_at) ON v2_voice.callback_station_claims TO v2_callback_pickup_history_definer;
GRANT SELECT (station_terminal_at,recipient_terminal_at,finalized_at) ON v2_voice.callback_joined_attempts TO v2_callback_pickup_history_definer;
GRANT SELECT ON v2_voice.callback_deferral_pilot_sources,v2_voice.callback_deferral_pilot_outstanding,
    v2_voice.callback_deferral_pilot_transitions TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,source_task,agent_id,original_enqueued_at,from_revision,revision,
    interaction_state,due_at,deferral_minutes,applied_at)
    ON v2_voice.callback_no_answer_apply_pilot_consumptions TO v2_callback_pickup_history_definer;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_read_callback_terminal_receipts(uuid,uuid,timestamptz)
    TO v2_callback_pickup_history_definer;

DO $policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_deferral_pilot_sources'::regclass,'v2_voice.callback_deferral_pilot_outstanding'::regclass,
        'v2_voice.callback_deferral_pilot_transitions'::regclass,'v2_voice.callback_no_answer_apply_pilot_consumptions'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_lifecycle_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_lifecycle_pilot_read ON %s FOR SELECT TO v2_callback_pickup_history_definer USING (%s)',relation,tenant_scope);
    END LOOP;
    relation := to_regclass('v2_voice.callback_manual_deferral_pilot_episodes');
    IF relation IS NOT NULL THEN
        EXECUTE format('GRANT SELECT (tenant_id,attempt_id,interaction_id,source_task,queue_id,binding,agent_id,original_enqueued_at,
            from_revision,revision,due_at,deferral_minutes,applied_at) ON %s TO v2_callback_pickup_history_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS callback_lifecycle_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_lifecycle_pilot_read ON %s FOR SELECT TO v2_callback_pickup_history_definer USING (%s)',relation,tenant_scope);
    END IF;
    relation := to_regclass('v2_voice.callback_platform_retry_pilot_episodes');
    IF relation IS NOT NULL THEN
        EXECUTE format('GRANT SELECT (tenant_id,attempt_id,interaction_id,source_task,queue_id,binding,agent_id,original_enqueued_at,
            from_revision,revision,interaction_state,due_at,retry_minutes,applied_at) ON %s TO v2_callback_pickup_history_definer',relation);
        EXECUTE format('DROP POLICY IF EXISTS callback_lifecycle_pilot_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_lifecycle_pilot_read ON %s FOR SELECT TO v2_callback_pickup_history_definer USING (%s)',relation,tenant_scope);
    END IF;
END;
$policies$;

CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_pilot_staff(p_tenant uuid,p_session_hash bytea)
RETURNS TABLE(user_id uuid,staff_role text)
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $staff$
    SELECT u.id,u.role
    FROM v2_identity.sessions AS s
    JOIN v2_identity.users AS u ON (u.tenant_id,u.id)=(s.tenant_id,s.user_id)
    JOIN v2_identity.tenants AS t ON t.id=s.tenant_id
    WHERE s.tenant_id=p_tenant AND s.token_hash=p_session_hash AND s.expires_at>statement_timestamp()
      AND u.active AND t.active AND u.role IN ('reporting','supervisor')
$staff$;

CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_pilot_queue_visible(p_tenant uuid,p_queue uuid,p_user uuid,p_role text)
RETURNS boolean LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $queue$
    SELECT p_role='reporting' OR (p_role='supervisor' AND EXISTS (
        SELECT FROM v2_operations.supervisor_queues AS q WHERE (q.tenant_id,q.supervisor_id,q.queue_id)=(p_tenant,p_user,p_queue)))
$queue$;

CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_pilot_history_exact(p_tenant uuid,p_event uuid,p_interaction uuid,
    p_revision bigint,p_kind text,p_at timestamptz) RETURNS boolean
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $exact$
    SELECT EXISTS (SELECT FROM v2_history.events AS h WHERE (h.tenant_id,h.event_id,h.interaction_id,h.revision,h.kind,h.occurred_at)
        =(p_tenant,p_event,p_interaction,p_revision,p_kind,p_at)
        AND h.digest=sha256(convert_to(regexp_replace(json_build_object(
            'version',1,'eventId',p_event,'tenantId',p_tenant,'interactionId',p_interaction,
            'revision',p_revision,'kind',p_kind,'occurredAt',v2_history.callback_pickup_history_pilot_time(p_at)
        )::text,'[[:space:]]','','g'),'UTF8')))
$exact$;

-- The typed source is the historical authority. A later resume, configuration
-- edit, or new reservation does not erase an earlier committed deferral.
CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_pilot_deferral(p_tenant uuid,p_attempt uuid,p_interaction uuid,
    p_source uuid,p_queue uuid,p_binding uuid,p_enqueued timestamptz)
RETURNS TABLE(attempt_id uuid,agent_id uuid,deferred_revision bigint,kind text,deferred_at timestamptz,due_at timestamptz,scheduled_seconds bigint)
LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $deferred$
DECLARE
    origin text;
    reservation record;
BEGIN
    SELECT s.source_kind,r.agent_id,r.offer_revision,r.state AS reservation_state INTO reservation
    FROM v2_voice.callback_deferral_pilot_sources AS s
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id)=(s.tenant_id,s.attempt_id)
    WHERE (s.tenant_id,s.attempt_id,r.interaction_id,r.queue_id,r.binding)=(p_tenant,p_attempt,p_interaction,p_queue,p_binding);
    IF NOT FOUND THEN RETURN; END IF;
    origin := reservation.source_kind;
    IF origin='no_answer' AND reservation.reservation_state='no_answer' THEN
        RETURN QUERY SELECT n.attempt_id,n.agent_id,n.revision,'interaction.callback_deferred'::text,n.applied_at,n.due_at,n.deferral_minutes::bigint*60
        FROM v2_voice.callback_no_answer_apply_pilot_consumptions AS n
        WHERE (n.tenant_id,n.attempt_id,n.interaction_id,n.source_task,n.agent_id,n.original_enqueued_at,n.from_revision-1,n.interaction_state)
            =(p_tenant,p_attempt,p_interaction,p_source,reservation.agent_id,p_enqueued,reservation.offer_revision,'callback_deferred')
          AND n.due_at=n.applied_at+make_interval(mins=>n.deferral_minutes)
          AND EXISTS (SELECT FROM v2_voice.callback_station_claims AS c WHERE (c.tenant_id,c.attempt_id,c.binding,c.queue_id,c.settled_at,c.settlement_kind)
              =(n.tenant_id,n.attempt_id,p_binding,p_queue,n.applied_at,'station-terminal'));
    ELSIF origin='manual' AND reservation.reservation_state='manual_deferred'
        AND to_regclass('v2_voice.callback_manual_deferral_pilot_episodes') IS NOT NULL THEN
        RETURN QUERY SELECT m.attempt_id,m.agent_id,m.revision,'interaction.callback_deferred'::text,m.applied_at,m.due_at,m.deferral_minutes::bigint*60
        FROM v2_voice.callback_manual_deferral_pilot_episodes AS m
        WHERE (m.tenant_id,m.attempt_id,m.interaction_id,m.source_task,m.queue_id,m.binding,m.agent_id,m.original_enqueued_at,m.from_revision-3)
            =(p_tenant,p_attempt,p_interaction,p_source,p_queue,p_binding,reservation.agent_id,p_enqueued,reservation.offer_revision)
          AND m.due_at=m.applied_at+make_interval(mins=>m.deferral_minutes);
    ELSIF origin='platform_fault' AND reservation.reservation_state='platform_fault'
        AND to_regclass('v2_voice.callback_platform_retry_pilot_episodes') IS NOT NULL THEN
        RETURN QUERY SELECT f.attempt_id,f.agent_id,f.revision,'interaction.callback_platform_fault_deferred'::text,f.applied_at,f.due_at,f.retry_minutes::bigint*60
        FROM v2_voice.callback_platform_retry_pilot_episodes AS f
        WHERE (f.tenant_id,f.attempt_id,f.interaction_id,f.source_task,f.queue_id,f.binding,f.agent_id,f.original_enqueued_at,f.from_revision-1,f.interaction_state)
            =(p_tenant,p_attempt,p_interaction,p_source,p_queue,p_binding,reservation.agent_id,p_enqueued,reservation.offer_revision,'callback_deferred')
          AND f.due_at=f.applied_at+make_interval(mins=>f.retry_minutes);
    END IF;
END;
$deferred$;

CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_pilot_pickup(p_tenant uuid,p_attempt uuid,p_event uuid,
    p_revision bigint,p_at timestamptz) RETURNS text
LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $pickup$
DECLARE
    origin text;
BEGIN
    origin := v2_history.callback_pickup_history_pilot_origin(p_tenant,p_attempt,p_event,p_revision,p_at);
    IF origin<>'legacy' THEN RETURN origin; END IF;
    IF EXISTS (
        SELECT FROM v2_voice.callback_reservations AS r
        JOIN v2_voice.callback_station_claims AS c ON (c.tenant_id,c.attempt_id,c.queue_id,c.binding)=(r.tenant_id,r.attempt_id,r.queue_id,r.binding)
        JOIN v2_voice.callback_joined_attempts AS j ON (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id)
        JOIN v2_voice.callback_receipt_pilot_inbox AS b ON (b.tenant_id,b.attempt_id,b.switch_core,b.sequence,b.kind)
            =(r.tenant_id,r.attempt_id,c.switch_core,j.bridge_seq,'bridge')
        WHERE (r.tenant_id,r.attempt_id,r.offer_revision)=(p_tenant,p_attempt,CASE WHEN p_revision>=3 THEN p_revision-2 END)
          AND r.state IN ('connected','completed','manual_deferred') AND j.bridge_at=p_at
          AND j.bridge_seq>j.park_seq AND j.park_seq>0 AND j.station_leg<>j.recipient_leg
          AND j.bridge_at>=j.bridge_claimed_at AND j.bridge_claimed_at>=j.claimed_at
          AND j.claimed_at>=j.park_at AND j.park_at>=c.issued_at AND j.bridge_at<c.deadline
          AND j.final_outcome IS DISTINCT FROM 'no-bridge'
          AND (j.station_terminal_seq IS NULL OR j.station_terminal_seq>j.bridge_seq)
          AND (j.recipient_terminal_seq IS NULL OR j.recipient_terminal_seq>j.bridge_seq)
          AND b.stored_at>=j.bridge_at AND b.stored_at<=statement_timestamp()
          AND octet_length(b.canonical_body) BETWEEN 1 AND 2048 AND sha256(b.canonical_body)=b.digest
          AND convert_to(regexp_replace(json_build_object(
              'scope',json_build_object('tenant',p_tenant,'binding',c.binding,'observation',c.observation_id,
                  'runtime',c.runtime_id,'adapterBoot',c.adapter_boot,'switchCore',c.switch_core,'attempt',p_attempt,
                  'station',j.station_leg,'recipient',j.recipient_leg,'tokenDigest',encode(c.token_digest,'hex'),
                  'deadline',v2_history.callback_pickup_history_pilot_time(c.deadline),
                  'parkAt',v2_history.callback_pickup_history_pilot_time(j.park_at),'parkSequence',j.park_seq),
              'kind','bridge','leg',j.station_leg,'peer',j.recipient_leg,'sequence',j.bridge_seq,
              'at',v2_history.callback_pickup_history_pilot_time(j.bridge_at)
          )::text,'[[:space:]]','','g'),'UTF8')=b.canonical_body
          AND NOT EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS t WHERE (t.tenant_id,t.attempt_id)=(r.tenant_id,r.attempt_id)
             AND (t.kind='recipient_no_answer' OR (t.kind IN ('station_terminal','recipient_terminal')
                  AND (t.switch_core<>c.switch_core OR t.sequence<=j.bridge_seq OR sha256(t.canonical_body)<>t.digest
                    OR (t.kind='station_terminal' AND j.station_terminal_seq IS NOT NULL AND t.sequence<>j.station_terminal_seq)
                    OR (t.kind='recipient_terminal' AND j.recipient_terminal_seq IS NOT NULL AND t.sequence<>j.recipient_terminal_seq)))))
          AND (r.state<>'manual_deferred' OR (j.final_outcome='bridged' AND j.station_terminal_seq IS NOT NULL AND j.recipient_terminal_seq IS NOT NULL
               AND EXISTS (SELECT FROM v2_routing.outbox AS w JOIN v2_routing.outbox AS d
                   ON (d.tenant_id,d.interaction_id,d.agent_id)=(w.tenant_id,w.interaction_id,w.agent_id)
                   AND d.revision>w.revision AND d.revision-w.revision=1 AND d.event_kind='interaction.callback_deferred' AND d.occurred_at>=w.occurred_at
                   WHERE (w.tenant_id,w.interaction_id,w.agent_id)=(r.tenant_id,r.interaction_id,r.agent_id)
                     AND w.revision>p_revision AND w.revision-p_revision=1 AND w.event_kind='interaction.callback_wrap_up' AND w.occurred_at>=p_at)))
    ) THEN RETURN 'legacy'; END IF;
    RETURN 'unqualified';
END;
$pickup$;

CREATE OR REPLACE FUNCTION v2_history.callback_lifecycle_pilot_completed(p_tenant uuid,p_attempt uuid,p_interaction uuid,
    p_actor uuid,p_revision bigint,p_at timestamptz) RETURNS boolean
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $completed$
    SELECT EXISTS (
        SELECT FROM v2_voice.callback_reservations AS r
        JOIN v2_voice.callback_station_claims AS c ON (c.tenant_id,c.attempt_id,c.binding,c.queue_id)=(r.tenant_id,r.attempt_id,r.binding,r.queue_id)
        JOIN v2_voice.callback_joined_attempts AS j ON (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id)
        JOIN v2_routing.completion_receipts AS d ON (d.tenant_id,d.interaction_id,d.agent_id)=(r.tenant_id,r.interaction_id,r.agent_id)
        JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
        JOIN v2_routing.outbox AS b ON (b.tenant_id,b.interaction_id,b.agent_id,b.revision,b.event_kind,b.occurred_at)
            =(r.tenant_id,r.interaction_id,r.agent_id,p_revision-2,'interaction.callback_bridged',j.bridge_at)
        JOIN v2_routing.outbox AS w ON (w.tenant_id,w.interaction_id,w.agent_id,w.revision,w.event_kind)
            =(r.tenant_id,r.interaction_id,r.agent_id,p_revision-1,'interaction.callback_wrap_up')
        CROSS JOIN LATERAL v2_voice.pilot_read_callback_terminal_receipts(p_tenant,p_attempt,statement_timestamp()) AS t
        WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.offer_revision,r.state)
            =(p_tenant,p_attempt,p_interaction,p_actor,p_revision-4,'completed')
          AND p_revision>=5 AND i.work_kind='callback' AND i.state='callback_completed' AND i.revision=p_revision
          AND j.final_outcome='bridged' AND j.finalized_at BETWEEN w.occurred_at AND p_at
          AND (j.station_terminal_seq,j.station_terminal_at,j.recipient_terminal_seq,j.recipient_terminal_at)
            =(t.native_station_seq,t.native_station_at,t.native_recipient_seq,t.native_recipient_at)
          AND c.settlement_kind='station-terminal' AND c.station_leg=j.station_leg AND c.evidence_at=t.native_station_at
          AND c.settled_at BETWEEN w.occurred_at AND p_at AND w.occurred_at=greatest(t.native_station_at,t.native_recipient_at)
          AND d.from_revision=w.revision AND d.request_id<>'00000000-0000-0000-0000-000000000000'::uuid
          AND (d.disposition_id IS NULL)=(d.disposition_label IS NULL)
          AND b.occurred_at<=w.occurred_at AND w.occurred_at<=p_at
          AND v2_history.callback_lifecycle_pilot_pickup(p_tenant,p_attempt,b.id,b.revision,b.occurred_at)='legacy'
          AND v2_history.callback_lifecycle_pilot_history_exact(p_tenant,b.id,p_interaction,b.revision,b.event_kind,b.occurred_at)
          AND v2_history.callback_lifecycle_pilot_history_exact(p_tenant,w.id,p_interaction,w.revision,w.event_kind,w.occurred_at)
    )
$completed$;

CREATE OR REPLACE FUNCTION v2_history.pilot_list_callback_lifecycle_queues(p_tenant uuid,p_session_hash bytea)
RETURNS TABLE(outcome text,queue_id uuid,queue_name text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO '' AS $list$
BEGIN
    IF SESSION_USER<>'v2_callback_pickup_history_runtime_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS NULL OR octet_length(p_session_hash) IS DISTINCT FROM 32 THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    RETURN QUERY WITH staff AS MATERIALIZED (
        SELECT s.* FROM v2_history.callback_lifecycle_pilot_staff(p_tenant,p_session_hash) AS s
    ), queue_options AS MATERIALIZED (
        SELECT q.id,q.name FROM v2_routing.queues AS q CROSS JOIN staff AS s
        WHERE q.tenant_id=p_tenant AND v2_history.callback_lifecycle_pilot_queue_visible(p_tenant,q.id,s.user_id,s.staff_role)
        ORDER BY lower(q.name),q.id LIMIT 513
    ), size AS (
        SELECT count(*) AS n FROM queue_options
    )
    SELECT CASE WHEN size.n>512 THEN 'overflow' ELSE 'ok' END,q.id,q.name
    FROM staff CROSS JOIN size LEFT JOIN queue_options AS q ON size.n<=512
    ORDER BY lower(q.name),q.id;
END;
$list$;

CREATE OR REPLACE FUNCTION v2_history.pilot_count_callback_lifecycle(
    p_tenant uuid,p_session_hash bytea,p_queue uuid,p_from timestamptz,p_to timestamptz
) RETURNS TABLE(outcome text,as_of timestamptz,queue_name text,waiting bigint,deferred bigint,deferred_in_period bigint,
    resumed_in_period bigint,physical_pickups bigint,legacy_pickups bigint,completed_in_period bigint)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO '' AS $count$
BEGIN
    IF SESSION_USER<>'v2_callback_pickup_history_runtime_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS NULL OR p_queue IS NULL OR octet_length(p_session_hash) IS DISTINCT FROM 32
       OR p_from IS NULL OR p_to IS NULL OR NOT isfinite(p_from) OR NOT isfinite(p_to)
       OR p_from<timestamptz '0001-01-01 00:00:00+00' OR p_to>=timestamptz '10000-01-01 00:00:00+00'
       OR p_from>=p_to THEN RETURN; END IF;
    IF p_to-p_from>interval '744 hours' THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);

    RETURN QUERY WITH authorized AS MATERIALIZED (
        SELECT q.id,q.name FROM v2_routing.queues AS q
        CROSS JOIN v2_history.callback_lifecycle_pilot_staff(p_tenant,p_session_hash) AS s
        WHERE (q.tenant_id,q.id)=(p_tenant,p_queue)
          AND v2_history.callback_lifecycle_pilot_queue_visible(p_tenant,q.id,s.user_id,s.staff_role)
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
            SELECT FROM v2_voice.callback_deferral_pilot_outstanding AS d WHERE (d.tenant_id,d.interaction_id)=(p_tenant,x.callback_task))) AS waiting_count,
          count(*) FILTER (WHERE x.state='callback_deferred' AND EXISTS (
            SELECT FROM v2_voice.callback_deferral_pilot_outstanding AS d
            CROSS JOIN LATERAL v2_history.callback_lifecycle_pilot_deferral(p_tenant,d.attempt_id,x.callback_task,
                x.source_task,p_queue,x.binding,x.enqueued_at) AS f
            JOIN v2_routing.outbox AS o ON (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
                =(p_tenant,x.callback_task,f.deferred_revision,f.kind,f.agent_id,f.deferred_at)
            WHERE (d.tenant_id,d.interaction_id,d.revision,d.source_task,d.queue_id,d.binding,d.original_enqueued_at,d.due_at)
                =(p_tenant,x.callback_task,x.revision,x.source_task,p_queue,x.binding,x.enqueued_at,f.due_at)
              AND f.deferred_revision=x.revision AND f.deferred_at<=statement_timestamp()
              AND NOT EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_transitions AS t WHERE (t.tenant_id,t.attempt_id)=(d.tenant_id,d.attempt_id))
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
          AND v2_history.callback_lifecycle_pilot_history_exact(p_tenant,h.event_id,h.interaction_id,h.revision,h.kind,h.occurred_at)
    ), verified_period AS (
        SELECT CASE
            WHEN h.kind='interaction.callback_bridged' THEN (
                SELECT v2_history.callback_lifecycle_pilot_pickup(p_tenant,r.attempt_id,h.event_id,h.revision,h.occurred_at)
                FROM v2_voice.callback_reservations AS r
                WHERE (r.tenant_id,r.interaction_id,r.queue_id,r.binding,r.agent_id,r.offer_revision)
                    =(p_tenant,h.interaction_id,p_queue,h.binding,h.agent_id,h.revision-2))
            WHEN h.kind IN ('interaction.callback_deferred','interaction.callback_platform_fault_deferred') AND EXISTS (
                SELECT FROM v2_voice.callback_reservations AS r
                CROSS JOIN LATERAL v2_history.callback_lifecycle_pilot_deferral(p_tenant,r.attempt_id,h.interaction_id,
                    h.source_task,p_queue,h.binding,h.original_enqueued_at) AS f
                WHERE (r.tenant_id,r.interaction_id,r.queue_id,r.binding,r.agent_id)=(p_tenant,h.interaction_id,p_queue,h.binding,h.agent_id)
                  AND r.offer_revision IN (h.revision-2,h.revision-4)
                  AND (f.deferred_revision,f.kind,f.deferred_at,f.agent_id)=(h.revision,h.kind,h.occurred_at,h.agent_id)
            ) THEN 'deferred'
            WHEN h.kind='interaction.callback_resumed' AND h.agent_id IS NULL AND EXISTS (
                SELECT FROM v2_voice.callback_deferral_pilot_transitions AS t
                CROSS JOIN LATERAL v2_history.callback_lifecycle_pilot_deferral(p_tenant,t.attempt_id,h.interaction_id,
                    h.source_task,p_queue,h.binding,h.original_enqueued_at) AS f
                JOIN v2_routing.outbox AS d ON (d.tenant_id,d.interaction_id,d.agent_id,d.revision,d.event_kind,d.occurred_at)
                    =(p_tenant,h.interaction_id,f.agent_id,f.deferred_revision,f.kind,f.deferred_at)
                WHERE (t.tenant_id,t.interaction_id,t.deferred_revision,t.revision,t.occurred_at,t.action,t.interaction_state)
                    =(p_tenant,h.interaction_id,h.revision-1,h.revision,h.occurred_at,'resume','callback_waiting')
                  AND (t.source_task,t.original_enqueued_at,t.due_at,t.deferred_revision,t.scheduled_seconds)
                    =(h.source_task,h.original_enqueued_at,f.due_at,f.deferred_revision,f.scheduled_seconds)
                  AND t.occurred_at>=f.due_at
                  AND v2_history.callback_lifecycle_pilot_history_exact(p_tenant,d.id,h.interaction_id,d.revision,d.event_kind,d.occurred_at)
            ) THEN 'resumed'
            WHEN h.kind='interaction.callback_completed' AND EXISTS (
                SELECT FROM v2_voice.callback_reservations AS r
                WHERE (r.tenant_id,r.interaction_id,r.queue_id,r.binding,r.agent_id,r.offer_revision)
                    =(p_tenant,h.interaction_id,p_queue,h.binding,h.agent_id,h.revision-4)
                  AND v2_history.callback_lifecycle_pilot_completed(p_tenant,r.attempt_id,h.interaction_id,h.agent_id,h.revision,h.occurred_at)
            ) THEN 'completed'
        END AS classification FROM event_lineage AS h
    ), period_totals AS (
        SELECT count(*) FILTER (WHERE v.classification='deferred') AS deferred_count,
            count(*) FILTER (WHERE v.classification='resumed') AS resumed_count,
            count(*) FILTER (WHERE v.classification='qualified') AS physical_count,
            count(*) FILTER (WHERE v.classification='legacy') AS legacy_count,
            count(*) FILTER (WHERE v.classification='completed') AS completed_count
        FROM verified_period AS v
    )
    SELECT CASE WHEN cohort.too_many THEN 'overflow' ELSE 'ok' END,
        CASE WHEN NOT cohort.too_many THEN statement_timestamp() END,CASE WHEN NOT cohort.too_many THEN a.name END,
        CASE WHEN NOT cohort.too_many THEN live.waiting_count END,CASE WHEN NOT cohort.too_many THEN live.deferred_count END,
        CASE WHEN NOT cohort.too_many THEN period.deferred_count END,CASE WHEN NOT cohort.too_many THEN period.resumed_count END,
        CASE WHEN NOT cohort.too_many THEN period.physical_count END,CASE WHEN NOT cohort.too_many THEN period.legacy_count END,
        CASE WHEN NOT cohort.too_many THEN period.completed_count END
    FROM authorized AS a CROSS JOIN cohort CROSS JOIN live_totals AS live CROSS JOIN period_totals AS period;
END;
$count$;

GRANT CREATE ON SCHEMA v2_history TO v2_callback_pickup_history_definer;
DO $functions$
DECLARE
    fn regprocedure;
BEGIN
    FOREACH fn IN ARRAY ARRAY[
        'v2_history.callback_lifecycle_pilot_staff(uuid,bytea)'::regprocedure,
        'v2_history.callback_lifecycle_pilot_queue_visible(uuid,uuid,uuid,text)'::regprocedure,
        'v2_history.callback_lifecycle_pilot_history_exact(uuid,uuid,uuid,bigint,text,timestamptz)'::regprocedure,
        'v2_history.callback_lifecycle_pilot_deferral(uuid,uuid,uuid,uuid,uuid,uuid,timestamptz)'::regprocedure,
        'v2_history.callback_lifecycle_pilot_pickup(uuid,uuid,uuid,bigint,timestamptz)'::regprocedure,
        'v2_history.callback_lifecycle_pilot_completed(uuid,uuid,uuid,uuid,bigint,timestamptz)'::regprocedure,
        'v2_history.pilot_list_callback_lifecycle_queues(uuid,bytea)'::regprocedure,
        'v2_history.pilot_count_callback_lifecycle(uuid,bytea,uuid,timestamptz,timestamptz)'::regprocedure] LOOP
        EXECUTE format('ALTER FUNCTION %s OWNER TO v2_callback_pickup_history_definer',fn);
        EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC,v2_callback_pickup_history_runtime_qa',fn);
    END LOOP;
END;
$functions$;
REVOKE CREATE ON SCHEMA v2_history FROM v2_callback_pickup_history_definer;
GRANT EXECUTE ON FUNCTION v2_history.pilot_list_callback_lifecycle_queues(uuid,bytea),
    v2_history.pilot_count_callback_lifecycle(uuid,bytea,uuid,timestamptz,timestamptz) TO v2_callback_pickup_history_runtime_qa;
