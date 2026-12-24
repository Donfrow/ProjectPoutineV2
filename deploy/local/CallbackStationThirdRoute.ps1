. (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')

$thirdStationRouteUID = '9e7e9c29-619f-48f3-a621-f4222c0ca1d2'

function Assert-CallbackStationThirdRouteConfig($Current,[string] $Address,[string] $ExpectedGeneration) {
    $expectedKeys = if ($ExpectedGeneration) { 'browserEnabled|generation|ingressAddress|mediaEnabled' } else { 'ingressAddress' }
    if (($ExpectedGeneration -and $ExpectedGeneration -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z') -or
        !$Current -or $Current.metadata.uid -cne $thirdStationRouteUID -or $Current.metadata.deletionTimestamp -or
        $Current.metadata.resourceVersion -cnotmatch '\A[1-9][0-9]*\z' -or
        $Current.metadata.namespace -cne 'projectpoutine-v2' -or $Current.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $Current.data.ingressAddress -cne $Address -or
        [string]$Current.data.generation -cne $ExpectedGeneration -or
        (($Current.data.PSObject.Properties.Name | Sort-Object) -join '|') -cne $expectedKeys -or
        ($ExpectedGeneration -and ($Current.data.mediaEnabled -cne 'true' -or $Current.data.browserEnabled -cne 'true'))) {
        throw 'Third-scope route configuration differs from its exact V2 predecessor.'
    }
}

function New-CallbackStationThirdRouteCAS($Current,$Data) {
    @(
        @{op='test';path='/metadata/uid';value=$thirdStationRouteUID},
        @{op='test';path='/metadata/resourceVersion';value=$Current.metadata.resourceVersion},
        @{op='test';path='/data';value=$Current.data},
        @{op='replace';path='/data';value=$Data}
    )
}

function Get-CallbackStationThirdRouteDisableSQL([string] $Scope = '332dec13bf',[switch] $Preview) {
    if ($Scope -ceq '333dec1603') { throw 'The recovered 02 route is already closed. The 03 activation has no predecessor deactivation.' }
    $transition = Get-CallbackStationReplacementTransition $Scope
    if (!$transition) { throw 'The protected route predecessor was not commissioned.' }
    $manualProof = ''
    if ($Scope -cin @('333dec1601','333dec1602')) {
        $required = if ($Scope -ceq '333dec1602') {
            @('Read-Callback333ManualPredecessor.sql','Read-Callback333ManualFailedPredecessor.sql')
        } else { @('Read-Callback333ManualPredecessor.sql') }
        $manualProof = (@($required | ForEach-Object {
            $query = [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)).Trim().TrimEnd(';')
            "OR NOT ($query)"
        }) -join "`n")
    }
    $begin = if ($Preview) { 'BEGIN READ ONLY;' } else { 'BEGIN;' }
    $retire = if (!$Preview) {
        "UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE generation='$($transition.binding)' AND enabled;"
    }
    $block = '$third_station_route$'
    @"
$begin
SET LOCAL lock_timeout='500ms';
SELECT pg_advisory_xact_lock(7468827104);
SELECT pg_advisory_xact_lock(hashtextextended('$($transition.tenant)'::uuid::text,963634));
DO $block
BEGIN
    IF current_database()<>'poutine_v2' OR session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
       OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
       OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
       OR NOT EXISTS (SELECT FROM v2_voice.bindings
           WHERE (generation,tenant_id,queue_id)=('$($transition.binding)','$($transition.tenant)','$($transition.queue)')
             AND media_enabled AND browser_enabled AND local_callback_offers AND local_callback_reservations)
       OR EXISTS (SELECT FROM v2_voice.bindings WHERE (enabled OR NOT drained) AND generation<>'$($transition.binding)')
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
       $manualProof
    THEN
        RAISE EXCEPTION 'Third-scope predecessor route has active or unrelated authority';
    END IF;
    $retire
END;
$block;
COMMIT;
"@
}
