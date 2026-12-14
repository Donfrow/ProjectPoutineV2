-- Run in a caller-owned transaction on an independent installed-shaped clone.
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL lock_timeout='500ms';

DO $escrow_preflight$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM pg_control_system() WHERE system_identifier::text<>'7714077369538420775'
            AND system_identifier::text=current_setting('app.native_escrow_system_id',true))
        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database()
            AND oid::text=current_setting('app.native_escrow_database_oid',true)) THEN
        RAISE EXCEPTION 'native Station escrow requires its exact independent clone';
    END IF;
    IF NOT pg_try_advisory_xact_lock(332040) THEN
        RAISE EXCEPTION 'native Station escrow migration is busy' USING ERRCODE='55P03';
    END IF;
    IF NOT EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install WHERE version=1
        AND wrapper_sha256='4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d'
        AND checks_sha256='230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6'
        AND guard_sha256='92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261')
      OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install WHERE version=1
        AND wrapper_sha256='4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4'
        AND inputs_sha256='18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4')
      OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1
        AND wrapper_sha256='fdbba140f1304bce8482c2be2bb91db609c8280626fb806286ac4fafc58c3084'
        AND preparation_sha256='14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71'
        AND promotion_sha256='adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc')
      OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_binding_install WHERE version=1
        AND wrapper_sha256='b629c8d39bcf7acfe513ca4026eda30d0839a0a2504ee4973507f11cfef8fa60'
        AND epoch_sha256='80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d')
      OR EXISTS (SELECT FROM (VALUES
        ('v2_voice.preserve_callback_enrollment_qa_promoted_link()','bfda1329887e780478d683fe02481335ce101b2d60d2c848cba8c17b52783865'),
        ('v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','d60524c5fba81fd8d6ab84d29db9f71627d021c389bdd573966ed34cf6e70ec0'),
        ('v2_voice.callback_browser_station_link_current(uuid,uuid,uuid,bigint)','5a963ded822d20a5a4e706f7996bf911587cf28c0cb7afb952cdd7a7f382909a'),
        ('v2_voice.callback_browser_station_link_current_scope(uuid,uuid,uuid,bigint,boolean)','13294a16c4b6f602124c11179f8ad4157294a97b696d4d18d462dac7b3683efd')
      ) AS expected(signature,digest) WHERE expected.digest IS DISTINCT FROM
          encode(sha256(convert_to(pg_get_functiondef(to_regprocedure(expected.signature)::oid),'UTF8')),'hex'))
      OR NOT EXISTS (SELECT FROM pg_trigger WHERE tgrelid='v2_voice.callback_browser_station_links'::regclass
        AND tgname='preserve_callback_enrollment_promoted_link' AND tgenabled='O'
        AND tgfoid='v2_voice.preserve_callback_enrollment_qa_promoted_link()'::regprocedure
        AND tgtype=19 AND tgqual IS NULL AND tgnargs=0)
      OR has_function_privilege('v2_routing','v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE')
      OR has_function_privilege('v2_callback_browser_link_control','v2_voice.advance_callback_browser_link_epoch(uuid)','EXECUTE')
      OR has_function_privilege('v2_callback_browser_link_runtime','v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)','EXECUTE')
      OR (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness')
        AND rolpassword IS NULL AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))<>2
      OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles role ON role.oid IN (m.roleid,m.member)
        WHERE role.rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness'))
      OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
      OR EXISTS (SELECT FROM v2_voice.callback_station_claims) THEN
        RAISE EXCEPTION 'native Station escrow requires exact sealed callback prerequisites';
    END IF;
END;
$escrow_preflight$;

SET LOCAL ROLE v2_schema_owner;

