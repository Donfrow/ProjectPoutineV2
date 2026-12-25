-- TOP-2, INV-3. Optional private services only. Apply as bootstrap in the
-- application database after the Identity and History migrations. Supply
-- independent passwords through the site's secret provisioning mechanism.
BEGIN;
SET LOCAL search_path = pg_catalog;
DO $core$
DECLARE
    reader text;
BEGIN
    FOREACH reader IN ARRAY ARRAY['v2_core_session', 'v2_core_history'] LOOP
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = reader) THEN
            EXECUTE format('CREATE ROLE %I LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS', reader);
        END IF;
        IF EXISTS (
            SELECT FROM pg_roles r WHERE r.rolname = reader
            AND (NOT r.rolcanlogin OR r.rolinherit OR r.rolsuper OR r.rolcreatedb OR r.rolcreaterole
                OR r.rolreplication OR r.rolbypassrls
                OR EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member, roleid)))
        ) THEN
            RAISE EXCEPTION 'Unsafe core reader role';
        END IF;
        EXECUTE format('GRANT CONNECT ON DATABASE %I TO %I', current_database(), reader);
    END LOOP;
    IF EXISTS (
        SELECT FROM pg_class WHERE oid IN ('v2_identity.users'::regclass,
            'v2_identity.sessions'::regclass, 'v2_history.events'::regclass)
        AND NOT (relrowsecurity AND relforcerowsecurity)
    ) THEN
        RAISE EXCEPTION 'Core readers require forced row security';
    END IF;
END;
$core$;

-- Session lookup uses the existing tenant_scope policy on sessions.
GRANT USAGE ON SCHEMA v2_identity TO v2_core_session;
GRANT SELECT (tenant_id, token_hash, user_id, expires_at) ON v2_identity.sessions TO v2_core_session;
GRANT SELECT (tenant_id, id, role, active) ON v2_identity.users TO v2_core_session;
GRANT EXECUTE ON FUNCTION v2_identity.routing_active() TO v2_core_session;
DROP POLICY IF EXISTS core_session_user ON v2_identity.users;
CREATE POLICY core_session_user ON v2_identity.users FOR SELECT TO v2_core_session
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);

GRANT USAGE ON SCHEMA v2_history TO v2_core_history;
GRANT SELECT (tenant_id, event_id, interaction_id, revision, kind, occurred_at) ON v2_history.events TO v2_core_history;
DROP POLICY IF EXISTS core_history_reader ON v2_history.events;
CREATE POLICY core_history_reader ON v2_history.events FOR SELECT TO v2_core_history
    USING (tenant_id = nullif(current_setting('app.current_tenant', true), '')::uuid);
COMMIT;
