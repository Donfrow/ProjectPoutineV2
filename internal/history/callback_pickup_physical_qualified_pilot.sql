-- Scratch-only historical qualification of the authenticated physical pickup path.
DO $installation$
BEGIN
    IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'physical callback pickup History requires a disposable qualification database';
    END IF;
END;
$installation$;

GRANT SELECT (tenant_id,attempt_id,claim_mode,runtime_id,token_digest,claimed_at)
    ON v2_voice.callback_station_service_intents TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,grant_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg,proof_digest,
    anchor_digest,v4_grant_digest,envelope_digest,granted_at,original_deadline,execute_until)
    ON v2_voice.callback_physical_bridge_grants TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg,custody_digest,
    readiness_nonce,granted_at,original_deadline,execute_until)
    ON v2_voice.callback_custody_execution_grants TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,custody_digest,switch_core,station_leg,recipient_leg,park_sequence,park_commit_at,transferred_at)
    ON v2_voice.callback_custody_transfers TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,anchor_digest,grant_digest,switch_core,station_leg,recipient_leg,park_sequence,
    canonical_body,digest,envelope_digest,recorded_at)
    ON v2_voice.callback_physical_park_proofs TO v2_callback_pickup_history_definer;
GRANT SELECT ON v2_voice.callback_physical_pickups,v2_voice.callback_physical_pickup_evidence TO v2_callback_pickup_history_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,kind,source_id,role_oid,leaf_fingerprint,not_before,not_after)
    ON v2_voice.callback_physical_pickup_registry TO v2_callback_pickup_history_definer;
GRANT SELECT (deadline) ON v2_voice.callback_reservations TO v2_callback_pickup_history_definer;

DO $policies$
DECLARE
    relation regclass;
    tenant_scope constant text := 'tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid';
BEGIN
    FOREACH relation IN ARRAY ARRAY['v2_voice.callback_station_service_intents'::regclass,
        'v2_voice.callback_physical_bridge_grants'::regclass,'v2_voice.callback_custody_execution_grants'::regclass,
        'v2_voice.callback_custody_transfers'::regclass,'v2_voice.callback_physical_park_proofs'::regclass,
        'v2_voice.callback_physical_pickups'::regclass,'v2_voice.callback_physical_pickup_evidence'::regclass,
        'v2_voice.callback_physical_pickup_registry'::regclass] LOOP
        EXECUTE format('DROP POLICY IF EXISTS physical_pickup_history_read ON %s',relation);
        EXECUTE format('CREATE POLICY physical_pickup_history_read ON %s FOR SELECT TO v2_callback_pickup_history_definer USING (%s)',
            relation,tenant_scope);
    END LOOP;
END;
$policies$;

CREATE OR REPLACE FUNCTION v2_history.callback_pickup_history_physical_evidence(
    e v2_voice.callback_physical_pickup_evidence,p_runtime uuid,p_adapter uuid,p_station uuid,p_recipient uuid,
    p_nonce uuid,p_proof_digest bytea,p_source uuid
) RETURNS boolean LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $evidence$
DECLARE
    body jsonb;
    first_sequence bigint;
    last_sequence bigint;
    packets integer;
    first_raw timestamptz;
    last_raw timestamptz;
