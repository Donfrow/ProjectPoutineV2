-- Additive operator configuration. Archiving retains the tenant ID, slug and data.
CREATE TABLE IF NOT EXISTS v2_identity.console_tenants (
    tenant_id uuid PRIMARY KEY REFERENCES v2_identity.tenants(id) ON DELETE CASCADE,
    revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
    archived boolean NOT NULL DEFAULT false,
    quality boolean,
    channels jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(channels)='array'),
    limits jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(limits)='object')
);
REVOKE ALL ON v2_identity.console_tenants FROM PUBLIC, v2_identity, v2_routing;
GRANT SELECT, INSERT, UPDATE ON v2_identity.console_tenants TO v2_operator;
GRANT UPDATE(name) ON v2_identity.tenants TO v2_operator;

-- A console save and a concurrent agent creation must spend the same
-- capacity. Only the trigger can change the effective limit in Identity.
CREATE OR REPLACE FUNCTION v2_identity.set_station_limit() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE
    t uuid:=coalesce(NEW.tenant_id,OLD.tenant_id);
    capacity integer:=10000;
BEGIN
    IF TG_OP='UPDATE' AND NEW.tenant_id<>OLD.tenant_id THEN
        RAISE EXCEPTION 'tenant identity cannot change' USING ERRCODE='23514';
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
    IF TG_OP<>'DELETE' AND NEW.limits ? 'capacity.station' THEN
        IF jsonb_typeof(NEW.limits->'capacity.station')<>'number' THEN
            RAISE EXCEPTION 'invalid station limit' USING ERRCODE='23514';
        END IF;
        capacity:=(NEW.limits->>'capacity.station')::integer;
    END IF;
    UPDATE v2_identity.tenants SET station_limit=capacity WHERE id=t AND station_count<=capacity;
    IF NOT FOUND AND EXISTS(SELECT FROM v2_identity.tenants WHERE id=t) THEN
        RAISE EXCEPTION 'station limit below current usage' USING ERRCODE='P7147';
    END IF;
    RETURN NULL;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.set_station_limit() FROM PUBLIC;
DROP TRIGGER IF EXISTS station_limit ON v2_identity.console_tenants;
CREATE TRIGGER station_limit AFTER INSERT OR UPDATE OF limits,tenant_id OR DELETE ON v2_identity.console_tenants
    FOR EACH ROW EXECUTE FUNCTION v2_identity.set_station_limit();

-- Preserve the exact upgrade ceiling for a large pre-station directory.
INSERT INTO v2_identity.console_tenants(tenant_id,limits)
 SELECT id,jsonb_build_object('capacity.station',station_limit)
 FROM v2_identity.tenants WHERE station_limit>10000 AND NOT EXISTS (
    SELECT FROM v2_identity.console_tenants c WHERE c.tenant_id=tenants.id AND c.limits ? 'capacity.station')
 ON CONFLICT(tenant_id) DO UPDATE SET limits=v2_identity.console_tenants.limits || excluded.limits;

-- Expose only the CAS revision, not user identities or session data.
CREATE OR REPLACE FUNCTION v2_identity.console_lifecycle_revision(t uuid)
RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog
AS $$
DECLARE prev text:=current_setting('app.current_tenant',true); rev bigint;
BEGIN
    IF to_regclass('v2_identity.lifecycle_events') IS NULL THEN RETURN 0; END IF;
    PERFORM set_config('app.current_tenant',t::text,true);
    SELECT coalesce(max(revision),0) INTO rev FROM v2_identity.lifecycle_events WHERE tenant_id=t;
    PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
    RETURN rev;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.console_lifecycle_revision(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.console_lifecycle_revision(uuid) TO v2_operator;

-- Expose only the suspension prerequisite. The lifecycle write rechecks it
-- under the tenant lock. Unmigrated tenants cannot be safely suspended.
CREATE OR REPLACE FUNCTION v2_identity.console_work_clear(t uuid)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE prev text:=current_setting('app.current_tenant',true); clear_work boolean;
BEGIN
    IF to_regclass('v2_routing.intake_outbox') IS NULL OR to_regclass('v2_routing.interactions') IS NULL THEN
        RETURN false;
    END IF;
    PERFORM set_config('app.current_tenant',t::text,true);
    SELECT NOT EXISTS(SELECT FROM v2_routing.intake_outbox WHERE tenant_id=t AND delivered_at IS NULL)
       AND NOT EXISTS(SELECT FROM v2_routing.interactions WHERE tenant_id=t AND state NOT IN
        ('completed','abandoned','voice_timed_out','interrupted','transferred','callback_converted','callback_completed'))
        INTO clear_work;
    PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
    RETURN clear_work;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.console_work_clear(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.console_work_clear(uuid) TO v2_operator;

-- Legacy lifecycle callers must restore a retained tenant before reactivation.
CREATE OR REPLACE FUNCTION v2_identity.console_archive_guard()
RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
    IF NEW.active AND EXISTS(SELECT FROM v2_identity.console_tenants WHERE tenant_id=NEW.id AND archived) THEN
        RAISE EXCEPTION 'Restore archived tenant before activation';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.console_archive_guard() FROM PUBLIC;
DROP TRIGGER IF EXISTS console_archive_guard ON v2_identity.tenants;
CREATE TRIGGER console_archive_guard BEFORE UPDATE OF active ON v2_identity.tenants
    FOR EACH ROW EXECUTE FUNCTION v2_identity.console_archive_guard();
