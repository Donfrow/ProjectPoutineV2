-- Run as v2_bootstrap with psql -X -v ON_ERROR_STOP=1 after independent approval.
-- Bind tenant, station, binding, runtime, boot and core using -v. No inferred identities.
BEGIN;
SET LOCAL lock_timeout='500ms';
LOCK TABLE v2_voice.callback_connected_authority_v2,v2_voice.callback_service_stations,
 v2_voice.callback_station_runtimes,v2_voice.callback_service_outbox,v2_voice.callback_reservations,
 v2_voice.callback_station_claims,v2_voice.callback_joined_attempts,v2_voice.calls IN SHARE ROW EXCLUSIVE MODE;
CREATE TEMP TABLE requested_generation ON COMMIT DROP AS SELECT
 :'tenant'::uuid AS tenant_id, :'station'::uuid AS station_id, :'binding'::uuid AS binding,
 :'runtime'::uuid AS runtime_id, :'boot'::uuid AS adapter_boot, :'core'::uuid AS switch_core;
DO $approved$
BEGIN
 IF current_user<>'v2_bootstrap' OR session_user<>current_user OR current_database()<>'poutine_v2'
 OR EXISTS(SELECT FROM v2_voice.callback_service_outbox WHERE state NOT IN ('settled','cancelled'))
 OR EXISTS(SELECT FROM v2_voice.callback_reservations WHERE state IN ('connected','reserved'))
 OR EXISTS(SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
 OR EXISTS(SELECT FROM v2_voice.callback_joined_attempts WHERE finalized_at IS NULL)
 OR EXISTS(SELECT FROM v2_voice.calls WHERE state<>'closed')
 OR NOT EXISTS(SELECT FROM pg_temp.requested_generation
 JOIN v2_voice.callback_service_stations USING(tenant_id,station_id,binding,runtime_id)
 JOIN v2_voice.callback_station_runtimes USING(tenant_id,binding,queue_id,runtime_id,adapter_boot,switch_core)
 WHERE state='active' AND expires_at>clock_timestamp() AND drained_at IS NULL AND retired_at IS NULL)
 THEN RAISE EXCEPTION 'Station generation unavailable or occupied'; END IF;
 INSERT INTO v2_voice.callback_connected_authority_v2(tenant_id,station_id,runtime_id,adapter_boot,switch_core)
 SELECT tenant_id,station_id,runtime_id,adapter_boot,switch_core FROM pg_temp.requested_generation ON CONFLICT DO NOTHING;
 IF NOT EXISTS(SELECT FROM pg_temp.requested_generation JOIN v2_voice.callback_connected_authority_v2
 USING(tenant_id,station_id,runtime_id,adapter_boot,switch_core))
 THEN RAISE EXCEPTION 'Revoke previous generation before commissioning'; END IF;
END $approved$;
COMMIT;