BEGIN
    IF octet_length(e.canonical_body) NOT BETWEEN 1 AND 2048 OR sha256(e.canonical_body)<>e.digest THEN RETURN false; END IF;
    BEGIN
        body := convert_from(e.canonical_body,'UTF8')::jsonb;
        first_sequence := (body->>'firstSequence')::bigint;
        last_sequence := (body->>'lastSequence')::bigint;
        packets := (body->>'packets')::integer;
        first_raw := (body->>'firstRawAt')::timestamptz;
        last_raw := (body->>'lastRawAt')::timestamptz;
    EXCEPTION WHEN data_exception THEN RETURN false;
    END;
    IF first_sequence IS NULL OR last_sequence IS NULL OR packets IS NULL
        OR first_raw IS NULL OR last_raw IS NULL OR NOT isfinite(first_raw) OR NOT isfinite(last_raw)
        OR first_raw<=timestamptz '1970-01-01T00:00:00Z' OR last_raw>=timestamptz '10000-01-01T00:00:00Z'
        OR first_raw>last_raw OR last_raw>e.observed_at THEN RETURN false; END IF;
    IF e.kind='native_bridge' THEN
        -- FreeSWITCH's cached event clock and fresh commitment clock are independent.
        IF first_sequence<>e.bridge_sequence OR last_sequence<>e.bridge_sequence OR packets<>0 OR first_raw<>last_raw THEN RETURN false; END IF;
    ELSIF e.kind IN ('station_media','recipient_media') THEN
        IF first_sequence<0 OR last_sequence<=first_sequence OR packets NOT BETWEEN 12 AND 128
            OR first_raw<e.commit_at OR last_raw<=first_raw THEN RETURN false; END IF;
        IF last_sequence-first_sequence NOT BETWEEN packets-1 AND 4096 THEN RETURN false; END IF;
    ELSE
        RETURN false;
    END IF;
    RETURN e.canonical_body=convert_to(regexp_replace(json_build_object(
        'tenant',e.tenant_id,'attempt',e.attempt_id,'runtime',p_runtime,'switchCore',e.switch_core,'adapterBoot',p_adapter,
        'station',p_station,'recipient',p_recipient,'grantId',e.grant_id,'nonce',p_nonce,'proofDigest',encode(p_proof_digest,'hex'),
        'kind',e.kind,'sourceId',p_source,'bridgeSequence',e.bridge_sequence,
        'commitAt',v2_history.callback_pickup_history_pilot_time(e.commit_at),'firstSequence',first_sequence,'lastSequence',last_sequence,
        'packets',packets,'firstRawAt',v2_history.callback_pickup_history_pilot_time(first_raw),
        'lastRawAt',v2_history.callback_pickup_history_pilot_time(last_raw),'observedAt',v2_history.callback_pickup_history_pilot_time(e.observed_at)
    )::text,'[[:space:]]','','g'),'UTF8');
END;
$evidence$;

