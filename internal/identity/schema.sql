CREATE SCHEMA IF NOT EXISTS v2_identity;

CREATE TABLE IF NOT EXISTS v2_identity.tenants (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug text NOT NULL UNIQUE,
    name text NOT NULL,
    provision_digest bytea NOT NULL,
    active boolean NOT NULL DEFAULT true
);

CREATE TABLE IF NOT EXISTS v2_identity.users (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    email text NOT NULL,
    display_name text NOT NULL,
    role text NOT NULL CHECK (role IN ('admin','agent')),
    salt bytea NOT NULL,
    password_hash bytea NOT NULL,
    active boolean NOT NULL DEFAULT true,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, email)
);

CREATE TABLE IF NOT EXISTS v2_identity.sessions (
    tenant_id uuid NOT NULL,
    token_hash bytea NOT NULL,
    user_id uuid NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, token_hash),
    FOREIGN KEY (tenant_id, user_id) REFERENCES v2_identity.users(tenant_id, id) ON DELETE CASCADE
);
ALTER TABLE v2_identity.users DROP CONSTRAINT IF EXISTS users_role_check;
ALTER TABLE v2_identity.users ADD CONSTRAINT users_role_check
    CHECK (role IN ('admin', 'agent', 'supervisor', 'reporting', 'quality'));
CREATE INDEX IF NOT EXISTS session_expiry ON v2_identity.sessions (tenant_id, expires_at);

ALTER TABLE v2_identity.users ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.users FORCE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.sessions FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS tenant_scope ON v2_identity.users;
DROP POLICY IF EXISTS users_read ON v2_identity.users;
CREATE POLICY users_read ON v2_identity.users FOR SELECT TO v2_identity, v2_routing
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);
DROP POLICY IF EXISTS first_admin ON v2_identity.users;
CREATE POLICY first_admin ON v2_identity.users FOR INSERT TO v2_operator
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid AND role = 'admin');
DROP POLICY IF EXISTS agents_create ON v2_identity.users;
CREATE POLICY agents_create ON v2_identity.users FOR INSERT TO v2_identity
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid
        AND role IN ('agent', 'supervisor', 'reporting', 'quality'));
DROP POLICY IF EXISTS tenant_scope ON v2_identity.sessions;
CREATE POLICY tenant_scope ON v2_identity.sessions
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

GRANT USAGE ON SCHEMA v2_identity TO v2_operator, v2_identity, v2_routing;
REVOKE ALL ON SCHEMA v2_identity FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_identity FROM PUBLIC;
GRANT SELECT (id, slug, name, provision_digest, active), INSERT (slug, name, provision_digest) ON v2_identity.tenants TO v2_operator;
GRANT INSERT (tenant_id, email, display_name, role, salt, password_hash) ON v2_identity.users TO v2_operator;
GRANT SELECT (id, slug, name, active) ON v2_identity.tenants TO v2_identity;
GRANT SELECT, INSERT (tenant_id, email, display_name, role, salt, password_hash) ON v2_identity.users TO v2_identity;
GRANT SELECT, INSERT, DELETE ON v2_identity.sessions TO v2_identity;
GRANT SELECT (tenant_id, id, role, active) ON v2_identity.users TO v2_routing;

DROP POLICY IF EXISTS users_agent_session_owner ON v2_identity.users;
CREATE POLICY users_agent_session_owner ON v2_identity.users FOR SELECT TO v2_schema_owner
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

CREATE OR REPLACE FUNCTION v2_identity.lock_agent_session(wanted_tenant uuid, wanted_agent uuid, fingerprint bytea)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog SET lock_timeout TO '250ms' AS $$
BEGIN
    IF wanted_tenant IS NULL OR wanted_agent IS NULL
       OR wanted_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant', true), '')::uuid
       OR octet_length(fingerprint) IS DISTINCT FROM 32 OR fingerprint=decode(repeat('00', 32), 'hex') THEN
        RETURN false;
    END IF;

    -- Logout deletes this row. Hold the lock until the routing decision commits.
    PERFORM FROM v2_identity.sessions AS s
        WHERE s.tenant_id=wanted_tenant AND s.user_id=wanted_agent AND s.token_hash=fingerprint
        FOR KEY SHARE OF s;
    IF NOT FOUND THEN
        RETURN false;
    END IF;

    RETURN EXISTS (
        SELECT FROM v2_identity.sessions AS s
        JOIN v2_identity.users AS u ON u.tenant_id=s.tenant_id AND u.id=s.user_id
        JOIN v2_identity.tenants AS t ON t.id=s.tenant_id
        WHERE s.tenant_id=wanted_tenant AND s.user_id=wanted_agent AND s.token_hash=fingerprint
          AND s.expires_at>clock_timestamp() AND t.active AND u.active AND u.role='agent'
    );
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.lock_agent_session(uuid,uuid,bytea) TO v2_routing;

