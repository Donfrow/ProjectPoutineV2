-- MLB-1, INV-3, INV-5 and REF-5. Bootstrap after Identity.
BEGIN;
SET LOCAL search_path=pg_catalog;
DO $$
BEGIN
 IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='v2_media_library') THEN
  CREATE ROLE v2_media_library LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
 END IF;
 IF EXISTS (SELECT FROM pg_roles r WHERE rolname='v2_media_library'
  AND (NOT rolcanlogin OR rolinherit OR rolsuper OR rolbypassrls OR rolcreatedb OR rolcreaterole OR rolreplication
       OR EXISTS(SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid)))) THEN
  RAISE EXCEPTION 'Unsafe media library role';
 END IF;
 EXECUTE format('GRANT CONNECT ON DATABASE %I TO v2_media_library', current_database());
END $$;

SET LOCAL ROLE v2_schema_owner;
CREATE SCHEMA IF NOT EXISTS v2_media_library;
REVOKE ALL ON SCHEMA v2_media_library FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_media_library TO v2_media_library;
CREATE TABLE IF NOT EXISTS v2_media_library.assets (
 tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
 id uuid NOT NULL DEFAULT gen_random_uuid(),
 name text NOT NULL CHECK(char_length(name) BETWEEN 1 AND 200),
 version bigint NOT NULL DEFAULT 1 CHECK(version>0),
 audio bytea NOT NULL CHECK(octet_length(audio) BETWEEN 46 AND 1048576),
 size integer GENERATED ALWAYS AS (octet_length(audio)) STORED,
 digest text GENERATED ALWAYS AS (encode(sha256(audio),'hex')) STORED,
 PRIMARY KEY(tenant_id,id), UNIQUE(tenant_id,name)
);
CREATE TABLE IF NOT EXISTS v2_media_library.prompts (
 tenant_id uuid NOT NULL,
 slot text NOT NULL CHECK(slot IN ('callback.ani_intro','callback.confirm_options','callback.enter_number','callback.entered_intro',
                                   'callback.confirm_entered_options','callback.confirmed','callback.failed')),
 asset_id uuid NOT NULL,
 PRIMARY KEY(tenant_id,slot),
 FOREIGN KEY(tenant_id,asset_id) REFERENCES v2_media_library.assets(tenant_id,id) ON DELETE RESTRICT
);

DO $$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['assets','prompts'] LOOP
  EXECUTE format('ALTER TABLE v2_media_library.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE v2_media_library.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('DROP POLICY IF EXISTS media_scope ON v2_media_library.%I',rel);
  EXECUTE format('CREATE POLICY media_scope ON v2_media_library.%I TO v2_media_library,v2_schema_owner
   USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)
   WITH CHECK (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
END $$;
REVOKE ALL ON v2_media_library.assets,v2_media_library.prompts FROM PUBLIC,v2_media_library;
GRANT SELECT, DELETE, INSERT (tenant_id,name,audio), UPDATE (version) ON v2_media_library.assets TO v2_media_library;
GRANT SELECT, DELETE, INSERT ON v2_media_library.prompts TO v2_media_library;

CREATE OR REPLACE FUNCTION v2_media_library.purge(target uuid)
RETURNS void LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$
BEGIN
 IF target IS NULL OR target IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
  RAISE EXCEPTION 'Purge requires matching owner scope';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(target::text,963634));
 PERFORM FROM v2_identity.tenants WHERE id=target AND NOT active FOR UPDATE;
 IF NOT FOUND THEN
  RAISE EXCEPTION 'Purge requires a suspended tenant with matching owner scope';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(target::text,486921));
 DELETE FROM v2_media_library.prompts WHERE tenant_id=target;
 DELETE FROM v2_media_library.assets WHERE tenant_id=target;
END $$;
REVOKE ALL ON FUNCTION v2_media_library.purge(uuid) FROM PUBLIC,v2_media_library;
GRANT EXECUTE ON FUNCTION v2_identity.routing_active() TO v2_media_library;
GRANT USAGE ON SCHEMA v2_identity TO v2_media_library;
COMMIT;
