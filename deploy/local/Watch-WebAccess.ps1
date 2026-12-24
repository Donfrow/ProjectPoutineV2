[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [ValidateSet('system', 'tenant','setup')]
    [string] $Portal
)

$ErrorActionPreference = 'Stop'
$kubectl = Join-Path $env:ProgramFiles 'Docker\Docker\resources\bin\kubectl.exe'
$config = Join-Path $PSScriptRoot '..\..\bin\projectpoutine-v2\kubeconfig.yaml'
$port = if ($Portal -eq 'system') { 28444 } elseif ($Portal -eq 'setup') { 28446 } else { 28443 }

# Docker Desktop and the existing V2 cluster may take several minutes to start.
# Run kubectl synchronously so each portal retries independently after disconnects.
while ($true) {
    $listeners = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners()
    if (-not ($listeners | Where-Object { $_.Port -eq $port -and $_.Address.ToString() -in '127.0.0.1','0.0.0.0' })) {
        & $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
            port-forward --address 127.0.0.1 "service/platform-$Portal" "${port}:8443"
    }
    Start-Sleep -Seconds 10
}
