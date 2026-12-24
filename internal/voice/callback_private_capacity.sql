-- C27 operator-only. Apply transactionally after C26. Rotation never changes
-- the enrollment identity, target, expiry, consent or original boot ledger.
CREATE TABLE v2_voice.callback_boot_rotations (
 tenant_id uuid NOT NULL, station_id uuid NOT NULL, prior_runtime uuid NOT NULL,
 retired_core uuid NOT NULL UNIQUE, retired_boot uuid NOT NULL UNIQUE,
 prior_used bigint NOT NULL CHECK(prior_used>=60),
 stopped_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 next_runtime uuid, next_core uuid UNIQUE, next_boot uuid UNIQUE, resumed_at timestamptz,
 issuance_id uuid UNIQUE, material_sha256 bytea CHECK(octet_length(material_sha256)=32),
 PRIMARY KEY(tenant_id,prior_runtime),
 FOREIGN KEY(tenant_id,station_id) REFERENCES v2_voice.callback_service_stations(tenant_id,station_id),
 FOREIGN KEY(tenant_id,prior_runtime) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id),
 FOREIGN KEY(tenant_id,next_runtime) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id),
 CHECK(num_nonnulls(next_runtime,next_core,next_boot) IN (0,3)),
 CHECK(num_nonnulls(resumed_at,issuance_id,material_sha256) IN (0,3)),
 CHECK(resumed_at IS NULL OR next_runtime IS NOT NULL),
 CHECK(resumed_at>=stopped_at AND retired_core<>next_core AND retired_boot<>next_boot)
);
REVOKE ALL ON v2_voice.callback_boot_rotations FROM PUBLIC;

