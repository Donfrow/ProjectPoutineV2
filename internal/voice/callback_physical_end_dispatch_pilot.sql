-- Read-only discovery for the disposable physical End handoff. Load after connected End.
DO $dispatch_install$
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'physical callback End dispatch requires a disposable callback database';
    END IF;
END;
$dispatch_install$;

CREATE INDEX IF NOT EXISTS physical_end_dispatch_enrollment
ON v2_voice.callback_physical_end_pilot_workers (role_oid,tenant_id,runtime_id,leaf_fingerprint,attempt_id)
WHERE enabled;

GRANT SELECT (stop_reason,settled_at) ON v2_voice.callback_station_claims TO v2_callback_physical_end_definer;
GRANT SELECT (state) ON v2_voice.callback_reservations TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,attempt_id,lease_id,runtime_id,scope_digest,setup_until,connected_until,minted_at)
    ON v2_voice.callback_physical_connected_leases TO v2_callback_physical_end_definer;
GRANT SELECT (tenant_id,attempt_id,acknowledged_at,recorded_at)
    ON v2_voice.callback_connected_broker_confirmations TO v2_callback_physical_end_definer;

DROP POLICY IF EXISTS physical_end_dispatch_read ON v2_voice.callback_physical_connected_leases;
CREATE POLICY physical_end_dispatch_read ON v2_voice.callback_physical_connected_leases
    FOR SELECT TO v2_callback_physical_end_definer USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
DROP POLICY IF EXISTS physical_end_dispatch_read ON v2_voice.callback_connected_broker_confirmations;
CREATE POLICY physical_end_dispatch_read ON v2_voice.callback_connected_broker_confirmations
    FOR SELECT TO v2_callback_physical_end_definer USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

DO $legacy_rights$
BEGIN
    IF to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NULL THEN RETURN; END IF;
    GRANT SELECT (tenant_id,attempt_id,kind) ON v2_voice.callback_receipt_pilot_inbox TO v2_callback_physical_end_definer;
    DROP POLICY IF EXISTS physical_end_dispatch_read ON v2_voice.callback_receipt_pilot_inbox;
    CREATE POLICY physical_end_dispatch_read ON v2_voice.callback_receipt_pilot_inbox
        FOR SELECT TO v2_callback_physical_end_definer USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
END;
$legacy_rights$;

CREATE OR REPLACE FUNCTION v2_voice.callback_physical_end_dispatch_legacy_terminal(p_tenant uuid,p_attempt uuid)
RETURNS boolean LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $legacy$
BEGIN
    IF to_regclass('v2_voice.callback_receipt_pilot_inbox') IS NULL THEN RETURN false; END IF;
    RETURN EXISTS (SELECT FROM v2_voice.callback_receipt_pilot_inbox AS x
        WHERE (x.tenant_id,x.attempt_id)=(p_tenant,p_attempt)
          AND x.kind IN ('station_terminal','recipient_terminal','recipient_no_answer'));
END;
$legacy$;

CREATE OR REPLACE FUNCTION v2_voice.pilot_next_callback_physical_end(p_leaf bytea,p_tenant uuid,p_runtime uuid,p_after uuid)
RETURNS TABLE(tenant_id uuid,runtime_id uuid,attempt_id uuid,request_id uuid,phase text,deadline timestamptz)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET app.current_tenant TO '' AS $dispatch$
DECLARE
    zero_uuid constant uuid := '00000000-0000-0000-0000-000000000000';
    caller_oid oid;
    instant timestamptz := statement_timestamp();
