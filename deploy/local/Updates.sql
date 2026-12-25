-- TOK-6, GWY-2, SEC-14. One full refresh per opaque ticket. The public
-- gateway can execute one narrow operation, never enumerate the ticket store.
BEGIN;
SET LOCAL search_path = pg_catalog;
SET LOCAL ROLE v2_schema_owner;
CREATE TABLE IF NOT EXISTS v2_identity.update_tickets (
    tenant_id uuid NOT NULL,
    session_hash bytea NOT NULL CHECK (octet_length(session_hash)=32),
    ticket_hash bytea NOT NULL CHECK (octet_length(ticket_hash)=32),
    user_id uuid NOT NULL,
    audience text NOT NULL CHECK (audience IN ('agent','supervisor')),
    voice_id uuid CHECK (audience='agent' OR voice_id IS NULL),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id,session_hash,ticket_hash),
    FOREIGN KEY (tenant_id,session_hash)
        REFERENCES v2_identity.sessions(tenant_id,token_hash) ON DELETE CASCADE
);
ALTER TABLE v2_identity.update_tickets ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.update_tickets FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_identity.update_tickets FROM PUBLIC, v2_identity, v2_core_session;
DROP POLICY IF EXISTS ticket_scope ON v2_identity.update_tickets;
CREATE POLICY ticket_scope ON v2_identity.update_tickets TO v2_schema_owner
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE OR REPLACE FUNCTION v2_identity.workspace_ticket(
    issue boolean, fingerprint bytea, subject_id uuid, workspace text, voice uuid, digest bytea)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path=pg_catalog SET lock_timeout='1s' AS $$
DECLARE
    tenant uuid := nullif(current_setting('app.current_tenant',true),'')::uuid;
    until_at timestamptz;
BEGIN
    IF tenant IS NULL OR issue IS NULL OR octet_length(fingerprint) IS DISTINCT FROM 32
       OR octet_length(digest) IS DISTINCT FROM 32 OR workspace NOT IN ('agent','supervisor')
       OR (voice IS NOT NULL AND workspace <> 'agent') THEN RETURN false; END IF;
    PERFORM FROM v2_identity.tenants WHERE id=tenant AND active FOR SHARE;
    IF NOT FOUND THEN RETURN false; END IF;
    PERFORM FROM v2_identity.users WHERE tenant_id=tenant AND id=subject_id AND active AND role=workspace FOR SHARE;
    IF NOT FOUND THEN RETURN false; END IF;
    -- Serialize only one browser session. Logout/replacement cascades all
    -- pending tickets, and a waiter checks expiry after acquiring this lock.
    SELECT expires_at INTO until_at FROM v2_identity.sessions
      WHERE tenant_id=tenant AND token_hash=fingerprint AND user_id=subject_id FOR NO KEY UPDATE;
    IF NOT FOUND OR until_at<=clock_timestamp() THEN RETURN false; END IF;
    IF issue THEN
        -- Keep up to eight concurrent tabs, even when mint responses are lost.
        DELETE FROM v2_identity.update_tickets
          WHERE tenant_id=tenant AND session_hash=fingerprint AND (expires_at<=clock_timestamp()
            OR ticket_hash IN (SELECT ticket_hash FROM v2_identity.update_tickets
                WHERE tenant_id=tenant AND session_hash=fingerprint ORDER BY expires_at DESC, ticket_hash OFFSET 7));
        INSERT INTO v2_identity.update_tickets(tenant_id,session_hash,ticket_hash,user_id,audience,voice_id,expires_at)
          VALUES (tenant,fingerprint,digest,subject_id,workspace,voice,least(until_at,clock_timestamp()+interval '15 seconds'));
        RETURN true;
    END IF;
    DELETE FROM v2_identity.update_tickets
      WHERE tenant_id=tenant AND session_hash=fingerprint AND ticket_hash=digest
        AND user_id=subject_id AND audience=workspace AND voice_id IS NOT DISTINCT FROM voice
        AND expires_at>clock_timestamp();
    RETURN FOUND;
END;
$$;
REVOKE ALL ON FUNCTION v2_identity.workspace_ticket(boolean,bytea,uuid,text,uuid,bytea) FROM PUBLIC,v2_core_session;
GRANT EXECUTE ON FUNCTION v2_identity.workspace_ticket(boolean,bytea,uuid,text,uuid,bytea) TO v2_identity;
COMMIT;
