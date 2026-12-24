[CmdletBinding(DefaultParameterSetName='Completed')]
param(
    [Parameter(Mandatory,ParameterSetName='Completed')][string] $EvidencePath,
    [Parameter(Mandatory,ParameterSetName='FailedReady')][switch] $FailedReadyPreflight,
    [ValidateSet('333dec1604','333dec1605')][string] $AcceptanceScope = '333dec1604'
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Callback333PlatformGuardRestore.ps1')
$boundary = Read-Callback333GuardBoundary -EvidencePath $EvidencePath -FailedReadyPreflight:$FailedReadyPreflight -AcceptanceScope $AcceptanceScope
Assert-Callback333GuardServerAdmission $boundary
$action = if ($boundary.Plan.Restored) { 'guard-already-restored' } else { 'guard-restore-preview' }
Read-Callback333GuardResult $boundary $action
