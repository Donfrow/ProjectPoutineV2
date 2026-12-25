-- Synthetic queue destinations for Task Initiator (INT-2, INT-4, PERM-5).
-- Install after the Identity and Routing schemas, using the bootstrap login.
BEGIN;
SET LOCAL lock_timeout='3s';
SET LOCAL ROLE v2_schema_owner;
SET LOCAL search_path=pg_catalog;

CREATE TABLE IF NOT EXISTS v2_identity.campaign_limits(
 tenant_id uuid PRIMARY KEY REFERENCES v2_identity.tenants ON DELETE CASCADE,
 max_count integer NOT NULL CHECK (max_count BETWEEN 0 AND 1000)
);
CREATE TABLE IF NOT EXISTS v2_identity.campaign_tag_grants(
 tenant_id uuid NOT NULL, user_id uuid NOT NULL, tag text NOT NULL CHECK (tag ~ '^[a-z][a-z0-9_-]{0,39}$'),
 PRIMARY KEY(tenant_id,user_id,tag), FOREIGN KEY(tenant_id,user_id) REFERENCES v2_identity.users ON DELETE CASCADE
);
-- The current destination is required. Pins and prior revisions are historical
-- facts and never keep an otherwise unused destination or campaign alive.
CREATE TABLE IF NOT EXISTS v2_routing.campaigns(
 tenant_id uuid NOT NULL,id uuid NOT NULL DEFAULT gen_random_uuid(),revision bigint NOT NULL DEFAULT 1 CHECK (revision>0),
 name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 80),tag text NOT NULL CHECK (tag ~ '^[a-z][a-z0-9_-]{0,39}$'),
 queue_id uuid NOT NULL,PRIMARY KEY(tenant_id,id),
 FOREIGN KEY(tenant_id,queue_id) REFERENCES v2_routing.queues(tenant_id,id)
);
CREATE UNIQUE INDEX IF NOT EXISTS distinct_campaign_name ON v2_routing.campaigns(tenant_id,lower(name));
CREATE INDEX IF NOT EXISTS campaign_queue ON v2_routing.campaigns(tenant_id,queue_id);
CREATE TABLE IF NOT EXISTS v2_routing.campaign_versions(
 tenant_id uuid NOT NULL REFERENCES v2_identity.tenants ON DELETE CASCADE,
 campaign_id uuid NOT NULL,revision bigint NOT NULL CHECK (revision>0),queue_id uuid NOT NULL,
 name text NOT NULL,tag text NOT NULL,removed boolean NOT NULL,actor uuid NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant_id,campaign_id,revision)
);
CREATE TABLE IF NOT EXISTS v2_routing.campaign_receipts(
 tenant_id uuid NOT NULL,id uuid NOT NULL,campaign_id uuid NOT NULL,revision bigint NOT NULL,
 PRIMARY KEY(tenant_id,id),
 FOREIGN KEY(tenant_id,id) REFERENCES v2_routing.intake_outbox(tenant_id,id) ON DELETE CASCADE,
 FOREIGN KEY(tenant_id,campaign_id,revision) REFERENCES v2_routing.campaign_versions
);
DO $$
DECLARE tab text;
BEGIN
 FOREACH tab IN ARRAY ARRAY['v2_identity.campaign_limits','v2_identity.campaign_tag_grants',
    'v2_routing.campaigns','v2_routing.campaign_versions','v2_routing.campaign_receipts'] LOOP
  EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',tab);
  EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',tab);
  EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON %s',tab);
  EXECUTE format('CREATE POLICY tenant_scope ON %s USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',tab);
  EXECUTE format('REVOKE ALL ON %s FROM PUBLIC,v2_routing',tab);
 END LOOP;
 IF to_regclass('v2_tenantadmin.setup') IS NOT NULL THEN
  DROP POLICY IF EXISTS campaign_resolver ON v2_tenantadmin.setup;
  CREATE POLICY campaign_resolver ON v2_tenantadmin.setup FOR SELECT TO v2_schema_owner
   USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
 END IF;
END;
$$;
GRANT SELECT,INSERT,UPDATE(name,tag,queue_id,revision),DELETE ON v2_routing.campaigns TO v2_routing;
GRANT SELECT,INSERT ON v2_routing.campaign_versions,v2_routing.campaign_receipts TO v2_routing;

