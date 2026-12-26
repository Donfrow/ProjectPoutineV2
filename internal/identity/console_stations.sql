-- OPC-6. The operator login does not receive table access to users,
-- credentials, phone proofs, routing work or raw switch information.
-- Load under v2_schema_owner after the console and phone migrations.
CREATE OR REPLACE FUNCTION v2_identity.console_station_endpoints()
 RETURNS TABLE(user_id uuid,extension_id uuid,number text,realm text,proof text,seen timestamptz,expires timestamptz)
 LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF to_regprocedure('v2_identity.station_endpoints()') IS NOT NULL THEN
   RETURN QUERY SELECT * FROM v2_identity.station_endpoints();
 ELSE
   -- A base install can list the operator's extensions but cannot establish
   -- either a directory assignment or the state of the switch.
   RETURN QUERY
     SELECT NULL::uuid,e.id,e.settings->>'extension',d.settings->>'domain','unknown'::text,NULL::timestamptz,NULL::timestamptz
     FROM v2_identity.console_telecom e LEFT JOIN v2_identity.console_telecom d
       ON d.tenant_id=e.tenant_id AND d.kind='domain' AND d.id::text=e.settings->>'domain'
     WHERE e.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND e.kind='extension';
 END IF;
END $$;
REVOKE ALL ON FUNCTION v2_identity.console_station_endpoints() FROM PUBLIC;

CREATE OR REPLACE FUNCTION v2_identity.console_station_page(t uuid,search_text text,registration text,after_key text)
 RETURNS TABLE(row_key text,station_id uuid,user_id uuid,display_name text,email text,extension_id uuid,
   extension text,realm text,proof text,seen timestamptz,expires timestamptz,
   lease_generation uuid,lease_expires timestamptz,can_release boolean)
 LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF t IS NULL OR t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
    OR length(search_text)>120 OR registration NOT IN ('','registered','unregistered','unknown')
 THEN RETURN; END IF;
 RETURN QUERY WITH inventory AS (
   SELECT CASE WHEN s.id IS NULL THEN 'e'||ep.extension_id::text ELSE 's'||s.id::text END AS k,
     s.id AS sid,u.id AS uid,u.display_name AS label,u.email AS login,
     ep.extension_id AS eid,ep.number AS num,ep.realm AS domain,
     CASE WHEN ep.proof IN ('registered','unregistered') AND ep.seen IS NOT NULL
       AND ep.expires>statement_timestamp() THEN ep.proof ELSE 'unknown' END AS state,
     ep.seen AS observed,ep.expires AS deadline
   FROM (SELECT st.id,st.user_id FROM v2_identity.agent_stations st WHERE st.tenant_id=t) s
   FULL JOIN v2_identity.console_station_endpoints() ep ON ep.user_id=s.user_id
   LEFT JOIN v2_identity.users u ON u.tenant_id=t AND u.id=coalesce(s.user_id,ep.user_id) AND u.active
 ), page AS MATERIALIZED (
   SELECT i.* FROM inventory i WHERE i.k>after_key AND (registration='' OR i.state=registration)
    AND (search_text='' OR strpos(lower(concat_ws(' ',i.label,i.login,i.num,i.domain)),lower(search_text))>0
         OR lower(search_text) IN (i.sid::text,i.uid::text,i.eid::text))
   ORDER BY i.k LIMIT 51
 )
 SELECT p.k,p.sid,p.uid,p.label,p.login,p.eid,p.num,p.domain,p.state,p.observed,p.deadline,
    l.generation,l.expires_at,CASE WHEN l.generation IS NOT NULL AND org.active
      THEN v2_identity.phone_release_safe(t,p.uid) ELSE false END
 FROM page p JOIN v2_identity.tenants org ON org.id=t
 LEFT JOIN v2_identity.phone_leases l ON l.tenant_id=t AND l.user_id=p.uid AND l.station_id=p.sid
    AND l.expires_at>statement_timestamp()
 ORDER BY p.k;
