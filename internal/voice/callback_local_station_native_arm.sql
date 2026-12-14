-- Run in a caller-owned READ COMMITTED transaction on the independent installed-shaped clone.
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL lock_timeout='500ms';
DO $arm_preflight$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM pg_control_system() WHERE system_identifier::text<>'7714077369538420775'
            AND system_identifier::text=current_setting('app.native_arm_system_id',true))
        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database()
            AND oid::text=current_setting('app.native_arm_database_oid',true)) THEN
        RAISE EXCEPTION 'native Station arm requires its exact independent clone';
    END IF;
    IF NOT pg_try_advisory_xact_lock(332040) THEN
        RAISE EXCEPTION 'native Station arm migration is busy' USING ERRCODE='55P03';
    END IF;
    IF NOT EXISTS (SELECT FROM pg_proc p WHERE p.oid='v2_voice.prepare_local_callback_station_native_escrow(uuid,uuid,uuid)'::regprocedure
        AND p.proowner='v2_schema_owner'::regrole AND NOT p.prosecdef
        AND encode(sha256(convert_to(replace(p.prosrc,E'\r',''),'UTF8')),'hex')='ed25c6d7c71cb32711dd35a2af2f6924c06f1b2e5e01e6a9270d8952d1daacb6')
        OR NOT EXISTS (SELECT FROM pg_class c WHERE c.oid='v2_voice.callback_local_station_native_escrows'::regclass
            AND c.relowner='v2_schema_owner'::regrole AND c.relrowsecurity AND c.relforcerowsecurity)
        OR NOT EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install WHERE version=1
            AND wrapper_sha256='4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d'
            AND guard_sha256='92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261')
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_binding_install WHERE version=1
            AND wrapper_sha256='b629c8d39bcf7acfe513ca4026eda30d0839a0a2504ee4973507f11cfef8fa60'
            AND epoch_sha256='80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d')
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims) THEN
        RAISE EXCEPTION 'native Station arm requires its sealed escrow prerequisites';
    END IF;
END;
$arm_preflight$;

SET LOCAL ROLE v2_schema_owner;
CREATE TABLE v2_voice.callback_local_station_native_arms (
    tenant_id uuid NOT NULL,
    station_generation uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    claim_role oid NOT NULL,
    witness_role oid NOT NULL,
    claim_leaf bytea NOT NULL,
    witness_leaf bytea NOT NULL,
    armed_at timestamptz NOT NULL,
    deadline timestamptz NOT NULL,
    witness_report_until timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,station_generation),
    UNIQUE (tenant_id,runtime_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_local_station_native_escrows(tenant_id,attempt_id),
    CHECK (claim_role<>witness_role AND claim_leaf<>witness_leaf
        AND octet_length(claim_leaf)=32 AND octet_length(witness_leaf)=32),
    CHECK (isfinite(armed_at) AND isfinite(deadline) AND isfinite(witness_report_until)
        AND armed_at<deadline AND deadline<=witness_report_until)
);
ALTER TABLE v2_voice.callback_local_station_native_arms ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_local_station_native_arms FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_local_station_native_arms FROM PUBLIC;
CREATE TRIGGER preserve_callback_local_station_native_arm BEFORE UPDATE OR DELETE OR TRUNCATE
    ON v2_voice.callback_local_station_native_arms FOR EACH STATEMENT
    EXECUTE FUNCTION v2_voice.preserve_callback_local_station_native_escrow();
RESET ROLE;

CREATE FUNCTION v2_voice.callback_local_native_arm_sealed()
RETURNS boolean LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $arm_sealed$
    SELECT (SELECT count(*) FROM pg_authid WHERE rolname IN
        ('v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_browser_link_runtime')
        AND rolpassword IS NULL AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))=3
      AND NOT EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member)
        WHERE r.rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_browser_link_runtime'))
      AND NOT has_function_privilege('v2_callback_browser_link_runtime','v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)','EXECUTE')
      AND NOT has_function_privilege('v2_callback_browser_link_control','v2_voice.advance_callback_browser_link_epoch(uuid)','EXECUTE')
      AND NOT has_function_privilege('v2_routing','v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE')
      AND EXISTS (SELECT FROM pg_trigger t JOIN pg_proc p ON p.oid=t.tgfoid
        WHERE t.tgrelid='v2_voice.callback_browser_station_links'::regclass AND t.tgname='preserve_callback_enrollment_promoted_link'
        AND t.tgenabled='O' AND t.tgtype=19 AND t.tgqual IS NULL AND t.tgnargs=0
        AND p.oid='v2_voice.preserve_callback_enrollment_qa_promoted_link()'::regprocedure AND p.prosecdef
        AND p.proowner='v2_callback_enrollment_definer'::regrole
        AND encode(sha256(convert_to(pg_get_functiondef(p.oid),'UTF8')),'hex')='bfda1329887e780478d683fe02481335ce101b2d60d2c848cba8c17b52783865');
