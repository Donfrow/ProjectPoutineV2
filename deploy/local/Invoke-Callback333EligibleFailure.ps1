[CmdletBinding()]
param([switch] $Apply)
$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'Invoke-CallbackStationClaimRecovery.ps1')

$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=35s')
$kubectl=(Get-Command kubectl.exe).Source
$binary=Get-Item -LiteralPath (Join-Path $root '.cache/claim333-eligible09')
$hash='eb3977049469cbf0b168961b1a16c6bb92c7aaa9bcf31450d03fff1fe5ce14f1'
$planPath=Join-Path $root '.cache/installed-callback332-ebe82247-05af-4c0d-84fd-84c8db2bf674.json'
if ((Get-FileHash $binary.FullName).Hash -ine $hash -or
    (Get-FileHash $planPath).Hash -ine '07da07f67ab2182d99b69defcf880949c49090e86f6ea4b8ad6aff1c5de77e4a') {
    throw 'The original 09 signed plan or reviewed probe changed.'
}
$plan=[IO.File]::ReadAllText($planPath)
$voice='voice-switch-8f665d54-snw5w'
$uid='ce7d83ea-63be-4c03-9fa9-7be8373d5c9e'
$db='86ef0fae-7166-41d5-9391-5ddd881b969b'
function Invoke-ScopedKube {
    $out=& $kubectl @scope @args 2>$null
    if ($LASTEXITCODE) { throw "Exact 09 operation failed during $stage." }
    $out
}
function Confirm-ClaimScope {
    $guard=& (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $uid -RolloutScope 'f626e692a9' | ConvertFrom-Json
    $v=Invoke-ScopedKube get pod $voice -o json | ConvertFrom-Json
    if ($guard.core -cne 'dae2ada0-f3f0-4eb2-983d-51586fc4f4e1' -or
        $guard.sha256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -or
        $v.metadata.uid -cne $uid -or $v.metadata.ownerReferences[0].uid -cne '7d84f8df-ffe6-4040-8d51-2bbafa049ae8' -or
        @($v.status.containerStatuses | Where-Object { !$_.ready -or $_.restartCount -ne 0 }).Count -or
        (Invoke-ScopedKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $db -or
        (Invoke-ScopedKube get cm voice-route-config -o 'jsonpath={.data.generation}') -cne 'ec8c27bf-52c0-4590-8e41-adec7863d9de' -or
        (Invoke-ScopedKube get pods -l app.kubernetes.io/name=platform-tenant -o 'jsonpath={.items[*].metadata.uid}') -cne '155fb4b7-84fb-44e3-8edb-2452e7ec992e') {
        throw 'The exact 09 physical or database workload changed.'
    }
}
$stage='original 09 boundary'
Confirm-ClaimScope
$stage='read-only claim gate'
$inputJSON='{"plan":'+$plan+',"native":""}'
if ((Invoke-CallbackStationClaimRecoveryBinary $binary $hash postgres-0 $db postgres check $inputJSON eligible09) -cne 'STATION_CLAIM_RECOVERY_CHECKED') { throw 'Claim check failed.' }
$stage='signed terminal check'
$leg='da8fbd07-d5a8-45ab-b4dc-f4a2c0899626 1797889638920663'
if ((Invoke-CallbackStationClaimRecoveryBinary $binary $hash $voice $uid voice-switch native-check '' eligible09) -cne "STATION_CLAIM_NATIVE_TERMINAL_CHECKED $leg") { throw 'Native check failed.' }
if (!$Apply) { return "Confirmed 09 sealed claim and signed terminal $leg" }
Confirm-ClaimScope
$stage='signed retirement'
$ack=Invoke-CallbackStationClaimRecoveryBinary $binary $hash $voice $uid voice-switch native '' eligible09
if ($ack -cne "STATION_CLAIM_NATIVE_RETIRED terminal $leg") { throw 'Missing exact retirement acknowledgment.' }
$stage='runtime drain'
$inputJSON='{"plan":'+$plan+',"native":"'+$ack+'"}'
$receipt=Invoke-CallbackStationClaimRecoveryBinary $binary $hash postgres-0 $db postgres settle $inputJSON eligible09
if ($receipt -cnotmatch '^STATION_CLAIM_SETTLED_AND_SEALED ' -or
    (Invoke-ScopedKube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c (Get-Content -Raw (Join-Path $PSScriptRoot '../voice/callback332/recoverpark/closed09.sql'))) -cne 't') {
    throw '09 post-drain release did not verify.'
}
$ack
$receipt

