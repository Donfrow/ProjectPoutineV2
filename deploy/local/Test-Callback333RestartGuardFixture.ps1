[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
$proof = & (Join-Path $PSScriptRoot 'Test-Callback333RestartGuard.ps1') | ConvertFrom-Json
if ($proof.sha256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -or
    $proof.podUID -cne '7d7fbc05-eecd-41a2-8c86-12449ecdc787' -or
    $proof.core -cne 'c603b02f-0d27-4953-b913-dd2b96600388') { throw 'Unexpected restart proof.' }
$config = Join-Path $PSScriptRoot '../../bin/projectpoutine-v2/kubeconfig.yaml'
$pod = kubectl.exe --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
    --request-timeout=5s get pod $proof.pod -o json | ConvertFrom-Json
if ($LASTEXITCODE -or (Get-CallbackStationLiveVoicePin $pod -RestartReadback) -cne $stationDiagnosticImages.installedNoAnswer333.voice) {
    throw 'The restarted pod changed during the fixture.'
}
function Assert-PinDenial([switch] $RestartReadback) {
    try { $null = Get-CallbackStationLiveVoicePin $pod -RestartReadback:$RestartReadback }
    catch {
        if ($_.Exception.Message -cmatch '^The exact 06 no-answer Voice image|^Expected the exact restarted 06 Voice pod') { return }
        throw
    }
    throw 'Unexpected Voice pin acceptance.'
}
Assert-PinDenial
$pod.metadata.uid = $stationDiagnosticImages.installedNoAnswer333.podUID
Assert-PinDenial -RestartReadback
$pod.metadata.uid = $proof.podUID
$pod.metadata.ownerReferences[0].uid = [guid]::Empty.ToString()
Assert-PinDenial -RestartReadback
Write-Output 'Verified idle restart, protected SIP digest, default isolation, stale UID and wrong owner denials.'
