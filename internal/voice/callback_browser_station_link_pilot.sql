-- Apply after the ordinary voice schema and callback_station_service.sql.
DO $browser_link_roles$
DECLARE
    role_name text;
    login_role boolean;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['v2_callback_browser_link_control','v2_callback_browser_link_runtime','v2_callback_browser_link_definer'] LOOP
        login_role := role_name<>'v2_callback_browser_link_definer';
        IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN login_role THEN 'LOGIN' ELSE 'NOLOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name
                AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR rolcanlogin<>login_role))
            OR EXISTS (SELECT FROM pg_catalog.pg_auth_members AS membership JOIN pg_catalog.pg_roles AS r
                ON r.oid IN (membership.roleid,membership.member) WHERE r.rolname=role_name) THEN
            RAISE EXCEPTION 'unexpected callback browser link role privileges';
        END IF;
    END LOOP;
END;
$browser_link_roles$;

CREATE TABLE IF NOT EXISTS v2_voice.callback_browser_link_epochs (
    tenant_id uuid PRIMARY KEY,
    epoch bigint NOT NULL CHECK (epoch>=0),
    control_role_oid oid NOT NULL DEFAULT (pg_catalog.to_regrole('v2_callback_browser_link_control')::oid)
);

CREATE TABLE IF NOT EXISTS v2_voice.callback_browser_station_links (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    adapter_grant_id uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    leaf_fingerprint bytea NOT NULL CHECK (octet_length(leaf_fingerprint)=32 AND leaf_fingerprint<>decode(repeat('00',32),'hex')),
    enabled boolean NOT NULL DEFAULT false,
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    browser_request_id uuid,
    browser_revision bigint,
    offer_digest bytea,
    bound_epoch bigint,
    checkout_at timestamptz,
    lease_digest bytea,
    answer_at timestamptz,
    answer_digest bytea,
    ready_at timestamptz,
    ready_until timestamptz,
    claim_proof_digest bytea,
    PRIMARY KEY (tenant_id,attempt_id),
    UNIQUE (tenant_id,adapter_grant_id),
    FOREIGN KEY (tenant_id) REFERENCES v2_voice.callback_browser_link_epochs(tenant_id),
    FOREIGN KEY (tenant_id,attempt_id,runtime_id) REFERENCES v2_voice.callback_station_service_intents(tenant_id,attempt_id,runtime_id),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after),
    CHECK ((browser_request_id IS NULL)=(browser_revision IS NULL) AND (browser_request_id IS NULL)=(offer_digest IS NULL)
        AND (browser_request_id IS NULL)=(bound_epoch IS NULL)),
    CHECK (browser_revision>0 AND bound_epoch>0 AND octet_length(offer_digest)=32),
    CHECK ((checkout_at IS NULL)=(lease_digest IS NULL) AND octet_length(lease_digest)=32),
    CHECK (checkout_at IS NULL OR (bound_epoch IS NOT NULL AND checkout_at>=not_before AND checkout_at<not_after)),
    CHECK ((answer_at IS NULL)=(answer_digest IS NULL) AND octet_length(answer_digest)=32),
    CHECK (answer_at IS NULL OR (checkout_at IS NOT NULL AND answer_at>=checkout_at AND answer_at<not_after)),
    CHECK ((ready_at IS NULL)=(ready_until IS NULL) AND (ready_at IS NULL)=(claim_proof_digest IS NULL)
        AND octet_length(claim_proof_digest)=32),
    CHECK (ready_at IS NULL OR (answer_at IS NOT NULL AND ready_at>=answer_at AND ready_at<ready_until AND ready_until<=not_after))
);

ALTER TABLE v2_voice.callback_browser_link_epochs OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_browser_station_links OWNER TO v2_schema_owner;
ALTER TABLE v2_voice.callback_browser_link_epochs ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_browser_station_links ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_browser_link_epochs,v2_voice.callback_browser_station_links
    FROM PUBLIC,v2_routing,v2_callback_browser_link_control,v2_callback_browser_link_runtime;

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_browser_link_epoch() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $browser_link_preserve_epoch$
BEGIN
    IF TG_OP='DELETE' OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id OR NEW.control_role_oid IS DISTINCT FROM OLD.control_role_oid
        OR NEW.epoch<=OLD.epoch THEN
        RAISE EXCEPTION 'callback browser link epoch is monotone' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$browser_link_preserve_epoch$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_browser_link_epoch() FROM PUBLIC;
