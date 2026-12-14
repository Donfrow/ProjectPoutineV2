-- Run inside the independent installed-shaped database transaction.
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL lock_timeout='500ms';
DO $facade_install$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR NOT EXISTS (SELECT FROM pg_control_system() WHERE system_identifier::text<>'7714077369538420775'
            AND system_identifier::text=current_setting('app.native_browser_system_id',true))
        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database()
            AND oid::text=current_setting('app.native_browser_database_oid',true)) THEN
        RAISE EXCEPTION 'native Browser activation requires its exact independent clone';
    END IF;
    IF NOT pg_try_advisory_xact_lock(332040) THEN RAISE EXCEPTION 'native Browser activation migration is busy' USING ERRCODE='55P03'; END IF;
    IF NOT v2_voice.callback_local_native_arm_sealed()
        OR EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms)
        OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims) THEN
        RAISE EXCEPTION 'native Browser activation requires sealed arm prerequisites';
    END IF;
END;
$facade_install$;

SET LOCAL ROLE v2_schema_owner;
GRANT SELECT (tenant_id,station_generation,attempt_id,runtime_id,claim_role,witness_role,claim_leaf,witness_leaf,armed_at,deadline,witness_report_until)
    ON v2_voice.callback_local_station_native_arms TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,station_generation,attempt_id,runtime_id,native_request_id,browser_request_id,bound_epoch,browser_revision,deadline,enabled)
    ON v2_voice.callback_local_station_native_escrows TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,deadline) ON v2_voice.callback_local_station_native_arms TO v2_callback_enrollment_definer;
GRANT SELECT (role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after)
    ON v2_voice.callback_station_service_grants TO v2_callback_browser_link_definer;
CREATE POLICY local_native_browser_arms_read ON v2_voice.callback_local_station_native_arms FOR SELECT
    TO v2_callback_browser_link_definer,v2_callback_enrollment_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY local_native_browser_escrows_read ON v2_voice.callback_local_station_native_escrows FOR SELECT
    TO v2_callback_browser_link_definer USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
CREATE POLICY local_native_browser_grants_read ON v2_voice.callback_station_service_grants FOR SELECT
    TO v2_callback_browser_link_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND EXISTS (
        SELECT FROM v2_voice.callback_local_station_native_arms h
        WHERE (h.tenant_id,h.attempt_id,h.runtime_id)=(callback_station_service_grants.tenant_id,
            callback_station_service_grants.attempt_id,callback_station_service_grants.runtime_id)
            AND (callback_station_service_grants.role_oid,callback_station_service_grants.purpose)
                IN ((h.claim_role,'claim'),(h.witness_role,'witness'))));
RESET ROLE;

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_enrollment_qa_promoted_link() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' AS $activated_link$
DECLARE
    binding_columns constant text[] := ARRAY['browser_request_id','browser_revision','offer_digest','bound_epoch'];