BEGIN
    IF SESSION_USER<>'v2_callback_physical_end_worker_qa' OR current_setting('transaction_isolation')<>'read committed'
       OR zero_uuid IN (coalesce(p_tenant,zero_uuid),coalesce(p_runtime,zero_uuid)) OR p_after=zero_uuid
       OR octet_length(p_leaf) IS DISTINCT FROM 32 OR p_leaf=decode(repeat('00',32),'hex') THEN RETURN; END IF;
    caller_oid := SESSION_USER::regrole::oid;
    PERFORM set_config('app.current_tenant',p_tenant::text,true);

    -- Discovery is repeatable and leaves the intent available. Only the separate
    -- claim can acquire authority, so the worker must validate the claim again.
    RETURN QUERY
    SELECT i.tenant_id,i.runtime_id,i.attempt_id,i.request_id,
        CASE WHEN i.connected_lease_id IS NULL THEN 'classic' ELSE 'connected' END,
        i.deadline
    FROM v2_voice.callback_physical_end_pilot_workers AS w
    JOIN v2_voice.callback_physical_end_pilot_intents AS i ON (i.tenant_id,i.runtime_id,i.attempt_id)=(w.tenant_id,w.runtime_id,w.attempt_id)
    JOIN v2_voice.callback_station_claims AS c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.token_digest)
        =(i.tenant_id,i.attempt_id,i.runtime_id,i.switch_core,i.adapter_boot,i.token_digest)
    JOIN v2_voice.callback_station_runtimes AS n ON (n.tenant_id,n.runtime_id,n.switch_core,n.adapter_boot,n.observation_id,n.binding,n.queue_id)
        =(c.tenant_id,c.runtime_id,c.switch_core,c.adapter_boot,c.observation_id,c.binding,c.queue_id)
    JOIN v2_voice.observations AS o ON (o.tenant_id,o.id,o.binding,o.queue_id)=(c.tenant_id,c.observation_id,c.binding,c.queue_id)
    JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.session_hash,r.binding,r.queue_id,r.deadline)
        =(i.tenant_id,i.attempt_id,i.interaction_id,i.agent_id,i.session_hash,c.binding,c.queue_id,c.deadline)
    JOIN v2_voice.callback_browser_station_links AS l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot,l.bound_epoch,l.browser_revision)
        =(i.tenant_id,i.attempt_id,i.runtime_id,i.adapter_boot,i.bound_epoch,r.offer_revision+1)
    WHERE (w.role_oid,w.tenant_id,w.runtime_id,w.leaf_fingerprint)=(caller_oid,p_tenant,p_runtime,p_leaf)
      AND w.enabled AND w.attempt_id>coalesce(p_after,zero_uuid) AND i.pickup_revision=r.offer_revision+2
      AND instant>=greatest(w.not_before,l.not_before,i.requested_at) AND instant<i.deadline
      AND i.deadline<=least(w.not_after,l.not_after,r.deadline)
      AND n.retired_at IS NULL AND n.drained_at IS NULL AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
      AND c.stop_reason IS NULL AND c.settled_at IS NULL AND r.state='connected' AND l.enabled
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_claims AS acquired
          WHERE (acquired.tenant_id,acquired.attempt_id)=(i.tenant_id,i.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts AS receipt
          WHERE (receipt.tenant_id,receipt.attempt_id)=(i.tenant_id,i.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps AS wrap
          WHERE (wrap.tenant_id,wrap.attempt_id)=(i.tenant_id,i.attempt_id))
      AND NOT v2_voice.callback_physical_end_dispatch_legacy_terminal(i.tenant_id,i.attempt_id)
      AND (
          (i.connected_lease_id IS NULL AND i.deadline<=l.ready_until)
          OR (w.connected_enabled AND instant>=i.setup_until AND i.setup_until=l.ready_until AND i.deadline<=i.connected_until
              AND EXISTS (
                  SELECT FROM v2_voice.callback_physical_connected_leases AS m
                  JOIN v2_voice.callback_connected_broker_confirmations AS proof USING (tenant_id,attempt_id)
                  WHERE (m.tenant_id,m.attempt_id,m.runtime_id,m.lease_id,m.scope_digest,m.setup_until,m.connected_until)
                      =(i.tenant_id,i.attempt_id,i.runtime_id,i.connected_lease_id,i.connected_scope_digest,i.setup_until,i.connected_until)
                    AND proof.acknowledged_at>=m.minted_at AND proof.recorded_at<m.setup_until)))
    ORDER BY w.attempt_id
    LIMIT 1;
END;
$dispatch$;

GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.callback_physical_end_dispatch_legacy_terminal(uuid,uuid) OWNER TO v2_callback_physical_end_definer;
ALTER FUNCTION v2_voice.pilot_next_callback_physical_end(bytea,uuid,uuid,uuid) OWNER TO v2_callback_physical_end_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_end_definer;
REVOKE ALL ON FUNCTION v2_voice.callback_physical_end_dispatch_legacy_terminal(uuid,uuid),
    v2_voice.pilot_next_callback_physical_end(bytea,uuid,uuid,uuid) FROM PUBLIC,v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.pilot_next_callback_physical_end(bytea,uuid,uuid,uuid) TO v2_callback_physical_end_worker_qa;
