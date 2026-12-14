-- Apply after the preparation and sealed Browser Station modules in one
-- disposable transaction. The installed release needs its own target wrapper.
DO $promotion_scope$
BEGIN
    IF current_database() !~ '^ppv2_enrollment_qa_[a-f0-9]{12}$'
        OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT count(*) FROM pg_catalog.pg_authid
            WHERE rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness')
              AND NOT rolcanlogin AND rolpassword IS NULL)<>2
        OR has_function_privilege('v2_routing',
            'v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE') THEN
        RAISE EXCEPTION 'callback enrollment promotion requires its disposable sealed database';
    END IF;
END;
$promotion_scope$;

CREATE TABLE v2_voice.callback_enrollment_qa_source_plans (
    tenant_id uuid NOT NULL,
    station_generation uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    reserve_request_id uuid NOT NULL,
    prepare_request_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    native_request_id uuid NOT NULL,
    adapter_grant_id uuid NOT NULL,
    token_digest bytea NOT NULL,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,station_generation),
    UNIQUE (tenant_id,station_generation,runtime_id),
    FOREIGN KEY (tenant_id,station_generation)
        REFERENCES v2_voice.callback_enrollment_qa_authority(tenant_id,station_generation),
    CHECK ('00000000-0000-0000-0000-000000000000' NOT IN (tenant_id,station_generation,interaction_id,agent_id,
        reserve_request_id,prepare_request_id,runtime_id,native_request_id,adapter_grant_id)),
    CHECK (reserve_request_id NOT IN (prepare_request_id,native_request_id) AND prepare_request_id<>native_request_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after),
    CHECK (octet_length(token_digest)=32 AND token_digest<>decode(repeat('00',32),'hex'))
);

CREATE TABLE v2_voice.callback_enrollment_qa_promotions (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    station_generation uuid NOT NULL,
    runtime_id uuid NOT NULL,
    deadline timestamptz NOT NULL,
    promoted_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,station_generation),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_enrollment_qa_receipts(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,station_generation,runtime_id)
        REFERENCES v2_voice.callback_enrollment_qa_source_plans(tenant_id,station_generation,runtime_id),
    FOREIGN KEY (tenant_id,attempt_id,runtime_id)
        REFERENCES v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_browser_station_links(tenant_id,attempt_id),
    CHECK (isfinite(promoted_at) AND isfinite(deadline) AND promoted_at<deadline)
);

DO $promotion_policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_enrollment_qa_source_plans'::regclass,
        'v2_voice.callback_enrollment_qa_promotions'::regclass] LOOP
        EXECUTE format('ALTER TABLE %s OWNER TO v2_schema_owner',relation);
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',relation);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',relation);
        EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing,v2_callback_enrollment_executor_qa',relation);
        EXECUTE format('CREATE TRIGGER preserve_callback_promotion BEFORE UPDATE OR DELETE ON %s
            FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_enrollment_qa()',relation);
        EXECUTE format('CREATE TRIGGER preserve_callback_promotion_truncate BEFORE TRUNCATE ON %s
            FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_enrollment_qa()',relation);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_enrollment_qa_source_plans'::regclass,
        'v2_voice.callback_enrollment_qa_promotions'::regclass,'v2_voice.callback_station_runtimes'::regclass,
        'v2_voice.callback_browser_link_epochs'::regclass,'v2_voice.callback_browser_station_links'::regclass] LOOP
        EXECUTE format('CREATE POLICY enrollment_promotion_read ON %s FOR SELECT TO v2_callback_enrollment_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_enrollment_qa_promotions'::regclass,
        'v2_voice.callback_station_runtimes'::regclass,'v2_voice.callback_station_service_intents'::regclass,
        'v2_voice.callback_browser_station_links'::regclass] LOOP
        EXECUTE format('CREATE POLICY enrollment_promotion_insert ON %s FOR INSERT TO v2_callback_enrollment_definer
            WITH CHECK (%s)',relation,tenant_scope);
    END LOOP;
END;
$promotion_policies$;

GRANT SELECT ON v2_voice.callback_enrollment_qa_source_plans,v2_voice.callback_enrollment_qa_promotions
    TO v2_callback_enrollment_definer;
GRANT INSERT (tenant_id,attempt_id,station_generation,runtime_id,deadline,promoted_at)
    ON v2_voice.callback_enrollment_qa_promotions TO v2_callback_enrollment_definer;
GRANT SELECT (request_id) ON v2_voice.callback_reservations TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,epoch,control_role_oid) ON v2_voice.callback_browser_link_epochs TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,retired_at,drained_at),
    INSERT (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,opened_at),
    UPDATE (retired_at) ON v2_voice.callback_station_runtimes TO v2_callback_enrollment_definer;
