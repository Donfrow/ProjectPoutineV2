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

function New-CallbackStationNativePreparePatch($Deployment,[string] $OriginalSecret,[string] $NewSecret) {
    $template = $Deployment.spec.template
    $index = [Array]::IndexOf(@($template.spec.volumes.name),'callback-station-native')
    if ($index -lt 0 -or $OriginalSecret -ceq $NewSecret -or $template.spec.volumes[$index].secret.secretName -cne $OriginalSecret -or
        @($template.spec.volumes | Where-Object name -CEQ 'callback-station-native').Count -ne 1) {
        throw 'The native preparation mount is outside its exact source and fresh Secret.'
    }
    $replacement = ConvertTo-CallbackStationPhysicalRekeyJson $template | ConvertFrom-Json
    $replacement.spec.volumes[$index].secret.secretName = $NewSecret
    [pscustomobject]@{Replacement=$replacement; Patch=@(
        @{op='test';path='/metadata/uid';value=$Deployment.metadata.uid},
        @{op='test';path='/metadata/resourceVersion';value=$Deployment.metadata.resourceVersion},
        @{op='test';path='/spec/template';value=$template},
        @{op='replace';path="/spec/template/spec/volumes/$index/secret/secretName";value=$NewSecret}
    )}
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
        [switch] $FromEighteenthReplacement,
        [switch] $FromNineteenthReplacement,
        [switch] $FromFirstManual333,
        [switch] $FromSecondManual333,
        [switch] $FromThirdManual333,
        [switch] $FromFailedPlatformPreflight333,
        [switch] $FromCompletedPlatformNoAnswerRekey333,
        [switch] $FromColdNoAnswer333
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
    $manualContinuation = $FromFirstManual333 -or $FromSecondManual333 -or $FromThirdManual333 -or $FromFailedPlatformPreflight333 -or $FromCompletedPlatformNoAnswerRekey333 -or $FromColdNoAnswer333
    if (@(@($FromSecondReplacement,$FromThirdReplacement,$FromFourthReplacement,$FromFifthReplacement,$FromSixthReplacement,$FromSeventhReplacement,$FromEighthReplacement,$FromNinthReplacement,$FromTenthReplacement,$FromEleventhReplacement,$FromTwelfthReplacement,$FromThirteenthReplacement,$FromFourteenthReplacement,$FromFifteenthReplacement,$FromSixteenthReplacement,$FromSeventeenthReplacement,$FromEighteenthReplacement,$FromNineteenthReplacement,$FromFirstManual333,$FromSecondManual333,$FromThirdManual333,$FromFailedPlatformPreflight333,$FromCompletedPlatformNoAnswerRekey333,$FromColdNoAnswer333) |
        Where-Object IsPresent).Count -gt 1) {
        throw 'Select one exact Voice predecessor.'
    }
    if ($manualContinuation) {
        $diagnostic = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        $reviewedVoice = 'docker.io/projectpoutine-v2/voice@sha256:666a518fb8524c263ad2820ab720368db8f93cbb5984623a29ce45ecd558d678'
        $reviewedReplacement = $reviewedVoice
        if ($FromColdNoAnswer333) {
            $retry = $diagnostic.installedNoAnswer333Eleventh
            $previous = $diagnostic.installedNoAnswer333Tenth
            foreach ($profile in @($retry,$previous)) {
                $profile | Add-Member -NotePropertyName scope -NotePropertyValue $profile.replacementScope -Force
            }
            $expectedScope,$expectedPreviousScope,$expectedOldRollout = '333dec1611','333dec1610','c8112ca71a'
            $oldBootstrap = 'callback-station-bootstrap-c4f6348e25'
            $reviewedVoice = 'docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74'
            $reviewedReplacement = $reviewedVoice
            if ($retry.candidateScope -cne $expectedScope -or $retry.deliveryCredentialScope -cne $newScope -or
                $previous.bootstrap -cne $oldBootstrap -or $retry.runtime -ceq $previous.runtime -or
                $retry.tenant -ceq $previous.tenant -or $retry.generation -ceq $previous.generation -or
                $Deployment.spec.template.metadata.annotations.'projectpoutine.station-no-answer-candidate' -cne $expectedPreviousScope) {
                throw 'Expected fresh 11 candidate and the exact retired 10 worker layout.'
            }
        } elseif ($FromCompletedPlatformNoAnswerRekey333) {
            $retry = $diagnostic.installedNoAnswer333
            $previous = $diagnostic.platformPreflight333Retry
            $retry | Add-Member -NotePropertyName scope -NotePropertyValue $retry.replacementScope -Force
            $expectedScope,$expectedPreviousScope,$expectedOldRollout = '333dec1606','333dec1605','2779403e7c'
            $oldBootstrap = 'callback-station-bootstrap-f041e30885'
            $reviewedVoice = 'docker.io/projectpoutine-v2/voice@sha256:542cb0c2a2a00d2f1ed0f410b82c8e3f40b78287b7afaa7f52ec77bf3da5f811'
            $reviewedReplacement = 'docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74'
            if ($retry.candidateScope -cne $expectedScope -or $retry.deliveryCredentialScope -cne $newScope -or
                $retry.predecessorVoiceImage -cne $reviewedVoice -or $previous.bootstrap -cne $oldBootstrap -or
                $retry.voicewatchSHA256 -cne 'b28e56c546c4aab94e3304806ea6e9261b7ecb51e680175b50eb957995773ebf') {
                throw 'The exact 06 no-answer candidate or healthy 05 predecessor image changed.'
            }
        } elseif ($FromFailedPlatformPreflight333) {
            $retry = $diagnostic.platformPreflight333Retry
            $previous = $diagnostic.platformPreflight333
            $expectedScope,$expectedPreviousScope,$expectedOldRollout = '333dec1605','333dec1604','54feb01873'
            $oldBootstrap = 'callback-station-bootstrap-5379178dad'
            $reviewedVoice = 'docker.io/projectpoutine-v2/voice@sha256:542cb0c2a2a00d2f1ed0f410b82c8e3f40b78287b7afaa7f52ec77bf3da5f811'
            $reviewedReplacement = $reviewedVoice
            if ($retry.predecessorVoiceImage -cne $reviewedVoice -or $previous.bootstrap -cne $oldBootstrap) {
                throw 'The exact restored 04 predecessor image or credential scope changed.'
            }
        } elseif ($FromThirdManual333) {
            $retry = $diagnostic.platformPreflight333
            $previous = $diagnostic.manual333Next
            $expectedScope,$expectedPreviousScope,$expectedOldRollout = '333dec1604','333dec1603','c76116beaf'
            $oldBootstrap = 'callback-station-bootstrap-970d87e439'
            $reviewedReplacement = 'docker.io/projectpoutine-v2/voice@sha256:542cb0c2a2a00d2f1ed0f410b82c8e3f40b78287b7afaa7f52ec77bf3da5f811'
            if ($retry.predecessorVoiceImage -cne $reviewedVoice -or $previous.bootstrap -cne $oldBootstrap) {
                throw 'The exact 04 platform preflight predecessor image or credential scope changed.'
            }
        } elseif ($FromSecondManual333) {
            $retry = $diagnostic.manual333Next
            $previous = $diagnostic.manual333Retry
            $expectedScope,$expectedPreviousScope,$expectedOldRollout = '333dec1603','333dec1602','a10d70cd15'
            $oldBootstrap = 'callback-station-bootstrap-1f7653e8d9'
        } else {
            $retry = $diagnostic.manual333Retry
            $previous = $diagnostic.manual333
            $expectedScope,$expectedPreviousScope,$expectedOldRollout = '333dec1602','333dec1601','0b884427df'
            $oldBootstrap = 'callback-station-bootstrap-c3f151d356'
        }
        if ($retry.scope -cne $expectedScope -or $previous.scope -cne $expectedPreviousScope -or
            $previous.rollout -cne $expectedOldRollout -or $newScope -cne $retry.rollout -or
            $BootstrapCredentialScope -cne $retry.bootstrap -or $DeliveryCredentialScope -cne $retry.delivery -or
            $retry.predecessorVoicePod -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z' -or
            $retry.predecessorReplicaSet -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z' -or
            $retry.predecessorTemplateSHA256 -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z' -or
            $VoicePod.metadata.uid -cne $retry.predecessorVoicePod -or $ReplicaSet.metadata.uid -cne $retry.predecessorReplicaSet -or
            $previous.voice -cne $reviewedVoice -or $retry.voice -cne $reviewedReplacement) {
            throw 'The manual retry requires its exact commissioned replacement and predecessor.'
        }
        $oldScope = $previous.rollout
        $oldDelivery = "callback-station-delivery-$oldScope"
        $templatePins = @($retry.predecessorTemplateSHA256)
        $image = $reviewedVoice
        $replacementImage = $reviewedReplacement
    } elseif ($FromNineteenthReplacement) {
        if ($BootstrapCredentialScope -cne 'callback-station-bootstrap-c3f151d356' -or
            $DeliveryCredentialScope -cne 'callback-station-delivery-0b884427df' -or
            $VoicePod.metadata.uid -cne '6f3af877-893c-44f2-98c1-ff9e613b5cec' -or
            $ReplicaSet.metadata.uid -cne '0bcdb624-02e6-4a58-867c-be86d0c0ed8d') {
            throw 'The 3.33 manual rekey requires the exact predecessor and commissioned credentials.'
        }
        $oldBootstrap = 'callback-station-bootstrap-ec8238f4ae'
        $oldDelivery = 'callback-station-delivery-c3f479490f'
        $oldScope = 'c3f479490f'
        $templatePins = @('3be657732744e6b3b6991e6d2bc6619a0498696684ca834f6789ee56a8c57165')
        $image = 'docker.io/projectpoutine-v2/voice@sha256:ae4eded49da99f5d8b5b9b6ef0a7b0d1f77744a2b73ba77c478adf2b7a46211b'
        $replacementImage = 'docker.io/projectpoutine-v2/voice@sha256:666a518fb8524c263ad2820ab720368db8f93cbb5984623a29ce45ecd558d678'
    } elseif ($FromSecondReplacement) {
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
    if ($manualContinuation -or $FromNineteenthReplacement -or $FromSecondReplacement -or $FromThirdReplacement -or $FromFourthReplacement -or $FromFifthReplacement -or
        $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement) {
        $restart = $current.metadata.annotations.$restartAnnotation
        if ($restart -cnotmatch '\A\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:Z|[+-]\d\d:\d\d)\z' -or
            $VoicePod.metadata.annotations.$restartAnnotation -cne $restart -or
            $ReplicaSet.spec.template.metadata.annotations.$restartAnnotation -cne $restart) {
            throw 'The current Voice Deployment, ReplicaSet, and Pod disagree on the route restart.'
        }
        if (!$FromNineteenthReplacement -and !$manualContinuation) {
            # The original historical pins predate the route's restart annotation.
            $pinnedTemplate = ConvertTo-CallbackStationPhysicalRekeyJson $current | ConvertFrom-Json
            $pinnedTemplate.metadata.annotations.PSObject.Properties.Remove($restartAnnotation)
        }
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
    $expectedActors = if ($FromColdNoAnswer333) { 27 } else { 24 }
    $expectedInitializers = if ($FromColdNoAnswer333) { 6 } else { 5 }
    if ($containers.Count -ne $expectedActors -or $initializers.Count -ne $expectedInitializers -or
        (($containers.name | Sort-Object) -join '|') -cne (($current.spec.containers.name | Sort-Object) -join '|') -or
        ($initializers.name -join '|') -cne ($current.spec.initContainers.name -join '|') -or
        @($containers | Where-Object { !$_.ready -or !$_.state.running -or $_.imageID -cne $image }).Count -or
        @($initializers | Where-Object { !$_.state.terminated -or $_.state.terminated.exitCode -ne 0 -or $_.imageID -cne $image }).Count) {
        throw 'The original Voice containers and initializers lost their exact Ready state or image.'
    }
    Assert-CallbackStationPhysicalWorkerStorage $current.spec -IncludeMiddle -IncludeNoAnswer:$FromColdNoAnswer333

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
    $protectedSip = $manualContinuation -or $FromNineteenthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement
    if ($protectedSip) { $remaining++ }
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
        } elseif ($protectedSip -and $volume.name -ceq 'config') {
            $purpose = 'protected-station-sip'
            $type,$field,$kind = 'configMap','name','ConfigMap'
            $oldName,$newName = 'voice-switch',"voice-station-sip-$newScope"
            if (!$FromSeventhReplacement) { $oldName = "voice-station-sip-$oldScope" }
            if ($FromThirdManual333 -or $FromFailedPlatformPreflight333) {
                $purpose = 'platform-preflight-sip'
                $newName = "voice-station-platform-fault-$newScope"
            }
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
    if ($FromFifthReplacement -or $FromNineteenthReplacement -or $FromThirdManual333 -or $FromCompletedPlatformNoAnswerRekey333) {
        foreach ($group in @('containers','initContainers')) {
            for ($index=0; $index -lt $replacement.spec.$group.Count; $index++) {
                if ($replacement.spec.$group[$index].image -cne $image) { throw 'A predecessor Voice image changed.' }
                $replacement.spec.$group[$index].image = $replacementImage
                $patch.Add([ordered]@{op='replace';path="/spec/template/spec/$group/$index/image";value=$replacementImage})
            }
        }
    }
    Assert-CallbackStationPhysicalWorkerStorage $replacement.spec -IncludeMiddle -IncludeNoAnswer:$FromColdNoAnswer333
    if ($FromColdNoAnswer333) {
        # Keep the reviewed 27 actors. Rotate only the three scoped TLS sources and both private journals.
        $annotation = 'projectpoutine.station-no-answer-candidate'
        $replacement.metadata.annotations.$annotation = $expectedScope
        $patch.Add([ordered]@{op='replace';path="/spec/template/metadata/annotations/$annotation";value=$expectedScope})
        foreach ($lane in 'station','recipient','apply') {
            $volumeName = "no-answer-$lane-tls-source"
            $index = [Array]::IndexOf(@($replacement.spec.volumes.name),$volumeName)
            if ($index -lt 0 -or $replacement.spec.volumes[$index].secret.secretName -cne "$oldDelivery-no-answer-$lane") {
                throw "Previous no-answer $lane credential changed."
            }
            $name = "$DeliveryCredentialScope-no-answer-$lane"
            $replacement.spec.volumes[$index].secret.secretName = $name
            $patch.Add([ordered]@{op='replace';path="/spec/template/spec/volumes/$index/secret/secretName";value=$name})
            if ($lane -ceq 'apply') { continue }
            $volumeName = "no-answer-$lane-spool"
            $index = [Array]::IndexOf(@($replacement.spec.volumes.name),$volumeName)
            $previousName = "callback-station-$volumeName-$expectedPreviousScope"
            if ($index -lt 0 -or $replacement.spec.volumes[$index].persistentVolumeClaim.claimName -cne $previousName) {
                throw "Previous no-answer $lane storage changed."
            }
            $name = "callback-station-$volumeName-$expectedScope"
            $replacement.spec.volumes[$index].persistentVolumeClaim.claimName = $name
            $patch.Add([ordered]@{op='replace';path="/spec/template/spec/volumes/$index/persistentVolumeClaim/claimName";value=$name})
            $inputs.Add([pscustomobject]@{kind='PersistentVolumeClaim';name=$name;previousName=$null;volume=$volumeName;purpose=$volumeName})
        }
        Assert-CallbackStationPhysicalWorkerStorage $replacement.spec -IncludeMiddle -IncludeNoAnswer
    } elseif ($FromCompletedPlatformNoAnswerRekey333) {
        $candidateScope = '333dec1606'
        $stationSpool = "callback-station-no-answer-station-spool-$candidateScope"
        $recipientSpool = "callback-station-no-answer-recipient-spool-$candidateScope"
        $replacement = Add-CallbackStationNoAnswerWorkerLayout -Template $replacement -CandidateScope $candidateScope `
            -DeliveryCredentialScope $DeliveryCredentialScope -StationSpoolClaim $stationSpool -RecipientSpoolClaim $recipientSpool
        foreach ($field in @('containers','initContainers','volumes')) {
            $patch.Add([ordered]@{op='replace';path="/spec/template/spec/$field";value=$replacement.spec.$field})
        }
        $patch.Add([ordered]@{op='add';path='/spec/template/metadata/annotations/projectpoutine.station-no-answer-candidate';value=$candidateScope})
        foreach ($item in @(@('station',$stationSpool),@('recipient',$recipientSpool))) {
            $inputs.Add([pscustomobject]@{kind='PersistentVolumeClaim';name=$item[1];previousName=$null;
                volume="no-answer-$($item[0])-spool";purpose="no-answer-$($item[0])-spool"})
        }
    }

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
