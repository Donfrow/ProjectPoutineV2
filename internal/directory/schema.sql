CREATE SCHEMA IF NOT EXISTS v2_directory AUTHORIZATION v2_schema_owner;

CREATE TABLE IF NOT EXISTS v2_directory.books (
 tenant_id uuid NOT NULL, id uuid NOT NULL DEFAULT gen_random_uuid(),
 kind text NOT NULL CHECK(kind IN ('table','directory')),
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 creator uuid NOT NULL, PRIMARY KEY(tenant_id,id),
 FOREIGN KEY(tenant_id,creator) REFERENCES v2_identity.users(tenant_id,id)
);
CREATE UNIQUE INDEX IF NOT EXISTS unique_book ON v2_directory.books(tenant_id,kind,lower(name));

CREATE TABLE IF NOT EXISTS v2_directory.access (
 tenant_id uuid NOT NULL, book uuid NOT NULL, person uuid NOT NULL,
 segment text NOT NULL, editable boolean NOT NULL, revision bigint NOT NULL DEFAULT 1,
 PRIMARY KEY(tenant_id,book,person),
 FOREIGN KEY(tenant_id,person) REFERENCES v2_identity.users(tenant_id,id),
 FOREIGN KEY(tenant_id,book) REFERENCES v2_directory.books(tenant_id,id)
);
ALTER TABLE v2_directory.access ADD COLUMN IF NOT EXISTS revoked boolean NOT NULL DEFAULT false;

-- Fixed plain columns for the local workflow directory. Typed storage makes
-- canonical phone lookup and uniqueness independent of JSON representation.
CREATE TABLE IF NOT EXISTS v2_directory.data_rows (
 tenant_id uuid NOT NULL, id uuid NOT NULL DEFAULT gen_random_uuid(),
 book uuid NOT NULL, phone text NOT NULL CHECK(phone ~ '^[0-9]{1,32}$'),
 segment text NOT NULL CHECK(length(segment) BETWEEN 1 AND 80),
 units integer NOT NULL, active boolean NOT NULL,
 note text NOT NULL CHECK(length(note)<=300), revision bigint NOT NULL DEFAULT 1,
 PRIMARY KEY(tenant_id,id), UNIQUE(tenant_id,book,phone),
 FOREIGN KEY(tenant_id,book) REFERENCES v2_directory.books(tenant_id,id)
);

CREATE TABLE IF NOT EXISTS v2_directory.contacts (
 tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id), id uuid NOT NULL DEFAULT gen_random_uuid(),
 scope text NOT NULL, person uuid, book uuid, revision bigint NOT NULL DEFAULT 1,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 company text NOT NULL CHECK(length(company)<=80),
 phone text NOT NULL CHECK(phone ~ '^[+]?[0-9]{1,32}$'),
 note text NOT NULL CHECK(length(note)<=300),
 PRIMARY KEY(tenant_id,id),
 CHECK((scope='personal' AND person IS NOT NULL AND book IS NULL)
    OR (scope='shared' AND person IS NULL AND book IS NULL)
    OR (scope='directory' AND person IS NULL AND book IS NOT NULL)),
 FOREIGN KEY(tenant_id,book) REFERENCES v2_directory.books(tenant_id,id),
 FOREIGN KEY(tenant_id,person) REFERENCES v2_identity.users(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS scope_lookup ON v2_directory.contacts(tenant_id,scope,person,book,lower(name),id);

DO $ddl$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['books','access','data_rows','contacts'] LOOP
 EXECUTE format('ALTER TABLE v2_directory.%I ENABLE ROW LEVEL SECURITY',rel);
 EXECUTE format('ALTER TABLE v2_directory.%I FORCE ROW LEVEL SECURITY',rel);
 EXECUTE format('DROP POLICY IF EXISTS scoped ON v2_directory.%I',rel);
 EXECUTE format('CREATE POLICY scoped ON v2_directory.%I TO v2_directory USING
   (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
 END LOOP;
END;
$ddl$;
REVOKE ALL ON SCHEMA v2_directory FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_directory TO v2_directory;
GRANT SELECT, INSERT, UPDATE, DELETE ON v2_directory.data_rows,v2_directory.contacts,v2_directory.access TO v2_directory;
GRANT SELECT, INSERT, DELETE ON v2_directory.books TO v2_directory;
GRANT USAGE ON SCHEMA v2_identity TO v2_directory;
GRANT SELECT(id,active) ON v2_identity.tenants TO v2_directory;
GRANT SELECT(tenant_id,id,role,active) ON v2_identity.users TO v2_directory;
DROP POLICY IF EXISTS directory_users ON v2_identity.users;
CREATE POLICY directory_users ON v2_identity.users FOR SELECT TO v2_directory
 USING(tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
