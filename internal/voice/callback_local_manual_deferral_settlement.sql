-- Additive follow-up to the reviewed 3.33 catalog. Apply atomically.
GRANT SELECT (issued_at,stop_reason), UPDATE (settled_at,settlement_kind,station_leg,evidence_at)
    ON v2_voice.callback_station_claims TO v2_callback_physical_completion_definer;
DROP POLICY IF EXISTS manual_deferral_station_terminal ON v2_voice.callback_station_claims;
CREATE POLICY manual_deferral_station_terminal ON v2_voice.callback_station_claims FOR UPDATE
    TO v2_callback_physical_completion_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND settled_at IS NULL AND stop_reason IS NULL)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid AND settled_at IS NOT NULL
        AND stop_reason IS NULL AND settlement_kind='station-terminal');

CREATE OR REPLACE FUNCTION v2_voice.settle_installed_callback_manual_deferral_claim(
    p_tenant uuid,p_attempt uuid,p_runtime uuid,p_receipt bytea,p_at timestamptz
) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
SET lock_timeout TO '250ms' AS $settle$
BEGIN
    IF SESSION_USER<>'v2_routing' OR p_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
        RETURN false;
    END IF;
    -- The caller has already verified the signed-in owner's exact V6 Wrap-up
    -- under the tenant transaction lock. Take the native evidence only from that receipt.
    UPDATE v2_voice.callback_station_claims AS c
    SET settled_at=p_at,settlement_kind='station-terminal',station_leg=t.station_leg,evidence_at=t.station_raw_at
    FROM v2_voice.callback_physical_terminal_pilot_receipts AS t
    JOIN v2_voice.callback_physical_bridge_grants AS g
        ON (g.tenant_id,g.attempt_id,g.runtime_id,g.grant_id,g.switch_core,g.station_leg,g.recipient_leg)
            =(t.tenant_id,t.attempt_id,t.runtime_id,t.bridge_grant_id,t.switch_core,t.station_leg,t.recipient_leg)
    WHERE (t.tenant_id,t.attempt_id,t.runtime_id,t.digest)=(p_tenant,p_attempt,p_runtime,p_receipt)
      AND sha256(t.canonical_body)=t.digest AND t.station_leg<>t.recipient_leg
      AND (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.deadline)
          =(t.tenant_id,t.attempt_id,t.runtime_id,t.switch_core,g.adapter_boot,g.original_deadline)
      AND c.settled_at IS NULL AND c.stop_reason IS NULL
      AND least(t.station_raw_at,t.recipient_raw_at)>=c.issued_at
      AND greatest(t.station_raw_at,t.recipient_raw_at)<=c.deadline
      AND t.recorded_at<=p_at;
    RETURN FOUND;
END;
$settle$;
GRANT CREATE ON SCHEMA v2_voice TO v2_callback_physical_completion_definer;
ALTER FUNCTION v2_voice.settle_installed_callback_manual_deferral_claim(uuid,uuid,uuid,bytea,timestamptz)
    OWNER TO v2_callback_physical_completion_definer;
REVOKE CREATE ON SCHEMA v2_voice FROM v2_callback_physical_completion_definer;
REVOKE ALL ON FUNCTION v2_voice.settle_installed_callback_manual_deferral_claim(uuid,uuid,uuid,bytea,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_voice.settle_installed_callback_manual_deferral_claim(uuid,uuid,uuid,bytea,timestamptz)
    TO v2_callback_deferral_source_definer;

DO $upgrade$
DECLARE
    target constant regprocedure := 'v2_voice.installed_apply_callback_call_later(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid)'::regprocedure;
    base constant text := '60b95979f17c766f7f88baed5eac0f6988e02d4b2b2abe1e213ef8ac866e349f';
    anchor constant text := $anchor$    BEGIN
        UPDATE v2_routing.interactions AS i SET state='callback_deferred'$anchor$;
    replacement constant text := $replacement$    BEGIN
        IF NOT v2_voice.settle_installed_callback_manual_deferral_claim(p_tenant,p_attempt,p_runtime,proof.receipt_digest,instant) THEN
            RAISE SQLSTATE 'P1033';
        END IF;
        UPDATE v2_routing.interactions AS i SET state='callback_deferred'$replacement$;
    source text;
    updated text;
BEGIN
    SELECT p.prosrc INTO STRICT source FROM pg_proc AS p WHERE p.oid=target
        AND p.proowner='v2_callback_deferral_source_definer'::regrole AND p.prosecdef
        AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp','app.current_tenant=','lock_timeout=250ms'];
    IF sha256(convert_to(source,'UTF8'))=decode(base,'hex') AND strpos(source,anchor)>0 THEN
        updated := replace(source,anchor,replacement);
        EXECUTE replace(pg_get_functiondef(target),source,updated);
    ELSIF strpos(source,replacement)=0 OR sha256(convert_to(replace(source,replacement,anchor),'UTF8'))<>decode(base,'hex') THEN
        RAISE EXCEPTION 'Unexpected installed Call Later definition';
    END IF;
END;
$upgrade$;
