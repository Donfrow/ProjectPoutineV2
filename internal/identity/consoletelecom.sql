CREATE TABLE IF NOT EXISTS v2_identity.console_telecom (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id) ON DELETE CASCADE,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('provider','domain','trunk','plan','extension','did','callerid','smsprovider','smsnumber')),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    settings jsonb NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    PRIMARY KEY (tenant_id,id)
);
CREATE UNIQUE INDEX IF NOT EXISTS console_telecom_names
    ON v2_identity.console_telecom(tenant_id,kind,lower(name));
-- A SIP realm and an inbound number must each resolve unambiguously.
-- A number may carry both SMS and voice.
CREATE UNIQUE INDEX IF NOT EXISTS console_telecom_domains
    ON v2_identity.console_telecom((settings->>'domain')) WHERE kind='domain';
CREATE UNIQUE INDEX IF NOT EXISTS console_telecom_numbers
    ON v2_identity.console_telecom(kind,(settings->>'number')) WHERE kind IN ('did','smsnumber');
CREATE UNIQUE INDEX IF NOT EXISTS console_telecom_extensions
    ON v2_identity.console_telecom(tenant_id,(settings->>'domain'),(settings->>'extension')) WHERE kind='extension';
CREATE UNIQUE INDEX IF NOT EXISTS console_telecom_cid
    ON v2_identity.console_telecom(tenant_id,(settings->>'trunk')) WHERE kind='callerid';
REVOKE ALL ON v2_identity.console_telecom FROM PUBLIC, v2_identity, v2_routing;
GRANT SELECT, INSERT, DELETE, UPDATE(name,settings,revision) ON v2_identity.console_telecom TO v2_operator;