END $$;
REVOKE ALL ON FUNCTION v2_identity.console_station_page(uuid,text,text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.console_station_page(uuid,text,text,text) TO v2_operator;

-- PHN-1. Release only this specific browser lease. No SIP contact, user
-- session, provisioned station or call is modified by this operation.
CREATE OR REPLACE FUNCTION v2_identity.console_release_phone(t uuid,station uuid,expected uuid,
 actor_name text,actor_revision bigint,reason text)
 RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE who uuid;
BEGIN
 IF t IS NULL OR t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
    OR reason IS NULL OR reason NOT IN ('stuck','security') THEN RETURN false; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 PERFORM FROM v2_identity.system_accounts a WHERE a.username=actor_name AND a.revision=actor_revision
   AND a.enabled AND NOT a.must_change AND a.access_role IN ('owner','telephony') FOR SHARE;
 IF NOT FOUND THEN RETURN false; END IF;
 SELECT l.user_id INTO who FROM v2_identity.phone_leases l
   JOIN v2_identity.agent_stations s ON (s.tenant_id,s.user_id,s.id)=(l.tenant_id,l.user_id,l.station_id)
   JOIN v2_identity.users u ON (u.tenant_id,u.id)=(s.tenant_id,s.user_id) AND u.active AND u.role='agent'
   JOIN v2_identity.tenants org ON org.id=s.tenant_id AND org.active
   WHERE l.tenant_id=t AND l.station_id=station AND l.generation=expected FOR UPDATE OF l;
 IF NOT FOUND OR v2_identity.phone_release_safe(t,who) IS NOT TRUE THEN RETURN false; END IF;
 DELETE FROM v2_identity.phone_leases WHERE tenant_id=t AND station_id=station AND user_id=who
   AND generation=expected AND expires_at>clock_timestamp();
 IF NOT FOUND THEN RETURN false; END IF;
 INSERT INTO v2_identity.console_audit(actor,action,tenant_id,target)
   VALUES(actor_name,'station.release.'||reason,t,station::text);
 RETURN true;
END $$;
REVOKE ALL ON FUNCTION v2_identity.console_release_phone(uuid,uuid,uuid,text,bigint,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.console_release_phone(uuid,uuid,uuid,text,bigint,text) TO v2_operator;

-- A route pins both its source number and any open/closed extension to a
-- specific revision. Project only their IDs. NULL means dependencies could
-- not be checked. An installation without Tenant Admin has no such routes.
CREATE OR REPLACE FUNCTION v2_identity.console_route_pins(t uuid)
 RETURNS jsonb LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE cfg jsonb; routes jsonb; route jsonb; dst jsonb; pins uuid[]:='{}';
BEGIN
 IF t IS NULL OR t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
   THEN RETURN NULL; END IF;
 IF to_regnamespace('v2_tenantadmin') IS NULL THEN RETURN '{}'; END IF;
 -- Without a setup read policy FORCE RLS could hide an existing tenant row.
 IF NOT EXISTS (SELECT FROM pg_policy WHERE polrelid=to_regclass('v2_tenantadmin.setup')
     AND polname IN ('dial_scope','inbound_settings_scope') AND polcmd='r'
     AND 'v2_schema_owner'::regrole=ANY(polroles)) THEN RETURN NULL; END IF;
 SELECT s.config INTO cfg FROM v2_tenantadmin.setup s WHERE s.tenant_id=t;
 IF NOT FOUND THEN RETURN '{}'; END IF;
 IF jsonb_typeof(cfg) IS DISTINCT FROM 'object'
    OR (cfg ? 'Routing' AND jsonb_typeof(cfg->'Routing')<>'object') THEN RETURN NULL; END IF;
 routes:=nullif(cfg#>'{Routing,Routes}','null');
 IF routes IS NULL THEN RETURN '{}'; END IF;
 IF jsonb_typeof(routes)<>'array' THEN RETURN NULL; END IF;
 FOR route IN SELECT value FROM jsonb_array_elements(routes) LOOP
   IF jsonb_typeof(route->'ResourceID') IS DISTINCT FROM 'string' THEN RETURN NULL; END IF;
   pins:=array_append(pins,(route->>'ResourceID')::uuid);
   FOREACH dst IN ARRAY ARRAY[route->'Open',route->'Closed'] LOOP
     IF dst IS NULL THEN CONTINUE; END IF;
     IF jsonb_typeof(dst)<>'object' THEN RETURN NULL; END IF;
     IF dst->>'Kind'='extension' THEN
       IF jsonb_typeof(dst->'ID') IS DISTINCT FROM 'string' THEN RETURN NULL; END IF;
       pins:=array_append(pins,(dst->>'ID')::uuid);
     ELSIF coalesce(dst->>'Kind','') NOT IN ('queue','workflow')
        AND (coalesce(dst->>'Kind','')<>'' OR coalesce(dst->>'ID','')<>'') THEN RETURN NULL;
     END IF;
   END LOOP;
 END LOOP;
 RETURN (SELECT coalesce(jsonb_object_agg(id::text,true),'{}') FROM unnest(pins) AS ids(id));
EXCEPTION WHEN invalid_text_representation OR undefined_table OR undefined_column OR insufficient_privilege THEN
 RETURN NULL;
END $$;
REVOKE ALL ON FUNCTION v2_identity.console_route_pins(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.console_route_pins(uuid) TO v2_operator;

-- Enforce the same invariant on direct SQL writes. Take the setup writer's
-- tenant lock before reading pins, including for a concurrent route change.
CREATE OR REPLACE FUNCTION v2_identity.protect_inbound_route()
 RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE prev text:=current_setting('app.current_tenant',true); pins jsonb;
BEGIN
 IF TG_OP='UPDATE' AND (NEW.tenant_id,NEW.id,NEW.kind,NEW.revision,NEW.settings)
   IS NOT DISTINCT FROM (OLD.tenant_id,OLD.id,OLD.kind,OLD.revision,OLD.settings) THEN RETURN NEW; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(OLD.tenant_id::text,963634));
 -- Tenant deletion cascades both the setup and its resources.
 IF TG_OP='DELETE' AND NOT EXISTS (SELECT FROM v2_identity.tenants WHERE id=OLD.tenant_id)
   THEN RETURN OLD; END IF;
 PERFORM set_config('app.current_tenant',OLD.tenant_id::text,true);
 pins:=v2_identity.console_route_pins(OLD.tenant_id);
 PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
 IF pins IS NULL OR pins ? OLD.id::text THEN
   RAISE EXCEPTION 'Check and reassign or remove the dependent inbound route in Tenant Admin first'
     USING ERRCODE='23503',CONSTRAINT='console_telecom_inbound_route';
 END IF;
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION v2_identity.protect_inbound_route() FROM PUBLIC;
DROP TRIGGER IF EXISTS protect_inbound_route ON v2_identity.console_telecom;
CREATE TRIGGER protect_inbound_route BEFORE UPDATE OR DELETE ON v2_identity.console_telecom
 FOR EACH ROW WHEN (OLD.kind IN ('did','smsnumber','extension'))
 EXECUTE FUNCTION v2_identity.protect_inbound_route();