DROP TRIGGER IF EXISTS preserve_callback_browser_link_epoch ON v2_voice.callback_browser_link_epochs;
CREATE TRIGGER preserve_callback_browser_link_epoch BEFORE UPDATE OR DELETE ON v2_voice.callback_browser_link_epochs
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_browser_link_epoch();

CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_browser_station_link() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $browser_link_preserve$
BEGIN
    IF TG_OP='DELETE'
       OR (OLD.tenant_id,OLD.attempt_id,OLD.runtime_id,OLD.adapter_grant_id,OLD.adapter_boot,OLD.leaf_fingerprint,OLD.not_before,OLD.not_after)
           IS DISTINCT FROM (NEW.tenant_id,NEW.attempt_id,NEW.runtime_id,NEW.adapter_grant_id,NEW.adapter_boot,NEW.leaf_fingerprint,NEW.not_before,NEW.not_after)
       OR (OLD.bound_epoch IS NOT NULL AND (OLD.bound_epoch,OLD.browser_request_id,OLD.browser_revision,OLD.offer_digest)
           IS DISTINCT FROM (NEW.bound_epoch,NEW.browser_request_id,NEW.browser_revision,NEW.offer_digest))
       OR (OLD.checkout_at IS NOT NULL AND (OLD.checkout_at,OLD.lease_digest) IS DISTINCT FROM (NEW.checkout_at,NEW.lease_digest))
       OR (OLD.answer_at IS NOT NULL AND (OLD.answer_at,OLD.answer_digest) IS DISTINCT FROM (NEW.answer_at,NEW.answer_digest))
       OR (OLD.ready_at IS NOT NULL AND (OLD.ready_at,OLD.ready_until,OLD.claim_proof_digest)
           IS DISTINCT FROM (NEW.ready_at,NEW.ready_until,NEW.claim_proof_digest)) THEN
        RAISE EXCEPTION 'callback browser station link identity and recorded phases are immutable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$browser_link_preserve$;
REVOKE ALL ON FUNCTION v2_voice.preserve_callback_browser_station_link() FROM PUBLIC;
DROP TRIGGER IF EXISTS preserve_callback_browser_station_link ON v2_voice.callback_browser_station_links;
CREATE TRIGGER preserve_callback_browser_station_link BEFORE UPDATE OR DELETE ON v2_voice.callback_browser_station_links
    FOR EACH ROW EXECUTE FUNCTION v2_voice.preserve_callback_browser_station_link();

CREATE OR REPLACE FUNCTION v2_voice.prevent_callback_browser_link_truncate() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $browser_link_no_truncate$
BEGIN
    RAISE EXCEPTION 'callback browser link history cannot be truncated' USING ERRCODE='23514';
END;
$browser_link_no_truncate$;
REVOKE ALL ON FUNCTION v2_voice.prevent_callback_browser_link_truncate() FROM PUBLIC;
DROP TRIGGER IF EXISTS preserve_callback_browser_epoch_history ON v2_voice.callback_browser_link_epochs;
CREATE TRIGGER preserve_callback_browser_epoch_history BEFORE TRUNCATE ON v2_voice.callback_browser_link_epochs
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.prevent_callback_browser_link_truncate();
DROP TRIGGER IF EXISTS preserve_callback_browser_link_history ON v2_voice.callback_browser_station_links;
CREATE TRIGGER preserve_callback_browser_link_history BEFORE TRUNCATE ON v2_voice.callback_browser_station_links
    FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.prevent_callback_browser_link_truncate();