BEGIN
    PERFORM set_config('app.current_tenant',OLD.tenant_id::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions m
        WHERE (m.tenant_id,m.attempt_id)=(OLD.tenant_id,OLD.attempt_id)) THEN RETURN NEW; END IF;
    IF OLD.enabled AND NOT NEW.enabled AND to_jsonb(OLD)-'enabled'=to_jsonb(NEW)-'enabled' THEN RETURN NEW; END IF;
    IF OLD.enabled AND NEW.enabled THEN
        IF SESSION_USER='v2_callback_browser_link_control' AND OLD.bound_epoch IS NULL AND NEW.bound_epoch IS NOT NULL
            AND to_jsonb(OLD)-binding_columns=to_jsonb(NEW)-binding_columns THEN RETURN NEW; END IF;
        IF SESSION_USER='v2_callback_browser_link_runtime' AND OLD.bound_epoch IS NOT NULL AND EXISTS (
            SELECT FROM v2_voice.callback_local_station_native_arms h
            WHERE (h.tenant_id,h.attempt_id,h.runtime_id)=(OLD.tenant_id,OLD.attempt_id,OLD.runtime_id) AND clock_timestamp()<h.deadline
        ) THEN
            IF OLD.checkout_at IS NULL AND NEW.checkout_at IS NOT NULL
                AND to_jsonb(OLD)-ARRAY['checkout_at','lease_digest']=to_jsonb(NEW)-ARRAY['checkout_at','lease_digest'] THEN RETURN NEW; END IF;
            IF OLD.checkout_at IS NOT NULL AND OLD.answer_at IS NULL AND NEW.answer_at IS NOT NULL
                AND to_jsonb(OLD)-ARRAY['answer_at','answer_digest']=to_jsonb(NEW)-ARRAY['answer_at','answer_digest'] THEN RETURN NEW; END IF;
            IF OLD.answer_at IS NOT NULL AND OLD.ready_at IS NULL AND NEW.ready_at IS NOT NULL
                AND to_jsonb(OLD)-ARRAY['ready_at','ready_until','claim_proof_digest']
                     =to_jsonb(NEW)-ARRAY['ready_at','ready_until','claim_proof_digest'] THEN RETURN NEW; END IF;
        END IF;
    END IF;
    RAISE EXCEPTION 'promoted Browser link mutation is outside its exact phase' USING ERRCODE='23514';
END;
$activated_link$;

CREATE OR REPLACE FUNCTION v2_voice.callback_local_native_arm_sealed()
RETURNS boolean LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $successor_seal$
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
        AND (encode(sha256(convert_to(pg_get_functiondef(p.oid),'UTF8')),'hex')='bfda1329887e780478d683fe02481335ce101b2d60d2c848cba8c17b52783865'
          OR (p.proconfig=ARRAY['search_path=pg_catalog, pg_temp','app.current_tenant=']
            AND encode(sha256(convert_to(replace(p.prosrc,E'\r',''),'UTF8')),'hex')='93f4a8f55876344258fcf2d8156c834f4ed9e7a273b1bb5da6f5f2eb12930c0e')));
$successor_seal$;
DO $successor_check$
BEGIN
    IF NOT v2_voice.callback_local_native_arm_sealed() THEN RAISE EXCEPTION 'native Browser successor proof did not match its exact pin'; END IF;
END;
$successor_check$;

