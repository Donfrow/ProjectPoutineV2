BEGIN;
SET LOCAL SESSION AUTHORIZATION v2_routing;
SELECT set_config('app.current_tenant',tenant_id::text,true) AS tenant FROM station_retirement_qa.input \gset
DO $complete_first$
DECLARE
    i station_retirement_qa.input%ROWTYPE;
BEGIN
    SELECT * INTO STRICT i FROM station_retirement_qa.input;
    IF has_function_privilege(current_user,
        'v2_voice.settle_installed_callback_manual_deferral_claim(uuid,uuid,uuid,bytea,timestamptz)','EXECUTE') THEN
        RAISE EXCEPTION 'Routing can execute the internal settlement helper';
    END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.installed_complete_callback_physical_wrap_up(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id,NULL) WHERE outcome='stored') THEN
        RAISE EXCEPTION 'Ordinary Complete could not win first';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.installed_apply_callback_call_later(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id) WHERE outcome='stored') THEN
        RAISE EXCEPTION 'Call Later displaced the committed Complete';
    END IF;
END;
$complete_first$;
ROLLBACK;

CREATE TEMP TABLE original_joined AS SELECT j.* FROM v2_voice.callback_joined_attempts AS j
JOIN station_retirement_qa.input USING (tenant_id,attempt_id);
CREATE TEMP TABLE original_runtime AS SELECT r.* FROM v2_voice.callback_station_runtimes AS r
JOIN station_retirement_qa.input USING (tenant_id,runtime_id);

BEGIN;
SET LOCAL SESSION AUTHORIZATION v2_routing;
SELECT set_config('app.current_tenant',tenant_id::text,true) AS tenant FROM station_retirement_qa.input \gset
DO $manual_first$
DECLARE
    i station_retirement_qa.input%ROWTYPE;
    stored record;
    replay record;
BEGIN
    SELECT * INTO STRICT i FROM station_retirement_qa.input;
    IF EXISTS (SELECT FROM v2_voice.installed_apply_callback_call_later(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,decode(repeat('04',32),'hex'),i.request_id)) THEN
        RAISE EXCEPTION 'Sibling session obtained Call Later';
    END IF;
    SELECT * INTO STRICT stored FROM v2_voice.installed_apply_callback_call_later(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id);
    IF stored.outcome<>'stored' OR stored.revision<>6 THEN RAISE EXCEPTION 'Call Later failed %',stored; END IF;
    SELECT * INTO STRICT replay FROM v2_voice.installed_apply_callback_call_later(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id);
    IF replay.outcome<>'replayed' OR (replay.interaction_id,replay.revision,replay.deferred_at,replay.due_at)
        IS DISTINCT FROM (stored.interaction_id,stored.revision,stored.deferred_at,stored.due_at) THEN
        RAISE EXCEPTION 'Call Later replay changed the original response';
    END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.installed_apply_callback_call_later(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,i.session_hash,gen_random_uuid()) WHERE outcome='conflict') THEN
        RAISE EXCEPTION 'A new Call Later request displaced the original';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.installed_complete_callback_physical_wrap_up(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id,NULL) WHERE outcome='stored') THEN
        RAISE EXCEPTION 'Ordinary Complete displaced Call Later';
    END IF;
END;
$manual_first$;
RESET SESSION AUTHORIZATION;
DO $evidence$
BEGIN
    IF (SELECT count(*) FROM station_retirement_qa.input AS i
        JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id,runtime_id)
        JOIN v2_voice.callback_local_deferral_episodes AS e USING (tenant_id,attempt_id,interaction_id)
        JOIN v2_voice.callback_local_manual_deferral_receipts AS m USING (tenant_id,attempt_id,interaction_id,runtime_id)
        JOIN v2_voice.callback_local_deferral_due AS d ON (d.tenant_id,d.interaction_id,d.revision,d.due_at)
            =(e.tenant_id,e.interaction_id,e.deferred_revision,e.due_at)
        WHERE (c.settled_at,c.settlement_kind,c.station_leg,c.evidence_at,m.request_id,m.wrap_receipt_digest)
            =(e.occurred_at,'station-terminal',i.station_leg,i.station_raw_at,i.request_id,decode(i.receipt_digest,'hex'))
        AND c.station_leg<>i.recipient_leg AND c.evidence_at<>i.recipient_raw_at)<>1 THEN
        RAISE EXCEPTION 'Expected one exact original Station leg, raw terminal timestamp, and due row';
    END IF;
    IF EXISTS (SELECT FROM original_joined AS q JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
        WHERE to_jsonb(q)<>to_jsonb(j)) OR EXISTS (SELECT FROM original_runtime AS q
        JOIN v2_voice.callback_station_runtimes AS r USING (tenant_id,runtime_id) WHERE to_jsonb(q)<>to_jsonb(r)) THEN
        RAISE EXCEPTION 'Manual settlement modified joined facts or runtime';
    END IF;
END;
$evidence$;
ROLLBACK;
DO $rollback$
BEGIN
    IF NOT EXISTS (SELECT FROM station_retirement_qa.input AS i JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
        WHERE c.settled_at IS NULL AND c.station_leg IS NULL AND c.evidence_at IS NULL)
        OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due) THEN
        RAISE EXCEPTION 'Rollback did not restore the claim and due index';
    END IF;
END;
$rollback$;

BEGIN;
SET LOCAL SESSION AUTHORIZATION v2_routing;
SELECT set_config('app.current_tenant',tenant_id::text,true) AS tenant FROM station_retirement_qa.input \gset
DO $commit_manual$
BEGIN
    IF NOT EXISTS (SELECT FROM station_retirement_qa.input AS i
        CROSS JOIN LATERAL v2_voice.installed_apply_callback_call_later(i.tenant_id,i.runtime_id,i.agent_id,
            i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id) AS x WHERE x.outcome='stored') THEN
        RAISE EXCEPTION 'Call Later could not commit after rollback';
    END IF;
END;
$commit_manual$;
COMMIT;

BEGIN READ ONLY;
DO $committed_claim$
BEGIN
    IF (SELECT count(*) FROM station_retirement_qa.input AS i
        JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id,runtime_id)
        JOIN v2_voice.callback_local_deferral_episodes AS e USING (tenant_id,attempt_id,interaction_id)
        JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id,interaction_id)
        WHERE (c.settled_at,c.station_leg,c.evidence_at,c.settlement_kind,r.state)
            =(e.occurred_at,i.station_leg,i.station_raw_at,'station-terminal','manual_deferred'))<>1 THEN
        RAISE EXCEPTION 'The real commit did not preserve the exact claim and reservation';
    END IF;
END;
$committed_claim$;
COMMIT;

BEGIN;
SET LOCAL SESSION AUTHORIZATION v2_routing;
SELECT set_config('app.current_tenant',tenant_id::text,true) AS tenant FROM station_retirement_qa.input \gset
DO $committed_replay$
BEGIN
    IF NOT EXISTS (SELECT FROM station_retirement_qa.input AS i
        CROSS JOIN LATERAL v2_voice.installed_apply_callback_call_later(i.tenant_id,i.runtime_id,i.agent_id,
            i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id) AS x WHERE x.outcome='replayed' AND x.revision=6) THEN
        RAISE EXCEPTION 'Call Later did not replay from a new authenticated transaction';
    END IF;
END;
$committed_replay$;
ROLLBACK;