GRANT USAGE ON SCHEMA v2_voice TO v2_callback_browser_link_control,v2_callback_browser_link_runtime,v2_callback_browser_link_definer;
GRANT USAGE ON SCHEMA v2_identity,v2_routing TO v2_callback_browser_link_definer;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_callback_browser_link_definer;
GRANT SELECT, UPDATE (epoch) ON v2_voice.callback_browser_link_epochs TO v2_callback_browser_link_definer;
GRANT SELECT, UPDATE (browser_request_id,browser_revision,offer_digest,bound_epoch,checkout_at,lease_digest,
    answer_at,answer_digest,ready_at,ready_until,claim_proof_digest) ON v2_voice.callback_browser_station_links TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,queue_id,binding,agent_id,session_hash,revision,request_id,deadline,offer_digest)
    ON v2_voice.callback_browser_intents TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled,claimed_at,evidence_version,claim_mode)
    ON v2_voice.callback_station_service_intents TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,session_hash,state,deadline)
    ON v2_voice.callback_reservations TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,binding,queue_id,id,callback_task,source_task,call_id,recipient_kind,inbound_ended_at)
    ON v2_voice.callback_requests TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,issued_at,deadline,settled_at,stop_reason)
    ON v2_voice.callback_station_claims TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,attempt_id) ON v2_voice.callback_joined_attempts TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,retired_at,drained_at),UPDATE (retired_at)
    ON v2_voice.callback_station_runtimes TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,binding,queue_id,id,opened_at,retired_at),UPDATE (retired_at)
    ON v2_voice.observations TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,generation,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations),UPDATE (drained)
    ON v2_voice.bindings TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,id,queue_id,assigned_agent_id,state,revision,callback_source_id,external_id,work_kind)
    ON v2_routing.interactions TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,queue_id,agent_id) ON v2_routing.queue_members TO v2_callback_browser_link_definer;
GRANT SELECT (tenant_id,agent_id,available) ON v2_routing.agent_state TO v2_callback_browser_link_definer;

DO $browser_link_policies$
DECLARE
    relation regclass;
    predicate constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_browser_link_epochs'::regclass,'v2_voice.callback_browser_station_links'::regclass,
        'v2_voice.callback_browser_intents'::regclass,'v2_voice.callback_station_service_intents'::regclass,
        'v2_voice.callback_reservations'::regclass,'v2_voice.callback_requests'::regclass,
        'v2_voice.callback_station_claims'::regclass,'v2_voice.callback_joined_attempts'::regclass,'v2_voice.callback_station_runtimes'::regclass,
        'v2_voice.observations'::regclass,'v2_voice.bindings'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_browser_link_read ON %s',relation);
        EXECUTE format('CREATE POLICY callback_browser_link_read ON %s FOR SELECT TO v2_callback_browser_link_definer USING (%s)',relation,predicate);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_browser_link_epochs'::regclass,'v2_voice.callback_browser_station_links'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_browser_link_update ON %s',relation);
        EXECUTE format('CREATE POLICY callback_browser_link_update ON %s FOR UPDATE TO v2_callback_browser_link_definer USING (%s) WITH CHECK (%s)',
            relation,predicate,predicate);
    END LOOP;
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_station_runtimes'::regclass,'v2_voice.observations'::regclass,'v2_voice.bindings'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS callback_browser_link_lock ON %s',relation);
        EXECUTE format('CREATE POLICY callback_browser_link_lock ON %s FOR UPDATE TO v2_callback_browser_link_definer USING (%s) WITH CHECK (false)',
            relation,predicate);
    END LOOP;
END;
$browser_link_policies$;

-- Internal projection. The callers hold the canonical tenant lock; the
-- selected grant and runtime rows stay locked until their transaction ends.
CREATE OR REPLACE FUNCTION v2_voice.callback_browser_link_physical_hold(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_core uuid,p_adapter uuid,p_deadline timestamptz
)
RETURNS boolean LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $physical_hold$
BEGIN
    -- The optional physical custody migration follows the browser link. Its
    -- grant table and narrow read policy are required only for this projection.
    IF to_regclass('v2_voice.callback_custody_execution_grants') IS NULL THEN RETURN false; END IF;
    RETURN EXISTS (
        SELECT FROM v2_voice.callback_custody_execution_grants AS g
        JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
        WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.original_deadline)
            =(p_tenant,p_attempt,p_runtime,p_core,p_adapter,p_deadline)
          AND (j.station_leg,j.recipient_leg,j.claimed_at)=(g.station_leg,g.recipient_leg,g.granted_at)
          AND j.bridge_claimed_at IS NULL AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL
          AND j.finalized_at IS NULL AND g.granted_at<=clock_timestamp()
    );
