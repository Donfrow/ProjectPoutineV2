[CmdletBinding()]
param([switch] $Apply)
$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'Invoke-CallbackStationClaimRecovery.ps1')
. (Join-Path $PSScriptRoot 'Get-Callback333ClaimedFailureProof.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=35s')
$kubectl=(Get-Command kubectl.exe).Source
$binary=Get-Item -LiteralPath (Join-Path $root '.cache/claim333-prepark07')
$hash='7a23d80c91aec32fcd3f710899146ed8aad59893e02f23d7c649d7deb775a9c4'
$planPath=Join-Path $root '.cache/installed-callback332-cadbfc4f-7dc3-4b0a-813f-4d591bd90d1d.json'
if ((Get-FileHash $binary.FullName).Hash -ine $hash -or
    (Get-FileHash $planPath).Hash -ine 'b0cb26f448f0210621aaf9d8474542ddf5d1cb01a4bddb0cfb069a01f16dbe26') {
    throw 'The original 07 signed plan or reviewed probe changed.'
}
$plan=[IO.File]::ReadAllText($planPath)
$voice='voice-switch-695556b67f-r9cr9'
$uid='a7db3e9f-4b3b-4bf1-a197-ea7c8d721437'
$db='86ef0fae-7166-41d5-9391-5ddd881b969b'
function Invoke-ScopedKube {
    $out=& $kubectl @scope @args 2>$null
    if ($LASTEXITCODE) { throw "Exact 07 operation failed during $stage." }
    $out
}
function Confirm-ClaimScope {
    $guard=& (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $uid -RolloutScope '3ee23d444f' | ConvertFrom-Json
    $v=Invoke-ScopedKube get pod $voice -o json | ConvertFrom-Json
    if ($guard.core -cne 'ca1a2b98-bb37-480e-93e4-1267a64dd961' -or
        $guard.sha256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -or
        $v.metadata.uid -cne $uid -or $v.metadata.ownerReferences[0].uid -cne '8f79c974-8d09-4e7d-b290-0ce834a90ac1' -or
        @($v.status.containerStatuses | Where-Object { !$_.ready -or $_.restartCount -ne 0 }).Count -or
        (Invoke-ScopedKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $db -or
        (Invoke-ScopedKube get cm voice-route-config -o 'jsonpath={.data.generation}') -cne 'eb0d3651-d71c-4101-ab23-3977f0b31e73' -or
        (Invoke-ScopedKube get pods -l app.kubernetes.io/name=platform-tenant -o 'jsonpath={.items[*].metadata.uid}') -cne '14e7f88c-cccb-435a-81bd-00feb3a079ca') {
        throw 'The exact 07 physical or database workload changed.'
    }
}
$stage='original 07 boundary'
Confirm-ClaimScope
$stage='read-only claim gate'
$inputJSON='{"plan":'+$plan+',"native":""}'
if ((Invoke-CallbackStationClaimRecoveryBinary $binary $hash postgres-0 $db postgres check $inputJSON prepark07) -cne 'STATION_CLAIM_RECOVERY_CHECKED') { throw 'Claim check failed.' }
$stage='signed terminal check'
$leg='db271c0e-4283-400b-8023-8edf6914d598 1797887642749191'
if ((Invoke-CallbackStationClaimRecoveryBinary $binary $hash $voice $uid voice-switch native-check '' prepark07) -cne "STATION_CLAIM_NATIVE_TERMINAL_CHECKED $leg") { throw 'Native check failed.' }
if (!$Apply) { return "Confirmed 07 sealed claim and signed terminal $leg" }
Confirm-ClaimScope
$stage='signed retirement'
$ack=Invoke-CallbackStationClaimRecoveryBinary $binary $hash $voice $uid voice-switch native '' prepark07
if ($ack -cne "STATION_CLAIM_NATIVE_RETIRED terminal $leg") { throw 'Missing exact retirement acknowledgment.' }
$stage='runtime drain'
$inputJSON='{"plan":'+$plan+',"native":"'+$ack+'"}'
$receipt=Invoke-CallbackStationClaimRecoveryBinary $binary $hash postgres-0 $db postgres settle $inputJSON prepark07
if ($receipt -cnotmatch '^STATION_CLAIM_SETTLED_AND_SEALED ' -or
    (Invoke-ScopedKube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c (Get-Callback333ClaimedFailureProof)) -cne 't') {
    throw '07 post-drain release did not verify.'
}
$ack
$receipt