CREATE FUNCTION v2_voice.pilot_activate_callback_browser_station_link(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_browser_request uuid,p_browser_revision bigint,
    p_grant uuid,p_boot uuid,p_epoch bigint,p_action text,p_lease bytea,p_digest bytea,
    p_owner_agent uuid,p_owner_session bytea,p_owner_interaction uuid
)
RETURNS TABLE(outcome text,ready_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO '' AS $browser_facade$
DECLARE
    zero_digest constant bytea := decode(repeat('00',32),'hex');
    generation uuid;
    scope record;
BEGIN
    IF SESSION_USER<>'v2_callback_browser_link_runtime' OR current_database()<>'poutine_v2'
        OR current_setting('transaction_isolation')<>'read committed' OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=zero_digest
        OR num_nonnulls(p_tenant,p_attempt,p_runtime,p_browser_request,p_grant,p_boot)<>6 OR coalesce(p_epoch,0)<=0
        OR coalesce(p_browser_revision,0)<=0 OR coalesce(p_action,'') NOT IN ('authorize','checkout','answer','ready','lease','owner-lease')
        OR (p_action='owner-lease' AND (num_nonnulls(p_owner_agent,p_owner_session,p_owner_interaction)<>3
            OR octet_length(p_owner_session) IS DISTINCT FROM 32 OR p_owner_session=zero_digest))
        OR (p_action<>'owner-lease' AND num_nonnulls(p_owner_agent,p_owner_session,p_owner_interaction)<>0)
        OR (p_action='authorize' AND p_lease IS NOT NULL)
        OR (p_action<>'authorize' AND (octet_length(p_lease) IS DISTINCT FROM 32 OR p_lease=zero_digest))
        OR (p_action IN ('answer','ready') AND (octet_length(p_digest) IS DISTINCT FROM 32 OR p_digest=zero_digest))
        OR (p_action NOT IN ('answer','ready') AND p_digest IS NOT NULL) OR (p_action='ready' AND p_digest=p_lease) THEN RETURN; END IF;

    -- Reject bad immutable selectors before taking the shared tenant lock.
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT h.station_generation INTO generation
    FROM v2_voice.callback_local_station_native_arms h
    JOIN v2_voice.callback_local_station_native_escrows e USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_intents i USING (tenant_id,attempt_id)
    WHERE (h.tenant_id,h.attempt_id,h.runtime_id,e.browser_request_id,e.browser_revision,e.bound_epoch)
        =(p_tenant,p_attempt,p_runtime,p_browser_request,p_browser_revision,p_epoch)
        AND (l.adapter_grant_id,l.adapter_boot,l.leaf_fingerprint,l.browser_request_id,l.browser_revision,l.bound_epoch)
        =(p_grant,p_boot,p_leaf,p_browser_request,p_browser_revision,p_epoch)
        AND (i.request_id,i.revision,i.offer_digest)=(l.browser_request_id,l.browser_revision,l.offer_digest)
        AND NOT e.enabled AND l.enabled AND a.enabled AND clock_timestamp()>=greatest(a.not_before,l.not_before,h.armed_at)
        AND clock_timestamp()<least(a.not_after,l.not_after,h.deadline)
        AND (p_action='authorize' OR (p_action='checkout' AND l.checkout_at IS NULL)
            OR (p_action NOT IN ('authorize','checkout') AND l.lease_digest=sha256(p_lease)))
        AND (p_action<>'answer' OR l.answer_at IS NULL OR l.answer_digest=p_digest)
        AND (p_action<>'ready' OR (l.answer_at IS NOT NULL AND (l.ready_at IS NULL OR l.claim_proof_digest=sha256(p_digest))))
        AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
            WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(h.tenant_id,h.attempt_id,h.runtime_id) AND g.enabled
            AND g.not_before=h.armed_at
            AND (g.role_oid,g.leaf_fingerprint,g.purpose,g.not_after) IN
                ((h.claim_role,h.claim_leaf,'claim',h.deadline),(h.witness_role,h.witness_leaf,'witness',h.witness_report_until)))=2
        AND (p_action<>'owner-lease' OR (i.agent_id,i.session_hash,i.interaction_id)=(p_owner_agent,p_owner_session,p_owner_interaction));
    IF NOT FOUND THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));

    -- Authority revoke takes the same tenant advisory lock before changing its row.
    PERFORM FROM v2_voice.callback_enrollment_qa_authority a
    WHERE (a.tenant_id,a.station_generation)=(p_tenant,generation) AND a.enabled
        AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after;
    IF NOT FOUND THEN RETURN; END IF;

    SELECT x.agent_id,x.session_hash,x.interaction_id,x.deadline INTO scope
    FROM v2_voice.callback_local_station_native_arms h
    JOIN v2_voice.callback_local_station_native_escrows e USING (tenant_id,station_generation,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN LATERAL v2_voice.callback_browser_station_link_current_scope(p_tenant,p_attempt,p_runtime,p_epoch,p_action='owner-lease') x ON true
    WHERE (h.tenant_id,h.station_generation,h.attempt_id,h.runtime_id,e.browser_request_id,e.browser_revision,e.bound_epoch)
        =(p_tenant,generation,p_attempt,p_runtime,p_browser_request,p_browser_revision,p_epoch)
        AND (l.adapter_grant_id,l.adapter_boot,l.leaf_fingerprint,l.browser_request_id,l.browser_revision,l.bound_epoch)
        =(p_grant,p_boot,p_leaf,p_browser_request,p_browser_revision,p_epoch)
        AND (x.browser_request_id,x.browser_revision,x.offer_digest,x.native_request_id,x.deadline)
        =(l.browser_request_id,l.browser_revision,l.offer_digest,e.native_request_id,h.deadline)
        AND NOT e.enabled AND l.enabled AND clock_timestamp()<h.deadline
        AND (p_action<>'owner-lease' OR (x.agent_id,x.session_hash,x.interaction_id)=(p_owner_agent,p_owner_session,p_owner_interaction))
        AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
            WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=(h.tenant_id,h.attempt_id,h.runtime_id) AND g.enabled
            AND g.not_before=h.armed_at AND clock_timestamp()>=g.not_before AND clock_timestamp()<g.not_after
            AND (g.role_oid,g.leaf_fingerprint,g.purpose,g.not_after) IN
                ((h.claim_role,h.claim_leaf,'claim',h.deadline),(h.witness_role,h.witness_leaf,'witness',h.witness_report_until)))=2
    FOR SHARE OF l;
    IF NOT FOUND OR NOT v2_identity.lock_agent_session(p_tenant,scope.agent_id,scope.session_hash)
        OR clock_timestamp()>=scope.deadline THEN RETURN; END IF;
    RETURN QUERY SELECT result.outcome,result.ready_until
    FROM v2_voice.callback_browser_station_link(p_leaf,p_tenant,p_attempt,p_runtime,p_browser_request,p_browser_revision,
        p_grant,p_boot,p_epoch,p_action,p_lease,p_digest) result;
