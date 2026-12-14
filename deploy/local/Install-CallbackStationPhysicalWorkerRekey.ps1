[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $TenantId,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $QueueId,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $BindingGeneration,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:callback-station-bootstrap-[a-f0-9]{10})\z')][string] $BootstrapCredentialScope,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:callback-station-delivery-[a-f0-9]{10})\z')][string] $DeliveryCredentialScope,
    [switch] $FromSecondReplacement,
    [switch] $FromThirdReplacement,
    [switch] $FromFourthReplacement,
    [switch] $FromFifthReplacement,
    [switch] $FromSixthReplacement,
    [switch] $FromSeventhReplacement,
    [switch] $FromEighthReplacement,
    [switch] $FromNinthReplacement,
    [switch] $FromTenthReplacement,
    [switch] $FromEleventhReplacement,
    [switch] $FromTwelfthReplacement,
    [switch] $FromThirteenthReplacement,
    [switch] $FromFourteenthReplacement,
    [switch] $FromFifteenthReplacement,
    [switch] $FromSixteenthReplacement,
    [switch] $FromSeventeenthReplacement,
    [switch] $FromEighteenthReplacement,
    [switch] $Install
)

$ErrorActionPreference = 'Stop'
$writeRekey = $Install.IsPresent
. (Join-Path $PSScriptRoot 'Install-CallbackStationPhysicalWorkers.ps1') -LibraryOnly -DeliveryCredentialScope $DeliveryCredentialScope
. (Join-Path $PSScriptRoot 'Switch-CallbackStationPhysicalWorkerTenant.ps1')
$tenant,$queue,$binding = $TenantId,$QueueId,$BindingGeneration
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
$hex = '\A(?!0{64}\z)[a-f0-9]{64}\z'
$platformUID = '53183434-8527-418d-b7d5-0410d96e5c8b'
$platformImage = 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'
if (@(@($FromSecondReplacement,$FromThirdReplacement,$FromFourthReplacement,$FromFifthReplacement,$FromSixthReplacement,$FromSeventhReplacement,$FromEighthReplacement,$FromNinthReplacement,$FromTenthReplacement,$FromEleventhReplacement,$FromTwelfthReplacement,$FromThirteenthReplacement,$FromFourteenthReplacement,$FromFifteenthReplacement,$FromSixteenthReplacement,$FromSeventeenthReplacement,$FromEighteenthReplacement) |
    Where-Object IsPresent).Count -gt 1) {
    throw 'Select one exact Voice predecessor.'
}
$retiredTenants = @('f5bbc6f9-e004-477e-8953-0788632f00cc')
$olderRollouts = @()
$targetReplacement = ''
if ($FromSecondReplacement -or $FromThirdReplacement -or $FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += 'bbbf2e8f-fdf9-452b-9be5-f7c761376812'
    $olderRollouts += 'db7cb79948'
    $targetReplacement = '332dec13bf'
}
if ($FromThirdReplacement -or $FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += '8bf73100-da1c-4427-9864-1129c14bb619'
    $olderRollouts += '6e6a37e10f'
    $targetReplacement = '332dec13c0'
}
if ($FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += '67349c79-87c7-431d-bf04-d27844c603d7'
    $olderRollouts += '721e6e49ed'
    $targetReplacement = '332dec13d1'
}
if ($FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += 'f917bb00-4b49-41b2-9547-d00e0c2d394f'
    $olderRollouts += '16e727cce9'
    $targetReplacement = '332dec13e2'
    $diagnostic = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($diagnostic.replacement -cne $targetReplacement -or $diagnostic.subsequentReplacement -cne '332dec13f3' -or
        $diagnostic.protectedReplacement -cne '332dec13f4' -or
        ($FromEighthReplacement -and $diagnostic.preparedReplacement -cne '332dec13f5') -or
        ($FromNinthReplacement -and $diagnostic.tenthReplacement -cne '332dec13f6') -or
        ($FromTenthReplacement -and $diagnostic.eleventhReplacement -cne '332dec13f7') -or
        ($FromEleventhReplacement -and $diagnostic.twelfthReplacement -cne '332dec13f8') -or
        ($FromTwelfthReplacement -and $diagnostic.thirteenthReplacement -cne '332dec13f9') -or
        ($FromThirteenthReplacement -and $diagnostic.fourteenthReplacement -cne '332dec13fa') -or
        ($FromFourteenthReplacement -and $diagnostic.fifteenthReplacement -cne '332dec13fb') -or
        ($FromFifteenthReplacement -and $diagnostic.sixteenthReplacement -cne '332dec13fc') -or
        ($FromSixteenthReplacement -and $diagnostic.seventeenthReplacement -cne '332dec13fd') -or
        ($FromSeventeenthReplacement -and $diagnostic.eighteenthReplacement -cne '332dec13fe') -or
        ($FromEighteenthReplacement -and $diagnostic.nineteenthReplacement -cne '332dec13ff') -or
        $diagnostic.platform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z' -or
        $diagnostic.voice -cnotmatch '\Adocker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}\z' -or
        $diagnostic.browserSHA256 -cnotmatch $hex) { throw 'The exact approved installed diagnostic pins are absent.' }
    $platformImage = $diagnostic.platform
}
if ($FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += '0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd'
    $olderRollouts += 'b820dbc97d'
    $targetReplacement = $diagnostic.subsequentReplacement
    $candidateImage = $diagnostic.voice
}
if ($FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += 'a6506e23-9ce8-4842-aa44-740ebe9198f4'
    $olderRollouts += '74ba2d1951'
    $targetReplacement = $diagnostic.protectedReplacement
    . (Join-Path $PSScriptRoot 'CallbackStationProtectedSipConfig.ps1')
}
if ($FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += '65f559ed-c2f0-48bb-843a-def14bafee2f'
    $olderRollouts += 'c78f8c4670'
    $targetReplacement = $diagnostic.preparedReplacement
}
if ($FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += '3056064b-320d-45b2-a918-5678790372e4'
    $olderRollouts += '3fd2012090'
    $targetReplacement = $diagnostic.tenthReplacement
}
if ($FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += 'b35b6261-d985-46a3-986e-54db1912cbc8'
    $olderRollouts += '019c047e37'
    $targetReplacement = $diagnostic.eleventhReplacement
}
if ($FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += '02f4f2c2-e127-4db6-b809-b19752288857'
    $olderRollouts += 'bb4b378b30'
    $targetReplacement = $diagnostic.twelfthReplacement
    . (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += 'c8c8aeac-9827-4370-82ad-925944d740a8'
    $olderRollouts += '79b332fbed'
    $targetReplacement = $diagnostic.thirteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $retiredTenants += 'f381ea77-909e-4e73-a975-32107cfbbfa0'
    $olderRollouts += 'b64c3184d6'
    $targetReplacement = $diagnostic.fourteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    if ($FromFourteenthReplacement -and ($tenant -cne $diagnostic.fifteenthTenant -or $queue -cne $diagnostic.fifteenthQueue)) {
        throw 'The fifteenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += '2ea819eb-18aa-4b44-9167-0b0a26412452'
    $olderRollouts += '2a69a1267a'
    $targetReplacement = $diagnostic.fifteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    if ($FromFifteenthReplacement -and ($tenant -cne $diagnostic.sixteenthTenant -or $queue -cne $diagnostic.sixteenthQueue)) {
        throw 'The sixteenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += '7ce5d4e3-ef75-43ca-bb3d-4f1f38e6c791'
    $olderRollouts += '3fa2f13d1d'
    $targetReplacement = $diagnostic.sixteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    if ($FromSixteenthReplacement -and ($tenant -cne $diagnostic.seventeenthTenant -or $queue -cne $diagnostic.seventeenthQueue)) {
        throw 'The seventeenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += '2782439f-0041-47ea-9384-a5c9917efeb5'
    $olderRollouts += '6dda414333'
    $targetReplacement = $diagnostic.seventeenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    if ($FromSeventeenthReplacement -and ($tenant -cne $diagnostic.eighteenthTenant -or $queue -cne $diagnostic.eighteenthQueue)) {
        throw 'The eighteenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += 'a5842a37-8976-43c3-958a-863b1cfdba86'
    $olderRollouts += 'e4f6421250'
    $targetReplacement = $diagnostic.eighteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromEighteenthReplacement) {
    if ($tenant -cne $diagnostic.nineteenthTenant -or $queue -cne $diagnostic.nineteenthQueue) {
        throw 'The nineteenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += '7b6416af-d990-4052-a2c2-e1312a18bcad'
    $olderRollouts += '702bb1c732'
    $targetReplacement = $diagnostic.nineteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($tenant -cin $retiredTenants) {
    throw 'The physical worker rekey requires a fresh synthetic tenant.'
}

function Assert-RekeyTrustMount($Specs,[string] $Name,[string] $Path) {
    foreach ($spec in $Specs) {
        $volume = @($spec.volumes | Where-Object name -CEQ $Name)
        $mounts = @($spec.containers[0].volumeMounts | Where-Object mountPath -CEQ $Path)
        if ($volume.Count -ne 1 -or $volume[0].configMap.name -cne $Name -or $volume[0].configMap.optional -or
            $volume[0].configMap.items -or $mounts.Count -ne 1 -or $mounts[0].name -cne $Name -or
            !$mounts[0].readOnly -or $mounts[0].subPath -or $mounts[0].subPathExpr) {
            throw 'The Platform trust mount is outside its exact replacement scope.'
        }
    }
}

function Read-RekeyBootstrap($Platform,$Live) {
    $roots = Kube get configmap $BootstrapCredentialScope -o json | ConvertFrom-Json
    $path = '/callback-station-profile-tls'
    $lanes = [ordered]@{
        claim=@('station','callback-station-executor','STATION_ACTIVATION_CLAIM','STATION_ACTIVATION')
        witness=@('station','callback-station-witness','STATION_ACTIVATION_WITNESS','STATION_ACTIVATION')
        browser=@('browser','callback-browser-adapter','BROWSER_ACTIVATION','BROWSER_ACTIVATION')
    }
    if (!$roots.immutable -or $roots.metadata.uid -cnotmatch $uuid -or $roots.metadata.deletionTimestamp -or
        $roots.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $roots.metadata.labels.'projectpoutine.callback-tenant' -cne $tenant) {
        throw 'The Bootstrap client trust roots are outside their immutable replacement tenant scope.'
    }
    $ingressCa = Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}'
    $identities = [ordered]@{ roots=$roots.metadata.uid }
    $pins = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    foreach ($lane in $lanes.Keys) {
        $secret = "$BootstrapCredentialScope-$lane"
        $fields = (Kube get secret $secret -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.callback-tenant}|{.data.ca\.crt}|{.data.tls\.crt}|{.metadata.deletionTimestamp}') -split '\|',7
        $keys = Kube get secret $secret -o 'go-template={{range $k,$v := .data}}{{if $v}}{{$k}} {{end}}{{end}}'
        if ($fields.Count -ne 7 -or $fields[0] -cnotmatch $uuid -or $fields[6] -or ($fields[1..3] -join '|') -cne "true|v2|$tenant" -or
            !$ingressCa -or $fields[4] -cne $ingressCa -or ((($keys.Trim() -split ' ') | Sort-Object) -join '|') -cne 'ca.crt|tls.crt|tls.key') {
            throw "The Bootstrap $lane certificate is outside the exact immutable credential scope."
        }
        $group,$name,$setting,$profile = $lanes[$lane]
        $leaf = $null
        $issuer = $null
        $chain = [Security.Cryptography.X509Certificates.X509Chain]::new()
        try {
            $leaf = Read-Cert ([Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($fields[5])))
            $issuer = Read-Cert $roots.data."$group.crt"
            $dns = "$name.projectpoutine-v2.internal"
            $pin = Cert-SHA $leaf
            [void]$chain.ChainPolicy.ExtraStore.Add($issuer)
            $chain.ChainPolicy.VerificationFlags = 'AllowUnknownCertificateAuthority'
            $chain.ChainPolicy.RevocationMode = 'NoCheck'
            [void]$chain.ChainPolicy.ApplicationPolicy.Add([Security.Cryptography.Oid]::new('1.3.6.1.5.5.7.3.2'))
            if ($leaf.Subject -cne "CN=$dns" -or $leaf.GetNameInfo('DnsName',$false) -cne $dns -or !$chain.Build($leaf) -or
                $chain.ChainElements.Count -ne 2 -or $chain.ChainElements[1].Certificate.Thumbprint -cne $issuer.Thumbprint -or !$pins.Add($pin)) {
                throw "The Bootstrap $lane certificate failed its exact role and issuer check."
            }
            foreach ($actor in @($Platform,$Live)) {
                if ((Literal $actor "V2_CALLBACK_${setting}_LEAF_SHA256") -cne $pin -or
                    (Literal $actor "V2_CALLBACK_${profile}_CLIENT_CA") -cne "$path/$group.crt") {
                    throw "Platform disagrees with the replacement Bootstrap $lane trust."
                }
            }
            $identities[$lane] = "$($fields[0])|$pin"
        } finally {
            $chain.Dispose()
            if ($leaf) { $leaf.Dispose() }
            if ($issuer) { $issuer.Dispose() }
        }
    }
    $identities
}

function Get-RekeyRoute($VoiceTemplate) {
    $route = Kube get configmap voice-route-config -o json | ConvertFrom-Json
    $service = Kube get service voice-ingress -o json | ConvertFrom-Json
    if ($route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $route.data.generation -cne $binding -or
        $route.data.ingressAddress -cne $service.spec.clusterIP -or $route.data.mediaEnabled -cne 'true' -or
        $route.data.browserEnabled -cne 'true' -or $service.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $service.spec.type -cne 'ClusterIP' -or $service.spec.selector.'app.kubernetes.io/name' -cne 'platform-tenant' -or
        $service.spec.selector.'projectpoutine.version' -cne 'v2' -or @($service.spec.ports).Count -ne 1 -or
        $service.spec.ports[0].port -ne 9443 -or
        (Literal $VoiceTemplate.spec.containers[0] 'V2_CALLBACK_WORKER_INGRESS') -cne "$($service.spec.clusterIP):9443") {
        throw 'Voice ingress or the single replacement route changed.'
    }
    $publicCert = Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}'
    $server = Read-Cert ([Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($publicCert)))
    try {
        if ((Literal $VoiceTemplate.spec.containers[0] 'V2_CALLBACK_WORKER_SERVER_SHA256') -cne (Cert-SHA $server)) {
            throw 'The Voice worker ingress server certificate pin changed.'
        }
    } finally { $server.Dispose() }
    [ordered]@{ routeUID=$route.metadata.uid;routeVersion=$route.metadata.resourceVersion;
        serviceUID=$service.metadata.uid;serviceVersion=$service.metadata.resourceVersion;serverPin=(Literal $VoiceTemplate.spec.containers[0] 'V2_CALLBACK_WORKER_SERVER_SHA256') }
}

function Assert-RekeyPlatformCredentialRefs($Actor) {
    $bootstrapNames = @('ENROLLMENT','BROWSER_BINDING','BROWSER_ACTIVATION','STATION_ACTIVATION_CLAIM','STATION_ACTIVATION_WITNESS')
    $deliveryNames = @('RECIPIENT_ACTIVATION_CHECKPOINT','RECIPIENT_ACTIVATION_ELIGIBILITY','RECIPIENT_ACTIVATION_CUSTODY_WITNESS',
        'RECIPIENT_ACTIVATION_PHYSICAL_TRANSFER','PHYSICAL_DELIVERY_BRIDGE','PHYSICAL_DELIVERY_NATIVE','PHYSICAL_DELIVERY_STATION',
        'PHYSICAL_DELIVERY_RECIPIENT','PHYSICAL_DELIVERY_PROJECT','PHYSICAL_PARK','CONNECTED_ACTIVATION_BROKER','PHYSICAL_END_WORKER',
        'PHYSICAL_TERMINAL_REPORT','PHYSICAL_TERMINAL_WRAP')
    foreach ($lane in ($bootstrapNames + $deliveryNames)) {
        $name = "V2_CALLBACK_${lane}_DB"
        $scopeName = if ($lane -cin $bootstrapNames) { $BootstrapCredentialScope } else { $DeliveryCredentialScope }
        $envEntry = @($Actor.env | Where-Object name -CEQ $name)
        $ref = $envEntry[0].valueFrom.secretKeyRef
        if ($envEntry.Count -ne 1 -or $envEntry[0].value -or $ref.name -cne $scopeName -or $ref.key -cne $name -or $ref.optional) {
            throw "Platform credential $name is outside the replacement scope."
        }
    }
}

function Get-RekeyPlatform([string] $NativePin) {
    $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    $template = $platform.spec.template.spec
    $actor = $template.containers[0]
    if ($platform.metadata.uid -cne $platformUID -or $platform.metadata.namespace -cne $namespace -or
        $platform.metadata.deletionTimestamp -or $platform.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $platform.spec.replicas -ne 1 -or @($template.containers).Count -ne 1 -or $actor.envFrom -or $actor.image -cne $platformImage) {
        throw 'The installed Platform lost its exact replacement identity.'
    }
    $pod = Get-ControlledPod $platform 'platform-tenant' $actor.name $platformImage
    if ($targetReplacement -and ($platform.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne $targetReplacement -or
        $pod.metadata.annotations.'projectpoutine.station-replacement' -cne $targetReplacement)) {
        throw 'Platform does not have the exact replacement scope.'
    }
    $liveActor = $pod.spec.containers[0]
    Assert-RekeyTrustMount @($template,$pod.spec) $BootstrapCredentialScope '/callback-station-profile-tls'
    Assert-RekeyTrustMount @($template,$pod.spec) $DeliveryCredentialScope '/callback-station-delivery-tls'
    $runtime = Literal $actor 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME'
    if ($runtime -cnotmatch $uuid) { throw 'Platform lacks the installed native runtime.' }
    foreach ($item in @($actor,$liveActor)) {
        Assert-RekeyPlatformCredentialRefs $item
        if ((Literal $item 'V2_CALLBACK_ENROLLMENT_TENANT') -cne $tenant -or
            (Literal $item 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME') -cne $runtime -or
            (Literal $item 'V2_CALLBACK_PHYSICAL_TERMINAL_NATIVE_KEY') -cne $NativePin) {
            throw 'The activated Platform tenant, runtime, or native terminal key differs from the replacement scope.'
        }
        foreach ($profile in @('ENROLLMENT','BROWSER_BINDING','BROWSER_ACTIVATION','STATION_ACTIVATION','RECIPIENT_ACTIVATION',
                'PHYSICAL_DELIVERY','PHYSICAL_PARK','CONNECTED_ACTIVATION','PHYSICAL_END','PHYSICAL_TERMINAL','PHYSICAL_OWNER')) {
            if ((Literal $item "V2_CALLBACK_${profile}_PROFILE") -cne 'installed-local') { throw "Platform $profile is outside installed-local." }
        }
        foreach ($lane in @('DELIVERY','PARK','END','TERMINAL')) {
            if ((Literal $item "V2_CALLBACK_PHYSICAL_${lane}_TENANT") -cne $tenant -or
                (Literal $item "V2_CALLBACK_PHYSICAL_${lane}_RUNTIME") -cne $runtime) { throw "Platform $lane scope changed." }
        }
    }
    $bootstrap = Read-RekeyBootstrap $actor $liveActor
    $delivery = Read-Trust $actor $liveActor
    $tlsPins = @(($bootstrap.Values | Select-Object -Skip 1) + ($delivery.Values | Select-Object -Skip 1) | ForEach-Object { ($_ -split '\|')[1] })
    if ($tlsPins.Count -ne 17 -or @($tlsPins | Sort-Object -Unique).Count -ne 17) { throw 'The replacement actor certificates are not distinct across Bootstrap and Delivery.' }
    [ordered]@{ uid=$platformUID;generation=$platform.metadata.generation;pod=$pod.metadata.uid;template=(Get-CallbackStationPhysicalRekeySHA256 $platform.spec.template);
        runtime=$runtime;bootstrap=$bootstrap;delivery=$delivery }
}

function Invoke-RekeyCAS($Operations,[switch] $DryRun) {
    $file = [IO.Path]::GetTempFileName()
    try {
        [IO.File]::WriteAllText($file,(ConvertTo-CallbackStationPhysicalRekeyJson @($Operations)))
        $mode = @()
        if ($DryRun) { $mode = @('--dry-run=server') }
        Kube patch deployment/voice-switch --type=json --patch-file $file -o json @mode | ConvertFrom-Json
    } finally { Remove-Item -LiteralPath $file }
}

function Get-RekeyNative($Pod) {
    $pin = Kube exec $Pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/voicewatch station-recipient-admission-public-key
    $binary = Kube exec $Pod.metadata.name -c voice-switch '--' sha256sum /opt/freeswitch/bin/voicewatch
    if ($pin -cnotmatch $hex -or $binary -cnotmatch '^59510110b2733ccffb42c2927695b9657bef55d7b8469785fc06150aa6847072\s+/opt/freeswitch/bin/voicewatch$') {
        throw 'The installed native key or packaged binary did not match the exact physical candidate.'
    }
    $pin
}

function Confirm-RekeyStorage($Records) {
    $state = [ordered]@{ 'voice-observations'=(Assert-BoundClaim 'voice-observations' '') }
    foreach ($record in $Records) {
        $state[$record.previousName] = Assert-BoundClaim $record.previousName ''
        foreach ($previousRollout in $olderRollouts) {
            $initialName = $record.previousName -creplace '[a-f0-9]{10}$',$previousRollout
            $state[$initialName] = Assert-BoundClaim $initialName ''
        }
    }
    $expected = 1 + 7 * (1 + $olderRollouts.Count)
    $locations = @($state.Values | ForEach-Object { $_ -split '\|' })
    if ($state.Count -ne $expected -or @($locations | Sort-Object -Unique).Count -ne 2 * $expected) {
        throw 'The original observation and physical spools are not disjoint.'
    }
    $state
}

function Read-ProtectedSipPlan([string] $PlanScope = $Scope) {
    New-CallbackStationProtectedSipConfigMap -Baseline (Kube get configmap voice-switch -o json | ConvertFrom-Json) -Scope $PlanScope
}

function New-ProtectedSipMap($InputRecord,$Plan) {
    $manifest = $Plan.Manifest
    $manifest.metadata.labels['projectpoutine.callback-tenant'] = $tenant
    $manifest.metadata.labels['projectpoutine.callback-purpose'] = $InputRecord.purpose
    $uid = (Json $manifest) | & $kubectl @kubeScope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch $uuid) {
        throw 'The immutable protected Station SIP ConfigMap acknowledgement is missing.'
    }
    @{kind='ConfigMap';name=$InputRecord.name;uid=$uid;purpose=$InputRecord.purpose}
}

function Assert-ProtectedSipMap($Record,$Plan) {
    Assert-ScopedInput $Record
    $candidate = Kube get configmap $Record.name -o json | ConvertFrom-Json
    if ($candidate.metadata.uid -cne $Record.uid) { throw 'The immutable protected Station SIP ConfigMap UID changed.' }
    Assert-CallbackStationProtectedSipConfigMap -Candidate $candidate -Plan $Plan
}

function Assert-PredecessorSipMap($Plan) {
    $prior = Kube get configmap $Plan.Manifest.metadata.name -o json | ConvertFrom-Json
    $priorUID = if ($FromEighteenthReplacement) { '5b7cdbe4-0a17-468a-871f-c725feb4b6bf' }
        elseif ($FromSeventeenthReplacement) { '0d2283a9-bf83-4686-9afb-83dc8c6b8565' }
        elseif ($FromSixteenthReplacement) { '8249a524-12df-477f-a9d7-499e2ca23285' }
        elseif ($FromFifteenthReplacement) { 'affea06b-964f-4297-8a40-e43b6cc3a5b0' }
        elseif ($FromFourteenthReplacement) { '60ef1eef-1e5f-4bd6-8971-aa3b2dcba405' }
        elseif ($FromThirteenthReplacement) { '3f027488-5deb-4454-b103-f9c8fb93b7df' }
        elseif ($FromTwelfthReplacement) { '791c7055-5df4-4362-9008-b61f352f05e3' }
        elseif ($FromEleventhReplacement) { '0f6e6ee8-4c33-4259-845b-c2a97819eae7' }
        elseif ($FromTenthReplacement) { '3063fc85-5d45-48ef-a149-ce52dc328112' }
        elseif ($FromNinthReplacement) { '42420d66-03f1-4970-9f98-a10d28f3e7cb' } else { 'fa5f84c6-bc28-40d9-8f2e-1e17d48f23ed' }
    $priorTenant = if ($FromEighteenthReplacement) { '7b6416af-d990-4052-a2c2-e1312a18bcad' }
        elseif ($FromSeventeenthReplacement) { 'a5842a37-8976-43c3-958a-863b1cfdba86' }
        elseif ($FromSixteenthReplacement) { '2782439f-0041-47ea-9384-a5c9917efeb5' }
        elseif ($FromFifteenthReplacement) { '7ce5d4e3-ef75-43ca-bb3d-4f1f38e6c791' }
        elseif ($FromFourteenthReplacement) { '2ea819eb-18aa-4b44-9167-0b0a26412452' }
        elseif ($FromThirteenthReplacement) { 'f381ea77-909e-4e73-a975-32107cfbbfa0' }
        elseif ($FromTwelfthReplacement) { 'c8c8aeac-9827-4370-82ad-925944d740a8' }
        elseif ($FromEleventhReplacement) { '02f4f2c2-e127-4db6-b809-b19752288857' }
        elseif ($FromTenthReplacement) { 'b35b6261-d985-46a3-986e-54db1912cbc8' }
        elseif ($FromNinthReplacement) { '3056064b-320d-45b2-a918-5678790372e4' } else { '65f559ed-c2f0-48bb-843a-def14bafee2f' }
    if ($prior.metadata.uid -cne $priorUID -or
        $prior.metadata.labels.'projectpoutine.callback-tenant' -cne $priorTenant -or
        $prior.metadata.labels.'projectpoutine.callback-purpose' -cne 'protected-station-sip') {
        throw 'The exact prior protected SIP ConfigMap changed.'
    }
    Assert-CallbackStationProtectedSipConfigMap -Candidate $prior -Plan $Plan
}

function Assert-ProtectedSipNetwork($Pod) {
    $services = (Kube get service -o json | ConvertFrom-Json).items
    foreach ($service in $services) {
        if (!$service.spec.selector) { continue }
        $keys = @($service.spec.selector.PSObject.Properties | Where-Object { $_ })
        if ($keys.Count -and @($keys | Where-Object { $Pod.metadata.labels.($_.Name) -cne $_.Value }).Count -eq 0) {
            throw 'A Kubernetes Service selects the protected local SIP switch.'
        }
    }
    $deny = Kube get networkpolicy voice-switch -o json | ConvertFrom-Json
    if ($deny.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $deny.spec.podSelector.matchLabels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        $deny.spec.podSelector.matchLabels.'projectpoutine.version' -cne 'v2' -or
        $deny.spec.policyTypes -notcontains 'Ingress' -or $deny.spec.policyTypes -notcontains 'Egress' -or
        $deny.spec.ingress -or $deny.spec.egress -or $Pod.spec.hostNetwork -or
        @($Pod.spec.containers.ports | Where-Object { $_.hostPort }).Count) {
        throw 'The protected local SIP switch network isolation changed.'
    }
}

function Assert-ProtectedSipRuntime($Pod,$Plan) {
    Assert-ProtectedSipNetwork $Pod
    $mount = @($Pod.spec.containers[0].volumeMounts | Where-Object mountPath -CEQ '/voice-config')
    $volume = @($Pod.spec.volumes | Where-Object name -CEQ 'config')
    if ($mount.Count -ne 1 -or $mount[0].name -cne 'config' -or !$mount[0].readOnly -or $mount[0].subPath -or $mount[0].subPathExpr -or
        $volume.Count -ne 1 -or $volume[0].configMap.name -cne $Plan.Manifest.metadata.name -or $volume[0].configMap.optional -or $volume[0].configMap.items -or
        (Kube exec $Pod.metadata.name -c voice-switch '--' sha256sum /voice-config/freeswitch.xml) -cnotmatch "^$($Plan.SHA256)\s+/voice-config/freeswitch.xml$") {
        throw 'The Ready Voice switch does not mount the exact protected SIP XML.'
    }
    $program = @'
set -eu
live=$(/opt/freeswitch/bin/fs_cli -n -x 'sofia status' voice-switch)
printf '%s\n' "$live" | grep -Eq 'voice-callback-station[[:space:]].*127\.0\.0\.1:5074.*RUNNING'
printf '%s\n' "$live" | grep -Eq 'voice-callback-guard[[:space:]].*127\.0\.0\.1:5072.*RUNNING'
awk '$2 ~ /:(13D0|13D2)$/ { n[$2]++; if ($2 !~ /^0100007F:/) bad=1 } END {
  exit (bad || n["0100007F:13D0"]!=1 || n["0100007F:13D2"]!=1)
}' /proc/net/udp
for table in /proc/net/tcp /proc/net/tcp6 /proc/net/udp6; do
    if [ -r "$table" ]; then awk '$2 ~ /:(13D0|13D2)$/ { bad=1 } END { exit bad }' "$table"; fi
done
'@
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($program.Replace([string][char]13,'')))
    Kube exec $Pod.metadata.name -c voice-switch '--' /bin/bash -ec "source <(printf %s $encoded | base64 -d)" | Out-Null
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get node $node -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 Kubernetes cluster.'
}

$before = Get-Target
$old = $before.spec.template
$actorNames = $old.spec.containers.name -join '|'
$oldPod = Get-ControlledPod $before 'voice-switch' $actorNames $candidateImage
$owner = @($oldPod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
$replica = Kube get replicaset $owner[0].name -o json | ConvertFrom-Json
$plan = New-CallbackStationPhysicalWorkerRekey -Deployment $before -VoicePod $oldPod -ReplicaSet $replica `
    -BootstrapCredentialScope $BootstrapCredentialScope -DeliveryCredentialScope $DeliveryCredentialScope `
    -FromSecondReplacement:$FromSecondReplacement -FromThirdReplacement:$FromThirdReplacement `
    -FromFourthReplacement:$FromFourthReplacement -FromFifthReplacement:$FromFifthReplacement -FromSixthReplacement:$FromSixthReplacement `
    -FromSeventhReplacement:$FromSeventhReplacement -FromEighthReplacement:$FromEighthReplacement -FromNinthReplacement:$FromNinthReplacement -FromTenthReplacement:$FromTenthReplacement -FromEleventhReplacement:$FromEleventhReplacement -FromTwelfthReplacement:$FromTwelfthReplacement -FromThirteenthReplacement:$FromThirteenthReplacement -FromFourteenthReplacement:$FromFourteenthReplacement -FromFifteenthReplacement:$FromFifteenthReplacement -FromSixteenthReplacement:$FromSixteenthReplacement -FromSeventeenthReplacement:$FromSeventeenthReplacement -FromEighteenthReplacement:$FromEighteenthReplacement
$sipPlan = $null
$sipRecord = $null
$priorSipPlan = $null
if ($FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $sipPlan = Read-ProtectedSipPlan
    Assert-ProtectedSipNetwork $oldPod
    $sipInput = @($plan.RequiredInputs | Where-Object purpose -CEQ 'protected-station-sip')
    if ($sipInput.Count -ne 1 -or $sipInput[0].name -cne $sipPlan.Manifest.metadata.name -or
        (Kube get configmap $sipInput[0].name --ignore-not-found -o name)) {
        throw 'The protected Station SIP ConfigMap is outside its fresh immutable scope.'
    }
}
if ($FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
    $priorSipPlan = Read-ProtectedSipPlan $plan.OriginalScope
    if ($sipInput[0].previousName -cne $priorSipPlan.Manifest.metadata.name -or
        $sipPlan.SHA256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -or
        $priorSipPlan.SHA256 -cne $sipPlan.SHA256) {
        throw 'The next protected SIP rollout must retain the exact proved XML.'
    }
    Assert-PredecessorSipMap $priorSipPlan
    Assert-ProtectedSipRuntime $oldPod $priorSipPlan
}
$route = Get-RekeyRoute $old
$nativePin = Get-RekeyNative $oldPod
$platformState = Get-RekeyPlatform $nativePin
$storageClass = Kube get storageclass local-path -o json | ConvertFrom-Json
if ($storageClass.provisioner -cne 'rancher.io/local-path' -or $storageClass.volumeBindingMode -cne 'WaitForFirstConsumer' -or
    $storageClass.reclaimPolicy -cne 'Delete') { throw 'The V2 local-path storage does not match the physical rollout.' }
$claimInputs = @($plan.RequiredInputs | Where-Object kind -CEQ 'PersistentVolumeClaim')
$preserved = Confirm-RekeyStorage $claimInputs
Assert-ScopedObjectsAbsent
Assert-Idle $oldPod

function Assert-RekeyBaseline($Pod) {
    if ((Kube get pod $Pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $Pod.metadata.uid -or
        !(Same $route (Get-RekeyRoute $old)) -or
        !(Same $preserved (Confirm-RekeyStorage $claimInputs)) -or !(Same $platformState (Get-RekeyPlatform $nativePin)) -or
        (Get-RekeyNative $Pod) -cne $nativePin) { throw 'Voice, Platform, the native key, route, or original storage changed during the rekey.' }
    Assert-Idle $Pod
    if ($sipPlan) {
        if ((Read-ProtectedSipPlan).SHA256 -cne $sipPlan.SHA256) { throw 'The protected SIP baseline changed during the rekey.' }
        Assert-ProtectedSipNetwork $Pod
        if ($priorSipPlan) { Assert-PredecessorSipMap $priorSipPlan }
        if ($sipRecord) { Assert-ProtectedSipMap $sipRecord $sipPlan }
    }
}

if (!$writeRekey) {
    if (!(Same (Get-Target).spec.template $old) -or
        (Kube get pod $oldPod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $oldPod.metadata.uid -or
        !(Same $route (Get-RekeyRoute $old)) -or
        (Kube get pod -l 'app.kubernetes.io/name=platform-tenant' -o 'jsonpath={.items[*].metadata.uid}') -cne $platformState.pod) {
        throw 'The Voice or synthetic route changed during read-only qualification.'
    }
    $preview = [ordered]@{ action='preview';tenant=$tenant;queue=$queue;binding=$binding;scope=$plan.Scope;previousScope=$plan.OriginalScope;
        voicePod=$oldPod.metadata.uid;platformPod=$platformState.pod;templateSHA256=$plan.ReplacementTemplateSHA256;
        image=$plan.ReplacementImage;scopedInputs=$plan.RequiredInputs }
    if ($sipPlan) {
        $preview.protectedSipConfigMap = $sipPlan.Manifest.metadata.name
        $preview.protectedSipSHA256 = $sipPlan.SHA256
        if ($priorSipPlan) { $preview.priorProtectedSipConfigMap = $priorSipPlan.Manifest.metadata.name }
    }
    $preview | ConvertTo-Json -Depth 8
    return
}

$created = [Collections.Generic.List[object]]::new()
$admitted = $null
$rolloutRequested = $false
try {
    if ($sipPlan) {
        $sipRecord = New-ProtectedSipMap $sipInput[0] $sipPlan
        $created.Add($sipRecord)
        Assert-ProtectedSipMap $sipRecord $sipPlan
    }
    foreach ($record in $claimInputs) {
        $created.Add((New-Scoped $record.kind $record.name $record.purpose @{spec=@{storageClassName='local-path';
            accessModes=@('ReadWriteOnce');volumeMode='Filesystem';resources=@{requests=@{storage='16Mi'}}}}))
    }
    $created.Add((New-Scoped 'ConfigMap' $pinMap 'terminal-native-pin' @{immutable=$true;data=@{'public-key'=$nativePin}}))
    $sources = @{}
    $uniqueIDs = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    foreach ($lane in @('native','station','recipient','project')) {
        do { $id = [Guid]::NewGuid().ToString() } until ($uniqueIDs.Add($id))
        $sources[$lane] = $id
    }
    $seed = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        $rng.GetBytes($seed)
        $sources['connected-public-key'] = Get-ConnectedPublicKey $seed
        $seedHex = ([BitConverter]::ToString($seed)).Replace('-','').ToLowerInvariant()
        $created.Add((New-Scoped 'Secret' $signer 'connected-signer' @{immutable=$true;type='Opaque';stringData=@{seed=$seedHex}}))
    } finally {
        $seedHex = $null
        [Array]::Clear($seed,0,$seed.Length)
        $rng.Dispose()
    }
    $created.Add((New-Scoped 'ConfigMap' $pickupMap 'pickup-source-ids' @{immutable=$true;data=$sources}))
    foreach ($record in $created) { Assert-ScopedInput $record }
    Assert-RekeyBaseline $oldPod
    $current = Get-Target
    $plan = New-CallbackStationPhysicalWorkerRekey -Deployment $current -VoicePod $oldPod -ReplicaSet $replica `
        -BootstrapCredentialScope $BootstrapCredentialScope -DeliveryCredentialScope $DeliveryCredentialScope `
        -FromSecondReplacement:$FromSecondReplacement -FromThirdReplacement:$FromThirdReplacement `
        -FromFourthReplacement:$FromFourthReplacement -FromFifthReplacement:$FromFifthReplacement -FromSixthReplacement:$FromSixthReplacement `
        -FromSeventhReplacement:$FromSeventhReplacement -FromEighthReplacement:$FromEighthReplacement -FromNinthReplacement:$FromNinthReplacement -FromTenthReplacement:$FromTenthReplacement -FromEleventhReplacement:$FromEleventhReplacement -FromTwelfthReplacement:$FromTwelfthReplacement -FromThirteenthReplacement:$FromThirteenthReplacement -FromFourteenthReplacement:$FromFourteenthReplacement -FromFifteenthReplacement:$FromFifteenthReplacement -FromSixteenthReplacement:$FromSixteenthReplacement -FromSeventeenthReplacement:$FromSeventeenthReplacement -FromEighteenthReplacement:$FromEighteenthReplacement
    $admitted = Invoke-RekeyCAS $plan.Patch -DryRun
    if (!(Same $admitted.spec.template $plan.ReplacementTemplate)) { throw 'Admission changed the exact rendered Voice rekey template.' }
    if ($sipPlan) { Assert-ProtectedSipMap $sipRecord $sipPlan }
    if ($priorSipPlan) { Assert-PredecessorSipMap $priorSipPlan }
    $rolloutRequested = $true
    $applied = Invoke-RekeyCAS $plan.Patch
    if (!(Same $applied.spec.template $admitted.spec.template)) { throw 'The applied Voice rekey differs from exact admission.' }
    Kube rollout status deployment/voice-switch --timeout=110s | Out-Null
    $deployed = Get-Target
    $live = Get-ControlledPod $deployed 'voice-switch' $actorNames $plan.ReplacementImage
    Assert-VoiceInit $live $plan.ReplacementTemplate $plan.ReplacementImage
    if (!(Same $deployed.spec.template $admitted.spec.template) -or $live.metadata.uid -ceq $oldPod.metadata.uid -or
        $live.metadata.annotations.$rolloutLabel -cne $plan.Scope) { throw 'The expected rekey Pod did not become Ready.' }
    foreach ($field in @('containers','initContainers','volumes','securityContext')) {
        if (!(Same $live.spec.$field $admitted.spec.template.spec.$field)) { throw "The rekey Pod changed exact $field." }
    }
    if (($FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
        (Kube exec $live.metadata.name -c station-browser-adapter '--' sha256sum /opt/freeswitch/bin/browsermedia) `
        -cnotmatch "^$($diagnostic.browserSHA256)\s+/opt/freeswitch/bin/browsermedia$") {
        throw 'The diagnostic Browser executable did not match its exact pin.'
    }
    if ($sipPlan) { Assert-ProtectedSipRuntime $live $sipPlan }
    $locations = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    foreach ($entry in $preserved.Values) { foreach ($part in ($entry -split '\|')) { [void]$locations.Add($part) } }
    foreach ($record in $created) {
        Assert-ScopedInput $record
        if ($record.kind -ceq 'PersistentVolumeClaim') {
            foreach ($part in ((Assert-BoundClaim $record.name $record.uid) -split '\|')) {
                if (!$locations.Add($part)) { throw 'A replacement physical claim shares original storage or another replacement volume.' }
            }
        }
    }
    $published = (Kube get configmap $pickupMap -o json | ConvertFrom-Json).data
    if (@($published.PSObject.Properties).Count -ne $sources.Count -or
        @($sources.Keys | Where-Object { $published.$_ -cne $sources[$_] }).Count -or
        (Kube get configmap $pinMap -o 'jsonpath={.data.public-key}') -cne $nativePin) {
        throw 'The live Pickup source IDs, Connected public key, or native anchor changed.'
    }
    Assert-RekeyBaseline $live
    $result = [ordered]@{action='installed-standby-rekey';tenant=$tenant;queue=$queue;binding=$binding;scope=$plan.Scope;
        voicePod=$live.metadata.uid;platformPod=$platformState.pod;templateSHA256=$plan.ReplacementTemplateSHA256;
        image=$plan.ReplacementImage}
    if ($sipPlan) {
        $result.protectedSipConfigMap = $sipRecord.name
        $result.protectedSipConfigMapUID = $sipRecord.uid
        $result.protectedSipSHA256 = $sipPlan.SHA256
        if ($priorSipPlan) { $result.priorProtectedSipConfigMap = $priorSipPlan.Manifest.metadata.name }
    }
    $result | ConvertTo-Json
} catch {
    $failure = $_
    $target = Get-Target
    if (!(Same $target.spec.template $old)) {
        if (!$rolloutRequested -or !$admitted -or !(Same $target.spec.template $admitted.spec.template)) {
            throw "Rekey failed and the Voice template left the owned CAS scope. Replacement resources were retained. $($failure.Exception.Message)"
        }
        $running = @((Kube get pod -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items |
            Where-Object { @($_.status.containerStatuses | Where-Object { $_.name -ceq 'voice-switch' -and $_.state.running }).Count })
        if ($running.Count -gt 1) { throw 'More than one Voice switch is running. Replacement resources were retained.' }
        if ($running.Count -eq 1) { Assert-Idle $running[0] } else { Assert-IdleAuthority }
        if ($sipPlan -and (Read-ProtectedSipPlan).SHA256 -cne $sipPlan.SHA256) { throw 'The stock SIP configuration changed. Replacement resources were retained.' }
        if ($priorSipPlan) { Assert-PredecessorSipMap $priorSipPlan }
        $null = Set-Template $target $admitted.spec.template $old
    }
    if ($rolloutRequested) {
        Kube rollout status deployment/voice-switch --timeout=110s | Out-Null
        $target = Get-Target
        if (!(Same $target.spec.template $old)) { throw 'The original Voice template did not restore. Replacement resources were retained.' }
        $restored = Get-ControlledPod $target 'voice-switch' $actorNames $candidateImage
        Assert-VoiceInit $restored $old $candidateImage
        Assert-Idle $restored
        if ($priorSipPlan) { Assert-ProtectedSipRuntime $restored $priorSipPlan }
        if (!(Same $preserved (Confirm-RekeyStorage $claimInputs))) { throw 'Original Voice storage changed. Replacement resources were retained.' }
    }
    for ($i=$created.Count-1; $i -ge 0; $i--) { Remove-Scoped $created[$i] }
    if ($sipPlan -and (Kube get configmap $sipInput[0].name --ignore-not-found -o name)) { throw 'Protected SIP cleanup left a scoped resource.' }
    Assert-ScopedObjectsAbsent
    throw $failure
}
