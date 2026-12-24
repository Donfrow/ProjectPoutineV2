-- Run on the independently checked isolated socket, with the committed manual fixture.
ALTER ROLE v2_callback_deferral_scan_runtime LOGIN;
ALTER ROLE v2_callback_deferral_mutate_runtime LOGIN;
ALTER ROLE v2_routing LOGIN;
SELECT e.tenant_id AS tenant,e.interaction_id AS interaction,e.deferred_revision AS revision,e.due_at AS due,
       m.attempt_id AS attempt,m.runtime_id AS runtime,m.agent_id AS agent,m.request_id AS request,
       encode(m.session_hash,'hex') AS session_hash, e.due_at-e.occurred_at=interval '1 minute' AS real_delay
FROM v2_voice.callback_local_deferral_episodes e
JOIN v2_voice.callback_local_manual_deferral_receipts m USING (tenant_id,attempt_id,interaction_id)
JOIN station_retirement_qa.input i ON (i.tenant_id,i.attempt_id,i.interaction_id,i.runtime_id,i.request_id,i.agent_id,i.session_hash)
    =(m.tenant_id,m.attempt_id,m.interaction_id,m.runtime_id,m.request_id,m.agent_id,m.session_hash)
\gset resume_
\if :resume_real_delay
\else
DO $$BEGIN RAISE EXCEPTION 'Expected a real one-minute deferral'; END$$;
\endif

\connect - v2_callback_deferral_scan_runtime
SELECT count(*)=0 AS early_hidden FROM v2_voice.installed_scan_callback_deferrals(1,NULL,NULL,NULL,NULL) \gset
\if :early_hidden
\else
DO $$BEGIN RAISE EXCEPTION 'The scanner admitted early work'; END$$;
\endif
SELECT pg_sleep(greatest(0,extract(epoch FROM (:'resume_due'::timestamptz-clock_timestamp())))+0.05) AS waited \gset
SELECT count(*)=1 AND bool_and((tenant_id,interaction_id,revision,due_at)=
    (:'resume_tenant'::uuid,:'resume_interaction'::uuid,:'resume_revision'::bigint,:'resume_due'::timestamptz)) AS exact_scan
FROM v2_voice.installed_scan_callback_deferrals(1,NULL,NULL,NULL,NULL) \gset
\if :exact_scan
\else
DO $$BEGIN RAISE EXCEPTION 'The scan identity did not return the original database due key'; END$$;
\endif

\connect - v2_callback_deferral_mutate_runtime
SELECT outcome='stored' AND interaction_state='callback_waiting' AND revision=:'resume_revision'::bigint+1
    AND occurred_at>=:'resume_due'::timestamptz AS applied, occurred_at AS applied_at
FROM v2_voice.installed_apply_callback_deferral(:'resume_tenant',:'resume_interaction',:'resume_revision',:'resume_due','resume') \gset
\if :applied
\else
DO $$BEGIN RAISE EXCEPTION 'The resume identity did not commit exactly once'; END$$;
\endif
SELECT outcome='replayed' AND occurred_at=:'applied_at'::timestamptz AS mutation_replay
FROM v2_voice.installed_apply_callback_deferral(:'resume_tenant',:'resume_interaction',:'resume_revision',:'resume_due','resume') \gset
\if :mutation_replay
\else
DO $$BEGIN RAISE EXCEPTION 'The resume identity did not replay its original commit time'; END$$;
\endif

\connect - v2_routing
BEGIN;
SELECT set_config('app.current_tenant',:'resume_tenant',true) AS tenant_scope \gset
SELECT outcome='replayed' AND revision=:'resume_revision'::bigint AND due_at=:'resume_due'::timestamptz AS action_replay,
       deferred_at AS replay_deferred_at
FROM v2_voice.installed_apply_callback_call_later(:'resume_tenant',:'resume_runtime',:'resume_agent',:'resume_attempt',
    :'resume_interaction',5,decode(:'resume_session_hash','hex'),:'resume_request') \gset
COMMIT;
\if :action_replay
\else
DO $$BEGIN RAISE EXCEPTION 'The original Call Later did not replay after resume'; END$$;
\endif

\connect - v2_bootstrap
BEGIN READ ONLY;
SELECT count(*)=1 AS exact_history
FROM v2_voice.callback_local_deferral_episodes e
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.enqueued_at)
    =(e.tenant_id,e.interaction_id,e.queue_id,e.source_task,e.original_enqueued_at)
JOIN v2_routing.interactions s ON (s.tenant_id,s.id,s.queue_id,s.state,s.enqueued_at)
    =(e.tenant_id,e.source_task,e.queue_id,'callback_converted',e.original_enqueued_at)
WHERE (e.tenant_id,e.interaction_id,i.state,i.revision,e.occurred_at)
    =(:'resume_tenant'::uuid,:'resume_interaction'::uuid,'callback_waiting',:'resume_revision'::bigint+1,:'replay_deferred_at'::timestamptz)
  AND i.assigned_agent_id IS NULL AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due d
      WHERE (d.tenant_id,d.interaction_id)=(e.tenant_id,e.interaction_id))
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_transitions h WHERE (h.tenant_id,h.interaction_id)=(e.tenant_id,e.interaction_id))=1
  AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind)
      =(e.tenant_id,e.interaction_id,'interaction.callback_resumed'))=1 \gset
\if :exact_history
\else
DO $$BEGIN RAISE EXCEPTION 'Resume did not retain the original rank and one durable event'; END$$;
\endif
COMMIT;
