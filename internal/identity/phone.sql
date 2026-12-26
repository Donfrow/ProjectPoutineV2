-- PHN-1. Browser phone control is independent of SIP registration and
-- receiving presence. Logout or retirement revokes it in the same transaction.
CREATE TABLE IF NOT EXISTS v2_identity.phone_leases (
 tenant_id uuid NOT NULL, user_id uuid NOT NULL, station_id uuid NOT NULL,
 token_hash bytea NOT NULL, holder_hash bytea NOT NULL CHECK(octet_length(holder_hash)=32),
 generation uuid NOT NULL, expires_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id,user_id),
 FOREIGN KEY (tenant_id,station_id) REFERENCES v2_identity.agent_stations(tenant_id,id) ON DELETE CASCADE,
 FOREIGN KEY (tenant_id,token_hash) REFERENCES v2_identity.sessions(tenant_id,token_hash) ON DELETE CASCADE
);
ALTER TABLE v2_identity.phone_leases ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_identity.phone_leases FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS phone_scope ON v2_identity.phone_leases;
CREATE POLICY phone_scope ON v2_identity.phone_leases TO v2_schema_owner
 USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
REVOKE ALL ON v2_identity.phone_leases FROM PUBLIC,v2_operator,v2_identity,v2_routing;

-- The console and the agent use the same dependency check. A submitted leg
-- has no confirmed end in the current adapter contract. Fail closed until
-- reconciliation. Changes hold the same tenant lock as routing and dialing.
CREATE OR REPLACE FUNCTION v2_identity.phone_release_safe(t uuid,who uuid)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF t IS NULL OR who IS NULL OR t IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid
    OR to_regclass('v2_identity.manual_calls') IS NULL THEN RETURN false; END IF;
 RETURN NOT EXISTS (SELECT FROM v2_routing.interactions WHERE tenant_id=t AND assigned_agent_id=who AND state NOT IN
    ('completed','abandoned','voice_timed_out','interrupted','transferred','callback_converted','callback_completed'))
   AND NOT EXISTS (SELECT FROM v2_identity.manual_calls WHERE tenant_id=t AND user_id=who AND state IN ('pending','submitted'));
END $$;
REVOKE ALL ON FUNCTION v2_identity.phone_release_safe(uuid,uuid) FROM PUBLIC;

-- Revocation must survive a rapid suspend/resume or loss/restoration of
-- Voice. Do not leave a still-valid generation behind after either event.
CREATE OR REPLACE FUNCTION v2_identity.revoke_tenant_phones() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='2s' AS $$
DECLARE t uuid; prev text:=current_setting('app.current_tenant',true);
BEGIN
 IF TG_TABLE_NAME='tenants' THEN t:=NEW.id; ELSE t:=NEW.tenant_id; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 PERFORM set_config('app.current_tenant',t::text,true);
 DELETE FROM v2_identity.phone_leases WHERE tenant_id=t;
 PERFORM set_config('app.current_tenant',coalesce(prev,''),true);
 RETURN NULL;
END $$;
REVOKE ALL ON FUNCTION v2_identity.revoke_tenant_phones() FROM PUBLIC;
DROP TRIGGER IF EXISTS suspend_phones ON v2_identity.tenants;
CREATE TRIGGER suspend_phones AFTER UPDATE OF active ON v2_identity.tenants
 FOR EACH ROW WHEN (NOT NEW.active) EXECUTE FUNCTION v2_identity.revoke_tenant_phones();
DROP TRIGGER IF EXISTS disable_phones ON v2_identity.console_tenants;
CREATE TRIGGER disable_phones AFTER INSERT OR UPDATE OF archived,quality,channels ON v2_identity.console_tenants
 FOR EACH ROW WHEN (NEW.archived OR (NEW.quality IS NOT NULL AND NOT (NEW.channels ? 'Voice')))
 EXECUTE FUNCTION v2_identity.revoke_tenant_phones();

CREATE OR REPLACE FUNCTION v2_identity.phone_action(fingerprint bytea,proof bytea,op text,expected uuid)
RETURNS TABLE(status text,generation uuid,expires_at timestamptz,safe boolean)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='500ms' AS $$
DECLARE
 t uuid:=nullif(current_setting('app.current_tenant',true),'')::uuid;
 who uuid; station uuid; deadline timestamptz; l v2_identity.phone_leases%ROWTYPE;
 live boolean; mine boolean;
