-- Disposable qualification only. Apply as one transaction after the base and sealed Station SQL.
DO $scope$
BEGIN
    IF current_database() !~ '^ppv2_enrollment_qa_[a-f0-9]{12}$' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' THEN
        RAISE EXCEPTION 'callback enrollment preparation requires its disposable database';
    END IF;
END;
$scope$;

CREATE ROLE v2_callback_enrollment_executor_qa NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
CREATE ROLE v2_callback_enrollment_definer NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;

CREATE TABLE v2_voice.callback_enrollment_qa_authority (
    tenant_id uuid PRIMARY KEY,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    observation_id uuid NOT NULL,
    station_generation uuid NOT NULL,
    voice_pod uuid NOT NULL,
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    launcher_leaf bytea NOT NULL UNIQUE,
    adapter_leaf bytea NOT NULL,
    claim_leaf bytea NOT NULL,
    witness_leaf bytea NOT NULL,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    UNIQUE (tenant_id,station_generation),
    FOREIGN KEY (tenant_id,binding,queue_id) REFERENCES v2_voice.bindings(tenant_id,generation,queue_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after),
    CHECK (octet_length(launcher_leaf)=32 AND octet_length(adapter_leaf)=32 AND octet_length(claim_leaf)=32 AND octet_length(witness_leaf)=32),
    CHECK (decode(repeat('00',32),'hex') NOT IN (launcher_leaf,adapter_leaf,claim_leaf,witness_leaf)),
    CHECK (launcher_leaf NOT IN (adapter_leaf,claim_leaf,witness_leaf) AND adapter_leaf NOT IN (claim_leaf,witness_leaf) AND claim_leaf<>witness_leaf)
);

CREATE TABLE v2_voice.callback_enrollment_qa_receipts (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    request_id uuid NOT NULL,
    station_generation uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    observation_id uuid NOT NULL,
    voice_pod uuid NOT NULL,
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    launcher_leaf bytea NOT NULL,
    adapter_leaf bytea NOT NULL,
    claim_leaf bytea NOT NULL,
    witness_leaf bytea NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    session_hash bytea NOT NULL,
    reserved_revision bigint NOT NULL CHECK (reserved_revision>1),
    deadline timestamptz NOT NULL,
    prepared_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,request_id),
    UNIQUE (tenant_id,station_generation),
    FOREIGN KEY (tenant_id,station_generation) REFERENCES v2_voice.callback_enrollment_qa_authority(tenant_id,station_generation),
    FOREIGN KEY (tenant_id,attempt_id,binding,queue_id,deadline)
        REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id,binding,queue_id,deadline),
    CHECK (isfinite(prepared_at) AND isfinite(deadline) AND prepared_at<deadline)
);

CREATE FUNCTION v2_voice.preserve_callback_enrollment_qa() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $immutable$
BEGIN
    IF TG_TABLE_NAME='callback_enrollment_qa_authority' AND TG_OP='UPDATE' THEN
        IF OLD.enabled AND NOT NEW.enabled AND (to_jsonb(OLD)-'enabled')=(to_jsonb(NEW)-'enabled') THEN RETURN NEW; END IF;
    END IF;
    RAISE EXCEPTION 'callback enrollment evidence is immutable' USING ERRCODE='23514';
END;
$immutable$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_enrollment_qa() FROM PUBLIC;
CREATE TRIGGER preserve_callback_enrollment_authority BEFORE UPDATE OR DELETE ON v2_voice.callback_enrollment_qa_authority
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_enrollment_qa();
CREATE TRIGGER preserve_callback_enrollment_receipts BEFORE UPDATE OR DELETE ON v2_voice.callback_enrollment_qa_receipts
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_enrollment_qa();
CREATE TRIGGER preserve_callback_enrollment_authority_truncate BEFORE TRUNCATE ON v2_voice.callback_enrollment_qa_authority
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_enrollment_qa();
CREATE TRIGGER preserve_callback_enrollment_receipts_truncate BEFORE TRUNCATE ON v2_voice.callback_enrollment_qa_receipts
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.preserve_callback_enrollment_qa();

