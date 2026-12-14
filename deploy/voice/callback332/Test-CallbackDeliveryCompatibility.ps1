[CmdletBinding()]
param(
    [Parameter(Mandatory)][scriptblock] $CloneSQL,
    [Parameter(Mandatory)][scriptblock] $CheckHeldLock,
    [Parameter(Mandatory)][scriptblock] $ProbeDetachedRole,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$renderer = Join-Path $root 'deploy/local/Get-CallbackDeliveryCompatibilitySQL.ps1'
$identity = (& $CloneSQL @'
SELECT current_database(),(SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database()),
    current_setting('listen_addresses')='' AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE client_addr IS NOT NULL);
'@) -split '\|'
if ($identity.Count -ne 4 -or $identity[0] -cne 'poutine_v2' -or $identity[1] -ceq '7714077369538420775' -or $identity[3] -cne 't') {
    throw 'Delivery compatibility tests require independent Unix-only PostgreSQL.'
}
$argsForRenderer = @{WrapperSHA256=$WrapperSHA256;SystemIdentifier=$identity[1];DatabaseOID=[uint32]$identity[2]}
$stream = & $renderer @argsForRenderer
$readback = & $renderer @argsForRenderer -Readback
$failure = & $renderer @argsForRenderer -LateFault

$beforeSQL = @'
SELECT encode(sha256(convert_to(jsonb_build_array(
    to_regclass('v2_routing.callback_delivery_compatibility_install') IS NULL,
    (SELECT jsonb_agg(pg_get_constraintdef(oid) ORDER BY conname) FROM pg_constraint
       WHERE conrelid='v2_routing.interactions'::regclass),
    pg_get_functiondef('v2_routing.check_callback_reservation_pair()'::regprocedure)
)::text,'UTF8')),'hex');
'@
$businessSQL = @'
SELECT encode(sha256(convert_to(jsonb_build_array(
    (SELECT jsonb_agg(to_jsonb(i) ORDER BY i.id) FROM v2_routing.interactions i),
    (SELECT jsonb_agg(to_jsonb(o) ORDER BY o.id) FROM v2_routing.outbox o),
    (SELECT jsonb_agg(to_jsonb(c) ORDER BY c.tenant_id,c.request_id) FROM v2_routing.completion_receipts c),
    (SELECT jsonb_agg(to_jsonb(r) ORDER BY r.tenant_id,r.attempt_id) FROM v2_voice.callback_reservations r),
    (SELECT jsonb_agg(to_jsonb(b) ORDER BY b.generation) FROM v2_voice.bindings b)
)::text,'UTF8')),'hex');
'@
$before = & $CloneSQL $beforeSQL
$business = & $CloneSQL $businessSQL
& $ProbeDetachedRole -ExpectOriginalFailure
& $CloneSQL $readback 'P0001: callback delivery compatibility receipt is absent'
$wrong = & $renderer -WrapperSHA256 $WrapperSHA256 -SystemIdentifier '7714077369538420775' -DatabaseOID $identity[2]
& $CloneSQL $wrong 'P0001: callback delivery compatibility target identity did not match'
& $CheckHeldLock $stream 'SELECT pg_advisory_xact_lock(7468827104)' "locktype='advisory' AND classid=1 AND objid=3173859808 AND objsubid=1"
& $CheckHeldLock $stream 'SELECT pg_advisory_xact_lock(332033)' "locktype='advisory' AND classid=0 AND objid=332033 AND objsubid=1"
& $CheckHeldLock $stream 'LOCK TABLE v2_routing.interactions IN ACCESS SHARE MODE' "locktype='relation' AND relation='v2_routing.interactions'::regclass AND mode='AccessShareLock' AND pid<>pg_backend_pid()"
& $CloneSQL $failure 'P0001: callback delivery compatibility late rollback probe'
if ((& $CloneSQL $beforeSQL) -cne $before -or (& $CloneSQL $businessSQL) -cne $business) {
    throw 'A refusal or late fault changed the clone preimage.'
}
Write-Output 'Independent target, fresh readback absence, both advisory locks, final interactions lock and late rollback passed.'

$receipt = & $CloneSQL $stream
$after = & $CloneSQL $beforeSQL
if ($receipt -cnotmatch "^$WrapperSHA256\|[a-f0-9]{64}\|[a-f0-9]{64}$" -or
    (& $CloneSQL $readback) -cne $receipt -or (& $CloneSQL $stream) -cne $receipt -or
    (& $CloneSQL $beforeSQL) -cne $after -or $before -ceq $after -or (& $CloneSQL $businessSQL) -cne $business) {
    throw 'Delivery compatibility commit, fresh readback or no-op replay did not match.'
}
Write-Output "Compatibility-only commit and exact replay passed. Receipt $receipt."
& $ProbeDetachedRole

# Deliberately use synthetic rows in a rolled-back transaction to separate
# structural compatibility from evidence-backed projection.
$shape = @'
BEGIN;
INSERT INTO v2_routing.interactions
    (tenant_id,id,queue_id,external_id,subject,work_kind,callback_source_id,assigned_agent_id,state,revision)
SELECT tenant_id,'30000000-0000-4000-8000-000000000001',queue_id,
    'callback:30000000-0000-4000-8000-000000000002','Local queue callback','callback',id,
    '20000000-0000-4000-8000-000000000002','callback_active',3
FROM v2_routing.interactions WHERE external_id='sealed-existing-work';
DO $shape$
BEGIN
    UPDATE v2_routing.interactions SET state='callback_wrap_up',revision=4 WHERE id='30000000-0000-4000-8000-000000000001';
    IF NOT FOUND THEN RAISE EXCEPTION 'missing the disposable structural row'; END IF;
    UPDATE v2_routing.interactions SET state='callback_completed',revision=5 WHERE id='30000000-0000-4000-8000-000000000001';
    UPDATE v2_routing.interactions SET state='callback_reserved',revision=2 WHERE id='30000000-0000-4000-8000-000000000001';
END;
$shape$;
SET CONSTRAINTS ALL IMMEDIATE;
SET CONSTRAINTS ALL DEFERRED;
SET LOCAL ROLE v2_routing;
SET LOCAL app.current_tenant='20000000-0000-4000-8000-000000000001';
DO $denials$
BEGIN
    BEGIN
        UPDATE v2_routing.interactions SET state='callback_active',revision=3 WHERE id='30000000-0000-4000-8000-000000000001';
        RAISE EXCEPTION 'ordinary routing bypassed the physical-state guard';
    EXCEPTION WHEN check_violation THEN
        IF SQLERRM<>'invalid callback offer or reservation transition' THEN RAISE; END IF;
    END;
    BEGIN
        INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
        VALUES ('20000000-0000-4000-8000-000000000001','30000000-0000-4000-8000-000000000001',3,
            'interaction.callback_bridged','20000000-0000-4000-8000-000000000002');
        RAISE EXCEPTION 'ordinary routing bypassed the physical-event guard';
    EXCEPTION WHEN insufficient_privilege THEN
        IF SQLERRM<>'callback delivery event is outside offer and reservation authority' THEN RAISE; END IF;
    END;
    BEGIN
        INSERT INTO v2_routing.completion_receipts (tenant_id,interaction_id,agent_id,request_id,from_revision)
        VALUES ('20000000-0000-4000-8000-000000000001','30000000-0000-4000-8000-000000000001',
            '20000000-0000-4000-8000-000000000002','30000000-0000-4000-8000-000000000003',4);
        RAISE EXCEPTION 'ordinary routing bypassed the physical-completion guard';
    EXCEPTION WHEN insufficient_privilege THEN
        IF SQLERRM<>'callback completion is outside offer and reservation authority' THEN RAISE; END IF;
    END;
    BEGIN
        UPDATE v2_routing.interactions SET state=state WHERE id='30000000-0000-4000-8000-000000000001';
        IF NOT FOUND THEN RAISE EXCEPTION 'missing the disposable reserved row'; END IF;
        SET CONSTRAINTS ALL IMMEDIATE;
        RAISE EXCEPTION 'routing retained a reserved task without its matching reservation';
    EXCEPTION WHEN check_violation THEN
        IF SQLERRM<>'callback task and live reservation disagree' THEN RAISE; END IF;
    END;
END;
$denials$;
DO $release$
BEGIN
    UPDATE v2_routing.interactions SET state='callback_waiting',assigned_agent_id=NULL,revision=3
    WHERE id='30000000-0000-4000-8000-000000000001';
    IF NOT FOUND THEN RAISE EXCEPTION 'routing could not release the unclaimed synthetic callback'; END IF;
END;
$release$;
SET CONSTRAINTS ALL IMMEDIATE;
ROLLBACK;
'@
& $CloneSQL $shape | Out-Null
if ((& $CloneSQL $readback) -cne $receipt -or (& $CloneSQL $businessSQL) -cne $business) {
    throw 'Structural or unprivileged negative probes changed retained data.'
}
Write-Output 'All three physical state shapes and legitimate v2_routing release passed. Direct routing state, outbox, completion and missing live pair were denied.'
