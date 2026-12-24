[CmdletBinding()]
param([switch] $Apply,[switch] $ClaimedFailure,[switch] $ParkedFailure,[switch] $EligibleFailure)

$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
. (Join-Path $PSScriptRoot 'Get-Callback333ColdFailureProof.ps1')
$root=(Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
if ($ClaimedFailure -or $ParkedFailure -or $EligibleFailure) {
    if ($EligibleFailure) {
        if ($ClaimedFailure -or $ParkedFailure) { throw 'Select only one trial.' }
        $pin=Get-Callback333NinthIdentity
        $proof=Get-Content -LiteralPath (Join-Path $PSScriptRoot '../voice/callback332/recoverpark/closed09.sql') -Raw
    } elseif ($ParkedFailure) {
        if ($ClaimedFailure) { throw 'Select only one trial.' }
        $pin=Get-Callback333RetryIdentity
        $proof=Get-Content -LiteralPath (Join-Path $PSScriptRoot '../voice/callback332/recoverpark/closed.sql') -Raw
    } else {
    . (Join-Path $PSScriptRoot 'Get-Callback333ClaimedFailureProof.ps1')
    $pin=Get-Callback333SuccessorIdentity
    $proof=Get-Callback333ClaimedFailureProof
    }
} else {
    $pin=Get-Callback333NoAnswerIdentity
    $proof=Get-Callback333ColdFailureProof
}
$k=@('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev',
    '-n','projectpoutine-v2','--request-timeout=15s')
$binding=$pin.binding
$tenant=$pin.tenant
$queue=$pin.queue
$address='10.43.44.85'

function Kube {
    $result=& kubectl.exe @k @args 2>$null
    if ($LASTEXITCODE) { throw 'The exact failed no-answer route request did not verify.' }
    $result
}
function Sql([string] $Body) {
    $value=$Body | & kubectl.exe @k exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 2>$null
    if ($LASTEXITCODE) { throw 'The exact failed no-answer route database gate refused the operation.' }
    $value
}
function Check-ReadyBoundary {
    if ($ClaimedFailure -or $ParkedFailure -or $EligibleFailure) {
        $null=& (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $pin.podUID -RolloutScope $pin.rollout
    } else { Assert-Callback333ColdRestart $pin }
    if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $pin.postgresPod -or
        (Kube get pod $pin.pod -o 'jsonpath={.metadata.uid}|{.metadata.ownerReferences[0].uid}') -cne "$($pin.podUID)|$($pin.replicaSetUID)" -or
        (Kube exec $pin.pod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $pin.acceptanceVoiceCore -or
        (Kube exec $pin.pod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -cnotcontains '0 total.') {
        throw 'The exact original failed no-answer core or database changed.'
    }
    $p=@((Kube get pods -l app.kubernetes.io/name=platform-tenant -o json|ConvertFrom-Json).items)
    if ($p.Count -ne 1 -or $p[0].metadata.uid -cne $pin.closedPlatformPod -or
        $p[0].metadata.ownerReferences[0].uid -cne $pin.closedPlatformReplicaSet -or
        $p[0].metadata.annotations.'projectpoutine.station-completed-no-answer-standby' -cne $pin.replacementScope -or
        !$p[0].status.containerStatuses[0].ready -or $p[0].status.containerStatuses[0].imageID -cne $pin.platform -or
        @($p[0].spec.containers[0].env | Where-Object name -CMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)').Count) {
        throw 'The exact neutral and sealed 06 Platform did not verify.'
    }
}

$receiverRoles="'v2_callback_enrollment_executor_local','v2_callback_browser_link_control','v2_callback_physical_bridge_grant_runtime_local','v2_callback_pickup_native_witness_local','v2_callback_pickup_station_media_local','v2_callback_pickup_recipient_media_local','v2_callback_pickup_physical_runtime_local','v2_callback_physical_park_proof_runtime_local','v2_callback_connected_broker_local','v2_callback_physical_end_worker_local','v2_callback_physical_terminal_report_runtime_local','v2_callback_physical_terminal_wrap_runtime_local'"
$guard=@"
IF NOT ($proof) OR EXISTS (SELECT FROM v2_voice.bindings WHERE (enabled OR NOT drained) AND generation<>'$binding')
    OR (SELECT count(*) FROM pg_authid a WHERE a.rolname IN ($receiverRoles) AND NOT a.rolcanlogin AND a.rolpassword IS NULL
      AND NOT EXISTS (SELECT FROM pg_stat_activity s WHERE s.usesysid=a.oid))<>12
    OR NOT EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,queue_id,generation)=('$tenant','$queue','$binding')
      AND ((enabled AND NOT drained AND disabled_at IS NULL) OR (NOT enabled AND drained AND disabled_at IS NOT NULL))) THEN
    RAISE EXCEPTION 'Original 06 failed acceptance proof or scoped route boundary changed';
END IF;
"@
$closed="SELECT EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,queue_id,generation)=('$tenant','$queue','$binding') AND NOT enabled AND drained AND disabled_at IS NOT NULL)"
$tag='$cold_route$'
$read="BEGIN READ ONLY; DO $tag BEGIN $guard END; $tag; $closed; ROLLBACK;"
Check-ReadyBoundary
$route=Kube get cm voice-route-config -o json|ConvertFrom-Json
$configured=[string]$route.data.generation
if ($configured -and $configured -cne $binding) { throw 'An unrelated V2 route is configured.' }
Assert-CallbackStationThirdRouteConfig $route $address $configured
$state=Sql $read
if (!$configured) {
    if ($state -cne 't') { throw 'The route lost its exact prior database closure.' }
    Write-Output 'Failed 06 route is already closed with its original evidence retained.'
    return
}
if ($state -cnotin @('f','t')) { throw 'The prior exact route database state did not verify.' }
$file=[IO.Path]::GetTempFileName()
try {
    $patch=New-CallbackStationThirdRouteCAS $route @{ingressAddress=$address}
    [IO.File]::WriteAllText($file,(ConvertTo-Json -InputObject $patch -Depth 12 -Compress))
    $patchArgs=@('patch','configmap','voice-route-config','--type=json','--patch-file',$file,'-o','json')
    $preview=Kube @patchArgs --dry-run=server|ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $preview $address ''
    if (!$Apply) { Write-Output 'Verified the failed no-answer binding and exact route-close server preview.'; return }
    Check-ReadyBoundary
    $result=Sql @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL synchronous_commit=on;
SELECT pg_advisory_xact_lock(7468827104) AS route_guard \gset
SELECT pg_advisory_xact_lock(963634) AS bootstrap_guard \gset
SELECT pg_advisory_xact_lock(hashtextextended('$tenant',963634)) AS tenant_guard \gset
DO $tag BEGIN
  $guard
  UPDATE v2_voice.bindings SET enabled=false,drained=true,disabled_at=clock_timestamp()
    WHERE (tenant_id,queue_id,generation)=('$tenant','$queue','$binding') AND enabled AND NOT drained;
  IF NOT ($closed) THEN RAISE EXCEPTION 'The exact failed no-answer binding did not close'; END IF;
END; $tag;
$closed;
COMMIT;
"@
    if ($result -cne 't') { throw 'The exact failed no-answer database close was not acknowledged.' }
    $null=Kube @patchArgs
    Assert-CallbackStationThirdRouteConfig (Kube get cm voice-route-config -o json|ConvertFrom-Json) $address ''
    if ((Sql $read) -cne 't') { throw 'The closed cold 06 route or retained original evidence changed.' }
    Write-Output 'The failed no-answer trial route is closed and its original evidence is retained.'
} finally { Remove-Item -LiteralPath $file -Force }
