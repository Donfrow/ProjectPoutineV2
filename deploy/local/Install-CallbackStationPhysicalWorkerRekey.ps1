[CmdletBinding(DefaultParameterSetName='Delivery')]
param(
    [Parameter(Mandatory,ParameterSetName='Delivery')][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $TenantId,
    [Parameter(Mandatory,ParameterSetName='Delivery')][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $QueueId,
    [Parameter(Mandatory,ParameterSetName='Delivery')][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $BindingGeneration,
    [Parameter(Mandatory,ParameterSetName='Delivery')][ValidatePattern('\A(?-i:callback-station-bootstrap-[a-f0-9]{10})\z')][string] $BootstrapCredentialScope,
    [Parameter(Mandatory,ParameterSetName='Delivery')][ValidatePattern('\A(?-i:callback-station-delivery-[a-f0-9]{10})\z')][string] $DeliveryCredentialScope,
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
    [Parameter(ParameterSetName='NativePreparation')][switch] $FromCompletedPlatformPreflight333,
    [Parameter(ParameterSetName='NativePreparation')][string] $PredecessorEvidencePath,
    [Parameter(ParameterSetName='NativePreparation')][switch] $PreviewDarkPrepare,
    [Parameter(ParameterSetName='Delivery')][switch] $FromCompletedPlatformNoAnswerRekey333,
    [Parameter(ParameterSetName='Delivery')][switch] $FromColdNoAnswer333,
    [Parameter(ParameterSetName='Delivery')][switch] $PreviewNoAnswerRekey,
    [Parameter(Mandatory,ParameterSetName='NativePreparation')][switch] $Prepare,
    [switch] $Install
)

$ErrorActionPreference = 'Stop'
$writeRekey = $Install.IsPresent
$faultContinuation = $FromThirdManual333 -or $FromFailedPlatformPreflight333
$noAnswerRekey = $FromCompletedPlatformNoAnswerRekey333 -or $FromColdNoAnswer333
$noAnswerContinuation = $FromCompletedPlatformPreflight333 -or $noAnswerRekey
$manualContinuation = $FromFirstManual333 -or $FromSecondManual333 -or $faultContinuation -or $noAnswerContinuation
if ($FromCompletedPlatformPreflight333 -ne [bool]$PredecessorEvidencePath -or ($FromCompletedPlatformPreflight333 -and !$Prepare)) {
    throw 'The 06 native preparation requires its exact completed 05 evidence path.'
}
if (($PreviewDarkPrepare -and (!$FromCompletedPlatformPreflight333 -or $Install)) -or
    ($FromCompletedPlatformPreflight333 -and !$PreviewDarkPrepare -and !$Install)) {
    throw 'Choose the explicit 06-only server preview or the explicit installation.'
}
if (($PreviewNoAnswerRekey -and (!$noAnswerRekey -or $Install)) -or
    ($noAnswerRekey -and !$PreviewNoAnswerRekey -and !$Install)) {
    throw 'Choose the explicit no-answer server rekey preview or the explicit installation.'
}
$physicalWorkerLibrary = Join-Path $PSScriptRoot 'Install-CallbackStationPhysicalWorkers.ps1'
if ($Prepare) {
    if (!$manualContinuation) { throw 'Native runtime preparation requires an exact 3.33 manual predecessor.' }
    . $physicalWorkerLibrary -LibraryOnly
} else {
    . $physicalWorkerLibrary -LibraryOnly -DeliveryCredentialScope $DeliveryCredentialScope
}
. (Join-Path $PSScriptRoot 'Switch-CallbackStationPhysicalWorkerTenant.ps1')
if ($FromSecondManual333 -or $faultContinuation -or $noAnswerContinuation) { . (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1') }
$tenant,$queue,$binding = $TenantId,$QueueId,$BindingGeneration
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
$hex = '\A(?!0{64}\z)[a-f0-9]{64}\z'
$platformUID = '53183434-8527-418d-b7d5-0410d96e5c8b'
$platformImage = 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'
$manual333VoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:666a518fb8524c263ad2820ab720368db8f93cbb5984623a29ce45ecd558d678'
$platformFaultVoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:542cb0c2a2a00d2f1ed0f410b82c8e3f40b78287b7afaa7f52ec77bf3da5f811'
if (@(@($FromSecondReplacement,$FromThirdReplacement,$FromFourthReplacement,$FromFifthReplacement,$FromSixthReplacement,$FromSeventhReplacement,$FromEighthReplacement,$FromNinthReplacement,$FromTenthReplacement,$FromEleventhReplacement,$FromTwelfthReplacement,$FromThirteenthReplacement,$FromFourteenthReplacement,$FromFifteenthReplacement,$FromSixteenthReplacement,$FromSeventeenthReplacement,$FromEighteenthReplacement,$FromNineteenthReplacement,$FromFirstManual333,$FromSecondManual333,$FromThirdManual333,$FromFailedPlatformPreflight333,$FromCompletedPlatformPreflight333,$FromCompletedPlatformNoAnswerRekey333,$FromColdNoAnswer333) |
    Where-Object IsPresent).Count -gt 1) {
    throw 'Select one exact Voice predecessor.'
}
$retiredTenants = @('f5bbc6f9-e004-477e-8953-0788632f00cc')
$olderRollouts = @()
$targetReplacement = ''
if ($FromSecondReplacement -or $FromThirdReplacement -or $FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += 'bbbf2e8f-fdf9-452b-9be5-f7c761376812'
    $olderRollouts += 'db7cb79948'
    $targetReplacement = '332dec13bf'
}
if ($FromThirdReplacement -or $FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += '8bf73100-da1c-4427-9864-1129c14bb619'
    $olderRollouts += '6e6a37e10f'
    $targetReplacement = '332dec13c0'
}
if ($FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += '67349c79-87c7-431d-bf04-d27844c603d7'
    $olderRollouts += '721e6e49ed'
    $targetReplacement = '332dec13d1'
}
if ($FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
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
if ($FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += '0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd'
    $olderRollouts += 'b820dbc97d'
    $targetReplacement = $diagnostic.subsequentReplacement
    $candidateImage = $diagnostic.voice
}
if ($FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += 'a6506e23-9ce8-4842-aa44-740ebe9198f4'
    $olderRollouts += '74ba2d1951'
    $targetReplacement = $diagnostic.protectedReplacement
    . (Join-Path $PSScriptRoot 'CallbackStationProtectedSipConfig.ps1')
}
if ($FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += '65f559ed-c2f0-48bb-843a-def14bafee2f'
    $olderRollouts += 'c78f8c4670'
    $targetReplacement = $diagnostic.preparedReplacement
}
if ($FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += '3056064b-320d-45b2-a918-5678790372e4'
    $olderRollouts += '3fd2012090'
    $targetReplacement = $diagnostic.tenthReplacement
}
if ($FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += 'b35b6261-d985-46a3-986e-54db1912cbc8'
    $olderRollouts += '019c047e37'
    $targetReplacement = $diagnostic.eleventhReplacement
}
if ($FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += '02f4f2c2-e127-4db6-b809-b19752288857'
    $olderRollouts += 'bb4b378b30'
    $targetReplacement = $diagnostic.twelfthReplacement
    . (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += 'c8c8aeac-9827-4370-82ad-925944d740a8'
    $olderRollouts += '79b332fbed'
    $targetReplacement = $diagnostic.thirteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $retiredTenants += 'f381ea77-909e-4e73-a975-32107cfbbfa0'
    $olderRollouts += 'b64c3184d6'
    $targetReplacement = $diagnostic.fourteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    if ($FromFourteenthReplacement -and ($tenant -cne $diagnostic.fifteenthTenant -or $queue -cne $diagnostic.fifteenthQueue)) {
        throw 'The fifteenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += '2ea819eb-18aa-4b44-9167-0b0a26412452'
    $olderRollouts += '2a69a1267a'
    $targetReplacement = $diagnostic.fifteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    if ($FromFifteenthReplacement -and ($tenant -cne $diagnostic.sixteenthTenant -or $queue -cne $diagnostic.sixteenthQueue)) {
        throw 'The sixteenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += '7ce5d4e3-ef75-43ca-bb3d-4f1f38e6c791'
    $olderRollouts += '3fa2f13d1d'
    $targetReplacement = $diagnostic.sixteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    if ($FromSixteenthReplacement -and ($tenant -cne $diagnostic.seventeenthTenant -or $queue -cne $diagnostic.seventeenthQueue)) {
        throw 'The seventeenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += '2782439f-0041-47ea-9384-a5c9917efeb5'
    $olderRollouts += '6dda414333'
    $targetReplacement = $diagnostic.seventeenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    if ($FromSeventeenthReplacement -and ($tenant -cne $diagnostic.eighteenthTenant -or $queue -cne $diagnostic.eighteenthQueue)) {
        throw 'The eighteenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += 'a5842a37-8976-43c3-958a-863b1cfdba86'
    $olderRollouts += 'e4f6421250'
    $targetReplacement = $diagnostic.eighteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    if ($FromEighteenthReplacement -and ($tenant -cne $diagnostic.nineteenthTenant -or $queue -cne $diagnostic.nineteenthQueue)) {
        throw 'The nineteenth replacement Voice rekey requires the commissioned tenant and queue.'
    }
    $retiredTenants += '7b6416af-d990-4052-a2c2-e1312a18bcad'
    $olderRollouts += '702bb1c732'
    $targetReplacement = $diagnostic.nineteenthReplacement
    $platformImage = Get-CallbackStationDiagnosticPlatformImage $targetReplacement
}
if ($FromNineteenthReplacement -or $manualContinuation) {
    if ($FromNineteenthReplacement -and ($tenant -cne '4a2495a6-a6a1-4d3d-9015-582e245dfd47' -or $queue -cne '77b1273a-89be-4ecc-91a3-1bc90167a058' -or
        $binding -cne '8e80eb1d-e619-45e3-951e-ddcef2c8cd35' -or $BootstrapCredentialScope -cne 'callback-station-bootstrap-c3f151d356' -or
        $DeliveryCredentialScope -cne 'callback-station-delivery-0b884427df' -or $diagnostic.nineteenthReplacement -cne '332dec13ff' -or
        $candidateImage -cne 'docker.io/projectpoutine-v2/voice@sha256:ae4eded49da99f5d8b5b9b6ef0a7b0d1f77744a2b73ba77c478adf2b7a46211b')) {
        throw 'The 3.33 manual rekey requires the exact commissioned binding and predecessor.'
    }
    $retiredTenants += 'f11a134e-a45b-4e7c-b30e-dd50bade68f1'
    $olderRollouts += '393b4e8f33'
    $targetReplacement = '333dec1601'
    $platformImage = 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a'
    $postgresUID = '36740ce8-b923-4849-82e0-903180fd8c94'
}
if ($manualContinuation) {
    $intendedVoiceImage = $manual333VoiceImage
    if ($FromColdNoAnswer333) {
        $manualRetry = Get-Callback333EleventhIdentity
        $manualPredecessor = Get-Callback333TenthIdentity
        $manualRetry | Add-Member -NotePropertyName scope -NotePropertyValue $manualRetry.replacementScope -Force
        $approvedManual = @('333dec1611','a5de83dc-eb7d-436d-afa0-ffff366c56c3','7a03ed62-a05d-41c1-9162-4f1022b5f968',
            '54def6bd-cc52-4667-9dad-c7b2e61c007c')
        $intendedVoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74'
        foreach ($prior in @($diagnostic.manual333,$diagnostic.manual333Retry,$diagnostic.manual333Next,
                $diagnostic.platformPreflight333,$diagnostic.platformPreflight333Retry,$diagnostic.installedNoAnswer333,$diagnostic.installedNoAnswer333Successor,$diagnostic.installedNoAnswer333Retry,$diagnostic.installedNoAnswer333Ninth)) {
            $retiredTenants += $prior.tenant
            $olderRollouts += $prior.rollout
        }
        if ($manualRetry.predecessorSipUID -cne $manualPredecessor.sipConfigUID -or
            $manualRetry.predecessorVoiceImage -cne $manualPredecessor.voice -or
            $manualRetry.predecessorBrowserSHA256 -cne $manualPredecessor.browserSHA256 -or
            $manualRetry.platform -cne $manualPredecessor.platform -or
            $manualRetry.postgresPod -cne '86ef0fae-7166-41d5-9391-5ddd881b969b' -or
            $manualRetry.binding -cne '18c9a5a5-8728-4131-939e-10062edd3ba7' -or
            $manualRetry.runtime -cne 'a16590e0-d0a2-412b-bdd0-5fddfa3dda13' -or
            $manualRetry.generation -cne '2a0dfd82-f866-4cdd-b793-8b9cc9c85d54' -or
            $manualRetry.nativeSecret -cne 'callback-station-native-a16590e0d0a2' -or
            $manualRetry.nativeSecretUID -cnotmatch $uuid -or $manualRetry.nativeSecretUID -ceq $manualPredecessor.nativeSecretUID) {
            throw 'The retired 10 guard or fresh 11 native scope changed.'
        }
    } elseif ($noAnswerContinuation) {
        $manualRetry = $diagnostic.installedNoAnswer333
        $manualPredecessor = Get-Callback333PlatformPreflightIdentity '333dec1605'
        $manualRetry | Add-Member -NotePropertyName scope -NotePropertyValue $manualRetry.replacementScope -Force
        $approvedManual = @('333dec1606','a98956e3-ae77-4dae-b490-ace2946ead01','d172e812-14c5-4941-bc25-7c7239e480dd',
            '12666acb-d7cf-41ab-97cd-6f84d92f7804')
        $intendedVoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74'
        $retiredTenants += @($diagnostic.manual333.tenant,$diagnostic.manual333Retry.tenant,$diagnostic.manual333Next.tenant,$diagnostic.platformPreflight333.tenant)
        $olderRollouts += @($diagnostic.manual333.rollout,$diagnostic.manual333Retry.rollout,$diagnostic.manual333Next.rollout,$diagnostic.platformPreflight333.rollout)
        if ($manualRetry.predecessorVoiceImage -cne $platformFaultVoiceImage -or $manualPredecessor.voice -cne $platformFaultVoiceImage -or
            $manualRetry.prepareSourceVoicePod -cne $manualPredecessor.restoredVoicePod -or
            $manualRetry.prepareSourceCore -cne $manualPredecessor.restoredVoiceCore -or
            $manualRetry.prepareSourceTemplateSHA256 -cne $manualPredecessor.restoredVoiceTemplateSHA256 -or
            $manualRetry.predecessorSipUID -cne $manualPredecessor.restoredSipUID -or
            $manualRetry.predecessorNativeSecret -cne $manualPredecessor.nativeSecret -or
            $manualRetry.predecessorNativeSecretUID -cne $manualPredecessor.nativeSecretUID -or
            $manualRetry.platform -cne $manualPredecessor.platform -or $manualRetry.postgresPod -cne $manualPredecessor.postgresPod -or
            $manualRetry.binding -cne 'b49d0438-8af6-41e0-8de8-d2fa1b937a88' -or $manualRetry.runtime -cne 'd62fd12f-eaba-4136-bcfb-a235d316ca7a' -or
            $manualRetry.generation -cne '7d2573b1-9d64-4fb8-8ba4-3ad8603a5417' -or
            $manualRetry.nativeSecret -cne 'callback-station-native-d62fd12feaba') {
            throw 'The exact restored 05 predecessor and dormant 06 native identity are not commissioned.'
        }
    } elseif ($FromFailedPlatformPreflight333) {
        $manualRetry = $diagnostic.platformPreflight333Retry
        $manualPredecessor = $diagnostic.platformPreflight333
        $approvedManual = @('333dec1605','d1baf3e5-28e1-483f-ada1-68b50cfd7841','50b173f6-d4bd-4e1a-939a-851cf59bfe37',
            '4213c03d-29c2-4f17-b7fa-8afe4ac7f3ff')
        $retiredTenants += @($diagnostic.manual333.tenant,$diagnostic.manual333Retry.tenant,$diagnostic.manual333Next.tenant)
        $olderRollouts += @($diagnostic.manual333.rollout,$diagnostic.manual333Retry.rollout,$diagnostic.manual333Next.rollout)
        $intendedVoiceImage = $platformFaultVoiceImage
        if ($manualRetry.predecessorVoiceImage -cne $intendedVoiceImage -or $manualPredecessor.voice -cne $intendedVoiceImage -or
            $manualRetry.binding -cne '53f972eb-8f8d-4c13-b24a-7b37676b93d2' -or $manualRetry.runtime -cne 'd098987d-b373-4aa1-8b76-2b97ea475c1b' -or
            $manualRetry.generation -cne '1e16bdd4-3ff0-458d-bdd7-de3c42ca9f7e' -or
            $manualRetry.voicewatchSHA256 -cne 'e7fc53a937a57b689c7bfacf5ce3f0b759035fdd841d08f3185a67cf4bfd3f67') {
            throw 'The exact 05 platform preflight image and identities are not commissioned.'
        }
    } elseif ($FromThirdManual333) {
        $manualRetry = $diagnostic.platformPreflight333
        $manualPredecessor = $diagnostic.manual333Next
        $approvedManual = @('333dec1604','ca715421-25df-4076-9a3e-359b29984e04','21a34ac9-6c4a-42a7-aa71-b940e20beb0c',
            'f0868ca0-7668-49ec-bf67-ef22b907b121')
        $retiredTenants += @($diagnostic.manual333.tenant,$diagnostic.manual333Retry.tenant)
        $olderRollouts += @($diagnostic.manual333.rollout,$diagnostic.manual333Retry.rollout)
        $intendedVoiceImage = $platformFaultVoiceImage
        if ($manualRetry.predecessorVoiceImage -cne $manual333VoiceImage -or $manualPredecessor.voice -cne $manual333VoiceImage -or
            $manualRetry.runtime -cne 'cbce5d8c-2868-4133-bab5-4b6bf56abe39' -or
            $manualRetry.generation -cne 'cb653ce5-e874-4765-a658-d74f9cd06ddf' -or
            $manualRetry.voicewatchSHA256 -cne 'e7fc53a937a57b689c7bfacf5ce3f0b759035fdd841d08f3185a67cf4bfd3f67') {
            throw 'The exact 04 platform preflight image and native identities are not commissioned.'
        }
    } elseif ($FromSecondManual333) {
        $manualRetry = $diagnostic.manual333Next
        $manualPredecessor = $diagnostic.manual333Retry
        $approvedManual = @('333dec1603','3a02c610-cf7d-4d2e-b376-aef696e5f9fd','1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4',
            '2f74d157-61fb-4e3b-84ce-fb7ff334cb76')
        $retiredTenants += $diagnostic.manual333.tenant
        $olderRollouts += $diagnostic.manual333.rollout
    } else {
        $manualRetry = $diagnostic.manual333Retry
        $manualPredecessor = $diagnostic.manual333
        $approvedManual = @('333dec1602','1248ef6c-2b59-4a36-b496-772549d4ac45','2657b2fa-2ca7-47d3-89a5-8284f88a9b9b',
            '01c5a95a-493f-45a2-b782-a1dd70183273')
    }
    if ((@($manualRetry.scope,$manualRetry.tenant,$manualRetry.queue,$manualRetry.workflow) -join '|') -cne ($approvedManual -join '|') -or
        $manualRetry.workflowRevision -ne 1 -or $manualPredecessor.tenant -cnotmatch $uuid -or $manualPredecessor.queue -cnotmatch $uuid -or
        $manualPredecessor.binding -cnotmatch $uuid -or $manualPredecessor.rollout -cnotmatch '\A[a-f0-9]{10}\z' -or
        $manualRetry.runtime -cnotmatch $uuid -or $manualRetry.postgresPod -cnotmatch $uuid -or
        $manualRetry.voice -cne $intendedVoiceImage) { throw 'The exact Station continuation or its predecessor is not commissioned.' }
}
if ($manualContinuation -and !$Prepare) {
    if (
        $manualRetry.binding -cnotmatch $uuid -or $manualRetry.runtime -cnotmatch $uuid -or
        $manualRetry.platformPod -cnotmatch $uuid -or $manualRetry.postgresPod -cnotmatch $uuid -or $manualRetry.nativeSecretUID -cnotmatch $uuid -or
        $manualRetry.nativeSecret -cnotmatch '\Acallback-station-native-[a-f0-9]{12}\z' -or
        $manualRetry.predecessorSipUID -cnotmatch $uuid -or $manualRetry.voice -cne $intendedVoiceImage -or
        $manualRetry.platform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z' -or
        (!$faultContinuation -and !$noAnswerContinuation -and $manualRetry.voicewatchSHA256 -cne $diagnostic.manual333.voicewatchSHA256) -or
        (!$noAnswerContinuation -and $manualRetry.browserSHA256 -cne $diagnostic.browserSHA256) -or
        ($noAnswerContinuation -and ((!$FromColdNoAnswer333 -and $manualRetry.predecessorBrowserSHA256 -cne $diagnostic.browserSHA256) -or
            $manualRetry.browserSHA256 -cne 'fd0068821a2968d84790bae8734e4094c48389a87046d0e592c84aea16abd00e')) -or
        (@($tenant,$queue,$binding,$BootstrapCredentialScope,$DeliveryCredentialScope) -join '|') -cne
            (@($manualRetry.tenant,$manualRetry.queue,$manualRetry.binding,$manualRetry.bootstrap,$manualRetry.delivery) -join '|')) {
        throw 'The 3.33 manual retry requires its exact commissioned tenant, workflow, image and credentials.'
    }
    $retiredTenants += $manualPredecessor.tenant
    $olderRollouts += 'c3f479490f'
    $targetReplacement = $manualRetry.scope
    $platformImage = $manualRetry.platform
    $candidateImage = $manualRetry.voice
    $postgresUID = $manualRetry.postgresPod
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
    if ($FromNineteenthReplacement -and $pod.metadata.uid -cne '59c0d67f-d99b-423c-a9ab-b0030e6d4f75') {
        throw 'The Platform Pod differs from the commissioned 3.33 manual replacement.'
    }
    if ($manualContinuation -and $pod.metadata.uid -cne $manualRetry.platformPod) {
        throw 'The Platform Pod differs from the commissioned 3.33 manual retry.'
    }
    if ($targetReplacement -and ($platform.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne $targetReplacement -or
        $pod.metadata.annotations.'projectpoutine.station-replacement' -cne $targetReplacement)) {
        throw 'Platform does not have the exact replacement scope.'
    }
    $liveActor = $pod.spec.containers[0]
    Assert-RekeyTrustMount @($template,$pod.spec) $BootstrapCredentialScope '/callback-station-profile-tls'
    Assert-RekeyTrustMount @($template,$pod.spec) $DeliveryCredentialScope '/callback-station-delivery-tls'
    $runtime = Literal $actor 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME'
    if ($runtime -cnotmatch $uuid -or ($manualContinuation -and $runtime -cne $manualRetry.runtime)) {
        throw 'Platform lacks the installed native runtime.'
    }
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
    $expected = '59510110b2733ccffb42c2927695b9657bef55d7b8469785fc06150aa6847072'
    if (($FromNineteenthReplacement -or $manualContinuation) -and $Pod.spec.containers[0].image -ceq $manual333VoiceImage) {
        $expected = 'cf655a00d459e40bba6bf96a48678ac60924c837d06edb3bc64e1c0e16fe3874'
    }
    if ($faultContinuation -and $Pod.spec.containers[0].image -ceq $platformFaultVoiceImage) {
        $expected = $manualRetry.voicewatchSHA256
    }
    if ($noAnswerContinuation) {
        if ($Pod.spec.containers[0].image -ceq $platformFaultVoiceImage) { $expected = $manualPredecessor.voicewatchSHA256 }
        elseif ($noAnswerRekey -and $Pod.spec.containers[0].image -ceq $intendedVoiceImage) {
            $expected = 'b28e56c546c4aab94e3304806ea6e9261b7ecb51e680175b50eb957995773ebf'
        }
    }
    if ($pin -cnotmatch $hex -or $binary -cnotmatch "^$expected\s+/opt/freeswitch/bin/voicewatch$") {
        throw 'The installed native key or packaged binary did not match the exact physical candidate.'
    }
    $pin
}

function Assert-NoAnswerRekeyTrust {
    if (!$noAnswerRekey) { return }
    $seen = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    if ($FromColdNoAnswer333) {
        foreach ($priorRole in 'station','recipient','apply') {
            [void]$seen.Add($manualPredecessor."${priorRole}TLSSecretUID")
            [void]$seen.Add($manualPredecessor."${priorRole}Leaf")
        }
    }
    foreach ($role in @('station','recipient','apply')) {
        $uid = $manualRetry."${role}TLSSecretUID"
        $leaf = $manualRetry."${role}Leaf"
        $name = "$DeliveryCredentialScope-no-answer-$role"
        $response = Kube get secret $name -o 'jsonpath={.metadata.uid}|{.immutable}|{.type}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.callback-tenant}|{.metadata.labels.projectpoutine\.callback-replacement}|{.metadata.labels.projectpoutine\.callback-purpose}|{.metadata.deletionTimestamp}|{.data.tls\.crt}'
        $parts = $response -split '\|',9
        if ($uid -cnotmatch $uuid -or $leaf -cnotmatch $hex -or !$seen.Add($uid) -or !$seen.Add($leaf) -or
            $parts.Count -ne 9 -or ($parts[0..7] -join '|') -cne "$uid|true|Opaque|v2|$tenant|$targetReplacement|no-answer-$role|") {
            throw 'The no-answer role TLS Secret or leaf is stale or outside its exact commission.'
        }
        $cert = Read-Cert ([Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($parts[8])))
        try {
            $dns = "callback-no-answer-$role.projectpoutine-v2.internal"
            if ((Cert-SHA $cert) -cne $leaf -or $cert.Subject -cne "CN=$dns" -or
                $cert.GetNameInfo('DnsName',$false) -cne $dns -or $cert.NotBefore.ToUniversalTime() -gt [DateTime]::UtcNow -or
                $cert.NotAfter.ToUniversalTime() -le [DateTime]::UtcNow) {
                throw 'A no-answer role leaf does not match its exact frozen purpose and fingerprint.'
            }
        } finally { $cert.Dispose() }
    }
}

function Confirm-RekeyStorage($Records) {
    $state = [ordered]@{ 'voice-observations'=$null }
    foreach ($record in $Records) {
        $state[$record.previousName] = $null
        foreach ($previousRollout in $olderRollouts) {
            $initialName = $record.previousName -creplace '[a-f0-9]{10}$',$previousRollout
            $state[$initialName] = $null
        }
    }
    $expected = 1 + 7 * (1 + $olderRollouts.Count)
    if ($FromColdNoAnswer333) {
        foreach ($lane in 'station','recipient') {
            foreach ($historicScope in '333dec1606','333dec1607','333dec1608','333dec1609','333dec1610') {
                $state["callback-station-no-answer-$lane-spool-$historicScope"] = $null
                $expected++
            }
        }
    }
    # Read only named objects. Take a fresh snapshot on every before/after check.
    $claimIndex = @{}
    $volumeIndex = @{}
    $names = @($state.Keys)
    foreach ($kind in 'pvc','pv') {
        $index = if ($kind -eq 'pvc') { $claimIndex } else { $volumeIndex }
        for ($i=0; $i -lt $names.Count; $i+=9) {
            $batch = @($names[$i..([Math]::Min($i+8,$names.Count-1))])
            $result = Kube get $kind @batch -o json | ConvertFrom-Json
            $items = if ($batch.Count -eq 1) { $result } else { $result.items }
            foreach ($item in $items) { $index.Add($item.metadata.name,$item) }
        }
        if ($index.Count -ne $expected) { throw "Incomplete $kind readback." }
        if ($kind -eq 'pvc') {
            $names = @($claimIndex.Values | ForEach-Object { $_.spec.volumeName })
            if (@($names | Where-Object { $_ -cnotmatch '^pvc-[0-9a-f-]{36}$' }).Count) { throw 'Unexpected V2 volume name.' }
        }
    }
    foreach ($name in @($state.Keys)) { $state[$name] = Assert-BoundClaim $name '' $claimIndex $volumeIndex }
    $locations = @($state.Values | ForEach-Object { $_ -split '\|' })
    if ($state.Count -ne $expected -or @($locations | Sort-Object -Unique).Count -ne 2 * $expected) {
        throw 'The original observation and physical spools are not disjoint.'
    }
    $state
}

function Read-ProtectedSipPlan([string] $PlanScope = $Scope,[switch] $PlatformPreflight) {
    $baseline = Kube get configmap voice-switch -o json | ConvertFrom-Json
    if ($PlatformPreflight) {
        New-CallbackStationPlatformPreflightSipConfigMap -Baseline $baseline -Scope $PlanScope -ReplacementScope $manualRetry.scope
    } else { New-CallbackStationProtectedSipConfigMap -Baseline $baseline -Scope $PlanScope }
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

function Test-RekeyAdmissionTemplate($Server,$Rendered) {
    if ($noAnswerRekey) {
        $serverJSON = (Json $Server) | ConvertFrom-Json
        $renderedJSON = (Json $Rendered) | ConvertFrom-Json
        return @(Compare-RekeyStructure $serverJSON $renderedJSON | Select-Object -First 1).Count -eq 0
    }
    Same $Server $Rendered
}

function Compare-RekeyStructure($Server,$Rendered,[string] $Path = 'template') {
    if ($Server -is [Collections.IList] -and $Rendered -is [Collections.IList] -and $Server.Count -eq $Rendered.Count) {
        for ($index=0; $index -lt $Server.Count; $index++) {
            Compare-RekeyStructure $Server[$index] $Rendered[$index] "$Path[$index]"
        }
    } elseif ($Server -is [PSCustomObject] -and $Rendered -is [PSCustomObject]) {
        $names = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
        foreach ($property in @($Server.PSObject.Properties) + @($Rendered.PSObject.Properties)) { [void]$names.Add($property.Name) }
        foreach ($name in $names) {
            if ($Server.PSObject.Properties[$name].Name -cne $name) { "$Path.$name (renderer only)" }
            elseif ($Rendered.PSObject.Properties[$name].Name -cne $name) { "$Path.$name (server only)" }
            else { Compare-RekeyStructure $Server.PSObject.Properties[$name].Value $Rendered.PSObject.Properties[$name].Value "$Path.$name" }
        }
    } elseif (!(Same $Server $Rendered)) { $Path }
}

function Assert-PlatformPreflightRekeyAdmission($InputRecord,$Sip,$Plan) {
    $manifest = $Sip.Manifest
    $manifest.metadata.labels['projectpoutine.callback-tenant'] = $tenant
    $manifest.metadata.labels['projectpoutine.callback-purpose'] = $InputRecord.purpose
    $reply = (Json $manifest) | & $kubectl @kubeScope create --dry-run=server -f - -o json 2>$null
    if ($LASTEXITCODE -or !$reply) { throw 'The exact 04 fault SIP ConfigMap did not pass server dry-run.' }
    $map = $reply | ConvertFrom-Json
    if ($map.kind -cne 'ConfigMap' -or !$map.immutable -or $map.metadata.name -cne $manifest.metadata.name -or
        $map.metadata.namespace -cne $manifest.metadata.namespace -or $map.metadata.ownerReferences -or $map.binaryData -or
        @($map.metadata.labels.PSObject.Properties).Count -ne $manifest.metadata.labels.Count -or
        @($manifest.metadata.labels.GetEnumerator() | Where-Object { $map.metadata.labels.($_.Key) -cne $_.Value }).Count -or
        @($manifest.metadata.annotations.GetEnumerator() | Where-Object { $map.metadata.annotations.($_.Key) -cne $_.Value }).Count -or
        @($map.data.PSObject.Properties).Count -ne 1 -or $map.data.'freeswitch.xml' -cne $manifest.data.'freeswitch.xml') {
        throw 'Server dry-run changed the 04 fault map scope or exact public XML.'
    }
    $candidate = Invoke-RekeyCAS $Plan.Patch -DryRun
    if (!(Test-RekeyAdmissionTemplate $candidate.spec.template $Plan.ReplacementTemplate)) {
        if ($PreviewNoAnswerRekey) {
            $server = (Json $candidate.spec.template) | ConvertFrom-Json
            $rendered = (Json $Plan.ReplacementTemplate) | ConvertFrom-Json
            $paths = @(Compare-RekeyStructure $server $rendered | Select-Object -First 12) -join ', '
            throw "Server dry-run changed rekey scope $($Plan.Scope) at $paths."
        }
        throw "Server dry-run changed the Voice template outside exact rekey scope $($Plan.Scope)."
    }
}

function Assert-ProtectedSipMap($Record,$Plan) {
    Assert-ScopedInput $Record
    $candidate = Kube get configmap $Record.name -o json | ConvertFrom-Json
    if ($candidate.metadata.uid -cne $Record.uid) { throw 'The immutable protected Station SIP ConfigMap UID changed.' }
    if ($Plan.ReplacementScope) { Assert-CallbackStationPlatformPreflightSipConfigMap -Candidate $candidate -Plan $Plan }
    else { Assert-CallbackStationProtectedSipConfigMap -Candidate $candidate -Plan $Plan }
}

function Assert-PredecessorSipMap($Plan) {
    $prior = Kube get configmap $Plan.Manifest.metadata.name -o json | ConvertFrom-Json
    $priorUID = if ($manualContinuation) { $manualRetry.predecessorSipUID }
        elseif ($FromNineteenthReplacement) { '07f7a11a-ddc9-4032-8016-031d442f668b' }
        elseif ($FromEighteenthReplacement) { '5b7cdbe4-0a17-468a-871f-c725feb4b6bf' }
        elseif ($FromSeventeenthReplacement) { '0d2283a9-bf83-4686-9afb-83dc8c6b8565' }
        elseif ($FromSixteenthReplacement) { '8249a524-12df-477f-a9d7-499e2ca23285' }
        elseif ($FromFifteenthReplacement) { 'affea06b-964f-4297-8a40-e43b6cc3a5b0' }
        elseif ($FromFourteenthReplacement) { '60ef1eef-1e5f-4bd6-8971-aa3b2dcba405' }
        elseif ($FromThirteenthReplacement) { '3f027488-5deb-4454-b103-f9c8fb93b7df' }
        elseif ($FromTwelfthReplacement) { '791c7055-5df4-4362-9008-b61f352f05e3' }
        elseif ($FromEleventhReplacement) { '0f6e6ee8-4c33-4259-845b-c2a97819eae7' }
        elseif ($FromTenthReplacement) { '3063fc85-5d45-48ef-a149-ce52dc328112' }
        elseif ($FromNinthReplacement) { '42420d66-03f1-4970-9f98-a10d28f3e7cb' } else { 'fa5f84c6-bc28-40d9-8f2e-1e17d48f23ed' }
    $priorTenant = if ($manualContinuation) { $manualPredecessor.tenant }
        elseif ($FromNineteenthReplacement) { 'f11a134e-a45b-4e7c-b30e-dd50bade68f1' }
        elseif ($FromEighteenthReplacement) { '7b6416af-d990-4052-a2c2-e1312a18bcad' }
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

function Assert-ManualRetryAuthority($Pod) {
    if (!$manualContinuation) { return }
    $mounted = @($Pod.spec.volumes | Where-Object name -CEQ 'callback-station-native')
    if ($mounted.Count -ne 1 -or $mounted[0].secret.secretName -cne $manualRetry.nativeSecret -or
        (Kube get secret $manualRetry.nativeSecret -o 'jsonpath={.metadata.uid}') -cne $manualRetry.nativeSecretUID -or
        (Kube exec $Pod.metadata.name -c voice-switch '--' cat /voice-runtime/station-qa-runtime) -cne $manualRetry.runtime) {
        throw 'The commissioned retry native Secret and runtime are not mounted.'
    }
    $query = @"
BEGIN READ ONLY;
SELECT (SELECT system_identifier FROM pg_control_system())=7714077369538420775
   AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
   AND EXISTS (SELECT FROM v2_voice.bindings b JOIN v2_voice.workflow_bindings w
       ON (w.tenant_id,w.binding,w.queue_id)=(b.tenant_id,b.generation,b.queue_id)
       WHERE (b.tenant_id,b.generation,b.queue_id,w.workflow_id,w.revision)=
           ('$tenant','$binding','$queue','$($manualRetry.workflow)',1)
       AND b.enabled AND NOT b.drained AND w.effects_enabled AND w.callback_enabled AND NOT w.voicemail_enabled)
   AND EXISTS (SELECT FROM v2_voice.bindings b
       WHERE (b.tenant_id,b.generation,b.queue_id)=('$($manualPredecessor.tenant)',
           '$($manualPredecessor.binding)','$($manualPredecessor.queue)')
       AND NOT b.enabled AND b.drained);
ROLLBACK;
"@
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID -or
        (Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $query) -cne 't') {
        throw 'The exact retry workflow or drained prior binding could not be independently verified.'
    }
}

function Assert-NativePrepareIdle($Pod,$Profile,[string] $ExpectedRuntime) {
    $route = Kube get configmap voice-route-config -o json | ConvertFrom-Json
    $channels = Kube exec $Pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    $delivery = Kube exec $Pod.metadata.name -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
    $observed = Kube exec $Pod.metadata.name -c voice-observer '--' /opt/freeswitch/bin/voicewatch snapshot | ConvertFrom-Json
    $oldObserver = ($FromSecondManual333 -or $FromThirdManual333) -and $Pod.metadata.uid -ceq $Profile.prepareSourceVoicePod -and
        $ExpectedRuntime -ceq $Profile.predecessorNativeRuntime
    if ($oldObserver) {
        $generation = Kube exec $Pod.metadata.name -c voice-observer '--' printenv VOICE_BINDING_GENERATION
        $media = Kube exec $Pod.metadata.name -c voice-observer '--' printenv VOICE_MEDIA_ENABLED
        if ($generation -cne $manualPredecessor.binding -or $media -cne 'true' -or
            !$delivery.enabled -or !$delivery.mediaEnabled -or !$delivery.observing -or $delivery.lastOutcome -cne 'accepted') {
            throw 'The retired predecessor observer no longer matches its exact route and delivery state.'
        }
        if ($FromThirdManual333) {
            $protected = @(
                @('/station-executor/provision.json',400,723,'07f887ab473506951e0dd6aa158abb45a901d476f5d927d05a467db9536e36ac'),
                @('/station-sip-plan/browser.json',440,500,'03444b59f906b95c707f2e7972675c26c0f7615ef359077f253676c176341d0a'),
                @('/station-witness-provision/scope.json',440,307,'52b7a8d072b93fe32e0ee759d38a30fab373d6943ee54a7af54b9ea284f80eeb'),
                @('/station-executor/manual-retirement.json',400,646,'668ba5f77d67c4f307eec9d73c9f396d668978f5588ce619fe3321e593f6e782'),
                @('/station-executor/manual-retirement-2b3e42eb-8e82-4197-9730-42eadc71c708.started',600,0,'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855')
            )
        } else {
            $prefix = '/station-executor/manual-retirement-17ab01da-f83e-43c3-a7ef-12771359dc48'
            $protected = @(
            @('/station-executor/provision.json',400,723,'c94cbe2f73ccdcbe872cf1e8b1e81a25b0ba3e8609f6dbf561c24c44045edf07'),
            @('/station-sip-plan/browser.json',440,500,'3b6599f0fe1be2a128b62a65f4b19d18ba5e027e1a8c2e7cb98082eee851b7b6'),
            @('/station-witness-provision/scope.json',440,307,'05d1f0646e7fcd39a6ae8e37bfa686675aa0d16f5f164b9856669f75baadf799'),
            @('/station-executor/manual-retirement.json',400,646,'42e52d37bc432646267d2740f0e7cf3d618f5398c0cf739ae7f4dca95fa8a0eb'),
            @("$prefix.started",400,80,'2392df798cca5481d80b76914d8815bb4634a3cd54cdeacb865eb79af99d2634'),
            @("$prefix.confirmed",400,82,'0e5e2f144a960c65778805e5cc372a0128f9e08db5b91493bcb389f57dc41a6d')
            )
        }
        $paths = @($protected | ForEach-Object { $_[0] })
        $stats = @(Kube exec $Pod.metadata.name -c voice-switch '--' stat -c '%F|%a|%u|%g|%h|%s|%n' @paths)
        $hashes = @(Kube exec $Pod.metadata.name -c voice-switch '--' sha256sum @paths)
        $expectedStats = @($protected | ForEach-Object {
            $fileType = if ($_[2] -eq 0) { 'regular empty file' } else { 'regular file' }
            "$fileType|$($_[1])|65532|65532|1|$($_[2])|$($_[0])"
        })
        $expectedHashes = @($protected | ForEach-Object { "$($_[3])  $($_[0])" })
        if (($stats -join "`n") -cne ($expectedStats -join "`n") -or ($hashes -join "`n") -cne ($expectedHashes -join "`n")) {
            throw 'The exact retained predecessor native inputs or retirement receipt changed.'
        }
    } elseif ($delivery.enabled -or $delivery.mediaEnabled -or $delivery.observing) {
        throw 'The replacement observer still has active delivery switches.'
    }
    if ($route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $route.data.generation -or $route.data.mediaEnabled -ceq 'true' -or
        $route.data.browserEnabled -ceq 'true' -or @($channels | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1 -or
        $delivery.pending -ne 0 -or
        @($observed.observations | Where-Object state -CEQ 'open').Count -or
        (Kube exec $Pod.metadata.name -c voice-switch '--' cat /voice-runtime/station-qa-runtime) -cne $ExpectedRuntime -or
        (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $Profile.postgresPod) {
        throw 'The original Voice runtime or retired intake route is not idle.'
    }
    if (!$oldObserver) {
        Kube exec $Pod.metadata.name -c voice-switch '--' /bin/sh -ec `
            'test ! -e /station-executor/provision.json && test ! -e /station-sip-plan/browser.json && test ! -s /station-witness-provision/scope.json' | Out-Null
    }
    $query = @"
BEGIN READ ONLY;
SELECT (SELECT system_identifier FROM pg_control_system())=7714077369538420775
   AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
   AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled)
   AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation,queue_id)=
       ('$($manualPredecessor.tenant)','$($manualPredecessor.binding)','$($manualPredecessor.queue)')
       AND NOT enabled AND drained)
   AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
   AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
   AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>clock_timestamp());
ROLLBACK;
"@
    if ((Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $query) -cne 't') {
        throw 'Database authority is outside the retired native preparation boundary.'
    }
    if ($FromSecondManual333 -or $FromThirdManual333) {
        if ($route.metadata.uid -cne '9e7e9c29-619f-48f3-a621-f4222c0ca1d2' -or $route.metadata.deletionTimestamp -or
            $route.data.ingressAddress -cne '10.43.44.85' -or ($route.data.PSObject.Properties.Name -join '|') -cne 'ingressAddress') {
            throw 'The exact prior route ConfigMap is no longer closed.'
        }
        $historyName = if ($FromThirdManual333) { 'Read-Callback333CompletedManual.sql' } else { 'Read-Callback333RecoveredPhysicalPair.sql' }
        $history = [IO.File]::ReadAllText((Join-Path $PSScriptRoot $historyName))
        $roles = Get-CallbackStationReceiverRoleScope
        $roleSQL = ($roles.Values | ForEach-Object { "'$_'" }) -join ','
        $checks = "BEGIN READ ONLY;`n$history`nSELECT count(*)=$($roles.Count) FROM pg_authid WHERE rolname IN ($roleSQL) AND NOT rolcanlogin AND rolpassword IS NULL;`nROLLBACK;"
        if (((Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $checks) -join '|') -cne 't|t') {
            throw 'The exact predecessor proof or sealed callback database roles changed.'
        }
        $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
        $standbyBackup = if ($FromThirdManual333) { Join-Path $root '.cache/platform-completed-standby-333dec1603.json' }
            else { Join-Path $root '.cache/platform-recovered-standby-333dec1602.json' }
        $saved = Get-Item -LiteralPath $standbyBackup -Force
        if ($saved.PSIsContainer -or ($saved.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $saved.Length -gt 100000) {
            throw 'The original Platform template backup is unavailable.'
        }
        $original = [IO.File]::ReadAllText($saved.FullName) | ConvertFrom-Json
        $standby = New-CallbackStationPlatformStandby $original $manualPredecessor.scope `
            -RecoveredManual333:$FromSecondManual333 -CompletedManual333:$FromThirdManual333
        if ($platform.metadata.uid -cne $platformUID -or $platform.metadata.deletionTimestamp -or $platform.spec.replicas -ne 1 -or
            $platform.status.readyReplicas -ne 1 -or $platform.status.observedGeneration -ne $platform.metadata.generation -or
            (Get-CallbackStationStandbyTemplateSHA $platform.spec.template) -cne (Get-CallbackStationStandbyTemplateSHA $standby)) {
            throw 'The exact neutral Ready Platform no longer matches the predecessor template.'
        }
        Get-ControlledPod $platform 'platform-tenant' $standby.spec.containers[0].name $Profile.platform | Out-Null
    }
    if ($FromFailedPlatformPreflight333 -or $FromCompletedPlatformPreflight333) {
        $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
        $standby = Get-ControlledPod $platform 'platform-tenant' 'platform' $Profile.platform
        if ($route.metadata.uid -cne '9e7e9c29-619f-48f3-a621-f4222c0ca1d2' -or $route.metadata.deletionTimestamp -or
            $route.data.ingressAddress -cne '10.43.44.85' -or ($route.data.PSObject.Properties.Name -join '|') -cne 'ingressAddress' -or
            $platform.metadata.uid -cne $platformUID -or $platform.metadata.deletionTimestamp -or $platform.spec.replicas -ne 1 -or
            $standby.metadata.uid -cne $manualPredecessor.standbyPlatformPod -or
            (Get-CallbackStationStandbyTemplateSHA $platform.spec.template) -cne $manualPredecessor.standbyPlatformTemplateSHA256 -or
            $null -eq $delivery.pending -or $observed.connection -cne 'listening' -or
            @([Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() | Where-Object Port -EQ 28572).Count) {
            throw 'The restored predecessor Voice, neutral Platform or closed route changed.'
        }
        $proofScript = Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1'
        $proof = @(if ($FromCompletedPlatformPreflight333) {
            & $proofScript -AcceptanceScope '333dec1605' -EvidencePath $PredecessorEvidencePath -ProofOnly
        } else { & $proofScript -FailedReadyPreflight -ProofOnly })
        if ($proof.Count -ne 1 -or $proof[0] -isnot [string] -or !$proof[0].Trim()) {
            throw 'The retired predecessor attempt did not produce its exact proof.'
        }
        $history = $proof[0].Trim().TrimEnd(';')
        $roles = Get-CallbackStationReceiverRoleScope
        $roleSQL = ($roles.Values | ForEach-Object { "'$_'" }) -join ','
        $noAnswerSeal = if ($FromCompletedPlatformPreflight333) { @'
    AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_no_answer_station_report',
        'v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply') AND NOT rolcanlogin AND rolpassword IS NULL)=3
    AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ('v2_callback_no_answer_station_report',
        'v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'))
'@ }
        $checks = @"
BEGIN READ ONLY;
SELECT ($history) AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
    AND (SELECT count(*) FROM pg_authid WHERE rolname IN ($roleSQL) AND NOT rolcanlogin AND rolpassword IS NULL)=$($roles.Count)
    AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roleSQL))
$noAnswerSeal;
ROLLBACK;
"@
        $verified = $checks | & $kubectl @kubeScope exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
        if ($LASTEXITCODE -or $verified -cne 't') { throw 'The exact predecessor history or sealed role boundary changed.' }
    }
}

function Read-NativePrepareSecret([string] $Name,[string] $UID,[string] $Runtime) {
    $secret = Kube get secret $Name -o json | ConvertFrom-Json
    $keys = @('station-qa-key','station-bridge-key','station-recipient-admission-key','station-recipient-receipt-signing-seed',
        'station-physical-end-key','station-connected-media-key','station-qa-runtime')
    if ($secret.metadata.name -cne $Name -or $secret.metadata.uid -cne $UID -or $secret.metadata.namespace -cne $namespace -or
        $secret.metadata.labels.'projectpoutine.version' -cne 'v2' -or $secret.metadata.deletionTimestamp -or
        !$secret.immutable -or $secret.type -cne 'Opaque' -or
        ((@($secret.data.PSObject.Properties.Name) | Sort-Object) -join '|') -cne (($keys | Sort-Object) -join '|')) {
        throw 'The exact immutable native Secret or its seven reviewed keys changed.'
    }
    $unique = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    foreach ($key in $keys) {
        $value = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($secret.data.$key))
        if (($key -ceq 'station-qa-runtime' -and $value -cne $Runtime) -or
            ($key -cne 'station-qa-runtime' -and ($value -cnotmatch $hex -or !$unique.Add($value)))) {
            throw 'The reviewed native runtime or credential shape changed.'
        }
    }
    $secret.data
}

function Invoke-ManualRetryNativePrepare {
    $profile = $manualRetry
    $prepareImage = if ($faultContinuation -or $FromCompletedPlatformPreflight333) { $profile.predecessorVoiceImage } else { $profile.voice }
    if (($FromFirstManual333 -and $profile.runtime -cne '58de509d-1f5d-4838-ba43-fe9712ebaef8') -or
        ($FromSecondManual333 -and $profile.runtime -cne '7950b76b-aef8-4841-a6e6-42348c914d6c') -or
        (($FromSecondManual333 -or $faultContinuation -or $FromCompletedPlatformPreflight333) -and
            $profile.predecessorNativeRuntime -cne $manualPredecessor.runtime) -or
        $profile.prepareSourceVoicePod -cnotmatch $uuid -or $profile.prepareSourceReplicaSet -cnotmatch $uuid -or
        $profile.prepareSourceTemplateSHA256 -cnotmatch $hex -or $profile.postgresPod -cnotmatch $uuid -or $profile.predecessorSipUID -cnotmatch $uuid -or
        $profile.predecessorNativeSecretUID -cnotmatch $uuid -or $profile.predecessorNativeRuntime -cnotmatch $uuid -or
        $profile.predecessorNativeRuntime -ceq $profile.runtime -or $profile.nativeSecret -ceq $profile.predecessorNativeSecret -or
        @(@($profile.nativeSecret,$profile.predecessorNativeSecret) | Where-Object { $_ -cnotmatch '\Acallback-station-native-[a-f0-9]{12}\z' }).Count) {
        throw 'Native runtime preparation lacks the exact approved source and retry identities.'
    }
    $deployment = Get-Target
    $template = $deployment.spec.template
    $names = $template.spec.containers.name -join '|'
    $pod = Get-ControlledPod $deployment 'voice-switch' $names $prepareImage
    $owner = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($pod.metadata.uid -cne $profile.prepareSourceVoicePod -or $owner.Count -ne 1 -or
        $owner[0].uid -cne $profile.prepareSourceReplicaSet -or
        (Get-CallbackStationPhysicalRekeySHA256 $template) -cne $profile.prepareSourceTemplateSHA256 -or
        $template.metadata.annotations.$rolloutLabel -cne $manualPredecessor.rollout -or
        !(Same $template.spec.volumes $pod.spec.volumes) -or !(Same $template.spec.containers $pod.spec.containers) -or
        !(Same $template.spec.initContainers $pod.spec.initContainers)) {
        throw 'The exact reviewed predecessor Voice Pod, ReplicaSet and template did not survive retirement.'
    }
    Assert-VoiceInit $pod $template $prepareImage
    $sipPlan = Read-ProtectedSipPlan $manualPredecessor.rollout
    $sipMap = Kube get configmap $sipPlan.Manifest.metadata.name -o json | ConvertFrom-Json
    if ($sipMap.metadata.uid -cne $profile.predecessorSipUID -or $sipPlan.SHA256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -or
        ($FromCompletedPlatformPreflight333 -and ($sipMap.metadata.labels.'projectpoutine.callback-tenant' -cne $manualPredecessor.tenant -or
            $sipMap.metadata.labels.'projectpoutine.callback-purpose' -cne 'protected-station-sip'))) {
        throw 'Native preparation requires the original immutable protected SIP configuration.'
    }
    Assert-CallbackStationProtectedSipConfigMap -Candidate $sipMap -Plan $sipPlan
    Assert-ProtectedSipRuntime $pod $sipPlan
    Assert-NativePrepareIdle $pod $profile $profile.predecessorNativeRuntime
    $nativeAnchor = Get-RekeyNative $pod
    $oldCore = Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
    if ($oldCore -cnotmatch $uuid -or (($FromFailedPlatformPreflight333 -or $FromCompletedPlatformPreflight333) -and
        $oldCore -cne $profile.prepareSourceCore)) {
        throw 'The original Voice core identity is unavailable or changed.'
    }
    $storage = [ordered]@{}
    foreach ($name in @($template.spec.volumes.persistentVolumeClaim.claimName | Where-Object { $_ })) {
        $storage[$name] = Assert-BoundClaim $name ''
    }
    if ($storage.Count -ne 8) { throw 'Native preparation requires the original eight isolated Voice claims.' }
    $volume = @($template.spec.volumes | Where-Object name -CEQ 'callback-station-native')
    $mount = @($template.spec.containers[0].volumeMounts | Where-Object name -CEQ 'callback-station-native')
    if ($volume.Count -ne 1 -or $volume[0].secret.secretName -cne $profile.predecessorNativeSecret -or
        $volume[0].secret.defaultMode -ne 288 -or $volume[0].secret.optional -or $volume[0].secret.items -or
        $mount.Count -ne 1 -or $mount[0].mountPath -cne '/callback-station-native' -or
        !$mount[0].readOnly -or $mount[0].subPath -or $mount[0].subPathExpr -or
        (Kube get secret $profile.nativeSecret --ignore-not-found -o name)) {
        throw 'The original protected mount or fresh native Secret name changed.'
    }
    $oldData = Read-NativePrepareSecret $profile.predecessorNativeSecret $profile.predecessorNativeSecretUID $profile.predecessorNativeRuntime
    $preparation = New-CallbackStationNativePreparePatch $deployment $profile.predecessorNativeSecret $profile.nativeSecret
    $replacement = $preparation.Replacement
    $patch = $preparation.Patch
    $result = [ordered]@{action='native-prepare-preview';scope=$profile.scope;runtime=$profile.runtime;
        oldVoicePod=$pod.metadata.uid;oldReplicaSet=$owner[0].uid;oldSecret=$profile.predecessorNativeSecret;
        oldSecretUID=$profile.predecessorNativeSecretUID;oldCore=$oldCore;nativeSecret=$profile.nativeSecret;
        templateSHA256=(Get-CallbackStationPhysicalRekeySHA256 $replacement)}

    $data = [ordered]@{}
    foreach ($entry in $oldData.PSObject.Properties) { $data[$entry.Name] = $entry.Value }
    $data['station-qa-runtime'] = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($profile.runtime))
    $secret = [ordered]@{apiVersion='v1';kind='Secret';type='Opaque';immutable=$true;
        metadata=@{namespace=$namespace;name=$profile.nativeSecret;labels=@{'projectpoutine.version'='v2';
            'projectpoutine.callback-tenant'=$profile.tenant;'projectpoutine.callback-replacement'=$profile.scope}};data=$data}
    $secretPreviewJSON = (Json $secret) | & $kubectl @kubeScope create --dry-run=server -f - -o json 2>$null
    if ($LASTEXITCODE -ne 0 -or !$secretPreviewJSON) { throw 'Native Secret dry-run admission was not acknowledged.' }
    $secretPreview = $secretPreviewJSON | ConvertFrom-Json
    if ($secretPreview.kind -cne 'Secret' -or $secretPreview.type -cne 'Opaque' -or !$secretPreview.immutable -or
        $secretPreview.metadata.name -cne $profile.nativeSecret -or $secretPreview.metadata.namespace -cne $namespace -or
        $secretPreview.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $secretPreview.metadata.labels.'projectpoutine.callback-tenant' -cne $profile.tenant -or
        $secretPreview.metadata.labels.'projectpoutine.callback-replacement' -cne $profile.scope -or
        @($secretPreview.data.PSObject.Properties).Count -ne $data.Count) {
        throw 'Native Secret admission changed its immutable metadata or key set.'
    }
    foreach ($entry in $data.GetEnumerator()) {
        if ($secretPreview.data.($entry.Key) -cne $entry.Value) { throw 'Native Secret admission changed an exact credential.' }
    }
    $admitted = Invoke-RekeyCAS $patch -DryRun
    if (!(Same $admitted.spec.template $replacement)) { throw 'Native prepare admission changed more than the one mount.' }
    if (!$writeRekey) { $result | ConvertTo-Json -Compress; return }

    $newUID = (Json $secret) | & $kubectl @kubeScope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    if ($LASTEXITCODE -ne 0 -or $newUID -cnotmatch $uuid) { throw 'The fresh immutable native Secret was not acknowledged.' }
    try {
        $fresh = Read-NativePrepareSecret $profile.nativeSecret $newUID $profile.runtime
        foreach ($entry in $data.GetEnumerator()) {
            if ($fresh.($entry.Key) -cne $entry.Value) { throw 'The native Secret readback changed an immutable value.' }
        }
        if ((Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $pod.metadata.uid) {
            throw 'The exact original Voice Pod changed before the native mount CAS.'
        }
        Assert-NativePrepareIdle $pod $profile $profile.predecessorNativeRuntime
        $admitted = Invoke-RekeyCAS $patch -DryRun
        if (!(Same $admitted.spec.template $replacement)) { throw 'Native prepare admission changed more than the one mount.' }
        $applied = Invoke-RekeyCAS $patch
        if (!(Same $applied.spec.template $replacement)) { throw 'The committed Voice template differs from the admitted native mount.' }
        Kube rollout status deployment/voice-switch --timeout=110s | Out-Null
        $live = Get-ControlledPod (Get-Target) 'voice-switch' $names $prepareImage
        if ($live.metadata.uid -ceq $pod.metadata.uid -or !(Same $live.spec.volumes $replacement.spec.volumes) -or
            (Get-RekeyNative $live) -cne $nativeAnchor -or
            (Kube get secret $profile.predecessorNativeSecret -o 'jsonpath={.metadata.uid}') -cne $profile.predecessorNativeSecretUID -or
            (Kube get secret $profile.nativeSecret -o 'jsonpath={.metadata.uid}') -cne $newUID) {
            throw 'The original credential anchor, original Secret or new native mount changed.'
        }
        Assert-VoiceInit $live $replacement $prepareImage
        if ((Kube get configmap $sipPlan.Manifest.metadata.name -o 'jsonpath={.metadata.uid}') -cne $profile.predecessorSipUID) {
            throw 'The protected SIP ConfigMap changed during preparation.'
        }
        Assert-ProtectedSipRuntime $live $sipPlan
        Assert-NativePrepareIdle $live $profile $profile.runtime
        $newCore = Kube exec $live.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
        if ($newCore -cnotmatch $uuid -or $newCore -ceq $oldCore) { throw 'Native preparation did not receive a new exact switch core.' }
        foreach ($name in $storage.Keys) {
            if ((Assert-BoundClaim $name '') -cne $storage[$name]) { throw 'An original Voice claim changed during native preparation.' }
        }
        $result.action = 'native-prepared'
        $result.voicePod = $live.metadata.uid
        $result.replicaSet = @($live.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })[0].uid
        $result.core = $newCore
        $result.nativeSecretUID = $newUID
        $result | ConvertTo-Json -Compress
    } catch {
        throw "Native preparation did not verify. Both immutable Secrets were retained. $($_.Exception.Message)"
    }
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
    if ($Plan.ReplacementScope) {
        $probe = Get-CallbackStationPlatformPreflightSipNativeProbe -SHA256 $Plan.SHA256
        $encoded = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($probe.Replace([string][char]13,'')))
        if ((Kube exec $Pod.metadata.name -c voice-switch '--' /bin/bash -ec "source <(printf %s $encoded | base64 -d)") -cne
            'platform-preflight-station-sip-ready') { throw 'The exact 04 guard-absent SIP runtime did not pass its native readback.' }
        return
    }
    if ($noAnswerRekey) {
        $probe = Get-CallbackStationProtectedSipNativeProbe -SHA256 $Plan.SHA256
        $encoded = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($probe.Replace([string][char]13,'')))
        if ((Kube exec $Pod.metadata.name -c voice-switch '--' /bin/bash -ec "source <(printf %s $encoded | base64 -d)") -cne
            'protected-station-sip-ready') { throw 'The exact 06 SIP profile and UDP-only guard readback failed.' }
        return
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

if ($Prepare) {
    Invoke-ManualRetryNativePrepare
    return
}

$before = Get-Target
$old = $before.spec.template
$actorNames = $old.spec.containers.name -join '|'
$sourceVoiceImage = if ($faultContinuation -or $noAnswerContinuation) { $manualRetry.predecessorVoiceImage } else { $candidateImage }
$oldPod = Get-ControlledPod $before 'voice-switch' $actorNames $sourceVoiceImage
if ($noAnswerRekey -and
    (Kube exec $oldPod.metadata.name -c station-browser-adapter '--' sha256sum /opt/freeswitch/bin/browsermedia) `
    -cnotmatch "^$($manualRetry.predecessorBrowserSHA256)\s+/opt/freeswitch/bin/browsermedia$") {
    throw 'The 06 incumbent Browser executable did not match its exact predecessor pin.'
}
$owner = @($oldPod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
$replica = Kube get replicaset $owner[0].name -o json | ConvertFrom-Json
$plan = New-CallbackStationPhysicalWorkerRekey -Deployment $before -VoicePod $oldPod -ReplicaSet $replica `
    -BootstrapCredentialScope $BootstrapCredentialScope -DeliveryCredentialScope $DeliveryCredentialScope `
    -FromSecondReplacement:$FromSecondReplacement -FromThirdReplacement:$FromThirdReplacement `
    -FromFourthReplacement:$FromFourthReplacement -FromFifthReplacement:$FromFifthReplacement -FromSixthReplacement:$FromSixthReplacement `
    -FromSeventhReplacement:$FromSeventhReplacement -FromEighthReplacement:$FromEighthReplacement -FromNinthReplacement:$FromNinthReplacement -FromTenthReplacement:$FromTenthReplacement -FromEleventhReplacement:$FromEleventhReplacement -FromTwelfthReplacement:$FromTwelfthReplacement -FromThirteenthReplacement:$FromThirteenthReplacement -FromFourteenthReplacement:$FromFourteenthReplacement -FromFifteenthReplacement:$FromFifteenthReplacement -FromSixteenthReplacement:$FromSixteenthReplacement -FromSeventeenthReplacement:$FromSeventeenthReplacement -FromEighteenthReplacement:$FromEighteenthReplacement -FromNineteenthReplacement:$FromNineteenthReplacement -FromFirstManual333:$FromFirstManual333 -FromSecondManual333:$FromSecondManual333 -FromThirdManual333:$FromThirdManual333 -FromFailedPlatformPreflight333:$FromFailedPlatformPreflight333 -FromCompletedPlatformNoAnswerRekey333:$FromCompletedPlatformNoAnswerRekey333 -FromColdNoAnswer333:$FromColdNoAnswer333
$sipPlan = $null
$sipRecord = $null
$priorSipPlan = $null
if ($FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $sipPlan = Read-ProtectedSipPlan -PlatformPreflight:$faultContinuation
    Assert-ProtectedSipNetwork $oldPod
    $sipPurpose = if ($faultContinuation) { 'platform-preflight-sip' } else { 'protected-station-sip' }
    $sipInput = @($plan.RequiredInputs | Where-Object purpose -CEQ $sipPurpose)
    if ($sipInput.Count -ne 1 -or $sipInput[0].name -cne $sipPlan.Manifest.metadata.name -or
        ($faultContinuation -and $sipPlan.SHA256 -cne $manualRetry.faultSipSHA256) -or
        (Kube get configmap $sipInput[0].name --ignore-not-found -o name)) {
        throw 'The protected Station SIP ConfigMap is outside its fresh immutable scope.'
    }
}
if ($FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) {
    $priorSipPlan = Read-ProtectedSipPlan $plan.OriginalScope
    $guardedHash = if ($faultContinuation) { $sipPlan.RestorePlan.SHA256 } else { $sipPlan.SHA256 }
    if ($sipInput[0].previousName -cne $priorSipPlan.Manifest.metadata.name -or
        $guardedHash -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -or
        $priorSipPlan.SHA256 -cne $guardedHash) {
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
$rotationClaims = @($claimInputs | Where-Object previousName)
$newWitnessClaims = @($claimInputs | Where-Object { !$_.previousName })
if ($noAnswerRekey) {
    if ($rotationClaims.Count -ne 7 -or $newWitnessClaims.Count -ne 2) { throw 'The 06 rollout requires exactly seven rotated claims and two isolated witness claims.' }
    foreach ($record in $newWitnessClaims) {
        if (Kube get pvc $record.name --ignore-not-found -o name) { throw 'A 06 no-answer witness storage claim is already occupied.' }
    }
    Assert-NoAnswerRekeyTrust
}
$preserved = Confirm-RekeyStorage $rotationClaims
Assert-ScopedObjectsAbsent
Assert-Idle $oldPod
Assert-ManualRetryAuthority $oldPod

function Assert-RekeyBaseline($Pod) {
    if ((Kube get pod $Pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $Pod.metadata.uid -or
        !(Same $route (Get-RekeyRoute $old)) -or
        !(Same $preserved (Confirm-RekeyStorage $rotationClaims)) -or !(Same $platformState (Get-RekeyPlatform $nativePin)) -or
        (Get-RekeyNative $Pod) -cne $nativePin) { throw 'Voice, Platform, the native key, route, or original storage changed during the rekey.' }
    Assert-Idle $Pod
    Assert-ManualRetryAuthority $Pod
    Assert-NoAnswerRekeyTrust
    if ($sipPlan) {
        if ((Read-ProtectedSipPlan -PlatformPreflight:$faultContinuation).SHA256 -cne $sipPlan.SHA256) { throw 'The protected SIP baseline changed during the rekey.' }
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
    if ($faultContinuation) {
        Assert-PlatformPreflightRekeyAdmission $sipInput[0] $sipPlan $plan
        $preview.guardRestoreSHA256 = $sipPlan.RestorePlan.SHA256
    }
    if ($PreviewNoAnswerRekey) { Assert-PlatformPreflightRekeyAdmission $sipInput[0] $sipPlan $plan }
    $preview | ConvertTo-Json -Depth 8
    return
}

$created = [Collections.Generic.List[object]]::new()
$admitted = $null
$rolloutRequested = $false
try {
    if ($sipPlan) {
        if ($faultContinuation -or $noAnswerRekey) { Assert-PlatformPreflightRekeyAdmission $sipInput[0] $sipPlan $plan }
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
        -FromSeventhReplacement:$FromSeventhReplacement -FromEighthReplacement:$FromEighthReplacement -FromNinthReplacement:$FromNinthReplacement -FromTenthReplacement:$FromTenthReplacement -FromEleventhReplacement:$FromEleventhReplacement -FromTwelfthReplacement:$FromTwelfthReplacement -FromThirteenthReplacement:$FromThirteenthReplacement -FromFourteenthReplacement:$FromFourteenthReplacement -FromFifteenthReplacement:$FromFifteenthReplacement -FromSixteenthReplacement:$FromSixteenthReplacement -FromSeventeenthReplacement:$FromSeventeenthReplacement -FromEighteenthReplacement:$FromEighteenthReplacement -FromNineteenthReplacement:$FromNineteenthReplacement -FromFirstManual333:$FromFirstManual333 -FromSecondManual333:$FromSecondManual333 -FromThirdManual333:$FromThirdManual333 -FromFailedPlatformPreflight333:$FromFailedPlatformPreflight333 -FromCompletedPlatformNoAnswerRekey333:$FromCompletedPlatformNoAnswerRekey333 -FromColdNoAnswer333:$FromColdNoAnswer333
    $admitted = Invoke-RekeyCAS $plan.Patch -DryRun
    if (!(Test-RekeyAdmissionTemplate $admitted.spec.template $plan.ReplacementTemplate)) { throw 'Admission changed the exact rendered Voice rekey template.' }
    if ($sipPlan) { Assert-ProtectedSipMap $sipRecord $sipPlan }
    if ($priorSipPlan) { Assert-PredecessorSipMap $priorSipPlan }
    $rolloutRequested = $true
    $applied = Invoke-RekeyCAS $plan.Patch
    if (!(Same $applied.spec.template $admitted.spec.template)) { throw 'The applied Voice rekey differs from exact admission.' }
    Kube rollout status deployment/voice-switch --timeout=110s | Out-Null
    $deployed = Get-Target
    $newActorNames = $plan.ReplacementTemplate.spec.containers.name -join '|'
    $live = Get-ControlledPod $deployed 'voice-switch' $newActorNames $plan.ReplacementImage
    Assert-VoiceInit $live $plan.ReplacementTemplate $plan.ReplacementImage
    if (!(Same $deployed.spec.template $admitted.spec.template) -or $live.metadata.uid -ceq $oldPod.metadata.uid -or
        $live.metadata.annotations.$rolloutLabel -cne $plan.Scope) { throw 'The expected rekey Pod did not become Ready.' }
    foreach ($field in @('containers','initContainers','volumes','securityContext')) {
        if (!(Same $live.spec.$field $admitted.spec.template.spec.$field)) { throw "The rekey Pod changed exact $field." }
    }
    $browserPin = if ($noAnswerRekey) { $manualRetry.browserSHA256 } else { $diagnostic.browserSHA256 }
    if (($FromFifthReplacement -or $FromSixthReplacement -or $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement -or $FromNineteenthReplacement -or $manualContinuation) -and
        (Kube exec $live.metadata.name -c station-browser-adapter '--' sha256sum /opt/freeswitch/bin/browsermedia) `
        -cnotmatch "^$browserPin\s+/opt/freeswitch/bin/browsermedia$") {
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
    if ($faultContinuation) { $result.guardRestoreSHA256 = $sipPlan.RestorePlan.SHA256 }
    if ($noAnswerRekey) {
        $result.action = 'installed-standby-no-answer-rekey'
        $result.candidateScope = $targetReplacement
        $result.voicePodName = $live.metadata.name
        $liveOwner = @($live.metadata.ownerReferences | Where-Object controller)[0]
        $result.voiceReplicaSet = $liveOwner.uid
        $result.voiceReplicaSetName = $liveOwner.name
        $result.voiceCore = Kube exec $live.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
        if ($result.voiceCore -cnotmatch $uuid -or $result.voiceCore -ceq $manualRetry.deliveryVoiceCore) { throw 'No fresh authenticated no-answer Voice switch core.' }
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
        if ($sipPlan -and (Read-ProtectedSipPlan -PlatformPreflight:$faultContinuation).SHA256 -cne $sipPlan.SHA256) { throw 'The stock SIP configuration changed. Replacement resources were retained.' }
        if ($priorSipPlan) { Assert-PredecessorSipMap $priorSipPlan }
        $null = Set-Template $target $admitted.spec.template $old
    }
    if ($rolloutRequested) {
        Kube rollout status deployment/voice-switch --timeout=110s | Out-Null
        $target = Get-Target
        if (!(Same $target.spec.template $old)) { throw 'The original Voice template did not restore. Replacement resources were retained.' }
        $restored = Get-ControlledPod $target 'voice-switch' $actorNames $sourceVoiceImage
        Assert-VoiceInit $restored $old $sourceVoiceImage
        Assert-Idle $restored
        if ($priorSipPlan) { Assert-ProtectedSipRuntime $restored $priorSipPlan }
        if (!(Same $preserved (Confirm-RekeyStorage $rotationClaims))) { throw 'Original Voice storage changed. Replacement resources were retained.' }
    }
    for ($i=$created.Count-1; $i -ge 0; $i--) { Remove-Scoped $created[$i] }
    if ($sipPlan -and (Kube get configmap $sipInput[0].name --ignore-not-found -o name)) { throw 'Protected SIP cleanup left a scoped resource.' }
    Assert-ScopedObjectsAbsent
    throw $failure
}