CREATE TABLE v2_voice.callback_local_station_native_escrows (
    tenant_id uuid NOT NULL,
    station_generation uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    native_request_id uuid NOT NULL,
    browser_request_id uuid NOT NULL,
    bound_epoch bigint NOT NULL CHECK (bound_epoch>0),
    browser_revision bigint NOT NULL CHECK (browser_revision>1),
    deadline timestamptz NOT NULL,
    witness_report_until timestamptz NOT NULL,
    prepared_at timestamptz NOT NULL,
    enabled boolean NOT NULL DEFAULT false CHECK (NOT enabled),
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,station_generation),
    UNIQUE (tenant_id,runtime_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_enrollment_qa_promotions(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,station_generation,runtime_id)
        REFERENCES v2_voice.callback_enrollment_qa_source_plans(tenant_id,station_generation,runtime_id),
    CHECK (isfinite(prepared_at) AND isfinite(deadline) AND isfinite(witness_report_until)
        AND prepared_at<deadline AND deadline<=witness_report_until),
    CHECK (native_request_id<>browser_request_id)
);
ALTER TABLE v2_voice.callback_local_station_native_escrows ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_local_station_native_escrows FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_local_station_native_escrows FROM PUBLIC;

CREATE FUNCTION v2_voice.preserve_callback_local_station_native_escrow()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $escrow_retention$
BEGIN
    RAISE EXCEPTION 'native Station escrow receipts are immutable' USING ERRCODE='23514';
END;
$escrow_retention$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_local_station_native_escrow() FROM PUBLIC;
CREATE TRIGGER preserve_callback_local_station_native_escrow BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_local_station_native_escrows FOR EACH STATEMENT
    EXECUTE FUNCTION v2_voice.preserve_callback_local_station_native_escrow();
RESET ROLE;