-- Router recovery discovers only active IDs. Session material never leaves Identity.
CREATE OR REPLACE FUNCTION v2_identity.routing_tenants(after_id uuid)
RETURNS TABLE(id uuid) LANGUAGE sql STABLE SECURITY DEFINER
SET search_path TO pg_catalog AS $$
    SELECT t.id FROM v2_identity.tenants t
    WHERE t.active AND (after_id IS NULL OR t.id > after_id)
    ORDER BY t.id LIMIT 128
$$;
REVOKE ALL ON FUNCTION v2_identity.routing_tenants(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.routing_tenants(uuid) TO v2_routing;

CREATE OR REPLACE FUNCTION v2_identity.routing_active()
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER
SET search_path TO pg_catalog AS $$
    SELECT EXISTS (SELECT FROM v2_identity.tenants
        WHERE id=nullif(current_setting('app.current_tenant',true),'')::uuid AND active)
$$;
REVOKE ALL ON FUNCTION v2_identity.routing_active() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.routing_active() TO v2_routing;

CREATE INDEX IF NOT EXISTS routing_session_expiry ON v2_identity.sessions(tenant_id,user_id,expires_at DESC);
-- At most one receiving session per agent. Logout atomically revokes its
-- lease. Only the definer functions may inspect a session fingerprint.
CREATE TABLE IF NOT EXISTS v2_identity.agent_presence (
    tenant_id uuid NOT NULL,
    user_id uuid NOT NULL,
    token_hash bytea NOT NULL,
    generation uuid NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,user_id),
    FOREIGN KEY (tenant_id,token_hash) REFERENCES v2_identity.sessions(tenant_id,token_hash) ON DELETE CASCADE
);
ALTER TABLE v2_identity.agent_presence ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.agent_presence FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_identity.agent_presence FROM PUBLIC, v2_routing, v2_identity;
DROP POLICY IF EXISTS tenant_scope ON v2_identity.agent_presence;
CREATE POLICY tenant_scope ON v2_identity.agent_presence
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

CREATE OR REPLACE FUNCTION v2_identity.routing_session(agent uuid, lock_offer boolean)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog SET lock_timeout TO '250ms' AS $$
DECLARE
    tenant uuid := nullif(current_setting('app.current_tenant',true),'')::uuid;
    fingerprint bytea;