ALTER TABLE v2_voice.callback_enrollment_qa_authority OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_enrollment_qa_receipts OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_enrollment_qa_authority ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_enrollment_qa_authority FORCE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_enrollment_qa_receipts ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_enrollment_qa_receipts FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_enrollment_qa_authority,v2_voice.callback_enrollment_qa_receipts FROM PUBLIC,v2_routing,v2_callback_enrollment_executor_qa;

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_enrollment_executor_qa,v2_callback_enrollment_definer;
GRANT USAGE ON SCHEMA v2_identity,v2_routing TO v2_callback_enrollment_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_enrollment_definer;
GRANT SELECT,UPDATE (enabled) ON v2_voice.callback_enrollment_qa_authority TO v2_callback_enrollment_definer;
GRANT SELECT,INSERT ON v2_voice.callback_enrollment_qa_receipts TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,session_hash,offer_revision,deadline,state),UPDATE (state)
    ON v2_voice.callback_reservations TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,binding,queue_id,id,opened_at,retired_at),UPDATE (retired_at)
    ON v2_voice.observations TO v2_callback_enrollment_definer;
-- Bindings are deliberately not RLS-enabled. This column privilege permits FOR SHARE; the definer never updates bindings.
GRANT SELECT (tenant_id,generation,queue_id,enabled,drained,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),UPDATE (drained)
    ON v2_voice.bindings TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_station_claims TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,id,binding,queue_id,callback_task,source_task,call_id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,id,queue_id,state,revision,assigned_agent_id,work_kind,callback_source_id,external_id)
    ON v2_routing.interactions TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,queue_id,agent_id) ON v2_routing.queue_members TO v2_callback_enrollment_definer;
GRANT SELECT (tenant_id,agent_id,available) ON v2_routing.agent_state TO v2_callback_enrollment_definer;

DO $policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_enrollment_qa_authority'::regclass,'v2_voice.callback_enrollment_qa_receipts'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.observations'::regclass,'v2_voice.callback_station_claims'::regclass,
        'v2_voice.callback_requests'::regclass] LOOP
        EXECUTE format('CREATE POLICY enrollment_qa_read ON %s FOR SELECT TO v2_callback_enrollment_definer USING (%s)',relation,tenant_scope);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_enrollment_qa_authority'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.observations'::regclass] LOOP
        EXECUTE format('CREATE POLICY enrollment_qa_lock ON %s FOR UPDATE TO v2_callback_enrollment_definer USING (%s) WITH CHECK (false)',
            relation,tenant_scope);
    END LOOP;
    EXECUTE format('CREATE POLICY enrollment_qa_insert ON v2_voice.callback_enrollment_qa_receipts FOR INSERT TO v2_callback_enrollment_definer WITH CHECK (%s)',tenant_scope);
END;
$policies$;

CREATE FUNCTION v2_voice.pilot_prepare_callback_station_enrollment(p_leaf bytea,p_tenant uuid,p_attempt uuid,p_request uuid,
    p_generation uuid,p_pod uuid,p_core uuid,p_adapter_boot uuid)
