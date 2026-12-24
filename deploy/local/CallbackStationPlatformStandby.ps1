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

function Get-Callback333RecoveredStandbyTransition([string] $Scope) {
    if ($Scope -cne '333dec1602') { throw 'Recovered standby is restricted to the exact 02 manual attempt.' }
    $previous = Get-CallbackStationReplacementTransition $Scope
    [pscustomobject]@{
        priorScope=$Scope
        tenant='1248ef6c-2b59-4a36-b496-772549d4ac45'
        binding='29a3e4f4-f570-469b-a58c-9297babc6184'
        platformSHA='0d3d0cf5379dedf76bf8b8a49f4402954cb51f71a2ea03956373b77c07d11320'
        platformPod='d66f573d-28e2-4c5c-bffc-28ded547f695'
        bootstrap='callback-station-bootstrap-1f7653e8d9'
        delivery='callback-station-delivery-a10d70cd15'
        bootstrapSecretUID='cec9b512-08ae-4237-a58f-6b786af31231'
        deliverySecretUID='b629f9cc-9562-49eb-b905-73a13ddb5a81'
        bootstrapRootUID='5aae06ff-d331-4ada-9add-5248511ddcc3'
        deliveryRootUID='33772e01-a265-4f4e-8613-c1e8c0b0581c'
        historyFiles=$previous.historyFiles + 'Read-Callback333RecoveredPhysicalPair.sql'
    }
}

function Get-Callback333CompletedStandbyTransition([string] $Scope) {
    if ($Scope -cne '333dec1603') { throw 'Completed standby is restricted to the exact 03 manual attempt.' }
    $previous = Get-CallbackStationReplacementTransition $Scope
    [pscustomobject]@{
        priorScope=$Scope
        tenant='3a02c610-cf7d-4d2e-b376-aef696e5f9fd'
        binding='4d0c3643-2e38-4eb6-aa4d-c51140e3f5ed'
        platformSHA='6089e5e3c66c2944ad34f0739632da68b6ac28f1209611d2b51d44a94e71e374'
        platformPod='360a1ad9-b1af-48d6-8e6e-2343a5454398'
        bootstrap='callback-station-bootstrap-970d87e439'
        delivery='callback-station-delivery-c76116beaf'
        bootstrapSecretUID='d962600f-280a-4d5d-89d5-3c8da425efa5'
        deliverySecretUID='835820d2-42f7-44e6-b0ba-4f96b66f9f80'
        bootstrapRootUID='cf147e60-134c-4fde-b725-368560850229'
        deliveryRootUID='a0ba41cf-ae10-4bcb-97f9-2dda5251de5d'
        historyFiles=$previous.historyFiles + 'Read-Callback333CompletedManual.sql'
    }
}

function Get-Callback333CompletedPlatformStandbyTransition([string] $Scope) {
    if ($Scope -cnotin @('333dec1604','333dec1605')) { throw 'Platform fault standby requires a commissioned scope.' }
    $pin = Get-Callback333PlatformPreflightIdentity $Scope
    $binding = if ($Scope -ceq '333dec1605') { '53f972eb-8f8d-4c13-b24a-7b37676b93d2' }
        else { '1b4eee28-0d0d-4ea7-ad15-1e3462f3de46' }
    $previous = Get-CallbackStationReplacementTransition $Scope
    $uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
    if ($pin.binding -cne $binding -or
        $pin.closedPlatformTemplateSHA256 -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z' -or
        $pin.bootstrap -cnotmatch '\Acallback-station-bootstrap-[a-f0-9]{10}\z' -or
        $pin.delivery -cnotmatch '\Acallback-station-delivery-[a-f0-9]{10}\z' -or
        @($pin.closedPlatformPod,$pin.closedPlatformReplicaSet,$pin.bootstrapCredentialUID,$pin.bootstrapTrustUID,
          $pin.deliveryCredentialUID,$pin.deliveryTrustUID | Where-Object { $_ -cnotmatch $uuid }).Count) {
        throw 'The exact feature-off Platform workload and receiver trust identities are not commissioned.'
    }
    [pscustomobject]@{
        priorScope=$Scope;tenant=$pin.tenant;binding=$pin.binding
        platformSHA=$pin.closedPlatformTemplateSHA256;platformPod=$pin.closedPlatformPod;platformReplicaSet=$pin.closedPlatformReplicaSet
        bootstrap=$pin.bootstrap;delivery=$pin.delivery
        bootstrapSecretUID=$pin.bootstrapCredentialUID;deliverySecretUID=$pin.deliveryCredentialUID
        bootstrapRootUID=$pin.bootstrapTrustUID;deliveryRootUID=$pin.deliveryTrustUID
        historyFiles=$previous.historyFiles
    }
}

function New-CallbackStationPlatformStandby($Template,[string] $Scope,[switch] $RecoveredManual333,[switch] $CompletedManual333,
    [switch] $CompletedPlatformPreflight333,[switch] $FailedReadyPreflight) {
    if (@($RecoveredManual333,$CompletedManual333,$CompletedPlatformPreflight333,$FailedReadyPreflight | Where-Object { $_ }).Count -gt 1 -or
        ($FailedReadyPreflight -and $Scope -cne '333dec1604')) {
        throw 'Choose one exact completed Station standby.'
    }
    $transition = if ($RecoveredManual333) { Get-Callback333RecoveredStandbyTransition $Scope }
        elseif ($CompletedManual333) { Get-Callback333CompletedStandbyTransition $Scope }
        elseif ($CompletedPlatformPreflight333 -or $FailedReadyPreflight) { Get-Callback333CompletedPlatformStandbyTransition $Scope }
        else { Get-CallbackStationReplacementTransition $Scope }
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
    if (($CompletedPlatformPreflight333 -or $FailedReadyPreflight) -and ($platform.envFrom -or
        @($old | Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER)').Count)) {
        throw 'The completed Platform feature is still exposed.'
    }
    $platform.env = @($platform.env | Where-Object name -CNotMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)')
    $platform.volumeMounts = @($platform.volumeMounts | Where-Object name -CNotIn $scoped)
    $copy.spec.volumes = @($copy.spec.volumes | Where-Object name -CNotIn $scoped)
    if ($transition) { $copy.metadata.annotations.'projectpoutine.station-replacement' = $Scope }
    else { $copy.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-replacement' -NotePropertyValue $Scope }
    if ($RecoveredManual333) { $copy.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-recovered-standby' -NotePropertyValue $Scope }
    if ($CompletedManual333) { $copy.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-completed-standby' -NotePropertyValue $Scope }
    if ($CompletedPlatformPreflight333) {
        $copy.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-completed-platform-standby' -NotePropertyValue $Scope
    }
    if ($FailedReadyPreflight) {
        $copy.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-failed-ready-standby' -NotePropertyValue $Scope
    }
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
