-- SCH-1, SCH-3, REF-5. Run as bootstrap after the base Identity schema.
BEGIN;
SET LOCAL search_path = pg_catalog;
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_schedule') THEN
        CREATE ROLE v2_schedule LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
    END IF;
    IF EXISTS (SELECT FROM pg_roles WHERE rolname='v2_schedule'
        AND (NOT rolcanlogin OR rolsuper OR rolinherit OR rolbypassrls OR rolcreatedb OR rolcreaterole OR rolreplication
             OR EXISTS(SELECT FROM pg_auth_members WHERE pg_roles.oid IN (member,roleid)))) THEN
        RAISE EXCEPTION 'Unsafe schedule login';
    END IF;
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO v2_schedule', current_database());
END $$;

SET LOCAL ROLE v2_schema_owner;
CREATE SCHEMA IF NOT EXISTS v2_schedule;
REVOKE ALL ON SCHEMA v2_schedule FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_schedule TO v2_schedule;

CREATE TABLE IF NOT EXISTS v2_schedule.calendars(
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    definition jsonb NOT NULL CHECK (jsonb_typeof(definition)='object'),
    editor uuid NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(tenant_id,id)
);

DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_schedule.calendars'::regclass
                   AND conname='calendars_tenant_fk') THEN
        ALTER TABLE v2_schedule.calendars ADD CONSTRAINT calendars_tenant_fk
            FOREIGN KEY(tenant_id) REFERENCES v2_identity.tenants(id) ON DELETE RESTRICT;
    END IF;
END $$;

-- A plain snapshot of active can outlive suspension. Use the same tenant row
-- as lifecycle_step, with no directory access for the service login.
CREATE OR REPLACE FUNCTION v2_schedule.lock_active()
RETURNS boolean LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog AS $$
    SELECT active FROM v2_identity.tenants
    WHERE id=nullif(current_setting('app.current_tenant',true),'')::uuid FOR SHARE
$$;
REVOKE ALL ON FUNCTION v2_schedule.lock_active() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_schedule.lock_active() TO v2_schedule;

-- Published dependencies are owner-managed. An editor cannot detach them.
CREATE TABLE IF NOT EXISTS v2_schedule.uses(
    tenant_id uuid NOT NULL,
    schedule_id uuid NOT NULL,
    owner_kind text NOT NULL CHECK (owner_kind IN ('workflow','campaign','callback')),
    owner_id uuid NOT NULL,
    PRIMARY KEY(tenant_id,schedule_id,owner_kind,owner_id),
    FOREIGN KEY(tenant_id,schedule_id) REFERENCES v2_schedule.calendars(tenant_id,id) ON DELETE RESTRICT
);

DO $$
DECLARE rel text;
BEGIN
    FOREACH rel IN ARRAY ARRAY['calendars','uses'] LOOP
        EXECUTE format('ALTER TABLE v2_schedule.%I ENABLE ROW LEVEL SECURITY',rel);
        EXECUTE format('ALTER TABLE v2_schedule.%I FORCE ROW LEVEL SECURITY',rel);
        EXECUTE format('DROP POLICY IF EXISTS schedule_scope ON v2_schedule.%I',rel);
        EXECUTE format('CREATE POLICY schedule_scope ON v2_schedule.%I TO v2_schedule,v2_schema_owner
        USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)
        WITH CHECK (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
    END LOOP;
END $$;

DROP POLICY IF EXISTS schedule_active ON v2_schedule.calendars;
CREATE POLICY schedule_active ON v2_schedule.calendars AS RESTRICTIVE TO v2_schedule
    USING ((SELECT v2_schedule.lock_active()))
    WITH CHECK ((SELECT v2_schedule.lock_active()));

REVOKE ALL ON v2_schedule.calendars, v2_schedule.uses FROM PUBLIC, v2_schedule;
GRANT SELECT, DELETE, INSERT (tenant_id,definition,editor), UPDATE (definition,editor,version,updated_at)
    ON v2_schedule.calendars TO v2_schedule;
GRANT SELECT ON v2_schedule.uses TO v2_schedule;

-- INV-5. Lifecycle owner sets app.current_tenant transaction-locally first.
CREATE OR REPLACE FUNCTION v2_schedule.purge(target uuid)
RETURNS void LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$
BEGIN
    IF target IS NULL OR target IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
        RAISE EXCEPTION 'Purge requires an inactive tenant and matching owner scope';
    END IF;
    PERFORM FROM v2_identity.tenants WHERE id=target AND NOT active FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Purge requires a suspended tenant';
    END IF;
    IF EXISTS (SELECT FROM v2_schedule.uses WHERE tenant_id=target) THEN
        RAISE EXCEPTION 'Remove required schedule references before purging' USING ERRCODE='23503';
    END IF;
    -- ON DELETE RESTRICT also fences a reference inserted after the check.
    DELETE FROM v2_schedule.calendars WHERE tenant_id=target;
END $$;
REVOKE ALL ON FUNCTION v2_schedule.purge(uuid) FROM PUBLIC, v2_schedule;
COMMIT;
