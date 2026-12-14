. (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')

function Get-CallbackStationReceiverRoleScope {
    [ordered]@{
        ENROLLMENT='v2_callback_enrollment_executor_local'; BROWSER_BINDING='v2_callback_browser_link_control'
        PHYSICAL_DELIVERY_BRIDGE='v2_callback_physical_bridge_grant_runtime_local'
        PHYSICAL_DELIVERY_NATIVE='v2_callback_pickup_native_witness_local'
        PHYSICAL_DELIVERY_STATION='v2_callback_pickup_station_media_local'
        PHYSICAL_DELIVERY_RECIPIENT='v2_callback_pickup_recipient_media_local'
        PHYSICAL_DELIVERY_PROJECT='v2_callback_pickup_physical_runtime_local'
        PHYSICAL_PARK='v2_callback_physical_park_proof_runtime_local'
        CONNECTED_ACTIVATION_BROKER='v2_callback_connected_broker_local'
        PHYSICAL_END_WORKER='v2_callback_physical_end_worker_local'
        PHYSICAL_TERMINAL_REPORT='v2_callback_physical_terminal_report_runtime_local'
        PHYSICAL_TERMINAL_WRAP='v2_callback_physical_terminal_wrap_runtime_local'
    }
}

function Get-CallbackStationTemplateSHA($Template) {
    $body = ConvertTo-Json -InputObject $Template -Depth 65 -Compress
    $hash = [Security.Cryptography.SHA256]::Create()
    try { ([BitConverter]::ToString($hash.ComputeHash([Text.Encoding]::UTF8.GetBytes($body)))).Replace('-','').ToLowerInvariant() }
    finally { $hash.Dispose() }
}

function Get-CallbackStationStandbyTemplateSHA($Template) {
    function Convert-StandbyTemplateValue($Value) {
        if ($Value -is [Collections.IDictionary] -or $Value -is [PSCustomObject]) {
            $dictionary = $Value -is [Collections.IDictionary]
            [string[]] $names = @(if ($dictionary) { $Value.Keys } else { $Value.PSObject.Properties.Name })
            [Array]::Sort($names,[StringComparer]::Ordinal)
            $ordered = [Collections.Specialized.OrderedDictionary]::new([StringComparer]::Ordinal)
            foreach ($name in $names) {
                $member = if ($dictionary) { ,$Value[$name] } else { ,$Value.PSObject.Properties[$name].Value }
                $ordered.Add($name,(Convert-StandbyTemplateValue $member))
            }
            return $ordered
        }
        if ($Value -is [Collections.IList]) {
            $ordered = [object[]]::new($Value.Count)
            for ($i=0; $i -lt $Value.Count; $i++) { $ordered[$i] = Convert-StandbyTemplateValue $Value[$i] }
            return ,$ordered
        }
        $Value
    }
    Get-CallbackStationTemplateSHA (Convert-StandbyTemplateValue $Template)
}

function New-CallbackStationPlatformStandby($Template,[string] $Scope) {
    $transition = Get-CallbackStationReplacementTransition $Scope
    $expectedSHA = if ($transition) { $transition.platformSHA }
        else { 'ebb349decfa188e08bb59a7f1d57b93013c6ffd55500a8d2ff8d737e983677f0' }
    $expectedScope = [string]$transition.priorScope
    if ($Scope -cnotmatch '\A[a-f0-9]{10}\z' -or $Scope -cin @('7cd303931b','db7cb79948') -or
        [string]$Template.metadata.annotations.'projectpoutine.station-replacement' -cne $expectedScope -or
        (Get-CallbackStationTemplateSHA $Template) -cne $expectedSHA) {
        throw 'Expected the exact commissioned V2 Platform template and a fresh replacement scope.'
    }
    $copy = ConvertTo-Json -InputObject $Template -Depth 65 -Compress | ConvertFrom-Json
    $platform = $copy.spec.containers[0]
    $scoped = if ($transition) { @($transition.bootstrap,$transition.delivery) }
        else { @('callback-station-bootstrap-7cd303931b','callback-station-delivery-db7cb79948') }
    $old = @($platform.env | Where-Object name -CMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)')
    $references = @($old | Where-Object { $_.valueFrom.secretKeyRef })
    if ($old.Count -ne 77 -or $references.Count -ne 19 -or
        @($references | Where-Object { $_.valueFrom.secretKeyRef.name -cnotin $scoped -or $_.valueFrom.secretKeyRef.key -cne $_.name }).Count -or
        @($platform.volumeMounts | Where-Object name -CIn $scoped).Count -ne 2 -or
        @($copy.spec.volumes | Where-Object name -CIn $scoped).Count -ne 2) {
        throw 'The original tenant Station profile did not match its owned references.'
    }
    $platform.env = @($platform.env | Where-Object name -CNotMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)')
    $platform.volumeMounts = @($platform.volumeMounts | Where-Object name -CNotIn $scoped)
    $copy.spec.volumes = @($copy.spec.volumes | Where-Object name -CNotIn $scoped)
    if ($transition) { $copy.metadata.annotations.'projectpoutine.station-replacement' = $Scope }
    else { $copy.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-replacement' -NotePropertyValue $Scope }
    $copy
}

function New-CallbackStationDiagnosticStandby($OriginalTemplate,[string] $Scope) {
    $image = Get-CallbackStationDiagnosticPlatformImage $Scope
    if (!$image) { throw 'No diagnostic Platform image is commissioned for this replacement.' }
    $template = New-CallbackStationPlatformStandby $OriginalTemplate $Scope
    if ($template.spec.containers[0].imagePullPolicy -cne 'Never') {
        throw 'The exact diagnostic Platform standby must use a locally commissioned image.'
    }
    $template.spec.containers[0].image = $image
    $template
}

function New-CallbackStationDiagnosticPlatformPatch($Deployment,$OriginalTemplate,[string] $Scope) {
    $uid = '53183434-8527-418d-b7d5-0410d96e5c8b'
    $standby = New-CallbackStationPlatformStandby $OriginalTemplate $Scope
    $candidate = New-CallbackStationDiagnosticStandby $OriginalTemplate $Scope
    if ($Deployment.metadata.uid -cne $uid -or $Deployment.metadata.resourceVersion -cnotmatch '\A[1-9][0-9]*\z' -or
        $Deployment.status.readyReplicas -ne 1 -or $Deployment.status.observedGeneration -ne $Deployment.metadata.generation -or
        (Get-CallbackStationStandbyTemplateSHA $Deployment.spec.template) -cne (Get-CallbackStationStandbyTemplateSHA $standby)) {
        throw 'Expected the exact Ready unprofiled Platform standby before the diagnostic image swap.'
    }
    @(
        @{op='test';path='/metadata/uid';value=$uid},
        @{op='test';path='/metadata/resourceVersion';value=$Deployment.metadata.resourceVersion},
        @{op='test';path='/spec/template';value=$Deployment.spec.template},
        @{op='replace';path='/spec/template/spec/containers/0/image';value=$candidate.spec.containers[0].image}
    )
}

function Test-CallbackStationScramVerifier([string] $Verifier,[string] $Password) {
    $parts = [regex]::Match($Verifier,'\ASCRAM-SHA-256\$4096:([A-Za-z0-9+/]{22}==)\$([A-Za-z0-9+/]{43}=):([A-Za-z0-9+/]{43}=)\z')
    if (!$parts.Success -or $Password -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z') { return $false }
    $salt = [Convert]::FromBase64String($parts.Groups[1].Value)
    $derive = [Security.Cryptography.Rfc2898DeriveBytes]::new($Password,$salt,4096,[Security.Cryptography.HashAlgorithmName]::SHA256)
    try { $salted = $derive.GetBytes(32) } finally { $derive.Dispose() }
    $hmac = [Security.Cryptography.HMACSHA256]::new($salted)
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $client = $hmac.ComputeHash([Text.Encoding]::ASCII.GetBytes('Client Key'))
        $stored = [Convert]::ToBase64String($sha.ComputeHash($client))
        $server = [Convert]::ToBase64String($hmac.ComputeHash([Text.Encoding]::ASCII.GetBytes('Server Key')))
        return $stored -ceq $parts.Groups[2].Value -and $server -ceq $parts.Groups[3].Value
    } finally {
        $hmac.Dispose()
        $sha.Dispose()
        [Array]::Clear($salted,0,$salted.Length)
    }
}
