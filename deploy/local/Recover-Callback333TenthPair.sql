-- One operator authorization for the original pair. No mounted worker may call it.
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL synchronous_commit=on;
SET LOCAL search_path=pg_catalog,pg_temp;
SET LOCAL timezone='UTC';
SET LOCAL join_collapse_limit=1;
SET LOCAL jit=off;
SELECT pg_advisory_xact_lock(963634) AS acquisition_lock \gset
SELECT pg_advisory_xact_lock(hashtextextended('50026b51-5001-4a3b-a9db-000a928e09f6',963634)) AS tenant_lock \gset
DO $guard$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>session_user OR inet_server_addr() IS NOT NULL
        OR current_database()<>'poutine_v2' OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
        OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
        OR current_setting('transaction_isolation')<>'read committed'
        OR NOT EXISTS (SELECT FROM pg_proc WHERE oid='v2_voice.guard_callback_custody_join()'::regprocedure
          AND sha256(convert_to(prosrc,'UTF8'))=decode('4440a8e3dd5a6084460ade248c5e30cd5839a8143d7edf8de0ec016857825818','hex'))
        OR to_regclass('v2_voice.callback_333_10_pair_recovery') IS NOT NULL
        OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership WHERE closed_at IS NULL)
        OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes WHERE tenant_id='50026b51-5001-4a3b-a9db-000a928e09f6')
        OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes WHERE tenant_id='50026b51-5001-4a3b-a9db-000a928e09f6')
        OR EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults WHERE tenant_id='50026b51-5001-4a3b-a9db-000a928e09f6')
        OR (SELECT count(*) FROM pg_authid a WHERE a.rolname IN (
            'v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness',
            'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness',
            'v2_callback_physical_custody_transfer','v2_callback_no_answer_station_report',
            'v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
            AND NOT a.rolcanlogin AND a.rolpassword IS NULL AND NOT EXISTS (SELECT FROM pg_stat_activity s WHERE s.usesysid=a.oid))<>10
    THEN RAISE EXCEPTION 'Unexpected 10 operator, database, prior recovery or actor state'; END IF;
    PERFORM 1 FROM v2_voice.callback_333_10_live_intake k
    JOIN v2_voice.callback_333_10_live_commission m USING (cohort_id,tenant_id,runtime_id)
    JOIN v2_voice.callback_local_no_answer_actor_ownership o USING (tenant_id,attempt_id,runtime_id,nonce,acquisition_token)
    JOIN v2_voice.callback_local_no_answer_apply_registry a USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
    JOIN v2_voice.callback_local_deferral_policy p ON (p.tenant_id,p.queue_id,p.binding)=(m.tenant_id,m.queue_id,m.binding)
    WHERE (m.scope,k.cohort_id,k.tenant_id,k.attempt_id,k.runtime_id,k.nonce,k.acquisition_token)=
        ('333dec1610','ea7eb53c-692c-4fdd-af17-ea3bc12c418c','50026b51-5001-4a3b-a9db-000a928e09f6',
         'c0966594-35ab-43ab-9636-e1a156fcd6e8','f1974792-7431-457b-b944-8ae40d493f79',
         '2281953b-8241-4882-9e6c-3755df53c33b','17bf68be-cc82-4639-a3e6-0e4635a425c5')
      AND (m.generation,m.voice_pod,m.platform_pod,m.core,m.binding,m.queue_id)=
        ('df6cb345-251a-4ceb-a40c-6051e2d7c7f2','5080ef24-80e3-4605-8f44-7dd5d5f3a2c0',
         '43780213-3067-492d-9c20-1c6180477992','7686240d-90a0-4a38-b66e-85f66f7a41d8',
         'e9fcec79-d48b-4b37-9041-e611cfaf35be','4c7a8791-f720-4a1c-b3a5-0ab2101b9081')
      AND k.plan_digest=decode('0fd398e4bcc937437b127984e9cec172e41551712f08d01d58236aa2dd351bfa','hex')
      AND (r.state,r.agent_id,r.request_id,r.binding,r.queue_id,r.offer_revision,r.deadline)=
        ('reserved','10bb5967-2ea1-4b2b-81bf-bc0daaa2c82e','0f83a221-f10c-4eef-88ec-d9b25bc0266f',m.binding,m.queue_id,2,'2026-12-21 21:58:21.39954+00')
      AND (i.id,i.revision,i.state,i.callback_source_id,i.enqueued_at)=('636ed8bc-af05-482e-977d-0c3621c5768e',3,'callback_reserved',
        'f2ce62d1-4eeb-4d7b-b9a8-764083e51859','2026-12-21 21:57:36.388962+00')
      AND p.customer_minutes=1 AND p.max_customer_attempts=3
      AND o.closed_at='2026-12-21 21:58:22.4538+00' AND clock_timestamp()>o.apply_until AND o.apply_until<=m.not_after
      AND o.acquired_at>=m.not_before AND o.leaves=m.leaves
      AND o.leaves=ARRAY[decode('72779c9e775f49501ecaca690ce25213035d3c11945b727f14a4f4a3371f0013','hex'),
        decode('b1eaea5d08fc5e54740b17e7e3f1fa57f591e726e103da01494fcae21ba2edfa','hex'),
        decode('05ce331bbf39dcf82068a49ab94fd098d5ab7cfb125aa1afd13e39035df4b221','hex')]
      AND (a.enabled,a.not_before,a.not_after,a.role_oid,a.leaf_fingerprint)=
        (false,o.acquired_at,o.apply_until,'v2_callback_no_answer_apply'::regrole,o.leaves[3])
      AND a.role_oid=o.role_oids[3]
      AND (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipts s
          JOIN v2_voice.callback_local_no_answer_receipt_registry z USING (tenant_id,attempt_id,runtime_id,kind,role_oid,leaf_fingerprint)
          WHERE (s.tenant_id,s.attempt_id,s.runtime_id,s.interaction_id,s.switch_core,s.adapter_boot,s.ready_until)=
            (k.tenant_id,k.attempt_id,k.runtime_id,i.id,m.core,'51b3e0f1-fd9b-49a7-ace2-deee436f72d3',k.ready_until)
          AND s.recorded_at>=o.acquired_at AND s.recorded_at<least(o.capture_until,o.closed_at)
          AND NOT z.enabled AND z.not_before=o.acquired_at AND z.capture_until=o.capture_until AND z.not_after=o.capture_until
          AND ((s.kind='station' AND s.role_oid='v2_callback_no_answer_station_report'::regrole AND s.leaf_fingerprint=o.leaves[1])
            OR (s.kind='recipient' AND s.role_oid='v2_callback_no_answer_recipient_report'::regrole AND s.leaf_fingerprint=o.leaves[2])))=2
    FOR UPDATE OF i,r,c,j FOR SHARE OF a,p,o;
    IF NOT FOUND THEN RAISE EXCEPTION 'The original closed 10 receipt pair or reserved work changed'; END IF;
END;
$guard$;

__TRIGGER_FIX__

-- Reuse the pinned production settlement, including every evidence, state and budget
-- check. Only this transaction can see the separate zero-argument recovery routine.
CREATE TABLE v2_voice.callback_333_10_pair_recovery (
    authorization_id uuid PRIMARY KEY CHECK (authorization_id='33b167a5-8e52-4348-a04d-4428206ffdd6'),
    actor name NOT NULL, authorized_at timestamptz NOT NULL, expires_at timestamptz NOT NULL,
    tenant_id uuid NOT NULL, attempt_id uuid NOT NULL, runtime_id uuid NOT NULL, interaction_id uuid NOT NULL,
    station_digest bytea NOT NULL, recipient_digest bytea NOT NULL, applied_at timestamptz NOT NULL, due_at timestamptz NOT NULL,
    CHECK (authorized_at<=applied_at AND applied_at<expires_at AND expires_at=authorized_at+interval '15 seconds')
);
ALTER TABLE v2_voice.callback_333_10_pair_recovery ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_10_pair_recovery FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_333_10_pair_recovery FROM PUBLIC;
CREATE TRIGGER preserve_recovery BEFORE UPDATE OR DELETE OR TRUNCATE ON v2_voice.callback_333_10_pair_recovery
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_physical_no_answer_outcome();

DO $recover$
DECLARE
    source text;
    issued timestamptz:=clock_timestamp();
    result record;
    tenant constant uuid:='50026b51-5001-4a3b-a9db-000a928e09f6';
    attempt constant uuid:='c0966594-35ab-43ab-9636-e1a156fcd6e8';
    runtime constant uuid:='f1974792-7431-457b-b944-8ae40d493f79';
    station constant bytea:=decode('0206a2339d8a8c922aa19162404d5c82e6a02d43eb5481497b259edd74b274aa','hex');
    recipient constant bytea:=decode('4969e9821707fd24dedb891005b9a670acb717fd4f1b0b9e7adc17056625b48a','hex');
BEGIN
    SELECT prosrc INTO STRICT source FROM pg_proc WHERE oid='v2_voice.installed_apply_callback_no_answer(bytea,uuid,uuid,uuid,bytea,bytea)'::regprocedure
      AND sha256(convert_to(prosrc,'UTF8'))=decode('f563a827fb0050e85f6ef52804217c87fb79921e2fd83fb6026d48a1a0aa0b7d','hex');
    source := left(source,strpos(source,'BEGIN')-1) || format($auth$
      p_tenant constant uuid:=%L; p_attempt constant uuid:=%L; p_runtime constant uuid:=%L;
      p_station_digest constant bytea:=%L; p_recipient_digest constant bytea:=%L;
      p_leaf constant bytea:=decode('05ce331bbf39dcf82068a49ab94fd098d5ab7cfb125aa1afd13e39035df4b221','hex');
    BEGIN
      IF session_user<>'v2_bootstrap' OR current_user<>'v2_callback_deferral_source_definer' THEN RETURN; END IF;
      caller_oid:=session_user::regrole::oid;
      PERFORM set_config('app.current_tenant',p_tenant::text,true);
      SELECT %L::timestamptz AS not_before,%L::timestamptz AS not_after INTO grant_window;
    $auth$,tenant,attempt,runtime,station,recipient,issued,issued+interval '15 seconds') ||
      substr(source,strpos(source,'SELECT i.id AS work_id'));
    EXECUTE format('CREATE FUNCTION v2_voice.reconcile_333_10_pair()
        RETURNS TABLE(outcome text,interaction_id uuid,customer_attempt_count integer,interaction_state text,revision bigint,due_at timestamptz,occurred_at timestamptz)
        LANGUAGE plpgsql VOLATILE SECURITY INVOKER SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO '''' AS %L',source);
    REVOKE ALL ON FUNCTION v2_voice.reconcile_333_10_pair() FROM PUBLIC;
    GRANT EXECUTE ON FUNCTION v2_voice.reconcile_333_10_pair() TO v2_callback_deferral_source_definer;
    SET LOCAL ROLE v2_callback_deferral_source_definer;
    SELECT * INTO STRICT result FROM v2_voice.reconcile_333_10_pair();
    RESET ROLE;
    DROP FUNCTION v2_voice.reconcile_333_10_pair();
    IF (result.outcome,result.interaction_id,result.customer_attempt_count,result.interaction_state,result.revision,result.due_at)
        IS DISTINCT FROM ('stored'::text,'636ed8bc-af05-482e-977d-0c3621c5768e'::uuid,1,'callback_deferred'::text,4::bigint,result.occurred_at+interval '60 seconds')
        OR clock_timestamp()>=issued+interval '15 seconds' THEN RAISE EXCEPTION 'Unexpected 10 settlement'; END IF;
    INSERT INTO v2_voice.callback_333_10_pair_recovery VALUES
      ('33b167a5-8e52-4348-a04d-4428206ffdd6',session_user,issued,issued+interval '15 seconds',
        tenant,attempt,runtime,result.interaction_id,station,recipient,result.occurred_at,result.due_at);
END;
$recover$;
__FINISH__
