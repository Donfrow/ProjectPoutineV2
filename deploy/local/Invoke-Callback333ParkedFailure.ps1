[CmdletBinding()]
param([switch] $Apply)
$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'Invoke-CallbackStationClaimRecovery.ps1')

$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=35s')
$kubectl=(Get-Command kubectl.exe).Source
$binary=Get-Item -LiteralPath (Join-Path $root '.cache/claim333-parked08')
$hash='5108cf85638e72d2832c0c76a17106e8f55570659bf6bcfac57b154b50c118f0'
$planPath=Join-Path $root '.cache/installed-callback332-7413f2d6-bffd-4d33-865e-b85a43c5d170.json'
if ((Get-FileHash $binary.FullName).Hash -ine $hash -or
    (Get-FileHash $planPath).Hash -ine 'dfe097d0d34c92ba83036808d1e1dcf999ac91605c4a9694150434d4df131538') {
    throw 'The original 08 signed plan or reviewed probe changed.'
}
$plan=[IO.File]::ReadAllText($planPath)
$voice='voice-switch-66dd8dcf66-fq8bm'
$uid='e252ad5e-41c1-472e-b380-afa9b92d9d21'
$db='86ef0fae-7166-41d5-9391-5ddd881b969b'
function Invoke-ScopedKube {
    $out=& $kubectl @scope @args 2>$null
    if ($LASTEXITCODE) { throw "Exact 08 operation failed during $stage." }
    $out
}
function Confirm-ClaimScope {
    $guard=& (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $uid -RolloutScope 'b22dcc1f9a' | ConvertFrom-Json
    $v=Invoke-ScopedKube get pod $voice -o json | ConvertFrom-Json
    if ($guard.core -cne '5d7da9c5-9adf-4720-8ffd-47d7caefc9f5' -or
        $guard.sha256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -or
        $v.metadata.uid -cne $uid -or $v.metadata.ownerReferences[0].uid -cne '8be96071-97ce-405f-ae20-69c4f708932b' -or
        @($v.status.containerStatuses | Where-Object { !$_.ready -or $_.restartCount -ne 0 }).Count -or
        (Invoke-ScopedKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $db -or
        (Invoke-ScopedKube get cm voice-route-config -o 'jsonpath={.data.generation}') -cne '5c95ea84-b614-4802-b672-6ebec4425a4a' -or
        (Invoke-ScopedKube get pods -l app.kubernetes.io/name=platform-tenant -o 'jsonpath={.items[*].metadata.uid}') -cne '315529cb-b201-4753-a86c-d232713d283f') {
        throw 'The exact 08 physical or database workload changed.'
    }
}
$stage='original 08 boundary'
Confirm-ClaimScope
$stage='read-only claim gate'
$inputJSON='{"plan":'+$plan+',"native":""}'
if ((Invoke-CallbackStationClaimRecoveryBinary $binary $hash postgres-0 $db postgres check $inputJSON parked08) -cne 'STATION_CLAIM_RECOVERY_CHECKED') { throw 'Claim check failed.' }
$stage='signed terminal check'
$leg='d7d95778-7248-4cdb-8968-58a198ba3908 1797888741416514'
if ((Invoke-CallbackStationClaimRecoveryBinary $binary $hash $voice $uid voice-switch native-check '' parked08) -cne "STATION_CLAIM_NATIVE_TERMINAL_CHECKED $leg") { throw 'Native check failed.' }
if (!$Apply) { return "Confirmed 08 sealed claim and signed terminal $leg" }
Confirm-ClaimScope
$stage='signed retirement'
$ack=Invoke-CallbackStationClaimRecoveryBinary $binary $hash $voice $uid voice-switch native '' parked08
if ($ack -cne "STATION_CLAIM_NATIVE_RETIRED terminal $leg") { throw 'Missing exact retirement acknowledgment.' }
$stage='runtime drain'
$inputJSON='{"plan":'+$plan+',"native":"'+$ack+'"}'
$receipt=Invoke-CallbackStationClaimRecoveryBinary $binary $hash postgres-0 $db postgres settle $inputJSON parked08
if ($receipt -cnotmatch '^STATION_CLAIM_SETTLED_AND_SEALED ' -or
    (Invoke-ScopedKube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c (Get-Content -Raw (Join-Path $PSScriptRoot '../voice/callback332/recoverpark/closed.sql'))) -cne 't') {
    throw '08 post-drain release did not verify.'
}
$ack
$receipt