END;
$physical_hold$;

CREATE OR REPLACE FUNCTION v2_voice.callback_browser_link_physical_active(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_epoch bigint,p_original_revision bigint
)
RETURNS boolean LANGUAGE plpgsql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $physical_active$
DECLARE authorized boolean;
BEGIN
    IF to_regprocedure('v2_voice.callback_physical_pickup_owner_current(uuid,uuid,uuid,bigint,bigint)') IS NULL THEN
        RETURN false;
    END IF;
    EXECUTE 'SELECT v2_voice.callback_physical_pickup_owner_current($1,$2,$3,$4,$5)'
        INTO authorized USING p_tenant,p_attempt,p_runtime,p_epoch,p_original_revision;
    RETURN coalesce(authorized,false);
END;
$physical_active$;

CREATE OR REPLACE FUNCTION v2_voice.callback_browser_station_link_current_scope(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_epoch bigint,p_owner_lease boolean
)
RETURNS TABLE(binding uuid,queue_id uuid,interaction_id uuid,agent_id uuid,session_hash bytea,browser_request_id uuid,
    browser_revision bigint,offer_digest bytea,deadline timestamptz,native_request_id uuid,claim_issued_at timestamptz)
LANGUAGE sql VOLATILE SET search_path TO pg_catalog, pg_temp
AS $browser_link_current$
    SELECT r.binding,r.queue_id,r.interaction_id,r.agent_id,r.session_hash,x.request_id,x.revision,x.offer_digest,
        r.deadline,i.request_id,c.issued_at
    FROM v2_voice.callback_browser_station_links AS l
    JOIN v2_voice.callback_browser_link_epochs AS e ON e.tenant_id=l.tenant_id
    JOIN v2_voice.callback_station_service_intents AS i ON i.tenant_id=l.tenant_id AND i.attempt_id=l.attempt_id AND i.runtime_id=l.runtime_id
    JOIN v2_voice.callback_browser_intents AS x ON x.tenant_id=l.tenant_id AND x.attempt_id=l.attempt_id
    JOIN v2_voice.callback_reservations AS r ON r.tenant_id=l.tenant_id AND r.attempt_id=l.attempt_id
    JOIN v2_routing.interactions AS task ON task.tenant_id=r.tenant_id AND task.id=r.interaction_id AND task.queue_id=r.queue_id
    JOIN v2_voice.callback_requests AS q ON q.tenant_id=r.tenant_id AND q.callback_task=r.interaction_id
      AND q.binding=r.binding AND q.queue_id=r.queue_id AND q.source_task=task.callback_source_id
    JOIN v2_routing.interactions AS src ON src.tenant_id=q.tenant_id AND src.id=q.source_task AND src.queue_id=q.queue_id
    JOIN v2_routing.queue_members AS m ON m.tenant_id=r.tenant_id AND m.queue_id=r.queue_id AND m.agent_id=r.agent_id
    JOIN v2_routing.agent_state AS a ON a.tenant_id=r.tenant_id AND a.agent_id=r.agent_id
    JOIN v2_voice.bindings AS b ON b.tenant_id=r.tenant_id AND b.generation=r.binding AND b.queue_id=r.queue_id
    JOIN v2_voice.callback_station_runtimes AS v ON v.tenant_id=r.tenant_id AND v.runtime_id=l.runtime_id
      AND v.adapter_boot=l.adapter_boot AND v.binding=r.binding AND v.queue_id=r.queue_id
    JOIN v2_voice.observations AS o ON o.tenant_id=v.tenant_id AND o.binding=v.binding AND o.queue_id=v.queue_id AND o.id=v.observation_id
    LEFT JOIN v2_voice.callback_station_claims AS c ON c.tenant_id=r.tenant_id AND c.attempt_id=r.attempt_id
    WHERE l.tenant_id=p_tenant AND l.attempt_id=p_attempt AND l.runtime_id=p_runtime AND p_epoch>0 AND e.epoch=p_epoch
      AND l.enabled AND clock_timestamp()>=l.not_before AND clock_timestamp()<l.not_after
      AND i.enabled AND i.claim_mode='browser' AND i.evidence_version=2
      AND (l.bound_epoch IS NULL OR (l.bound_epoch,l.browser_request_id,l.browser_revision,l.offer_digest)
          =(p_epoch,x.request_id,x.revision,x.offer_digest))
      AND (x.interaction_id,x.binding,x.queue_id,x.agent_id,x.session_hash,x.deadline)
          =(r.interaction_id,r.binding,r.queue_id,r.agent_id,r.session_hash,r.deadline)
      AND r.deadline>clock_timestamp() AND task.assigned_agent_id=r.agent_id AND a.available
      AND ((r.state='reserved' AND task.state='callback_reserved' AND task.revision-1=r.offer_revision AND x.revision=task.revision)
          OR (p_owner_lease AND r.state='connected' AND task.state='callback_active' AND task.revision-2=r.offer_revision
              AND x.revision=task.revision-1
              AND v2_voice.callback_browser_link_physical_active(p_tenant,p_attempt,p_runtime,p_epoch,x.revision)))
      AND task.work_kind='callback' AND task.external_id='callback:' || q.id::text AND q.recipient_kind='local_fixture'
      AND q.inbound_ended_at IS NOT NULL AND src.state='callback_converted' AND src.work_kind='standard' AND src.external_id='voice:' || q.call_id::text
      AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
      AND v.retired_at IS NULL AND v.drained_at IS NULL AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
      AND (NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts AS j WHERE j.tenant_id=r.tenant_id AND j.attempt_id=r.attempt_id)
          OR (p_owner_lease AND v2_voice.callback_browser_link_physical_hold(r.tenant_id,r.attempt_id,v.runtime_id,
              v.switch_core,v.adapter_boot,r.deadline)))
      AND ((c.attempt_id IS NULL AND i.claimed_at IS NULL) OR
        (c.settled_at IS NULL AND c.stop_reason IS NULL AND (c.runtime_id,c.binding,c.queue_id,c.adapter_boot,c.switch_core,
            c.observation_id,c.token_digest,c.issued_at,c.deadline)
            =(v.runtime_id,v.binding,v.queue_id,v.adapter_boot,v.switch_core,v.observation_id,i.token_digest,i.claimed_at,r.deadline)))
      AND v2_identity.lock_agent_session(p_tenant,r.agent_id,r.session_hash)
    FOR SHARE OF l,b,v,o