BEGIN
 status:='denied'; safe:=false;
 IF t IS NULL OR octet_length(fingerprint) IS DISTINCT FROM 32 OR octet_length(proof) IS DISTINCT FROM 32
    OR op IS NULL OR op NOT IN ('status','acquire','renew','takeover','release')
    OR (op IN ('status','acquire'))<>(expected IS NULL) THEN RETURN NEXT; RETURN; END IF;
 IF op IN ('renew','status') THEN
   PERFORM pg_advisory_xact_lock_shared(hashtextextended(t::text,963634));
 ELSE
   PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 END IF;
 SELECT s.user_id,s.expires_at INTO who,deadline FROM v2_identity.sessions s
 WHERE s.tenant_id=t AND s.token_hash=fingerprint FOR KEY SHARE;
 IF NOT FOUND OR NOT v2_identity.lock_agent_session(t,who,fingerprint) THEN
   status:='session'; RETURN NEXT; RETURN;
 END IF;
 SELECT a.id INTO station FROM v2_identity.agent_stations a
 LEFT JOIN v2_identity.console_tenants c ON c.tenant_id=t
 WHERE a.tenant_id=t AND a.user_id=who AND (c.quality IS NULL OR c.channels ? 'Voice') AND NOT coalesce(c.archived,false);
 IF NOT FOUND THEN RETURN NEXT; RETURN; END IF;
 SELECT p.* INTO l FROM v2_identity.phone_leases p WHERE p.tenant_id=t AND p.user_id=who FOR UPDATE;
 safe:=v2_identity.phone_release_safe(t,who);
 IF deadline<=clock_timestamp() THEN status:='session'; RETURN NEXT; RETURN; END IF;
 live:=l.station_id IS NOT NULL AND l.station_id=station AND l.expires_at>clock_timestamp();
 mine:=live AND l.token_hash=fingerprint AND l.holder_hash=proof;
 IF op='status' THEN
   IF NOT live THEN status:='free'; RETURN NEXT; RETURN; END IF;
   status:=CASE WHEN mine THEN 'mine' ELSE 'busy' END;
   generation:=l.generation; expires_at:=least(l.expires_at,deadline);
   RETURN NEXT; RETURN;
 END IF;

 -- Renewal never acquires, even when the original holder has expired.
 IF (op='acquire' AND live)
    OR (op='takeover' AND (NOT live OR mine OR l.generation IS DISTINCT FROM expected))
    OR (op IN ('release','renew') AND (NOT mine OR l.generation IS DISTINCT FROM expected))
    OR (op<>'renew' AND NOT safe) THEN
   status:='conflict'; RETURN NEXT; RETURN;
 END IF;
 IF op='release' THEN
   DELETE FROM v2_identity.phone_leases WHERE tenant_id=t AND user_id=who;
   status:='free'; RETURN NEXT; RETURN;
 END IF;
 status:='mine';
 generation:=CASE WHEN op='renew' THEN expected ELSE gen_random_uuid() END;
 expires_at:=least(deadline,clock_timestamp()+interval '45 seconds');
 INSERT INTO v2_identity.phone_leases AS p(tenant_id,user_id,station_id,token_hash,holder_hash,generation,expires_at)
 VALUES(t,who,station,fingerprint,proof,generation,expires_at)
 ON CONFLICT (tenant_id,user_id) DO UPDATE SET station_id=excluded.station_id,token_hash=excluded.token_hash,
 holder_hash=excluded.holder_hash,generation=excluded.generation,expires_at=excluded.expires_at;
 RETURN NEXT;
END $$;
REVOKE ALL ON FUNCTION v2_identity.phone_action(bytea,bytea,text,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.phone_action(bytea,bytea,text,uuid) TO v2_identity;

-- Called after dial_inputs under its exclusive transaction lock. Leave room
-- for the entire bounded dispatch, including the last milliseconds of a lease.
CREATE OR REPLACE FUNCTION v2_identity.owns_phone(fingerprint bytea,who uuid,station uuid,proof bytea,expected uuid)
RETURNS boolean LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT EXISTS (SELECT FROM v2_identity.phone_leases l JOIN v2_identity.sessions s
   ON s.tenant_id=l.tenant_id AND s.user_id=l.user_id AND s.token_hash=l.token_hash
   WHERE l.tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid
    AND l.user_id=who AND l.station_id=station AND l.token_hash=fingerprint
    AND l.holder_hash=proof AND l.generation=expected
    AND least(l.expires_at,s.expires_at)>clock_timestamp()+interval '250 milliseconds')
$$;
REVOKE ALL ON FUNCTION v2_identity.owns_phone(bytea,uuid,uuid,bytea,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_identity.owns_phone(bytea,uuid,uuid,bytea,uuid) TO v2_identity;