END;
$browser_facade$;
ALTER FUNCTION v2_voice.pilot_activate_callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid)
    OWNER TO v2_callback_browser_link_definer;
REVOKE ALL ON FUNCTION v2_voice.pilot_activate_callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_activate_callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid)
    TO v2_callback_browser_link_runtime;

CREATE FUNCTION v2_voice.serialize_callback_local_native_browser_revoke() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $serialize_revoke$
BEGIN
    -- A direct operator UPDATE already holds the row. Never wait for the
    -- advisory lock while a claim or facade call may be waiting for the row.
    IF NOT pg_try_advisory_xact_lock(hashtextextended(OLD.tenant_id::text,963634)) THEN
        RAISE EXCEPTION 'callback native Browser revoke is busy' USING ERRCODE='55P03';
    END IF;
    RETURN NEW;
END;
$serialize_revoke$;
ALTER FUNCTION v2_voice.serialize_callback_local_native_browser_revoke() OWNER TO v2_schema_owner;
REVOKE ALL ON FUNCTION v2_voice.serialize_callback_local_native_browser_revoke() FROM PUBLIC;
CREATE TRIGGER serialize_callback_local_native_browser_revoke BEFORE UPDATE OF enabled ON v2_voice.callback_enrollment_qa_authority
    FOR EACH ROW WHEN (OLD.enabled AND NOT NEW.enabled) EXECUTE FUNCTION v2_voice.serialize_callback_local_native_browser_revoke();

CREATE OR REPLACE FUNCTION v2_voice.revoke_callback_local_station_native_grants()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $revoke_successor$
BEGIN
    UPDATE v2_voice.callback_station_service_grants g SET enabled=false
    FROM v2_voice.callback_local_station_native_arms h
    WHERE (h.tenant_id,h.station_generation)=(OLD.tenant_id,OLD.station_generation)
        AND (g.tenant_id,g.attempt_id,g.runtime_id)=(h.tenant_id,h.attempt_id,h.runtime_id) AND g.enabled
        AND (g.role_oid,g.leaf_fingerprint,g.purpose) IN ((h.claim_role,h.claim_leaf,'claim'),(h.witness_role,h.witness_leaf,'witness'))
        AND (g.purpose='claim' OR NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c
            WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.deadline)=(h.tenant_id,h.attempt_id,h.runtime_id,h.deadline)
                AND c.settled_at IS NULL));
    RETURN NEW;
END;
$revoke_successor$;