CREATE POLICY enrollment_promotion_runtime_lock ON v2_voice.callback_station_runtimes
    FOR UPDATE TO v2_callback_enrollment_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid) WITH CHECK (false);
GRANT INSERT (tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled,evidence_version,claim_mode)
    ON v2_voice.callback_station_service_intents TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,enabled,not_before,not_after),
    INSERT (tenant_id,attempt_id,runtime_id,adapter_grant_id,adapter_boot,leaf_fingerprint,enabled,not_before,not_after),
    UPDATE (enabled) ON v2_voice.callback_browser_station_links TO v2_callback_enrollment_definer;
CREATE POLICY enrollment_promotion_disable_link ON v2_voice.callback_browser_station_links
    FOR UPDATE TO v2_callback_enrollment_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND enabled)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND NOT enabled);

CREATE FUNCTION v2_voice.pilot_lookup_callback_station_enrollment(
    p_leaf bytea,p_tenant uuid,p_generation uuid,p_pod uuid,p_core uuid,p_adapter_boot uuid)
RETURNS TABLE(attempt_id uuid)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $lookup$
BEGIN
    IF SESSION_USER<>'v2_callback_enrollment_executor_qa' OR current_setting('transaction_isolation')<>'read committed'
        OR octet_length(p_leaf) IS DISTINCT FROM 32 THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    RETURN QUERY
    SELECT r.attempt_id
    FROM v2_voice.callback_enrollment_qa_authority a
    JOIN v2_voice.callback_enrollment_qa_source_plans p USING (tenant_id,station_generation)
    JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(a.tenant_id,a.binding,a.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(a.tenant_id,a.binding,a.queue_id,a.observation_id)
    JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.binding,r.queue_id,r.interaction_id,r.agent_id,r.request_id)
        =(a.tenant_id,a.binding,a.queue_id,p.interaction_id,p.agent_id,p.reserve_request_id)
    WHERE (a.tenant_id,a.station_generation,a.voice_pod,a.switch_core,a.adapter_boot,a.launcher_leaf)=
        (p_tenant,p_generation,p_pod,p_core,p_adapter_boot,p_leaf)
      AND a.enabled AND r.state='reserved' AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled
      AND b.local_callback_offers AND b.local_callback_reservations AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
      AND clock_timestamp()>=greatest(a.not_before,p.not_before) AND clock_timestamp()<r.deadline
      AND r.deadline<=least(a.not_after,p.not_after)
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c
          WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id));
END;
$lookup$;

