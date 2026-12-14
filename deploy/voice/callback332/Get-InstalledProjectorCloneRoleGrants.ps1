[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
    [Parameter(Mandatory)][ValidateRange(1,4294967295)][uint32] $DatabaseOID
)

$ErrorActionPreference = 'Stop'
if ($SystemIdentifier -ceq '7714077369538420775') { throw 'Projection fixture grants require an independent PostgreSQL cluster.' }
$sql = @'
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='5s';
DO $projector_fixture$
BEGIN
    IF current_database()<>'poutine_v2' OR current_user<>'v2_bootstrap' OR SESSION_USER<>'v2_bootstrap'
        OR (SELECT system_identifier::text FROM pg_control_system())<>'__SYSTEM__'
        OR '__SYSTEM__'='7714077369538420775'
        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database() AND oid=__OID__)
        OR NOT EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install
            WHERE (version,wrapper_sha256,checks_sha256,guard_sha256)=(1,
                '4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d',
                '230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6',
                '92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261'))
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled) THEN
        RAISE EXCEPTION 'callback projector runtime grants require a fresh independent qualified clone';
    END IF;
END;
$projector_fixture$;
-- These fixture privileges are applied after the migration receipt. They are
-- confined to this PostgreSQL instance and are not part of delivery DDL.
GRANT EXECUTE ON FUNCTION
    v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea),
    v2_voice.pilot_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,bigint,uuid,bytea),
    v2_voice.pilot_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea),
    v2_voice.pilot_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)
    TO v2_routing;
GRANT EXECUTE ON FUNCTION v2_voice.advance_callback_browser_link_epoch(uuid) TO v2_callback_browser_link_control;
GRANT EXECUTE ON FUNCTION v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)
    TO v2_callback_browser_link_runtime;
COMMIT;
'@
$sql.Replace('__SYSTEM__',$SystemIdentifier).Replace('__OID__',$DatabaseOID.ToString([Globalization.CultureInfo]::InvariantCulture))
