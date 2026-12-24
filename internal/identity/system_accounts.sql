CREATE TABLE IF NOT EXISTS v2_identity.system_accounts (
    username text PRIMARY KEY CHECK (username ~ '^[a-z0-9][a-z0-9._-]{2,63}$'),
    access_role text NOT NULL DEFAULT 'owner' CHECK(access_role IN ('owner','tenants','telephony','auditor')),
    enabled boolean NOT NULL DEFAULT true,
    password_hash text NOT NULL,
    must_change boolean NOT NULL DEFAULT true,
    revision bigint NOT NULL DEFAULT 1,
    created_by text,
    created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE v2_identity.system_accounts
    ADD COLUMN IF NOT EXISTS first_name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS profile_revision bigint NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX IF NOT EXISTS system_accounts_email_unique
    ON v2_identity.system_accounts(lower(email)) WHERE email <> '';
GRANT INSERT(first_name,last_name,email), UPDATE(first_name,last_name,email,profile_revision)
    ON v2_identity.system_accounts TO v2_operator;
REVOKE ALL ON v2_identity.system_accounts FROM PUBLIC, v2_identity, v2_routing;
GRANT SELECT, INSERT (username, password_hash, created_by),
    UPDATE (password_hash, must_change, revision) ON v2_identity.system_accounts TO v2_operator;
