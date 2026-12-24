SET lock_timeout='250ms';
SELECT pg_advisory_lock(963634) \gset
BEGIN;
__LOGGING__
SET LOCAL synchronous_commit='on';
DO $recover$
DECLARE
    p constant jsonb := __PLAN__;
    attempt uuid;
    original_cutoff timestamptz;
    authority_enabled boolean;
    staged boolean;
    armed boolean;
    sealed_count integer;
    owned_count integer;
    expected_oids oid[];
    roles_at_entry oid[];
    phase text;
BEGIN
    IF current_database()<>'poutine_v2' OR session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR inet_server_addr() IS NOT NULL
       OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
       OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384 THEN
        RAISE EXCEPTION 'Unexpected exact 06 recovery target'; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p->>'tenant',963634));
    SELECT r.attempt_id,r.deadline INTO STRICT attempt,original_cutoff FROM v2_voice.callback_reservations r
    WHERE (r.tenant_id,r.interaction_id,r.agent_id,r.binding,r.queue_id,r.request_id,r.session_hash,r.offer_revision)=
      ((p->>'tenant')::uuid,(p->>'interaction')::uuid,(p->>'agent')::uuid,(p->>'binding')::uuid,(p->>'queue')::uuid,
       (p->>'reserveRequest')::uuid,decode(p->>'sessionFingerprint','hex'),(p->>'offerRevision')::bigint)
    __LOCK_RESERVATION__;
    IF clock_timestamp()<=original_cutoff OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes v WHERE v.drained_at IS NULL
           AND (v.tenant_id,v.runtime_id,v.binding,v.queue_id,v.switch_core,v.adapter_boot,v.observation_id)<>
              ((p->>'tenant')::uuid,(p->>'runtime')::uuid,(p->>'binding')::uuid,(p->>'queue')::uuid,
               (p->>'switchCore')::uuid,(p->>'adapterBoot')::uuid,(p->>'observation')::uuid))
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority e WHERE e.enabled
           AND (e.tenant_id,e.station_generation,e.voice_pod,e.switch_core,e.adapter_boot)<>
              ((p->>'tenant')::uuid,(p->>'generation')::uuid,(p->>'voicePod')::uuid,(p->>'switchCore')::uuid,(p->>'adapterBoot')::uuid))
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership o WHERE o.closed_at IS NULL
           AND (o.tenant_id,o.attempt_id,o.runtime_id)<>((p->>'tenant')::uuid,attempt,(p->>'runtime')::uuid))
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership o WHERE (o.tenant_id,o.attempt_id)=((p->>'tenant')::uuid,attempt)
           AND (o.runtime_id<>(p->>'runtime')::uuid OR clock_timestamp()<=o.capture_until OR
            NOT EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake k
                WHERE (k.tenant_id,k.attempt_id,k.runtime_id,k.nonce,k.acquisition_token,k.plan_digest)=
                (o.tenant_id,o.attempt_id,o.runtime_id,o.nonce,o.acquisition_token,sha256(convert_to(p::text,'UTF8')))))) THEN
        RAISE EXCEPTION 'The original 06 cutoff, idle call state, or exact outstanding authority did not verify';
    END IF;

    SELECT q.plan_digest=sha256(convert_to(p::text,'UTF8')) INTO staged FROM v2_voice.callback_local_station_operator_plans q
    WHERE (q.tenant_id,q.station_generation)=((p->>'tenant')::uuid,(p->>'generation')::uuid);
    IF staged IS FALSE THEN RAISE EXCEPTION 'The original staged 06 plan digest changed'; END IF;
    SELECT e.enabled INTO authority_enabled FROM v2_voice.callback_enrollment_qa_authority e
    WHERE (e.tenant_id,e.station_generation)=((p->>'tenant')::uuid,(p->>'generation')::uuid) __LOCK_AUTHORITY__;
    IF FOUND AND (staged IS DISTINCT FROM true OR NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority e
        WHERE (e.tenant_id,e.station_generation,e.voice_pod,e.switch_core,e.adapter_boot,e.binding,e.queue_id,e.observation_id,
               e.launcher_leaf,e.adapter_leaf,e.claim_leaf,e.witness_leaf,e.not_after)=
              ((p->>'tenant')::uuid,(p->>'generation')::uuid,(p->>'voicePod')::uuid,(p->>'switchCore')::uuid,
               (p->>'adapterBoot')::uuid,(p->>'binding')::uuid,(p->>'queue')::uuid,(p->>'observation')::uuid,
               decode(p->>'launcherLeaf','hex'),decode(p->>'adapterLeaf','hex'),decode(p->>'claimLeaf','hex'),decode(p->>'witnessLeaf','hex'),original_cutoff))) THEN
        RAISE EXCEPTION 'The exact staged 06 enrollment authority changed'; END IF;
    SELECT (h.attempt_id,h.runtime_id,h.deadline,h.claim_role,h.claim_leaf,h.witness_role,h.witness_leaf)=
      (attempt,(p->>'runtime')::uuid,original_cutoff,'v2_callback_station_service_executor'::regrole::oid,
       decode(p->>'claimLeaf','hex'),'v2_callback_station_witness'::regrole::oid,decode(p->>'witnessLeaf','hex'))
    INTO armed FROM v2_voice.callback_local_station_native_arms h
    WHERE (h.tenant_id,h.station_generation)=((p->>'tenant')::uuid,(p->>'generation')::uuid);
    IF armed IS FALSE OR (armed IS TRUE AND authority_enabled IS NULL) OR (armed IS NULL AND (
       EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=((p->>'tenant')::uuid,attempt)) OR
       EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership o WHERE (o.tenant_id,o.attempt_id)=((p->>'tenant')::uuid,attempt)) OR
       EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry g WHERE (g.tenant_id,g.attempt_id)=((p->>'tenant')::uuid,attempt)) OR
       EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry g WHERE (g.tenant_id,g.attempt_id)=((p->>'tenant')::uuid,attempt)) OR
       EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake k WHERE (k.tenant_id,k.attempt_id)=((p->>'tenant')::uuid,attempt)))) THEN
        RAISE EXCEPTION 'The exact 06 Arm record changed'; END IF;

    SELECT array_agg(oid ORDER BY rolname),count(*) FILTER (WHERE NOT rolcanlogin AND rolpassword IS NULL),
        count(*) FILTER (WHERE rolcanlogin AND (__OWNED__)) INTO expected_oids,sealed_count,owned_count FROM pg_authid WHERE __CATALOG__;
    IF expected_oids IS DISTINCT FROM ARRAY[__ROLE_OIDS__]::oid[] OR (sealed_count<>7 AND owned_count<>7)
       OR (armed IS DISTINCT FROM true AND owned_count<>0)
       OR (armed IS TRUE AND ((authority_enabled AND owned_count<>7) OR (NOT authority_enabled AND sealed_count<>7)))
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usesysid=ANY(expected_oids) AND datname IS DISTINCT FROM current_database()) THEN
        RAISE EXCEPTION '06 recovery could not prove the original seven role OIDs and current SCRAM ownership'; END IF;

    phase := CASE WHEN staged IS NULL THEN 'never-staged' WHEN armed IS NULL THEN 'never-armed'
        WHEN NOT authority_enabled THEN 'replayed' ELSE 'sealed' END;
    IF NOT __PREVIEW__ THEN
        IF authority_enabled THEN
            UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false
            WHERE (tenant_id,station_generation)=((p->>'tenant')::uuid,(p->>'generation')::uuid) AND enabled;
            IF NOT FOUND THEN RAISE EXCEPTION 'The exact 06 enrollment authority changed during recovery'; END IF;
        END IF;
        IF owned_count=7 THEN
            __SEAL__
        END IF;
        SELECT array_agg(oid ORDER BY rolname) INTO roles_at_entry FROM pg_authid
        WHERE __CATALOG__ AND NOT rolcanlogin AND rolpassword IS NULL;
        IF roles_at_entry IS DISTINCT FROM expected_oids THEN RAISE EXCEPTION 'Independent in-transaction 06 seal failed'; END IF;
    END IF;
    PERFORM set_config('app.callback_06_recovery',phase,true);
END;
$recover$;
SELECT current_setting('app.callback_06_recovery') AS outcome \gset
COMMIT;
DO $verify$
DECLARE worker record;
BEGIN
    IF NOT __PREVIEW__ THEN
        IF (SELECT array_agg(oid ORDER BY rolname) FROM pg_authid WHERE __CATALOG__ AND NOT rolcanlogin AND rolpassword IS NULL)
            IS DISTINCT FROM ARRAY[__ROLE_OIDS__]::oid[] THEN RAISE EXCEPTION 'Committed 06 role seal changed'; END IF;
        FOR worker IN SELECT pid FROM pg_stat_activity WHERE usesysid=ANY(ARRAY[__ROLE_OIDS__]::oid[]) AND datname=current_database() LOOP
            PERFORM pg_terminate_backend(worker.pid,1000);
        END LOOP;
        PERFORM pg_stat_clear_snapshot();
        IF EXISTS (SELECT FROM pg_stat_activity WHERE usesysid=ANY(ARRAY[__ROLE_OIDS__]::oid[])) THEN
            RAISE EXCEPTION 'Sealed original 06 role sessions did not close'; END IF;
    END IF;
END;
$verify$;
\echo :outcome