CREATE FUNCTION v2_voice.pilot_promote_callback_station_enrollment(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_request uuid,p_generation uuid,p_pod uuid,p_core uuid,p_adapter_boot uuid)
RETURNS TABLE(outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $promote$
DECLARE
    scope record;
    promoted_time timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_enrollment_executor_qa' OR current_setting('transaction_isolation')<>'read committed'
        OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_attempt IS NULL OR p_request IS NULL THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority a
        JOIN v2_voice.callback_enrollment_qa_source_plans p USING (tenant_id,station_generation)
        JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation)
        WHERE (a.tenant_id,a.station_generation,a.voice_pod,a.switch_core,a.adapter_boot,a.launcher_leaf,
            e.attempt_id,e.request_id,p.prepare_request_id)=
            (p_tenant,p_generation,p_pod,p_core,p_adapter_boot,p_leaf,p_attempt,p_request,p_request)) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));

    -- A replay is an inert historical acknowledgment even after cancellation or revocation.
    IF EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions m
        WHERE (m.tenant_id,m.attempt_id,m.station_generation)=(p_tenant,p_attempt,p_generation)) THEN
        RETURN QUERY SELECT 'replayed'::text;
        RETURN;
    END IF;

    SELECT e.binding,e.queue_id,e.observation_id,e.agent_id,e.session_hash,e.deadline,e.adapter_leaf,
        p.runtime_id,p.native_request_id,p.adapter_grant_id,p.token_digest,
        greatest(a.not_before,p.not_before,e.prepared_at) AS not_before
    INTO scope
    FROM v2_voice.callback_enrollment_qa_authority a
    JOIN v2_voice.callback_enrollment_qa_source_plans p USING (tenant_id,station_generation)
    JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation)
    JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(a.tenant_id,a.binding,a.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(a.tenant_id,a.binding,a.queue_id,a.observation_id)
    JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id)=(e.tenant_id,e.attempt_id)
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
    JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding,q.queue_id,q.source_task)=
        (i.tenant_id,i.id,r.binding,r.queue_id,i.callback_source_id)
    JOIN v2_routing.interactions src ON (src.tenant_id,src.id,src.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
    JOIN v2_routing.queue_members m ON (m.tenant_id,m.queue_id,m.agent_id)=(r.tenant_id,r.queue_id,r.agent_id)
    JOIN v2_routing.agent_state s ON (s.tenant_id,s.agent_id)=(r.tenant_id,r.agent_id)
    JOIN v2_voice.callback_browser_link_epochs ep ON ep.tenant_id=r.tenant_id
    WHERE (a.tenant_id,a.station_generation,a.voice_pod,a.switch_core,a.adapter_boot,a.launcher_leaf)=
          (p_tenant,p_generation,p_pod,p_core,p_adapter_boot,p_leaf)
      AND (e.binding,e.queue_id,e.observation_id,e.voice_pod,e.switch_core,e.adapter_boot,e.launcher_leaf,
            e.adapter_leaf,e.claim_leaf,e.witness_leaf)=
          (a.binding,a.queue_id,a.observation_id,a.voice_pod,a.switch_core,a.adapter_boot,a.launcher_leaf,
            a.adapter_leaf,a.claim_leaf,a.witness_leaf)
      AND (e.attempt_id,e.request_id,p.prepare_request_id)=(p_attempt,p_request,p_request)
      AND (p.interaction_id,p.agent_id,p.reserve_request_id)=(r.interaction_id,r.agent_id,r.request_id)
      AND (r.interaction_id,r.agent_id,r.session_hash,r.deadline,r.offer_revision+1)=
          (e.interaction_id,e.agent_id,e.session_hash,e.deadline,e.reserved_revision)
      AND (i.state,i.work_kind,i.assigned_agent_id,i.revision)=('callback_reserved','callback',r.agent_id,e.reserved_revision)
      AND r.state='reserved' AND i.external_id='callback:'||q.id::text
      AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
      AND src.state='callback_converted' AND src.work_kind='standard' AND src.external_id='voice:'||q.call_id::text
      AND s.available AND ep.epoch>0 AND ep.control_role_oid='v2_callback_browser_link_control'::regrole::oid
      AND a.enabled AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled
      AND b.local_callback_offers AND b.local_callback_reservations
      AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
      AND r.deadline<=least(a.not_after,p.not_after) AND clock_timestamp()<r.deadline
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c
          WHERE (c.tenant_id,c.attempt_id)=(p_tenant,p_attempt))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes v
          WHERE v.tenant_id=p_tenant AND (v.runtime_id=p.runtime_id OR
              (v.binding=a.binding AND v.retired_at IS NULL AND v.drained_at IS NULL)))
      AND (SELECT count(*) FROM pg_catalog.pg_roles
          WHERE rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness') AND NOT rolcanlogin)=2
      AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members membership JOIN pg_catalog.pg_roles actor
          ON actor.oid IN (membership.roleid,membership.member)
          WHERE actor.rolname IN ('v2_callback_station_service_executor','v2_callback_station_witness'))
    FOR SHARE OF a,b,o,r;
    IF NOT FOUND OR NOT v2_identity.lock_agent_session(p_tenant,scope.agent_id,scope.session_hash) THEN RETURN; END IF;

    promoted_time := clock_timestamp();
    IF promoted_time<scope.not_before OR promoted_time>=scope.deadline THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_station_runtimes
            (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,opened_at)
        VALUES (p_tenant,scope.runtime_id,scope.binding,scope.queue_id,p_adapter_boot,p_core,scope.observation_id,promoted_time);
        INSERT INTO v2_voice.callback_station_service_intents
            (tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled,evidence_version,claim_mode)
        VALUES (p_tenant,p_attempt,scope.runtime_id,scope.native_request_id,scope.token_digest,true,2,'browser');
        INSERT INTO v2_voice.callback_browser_station_links
            (tenant_id,attempt_id,runtime_id,adapter_grant_id,adapter_boot,leaf_fingerprint,enabled,not_before,not_after)
        VALUES (p_tenant,p_attempt,scope.runtime_id,scope.adapter_grant_id,p_adapter_boot,scope.adapter_leaf,true,
            scope.not_before,scope.deadline);
        INSERT INTO v2_voice.callback_enrollment_qa_promotions
            (tenant_id,attempt_id,station_generation,runtime_id,deadline,promoted_at)
        VALUES (p_tenant,p_attempt,p_generation,scope.runtime_id,scope.deadline,promoted_time);
        IF clock_timestamp()<promoted_time OR clock_timestamp()>=scope.deadline THEN RAISE SQLSTATE 'P1033'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1033' OR unique_violation THEN
        RETURN;
    END;
    RETURN QUERY SELECT 'promoted'::text;
END;
$promote$;

CREATE FUNCTION v2_voice.pilot_callback_browser_intent(
    p_action text,p_tenant uuid,p_agent uuid,p_attempt uuid,p_session bytea,
    p_interaction uuid,p_revision bigint,p_request uuid,p_digest bytea)
