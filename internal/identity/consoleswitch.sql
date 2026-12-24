-- Only the isolated worker consumes this queue. Never report installed switch state.
CREATE TABLE IF NOT EXISTS v2_identity.console_switch (
 tenant_id uuid PRIMARY KEY REFERENCES v2_identity.tenants(id) ON DELETE CASCADE,
 attempt bigint NOT NULL DEFAULT 1,
 desired text NOT NULL, applied text NOT NULL DEFAULT '',
 status text NOT NULL CHECK(status IN ('queued','testing','verified','failed','superseded')),
 changed_at timestamptz NOT NULL DEFAULT now(),
 verified_at timestamptz
);
REVOKE ALL ON v2_identity.console_switch FROM PUBLIC, v2_identity, v2_routing;
GRANT SELECT, INSERT, UPDATE ON v2_identity.console_switch TO v2_operator;
CREATE OR REPLACE VIEW v2_identity.console_switch_config AS
 SELECT t.id AS tenant_id,t.active, v.resources,
 encode(sha256(convert_to(v.resources::text,'UTF8')),'hex') AS digest
 FROM v2_identity.tenants t CROSS JOIN LATERAL (
 SELECT coalesce(jsonb_agg(jsonb_build_object('id',id,'kind',kind,'revision',revision::text,
   'settings',settings-'credential'-'username') ORDER BY id),'[]'::jsonb) AS resources
 FROM v2_identity.console_telecom WHERE tenant_id=t.id AND kind NOT IN ('smsprovider','smsnumber')
 ) AS v;
REVOKE ALL ON v2_identity.console_switch_config FROM PUBLIC, v2_identity, v2_routing;
GRANT SELECT ON v2_identity.console_switch_config TO v2_operator;