$arm_sealed$;
ALTER FUNCTION v2_voice.callback_local_native_arm_sealed() OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.callback_local_native_arm_sealed() FROM PUBLIC;
DO $arm_seal_check$
BEGIN
    IF NOT v2_voice.callback_local_native_arm_sealed() THEN
        RAISE EXCEPTION 'native Station grant-only arm requires sealed actors and Browser proof';
    END IF;
END;
$arm_seal_check$;

CREATE FUNCTION v2_voice.arm_local_callback_station_native_escrow(p_tenant uuid,p_generation uuid,p_attempt uuid)
RETURNS text LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $arm$
DECLARE
    zero_id constant uuid := '00000000-0000-0000-0000-000000000000';
    claim_role constant oid := 'v2_callback_station_service_executor'::regrole::oid;
    witness_role constant oid := 'v2_callback_station_witness'::regrole::oid;
    authority record;
    bound record;
    sampled_now timestamptz;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed'
        OR (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
        OR zero_id IN (coalesce(p_tenant,zero_id),coalesce(p_generation,zero_id),coalesce(p_attempt,zero_id)) THEN RETURN NULL; END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_escrows e
        WHERE (e.tenant_id,e.station_generation,e.attempt_id)=(p_tenant,p_generation,p_attempt) AND NOT e.enabled) THEN RETURN NULL; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    IF EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms h
        WHERE (h.tenant_id,h.station_generation,h.attempt_id)=(p_tenant,p_generation,p_attempt)) THEN RETURN 'replayed'; END IF;
    SELECT a.* INTO authority FROM v2_voice.callback_enrollment_qa_authority a
    WHERE (a.tenant_id,a.station_generation)=(p_tenant,p_generation) AND a.enabled FOR SHARE OF a;
    IF NOT FOUND OR NOT v2_voice.callback_local_native_arm_sealed() THEN RETURN NULL; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);

    SELECT h.runtime_id,h.deadline,h.witness_report_until,h.native_request_id,e.agent_id,e.session_hash,
        greatest(authority.not_before,p.not_before,l.not_before,h.prepared_at) AS not_before
    INTO bound
    FROM v2_voice.callback_local_station_native_escrows h
    JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation,attempt_id)
    JOIN v2_voice.callback_enrollment_qa_source_plans p USING (tenant_id,station_generation,runtime_id)
    JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_link_epochs epoch USING (tenant_id)
    JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(e.tenant_id,e.binding,e.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(e.tenant_id,e.binding,e.queue_id,e.observation_id)
    JOIN LATERAL v2_voice.callback_browser_station_link_current(h.tenant_id,h.attempt_id,h.runtime_id,h.bound_epoch) x ON true
    WHERE (h.tenant_id,h.station_generation,h.attempt_id)=(p_tenant,p_generation,p_attempt) AND NOT h.enabled
        AND (h.browser_request_id,h.browser_revision,h.bound_epoch)=(l.browser_request_id,l.browser_revision,l.bound_epoch)
        AND (h.native_request_id,h.browser_request_id,h.browser_revision,h.deadline)=(x.native_request_id,x.browser_request_id,x.browser_revision,x.deadline)
        AND (m.deadline,r.deadline,e.deadline,l.not_after)=(h.deadline,h.deadline,h.deadline,h.deadline)
        AND h.witness_report_until=least(authority.not_after,p.not_after)
        AND (e.binding,e.queue_id,e.observation_id,e.voice_pod,e.switch_core,e.adapter_boot,e.launcher_leaf,e.adapter_leaf,e.claim_leaf,e.witness_leaf)
           =(authority.binding,authority.queue_id,authority.observation_id,authority.voice_pod,authority.switch_core,
             authority.adapter_boot,authority.launcher_leaf,authority.adapter_leaf,authority.claim_leaf,authority.witness_leaf)
        AND (v.binding,v.queue_id,v.observation_id,v.switch_core,v.adapter_boot)=(e.binding,e.queue_id,e.observation_id,e.switch_core,e.adapter_boot)
        AND (r.agent_id,r.session_hash,r.interaction_id,r.request_id,r.offer_revision+1)=(e.agent_id,e.session_hash,e.interaction_id,p.reserve_request_id,e.reserved_revision)
        AND (x.agent_id,x.session_hash,x.interaction_id,x.browser_revision)=(e.agent_id,e.session_hash,e.interaction_id,e.reserved_revision)
        AND (l.adapter_grant_id,l.adapter_boot,l.leaf_fingerprint)=(p.adapter_grant_id,e.adapter_boot,e.adapter_leaf)
        AND (i.request_id,i.token_digest)=(p.native_request_id,p.token_digest)
        AND l.enabled AND l.bound_epoch=epoch.epoch AND epoch.control_role_oid='v2_callback_browser_link_control'::regrole::oid
        AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL
        AND i.enabled AND i.claim_mode='browser' AND i.evidence_version=2 AND i.claimed_at IS NULL
        AND r.state='reserved' AND x.claim_issued_at IS NULL AND v.retired_at IS NULL AND v.drained_at IS NULL
        AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
        AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
        AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants g
            WHERE (g.tenant_id,g.attempt_id)=(h.tenant_id,h.attempt_id))
    FOR SHARE OF r,v,i,l,epoch,b,o;
    IF NOT FOUND THEN RETURN NULL; END IF;
    sampled_now := clock_timestamp();
    IF sampled_now<bound.not_before OR sampled_now>=bound.deadline THEN RETURN NULL; END IF;

    BEGIN
        INSERT INTO v2_voice.callback_local_station_native_arms VALUES
            (p_tenant,p_generation,p_attempt,bound.runtime_id,claim_role,witness_role,
             authority.claim_leaf,authority.witness_leaf,sampled_now,bound.deadline,bound.witness_report_until);
        INSERT INTO v2_voice.callback_station_service_grants
            (role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after)
        VALUES (claim_role,authority.claim_leaf,p_tenant,p_attempt,bound.runtime_id,'claim',true,sampled_now,bound.deadline),
               (witness_role,authority.witness_leaf,p_tenant,p_attempt,bound.runtime_id,'witness',true,sampled_now,bound.witness_report_until);
        IF NOT v2_identity.lock_agent_session(p_tenant,bound.agent_id,bound.session_hash)
            OR NOT v2_voice.callback_local_native_arm_sealed()
            OR clock_timestamp()<sampled_now OR clock_timestamp()>=bound.deadline THEN RAISE SQLSTATE 'P1042'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1042' OR unique_violation THEN RETURN NULL;
    END;
    RETURN 'armed';
