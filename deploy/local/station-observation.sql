-- OPC-6. Apply after Voice and the tenant directory and cleanup migrations.
-- Current observation only. Neither SIP contacts nor registration tokens
-- enter the database, and the operator receives no access to setup tables.
BEGIN;
SET LOCAL lock_timeout='3s';
SET LOCAL ROLE v2_schema_owner;

CREATE TABLE IF NOT EXISTS v2_voice.registration_reports (
 tenant_id uuid PRIMARY KEY REFERENCES v2_identity.tenants(id) ON DELETE CASCADE,
 binding uuid, observation uuid, seen timestamptz,
 changed_at timestamptz NOT NULL DEFAULT '-infinity',
 contacts jsonb NOT NULL DEFAULT '{}', blocked jsonb NOT NULL DEFAULT '{}'
);
ALTER TABLE v2_voice.registration_reports ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.registration_reports FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS registration_scope ON v2_voice.registration_reports;
CREATE POLICY registration_scope ON v2_voice.registration_reports TO v2_schema_owner
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
 WITH CHECK(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_voice.registration_reports FROM PUBLIC,v2_routing,v2_operator,v2_identity;
DROP POLICY IF EXISTS registration_read ON v2_voice.observations;
CREATE POLICY registration_read ON v2_voice.observations FOR SELECT TO v2_schema_owner
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

-- Resolve the extension's own domain, never a trunk's realm. A malformed or
-- non-unique mapping must not assign a switch registration to a person.
CREATE OR REPLACE VIEW v2_identity.station_addresses WITH (security_barrier=true) AS
 WITH scope AS (SELECT nullif(current_setting('app.current_tenant',true),'')::uuid AS t),
 links AS (
  SELECT link->>'ExtensionID' AS ext, link->>'UserID' AS uid,
    count(*) OVER (PARTITION BY link->>'ExtensionID') AS owners,
    count(*) OVER (PARTITION BY link->>'UserID') AS devices
  FROM v2_tenantadmin.setup s JOIN scope ON s.tenant_id=t
  CROSS JOIN LATERAL jsonb_array_elements(nullif(s.config#>'{People,Extensions}','null')) link
 ), assignments AS (
  SELECT ext, min(uid) AS uid, bool_and(owners=1 AND devices=1) AS valid FROM links GROUP BY ext
 ), addresses AS (
  SELECT e.id AS extension_id,e.settings->>'extension' AS number,
   lower(d.settings->>'domain') AS realm, u.id AS user_id,
   (l.ext IS NULL OR (l.valid AND u.id IS NOT NULL)) AS owner_ok
  FROM v2_identity.console_telecom e JOIN scope ON e.tenant_id=t
  LEFT JOIN v2_identity.console_telecom d ON d.tenant_id=e.tenant_id AND d.kind='domain'
   AND d.id::text=e.settings->>'domain'
  LEFT JOIN assignments l ON l.ext=e.id::text
  LEFT JOIN v2_identity.users u ON u.tenant_id=e.tenant_id AND u.active AND u.id::text=l.uid AND l.valid
  WHERE e.kind='extension'
 )
 SELECT a.*, number||'@'||realm AS address,
   (owner_ok AND number ~ '^[0-9]{1,12}$' AND length(realm)<=253
    AND realm ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?([.][a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$'
    AND realm !~ '^([0-9]+[.]){3}[0-9]+$' AND
    NOT EXISTS (SELECT FROM v2_identity.console_telecom x
     WHERE x.kind='domain' AND lower(x.settings->>'domain')=a.realm
     AND x.settings->>'domain'<>a.realm)) AS valid
 FROM addresses a;
REVOKE ALL ON v2_identity.station_addresses FROM PUBLIC,v2_operator,v2_identity,v2_routing;

-- Reject incomplete reports in their entirety. Accept only the enabled
-- generation's live observation, with monotonic switch capture times.
CREATE OR REPLACE FUNCTION v2_voice.observe_registrations(
 t uuid, generation_id uuid, observation_id uuid, captured timestamptz, entries jsonb)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='500ms' AS $$
DECLARE now_at timestamptz; snapshot jsonb;
BEGIN
 IF t IS NULL OR t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid OR
    jsonb_typeof(entries) IS DISTINCT FROM 'array' OR jsonb_array_length(entries)>512 THEN RETURN false; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 now_at:=clock_timestamp();
 IF captured IS NULL OR captured<now_at-interval '10 seconds' OR captured>now_at
  OR NOT EXISTS(SELECT FROM v2_voice.observations o
   JOIN v2_voice.bindings b ON b.tenant_id=t AND b.generation=o.binding AND b.enabled
   JOIN v2_identity.tenants a ON a.id=t AND a.active
   WHERE o.tenant_id=t AND o.binding=generation_id AND o.id=observation_id AND o.retired_at IS NULL
     AND o.opened_at<=captured)
 THEN RETURN false; END IF;
 SELECT coalesce(jsonb_object_agg(a.address,(r->>'expires')::bigint),'{}'::jsonb)
 INTO snapshot FROM jsonb_array_elements(entries) r
 JOIN v2_identity.station_addresses a ON a.number=r->>'number' AND a.realm=r->>'realm' AND a.valid
 WHERE jsonb_typeof(r->'expires')='number'
   AND (r->>'expires')::bigint>extract(epoch FROM greatest(captured,now_at))
   AND (r->>'expires')::bigint<=253402300799;
 IF (SELECT count(*) FROM jsonb_object_keys(snapshot))<>jsonb_array_length(entries) THEN RETURN false; END IF;
 INSERT INTO v2_voice.registration_reports AS h(tenant_id,binding,observation,seen,contacts)
 VALUES(t,generation_id,observation_id,captured,snapshot)
 ON CONFLICT(tenant_id) DO UPDATE SET binding=excluded.binding,observation=excluded.observation,
   seen=excluded.seen,
   -- A NULL binding marks an edit. A sample could have been taken after
   -- the trigger but before its transaction committed. The first good
   -- report under this lock only establishes a post-commit cutoff.
   changed_at=CASE WHEN h.binding IS NULL THEN clock_timestamp() ELSE h.changed_at END,
   contacts=CASE WHEN h.binding IS NULL THEN '{}'::jsonb ELSE excluded.contacts END,
   -- Require a later complete sample with the new address absent before
   -- any positive registration can be attributed to it.
   blocked=CASE WHEN h.binding IS NULL THEN h.blocked ELSE
    coalesce((SELECT jsonb_object_agg(k,true) FROM jsonb_object_keys(h.blocked) k WHERE snapshot ? k),'{}'::jsonb)
   END
 WHERE (h.seen IS NULL OR h.seen<captured) AND h.changed_at<captured;
 RETURN FOUND;
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.observe_registrations(uuid,uuid,uuid,timestamptz,jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.observe_registrations(uuid,uuid,uuid,timestamptz,jsonb) TO v2_routing;

CREATE OR REPLACE FUNCTION v2_identity.station_endpoints()
 RETURNS TABLE(user_id uuid,extension_id uuid,number text,realm text,proof text,seen timestamptz,expires timestamptz)
 LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog AS $$
 WITH report AS (
  SELECT h.* FROM v2_voice.registration_reports h
  JOIN v2_voice.bindings b ON b.tenant_id=h.tenant_id AND b.generation=h.binding AND b.enabled
  JOIN v2_voice.observations o ON o.tenant_id=h.tenant_id AND o.binding=h.binding AND o.id=h.observation
    AND o.retired_at IS NULL AND o.opened_at<=h.seen
  JOIN v2_identity.tenants t ON t.id=h.tenant_id AND t.active
  WHERE h.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND h.seen>h.changed_at
 ), facts AS (
  SELECT a.*,r.seen,r.contacts ? a.address AS present,
    least(r.seen+interval '15 seconds',to_timestamp((r.contacts->>a.address)::bigint)) AS until_at
  FROM v2_identity.station_addresses a LEFT JOIN report r ON a.valid AND NOT (r.blocked ? a.address)
 )
 SELECT f.user_id,f.extension_id,f.number,f.realm,
  CASE WHEN f.until_at IS NULL OR f.until_at<=clock_timestamp() THEN 'unknown'
       WHEN f.present THEN 'registered' ELSE 'unregistered' END, f.seen,f.until_at FROM facts f
$$;
REVOKE ALL ON FUNCTION v2_identity.station_endpoints() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.station_endpoints() TO v2_operator;

-- Fence reports captured while an assignment, credential or realm changed.
-- Revisions for other settings do not disturb the station evidence.
CREATE OR REPLACE FUNCTION v2_voice.invalidate_registration_map() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE
 prev text:=current_setting('app.current_tenant',true);
 t uuid:=coalesce(NEW.tenant_id,OLD.tenant_id);
 before_links jsonb;
 after_links jsonb;
 affected jsonb:='{}';
 edit bigint;
BEGIN
 -- A tenant-wide cascade also removes reports. It must not recreate them.
 IF TG_OP='DELETE' AND NOT EXISTS(SELECT FROM v2_identity.tenants WHERE id=t) THEN RETURN OLD; END IF;
 IF TG_TABLE_NAME='setup' THEN
  before_links:=coalesce(nullif(OLD.config#>'{People,Extensions}','null'),'[]');
  after_links:=coalesce(nullif(NEW.config#>'{People,Extensions}','null'),'[]');
  IF before_links=after_links THEN RETURN NEW; END IF;
 ELSIF coalesce(OLD.kind,NEW.kind) NOT IN ('extension','domain') THEN
  IF TG_OP='DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
 ELSIF TG_OP='UPDATE' AND
  ROW(OLD.settings->>'domain',OLD.settings->>'extension',OLD.settings->>'credential')
  IS NOT DISTINCT FROM ROW(NEW.settings->>'domain',NEW.settings->>'extension',NEW.settings->>'credential')
 THEN
  RETURN NEW;
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 PERFORM set_config('app.current_tenant',t::text,true);
 IF TG_TABLE_NAME='setup' THEN
  SELECT coalesce(jsonb_object_agg(a.address,true),'{}') INTO affected
  FROM v2_identity.station_addresses a
  WHERE a.address IS NOT NULL AND EXISTS(
   SELECT FROM jsonb_array_elements(before_links) old_link
   WHERE old_link->>'ExtensionID'=a.extension_id::text AND NOT after_links @> jsonb_build_array(old_link)
   UNION ALL
   SELECT FROM jsonb_array_elements(after_links) new_link
   WHERE new_link->>'ExtensionID'=a.extension_id::text AND NOT before_links @> jsonb_build_array(new_link)
  );
 ELSIF TG_OP<>'DELETE' THEN
  -- The trigger runs after changes, so this fences the destination of a
  -- renumber, a domain move and a first assignment to a reused address.
  SELECT coalesce(jsonb_object_agg(a.address,true),'{}') INTO affected
   FROM v2_identity.station_addresses a WHERE a.address IS NOT NULL AND
   ((NEW.kind='extension' AND a.extension_id=NEW.id) OR
    (NEW.kind='domain' AND a.realm=lower(NEW.settings->>'domain')));
 ELSIF OLD.kind='extension' THEN
   UPDATE v2_tenantadmin.setup s SET config=jsonb_set(s.config,'{People,Extensions}',coalesce((
     SELECT jsonb_agg(link ORDER BY i) FROM jsonb_array_elements(s.config#>'{People,Extensions}')
      WITH ORDINALITY AS links(link,i) WHERE link->>'ExtensionID' IS DISTINCT FROM OLD.id::text
    ),'[]'::jsonb)) || jsonb_build_object('EditRevision',greatest(s.revision,(s.config->>'EditRevision')::bigint)+1)
    WHERE s.tenant_id=t AND s.config#>'{People,Extensions}' @> jsonb_build_array(jsonb_build_object('ExtensionID',OLD.id::text))
    RETURNING (s.config->>'EditRevision')::bigint INTO edit;
   IF FOUND THEN
    INSERT INTO v2_tenantadmin.audit(tenant_id,revision,actor,section)
     VALUES(t,edit,'00000000-0000-0000-0000-000000000000','workspace');
   END IF;
 END IF;
 INSERT INTO v2_voice.registration_reports AS h(tenant_id,changed_at,blocked)
  VALUES(t,clock_timestamp(),affected)
  ON CONFLICT(tenant_id) DO UPDATE SET changed_at=clock_timestamp(),binding=NULL,observation=NULL,contacts='{}',
   -- A removed address leaves no history here. Creating it again always
   -- blocks it anew, even under a different tenant.
   blocked=excluded.blocked||coalesce((
    SELECT jsonb_object_agg(a.address,true) FROM v2_identity.station_addresses a WHERE h.blocked ? a.address
   ),'{}'::jsonb);
 PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_voice.invalidate_registration_map() FROM PUBLIC;
DROP TRIGGER IF EXISTS registration_owner_change ON v2_tenantadmin.setup;
CREATE TRIGGER registration_owner_change AFTER INSERT OR UPDATE OF config OR DELETE ON v2_tenantadmin.setup
 FOR EACH ROW EXECUTE FUNCTION v2_voice.invalidate_registration_map();
DROP TRIGGER IF EXISTS registration_endpoint_change ON v2_identity.console_telecom;
CREATE TRIGGER registration_endpoint_change AFTER INSERT OR UPDATE OR DELETE ON v2_identity.console_telecom
 FOR EACH ROW EXECUTE FUNCTION v2_voice.invalidate_registration_map();

-- On upgrade, existing endpoints also start without any trusted history.
-- Retain the current cutoff, blocked addresses and proofs on reapplication.
DO $seed$
DECLARE t uuid; prev text:=current_setting('app.current_tenant',true);
BEGIN
 FOR t IN SELECT DISTINCT tenant_id FROM v2_identity.console_telecom WHERE kind='extension' LOOP
  PERFORM set_config('app.current_tenant',t::text,true);
  INSERT INTO v2_voice.registration_reports(tenant_id,changed_at,blocked)
   SELECT t,clock_timestamp(),coalesce(jsonb_object_agg(address,true),'{}')
   FROM v2_identity.station_addresses WHERE address IS NOT NULL
   ON CONFLICT (tenant_id) DO NOTHING;
 END LOOP;
 PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
END;
$seed$;
COMMIT;