-- A non-null replacement requires a freshly observed runtime provisioned
-- independently after drain. This procedure cannot provision any identities.
CREATE FUNCTION v2_voice.rotate_callback_boot(t uuid,s uuid,r uuid,old_core uuid,
 replacement uuid,new_core uuid,new_boot uuid) RETURNS text
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog,pg_temp SET lock_timeout='2s' AS $rotate$
DECLARE prev record; item record; instant timestamptz;
BEGIN
 IF session_user<>'v2_bootstrap' OR current_user<>session_user OR
 current_setting('transaction_isolation')<>'read committed' OR
 num_nonnulls(t,s,r,old_core)<>4 OR num_nonnulls(replacement,new_core,new_boot) NOT IN (0,3)
 THEN RAISE insufficient_privilege; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended('v2.callback_service.install',0));
 PERFORM pg_advisory_xact_lock(hashtextextended(t::text,963634));
 LOCK TABLE v2_voice.callback_service_stations,v2_voice.callback_station_runtimes,
 v2_voice.callback_service_outbox,v2_voice.callback_station_claims,v2_voice.callback_joined_attempts,
 v2_voice.callback_reservations,v2_voice.private_boot_budget,v2_voice.calls IN SHARE ROW EXCLUSIVE MODE;
 SELECT n.binding,n.queue_id,n.state,n.runtime_id,n.expires_at,v.adapter_boot,v.observation_id,
 v.drained_at,v.retired_at,b.used INTO prev
 FROM v2_voice.callback_service_stations n JOIN v2_voice.callback_station_runtimes v
 ON (v.tenant_id,v.binding,v.queue_id,v.runtime_id,v.switch_core)=(t,n.binding,n.queue_id,r,old_core)
 JOIN v2_voice.private_boot_budget b ON b.switch_core=v.switch_core
 WHERE (n.tenant_id,n.station_id)=(t,s);
 IF NOT FOUND OR prev.used<60 THEN RETURN 'denied'; END IF;
 SELECT * INTO item FROM v2_voice.callback_boot_rotations WHERE (tenant_id,station_id,prior_runtime)=(t,s,r);
 IF FOUND AND item.resumed_at IS NOT NULL THEN
   IF (item.next_runtime,item.next_core,item.next_boot)=(replacement,new_core,new_boot)
      AND prev.runtime_id=replacement AND prev.state='active' THEN RETURN 'replayed'; END IF;
   RETURN 'denied';
 END IF;
 IF prev.runtime_id<>r OR prev.expires_at<=clock_timestamp() THEN RETURN 'denied'; END IF;
 IF EXISTS(SELECT FROM v2_voice.callback_service_outbox WHERE state NOT IN ('cancelled','settled'))
 OR EXISTS(SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
 OR EXISTS(SELECT FROM v2_voice.callback_joined_attempts WHERE finalized_at IS NULL)
 OR EXISTS(SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
 OR EXISTS(SELECT FROM v2_voice.calls WHERE state<>'closed') THEN RETURN 'occupied'; END IF;
 IF (SELECT count(*) FROM pg_authid a WHERE rolname IN ('v2_callback_service_worker',
 'v2_callback_service_receiver','v2_callback_native_witness','v2_callback_browser_link_control',
 'v2_callback_browser_link_runtime','v2_callback_station_service_executor')
 AND NOT(rolsuper OR rolinherit OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)
 AND (replacement IS NULL OR (NOT rolcanlogin AND rolpassword IS NULL))
 AND NOT EXISTS(SELECT FROM pg_auth_members WHERE a.oid IN (member,roleid))
 AND NOT EXISTS(SELECT FROM pg_stat_activity WHERE usesysid=a.oid))<>6 THEN RETURN 'unsealed'; END IF;
 PERFORM set_config('synchronous_commit','on',true);
 IF replacement IS NULL THEN
   IF item.stopped_at IS NOT NULL AND prev.state='draining' THEN RETURN 'replayed'; END IF;
   IF prev.drained_at IS NOT NULL OR prev.retired_at IS NOT NULL OR prev.state<>'active' THEN RETURN 'denied'; END IF;
   IF NOT v2_voice.callback_service_state(t,s,'drain') THEN RETURN 'denied'; END IF;
   instant:=clock_timestamp();
   UPDATE v2_voice.callback_station_runtimes SET retired_at=instant,drained_at=instant
    WHERE (tenant_id,runtime_id)=(t,r);
   INSERT INTO v2_voice.callback_boot_rotations(tenant_id,station_id,prior_runtime,retired_core,retired_boot,prior_used)
    VALUES(t,s,r,old_core,prev.adapter_boot,prev.used);
   RETURN 'drained';
 END IF;
 IF item.stopped_at IS NULL OR prev.state<>'draining' OR prev.drained_at IS NULL
 OR item.prior_used<>prev.used OR new_core=old_core OR new_boot=prev.adapter_boot
 OR '00000000-0000-0000-0000-000000000000'::uuid IN (replacement,new_core,new_boot)
 OR EXISTS(SELECT FROM v2_voice.private_boot_budget WHERE switch_core=new_core)
 OR EXISTS(SELECT FROM v2_voice.callback_station_runtimes WHERE (tenant_id,runtime_id)<>(t,replacement)
      AND (switch_core=new_core OR adapter_boot=new_boot))
 OR EXISTS(SELECT FROM v2_voice.callback_station_claims WHERE switch_core=new_core OR adapter_boot=new_boot)
 THEN RETURN 'denied'; END IF;
 PERFORM FROM v2_voice.callback_station_runtimes v
 JOIN v2_voice.observations o ON (o.tenant_id,o.id,o.binding,o.queue_id)=(t,v.observation_id,v.binding,v.queue_id)
 JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(t,v.binding,v.queue_id)
 JOIN v2_identity.tenants h ON h.id=t
 WHERE (v.tenant_id,v.runtime_id,v.binding,v.queue_id,v.switch_core,v.adapter_boot)
       =(t,replacement,prev.binding,prev.queue_id,new_core,new_boot)
 AND v.observation_id<>prev.observation_id AND o.opened_at>item.stopped_at AND o.opened_at<=v.opened_at
 AND o.retired_at IS NULL AND v.retired_at IS NULL AND v.drained_at IS NULL AND v.opened_at<=clock_timestamp()
 AND h.active AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled
 AND b.local_callback_offers AND b.local_callback_reservations FOR SHARE;
 IF NOT FOUND OR prev.expires_at<=clock_timestamp() THEN RETURN 'denied'; END IF;
 IF item.next_runtime IS NOT NULL AND (item.next_runtime,item.next_core,item.next_boot)
 IS DISTINCT FROM (replacement,new_core,new_boot) THEN RETURN 'denied'; END IF;
 UPDATE v2_voice.callback_boot_rotations SET next_runtime=replacement,next_core=new_core,next_boot=new_boot
 WHERE (tenant_id,prior_runtime)=(t,r);
 RETURN 'staged';
END $rotate$;
REVOKE ALL ON FUNCTION v2_voice.rotate_callback_boot(uuid,uuid,uuid,uuid,uuid,uuid,uuid) FROM PUBLIC;