RETURNS TABLE(result text,interaction_id uuid,revision bigint,request_id uuid,deadline timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' AS $intent$
BEGIN
    IF current_setting('transaction_isolation')<>'read committed'
        OR p_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
        OR p_tenant IS NULL OR p_attempt IS NULL THEN RETURN; END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions m
        JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,attempt_id)
        WHERE (m.tenant_id,m.attempt_id,e.agent_id,e.session_hash)=(p_tenant,p_attempt,p_agent,p_session)) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM 1
    FROM v2_voice.callback_enrollment_qa_promotions m
    JOIN v2_voice.callback_enrollment_qa_source_plans p USING (tenant_id,station_generation,runtime_id)
    JOIN v2_voice.callback_enrollment_qa_receipts e ON (e.tenant_id,e.attempt_id)=(m.tenant_id,m.attempt_id)
    JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id)=(m.tenant_id,m.attempt_id,m.runtime_id)
    JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id)=(m.tenant_id,m.runtime_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(v.tenant_id,v.binding,v.queue_id,v.observation_id)
    WHERE (m.tenant_id,m.attempt_id,e.agent_id,e.session_hash)=(p_tenant,p_attempt,p_agent,p_session)
      AND (p_request IS NULL OR p_request NOT IN (p.reserve_request_id,p.prepare_request_id,p.native_request_id))
      AND l.enabled AND clock_timestamp()>=l.not_before AND clock_timestamp()<l.not_after
      AND v.retired_at IS NULL AND v.drained_at IS NULL AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
    FOR SHARE OF l,v,o;
    IF NOT FOUND THEN RETURN; END IF;
    RETURN QUERY SELECT x.* FROM v2_voice.callback_browser_intent(
        p_action,p_tenant,p_agent,p_attempt,p_session,p_interaction,p_revision,p_request,p_digest) x;
END;
$intent$;

CREATE FUNCTION v2_voice.revoke_callback_enrollment_qa_promotion() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $revoke$
BEGIN
    -- The authority row is already locked. Promotion locks it before inserting
    -- the link; a binding operation only locks the link. Do not reverse these locks.
    PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
    UPDATE v2_voice.callback_browser_station_links l SET enabled=false
    FROM v2_voice.callback_enrollment_qa_promotions m
    WHERE (m.tenant_id,m.station_generation)=(NEW.tenant_id,NEW.station_generation)
      AND (l.tenant_id,l.attempt_id,l.runtime_id)=(m.tenant_id,m.attempt_id,m.runtime_id)
      AND l.enabled;
    RETURN NEW;
END;
$revoke$;

CREATE FUNCTION v2_voice.preserve_callback_enrollment_qa_promoted_link() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' AS $binding_only$
BEGIN
    PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
    IF EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions m
        WHERE (m.tenant_id,m.attempt_id)=(NEW.tenant_id,NEW.attempt_id))
        AND ((NEW.enabled AND NOT OLD.enabled) OR NEW.checkout_at IS NOT NULL OR NEW.answer_at IS NOT NULL
            OR NEW.ready_at IS NOT NULL) THEN
        RAISE EXCEPTION 'callback enrollment promotion permits Browser binding only' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$binding_only$;

GRANT EXECUTE ON FUNCTION v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)
    TO v2_callback_enrollment_definer;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_enrollment_definer;
ALTER FUNCTION v2_voice.pilot_lookup_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid) OWNER TO v2_callback_enrollment_definer;
ALTER FUNCTION v2_voice.pilot_promote_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid)
    OWNER TO v2_callback_enrollment_definer;
ALTER FUNCTION v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)
    OWNER TO v2_callback_enrollment_definer;
ALTER FUNCTION v2_voice.revoke_callback_enrollment_qa_promotion() OWNER TO v2_callback_enrollment_definer;
ALTER FUNCTION v2_voice.preserve_callback_enrollment_qa_promoted_link() OWNER TO v2_callback_enrollment_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_enrollment_definer;

REVOKE ALL ON FUNCTION v2_voice.pilot_lookup_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid),
    v2_voice.pilot_promote_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid),
    v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea),
    v2_voice.revoke_callback_enrollment_qa_promotion(),v2_voice.preserve_callback_enrollment_qa_promoted_link()
    FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_lookup_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid),
    v2_voice.pilot_promote_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid)
    TO v2_callback_enrollment_executor_qa;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)
    TO v2_routing;

CREATE TRIGGER revoke_callback_enrollment_promotion AFTER UPDATE OF enabled ON v2_voice.callback_enrollment_qa_authority
    FOR EACH ROW WHEN (OLD.enabled AND NOT NEW.enabled) EXECUTE FUNCTION v2_voice.revoke_callback_enrollment_qa_promotion();
CREATE TRIGGER preserve_callback_enrollment_promoted_link BEFORE UPDATE ON v2_voice.callback_browser_station_links
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_enrollment_qa_promoted_link();
