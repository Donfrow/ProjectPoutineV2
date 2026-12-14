-- Disposable exact-binary Browser bind fixture. No native actor is seeded.
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='5s';
SELECT current_database()='poutine_v2' AND current_user='v2_bootstrap' AND SESSION_USER='v2_bootstrap'
    AND (SELECT system_identifier::text FROM pg_control_system())=:'scratch_system'
    AND :'scratch_system'<>'7714077369538420775'
    AND :'launcher_digest' ~ '^[a-f0-9]{64}$' AND :'launcher_digest'<>repeat('0',64)
    AND :'agent_salt' ~ '^[a-f0-9]{32}$' AND :'agent_hash' ~ '^[a-f0-9]{64}$'
    AND EXISTS (SELECT FROM v2_voice.callback_sealed_browser_binding_install
        WHERE wrapper_sha256='b629c8d39bcf7acfe513ca4026eda30d0839a0a2504ee4973507f11cfef8fa60')
    AND NOT EXISTS (SELECT FROM v2_identity.tenants)
    AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority) AS exact_target \gset
\if :exact_target
\else
DO $$ BEGIN RAISE EXCEPTION 'composed Browser seed requires an empty independent released database'; END $$;
\endif

SELECT gen_random_uuid() AS tenant, gen_random_uuid() AS agent, gen_random_uuid() AS queue,
    gen_random_uuid() AS binding, gen_random_uuid() AS observation, gen_random_uuid() AS call_id,
    gen_random_uuid() AS source, gen_random_uuid() AS interaction, gen_random_uuid() AS callback_request,
    gen_random_uuid() AS workflow, gen_random_uuid() AS generation, gen_random_uuid() AS voice_pod,
    gen_random_uuid() AS core, gen_random_uuid() AS adapter_boot, gen_random_uuid() AS prepare_request,
    gen_random_uuid() AS runtime, gen_random_uuid() AS native_request, gen_random_uuid() AS adapter_grant,
    clock_timestamp()-interval '1 minute' AS queued, 'hqa-'||gen_random_uuid()::text AS slug \gset

INSERT INTO v2_identity.tenants(id,slug,name,provision_digest)
    VALUES (:'tenant',:'slug','Composed Browser QA',sha256('composed isolated tenant'::bytea));
INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
    VALUES (:'tenant',:'agent','agent@example.invalid','Composed Browser QA','agent',decode(:'agent_salt','hex'),decode(:'agent_hash','hex'));
INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES (:'tenant',:'queue','Composed Browser QA');
INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES (:'tenant',:'queue',:'agent');
INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available) VALUES (:'tenant',:'agent',false);
INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
    VALUES (:'tenant',:'queue',:'binding',true,true,true,true,true);
INSERT INTO v2_workflow.workflows(tenant_id,id,name,channel,role,head,active)
    VALUES (:'tenant',:'workflow','Composed Browser QA','voice','standard',1,1);
INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id)
    VALUES (:'tenant',:'workflow',1,repeat('a',64),'{"channel":"voice"}',:'agent');
INSERT INTO v2_workflow.publications(tenant_id,workflow_id,number,previous,author_id)
    VALUES (:'tenant',:'workflow',1,0,:'agent');
INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
    VALUES (:'tenant',:'binding',:'queue',:'workflow',1,repeat('a',64),'{"channel":"voice"}',true,true);
INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at)
    VALUES (:'tenant',:'binding',:'queue',:'observation',:'queued'::timestamptz-interval '1 second');
INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
    VALUES (:'tenant',:'binding',:'queue',:'call_id',:'observation','parked',:'queued'::timestamptz+interval '5 minutes',:'core',gen_random_uuid());
INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,state,enqueued_at,voice_deadline)
    VALUES (:'tenant',:'queue',:'source','voice:'||:'call_id','Local voice call','callback_converted',:'queued',
        :'queued'::timestamptz+interval '5 minutes');
INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id,enqueued_at)
    VALUES (:'tenant',:'queue',:'interaction','callback:'||:'callback_request','Local queue callback',
        'callback_waiting','callback',:'source',:'queued');
UPDATE v2_voice.calls SET state='closed',closed_at=:'queued'::timestamptz+interval '2 seconds',outcome='caller_hangup',
    switched_end_at=:'queued'::timestamptz+interval '2 seconds',switched_end_reason='caller_hangup'
    WHERE (tenant_id,id)=(:'tenant',:'call_id');
INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
    VALUES (:'tenant',:'callback_request',:'call_id',:'binding',:'queue',:'source',:'interaction','local_fixture',
        :'queued'::timestamptz+interval '1 second',:'queued'::timestamptz+interval '2 seconds');
INSERT INTO v2_voice.callback_enrollment_qa_authority(tenant_id,binding,queue_id,observation_id,station_generation,
    voice_pod,switch_core,adapter_boot,launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,not_before,not_after,enabled)
    VALUES (:'tenant',:'binding',:'queue',:'observation',:'generation',:'voice_pod',:'core',:'adapter_boot',
        decode(:'launcher_digest','hex'),sha256('composed QA nonissued adapter'::bytea),sha256('composed QA nonissued Station'::bytea),
        sha256('composed QA nonissued witness'::bytea),clock_timestamp()-interval '1 second',clock_timestamp()+interval '5 minutes',true);
INSERT INTO v2_voice.callback_browser_link_epochs(tenant_id,epoch) VALUES (:'tenant',0);

COMMIT;
SELECT concat_ws('|',:'tenant',:'generation',:'voice_pod',:'core',:'adapter_boot',:'interaction','agent@example.invalid',
    :'prepare_request',:'runtime',:'native_request',:'adapter_grant',:'slug',:'agent');