BEGIN
    IF lock_offer THEN
        SELECT p.token_hash INTO fingerprint FROM v2_identity.agent_presence p
            WHERE p.tenant_id=tenant AND p.user_id=agent;
        IF NOT FOUND OR NOT v2_identity.lock_agent_session(tenant,agent,fingerprint) THEN
            RETURN false;
        END IF;
    END IF;
    RETURN EXISTS (SELECT FROM v2_identity.sessions s
        JOIN v2_identity.agent_presence p USING (tenant_id,user_id,token_hash)
        WHERE s.tenant_id=tenant AND s.user_id=agent
          AND least(s.expires_at,p.expires_at)>clock_timestamp());
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.routing_session(uuid,boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.routing_session(uuid,boolean) TO v2_routing;

-- All callers serialize on the tenant advisory lock. Lock the authenticated
-- session before touching its lease to serialize with revocation.
CREATE OR REPLACE FUNCTION v2_identity.routing_presence(agent uuid, fingerprint bytea, action text, expected uuid)
RETURNS TABLE(generation uuid, expires_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog SET lock_timeout TO '250ms' AS $$
DECLARE
    tenant uuid := nullif(current_setting('app.current_tenant',true),'')::uuid;
    deadline timestamptz;
BEGIN
    IF NOT v2_identity.lock_agent_session(tenant,agent,fingerprint) THEN RETURN; END IF;
    SELECT least(s.expires_at,clock_timestamp()+interval '30 seconds') INTO deadline
        FROM v2_identity.sessions s WHERE s.tenant_id=tenant AND s.user_id=agent AND s.token_hash=fingerprint;
    IF action IN ('acquire','release') THEN
        IF EXISTS (SELECT FROM v2_identity.agent_presence p WHERE p.tenant_id=tenant AND p.user_id=agent
                   AND p.token_hash<>fingerprint AND p.expires_at>clock_timestamp()) THEN RETURN; END IF;
        DELETE FROM v2_identity.agent_presence p WHERE p.tenant_id=tenant AND p.user_id=agent;
        IF action='release' THEN
            RETURN QUERY SELECT NULL::uuid,NULL::timestamptz;
            RETURN;
        END IF;
        INSERT INTO v2_identity.agent_presence (tenant_id,user_id,token_hash,generation,expires_at)
            VALUES(tenant,agent,fingerprint,gen_random_uuid(),deadline);
    ELSIF action='renew' THEN
        UPDATE v2_identity.agent_presence p SET expires_at=deadline
            WHERE p.tenant_id=tenant AND p.user_id=agent AND p.token_hash=fingerprint
              AND p.generation=expected AND p.expires_at>clock_timestamp();
        IF NOT FOUND THEN RETURN; END IF;
    ELSIF action IS DISTINCT FROM 'read' THEN RETURN;
    END IF;
    RETURN QUERY SELECT p.generation,p.expires_at FROM v2_identity.agent_presence p
        WHERE p.tenant_id=tenant AND p.user_id=agent AND p.token_hash=fingerprint AND p.expires_at>clock_timestamp();
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.routing_presence(uuid,bytea,text,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.routing_presence(uuid,bytea,text,uuid) TO v2_routing;

-- OPC-6 / PHN-1. A station identifies one active agent account. It is
-- independent of an operator extension, SIP registrations and tab leases.
ALTER TABLE v2_identity.tenants
    ADD COLUMN IF NOT EXISTS station_limit integer NOT NULL DEFAULT 10000 CHECK (station_limit BETWEEN 0 AND 100000),
    ADD COLUMN IF NOT EXISTS station_count integer NOT NULL DEFAULT 0 CHECK (station_count BETWEEN 0 AND station_limit);
GRANT SELECT(station_count,station_limit) ON v2_identity.tenants TO v2_operator;

-- Recheck the creating administrator after password hashing and any wait
-- for a seat. A concurrent logout cannot pass this point until commit.
CREATE OR REPLACE FUNCTION v2_identity.lock_admin_session(fingerprint bytea)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path=pg_catalog SET lock_timeout='500ms' AS $$
DECLARE t uuid:=nullif(current_setting('app.current_tenant',true),'')::uuid;
BEGIN
    IF t IS NULL OR octet_length(fingerprint) IS DISTINCT FROM 32 THEN RETURN false; END IF;
    PERFORM FROM v2_identity.sessions s WHERE s.tenant_id=t AND s.token_hash=fingerprint FOR KEY SHARE;
    IF NOT FOUND THEN RETURN false; END IF;
    RETURN EXISTS(SELECT FROM v2_identity.sessions s
        JOIN v2_identity.users u ON (u.tenant_id,u.id)=(s.tenant_id,s.user_id)
        JOIN v2_identity.tenants a ON a.id=s.tenant_id
        WHERE s.tenant_id=t AND s.token_hash=fingerprint AND s.expires_at>clock_timestamp()
          AND a.active AND u.active AND u.role='admin');
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.lock_admin_session(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.lock_admin_session(bytea) TO v2_identity;

CREATE TABLE IF NOT EXISTS v2_identity.agent_stations (
    tenant_id uuid NOT NULL,
    user_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    PRIMARY KEY (tenant_id,user_id),
    UNIQUE (tenant_id,id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES v2_identity.users(tenant_id,id) ON DELETE CASCADE
);
ALTER TABLE v2_identity.agent_stations ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.agent_stations FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS station_scope ON v2_identity.agent_stations;
CREATE POLICY station_scope ON v2_identity.agent_stations TO v2_schema_owner,v2_identity
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_identity.agent_stations FROM PUBLIC,v2_identity,v2_operator,v2_routing;
GRANT SELECT ON v2_identity.agent_stations TO v2_identity;

CREATE OR REPLACE FUNCTION v2_identity.station_capacity()
RETURNS TABLE(used integer, maximum integer) LANGUAGE sql STABLE SECURITY DEFINER
SET search_path=pg_catalog AS $$
    SELECT station_count,station_limit FROM v2_identity.tenants
    WHERE id=nullif(current_setting('app.current_tenant',true),'')::uuid AND active
$$;
REVOKE ALL ON FUNCTION v2_identity.station_capacity() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.station_capacity() TO v2_identity;

CREATE OR REPLACE FUNCTION v2_identity.maintain_station() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE
    had boolean := TG_OP<>'INSERT' AND OLD.active AND OLD.role='agent';
    needs boolean := TG_OP<>'DELETE' AND NEW.active AND NEW.role='agent';
    t uuid := coalesce(NEW.tenant_id,OLD.tenant_id);
    prev text := current_setting('app.current_tenant',true);
BEGIN
    IF TG_OP='UPDATE' AND (had OR needs) AND (OLD.tenant_id,OLD.id)<>(NEW.tenant_id,NEW.id) THEN
        RAISE EXCEPTION 'agent identity cannot change' USING ERRCODE='23514';
    END IF;
    IF had<>needs THEN
        IF TG_WHEN='BEFORE' THEN
            -- Take the lifecycle lock before the INSERT's tenant FK lock.
            -- Charge only in AFTER so a duplicate DO NOTHING is harmless.
            PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
        ELSE
            PERFORM set_config('app.current_tenant',t::text,true);
            IF needs THEN
                UPDATE v2_identity.tenants SET station_count=station_count+1
                WHERE id=t AND active AND station_count<station_limit;
                IF NOT FOUND THEN RAISE EXCEPTION 'agent station unavailable' USING ERRCODE='P7147'; END IF;
                INSERT INTO v2_identity.agent_stations(tenant_id,user_id) VALUES(t,NEW.id);
            ELSE
                DELETE FROM v2_identity.agent_presence WHERE tenant_id=t AND user_id=OLD.id;
                -- A physical user delete can already have cascaded.
                DELETE FROM v2_identity.agent_stations WHERE tenant_id=t AND user_id=OLD.id;
                UPDATE v2_identity.tenants SET station_count=station_count-1 WHERE id=t;
            END IF;
            PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
        END IF;
    END IF;
    IF TG_OP='DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.maintain_station() FROM PUBLIC;
DROP TRIGGER IF EXISTS station_lock ON v2_identity.users;
CREATE TRIGGER station_lock BEFORE INSERT OR UPDATE OF active,role,id,tenant_id OR DELETE ON v2_identity.users
    FOR EACH ROW EXECUTE FUNCTION v2_identity.maintain_station();
DROP TRIGGER IF EXISTS station_sync ON v2_identity.users;
CREATE TRIGGER station_sync AFTER INSERT OR UPDATE OF active,role,id,tenant_id OR DELETE ON v2_identity.users
    FOR EACH ROW EXECUTE FUNCTION v2_identity.maintain_station();

-- Upgrade existing accounts, including retained accounts of suspended
-- tenants. Reapplying preserves every station id and reconciles counts.
DO $$
DECLARE t uuid; n integer; prev text:=current_setting('app.current_tenant',true);
BEGIN
    FOR t IN SELECT id FROM v2_identity.tenants ORDER BY id LOOP
        PERFORM set_config('app.current_tenant',t::text,true);
        INSERT INTO v2_identity.agent_stations(tenant_id,user_id)
          SELECT tenant_id,id FROM v2_identity.users WHERE tenant_id=t AND active AND role='agent'
          ON CONFLICT(tenant_id,user_id) DO NOTHING;
        SELECT count(*) INTO n FROM v2_identity.agent_stations WHERE tenant_id=t;
        -- Grandfather a legacy directory above the default without granting
        -- extra seats. An already configured lower ceiling must still fail.
        UPDATE v2_identity.tenants SET station_count=n,
            station_limit=CASE WHEN station_count=0 AND station_limit=10000 THEN greatest(n,station_limit) ELSE station_limit END
            WHERE id=t AND station_count<>n;
    END LOOP;
    PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
END;
$$;

-- O2 staff login aliases. An old ID stays reserved for the same tenant
-- and UUID after a rename or retirement. It never grants a session.
CREATE TABLE IF NOT EXISTS v2_identity.login_aliases (
    tenant_id uuid NOT NULL,
    user_id uuid NOT NULL,
    login_id text COLLATE "C" NOT NULL CHECK (login_id ~ '^[a-z][a-z0-9._-]{2,63}$'),
    is_current boolean NOT NULL,
    PRIMARY KEY (tenant_id,login_id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES v2_identity.users(tenant_id,id)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_current_login ON v2_identity.login_aliases(tenant_id,user_id) WHERE is_current;
CREATE INDEX IF NOT EXISTS staff_login_history ON v2_identity.login_aliases(tenant_id,user_id,login_id);
ALTER TABLE v2_identity.login_aliases ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.login_aliases FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_identity.login_aliases FROM PUBLIC,v2_identity;
GRANT SELECT ON v2_identity.login_aliases TO v2_identity;
DROP POLICY IF EXISTS alias_scope ON v2_identity.login_aliases;
CREATE POLICY alias_scope ON v2_identity.login_aliases FOR SELECT TO v2_schema_owner
    USING (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS alias_login ON v2_identity.login_aliases;
CREATE POLICY alias_login ON v2_identity.login_aliases FOR SELECT TO v2_identity
    USING (is_current AND tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid);
