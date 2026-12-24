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