-- Only the enclosing authorized count invokes this classifier. No live owner
-- session, worker enablement, current link epoch or post-pickup terminal is read.
CREATE OR REPLACE FUNCTION v2_history.callback_pickup_history_physical_origin(
    p_tenant uuid,p_attempt uuid,p_event uuid,p_revision bigint,p_occurred timestamptz
) RETURNS text LANGUAGE plpgsql STABLE SET search_path TO pg_catalog,pg_temp AS $origin$
BEGIN
    IF p_tenant IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN RETURN 'unqualified'; END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_station_service_intents AS s
        WHERE (s.tenant_id,s.attempt_id)=(p_tenant,p_attempt) AND s.claim_mode='browser')
        AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers AS t WHERE (t.tenant_id,t.attempt_id)=(p_tenant,p_attempt))
        AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants AS g WHERE (g.tenant_id,g.attempt_id)=(p_tenant,p_attempt))
        AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups AS p WHERE (p.tenant_id,p.attempt_id)=(p_tenant,p_attempt)) THEN
        RETURN 'legacy';
    END IF;

    IF EXISTS (
        SELECT FROM v2_voice.callback_physical_pickups AS p
        JOIN v2_voice.callback_physical_bridge_grants AS g ON (g.tenant_id,g.attempt_id,g.grant_id)=(p.tenant_id,p.attempt_id,p.grant_id)
        JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.deadline)
            =(p.tenant_id,p.attempt_id,p.interaction_id,g.original_deadline)
        JOIN v2_routing.outbox AS o ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.agent_id,o.occurred_at)
            =(p.tenant_id,p.event_id,p.interaction_id,p.revision,r.agent_id,p.commit_at)
        JOIN v2_voice.callback_station_claims AS c ON (c.tenant_id,c.attempt_id,c.binding,c.queue_id,c.deadline,c.runtime_id,c.switch_core,c.adapter_boot)
            =(r.tenant_id,r.attempt_id,r.binding,r.queue_id,r.deadline,g.runtime_id,g.switch_core,g.adapter_boot)
        JOIN v2_voice.callback_station_service_intents AS s ON (s.tenant_id,s.attempt_id,s.runtime_id,s.token_digest,s.claimed_at)
            =(c.tenant_id,c.attempt_id,c.runtime_id,c.token_digest,c.issued_at)
        JOIN v2_voice.callback_custody_execution_grants AS v4 ON (v4.tenant_id,v4.attempt_id,v4.runtime_id,v4.switch_core,v4.adapter_boot,
            v4.station_leg,v4.recipient_leg,v4.custody_digest,v4.original_deadline)
            =(g.tenant_id,g.attempt_id,g.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,g.anchor_digest,g.original_deadline)
        JOIN v2_voice.callback_custody_transfers AS t ON (t.tenant_id,t.attempt_id,t.switch_core,t.station_leg,t.recipient_leg,t.custody_digest,t.transferred_at)
            =(v4.tenant_id,v4.attempt_id,v4.switch_core,v4.station_leg,v4.recipient_leg,v4.custody_digest,v4.granted_at)
        JOIN v2_voice.callback_joined_attempts AS j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.park_seq,j.park_at,j.claimed_at)
            =(t.tenant_id,t.attempt_id,t.station_leg,t.recipient_leg,t.park_sequence,t.park_commit_at,t.transferred_at)
        JOIN v2_voice.callback_physical_park_proofs AS b ON (b.tenant_id,b.attempt_id,b.switch_core,b.station_leg,b.recipient_leg,
            b.digest,b.anchor_digest,b.grant_digest,b.envelope_digest)
            =(g.tenant_id,g.attempt_id,g.switch_core,g.station_leg,g.recipient_leg,g.proof_digest,g.anchor_digest,g.v4_grant_digest,g.envelope_digest)
        WHERE (p.tenant_id,p.attempt_id,p.event_id,p.revision,p.commit_at)=(p_tenant,p_attempt,p_event,p_revision,p_occurred)
          AND r.offer_revision=CASE WHEN p.revision>2 THEN p.revision-2 END
          AND o.event_kind='interaction.callback_bridged' AND s.claim_mode='browser'
          AND c.issued_at<=t.park_commit_at AND t.park_commit_at<=t.transferred_at
          AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.bridge_at IS NULL
          AND b.park_sequence>t.park_sequence AND p.bridge_sequence>b.park_sequence
          AND sha256(b.canonical_body)=b.envelope_digest AND b.recorded_at>=v4.granted_at AND b.recorded_at<=g.granted_at
          AND g.granted_at<=p.commit_at AND p.commit_at<g.execute_until AND p.commit_at<=p.projected_at
          AND p.projected_at<least(g.original_deadline,p.commit_at+interval '2 seconds')
          AND p.projected_at<=statement_timestamp()
          AND p.native_digest<>p.station_digest AND p.native_digest<>p.recipient_digest AND p.station_digest<>p.recipient_digest
          AND (SELECT count(*)=3 AND count(DISTINCT a.source_id)=3 AND count(DISTINCT a.role_oid)=3
                       AND count(DISTINCT a.leaf_fingerprint)=3
               FROM v2_voice.callback_physical_pickup_evidence AS e
               JOIN v2_voice.callback_physical_pickup_registry AS a ON (a.tenant_id,a.attempt_id,a.runtime_id,a.kind)
                   =(e.tenant_id,e.attempt_id,g.runtime_id,e.kind)
               WHERE (e.tenant_id,e.attempt_id,e.grant_id,e.switch_core,e.bridge_sequence,e.commit_at)
                   =(p.tenant_id,p.attempt_id,g.grant_id,g.switch_core,p.bridge_sequence,p.commit_at)
                 AND e.digest=CASE e.kind WHEN 'native_bridge' THEN p.native_digest WHEN 'station_media' THEN p.station_digest
                     WHEN 'recipient_media' THEN p.recipient_digest END
                 AND e.commit_at<=e.observed_at AND e.observed_at<=e.recorded_at AND e.recorded_at<=p.projected_at
                 AND a.not_before<=e.recorded_at AND e.recorded_at<a.not_after
                 AND v2_history.callback_pickup_history_physical_evidence(e,g.runtime_id,g.adapter_boot,g.station_leg,g.recipient_leg,
                     v4.readiness_nonce,g.proof_digest,a.source_id))
    ) THEN RETURN 'qualified'; END IF;
    RETURN 'unqualified';
END;
$origin$;

GRANT CREATE ON SCHEMA v2_history TO v2_callback_pickup_history_definer;
ALTER FUNCTION v2_history.callback_pickup_history_physical_evidence(v2_voice.callback_physical_pickup_evidence,uuid,uuid,uuid,uuid,uuid,bytea,uuid)
    OWNER TO v2_callback_pickup_history_definer;
ALTER FUNCTION v2_history.callback_pickup_history_physical_origin(uuid,uuid,uuid,bigint,timestamptz)
    OWNER TO v2_callback_pickup_history_definer;
REVOKE CREATE ON SCHEMA v2_history FROM v2_callback_pickup_history_definer;
REVOKE ALL ON FUNCTION v2_history.callback_pickup_history_physical_evidence(v2_voice.callback_physical_pickup_evidence,uuid,uuid,uuid,uuid,uuid,bytea,uuid),
    v2_history.callback_pickup_history_physical_origin(uuid,uuid,uuid,bigint,timestamptz) FROM PUBLIC,v2_callback_pickup_history_runtime_qa;
