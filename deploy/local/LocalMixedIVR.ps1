# The local fixture can enqueue a synthetic callback but has no station authority.
function Set-LocalMixedIVRTenant([string]$Template, [guid]$Tenant) {
    $marker = "projectpoutine.voice-ivr: 'v1'"
    if ($Tenant -eq [guid]::Empty -or [regex]::Matches($Template,[regex]::Escape($marker)).Count -ne 1 -or
        $Template.Contains('projectpoutine.local-mixed-ivr')) {
        throw 'Expected one tenant IVR platform and one disposable tenant.'
    }
    return $Template.Replace($marker, "$marker, projectpoutine.local-mixed-ivr: 'v1-$Tenant'")
}

function Assert-LocalMixedIVRPlatform($Deployment, [guid]$Tenant) {
    $template = $Deployment.spec.template
    $app = @($template.spec.containers | Where-Object { $_.name -ceq 'platform' })
    if ($Tenant -eq [guid]::Empty -or $template.metadata.annotations.'projectpoutine.local-mixed-ivr' -cne "v1-$Tenant" -or
        $Deployment.spec.replicas -lt 1 -or $app.Count -ne 1 -or $app[0].envFrom -or
        @($app[0].env | Where-Object { $_.name -eq 'V2_PRIVATE_CALLBACK_BINDING' }).Count -ne 0) {
        throw 'Wait for a dedicated disposable IVR platform with no private callback binding.'
    }
    $expected = @{ PLATFORM_MODE = 'tenant'; VOICE_INGRESS_ENABLED = 'true' }
    foreach ($name in $expected.Keys) {
        $entry = @($app[0].env | Where-Object { $_.name -ceq $name })
        if ($entry.Count -ne 1 -or $entry[0].valueFrom -or $entry[0].value -cne $expected[$name]) {
            throw 'Enable voice ingress on the tenant platform before activating combined IVR.'
        }
    }
    $media = @($app[0].env | Where-Object { $_.name -ceq 'VOICEMAIL_MEDIA_KEY' })
    $ref = $media[0].valueFrom.secretKeyRef
    if ($media.Count -ne 1 -or $media[0].value -or $ref.name -cne 'platform-voicemail-key' -or
        $ref.key -cne 'key' -or $ref.optional) {
        throw 'Configure the dedicated voicemail media key before activating combined IVR.'
    }
}
