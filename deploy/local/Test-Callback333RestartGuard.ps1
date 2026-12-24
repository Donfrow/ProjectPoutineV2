[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
# This read-only proof cannot authorize claims or replace the original acceptance pin.
& (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -RestartReadback `
    -VoicePodUID '7d7fbc05-eecd-41a2-8c86-12449ecdc787' -RolloutScope 'f7b1280ff1'
