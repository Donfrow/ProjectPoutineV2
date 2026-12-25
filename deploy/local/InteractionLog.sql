-- LOG-1 / ILG-9. Bootstrap only. Apply after Identity and the History projector.
BEGIN;
SET LOCAL search_path = pg_catalog;
DO $role$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_interaction_log') THEN
        CREATE ROLE v2_interaction_log LOGIN NOINHERIT NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION;
    END IF;
    IF EXISTS (SELECT FROM pg_roles r WHERE rolname='v2_interaction_log'
       AND (NOT rolcanlogin OR rolinherit OR rolsuper OR rolbypassrls OR rolcreatedb OR rolcreaterole OR rolreplication
            OR EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid)))) THEN
        RAISE EXCEPTION 'Unsafe Interaction Log login';
    END IF;
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO v2_interaction_log', current_database());
END;
$role$;

SET LOCAL ROLE v2_schema_owner;
CREATE SCHEMA IF NOT EXISTS v2_interaction_log;
REVOKE ALL ON SCHEMA v2_interaction_log FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_interaction_log TO v2_interaction_log;

-- A migration replay must not reset the start of the narrative (ILG-2).
CREATE TABLE IF NOT EXISTS v2_interaction_log.installation (
    singleton boolean PRIMARY KEY CHECK(singleton),
    started_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
INSERT INTO v2_interaction_log.installation(singleton) VALUES(true) ON CONFLICT DO NOTHING;

-- ILG-11 scheduler metadata only. This registry has no runtime table grants.
CREATE TABLE IF NOT EXISTS v2_interaction_log.registry (
    tenant_id uuid PRIMARY KEY REFERENCES v2_identity.tenants(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS v2_interaction_log.readers (
    tenant_id uuid NOT NULL REFERENCES v2_interaction_log.registry(tenant_id) ON DELETE CASCADE,
    user_id uuid NOT NULL,
    PRIMARY KEY (tenant_id,user_id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES v2_identity.users(tenant_id,id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS v2_interaction_log.audit (
    tenant_id uuid NOT NULL REFERENCES v2_interaction_log.registry(tenant_id) ON DELETE CASCADE,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    actor uuid NOT NULL,
    interaction_id uuid NOT NULL,
    entries integer NOT NULL CHECK(entries BETWEEN 0 AND 500),
    accessed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id,id)
);
CREATE INDEX IF NOT EXISTS audit_expiry ON v2_interaction_log.audit(tenant_id,accessed_at);
REVOKE ALL ON ALL TABLES IN SCHEMA v2_interaction_log FROM PUBLIC, v2_interaction_log;
DO $scope$
DECLARE tab text;
BEGIN
    FOREACH tab IN ARRAY ARRAY['readers','audit'] LOOP
        EXECUTE format('ALTER TABLE v2_interaction_log.%I ENABLE ROW LEVEL SECURITY',tab);
        EXECUTE format('ALTER TABLE v2_interaction_log.%I FORCE ROW LEVEL SECURITY',tab);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_interaction_log.%I',tab);
        EXECUTE format('CREATE POLICY tenant_scope ON v2_interaction_log.%I TO v2_schema_owner
            USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',tab);
    END LOOP;
END;
$scope$;
DROP POLICY IF EXISTS narrative_scope ON v2_history.events;
CREATE POLICY narrative_scope ON v2_history.events FOR SELECT TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

-- Restricted to bootstrap administration. A role assignment alone never grants reads.
CREATE OR REPLACE FUNCTION v2_interaction_log.set_access(t uuid, actor uuid, enabled boolean)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $access$
DECLARE prior_scope text := current_setting('app.current_tenant', true);
BEGIN
    PERFORM set_config('app.current_tenant', t::text, true);
    IF enabled IS NULL OR t IS NULL OR actor IS NULL THEN
        RAISE EXCEPTION 'Invalid Interaction Log grant';
    END IF;
    IF NOT enabled THEN
        DELETE FROM v2_interaction_log.readers WHERE tenant_id=t AND user_id=actor;
        PERFORM set_config('app.current_tenant',coalesce(prior_scope,''),true);
        RETURN;
    END IF;
    PERFORM FROM v2_identity.users u JOIN v2_identity.tenants a ON a.id=u.tenant_id
        WHERE u.tenant_id=t AND u.id=actor AND u.active AND a.active AND u.role='admin'
        FOR SHARE OF u,a;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'An active tenant administrator is required';
    END IF;
    INSERT INTO v2_interaction_log.registry VALUES (t) ON CONFLICT DO NOTHING;
    INSERT INTO v2_interaction_log.readers VALUES (t,actor) ON CONFLICT DO NOTHING;
    PERFORM set_config('app.current_tenant',coalesce(prior_scope,''),true);
END;
$access$;

-- A read does not copy the independent History projection into another archive.
-- Verify the actual cookie fingerprint while holding the permission through audit.
CREATE OR REPLACE FUNCTION v2_interaction_log.timeline(fingerprint bytea, wanted uuid)
RETURNS TABLE (granted boolean, event_id uuid, revision bigint, kind text, occurred_at timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $read$
DECLARE
    t uuid := nullif(current_setting('app.current_tenant',true),'')::uuid;
    who uuid;
    total integer;
BEGIN
    SELECT s.user_id INTO who FROM v2_identity.sessions s
        JOIN v2_identity.users u ON (u.tenant_id,u.id)=(s.tenant_id,s.user_id)
        JOIN v2_identity.tenants a ON a.id=s.tenant_id
        JOIN v2_interaction_log.readers g ON (g.tenant_id,g.user_id)=(s.tenant_id,s.user_id)
        WHERE s.tenant_id=t AND s.token_hash=fingerprint AND s.expires_at>clock_timestamp()
          AND u.active AND u.role='admin' AND a.active FOR SHARE OF s,u,a,g;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false,wanted,0::bigint,''::text,statement_timestamp();
        RETURN;
    END IF;
    RETURN QUERY SELECT true,e.event_id,e.revision,e.kind,e.occurred_at
        FROM v2_history.events e
        WHERE e.tenant_id=t AND e.interaction_id=wanted
          AND e.received_at >= (SELECT started_at FROM v2_interaction_log.installation WHERE singleton)
          AND e.occurred_at >= statement_timestamp()-interval '2160 hours'
        ORDER BY e.occurred_at,e.received_at,e.event_id LIMIT 501;
    GET DIAGNOSTICS total = ROW_COUNT;
    INSERT INTO v2_interaction_log.audit(tenant_id,actor,interaction_id,entries)
        VALUES(t,who,wanted,least(total,500));
END;
$read$;

CREATE OR REPLACE FUNCTION v2_interaction_log.tenant_page(after_id uuid)
RETURNS SETOF uuid LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $page$
    SELECT tenant_id FROM v2_interaction_log.registry
    WHERE after_id IS NULL OR tenant_id>after_id ORDER BY tenant_id LIMIT 32
$page$;

CREATE OR REPLACE FUNCTION v2_interaction_log.expire(t uuid)
RETURNS integer LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $expire$
DECLARE n integer;
    prior_scope text := current_setting('app.current_tenant', true);
BEGIN
    PERFORM set_config('app.current_tenant',t::text,true);
    DELETE FROM v2_interaction_log.audit a WHERE a.tenant_id=t AND a.id IN
        (SELECT id FROM v2_interaction_log.audit
         WHERE tenant_id=t AND accessed_at<statement_timestamp()-interval '2160 hours'
         ORDER BY accessed_at LIMIT 1000 FOR UPDATE SKIP LOCKED);
    GET DIAGNOSTICS n = ROW_COUNT;
    PERFORM set_config('app.current_tenant',coalesce(prior_scope,''),true);
    RETURN n;
END;
$expire$;

-- Owner-only purge also removes all dependent grants and access audit rows.
CREATE OR REPLACE FUNCTION v2_interaction_log.purge(t uuid)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $purge$
BEGIN
    IF t IS NULL OR t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
        RAISE EXCEPTION 'Tenant scope required for interaction log purge';
    END IF;
    PERFORM FROM v2_identity.tenants WHERE id=t AND NOT active FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'Suspend the tenant before purging interaction logs'; END IF;
    DELETE FROM v2_interaction_log.registry WHERE tenant_id=t;
END;
$purge$;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA v2_interaction_log FROM PUBLIC, v2_interaction_log;
GRANT EXECUTE ON FUNCTION v2_interaction_log.timeline(bytea,uuid),
    v2_interaction_log.tenant_page(uuid), v2_interaction_log.expire(uuid) TO v2_interaction_log;
COMMIT;