CREATE FUNCTION v2_voice.prepare_local_callback_station_native_escrow(p_tenant uuid,p_generation uuid,p_attempt uuid)
RETURNS text LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $escrow_prepare$
DECLARE
    zero_id constant uuid := '00000000-0000-0000-0000-000000000000';
    authority record;
    bound record;
    sampled_now timestamptz;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed'
        OR (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
        OR zero_id IN (coalesce(p_tenant,zero_id),coalesce(p_generation,zero_id),coalesce(p_attempt,zero_id)) THEN
        RETURN NULL;
    END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions m
        WHERE (m.tenant_id,m.station_generation,m.attempt_id)=(p_tenant,p_generation,p_attempt)) THEN
        RETURN NULL;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    IF EXISTS (SELECT FROM v2_voice.callback_local_station_native_escrows h
        WHERE (h.tenant_id,h.station_generation,h.attempt_id)=(p_tenant,p_generation,p_attempt)) THEN
        RETURN 'replayed';
    END IF;

    -- Revocation takes this row before disabling the Browser link.
    SELECT a.* INTO authority FROM v2_voice.callback_enrollment_qa_authority a
    WHERE (a.tenant_id,a.station_generation)=(p_tenant,p_generation) AND a.enabled
        AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after
    FOR SHARE OF a;
    IF NOT FOUND OR (SELECT count(*) FROM pg_authid
        WHERE rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness') AND rolpassword IS NULL
        AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))<>2
        OR EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles role ON role.oid IN (m.roleid,m.member)
            WHERE role.rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness')) THEN
        RETURN NULL;
    END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT m.runtime_id,m.deadline,l.browser_request_id,l.browser_revision,l.bound_epoch,p.native_request_id,e.agent_id,e.session_hash,
        greatest(authority.not_before,p.not_before,l.not_before) AS not_before,
        least(authority.not_after,p.not_after) AS witness_report_until
    INTO bound
    FROM v2_voice.callback_enrollment_qa_promotions m
    JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,attempt_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_source_plans p USING (tenant_id,station_generation,runtime_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs epoch USING (tenant_id)
    JOIN v2_voice.callback_browser_intents browser USING (tenant_id,attempt_id)
    JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(e.tenant_id,e.binding,e.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(e.tenant_id,e.binding,e.queue_id,e.observation_id)
    JOIN LATERAL v2_voice.callback_browser_station_link_current(m.tenant_id,m.attempt_id,m.runtime_id,l.bound_epoch) current_scope ON true
    WHERE (m.tenant_id,m.station_generation,m.attempt_id)=(p_tenant,p_generation,p_attempt)
        AND (e.binding,e.queue_id,e.observation_id,e.voice_pod,e.switch_core,e.adapter_boot,e.launcher_leaf,e.adapter_leaf,e.claim_leaf,e.witness_leaf)
           =(authority.binding,authority.queue_id,authority.observation_id,authority.voice_pod,authority.switch_core,
             authority.adapter_boot,authority.launcher_leaf,authority.adapter_leaf,authority.claim_leaf,authority.witness_leaf)
        AND (v.binding,v.queue_id,v.observation_id,v.switch_core,v.adapter_boot)
           =(e.binding,e.queue_id,e.observation_id,e.switch_core,e.adapter_boot)
        AND (r.binding,r.queue_id,r.interaction_id,r.agent_id,r.session_hash,r.request_id,r.offer_revision+1,r.deadline)
           =(e.binding,e.queue_id,e.interaction_id,e.agent_id,e.session_hash,p.reserve_request_id,e.reserved_revision,e.deadline)
        AND (p.interaction_id,p.agent_id,p.prepare_request_id)=(e.interaction_id,e.agent_id,e.request_id)
        AND (l.adapter_grant_id,l.adapter_boot,l.leaf_fingerprint)=(p.adapter_grant_id,e.adapter_boot,e.adapter_leaf)
        AND (l.browser_request_id,l.browser_revision,l.offer_digest)=(browser.request_id,browser.revision,browser.offer_digest)
        AND (current_scope.interaction_id,current_scope.agent_id,current_scope.session_hash,current_scope.browser_revision,
            current_scope.browser_request_id,current_scope.deadline,current_scope.native_request_id)
           =(e.interaction_id,e.agent_id,e.session_hash,e.reserved_revision,l.browser_request_id,e.deadline,p.native_request_id)
        AND (i.request_id,i.token_digest)=(p.native_request_id,p.token_digest)
        AND l.enabled AND l.bound_epoch=epoch.epoch AND epoch.control_role_oid='v2_callback_browser_link_control'::regrole::oid
        AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL
        AND i.enabled AND i.claim_mode='browser' AND i.evidence_version=2 AND i.claimed_at IS NULL
        AND current_scope.claim_issued_at IS NULL AND r.state='reserved' AND m.deadline=e.deadline AND l.not_after=m.deadline
        AND l.browser_request_id NOT IN (p.reserve_request_id,p.prepare_request_id,p.native_request_id)
        AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled
        AND b.local_callback_offers AND b.local_callback_reservations
        AND o.opened_at IS NOT NULL AND o.retired_at IS NULL AND v.retired_at IS NULL AND v.drained_at IS NULL
        AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants g
            WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(m.tenant_id,m.attempt_id,m.runtime_id))
        AND clock_timestamp()>=p.not_before AND m.deadline<=least(authority.not_after,p.not_after)
    FOR SHARE OF r,i,l,v,b,o,epoch,browser;
    IF NOT FOUND THEN RETURN NULL; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<bound.not_before OR sampled_now>=bound.deadline THEN RETURN NULL; END IF;

    BEGIN
        INSERT INTO v2_voice.callback_local_station_native_escrows
            (tenant_id,station_generation,attempt_id,runtime_id,native_request_id,browser_request_id,
             bound_epoch,browser_revision,deadline,witness_report_until,prepared_at)
        VALUES (p_tenant,p_generation,p_attempt,bound.runtime_id,bound.native_request_id,bound.browser_request_id,
             bound.bound_epoch,bound.browser_revision,bound.deadline,bound.witness_report_until,sampled_now);
        IF NOT v2_identity.lock_agent_session(p_tenant,bound.agent_id,bound.session_hash)
            OR clock_timestamp()<sampled_now OR clock_timestamp()>=bound.deadline THEN RAISE SQLSTATE 'P1040'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1040' OR unique_violation THEN
        RETURN NULL;
    END;
    RETURN 'prepared';
END;
$escrow_prepare$;
REVOKE ALL ON FUNCTION v2_voice.prepare_local_callback_station_native_escrow(uuid,uuid,uuid) FROM PUBLIC;
ALTER FUNCTION v2_voice.prepare_local_callback_station_native_escrow(uuid,uuid,uuid) OWNER TO v2_schema_owner;
GRANT EXECUTE ON FUNCTION v2_voice.prepare_local_callback_station_native_escrow(uuid,uuid,uuid) TO v2_bootstrap;