-- Resolve the live account or group routing grant under the same per-tenant
-- write fence as cmd/tenantadmin. Delegates additionally need a campaign tag.
-- A tenant with ambiguous ownership cannot mutate or read campaign records.
CREATE OR REPLACE FUNCTION v2_identity.campaign_access(actor uuid, fingerprint bytea)
RETURNS TABLE(is_owner boolean,tags jsonb,max_count integer)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE t uuid:=nullif(current_setting('app.current_tenant',true),'')::uuid;
 owner_id_value uuid; admin_ids uuid[]; cfg jsonb; permitted boolean;
BEGIN
 IF actor IS NULL OR octet_length(fingerprint) IS DISTINCT FROM 32 THEN RETURN; END IF;
 PERFORM FROM v2_identity.tenants WHERE id=t AND active FOR SHARE;
 IF NOT FOUND THEN RETURN; END IF;
 PERFORM FROM v2_identity.sessions WHERE tenant_id=t AND user_id=actor AND token_hash=fingerprint
  AND expires_at>clock_timestamp() FOR SHARE;
 IF NOT FOUND THEN RETURN; END IF;
 PERFORM FROM v2_identity.users WHERE tenant_id=t AND id=actor AND active AND role='admin' FOR SHARE;
 IF NOT FOUND THEN RETURN; END IF;
 SELECT array_agg(id) INTO admin_ids FROM v2_identity.users WHERE tenant_id=t AND active AND role='admin';
 IF admin_ids IS NULL OR NOT actor=ANY(admin_ids) THEN RETURN; END IF;
 IF to_regclass('v2_tenantadmin.setup') IS NOT NULL THEN
  IF NOT EXISTS (SELECT FROM pg_policy WHERE polrelid='v2_tenantadmin.setup'::regclass
      AND polname='campaign_resolver' AND polpermissive AND 'v2_schema_owner'::regrole=ANY(polroles)) THEN
    RAISE EXCEPTION 'Campaign resolver unavailable';
  END IF;
  SELECT owner_id,config INTO owner_id_value,cfg FROM v2_tenantadmin.setup WHERE tenant_id=t;
 END IF;
 IF owner_id_value IS NULL OR NOT owner_id_value=ANY(admin_ids) THEN
  IF cardinality(admin_ids)<>1 THEN RETURN; END IF;
  owner_id_value:=admin_ids[1];
 END IF;
 is_owner:=actor=owner_id_value;
 tags:='[]'::jsonb;
 IF NOT is_owner THEN
  -- Match Config.accountGrants for legacy setup rows. An explicitly
  -- empty Accounts object does not carry the legacy grant.
  permitted:=(cfg IS NOT NULL AND nullif(cfg->'Accounts','null') IS NULL AND
       coalesce(jsonb_array_length(nullif(cfg#>'{People,Groups}','null')),0)=0)
     OR coalesce((cfg->'Accounts'->(actor::text)) ? 'routing',false)
     OR EXISTS(SELECT FROM jsonb_array_elements(nullif(cfg#>'{People,Groups}','null')) g
       WHERE g->'Members' ? actor::text AND g->'Permissions' ? 'routing');
  IF NOT permitted THEN RETURN; END IF;
  SELECT jsonb_agg(tag ORDER BY tag) INTO tags FROM v2_identity.campaign_tag_grants
   WHERE tenant_id=t AND user_id=actor;
  -- Routing policy needs the routing grant. Campaign operations also
  -- require an assigned tag in campaignTx.
  tags:=coalesce(tags,'[]'::jsonb);
 END IF;
 SELECT coalesce((SELECT l.max_count FROM v2_identity.campaign_limits l WHERE l.tenant_id=t),100) INTO max_count;
 RETURN NEXT;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.campaign_access(uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.campaign_access(uuid,bytea) TO v2_routing;

-- INV-5. Invoke as bootstrap after suspension, alongside the Routing purge.
CREATE OR REPLACE FUNCTION v2_routing.purge_campaigns(t uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 PERFORM FROM v2_identity.tenants WHERE id=t AND NOT active FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'Suspend tenant before purge'; END IF;
 IF t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
  RAISE EXCEPTION 'Scoped tenant required for campaign purge';
 END IF;
 DELETE FROM v2_routing.campaign_receipts WHERE tenant_id=t;
 DELETE FROM v2_routing.campaign_versions WHERE tenant_id=t;
 DELETE FROM v2_routing.campaigns WHERE tenant_id=t;
 DELETE FROM v2_identity.campaign_limits WHERE tenant_id=t;
 DELETE FROM v2_identity.campaign_tag_grants WHERE tenant_id=t;
END;
$$;
REVOKE ALL ON FUNCTION v2_routing.purge_campaigns(uuid) FROM PUBLIC;
COMMIT;
