-- Apply only in the independently identity-checked no-network clone.
BEGIN;
DO $guard$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR inet_server_addr() IS NOT NULL
        OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775 THEN
        RAISE EXCEPTION 'expected exact disposable completion fixture';
    END IF;
END;
$guard$;
CREATE SCHEMA station_retirement_qa;
CREATE TABLE station_retirement_qa.input AS
SELECT c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,r.interaction_id,r.agent_id,r.session_hash,
    '333a0000-0000-0000-0000-000000000032'::uuid AS request_id,
    '333a0000-0000-0000-0000-000000000033'::uuid AS old_pod,
    encode(t.digest,'hex') AS receipt_digest,t.station_leg,t.station_raw_at,t.recipient_leg,t.recipient_raw_at
FROM v2_voice.callback_station_claims c JOIN v2_voice.callback_reservations r USING(tenant_id,attempt_id)
JOIN v2_voice.callback_physical_terminal_pilot_receipts t USING(tenant_id,attempt_id)
WHERE c.attempt_id='333a0000-0000-0000-0000-000000000025';
GRANT USAGE ON SCHEMA station_retirement_qa TO v2_routing;
GRANT SELECT ON station_retirement_qa.input TO v2_routing;
INSERT INTO v2_voice.callback_station_runtimes(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,opened_at)
SELECT c.tenant_id,c.runtime_id,c.binding,c.queue_id,c.adapter_boot,c.switch_core,c.observation_id,c.issued_at-interval '1 second'
FROM v2_voice.callback_station_claims c JOIN station_retirement_qa.input i USING(tenant_id,attempt_id);
INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
SELECT tenant_id,agent_id,decode(repeat('04',32),'hex'),clock_timestamp()+interval '10 minutes' FROM station_retirement_qa.input;
UPDATE v2_voice.observations SET retired_at=clock_timestamp() WHERE tenant_id IN (SELECT tenant_id FROM station_retirement_qa.input);
UPDATE v2_voice.bindings SET enabled=false,media_enabled=false,browser_enabled=false,local_callback_offers=false,
    local_callback_reservations=false,disabled_at=clock_timestamp() WHERE tenant_id IN (SELECT tenant_id FROM station_retirement_qa.input);
COMMIT;
