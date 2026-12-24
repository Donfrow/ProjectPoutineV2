[CmdletBinding(DefaultParameterSetName='Completed')]
param([Parameter(Mandatory,ParameterSetName='Completed')][string] $EvidencePath,
    [Parameter(Mandatory,ParameterSetName='FailedReady')][switch] $FailedReadyPreflight,[switch] $Apply)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Get-Callback333NoAnswerOwnershipStageSQL.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=20s')
$pin = Get-Callback333PlatformPreflightIdentity
$disposition = if ($FailedReadyPreflight) { 'failed-ready-abandoned' } else { 'platform-retry-resumed' }
$proofArgs = if ($FailedReadyPreflight) { @{FailedReadyPreflight=$true} } else { @{EvidencePath=$EvidencePath} }
$proof = & (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') @proofArgs -ProofOnly
if (!$proof -or $proof -cnotmatch '^SELECT count\(\*\)=1') { throw 'The exact 04 immutable result proof is unavailable.' }
function Invoke-OwnershipStageKube {
    $result = & kubectl @kube @args
    if ($LASTEXITCODE) { throw 'The exact local V2 staging boundary could not be verified.' }
    return $result
}
function Read-OwnershipStageBoundary {
    if ((Invoke-OwnershipStageKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Invoke-OwnershipStageKube get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
        throw 'Expected the dedicated loopback V2 cluster.'
    }
    $db = Invoke-OwnershipStageKube get pod postgres-0 -o json | ConvertFrom-Json
    if ($db.metadata.uid -cne $pin.postgresPod -or $db.metadata.deletionTimestamp -or !$db.status.containerStatuses[0].ready -or
        $db.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37') {
        throw 'Expected the original PostgreSQL Pod and image.'
    }
    $workloads = (Invoke-OwnershipStageKube get deployment platform-tenant voice-switch -o json | ConvertFrom-Json).items
    $platform = $workloads | Where-Object { $_.metadata.uid -ceq '53183434-8527-418d-b7d5-0410d96e5c8b' }
    $voice = $workloads | Where-Object { $_.metadata.uid -ceq '4a0a8333-d8c8-4ca5-8475-36fb6679e559' }
    $livePlatform = @((Invoke-OwnershipStageKube get pod -l app.kubernetes.io/name=platform-tenant -o json | ConvertFrom-Json).items)
    $liveVoice = @((Invoke-OwnershipStageKube get pod -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items)
    if (!$platform -or !$voice -or $platform.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne $pin.scope -or
        $platform.spec.template.spec.containers[0].image -cne $pin.platform -or $livePlatform.Count -ne 1 -or $liveVoice.Count -ne 1 -or
        @($workloads | Where-Object { $_.status.readyReplicas -ne 1 -or $_.status.observedGeneration -ne $_.metadata.generation }).Count -or
        @($platform.spec.template.spec.containers.env + $livePlatform[0].spec.containers.env | Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER)').Count -or
        @($voice.spec.template.spec.containers.env + $liveVoice[0].spec.containers.env | Where-Object name -CMatch '^V2_CALLBACK_STATION_(PREFLIGHT_FAULT|PHYSICAL_RINGING)').Count) {
        throw 'Expected Ready 04 workloads with all later feature flags absent.'
    }
    $route = Invoke-OwnershipStageKube get configmap voice-route-config -o json | ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $route '10.43.44.85' ''
    $native = Invoke-OwnershipStageKube exec $liveVoice[0].metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    if (@($native | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1) { throw 'Expected the original idle switch.' }
    $guard = & {
        . (Join-Path $PSScriptRoot 'Callback333PlatformGuardRestore.ps1')
        Read-Callback333GuardBoundary @proofArgs
    }
    if (!$guard.Plan.Restored -or $guard.Disposition -cne $disposition -or $guard.Pod.metadata.uid -cne $liveVoice[0].metadata.uid -or
        $guard.PlatformPod -cne $livePlatform[0].metadata.uid) { throw 'Expected the restored, exact 04 guarded SIP profile.' }
    "$($db.metadata.uid)|$($platform.metadata.generation)|$($voice.metadata.generation)|$($livePlatform[0].metadata.uid)|$($liveVoice[0].metadata.uid)|$($route.metadata.resourceVersion)"
}

$before = Read-OwnershipStageBoundary
$psql = @('exec','-i','postgres-0','--','/bin/sh','-ec','tr -d ''\015'' | psql "$@"','sh','-XqAtw','-U','v2_bootstrap','-d','poutine_v2','-v','ON_ERROR_STOP=1')
if (!$Apply) {
    $check = @"
BEGIN READ ONLY;
SELECT (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384 AND ($($proof.Trim().TrimEnd(';')))
  AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
       AND NOT rolcanlogin AND rolpassword IS NULL)=3
  AND (SELECT count(*) FROM pg_authid WHERE rolname LIKE 'v2_callback_%' AND rolcanlogin)=2
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime') AND rolcanlogin)=2
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry);
ROLLBACK;
"@
    $result = $check | & kubectl @kube @psql
    if ($LASTEXITCODE -or $result -cne 't') { throw 'The original 04 result, sealed no-answer roles, or empty registries did not verify.' }
    if ((Read-OwnershipStageBoundary) -cne $before) { throw 'Stage boundary drifted during preview.' }
    Write-Output 'Verified the exact 04 closure and inert no-answer ownership staging boundary.'
    return
}
$result = Get-Callback333NoAnswerOwnershipStageSQL $proof $disposition | & kubectl @kube @psql -v 'expected_system=7714077369538420775' -v 'expected_db_oid=16384' -v 'live=true'
if ($LASTEXITCODE -or $result -cnotin @('staged','replayed')) { throw 'The inert ownership catalog did not confirm its exact receipt.' }
if ((Read-OwnershipStageBoundary) -cne $before) { throw 'A pinned workload changed during no-answer ownership staging.' }
Write-Output "The inert 3.33 no-answer ownership catalog $result."
