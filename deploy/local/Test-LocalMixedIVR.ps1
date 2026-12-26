# Offline operator preflight. Never invoke kubectl or the route installer.
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'LocalMixedIVR.ps1')
foreach ($file in 'Start-Platform.ps1','Set-VoiceRoute.ps1') {
    $errors = $null
    $null = [System.Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot $file),[ref]$null,[ref]$errors)
    if ($errors) { throw $errors[0] }
}
$tenant = [guid]::NewGuid()
$base = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'platform.yaml')
if ($base.Contains('projectpoutine.local-mixed-ivr')) { throw 'Mixed IVR was enabled by default.' }
$rendered = Set-LocalMixedIVRTenant $base $tenant
if (!$rendered.Contains("projectpoutine.local-mixed-ivr: 'v1-$tenant'")) { throw 'Missing scoped marker.' }
function New-MixedTestDeployment {
    $app = @{name='platform';env=@(
        @{name='PLATFORM_MODE';value='tenant'}
        @{name='VOICE_INGRESS_ENABLED';value='true'}
        @{name='VOICEMAIL_MEDIA_KEY';valueFrom=@{secretKeyRef=@{name='platform-voicemail-key';key='key'}}}
    )}
    return @{spec=@{replicas=1;template=@{
        metadata=@{annotations=@{'projectpoutine.local-mixed-ivr'="v1-$tenant"}}
        spec=@{containers=@($app)}
    }}}
}
Assert-LocalMixedIVRPlatform (New-MixedTestDeployment) $tenant
$cases = @(
    { $d.spec.replicas=0 }
    { $d.spec.template.metadata.annotations.Clear() }
    { $d.spec.template.metadata.annotations.'projectpoutine.local-mixed-ivr'="v1-$([guid]::NewGuid())" }
    { $app.envFrom=@(@{secretRef=@{name='unknown'}}) }
    { $app.env+=@{name='V2_PRIVATE_CALLBACK_BINDING'} }
    { $app.env[0].value='system' }
    { $app.env[1].value='false' }
    { $app.env+=$app.env[1] }
    { $app.env[2].valueFrom.secretKeyRef.optional=$true }
    { $app.env[2].valueFrom.secretKeyRef.name='wrong' }
    { $app.env=$app.env[0..1] }
)
foreach ($change in $cases) {
    $d = New-MixedTestDeployment
    $app = $d.spec.template.spec.containers[0]
    & $change
    try { Assert-LocalMixedIVRPlatform $d $tenant } catch { continue }
    throw "Unsafe platform accepted for $change"
}
Write-Output "Mixed IVR manifest and $($cases.Count) refusal checks passed."