$browser_link_current$;

CREATE OR REPLACE FUNCTION v2_voice.callback_browser_station_link_current(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_epoch bigint
)
RETURNS TABLE(binding uuid,queue_id uuid,interaction_id uuid,agent_id uuid,session_hash bytea,browser_request_id uuid,
    browser_revision bigint,offer_digest bytea,deadline timestamptz,native_request_id uuid,claim_issued_at timestamptz)
LANGUAGE sql VOLATILE SET search_path TO pg_catalog,pg_temp
AS $browser_link_unjoined$
    SELECT * FROM v2_voice.callback_browser_station_link_current_scope(p_tenant,p_attempt,p_runtime,p_epoch,false)
$browser_link_unjoined$;

CREATE OR REPLACE FUNCTION v2_voice.advance_callback_browser_link_epoch(p_tenant uuid)
RETURNS bigint LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $browser_link_advance$
DECLARE next_epoch bigint;
BEGIN
    IF SESSION_USER<>'v2_callback_browser_link_control' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS NULL OR p_tenant='00000000-0000-0000-0000-000000000000'::uuid THEN RETURN NULL; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    UPDATE v2_voice.callback_browser_link_epochs AS e SET epoch=e.epoch+1
    WHERE e.tenant_id=p_tenant AND e.control_role_oid=SESSION_USER::regrole::oid AND e.epoch<9223372036854775807
    RETURNING e.epoch INTO next_epoch;
    RETURN next_epoch;
END;
$browser_link_advance$;

CREATE OR REPLACE FUNCTION v2_voice.bind_callback_browser_station_link(
    p_tenant uuid,p_agent uuid,p_attempt uuid,p_interaction uuid,p_browser_request uuid,p_revision bigint,p_session bytea,p_epoch bigint
)
RETURNS TABLE(binding uuid,queue_id uuid,runtime_id uuid,native_request_id uuid,adapter_grant_id uuid,adapter_boot uuid,
    leaf_fingerprint bytea,epoch bigint,deadline timestamptz,offer_digest bytea)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $browser_link_bind$