END;
$arm$;
ALTER FUNCTION v2_voice.arm_local_callback_station_native_escrow(uuid,uuid,uuid) OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.arm_local_callback_station_native_escrow(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.arm_local_callback_station_native_escrow(uuid,uuid,uuid) TO v2_bootstrap;

-- The pre-existing authority revoke disables the Browser link. This successor
-- trigger runs in the same transaction and retains both grants as disabled history.
CREATE FUNCTION v2_voice.revoke_callback_local_station_native_grants()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $revoke_grants$
BEGIN
    UPDATE v2_voice.callback_station_service_grants g SET enabled=false
    FROM v2_voice.callback_local_station_native_arms h
    WHERE (h.tenant_id,h.station_generation)=(OLD.tenant_id,OLD.station_generation)
        AND (g.tenant_id,g.attempt_id,g.runtime_id)=(h.tenant_id,h.attempt_id,h.runtime_id) AND g.enabled
        AND (g.role_oid,g.leaf_fingerprint,g.purpose) IN ((h.claim_role,h.claim_leaf,'claim'),(h.witness_role,h.witness_leaf,'witness'));
    RETURN NEW;
END;
$revoke_grants$;
ALTER FUNCTION v2_voice.revoke_callback_local_station_native_grants() OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.revoke_callback_local_station_native_grants() FROM PUBLIC;
CREATE TRIGGER revoke_callback_local_station_native_arm AFTER UPDATE OF enabled ON v2_voice.callback_enrollment_qa_authority
    FOR EACH ROW WHEN (OLD.enabled AND NOT NEW.enabled) EXECUTE FUNCTION v2_voice.revoke_callback_local_station_native_grants();