RETURNS TABLE(outcome text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' SET lock_timeout TO '250ms' AS $prepare$
DECLARE
    zero constant uuid := '00000000-0000-0000-0000-000000000000';
    authority v2_voice.callback_enrollment_qa_authority%ROWTYPE;
    previous v2_voice.callback_enrollment_qa_receipts%ROWTYPE;
    reserved record;
    now_at timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_enrollment_executor_qa' OR current_setting('transaction_isolation')<>'read committed'
        OR zero IN (coalesce(p_tenant,zero),coalesce(p_attempt,zero),coalesce(p_request,zero),coalesce(p_generation,zero),
            coalesce(p_pod,zero),coalesce(p_core,zero),coalesce(p_adapter_boot,zero))
        OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority a WHERE
        (a.tenant_id,a.station_generation,a.voice_pod,a.switch_core,a.adapter_boot,a.launcher_leaf)=
        (p_tenant,p_generation,p_pod,p_core,p_adapter_boot,p_leaf) AND a.enabled) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));

    SELECT a.* INTO authority FROM v2_voice.callback_enrollment_qa_authority a
    JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(a.tenant_id,a.binding,a.queue_id)
    JOIN v2_voice.observations o ON (o.tenant_id,o.binding,o.queue_id,o.id)=(a.tenant_id,a.binding,a.queue_id,a.observation_id)
    WHERE (a.tenant_id,a.station_generation,a.voice_pod,a.switch_core,a.adapter_boot,a.launcher_leaf)=
          (p_tenant,p_generation,p_pod,p_core,p_adapter_boot,p_leaf)
      AND a.enabled AND clock_timestamp()>=a.not_before AND clock_timestamp()<a.not_after
      AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
      AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
    FOR SHARE OF a,b,o;
    IF NOT FOUND OR clock_timestamp()>=authority.not_after THEN RETURN; END IF;

    SELECT e.* INTO previous FROM v2_voice.callback_enrollment_qa_receipts e
    WHERE (e.tenant_id,e.station_generation)=(p_tenant,p_generation);
    IF FOUND THEN
        IF (previous.attempt_id,previous.request_id,previous.launcher_leaf,previous.voice_pod,previous.switch_core,previous.adapter_boot)=
           (p_attempt,p_request,p_leaf,p_pod,p_core,p_adapter_boot) THEN RETURN QUERY SELECT 'replayed'::text; END IF;
        RETURN;
    END IF;

    SELECT r.interaction_id,r.agent_id,r.session_hash,r.deadline,i.revision INTO reserved
    FROM v2_voice.callback_reservations r
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
    JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.binding,q.queue_id,q.source_task)=
        (r.tenant_id,r.interaction_id,r.binding,r.queue_id,i.callback_source_id)
    JOIN v2_routing.interactions src ON (src.tenant_id,src.id,src.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
    JOIN v2_routing.queue_members m ON (m.tenant_id,m.queue_id,m.agent_id)=(r.tenant_id,r.queue_id,r.agent_id)
    JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
    WHERE (r.tenant_id,r.attempt_id,r.binding,r.queue_id)=(p_tenant,p_attempt,authority.binding,authority.queue_id)
        AND (i.state,i.work_kind,i.assigned_agent_id,i.revision)=('callback_reserved','callback',r.agent_id,r.offer_revision+1)
        AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
        AND src.state='callback_converted' AND src.work_kind='standard' AND src.external_id='voice:'||q.call_id::text
        AND i.external_id='callback:'||q.id::text AND a.available AND r.state='reserved'
        AND r.deadline<=authority.not_after AND clock_timestamp()<r.deadline
        AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(p_tenant,p_attempt))
    FOR SHARE OF r;
    IF NOT FOUND OR NOT v2_identity.lock_agent_session(p_tenant,reserved.agent_id,reserved.session_hash) THEN RETURN; END IF;

    now_at := clock_timestamp();
    IF now_at<authority.not_before OR now_at>=reserved.deadline THEN RETURN; END IF;
    BEGIN
        INSERT INTO v2_voice.callback_enrollment_qa_receipts (tenant_id,attempt_id,request_id,station_generation,binding,queue_id,observation_id,
            voice_pod,switch_core,adapter_boot,launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,interaction_id,agent_id,session_hash,
            reserved_revision,deadline,prepared_at)
        VALUES (p_tenant,p_attempt,p_request,p_generation,authority.binding,authority.queue_id,authority.observation_id,p_pod,p_core,p_adapter_boot,
            p_leaf,authority.adapter_leaf,authority.claim_leaf,authority.witness_leaf,reserved.interaction_id,reserved.agent_id,reserved.session_hash,
            reserved.revision,reserved.deadline,now_at)
        ON CONFLICT DO NOTHING;
        IF NOT FOUND THEN RETURN; END IF;
        IF clock_timestamp()<now_at OR clock_timestamp()>=reserved.deadline THEN RAISE SQLSTATE 'P1032'; END IF;
    EXCEPTION WHEN SQLSTATE 'P1032' THEN RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text;
END;
$prepare$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_enrollment_definer;
ALTER FUNCTION v2_voice.pilot_prepare_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid)
    OWNER TO v2_callback_enrollment_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_enrollment_definer;
REVOKE ALL ON FUNCTION v2_voice.pilot_prepare_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_prepare_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid) TO v2_callback_enrollment_executor_qa;