DECLARE
    link v2_voice.callback_browser_station_links%ROWTYPE;
    scope record;
BEGIN
    IF SESSION_USER<>'v2_callback_browser_link_control' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS NULL OR p_agent IS NULL OR p_attempt IS NULL OR p_interaction IS NULL OR p_browser_request IS NULL
       OR coalesce(p_revision,0)<=0 OR coalesce(p_epoch,0)<=0 OR octet_length(p_session) IS DISTINCT FROM 32 THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    SELECT l.* INTO link FROM v2_voice.callback_browser_station_links AS l
    JOIN v2_voice.callback_browser_link_epochs AS e ON e.tenant_id=l.tenant_id AND e.epoch=p_epoch
    WHERE l.tenant_id=p_tenant AND l.attempt_id=p_attempt AND l.bound_epoch IS NULL AND e.control_role_oid=SESSION_USER::regrole::oid;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT x.* INTO scope FROM v2_voice.callback_browser_station_link_current(p_tenant,p_attempt,link.runtime_id,p_epoch) AS x
    WHERE (x.agent_id,x.session_hash,x.interaction_id,x.browser_request_id,x.browser_revision)
        =(p_agent,p_session,p_interaction,p_browser_request,p_revision) AND x.claim_issued_at IS NULL;
    IF NOT FOUND THEN RETURN; END IF;

    BEGIN
        UPDATE v2_voice.callback_browser_station_links AS l
        SET browser_request_id=p_browser_request,browser_revision=p_revision,offer_digest=scope.offer_digest,bound_epoch=p_epoch
        WHERE l.tenant_id=p_tenant AND l.attempt_id=p_attempt AND l.bound_epoch IS NULL;
        IF NOT FOUND THEN RETURN; END IF;
        IF NOT v2_identity.lock_agent_session(p_tenant,p_agent,p_session) OR clock_timestamp()>=least(scope.deadline,link.not_after) THEN
            RAISE EXCEPTION 'callback browser link lost its original scope' USING ERRCODE='P1008';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1008' THEN
        RETURN;
    END;
    RETURN QUERY SELECT scope.binding,scope.queue_id,link.runtime_id,scope.native_request_id,link.adapter_grant_id,
        link.adapter_boot,link.leaf_fingerprint,p_epoch,scope.deadline,scope.offer_digest;
END;
$browser_link_bind$;

