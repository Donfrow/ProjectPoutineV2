# Render the approved source-only rekey. The caller owns fresh resource readback
# and an independent installed idle check before it applies the returned CAS.
. (Join-Path $PSScriptRoot 'CallbackStationPhysicalWorkerLayout.ps1')

function ConvertTo-CallbackStationPhysicalRekeyJson($Value) {
    ConvertTo-Json -InputObject $Value -Depth 60 -Compress
}

function Get-CallbackStationPhysicalRekeySHA256($Template) {
    $body = [Text.Encoding]::UTF8.GetBytes((ConvertTo-CallbackStationPhysicalRekeyJson $Template))
    $sha = [Security.Cryptography.SHA256]::Create()
    try { ([BitConverter]::ToString($sha.ComputeHash($body))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose() }
}

function New-CallbackStationPhysicalWorkerRekey {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)] $Deployment,
        [Parameter(Mandatory)] $VoicePod,
        [Parameter(Mandatory)] $ReplicaSet,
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
        [switch] $FromEighteenthReplacement
    )

    $oldBootstrap = 'callback-station-bootstrap-7cd303931b'
    $oldDelivery = 'callback-station-delivery-db7cb79948'
    $oldScope = 'db7cb79948'
    $newScope = $DeliveryCredentialScope.Substring($DeliveryCredentialScope.Length - 10)
    $namespace = 'projectpoutine-v2'
    $image = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481'
    $replacementImage = $image
    $deploymentUID = '4a0a8333-d8c8-4ca5-8475-36fb6679e559'
    # The approved route handoff restarted Voice. The retained original ReplicaSet
    # proves its replacement template changed only the kubectl restart timestamp.
    $templatePins = @(
        '6443625488bff5372be6daa200a1ea783bed535093f9fb19d5fee1f1eb419367',
        '0aa7e90e0ac0c969b4dc30ea22f58d900bb41fc01efe073fbefb3b261044d72f'
    )
    if (@(@($FromSecondReplacement,$FromThirdReplacement,$FromFourthReplacement,$FromFifthReplacement,$FromSixthReplacement,$FromSeventhReplacement,$FromEighthReplacement,$FromNinthReplacement,$FromTenthReplacement,$FromEleventhReplacement,$FromTwelfthReplacement,$FromThirteenthReplacement,$FromFourteenthReplacement,$FromFifteenthReplacement,$FromSixteenthReplacement,$FromSeventeenthReplacement,$FromEighteenthReplacement) |
        Where-Object IsPresent).Count -gt 1) {
        throw 'Select one exact Voice predecessor.'
    }
    if ($FromSecondReplacement) {
        $oldBootstrap = 'callback-station-bootstrap-f0a684de4f'
        $oldDelivery = 'callback-station-delivery-6e6a37e10f'
        $oldScope = '6e6a37e10f'
        $templatePins = @('0ea883ba0d663f4f9ab2f6069cf099216d93146eef4ed6609db426e60a2e0bb6')
    } elseif ($FromThirdReplacement) {
        $oldBootstrap = 'callback-station-bootstrap-d27c9f8792'
        $oldDelivery = 'callback-station-delivery-721e6e49ed'
        $oldScope = '721e6e49ed'
        $templatePins = @('be09b2f82fa146dd48b56cab5a93a6aa015d6e082d4746fd01699bdf2a9cc14e')
    } elseif ($FromFourthReplacement) {
        $oldBootstrap = 'callback-station-bootstrap-d73b140d4a'
        $oldDelivery = 'callback-station-delivery-16e727cce9'
        $oldScope = '16e727cce9'
        $templatePins = @('313baef613f91c454a383cc52d7716cbd0bfd98ae6fb2c602a0c10451c59c240')
    } elseif ($FromFifthReplacement) {
        $oldBootstrap = 'callback-station-bootstrap-9668ef2267'
        $oldDelivery = 'callback-station-delivery-b820dbc97d'
        $oldScope = 'b820dbc97d'
        $templatePins = @('71b4f9fb7150ec1b5248dbdfc5eb112a3851dd522b5b2eb2fc4bda3954423e72')
        $diagnostic = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($diagnostic.replacement -cne '332dec13e2' -or $diagnostic.voice -cnotmatch '\Adocker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}\z' -or $diagnostic.voice -ceq $image) {
            throw 'The exact approved diagnostic Voice pin is absent.'
        }
        $replacementImage = $diagnostic.voice
    } elseif ($FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
        if ($FromEighteenthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-cde20282d4'
            $oldDelivery = 'callback-station-delivery-393b4e8f33'
            $oldScope = '393b4e8f33'
            $templatePins = @('3c4c97405dbd9a9fac8887a24a12b8460a3634c921a68fb8fa8e9d915b0097ec')
        } elseif ($FromSeventeenthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-bbce831df4'
            $oldDelivery = 'callback-station-delivery-702bb1c732'
            $oldScope = '702bb1c732'
            $templatePins = @('69f4c6d56720568bf30aa1df5899ecd77d18a2506b109159cbb1ba4a600af7b3')
        } elseif ($FromSixteenthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-0c8ebfcf75'
            $oldDelivery = 'callback-station-delivery-e4f6421250'
            $oldScope = 'e4f6421250'
            $templatePins = @('629b7dab157d8312ef0aee6a7d7d15f74e0c6f4cac554dced32b1e7aa554a9de')
        } elseif ($FromFifteenthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-30cb1d07aa'
            $oldDelivery = 'callback-station-delivery-6dda414333'
            $oldScope = '6dda414333'
            $templatePins = @('ca4c6775b33645f3339b7bf298b7f7ccd5c1e2b77f3cb8a427718ebb9896f3b8')
        } elseif ($FromFourteenthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-a1ba07d601'
            $oldDelivery = 'callback-station-delivery-3fa2f13d1d'
            $oldScope = '3fa2f13d1d'
            $templatePins = @('cf79d8185a1cd8ba27bed8758b553b81071b8a5447578e627782c50b9426441e')
        } elseif ($FromThirteenthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-f80cb51acd'
            $oldDelivery = 'callback-station-delivery-2a69a1267a'
            $oldScope = '2a69a1267a'
            $templatePins = @('a4b84d0b4ea0159358a292dcb43202930d818fd1f63426c850ce931b971248b2')
        } elseif ($FromTwelfthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-d66a1a0380'
            $oldDelivery = 'callback-station-delivery-b64c3184d6'
            $oldScope = 'b64c3184d6'
            $templatePins = @('95a8fa97097dc16a81c0e0920f17672214352994b141803743a38c707fe7ce31')
        } elseif ($FromEleventhReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-6840d593e2'
            $oldDelivery = 'callback-station-delivery-79b332fbed'
            $oldScope = '79b332fbed'
            $templatePins = @('c881b7ba2a622eab4442fa1982a28c9516676c2435222eee9003352c3578f9fa')
        } elseif ($FromTenthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-7d3ef0a45a'
            $oldDelivery = 'callback-station-delivery-bb4b378b30'
            $oldScope = 'bb4b378b30'
            $templatePins = @('acdf108cfba9c21dacd7bee3a97d0f2d5eddb414fb5996510d2ead2d862ea95c')
        } elseif ($FromNinthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-38b1de2eaf'
            $oldDelivery = 'callback-station-delivery-019c047e37'
            $oldScope = '019c047e37'
            $templatePins = @('c5bd022fcc577460c84f120bd991c823e6d86a01dc296879a0bc8ad6b6ed012f')
        } elseif ($FromEighthReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-c393b2655c'
            $oldDelivery = 'callback-station-delivery-3fd2012090'
            $oldScope = '3fd2012090'
            $templatePins = @('6d2d5063df5b42a98550486b0a7ec14d42f68c2ead8ed10393d71f8d51ed1769')
        } elseif ($FromSeventhReplacement) {
            $oldBootstrap = 'callback-station-bootstrap-fbb0ddae41'
            $oldDelivery = 'callback-station-delivery-c78f8c4670'
            $oldScope = 'c78f8c4670'
            $templatePins = @('511665b4ac04edf78f40ac352cbb65052e4b59ad177c9eaa922b5b052d81ff79')
        } else {
            $oldBootstrap = 'callback-station-bootstrap-7be20e4551'
            $oldDelivery = 'callback-station-delivery-74ba2d1951'
            $oldScope = '74ba2d1951'
            $templatePins = @('56e5d0c953b8a69edfb927193dac5bce1d00b4f2e1a2c3113dae80631519e817')
        }
        $diagnostic = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($diagnostic.subsequentReplacement -cne '332dec13f3' -or $diagnostic.protectedReplacement -cne '332dec13f4' -or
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
            $diagnostic.voice -cnotmatch '\Adocker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}\z' -or $diagnostic.voice -ceq $image) {
            throw 'The approved diagnostic Voice pin is absent for the subsequent replacement.'
        }
        $image = $diagnostic.voice
        $replacementImage = $image
    }
    $rolloutAnnotation = 'projectpoutine.station-physical-rollout'
    $uid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
    if ($BootstrapCredentialScope -cin @($oldBootstrap,'callback-station-bootstrap-7cd303931b') -or
        $newScope -cin @($oldScope,'db7cb79948','332dec13bf','332dec13c0','332dec13d1','332dec13e2','332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff') -or
        (($FromThirdReplacement -or $FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-f0a684de4f' -or $newScope -ceq '6e6a37e10f')) -or
        (($FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-d27c9f8792' -or $newScope -ceq '721e6e49ed')) -or
        (($FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-d73b140d4a' -or $newScope -ceq '16e727cce9')) -or
        (($FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-9668ef2267' -or $newScope -ceq 'b820dbc97d')) -or
        (($FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-7be20e4551' -or $newScope -ceq '74ba2d1951')) -or
        (($FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-fbb0ddae41' -or $newScope -ceq 'c78f8c4670')) -or
        (($FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-c393b2655c' -or $newScope -ceq '3fd2012090')) -or
        (($FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-38b1de2eaf' -or $newScope -ceq '019c047e37')) -or
        (($FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-7d3ef0a45a' -or $newScope -ceq 'bb4b378b30')) -or
        (($FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-6840d593e2' -or $newScope -ceq '79b332fbed')) -or
        (($FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-d66a1a0380' -or $newScope -ceq 'b64c3184d6')) -or
        (($FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-f80cb51acd' -or $newScope -ceq '2a69a1267a')) -or
        (($FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-a1ba07d601' -or $newScope -ceq '3fa2f13d1d')) -or
        (($FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-30cb1d07aa' -or $newScope -ceq '6dda414333')) -or
        (($FromSeventeenthReplacement -or $FromEighteenthReplacement) -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-0c8ebfcf75' -or $newScope -ceq 'e4f6421250')) -or
        ($FromEighteenthReplacement -and
            ($BootstrapCredentialScope -ceq 'callback-station-bootstrap-bbce831df4' -or $newScope -ceq '702bb1c732'))) {
        throw 'The replacement needs fresh bootstrap and physical delivery credential scopes.'
    }

    $current = $Deployment.spec.template
    $pinnedTemplate = $current
    $restartAnnotation = 'kubectl.kubernetes.io/restartedAt'
    if ($FromSecondReplacement -or $FromThirdReplacement -or $FromFourthReplacement -or $FromFifthReplacement -or
        $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
        $restart = $current.metadata.annotations.$restartAnnotation
        if ($restart -cnotmatch '\A\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:Z|[+-]\d\d:\d\d)\z' -or
            $VoicePod.metadata.annotations.$restartAnnotation -cne $restart -or
            $ReplicaSet.spec.template.metadata.annotations.$restartAnnotation -cne $restart) {
            throw 'The current Voice Deployment, ReplicaSet, and Pod disagree on the route restart.'
        }
        # Set-VoiceRoute reuses the installed template and updates this single annotation.
        $pinnedTemplate = ConvertTo-CallbackStationPhysicalRekeyJson $current | ConvertFrom-Json
        $pinnedTemplate.metadata.annotations.PSObject.Properties.Remove($restartAnnotation)
    }
    $deploymentMeta = $Deployment.metadata
    $deploymentStatus = $Deployment.status
    if ($Deployment.kind -cne 'Deployment' -or $deploymentMeta.name -cne 'voice-switch' -or
        $deploymentMeta.namespace -cne $namespace -or $deploymentMeta.uid -cne $deploymentUID -or
        $deploymentMeta.resourceVersion -cnotmatch '\A[1-9][0-9]*\z' -or $deploymentMeta.deletionTimestamp -or
        $deploymentMeta.labels.'projectpoutine.version' -cne 'v2' -or $Deployment.spec.strategy.type -cne 'Recreate' -or
        $Deployment.spec.replicas -ne 1 -or $deploymentStatus.observedGeneration -ne $deploymentMeta.generation -or
        $deploymentStatus.readyReplicas -ne 1 -or $deploymentStatus.updatedReplicas -ne 1 -or
        $deploymentStatus.availableReplicas -ne 1 -or $deploymentStatus.terminatingReplicas -gt 0 -or
        $current.metadata.annotations.$rolloutAnnotation -cne $oldScope -or
        (Get-CallbackStationPhysicalRekeySHA256 $pinnedTemplate) -cnotin $templatePins) {
        throw 'The Voice Deployment lost its exact original approved physical worker template.'
    }

    $podMeta = $VoicePod.metadata
    $replicaMeta = $ReplicaSet.metadata
    $podOwner = @($podMeta.ownerReferences | Where-Object { $_.controller -eq $true })
    $replicaOwner = @($replicaMeta.ownerReferences | Where-Object { $_.controller -eq $true })
    if ($VoicePod.kind -cne 'Pod' -or $ReplicaSet.kind -cne 'ReplicaSet' -or
        $podMeta.name -cnotmatch '^voice-switch-[a-z0-9]+-[a-z0-9]+$' -or $podMeta.uid -cnotmatch $uid -or
        $replicaMeta.uid -cnotmatch $uid -or $podMeta.namespace -cne $namespace -or $replicaMeta.namespace -cne $namespace -or
        $podMeta.deletionTimestamp -or $replicaMeta.deletionTimestamp -or
        $podMeta.labels.'projectpoutine.version' -cne 'v2' -or $podMeta.labels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        $podMeta.annotations.$rolloutAnnotation -cne $oldScope -or $VoicePod.status.phase -cne 'Running' -or
        $VoicePod.spec.nodeName -cne 'k3d-projectpoutine-v2-dev-server-0' -or $podOwner.Count -ne 1 -or
        $podOwner[0].kind -cne 'ReplicaSet' -or $podOwner[0].name -cne $replicaMeta.name -or $podOwner[0].uid -cne $replicaMeta.uid -or
        $replicaOwner.Count -ne 1 -or $replicaOwner[0].kind -cne 'Deployment' -or
        $replicaOwner[0].name -cne 'voice-switch' -or $replicaOwner[0].uid -cne $deploymentUID -or
        $VoicePod.spec.hostNetwork -or $VoicePod.spec.hostPID -or $VoicePod.spec.hostIPC -or $VoicePod.spec.shareProcessNamespace -or
        $VoicePod.spec.ephemeralContainers.Count -or $VoicePod.spec.automountServiceAccountToken -ne $false -or
        $VoicePod.spec.enableServiceLinks -ne $false) {
        throw 'The original live Voice Pod no longer belongs to the exact protected controller.'
    }
    foreach ($property in @('containers','initContainers','volumes','securityContext')) {
        if ((ConvertTo-CallbackStationPhysicalRekeyJson $current.spec.$property) -cne
            (ConvertTo-CallbackStationPhysicalRekeyJson $VoicePod.spec.$property) -or
            (ConvertTo-CallbackStationPhysicalRekeyJson $current.spec.$property) -cne
            (ConvertTo-CallbackStationPhysicalRekeyJson $ReplicaSet.spec.template.spec.$property)) {
            throw "The original Voice Pod and ReplicaSet changed exact $property."
        }
    }
    $containers = @($VoicePod.status.containerStatuses)
    $initializers = @($VoicePod.status.initContainerStatuses)
    if ($containers.Count -ne 24 -or $initializers.Count -ne 5 -or
        (($containers.name | Sort-Object) -join '|') -cne (($current.spec.containers.name | Sort-Object) -join '|') -or
        ($initializers.name -join '|') -cne ($current.spec.initContainers.name -join '|') -or
        @($containers | Where-Object { !$_.ready -or !$_.state.running -or $_.imageID -cne $image }).Count -or
        @($initializers | Where-Object { !$_.state.terminated -or $_.state.terminated.exitCode -ne 0 -or $_.imageID -cne $image }).Count) {
        throw 'The original 24 Voice containers and five initializers lost their exact Ready state or image.'
    }
    Assert-CallbackStationPhysicalWorkerStorage $current.spec -IncludeMiddle

    $bootstrap = [ordered]@{
        'station-claim-tls-source'='claim'; 'station-witness-tls-source'='witness'; 'station-browser-tls-source'='browser'
    }
    $delivery = [ordered]@{
        'prebridge-checkpoint-source'='recipient-checkpoint'; 'prebridge-eligibility-source'='recipient-eligibility'
        'prebridge-custody-source'='recipient-custodywitness'; 'prebridge-transfer-source'='recipient-physicaltransfer'
        'prebridge-parkproof-source'='park-proof'; 'completion-end-tls-source'='end-worker'
        'completion-report-tls-source'='terminal-reporter'; 'completion-wrap-tls-source'='terminal-projector'
        'completion-pickup-tls-source'='delivery-project'; 'middle-bridge-tls-source'='delivery-bridge'
        'middle-native-tls-source'='delivery-native'; 'middle-station-tls-source'='delivery-station'
        'middle-recipient-tls-source'='delivery-recipient'; 'middle-connected-tls-source'='connected-broker'
    }
    $claims = [ordered]@{
        'prebridge-custody-journal'='custody'; 'prebridge-admission-evidence'='recipient-evidence'
        'prebridge-park-proof-journal'='park-proof'; 'completion-end-spool'='end-spool'
        'completion-terminal-spool'='terminal-spool'; 'middle-bridge-spool'='bridge-spool'
        'middle-connected-spool'='connected-spool'
    }
    $publicMaps = [ordered]@{
        'completion-terminal-pin-source'='completion-pin'; 'middle-pickup-source-config'='pickup-sources'
    }
    $purposeLabels = @{
        'completion-end-spool'='native-end'; 'completion-terminal-spool'='terminal-pair'
        'completion-terminal-pin-source'='terminal-native-pin'; 'middle-pickup-source-config'='pickup-source-ids'
    }
    $replacement = ConvertTo-CallbackStationPhysicalRekeyJson $current | ConvertFrom-Json
    $patch = [Collections.Generic.List[object]]::new()
    $inputs = [Collections.Generic.List[object]]::new()
    $patch.Add([ordered]@{op='test';path='/metadata/uid';value=$deploymentUID})
    $patch.Add([ordered]@{op='test';path='/metadata/resourceVersion';value=$deploymentMeta.resourceVersion})
    $patch.Add([ordered]@{op='test';path='/spec/template';value=$current})
    $remaining = $bootstrap.Count + $delivery.Count + $claims.Count + $publicMaps.Count + 1
    if ($FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) { $remaining++ }
    $expectedInputs = $remaining
    for ($index = 0; $index -lt $replacement.spec.volumes.Count; $index++) {
        $volume = $replacement.spec.volumes[$index]
        $type = $null
        $kind = $null
        $field = $null
        $purpose = $null
        if ($bootstrap.Contains($volume.name)) {
            $purpose = $bootstrap[$volume.name]
            $type,$field,$kind = 'secret','secretName','Secret'
            $oldName,$newName = "$oldBootstrap-$purpose","$BootstrapCredentialScope-$purpose"
        } elseif ($delivery.Contains($volume.name)) {
            $purpose = $delivery[$volume.name]
            $type,$field,$kind = 'secret','secretName','Secret'
            $oldName,$newName = "$oldDelivery-$purpose","$DeliveryCredentialScope-$purpose"
        } elseif ($claims.Contains($volume.name)) {
            $purpose = $claims[$volume.name]
            $type,$field,$kind = 'persistentVolumeClaim','claimName','PersistentVolumeClaim'
            $oldName,$newName = "callback-station-$purpose-$oldScope","callback-station-$purpose-$newScope"
        } elseif ($publicMaps.Contains($volume.name)) {
            $purpose = $publicMaps[$volume.name]
            $type,$field,$kind = 'configMap','name','ConfigMap'
            $oldName,$newName = "callback-station-$purpose-$oldScope","callback-station-$purpose-$newScope"
        } elseif ($volume.name -ceq 'middle-signer-source') {
            $purpose = 'connected-signer'
            $type,$field,$kind = 'secret','secretName','Secret'
            $oldName,$newName = "callback-station-$purpose-$oldScope","callback-station-$purpose-$newScope"
        } elseif (($FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) -and $volume.name -ceq 'config') {
            $purpose = 'protected-station-sip'
            $type,$field,$kind = 'configMap','name','ConfigMap'
            $oldName,$newName = 'voice-switch',"voice-station-sip-$newScope"
            if ($FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) { $oldName = "voice-station-sip-$oldScope" }
        }
        if (!$type) { continue }
        if ($volume.$type.$field -cne $oldName -or $oldName -ceq $newName) {
            throw "An exact old Voice reference changed at $($volume.name)."
        }
        $volume.$type.$field = $newName
        $patch.Add([ordered]@{op='replace';path="/spec/template/spec/volumes/$index/$type/$field";value=$newName})
        if ($purposeLabels.ContainsKey($volume.name)) { $purpose = $purposeLabels[$volume.name] }
        $inputs.Add([pscustomobject]@{kind=$kind;name=$newName;previousName=$oldName;volume=$volume.name;purpose=$purpose})
        $remaining--
    }
    if ($remaining -ne 0 -or @($inputs.name | Sort-Object -Unique).Count -ne $expectedInputs) {
        throw 'The Voice references did not match the exact rekey allowlist.'
    }
    $replacement.metadata.annotations.$rolloutAnnotation = $newScope
    $patch.Add([ordered]@{op='replace';path="/spec/template/metadata/annotations/$rolloutAnnotation";value=$newScope})
    if ($FromFifthReplacement) {
        foreach ($group in @('containers','initContainers')) {
            for ($index=0; $index -lt $replacement.spec.$group.Count; $index++) {
                if ($replacement.spec.$group[$index].image -cne $image) { throw 'A predecessor Voice image changed.' }
                $replacement.spec.$group[$index].image = $replacementImage
                $patch.Add([ordered]@{op='replace';path="/spec/template/spec/$group/$index/image";value=$replacementImage})
            }
        }
    }
    Assert-CallbackStationPhysicalWorkerStorage $replacement.spec -IncludeMiddle

    [pscustomobject]@{
        DeploymentUID=$deploymentUID
        OriginalResourceVersion=$deploymentMeta.resourceVersion
        OriginalVoicePodUID=$podMeta.uid
        OriginalReplicaSetUID=$replicaMeta.uid
        OriginalScope=$oldScope
        Scope=$newScope
        BootstrapCredentialScope=$BootstrapCredentialScope
        DeliveryCredentialScope=$DeliveryCredentialScope
        OriginalTemplate=$current
        ReplacementTemplate=$replacement
        ReplacementTemplateSHA256=(Get-CallbackStationPhysicalRekeySHA256 $replacement)
        ReplacementImage=$replacementImage
        RequiredInputs=$inputs.ToArray()
        Patch=$patch.ToArray()
    }
}
