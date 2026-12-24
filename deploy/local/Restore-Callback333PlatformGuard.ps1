[CmdletBinding(DefaultParameterSetName='Completed')]
param(
    [Parameter(Mandatory,ParameterSetName='Completed')][string] $EvidencePath,
    [Parameter(Mandatory,ParameterSetName='FailedReady')][switch] $FailedReadyPreflight,
    [ValidateSet('333dec1604','333dec1605')][string] $AcceptanceScope = '333dec1604',
    [Parameter(Mandatory)][switch] $Apply
)

$ErrorActionPreference = 'Stop'
if (!$Apply) { throw 'The scoped 04 guard restoration requires Apply.' }
. (Join-Path $PSScriptRoot 'Callback333PlatformGuardRestore.ps1')
$guardArguments = @{EvidencePath=$EvidencePath;FailedReadyPreflight=$FailedReadyPreflight;AcceptanceScope=$AcceptanceScope}
$boundary = Read-Callback333GuardBoundary @guardArguments
if ($boundary.Plan.Restored) { Read-Callback333GuardResult $boundary 'guard-already-restored'; return }
Assert-Callback333GuardServerAdmission $boundary

if (!$boundary.Map) {
    $createdUID = (Json $boundary.Plan.Restore.Manifest) | & $kubectl @kubeScope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    if ($LASTEXITCODE -or $createdUID -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z') {
        throw 'The exact immutable guarded SIP ConfigMap creation was not confirmed.'
    }
} else { $createdUID = $boundary.Map.metadata.uid }
$current = Read-Callback333GuardBoundary @guardArguments
if ($current.Plan.Restored -or $current.Pod.metadata.uid -cne $boundary.Pod.metadata.uid -or $current.Core -cne $boundary.Core -or
    $current.Map.metadata.uid -cne $createdUID -or $current.PlatformPod -cne $boundary.PlatformPod -or
    !(Same $current.Claims $boundary.Claims) -or !(Same $current.Plan.Patch $boundary.Plan.Patch)) {
    throw 'The exact 04 restoration boundary changed before the Voice CAS.'
}
Assert-Callback333GuardServerAdmission $current
$file = New-Callback333GuardPatchFile $current.Plan
try {
    $applied = Kube patch deployment voice-switch --type=json --patch-file $file -o json | ConvertFrom-Json
    if (!(Same $applied.spec.template $current.Plan.Replacement)) { throw 'The acknowledged Voice change was outside the exact guarded SIP mount.' }
} finally { Remove-Item -LiteralPath $file }
Kube rollout status deployment/voice-switch --timeout=110s | Out-Null
$after = Read-Callback333GuardBoundary @guardArguments
if (!$after.Plan.Restored -or $after.Map.metadata.uid -cne $createdUID -or $after.PlatformPod -cne $current.PlatformPod -or
    !(Same $after.Claims $current.Claims) -or !(Same $after.Plan.Replacement $current.Plan.Replacement)) {
    throw 'The committed guarded SIP mount or preserved 04 identities failed readback.'
}
Read-Callback333GuardResult $after 'guard-restored'