CREATE OR REPLACE FUNCTION v2_voice.callback_browser_station_link(
    p_leaf bytea,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_browser_request uuid,p_browser_revision bigint,
    p_grant uuid,p_boot uuid,p_epoch bigint,p_action text,p_lease bytea,p_digest bytea
)
RETURNS TABLE(outcome text,ready_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp SET lock_timeout TO '250ms' SET app.current_tenant TO ''
AS $browser_link_transition$
DECLARE
    zero_digest constant bytea := decode(repeat('00',32),'hex');
    link v2_voice.callback_browser_station_links%ROWTYPE;
    scope record;
    lease_hash bytea;
    phase_time timestamptz;
    phase_limit timestamptz;
    ready_limit timestamptz;
BEGIN
    IF SESSION_USER<>'v2_callback_browser_link_runtime' OR current_setting('transaction_isolation')<>'read committed'
       OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=zero_digest OR p_tenant IS NULL OR p_attempt IS NULL
       OR p_runtime IS NULL OR p_browser_request IS NULL OR coalesce(p_browser_revision,0)<=0 OR p_grant IS NULL OR p_boot IS NULL
       OR coalesce(p_epoch,0)<=0 OR coalesce(p_action,'') NOT IN ('authorize','checkout','answer','ready','lease','owner-lease','owner-pickup')
       OR (p_action='authorize' AND p_lease IS NOT NULL)
       OR (p_action<>'authorize' AND (octet_length(p_lease) IS DISTINCT FROM 32 OR p_lease=zero_digest))
       OR (p_action IN ('answer','ready') AND (octet_length(p_digest) IS DISTINCT FROM 32 OR p_digest=zero_digest))
       OR (p_action NOT IN ('answer','ready') AND p_digest IS NOT NULL)
       OR (p_action='ready' AND p_digest=p_lease) THEN RETURN; END IF;

    PERFORM set_config('app.current_tenant',p_tenant::text,true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_browser_station_links AS l WHERE l.tenant_id=p_tenant AND l.attempt_id=p_attempt
        AND l.runtime_id=p_runtime AND l.adapter_grant_id=p_grant AND l.adapter_boot=p_boot AND l.leaf_fingerprint=p_leaf AND l.enabled
        AND l.bound_epoch=p_epoch AND l.browser_request_id=p_browser_request AND l.browser_revision=p_browser_revision) THEN RETURN; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT x.* INTO scope FROM v2_voice.callback_browser_station_link_current_scope(p_tenant,p_attempt,p_runtime,p_epoch,p_action IN ('owner-lease','owner-pickup')) AS x;
    IF NOT FOUND THEN RETURN; END IF;
    SELECT l.* INTO link FROM v2_voice.callback_browser_station_links AS l
    WHERE l.tenant_id=p_tenant AND l.attempt_id=p_attempt AND l.runtime_id=p_runtime AND l.adapter_grant_id=p_grant
      AND l.adapter_boot=p_boot AND l.leaf_fingerprint=p_leaf AND l.enabled AND l.bound_epoch=p_epoch
      AND l.browser_request_id=p_browser_request AND l.browser_revision=p_browser_revision;
    IF NOT FOUND THEN RETURN; END IF;
    phase_time := clock_timestamp();
    phase_limit := least(scope.deadline,link.not_after);
    IF phase_time<link.not_before OR phase_time>=phase_limit THEN RETURN; END IF;

    IF p_action='authorize' THEN
        RETURN QUERY SELECT 'authorized'::text,link.ready_until;
        RETURN;
    END IF;
    lease_hash := sha256(p_lease);
    IF p_action='checkout' THEN
        IF link.checkout_at IS NOT NULL OR scope.claim_issued_at IS NOT NULL THEN RETURN; END IF;
    ELSIF link.checkout_at IS NULL OR lease_hash<>link.lease_digest OR phase_time<link.checkout_at THEN RETURN;
    END IF;

    IF p_action IN ('lease','owner-lease','owner-pickup') THEN
        IF link.answer_at IS NOT NULL AND phase_time>=link.answer_at
           AND (p_action<>'owner-pickup' OR v2_voice.callback_browser_link_physical_active(p_tenant,p_attempt,p_runtime,p_epoch,scope.browser_revision))
           AND ((p_action='lease' AND link.ready_until IS NULL) OR phase_time<link.ready_until) THEN
            RETURN QUERY SELECT CASE WHEN p_action='owner-lease' AND EXISTS (
                SELECT FROM v2_voice.callback_reservations AS r
                WHERE (r.tenant_id,r.attempt_id,r.state)=(p_tenant,p_attempt,'connected')
            ) THEN 'connected'::text ELSE 'authorized'::text END,link.ready_until;
        END IF;
        RETURN;
    END IF;
    IF p_action='answer' AND link.answer_at IS NOT NULL THEN
        IF phase_time>=link.answer_at AND link.answer_digest=p_digest THEN RETURN QUERY SELECT 'replayed'::text,link.ready_until; END IF;
        RETURN;
    END IF;
    IF p_action='ready' THEN
        IF link.answer_at IS NULL OR phase_time<link.answer_at THEN RETURN; END IF;
        IF link.ready_at IS NOT NULL THEN
            IF phase_time>=link.ready_at AND phase_time<link.ready_until AND link.claim_proof_digest=sha256(p_digest) THEN
                RETURN QUERY SELECT 'replayed'::text,link.ready_until;
            END IF;
            RETURN;
        END IF;
        ready_limit := least(phase_time+interval '5 seconds',phase_limit);
    END IF;
    IF scope.claim_issued_at IS NOT NULL THEN RETURN; END IF;

    BEGIN
        CASE p_action
        WHEN 'checkout' THEN
            UPDATE v2_voice.callback_browser_station_links AS l SET checkout_at=phase_time,lease_digest=lease_hash
            WHERE l.tenant_id=p_tenant AND l.attempt_id=p_attempt AND l.checkout_at IS NULL;
        WHEN 'answer' THEN
            UPDATE v2_voice.callback_browser_station_links AS l SET answer_at=phase_time,answer_digest=p_digest
            WHERE l.tenant_id=p_tenant AND l.attempt_id=p_attempt AND l.answer_at IS NULL;
        WHEN 'ready' THEN
            UPDATE v2_voice.callback_browser_station_links AS l SET ready_at=phase_time,ready_until=ready_limit,claim_proof_digest=sha256(p_digest)
            WHERE l.tenant_id=p_tenant AND l.attempt_id=p_attempt AND l.ready_at IS NULL;
        END CASE;
        IF NOT FOUND THEN RETURN; END IF;
        IF NOT v2_identity.lock_agent_session(p_tenant,scope.agent_id,scope.session_hash)
           OR clock_timestamp()>=coalesce(ready_limit,phase_limit) THEN
            RAISE EXCEPTION 'callback browser link lost its original authority' USING ERRCODE='P1008';
        END IF;
    EXCEPTION WHEN SQLSTATE 'P1008' THEN
        RETURN;
    END;
    RETURN QUERY SELECT 'stored'::text,ready_limit;
END;
$browser_link_transition$;

CREATE OR REPLACE FUNCTION v2_voice.callback_browser_station_link_allows_claim(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_native_request uuid,p_boot uuid,p_deadline timestamptz,p_epoch bigint,p_proof bytea
)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog, pg_temp SET lock_timeout TO '250ms'
AS $browser_link_allows_claim$
BEGIN
    IF SESSION_USER<>'v2_callback_station_service_executor' OR current_setting('transaction_isolation')<>'read committed'
       OR p_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
       OR coalesce(p_epoch,0)<=0 OR octet_length(p_proof) IS DISTINCT FROM 32 THEN RETURN false; END IF;
    RETURN EXISTS (
        SELECT FROM v2_voice.callback_browser_station_link_current(p_tenant,p_attempt,p_runtime,p_epoch) AS x
        JOIN v2_voice.callback_browser_station_links AS l ON l.tenant_id=p_tenant AND l.attempt_id=p_attempt
          AND l.runtime_id=p_runtime AND l.adapter_boot=p_boot AND l.bound_epoch=p_epoch
        WHERE x.native_request_id=p_native_request AND x.deadline=p_deadline AND l.ready_at<=clock_timestamp()
          AND l.ready_until>clock_timestamp() AND l.claim_proof_digest=sha256(p_proof)
    );
END;
$browser_link_allows_claim$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_browser_link_physical_hold(uuid,uuid,uuid,uuid,uuid,timestamptz) OWNER TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_browser_link_physical_active(uuid,uuid,uuid,bigint,bigint) OWNER TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_browser_station_link_current_scope(uuid,uuid,uuid,bigint,boolean) OWNER TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_browser_station_link_current(uuid,uuid,uuid,bigint) OWNER TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.advance_callback_browser_link_epoch(uuid) OWNER TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.bind_callback_browser_station_link(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bigint) OWNER TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)
    OWNER TO v2_callback_browser_link_definer;
ALTER FUNCTION v2_voice.callback_browser_station_link_allows_claim(uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,bytea)
    OWNER TO v2_callback_browser_link_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_browser_link_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_browser_link_physical_hold(uuid,uuid,uuid,uuid,uuid,timestamptz) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.callback_browser_link_physical_active(uuid,uuid,uuid,bigint,bigint) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.callback_browser_station_link_current_scope(uuid,uuid,uuid,bigint,boolean) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.callback_browser_station_link_current(uuid,uuid,uuid,bigint) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.advance_callback_browser_link_epoch(uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.bind_callback_browser_station_link(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bigint) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea) FROM PUBLIC;
REVOKE ALL ON FUNCTION v2_voice.callback_browser_station_link_allows_claim(uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.advance_callback_browser_link_epoch(uuid),
    v2_voice.bind_callback_browser_station_link(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bigint) TO v2_callback_browser_link_control;
GRANT EXECUTE ON FUNCTION v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)
    TO v2_callback_browser_link_runtime;
GRANT EXECUTE ON FUNCTION v2_voice.callback_browser_station_link_allows_claim(uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,bytea)
    TO v2_callback_station_service_claim_definer;
