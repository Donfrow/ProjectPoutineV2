[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^sha256:[0-9a-f]{64}$')][string] $ExpectedDigest,
    [switch] $Media,
    [switch] $Observe,
    [switch] $Admission,
    [switch] $Callback335Baseline,
    [switch] $CurrentFreeSwitchQualification,
    [switch] $SurveyPromptQualification,
    [switch] $TransferQualification,
    [switch] $HoldQualification,
    [switch] $VoicemailQualification,
    [switch] $TimedIVRQualification,
    [switch] $SecurePauseQualification,
    [switch] $CallbackQualification,
    [switch] $CallbackCurrentCatalog,
    [switch] $CallbackCompositionCandidate,
    [switch] $CallbackCompositionInstalled,
    [guid] $CompositionPostgresPodUID,
    [ValidatePattern('\A(?-i:(?:332dec13ae|332dec13bf|332dec13c0|332dec13d1|332dec13e2|332dec13f3|332dec13f4|332dec13f5|332dec13f6|332dec13f7|332dec13f8|332dec13f9|332dec13fa|332dec13fb|332dec13fc|332dec13fd|332dec13fe|332dec13ff))\z')][string] $CompositionReplacementScope,
    [ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $CompositionVoicePodUID,
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $CompositionDeliveryScope,
    [ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $CompositionBinding,
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $ProtectedStationSipConfigScope,
    [switch] $ProtectedStationSipNative,
    [switch] $CallbackNativeGuard,
    [switch] $CallbackNativeBridge,
    [switch] $CallbackPeerBye,
    [switch] $CallbackReceiveTimestamp,
    [switch] $CallbackRecipientAcceptance,
    [switch] $CallbackRecipientRevocation,
    [switch] $CallbackStation,
    [switch] $CallbackStationBrowser,
    [switch] $CallbackStationBrowserIntent,
    [switch] $CallbackStationBrowserBridge,
    [switch] $CallbackStationBrowserNativeEnd,
    [switch] $CallbackStationBrowserRingingReceipt,
    [switch] $CallbackStationBrowserRingingApply,
    [switch] $CallbackStationBrowserRingingCancel,
    [switch] $CallbackStationBrowserRingingCancelLoss,
    [switch] $CallbackStationProofLoss,
    [switch] $CallbackStationObserverRecovery,
    [switch] $CallbackStationRecipient,
    [switch] $CallbackStationAdmissionWindow,
    [switch] $CallbackStationWindowedBridge,
    [ValidateSet('live','late','recovery','park')][string] $CallbackStationRecipientProvenance,
    [switch] $CallbackStationBridge,
    [switch] $CallbackStationNativeEnd,
    [switch] $CallbackStationRingingCancel,
    [switch] $CallbackStationNoAnswer,
    [switch] $CallbackStationTimerProvenance,
    [switch] $CallbackStationTimerWitness,
    [switch] $CallbackStationTimerObserver,
    [switch] $CallbackStationPersistence,
    [switch] $CallbackStationService,
    [switch] $CallbackStationBrowserLink,
    [switch] $CallbackStationRecipientEligibility,
    [switch] $CallbackStationCustodyTransfer,
    [switch] $CallbackStationBridgePilot,
    [switch] $CallbackStationRelayProtocol,
    [switch] $CallbackStationExecutorProtocol,
    [ValidateSet('positive','bad-password','bad-mac','kill-after-park','pair-delivery','executor-delivery','executor-stale-ready','browser-delivery','browser-stale-ready')][string] $CallbackStationRelayNativeMode,
    [ValidateSet('live','terminal-first')][string] $CallbackStationParkCheckpoint,
    [ValidateSet('live','stale')][string] $CallbackStationRecipientProof,
    [ValidateSet('both','partial')][string] $CallbackStationTerminalCustody,
    [ValidateSet('live','kill')][string] $CallbackStationPhysicalCustody,
    [ValidateSet('live','kill')][string] $CallbackStationCustodyContinuity,
    [ValidateSet('live','loss')][string] $CallbackStationPhysicalTransfer,
    [switch] $CallbackStationPhysicalAdmission,
    [ValidateSet('live','pre-rename','pre-ack')][string] $CallbackStationPhysicalParkProof,
    [ValidateSet('live','loss','preack')][string] $CallbackStationPhysicalParkIntake,
    [ValidateSet('live','grant-loss','native-ack-loss','expiry','revoke')][string] $CallbackStationPhysicalBridge,
    [ValidateSet('live','loss','one-way')][string] $CallbackStationPhysicalPickup,
    [switch] $CallbackStationPhysicalPickupHistory,
    [ValidateSet('live','absent','disabled','short')][string] $CallbackStationPhysicalConnectedMint,
    [ValidateSet('live','claim-loss','native-ack-loss','adapter-loss','generation-retire','end-after-setup')][string] $CallbackStationPhysicalConnectedMedia,
    [switch] $CallbackStationPhysicalConnectedEndReplyLoss,
    [switch] $CallbackStationPhysicalConnectedEndRetireFirst,
    [switch] $CallbackStationPhysicalConnectedEndAuthority,
    [ValidateSet('live','loss')][string] $CallbackStationPhysicalConnectedAgentEnd,
    [switch] $CallbackStationPhysicalEndDispatch,
    [ValidatePattern('^[0-9a-f]{64}$')][string] $PackagedPhysicalEndWorkerSHA,
    [ValidatePattern('^[0-9a-f]{64}$')][string] $PackagedCallbackBrowserSHA,
    [ValidateSet('live','loss')][string] $CallbackStationPhysicalEnd,
    [ValidateSet('live','loss','natural','partial','preack')][string] $CallbackStationPhysicalWrap,
    [switch] $CallbackStationPhysicalWrapRecipientBye,
    [switch] $CallbackStationPhysicalCPUHeadroom,
    [ValidateSet('live','loss')][string] $CallbackStationPhysicalComplete,
    [switch] $CallbackStationClaimAuthority,
    [switch] $CallbackStationReceiptIngress,
    [switch] $CallbackTimerReceiptIngress,
    [switch] $CallbackPickupProjection,
    [switch] $CallbackQualifiedPickupHistory,
    [switch] $CallbackLifecycle,
    [switch] $CallbackLifecycleChrome,
    [switch] $CallbackManualDeferral,
    [switch] $CallbackManualDeferralHTTP,
    [switch] $CallbackPlatformRetry,
    [switch] $CallbackPlatformRetryHTTP,
    [switch] $CallbackTerminalSettlement,
    [switch] $CallbackDurableEnd,
    [switch] $CallbackWrapRecovery,
    [switch] $CallbackNoAnswerClassification,
    [switch] $CallbackNoAnswerConsume,
    [switch] $CallbackDeferral,
    [switch] $CallbackDeferralWorker,
    [ValidatePattern('^sha256:[0-9a-f]{64}$')][string] $QualificationImageDigest,
    [switch] $RestartVoice,
    [string] $ExpectedOriginalPodUID
)

$ErrorActionPreference = 'Stop'
if ($CurrentFreeSwitchQualification) {
    $allowed = 'ExpectedDigest','SecurePauseQualification','CurrentFreeSwitchQualification','QualificationImageDigest','SurveyPromptQualification'
    if (!$SecurePauseQualification -or @($PSBoundParameters.Keys | Where-Object { $_ -notin $allowed }).Count -or
        $ExpectedDigest -cne 'sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74' -or
        $QualificationImageDigest -cne 'sha256:879d3dff640cdec00ed9527407aac9815f521b5e81586dcb6d17f9df515ad9d4') {
        throw 'Current FreeSWITCH qualification accepts only Secure Pause with the commissioned switch and disposable image.'
    }
}
if ($SurveyPromptQualification -and !$CurrentFreeSwitchQualification) { throw 'Survey testing requires the isolated pinned FreeSWITCH qualification.' }
$qualificationModes = @($TransferQualification,$HoldQualification,$VoicemailQualification,$TimedIVRQualification,$SecurePauseQualification,$CallbackQualification) | Where-Object { $_ }
if (@($qualificationModes).Count -gt 1 -or ($qualificationModes -and $RestartVoice)) {
    throw 'Select one disposable qualification and run it separately from a live voice restart.'
}
if ((($VoicemailQualification -or $TimedIVRQualification -or $SecurePauseQualification) -and !$QualificationImageDigest) -or
    ($QualificationImageDigest -and !($VoicemailQualification -or $TimedIVRQualification -or $SecurePauseQualification -or $CallbackQualification))) {
    throw 'Use the expressly imported candidate image digest with voicemail, timed IVR, Secure Pause or callback qualification.'
}
if (($CallbackQualification -or $TimedIVRQualification -or $SecurePauseQualification) -and ($Media -or $Observe -or $Admission)) {
    throw 'Run disposable callback, timed IVR and Secure Pause qualification separately from product voice fixtures.'
}
if ($CallbackNativeGuard -and (!$CallbackQualification -or !$QualificationImageDigest)) {
    throw 'The native callback guard requires callback qualification and an explicitly imported candidate digest.'
}
if ($CallbackNativeBridge -and !$CallbackNativeGuard) {
    throw 'The disposable callback bridge trial requires the native guard profile.'
}
if ($CallbackPeerBye -and !$CallbackNativeBridge) {
    throw 'The disposable peer BYE trial requires native bridge qualification.'
}
if ($CallbackReceiveTimestamp -and (!$CallbackNativeGuard -or $CallbackNativeBridge)) {
    throw 'The callback receive timestamp trial requires the native guard without bridge qualification.'
}
if ($CallbackRecipientAcceptance -and (!$CallbackNativeGuard -or $CallbackNativeBridge -or $CallbackReceiveTimestamp)) {
    throw 'The callback recipient acceptance trial requires its own native guard qualification run.'
}
if ($CallbackRecipientRevocation -and (!$CallbackNativeBridge -or $CallbackPeerBye)) {
    throw 'The callback recipient revocation trial requires its own native bridge qualification run.'
}
if ($CallbackStation -and (!$CallbackQualification -or !$QualificationImageDigest -or $CallbackNativeGuard)) {
    throw 'The protected station requires the disposable callback runner, its candidate digest and a separate run.'
}
if (($CallbackStationRelayProtocol -or $CallbackStationExecutorProtocol) -and
    (!$CallbackStation -or $CallbackStationBrowser -or $CallbackStationRecipient -or ($CallbackStationRelayProtocol -and $CallbackStationExecutorProtocol))) {
    throw 'Each Agent station protocol runs in its own isolated V2 Linux fixture.'
}
$shortWindowCandidate = 'sha256:630c874015ad1d6b21b0840bb7e2ee0a9a777c5736c1c12e2cb317f475a1728b'
$windowedBridgeCandidate = 'sha256:e9f033408bc82a9eeb760d5023f413ab1e564d4878219ee0c9564da351b7ca01'
$recipientParkCandidate = 'sha256:0b139e3afd544996410f6b52949b7cc2abc2e0a3783bfdae2f1e4d8ec7d865e5'
$physicalBridgeCandidate = 'sha256:d528a1cf6ce449a6b3b824290319cea156eaacf64c890ef14e43a655c8de4bdf'
$physicalEndCandidate = 'sha256:b18e50406e5b711e457179b41369e3d5a3908420a6012ba330abd54b0f594f62'
$physicalConnectedCandidate = 'sha256:03d87f269580d7f6add16202f105999ca85084f1757a7dcd1cc8fabd57dfe9be'
$physicalConnectedEndCandidate = 'sha256:d543d559ad1759397fa7fd7ec825394e5298645f316257c4ade4457aab00724e'
$postSetupNativeEnd = $CallbackStationPhysicalConnectedMedia -ceq 'end-after-setup'
$joinedConnectedEnd = [bool]$CallbackStationPhysicalConnectedAgentEnd
$packagedCallbackTools = [bool]($PackagedPhysicalEndWorkerSHA -or $PackagedCallbackBrowserSHA)
if ($CallbackCurrentCatalog -and (
    !$CallbackQualification -or $CallbackStationRelayNativeMode -cne 'browser-delivery' -or
    $CallbackStationPhysicalConnectedAgentEnd -cne 'live' -or
    $env:V2_CALLBACK_DELIVERY_PROJECTION_QA -cne '1' -or $env:V2_CALLBACK_PHYSICAL_DELIVERY_TRANSPORT_QA -cne '1' -or
    $env:V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA -or $RestartVoice -or $Observe -or $Media -or $Admission -or
    $ExpectedDigest -cne 'sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec' -or
    $QualificationImageDigest -cne $ExpectedDigest -or
    $PackagedPhysicalEndWorkerSHA -cne '5c78da0cbbb3c9e9f8b2329f2da4be09439a33691713a274a5090d96dcffc301' -or
    $PackagedCallbackBrowserSHA -cne '503d36e0cc5b8b864376c1cfc375f9182385b9ca81f68db2596bd518b2e1c5ad')) {
    throw 'The current callback catalog requires the exact packaged installed digest and positive isolated joined fixture.'
}
if ($CallbackCompositionCandidate -and (
    !$CallbackQualification -or
    $ExpectedDigest -cne 'sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec' -or
    $QualificationImageDigest -cne 'sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481' -or
    @($PSBoundParameters.Keys | Where-Object { $_ -notin @('CallbackQualification','CallbackCompositionCandidate','ExpectedDigest','QualificationImageDigest') }).Count)) {
    throw 'Composition candidate qualification requires only the pinned installed and candidate digests with the ordinary disposable callback fixture.'
}
$compositionSelectors = @('CompositionReplacementScope','CompositionVoicePodUID','CompositionDeliveryScope','CompositionBinding')
$compositionSelection = @($PSBoundParameters.Keys | Where-Object { $_ -in $compositionSelectors })
$replacementPostgresPinned = $PSBoundParameters.ContainsKey('CompositionPostgresPodUID')
if ($replacementPostgresPinned -and (!$CallbackCompositionInstalled -or $compositionSelection.Count -ne 4 -or
    $CompositionPostgresPodUID -eq [Guid]::Empty)) {
    throw 'A replacement PostgreSQL pod pin requires the exact installed composition scope.'
}
$installedCompositionDigest = 'sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481'
$diagnosticComposition = $null
if ($CompositionReplacementScope -cin @('332dec13e2','332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')) {
    $diagnosticComposition = Get-Content -LiteralPath (Join-Path $PSScriptRoot '../local/CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($diagnosticComposition.replacement -cne '332dec13e2' -or $diagnosticComposition.subsequentReplacement -cne '332dec13f3' -or
        $diagnosticComposition.protectedReplacement -cne '332dec13f4' -or
        ($CompositionReplacementScope -ceq '332dec13f5' -and $diagnosticComposition.preparedReplacement -cne $CompositionReplacementScope) -or
        ($CompositionReplacementScope -ceq '332dec13f6' -and $diagnosticComposition.tenthReplacement -cne $CompositionReplacementScope) -or
        ($CompositionReplacementScope -ceq '332dec13f7' -and $diagnosticComposition.eleventhReplacement -cne $CompositionReplacementScope) -or
        ($CompositionReplacementScope -ceq '332dec13f8' -and $diagnosticComposition.twelfthReplacement -cne $CompositionReplacementScope) -or
        ($CompositionReplacementScope -ceq '332dec13f9' -and $diagnosticComposition.thirteenthReplacement -cne $CompositionReplacementScope) -or
        ($CompositionReplacementScope -ceq '332dec13fa' -and $diagnosticComposition.fourteenthReplacement -cne $CompositionReplacementScope) -or
        ($CompositionReplacementScope -ceq '332dec13fb' -and $diagnosticComposition.fifteenthReplacement -cne $CompositionReplacementScope) -or
        ($CompositionReplacementScope -ceq '332dec13fc' -and ($diagnosticComposition.sixteenthReplacement -cne $CompositionReplacementScope -or
            $diagnosticComposition.sixteenthPlatform -cin @($diagnosticComposition.platform,$diagnosticComposition.twelfthPlatform,$diagnosticComposition.fourteenthPlatform) -or
            $diagnosticComposition.sixteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z')) -or
        ($CompositionReplacementScope -ceq '332dec13fd' -and ($diagnosticComposition.seventeenthReplacement -cne $CompositionReplacementScope -or
            $diagnosticComposition.seventeenthPlatform -cin @($diagnosticComposition.platform,$diagnosticComposition.twelfthPlatform,$diagnosticComposition.fourteenthPlatform,$diagnosticComposition.sixteenthPlatform) -or
            $diagnosticComposition.seventeenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z')) -or
        ($CompositionReplacementScope -ceq '332dec13fe' -and ($diagnosticComposition.eighteenthReplacement -cne $CompositionReplacementScope -or
            $diagnosticComposition.eighteenthPlatform -cin @($diagnosticComposition.platform,$diagnosticComposition.twelfthPlatform,$diagnosticComposition.fourteenthPlatform,
                $diagnosticComposition.sixteenthPlatform,$diagnosticComposition.seventeenthPlatform) -or
            $diagnosticComposition.eighteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z')) -or
        ($CompositionReplacementScope -ceq '332dec13ff' -and ($diagnosticComposition.nineteenthReplacement -cne $CompositionReplacementScope -or
            $diagnosticComposition.nineteenthPlatform -cin @($diagnosticComposition.platform,$diagnosticComposition.twelfthPlatform,$diagnosticComposition.fourteenthPlatform,
                $diagnosticComposition.sixteenthPlatform,$diagnosticComposition.seventeenthPlatform,$diagnosticComposition.eighteenthPlatform) -or
            $diagnosticComposition.nineteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z')) -or
        $diagnosticComposition.voice -cnotmatch '\Adocker\.io/projectpoutine-v2/voice@(sha256:[a-f0-9]{64})\z') {
        throw 'The exact diagnostic composition digest is missing.'
    }
    $installedCompositionDigest = $Matches[1]
}
if ($compositionSelection.Count -and (!$CallbackCompositionInstalled -or $compositionSelection.Count -ne 4 -or
    $CompositionVoicePodUID -ceq '9fa4e39a-afb1-4f3c-b6f6-037b050ad007' -or
    $CompositionDeliveryScope -cin @('db7cb79948',$CompositionReplacementScope) -or
    $CompositionBinding -ceq '1a53a236-fce9-4d4c-a41f-c4651cf9450d')) {
    throw 'The replacement composition requires all four exact scope pins on the installed callback qualification.'
}
if (($CompositionReplacementScope -cin @('332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')) -ne [bool]$ProtectedStationSipConfigScope -or
    ($ProtectedStationSipConfigScope -and (!$CallbackCompositionInstalled -or $ProtectedStationSipConfigScope -cne $CompositionDeliveryScope)) -or
    ($ProtectedStationSipNative -and !$ProtectedStationSipConfigScope)) {
    throw 'The protected SIP qualification requires the exact installed replacement composition and rollout configuration.'
}
if ($CallbackCompositionInstalled -and (
    !$CallbackQualification -or
    $ExpectedDigest -cne $installedCompositionDigest -or
    $QualificationImageDigest -cne $ExpectedDigest -or
    @($PSBoundParameters.Keys | Where-Object {
        $_ -notin (@('CallbackQualification','CallbackCompositionInstalled','ExpectedDigest','QualificationImageDigest',
            'ProtectedStationSipConfigScope','ProtectedStationSipNative','CompositionPostgresPodUID') + $compositionSelectors)
    }).Count)) {
    throw 'Installed composition qualification requires the exact rolled-out and fixture digest with the ordinary disposable callback fixture.'
}
$protectedStationStandby = $CallbackCurrentCatalog -or $CallbackCompositionCandidate -or $CallbackCompositionInstalled -or $Callback335Baseline -or $CurrentFreeSwitchQualification
if ($CurrentFreeSwitchQualification) {
    . (Join-Path $PSScriptRoot '../local/CallbackStationProtectedSipConfig.ps1')
}
if ($Callback335Baseline) {
    if ($RestartVoice -or $Admission -or $CallbackCurrentCatalog -or $CallbackCompositionCandidate -or $CallbackCompositionInstalled -or
        $ExpectedDigest -cne 'sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74') {
        throw '3.35 requires the sealed 3.33 pod and excludes replacement and composition.'
    }
    . (Join-Path $PSScriptRoot '../local/CallbackStationProtectedSipConfig.ps1')
}
if ($CallbackCompositionInstalled) { . (Join-Path $PSScriptRoot '../local/CallbackStationPhysicalWorkerLayout.ps1') }
if ($ProtectedStationSipConfigScope) { . (Join-Path $PSScriptRoot '../local/CallbackStationProtectedSipConfig.ps1') }
if ($ProtectedStationSipNative) {
    $CallbackStation = $true
    $CallbackStationRecipient = $true
}
if ($packagedCallbackTools -and (!$joinedConnectedEnd -or !$CallbackStationPhysicalEndDispatch -or
    !$QualificationImageDigest -or !$PackagedPhysicalEndWorkerSHA -or !$PackagedCallbackBrowserSHA)) {
    throw 'Packaged tools require both executable digests and the joined disposable End dispatcher.'
}
if ($CallbackStationPhysicalEndDispatch -and !$joinedConnectedEnd) {
    throw 'Disposable End dispatch requires the joined connected Agent End fixture.'
}
$physicalEndFixture = $CallbackStationPhysicalEnd -or $postSetupNativeEnd -or $joinedConnectedEnd
$connectedCandidate = if ($packagedCallbackTools) { $QualificationImageDigest }
    elseif ($postSetupNativeEnd -or $joinedConnectedEnd) { $physicalConnectedEndCandidate } else { $physicalConnectedCandidate }
$setupEndCandidate = if ($QualificationImageDigest -ceq $physicalConnectedEndCandidate) { $physicalConnectedEndCandidate } else { $physicalEndCandidate }
$physicalBrowserCandidate = if ($CallbackStationPhysicalConnectedMedia) { $connectedCandidate } elseif ($CallbackStationPhysicalEnd) { $setupEndCandidate } else { $physicalBridgeCandidate }
if (($CallbackStationPhysicalConnectedEndReplyLoss -or $CallbackStationPhysicalConnectedEndRetireFirst) -and
    (!$postSetupNativeEnd -or ($CallbackStationPhysicalConnectedEndReplyLoss -and $CallbackStationPhysicalConnectedEndRetireFirst))) {
    throw 'Select one connected End fault case within the native End after setup qualification.'
}
if ($CallbackStationPhysicalConnectedEndAuthority -and $CallbackStationPhysicalConnectedMedia -cne 'generation-retire') {
    throw 'Connected End SQL qualification requires the original confirmed media and independent generation retirement.'
}
if ($joinedConnectedEnd) {
    $expectedConnectedMedia = if ($CallbackStationPhysicalConnectedAgentEnd -ceq 'loss') { 'generation-retire' } else { 'end-after-setup' }
    if ($CallbackStationPhysicalConnectedMedia -cne $expectedConnectedMedia -or $CallbackStationPhysicalConnectedEndAuthority -or
        $CallbackStationPhysicalConnectedEndRetireFirst -or $CallbackStationPhysicalConnectedEndReplyLoss -or
        ($CallbackStationPhysicalConnectedAgentEnd -ceq 'live' -and ($CallbackStationPhysicalWrap -cne 'live' -or $CallbackStationPhysicalComplete -cne 'live')) -or
        ($CallbackStationPhysicalConnectedAgentEnd -ceq 'loss' -and ($CallbackStationPhysicalWrap -or $CallbackStationPhysicalComplete))) {
        throw 'Joined connected End requires its exact media mode and live-only Wrap-up and completion.'
    }
}
if ($CallbackStationPhysicalCPUHeadroom -and $CallbackStationPhysicalPickup -cne 'live') {
    throw 'The optional CPU headroom trial requires a disposable live physical pickup case.'
}
$physicalRelayImage = $QualificationImageDigest -ceq 'sha256:eb046d8bc51f6ed854e5cfef867298699ca8093f8e2a5389d10480c0c91426e8' -or
    ($CallbackStationPhysicalTransfer -and $QualificationImageDigest -ceq $shortWindowCandidate) -or
    ($CallbackStationPhysicalParkProof -and $QualificationImageDigest -ceq $recipientParkCandidate) -or
    ($CallbackStationPhysicalBridge -and $QualificationImageDigest -ceq $physicalBrowserCandidate)
if ($CallbackStationRelayNativeMode -and (!$CallbackStation -or $CallbackStationBrowser -or $CallbackStationRecipient -or
    $CallbackStationRelayProtocol -or $CallbackStationExecutorProtocol -or !$physicalRelayImage)) {
    throw 'Native Agent station relay qualification requires the pinned isolated station image and its own run.'
}
if ($CallbackStationParkCheckpoint -and $CallbackStationRelayNativeMode -cne 'executor-delivery') {
    throw 'The live Park checkpoint requires the isolated protected Agent station executor fixture.'
}
if ($CallbackStationRecipientProof -and $CallbackStationRelayNativeMode -cne 'browser-delivery') {
    throw 'Physical recipient eligibility requires the isolated signed-in Agent media fixture.'
}
if ($CallbackStationPhysicalCustody -and $CallbackStationRecipientProof -cne 'live') {
    throw 'Physical custody requires the isolated signed-in Agent and fresh recipient eligibility.'
}
if ($CallbackStationCustodyContinuity -and $CallbackStationPhysicalCustody -cne 'live') {
    throw 'Physical terminal continuity requires the live custody report and original Agent station.'
}
if ($CallbackStationPhysicalTransfer -and $CallbackStationCustodyContinuity -cne 'live') {
    throw 'Physical transfer requires the original live custody stream through the Agent terminal.'
}
if ($CallbackStationPhysicalAdmission -and (!$CallbackStationPhysicalTransfer -or
    $QualificationImageDigest -cne $(if ($CallbackStationPhysicalBridge) { $physicalBrowserCandidate } elseif ($CallbackStationPhysicalParkProof) { $recipientParkCandidate } else { $shortWindowCandidate }))) {
    throw 'Physical recipient admission requires the qualifying short-window switch image and real physical transfer.'
}
if ($CallbackStationPhysicalParkProof -and (!$CallbackStationPhysicalAdmission -or $CallbackStationPhysicalTransfer -cne 'live')) {
    throw 'Physical recipient Park proof requires the live first transfer and protected recipient admission.'
}
if ($CallbackStationPhysicalParkIntake -and $CallbackStationPhysicalParkProof -cne $(if ($CallbackStationPhysicalParkIntake -ceq 'preack') { 'pre-ack' } else { 'live' })) {
    throw 'Physical Park proof intake requires the corresponding original writer case.'
}
if ($CallbackStationPhysicalBridge -and ($CallbackStationPhysicalParkIntake -cne 'live' -or $QualificationImageDigest -cne $physicalBrowserCandidate)) {
    throw 'Physical bridge qualification requires acknowledged Park proof intake on the separately pinned native candidate.'
}
if ($CallbackStationPhysicalPickup -and $CallbackStationPhysicalBridge -cne 'live') {
    throw 'Physical pickup qualification requires the original live grant-bound bridge.'
}
if ($CallbackStationPhysicalPickupHistory -and ($CallbackStationPhysicalPickup -cne 'live' -or $CallbackStationPhysicalEnd)) {
    throw 'Physical pickup History requires its own completed live pickup case.'
}
if ($CallbackStationPhysicalConnectedMint -and ($CallbackStationPhysicalPickup -cne 'live' -or $CallbackStationPhysicalEnd)) {
    throw 'The connected lease mint check requires its own live physical pickup case.'
}
if ($CallbackStationPhysicalConnectedMedia -and (!$connectedCandidate -or $QualificationImageDigest -cne $connectedCandidate -or
    $CallbackStationPhysicalConnectedMint -cne 'live' -or $CallbackStationPhysicalPickup -cne 'live' -or
    $CallbackStationPhysicalEnd -or (!$joinedConnectedEnd -and ($CallbackStationPhysicalWrap -or $CallbackStationPhysicalComplete)) -or $CallbackStationPhysicalPickupHistory)) {
    throw 'Connected media qualification requires the pinned candidate, live pickup and live lease mint in its own run.'
}
if ($CallbackStationPhysicalEnd -and ($CallbackStationPhysicalPickup -cne 'live' -or $QualificationImageDigest -cne $setupEndCandidate)) {
    throw 'Physical End qualification requires live physical pickup on the pinned End candidate.'
}
if ($CallbackStationPhysicalWrapRecipientBye -and $CallbackStationPhysicalWrap -cnotin @('loss','partial','preack')) {
    throw 'A recipient BYE fault run requires loss, partial or preack Wrap-up qualification.'
}
$naturalPhysicalWrap = $CallbackStationPhysicalWrap -ceq 'natural' -or $CallbackStationPhysicalWrapRecipientBye
if ($CallbackStationPhysicalWrap -and !$naturalPhysicalWrap -and $CallbackStationPhysicalEnd -cne 'live' -and !$joinedConnectedEnd) {
    throw 'Physical Wrap-up qualification requires the live End and original physical pair.'
}
if ($naturalPhysicalWrap -and ($CallbackStationPhysicalEnd -or $CallbackStationPhysicalPickup -cne 'live')) {
    throw 'Natural physical Wrap-up requires the original live pickup without an Agent End request.'
}
if ($CallbackStationPhysicalComplete -and $CallbackStationPhysicalWrap -cne 'live') {
    throw 'Physical completion qualification requires the live original Wrap-up.'
}
if ($CallbackStationAdmissionWindow -and (!$CallbackStationRecipient -or $CallbackStationBridge -or $CallbackStationTerminalCustody -or
    $QualificationImageDigest -cnotin @($shortWindowCandidate,$windowedBridgeCandidate,$physicalBridgeCandidate))) {
    throw 'Native recipient admission-window qualification requires its own admission-only station trial.'
}
if ($CallbackStationWindowedBridge -and (!$CallbackStationRecipient -or $CallbackStationAdmissionWindow -or $CallbackStationBridge -or
    $CallbackStationTerminalCustody -or $CallbackStationBrowser -or
    $QualificationImageDigest -cnotin @($windowedBridgeCandidate,$physicalBridgeCandidate))) {
    throw 'The scoped native bridge requires its own pinned protected station and recipient trial.'
}
if ($CallbackStationRecipientProvenance -and (!$CallbackStationRecipient -or $CallbackStationAdmissionWindow -or
    $CallbackStationWindowedBridge -or $CallbackStationBridge -or $CallbackStationTerminalCustody -or $CallbackStationBrowser -or
    $QualificationImageDigest -cne $(if ($CallbackStationRecipientProvenance -ceq 'park') { $recipientParkCandidate } else {
        'sha256:ffb633fc5e3e56c8e7a90526ff08ec2baf4b02060357172f0d4bd191d15188bb' }))) {
    throw 'The recipient provenance trial requires its own pinned candidate and protected loopback profiles.'
}
if ($CallbackStationTerminalCustody -and (!$CallbackStation -or !$CallbackStationRecipient -or $CallbackStationBridge -or
    $CallbackStationBrowser -or $CallbackStationNativeEnd -or $CallbackStationRingingCancel -or $CallbackStationNoAnswer -or
    $CallbackStationTimerProvenance -or $CallbackStationTimerWitness -or $CallbackStationTimerObserver -or
    $QualificationImageDigest -cne 'sha256:eb046d8bc51f6ed854e5cfef867298699ca8093f8e2a5389d10480c0c91426e8')) {
    throw 'Terminal custody requires its separate admission-only protected station and recipient trial.'
}
if ($CallbackStationBrowserNativeEnd -and !$CallbackStationBrowserBridge) {
    throw 'Signed-in native End requires the disposable browser bridge fixture.'
}
if ($CallbackStationBrowserRingingReceipt -and (!$CallbackStationBrowserBridge -or $CallbackStationBrowserNativeEnd -or
    $CallbackStationObserverRecovery -or $CallbackStationProofLoss -or $CallbackStationPersistence -or $CallbackTimerReceiptIngress)) {
    throw 'Signed-in Ringing receipt qualification requires its own disposable browser bridge run.'
}
if ($CallbackStationBrowserRingingApply -and !$CallbackStationBrowserRingingReceipt) {
    throw 'Signed-in no-answer application requires the disposable Ringing receipt fixture.'
}
if ($CallbackStationBrowserRingingCancel -and (!$CallbackStationBrowserBridge -or $CallbackStationBrowserNativeEnd -or
    $CallbackStationObserverRecovery -or $CallbackStationProofLoss -or $CallbackStationBrowserRingingReceipt)) {
    throw 'Signed-in Ringing Cancel requires its own disposable browser bridge run.'
}
if ($CallbackStationBrowserRingingCancelLoss -and !$CallbackStationBrowserRingingCancel) {
    throw 'Ringing Cancel receipt loss requires the disposable Ringing Cancel fixture.'
}
$browserStationDigest = if ($CallbackStationBrowserRingingCancel) {
    'sha256:eb046d8bc51f6ed854e5cfef867298699ca8093f8e2a5389d10480c0c91426e8'
} elseif ($CallbackStationBrowserRingingReceipt) {
    'sha256:baf63b84de9b7815d0fee3e4468570995eefbc7e2ffc9498a674c4ca8c4d8b91'
} elseif ($CallbackStationBrowserNativeEnd) {
    'sha256:ef25719b3c6713386610b41f14bea2b071625bcf52310341c43c1507ce687da8'
} elseif ($CallbackStationBrowserBridge) {
    'sha256:cad3ae9e196f235556f8a75e3feacef02e88b3fb5b1f22ebede18b312ad81d87'
} else {
    'sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717'
}
if ($CallbackStationBrowser -and (!$CallbackStation -or $QualificationImageDigest -cne $browserStationDigest)) {
    throw 'The browser station fixture requires the qualified protected station image.'
}
if ($CallbackStationBrowserIntent -and (!$CallbackStationBrowser -or $CallbackStationBrowserBridge -or $CallbackStationPersistence)) {
    throw 'The pending browser connection requires a separate signed-in browser station run.'
}
if ($CallbackStationBrowserBridge -and (!$CallbackStationBrowser -or $CallbackStationPersistence)) {
    throw 'The joined browser bridge trial requires the disposable browser fixture and its own run.'
}
if ($CallbackStationProofLoss -and !$CallbackStationBrowserBridge) {
    throw 'The terminal witness loss case requires the joined browser bridge fixture.'
}
if ($CallbackStationObserverRecovery -and !$CallbackStationBrowserBridge) {
    throw 'Observer replacement qualification requires the disposable signed-in callback bridge fixture.'
}
if ($CallbackStationRecipient -and (!$CallbackStation -or $CallbackStationBrowser)) {
    throw 'The protected station recipient trial requires the isolated native station mode and its own run.'
}
if ($CallbackStationBridge -and (!$CallbackStationRecipient -or !$CallbackStation)) {
    throw 'The protected station bridge trial requires both disposable station and recipient profiles.'
}
if ($CallbackStationNativeEnd -and !$CallbackStationBridge) {
    throw 'The native callback End trial requires the disposable protected station bridge.'
}
if ($CallbackStationRingingCancel -and (!$CallbackStationBridge -or $CallbackStationNativeEnd -or $CallbackStationNoAnswer -or
    $CallbackStationTimerProvenance -or $CallbackStationTimerWitness -or $CallbackStationTimerObserver)) {
    throw 'Native Ringing Cancel requires the disposable station bridge and its own run.'
}
if ($CallbackStationNoAnswer -and (!$CallbackStationBridge -or $CallbackStationNativeEnd)) {
    throw 'The protected no-answer trial requires the disposable station bridge and its own run.'
}
if ($CallbackStationTimerProvenance -and (!$CallbackStationBridge -or $CallbackStationNoAnswer -or $CallbackStationNativeEnd)) {
    throw 'The native timer provenance trial requires the disposable station bridge and its own run.'
}
if ($CallbackStationTimerWitness -and (!$CallbackStationBridge -or $CallbackStationNoAnswer -or $CallbackStationNativeEnd -or $CallbackStationTimerProvenance)) {
    throw 'The native timer witness trial requires the disposable station bridge and its own run.'
}
if ($CallbackStationTimerObserver -and (!$CallbackStationBridge -or $CallbackStationNoAnswer -or $CallbackStationNativeEnd -or
    $CallbackStationTimerProvenance -or $CallbackStationTimerWitness)) {
    throw 'The physical timer observer trial requires the disposable station bridge and its own run.'
}
if ($CallbackStationPersistence -and !$CallbackStationBrowser) {
    throw 'The callback persistence trial requires the isolated PostgreSQL pod from the browser runner.'
}
if ($CallbackStationService -and (!$CallbackStationPersistence -or $CallbackStationClaimAuthority -or $CallbackStationReceiptIngress)) {
    throw 'The private callback station service requires a separate disposable PostgreSQL run with its own roles.'
}
if ($CallbackStationBrowserLink -and !$CallbackStationService) {
    throw 'The browser adapter link requires the private station service and disposable PostgreSQL.'
}
if ($CallbackStationRecipientEligibility -and !$CallbackStationBrowserLink) {
    throw 'Recipient eligibility requires the browser adapter link and disposable PostgreSQL.'
}
if ($CallbackStationCustodyTransfer -and !$CallbackStationRecipientEligibility) {
    throw 'Custody transfer requires the isolated recipient eligibility and PostgreSQL trial.'
}
if ($CallbackStationBridgePilot -and !$CallbackStationCustodyTransfer) {
    throw 'The scratch bridge grant requires the private callback custody transfer qualification.'
}
if ($CallbackStationClaimAuthority -and !$CallbackStationPersistence) {
    throw 'The callback claim authority trial requires the disposable PostgreSQL persistence runner.'
}
if ($CallbackStationReceiptIngress -and !$CallbackStationPersistence) {
    throw 'The callback receipt ingress trial requires the disposable PostgreSQL persistence runner.'
}
if ($CallbackTimerReceiptIngress -and (!$CallbackStationReceiptIngress -or $CallbackStationBrowserBridge)) {
    throw 'The typed timer receipt trial requires the isolated callback receipt ingress pilot.'
}
if ($CallbackPickupProjection -and !$CallbackStationReceiptIngress) {
    throw 'Callback pickup projection requires the disposable authenticated receipt ingestion pilot.'
}
if ($CallbackQualifiedPickupHistory -and (!$CallbackPickupProjection -or ($CallbackDeferral -and !$CallbackManualDeferral -and !$CallbackLifecycle))) {
    throw 'Qualified pickup History requires the disposable pickup projection or manual Call Later qualification.'
}
if ($CallbackLifecycle -and (!$CallbackQualifiedPickupHistory -or !$CallbackDeferral -or !$CallbackTerminalSettlement -or
    $CallbackPlatformRetry -or $CallbackManualDeferralHTTP)) {
    throw 'Callback lifecycle qualification requires its own History and deferral fixture with terminal settlement.'
}
if ($CallbackLifecycleChrome -and !$CallbackLifecycle) {
    throw 'Callback lifecycle Chrome requires its disposable PostgreSQL fixture.'
}
if ($CallbackTerminalSettlement -and !$CallbackPickupProjection) {
    throw 'Callback terminal settlement requires the disposable pickup projection pilot.'
}
if ($CallbackDurableEnd -and (!$CallbackTerminalSettlement -or !$CallbackStationClaimAuthority)) {
    throw 'Durable callback End requires the disposable terminal settlement and station claim authority pilots.'
}
if ($CallbackWrapRecovery -and (!$CallbackTerminalSettlement -or !$CallbackStationClaimAuthority -or $CallbackStationBrowserBridge)) {
    throw 'Callback Wrap-up recovery requires the isolated authenticated terminal settlement and station claim authority pilots.'
}
if ($CallbackNoAnswerClassification -and (!$CallbackTimerReceiptIngress -or !$CallbackDurableEnd)) {
    throw 'Callback no-answer classification requires typed timer receipt intake and the isolated durable End pilot.'
}
if ($CallbackNoAnswerConsume -and !$CallbackNoAnswerClassification) {
    throw 'Callback no-answer consumption requires the isolated no-answer classification pilot.'
}
if ($CallbackDeferral -and (!$CallbackStationBrowser -or !$CallbackStationPersistence -or !$CallbackNoAnswerConsume -or $CallbackStationService)) {
    throw 'Callback deferral qualification requires the disposable browser persistence and no-answer consumption pilots.'
}
if ($CallbackDeferralWorker -and (!$CallbackDeferral -or $CallbackLifecycle -or $CallbackManualDeferral -or $CallbackPlatformRetry)) {
    throw 'The real deferral worker requires its own disposable deferral qualification.'
}
if ($CallbackManualDeferral -and !$CallbackDeferral) {
    throw 'Manual Call Later requires the disposable callback deferral and Redis qualification.'
}
if ($CallbackPlatformRetry -and !$CallbackManualDeferral) {
    throw 'Platform callback retry requires the isolated mixed-source deferral qualification.'
}
if ($CallbackPlatformRetryHTTP -and !$CallbackPlatformRetry) {
    throw 'The platform retry HTTP check requires the disposable platform retry qualification.'
}
if ($CallbackManualDeferralHTTP -and (!$CallbackManualDeferral -or $CallbackPlatformRetry)) {
    throw 'Manual Call Later HTTP qualification requires its own manual deferral run.'
}
if ($TimedIVRQualification) { . (Join-Path $PSScriptRoot 'qualification/Test-TimedIVR.ps1') }
if ($CallbackStationBrowser) { . (Join-Path $PSScriptRoot 'callback332/Test-BrowserStation.ps1') }
if ($CallbackDeferral) { . (Join-Path $PSScriptRoot 'callback332/Test-DeferralPilot.ps1') }
if ($CallbackDeferralWorker) { . (Join-Path $PSScriptRoot 'callback332/Test-CallbackDeferralWorker.ps1') }
if ($CallbackStationBrowserIntent) { . (Join-Path $PSScriptRoot 'callback332/Test-BrowserIntent.ps1') }
if ($CallbackStationTimerObserver -or $CallbackStationBrowserRingingReceipt) { . (Join-Path $PSScriptRoot 'callback332/Test-NoAnswerReceiptObserver.ps1') }
if ($CallbackStationRelayNativeMode -or $CallbackStationTerminalCustody) { . (Join-Path $PSScriptRoot 'callback332/Test-StationRelayNative.ps1') }
if ($CallbackStationTerminalCustody) { . (Join-Path $PSScriptRoot 'callback332/Test-TerminalCustody.ps1') }
$stationBrowserNative = $CallbackStationRelayNativeMode -cin @('browser-delivery','browser-stale-ready')
$stationExecutorNative = $stationBrowserNative -or $CallbackStationRelayNativeMode -cin @('executor-delivery','executor-stale-ready')
$stationPairDelivery = $CallbackStationRelayNativeMode -ceq 'pair-delivery' -or $stationExecutorNative
if ($stationPairDelivery) { . (Join-Path $PSScriptRoot 'callback332/Test-StationPairDelivery.ps1') }
if ($stationExecutorNative) { . (Join-Path $PSScriptRoot 'callback332/Test-StationExecutorNative.ps1') }
if ($CallbackStationParkCheckpoint -or $CallbackStationRecipientProof) { . (Join-Path $PSScriptRoot 'callback332/Test-StationParkCheckpoint.ps1') }
if ($stationBrowserNative) {
    . (Join-Path $PSScriptRoot 'callback332/Test-BrowserStation.ps1')
    . (Join-Path $PSScriptRoot 'callback332/Test-BrowserIntent.ps1')
    . (Join-Path $PSScriptRoot 'callback332/Test-BrowserPhysical.ps1')
}
if ($CallbackStationRecipientProof) { . (Join-Path $PSScriptRoot 'callback332/Test-RecipientProof.ps1') }
if ($CallbackStationPhysicalCustody) { . (Join-Path $PSScriptRoot 'callback332/Test-PhysicalCustody.ps1') }
if ($CallbackStationRecipientProvenance -or $CallbackStationPhysicalParkProof) { . (Join-Path $PSScriptRoot 'callback332/Test-RecipientAdmissionProvenance.ps1') }
if ($CallbackStationPhysicalParkIntake) { . (Join-Path $PSScriptRoot 'callback332/Test-PhysicalParkIntake.ps1') }
if ($CallbackStationPhysicalBridge) { . (Join-Path $PSScriptRoot 'callback332/Test-PhysicalBridge.ps1') }
if ($CallbackStationPhysicalPickup) { . (Join-Path $PSScriptRoot 'callback332/Test-PhysicalPickup.ps1') }
if ($CallbackStationPhysicalConnectedMedia) { . (Join-Path $PSScriptRoot 'callback332/Test-PhysicalConnected.ps1') }
if ($physicalEndFixture) { . (Join-Path $PSScriptRoot 'callback332/Test-PhysicalEnd.ps1') }
if ($CallbackStationPhysicalWrap) { . (Join-Path $PSScriptRoot 'callback332/Test-PhysicalTerminalWrap.ps1') }
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$run = 'voice-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$client = "$run-client"
$canary = "$run-canary"
$image = 'docker.io/library/busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec'
$loadedModules = @('mod_commands','mod_console','mod_dialplan_xml','mod_dptools','mod_event_socket','mod_sofia')
$compiledModules = $loadedModules + 'mod_tone_stream'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes voice QA failed for $($args[0])." }
}

function Invoke-DockerRead {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'Docker inventory could not be verified.' }
}

function Get-ExternalInventory {
    $ids = @(Invoke-DockerRead ps -aq --no-trunc)
    $inventory = [ordered]@{
        containers = @()
        networks = @(Invoke-DockerRead network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-DockerRead volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @('projectpoutine-v2-dev-storage',"$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($ids.Count) {
        $inventory.containers = @(Invoke-DockerRead inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @ids |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) { $inventory.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash }
    return $inventory | ConvertTo-Json -Depth 5 -Compress
}

function Get-Dependencies {
    $pods = Invoke-Kube -n $namespace get pod -o json | ConvertFrom-Json
    $claims = Invoke-Kube -n $namespace get pvc -o json | ConvertFrom-Json
    $identities = @()
    foreach ($name in @('postgres','redis','jetstream','workflow','history-relay','history-projector','platform-system','platform-tenant')) {
        $matched = @($pods.items | Where-Object { $_.metadata.labels.'app.kubernetes.io/name' -eq $name -and !$_.metadata.deletionTimestamp })
        if ($matched.Count -ne 1 -or !$matched[0].status.containerStatuses[0].ready) { throw "$name is not Ready exactly once." }
        $identities += "$name=$($matched[0].metadata.uid):$($matched[0].status.containerStatuses[0].imageID)"
    }
    foreach ($name in @('data-postgres-0','data-redis-0','data-jetstream-0')) {
        $matched = @($claims.items | Where-Object { $_.metadata.name -eq $name -and $_.status.phase -eq 'Bound' })
        if ($matched.Count -ne 1 -or !$matched[0].spec.volumeName) { throw "$name is not bound." }
        $identities += "$name=$($matched[0].metadata.uid):$($matched[0].spec.volumeName)"
    }
    return $identities -join '|'
}

function Invoke-PodScript([string] $Pod, [string] $Script, [string] $Container = 'voice-switch') {
    if ($Pod -in @($client,$canary)) { $Container = 'probe' }
    if ($Container -cnotin @('voice-switch','voice-observer','voice-browser','probe')) { throw 'Unexpected voice QA container.' }
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n") + "`n"))
    $arguments = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec',$Pod,'-c',$Container,'--','sh','-ec',"printf %s $encoded | base64 -d | sh -se")
    $lines = & $kubectl @arguments
    if ($LASTEXITCODE -ne 0) {
        $reason = @($lines | Where-Object {$_ -match '^voice-qa-[a-z-]+$'})
        throw "Voice runtime check failed in $Pod. $($reason -join ' ')"
    }
    return $lines
}

function Assert-InstalledPhysicalComposition($Deployment,$Pod) {
    $workerIds = [ordered]@{
        'station-relay'='65532:65532';'station-witness'='65533:65533';'station-browser-adapter'='65534:65534'
        'station-prebridge-plan-publisher'='65532:65532';'station-recipient-control'='65535:65535';'station-terminal-writer'='65533:65533'
        'station-terminal-inspect'='65533:65533';'station-terminal-proof'='65536:65536';'station-physical-transfer'='65537:65537'
        'station-physical-admission'='65538:65538';'station-recipient-broker'='65539:65532';'station-recipient-reader'='65534:65532'
        'station-park-proof-reporter'='65540:65532';'station-physical-end'='65543:65532';'station-physical-terminal-pair'='65544:65532'
        'station-physical-wrap'='65548:65532';'station-physical-pickup-project'='65549:65532';'station-completion-plan-publisher'='65532:65532'
        'station-physical-bridge'='65541:65532';'station-physical-pickup-native'='65542:65532';'station-physical-connected'='65545:65532'
    }
    $names = 'voice-switch|voice-observer|voice-browser|' + ($workerIds.Keys -join '|')
    $initializers = 'station-worker-init|station-prebridge-init|station-prebridge-custody-init|station-completion-worker-init|station-middle-worker-init'
    $template = $Deployment.spec.template
    $spec = $Pod.spec
    $image = "docker.io/projectpoutine-v2/voice@$ExpectedDigest"
    $podUID = if ($CompositionReplacementScope) { $CompositionVoicePodUID } else { '9fa4e39a-afb1-4f3c-b6f6-037b050ad007' }
    $deliveryScope = if ($CompositionReplacementScope) { $CompositionDeliveryScope } else { 'db7cb79948' }
    if ($Deployment.status.observedGeneration -ne $Deployment.metadata.generation -or
        $Deployment.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
        $Pod.metadata.uid -cne $podUID -or
        $template.metadata.annotations.'projectpoutine.station-physical-rollout' -cne $deliveryScope -or
        $Pod.metadata.annotations.'projectpoutine.station-physical-rollout' -cne $deliveryScope -or
        $spec.nodeName -cne "$context-server-0" -or $spec.hostIPC -or $spec.ephemeralContainers -or
        $spec.enableServiceLinks -ne $false -or $spec.securityContext.fsGroup -ne 65532 -or
        $spec.securityContext.fsGroupChangePolicy -cne 'OnRootMismatch' -or
        ($spec.containers.name -join '|') -cne $names -or ($template.spec.containers.name -join '|') -cne $names -or
        ($spec.initContainers.name -join '|') -cne $initializers -or ($template.spec.initContainers.name -join '|') -cne $initializers -or
        ($Pod.status.initContainerStatuses.name -join '|') -cne $initializers -or
        @($Pod.status.containerStatuses).Count -ne 24 -or
        @($Pod.status.containerStatuses | Where-Object { !$_.ready -or !$_.state.running -or $_.imageID -cne $image }).Count -or
        @($Pod.status.initContainerStatuses | Where-Object {
            !$_.state.terminated -or $_.state.terminated.exitCode -ne 0 -or $_.imageID -cne $image
        }).Count) { throw 'The exact installed physical worker rollout is not Ready and pinned.' }
    foreach ($candidate in @($spec,$template.spec)) {
        Assert-CallbackStationPhysicalWorkerStorage $candidate -IncludeMiddle
        if (@((@($candidate.containers) + @($candidate.initContainers)) | Where-Object { $_.image -cne $image -or $_.imagePullPolicy -cne 'Never' }).Count) {
            throw 'An installed Station process escaped the exact candidate image.'
        }
        foreach ($worker in $candidate.containers | Select-Object -Skip 3) {
            $guard = $worker.securityContext
            if ("$($guard.runAsUser):$($guard.runAsGroup)" -cne $workerIds[$worker.name] -or
                ($worker.command -join '|') -cne '/bin/sh|-ec|trap "exit 0" TERM INT; while :; do sleep 3600 & wait "$!"; done' -or
                $worker.args -or $worker.envFrom -or $worker.ports -or
                !$guard.runAsNonRoot -or !$guard.readOnlyRootFilesystem -or $guard.allowPrivilegeEscalation -ne $false -or
                $guard.privileged -or ($guard.capabilities.drop -join '|') -cne 'ALL' -or $guard.capabilities.add) {
                throw "Installed Station standby worker $($worker.name) did not match its restricted process identity."
            }
        }
    }
}
function Get-VoicePod {
    $deployment = Invoke-Kube -n $namespace get deployment voice-switch -o json | ConvertFrom-Json
    $items = (Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items
    $pods = @($items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or $deployment.metadata.namespace -cne $namespace -or
        $deployment.spec.replicas -ne 1 -or $deployment.spec.strategy.type -cne 'Recreate' -or
        $deployment.status.readyReplicas -ne 1 -or $pods.Count -ne 1) {
        throw 'Expected one Ready V2 voice pod.'
    }
    $pod = $pods[0]
    $expectedNames = 'voice-switch|voice-observer|voice-browser'
    if ($protectedStationStandby) { $expectedNames += '|station-relay|station-witness|station-browser-adapter' }
    if ($Callback335Baseline -or $CurrentFreeSwitchQualification) {
        $expectedNames += '|station-prebridge-plan-publisher|station-recipient-control|station-terminal-writer|station-terminal-inspect|station-terminal-proof|station-physical-transfer|station-physical-admission|station-recipient-broker|station-recipient-reader|station-park-proof-reporter|station-physical-end|station-physical-terminal-pair|station-physical-wrap|station-physical-pickup-project|station-completion-plan-publisher|station-physical-bridge|station-physical-pickup-native|station-physical-connected|station-no-answer-station|station-no-answer-recipient|station-no-answer-apply'
    }
    if ($pod.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        (!$CallbackCompositionInstalled -and ($pod.spec.containers.name -join '|') -cne $expectedNames) -or
        $pod.metadata.annotations.'projectpoutine.browser-media' -cne 'v1' -or
        $pod.spec.hostNetwork -or $pod.spec.hostPID -or $pod.spec.shareProcessNamespace -or
        $pod.spec.automountServiceAccountToken -ne $false -or $pod.metadata.ownerReferences[0].kind -cne 'ReplicaSet') {
        throw 'Voice pod network, scope or process identity is outside the approved fixture.'
    }
    $owner = Invoke-Kube -n $namespace get replicaset $pod.metadata.ownerReferences[0].name -o json | ConvertFrom-Json
    if ($owner.metadata.uid -cne $pod.metadata.ownerReferences[0].uid -or
        $owner.metadata.ownerReferences[0].uid -cne $deployment.metadata.uid) { throw 'Voice pod is not owned by the verified V2 deployment.' }
    if ($CurrentFreeSwitchQualification) {
        if ($pod.metadata.uid -cne '06cbc713-03ac-4388-9f79-44ecc0579977' -or
            $deployment.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
            $owner.metadata.uid -cne 'a6b5f748-ed2a-4a46-aac3-5753d6f6a79a' -or
            $pod.spec.nodeName -cne "$context-server-0" -or $pod.spec.hostIPC -or $pod.spec.ephemeralContainers -or
            $pod.metadata.annotations.'projectpoutine.station-physical-rollout' -cne '03fdf6a911' -or
            $pod.status.containerStatuses.Count -ne 27 -or $pod.status.initContainerStatuses.Count -ne 6 -or
            @($pod.status.initContainerStatuses | Where-Object { $_.state.terminated.exitCode -ne 0 -or $_.restartCount -or $_.imageID -cne "docker.io/projectpoutine-v2/voice@$ExpectedDigest" }).Count -or
            @($pod.status.containerStatuses | Where-Object { !$_.ready -or $_.restartCount -or $_.imageID -cne "docker.io/projectpoutine-v2/voice@$ExpectedDigest" }).Count) {
            throw 'The December 22 FreeSWITCH deployment, replica, pod or process baseline changed.'
        }
    } elseif ($Callback335Baseline) {
        # Pin the immutable, already qualified pod instead of admitting arbitrary sidecar layouts.
        if ($pod.metadata.uid -cne 'e0f96610-d2d2-4e3c-8af4-46d9464d4368' -or
            $deployment.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
            $pod.spec.ephemeralContainers -or $pod.status.containerStatuses.Count -ne 27 -or
            @($pod.status.containerStatuses | Where-Object { !$_.ready -or $_.restartCount -or $_.imageID -cne "docker.io/projectpoutine-v2/voice@$ExpectedDigest" }).Count) {
            throw 'Installed 3.35 voice baseline changed.'
        }
    } elseif ($CallbackCompositionInstalled) {
        Assert-InstalledPhysicalComposition $deployment $pod
    } elseif ($protectedStationStandby) {
        if ($deployment.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
            $pod.spec.nodeName -cne "$context-server-0" -or $pod.spec.hostIPC -or $pod.spec.ephemeralContainers -or
            $pod.spec.enableServiceLinks -ne $false -or $pod.spec.securityContext.fsGroup -ne 65532 -or
            @($pod.spec.initContainers).Count -ne 1 -or @($pod.status.initContainerStatuses).Count -ne 1 -or
            $pod.spec.initContainers[0].name -cne 'station-worker-init' -or
            $pod.status.initContainerStatuses[0].imageID -cnotlike "*@$ExpectedDigest" -or
            $pod.status.initContainerStatuses[0].state.terminated.exitCode -ne 0) {
            throw 'The installed Voice pod is outside its protected Station standby layout.'
        }
        $standbyMounts = [ordered]@{
            'station-relay' = '/station-relay-input,input,1|/station-relay,ipc,0'
            'station-witness' = '/station-relay,ipc,1|/station-pair-witness,private,1|/station-pair-witness/scope.json,private/scope.json,1'
            'station-browser-adapter' = '/station-handoff,private,1|/station-sip-plan,private,1|/station-browser-adapter-tls,private,1'
        }
        $user = 65532
        foreach ($entry in $standbyMounts.GetEnumerator()) {
            $worker = $pod.spec.containers | Where-Object name -CEQ $entry.Key
            $state = $pod.status.containerStatuses | Where-Object name -CEQ $entry.Key
            $mounts = @($worker.volumeMounts | ForEach-Object { "$($_.mountPath),$($_.subPath),$([int][bool]$_.readOnly)" }) -join '|'
            $security = $worker.securityContext
            if (!$state.ready -or $state.imageID -cnotlike "*@$ExpectedDigest" -or $worker.imagePullPolicy -cne 'Never' -or
                ($worker.command -join '|') -cne '/bin/sh|-ec|trap "exit 0" TERM INT; while :; do sleep 3600 & wait "$!"; done' -or
                $worker.args -or $worker.envFrom -or $worker.ports -or $mounts -cne $entry.Value -or
                $security.runAsUser -ne $user -or $security.runAsGroup -ne $user -or !$security.runAsNonRoot -or
                !$security.readOnlyRootFilesystem -or $security.allowPrivilegeEscalation -ne $false -or
                $security.privileged -or ($security.capabilities.drop -join '|') -cne 'ALL' -or $security.capabilities.add) {
                throw "Station standby worker $($entry.Key) did not match its exact boundary."
            }
            $user++
        }
    }
    foreach ($definition in @(@{Name='voice-switch';UID=65532},@{Name='voice-observer';UID=65533},@{Name='voice-browser';UID=65534})) {
        $containers = @($pod.spec.containers | Where-Object name -CEQ $definition.Name)
        $statuses = @($pod.status.containerStatuses | Where-Object name -CEQ $definition.Name)
        if ($containers.Count -ne 1 -or $statuses.Count -ne 1 -or !$statuses[0].ready) { throw "Expected one Ready $($definition.Name) container." }
        $container = $containers[0]
        $security = $container.securityContext
        $secretRef = @($container.env | Where-Object name -eq 'ESL_PASSWORD')
        $uid = if ($null -ne $security.runAsUser) { $security.runAsUser } else { $pod.spec.securityContext.runAsUser }
        if ($container.image -cnotlike "*@$ExpectedDigest" -or $statuses[0].imageID -cnotlike "*$ExpectedDigest" -or
            $container.ports -or $uid -ne $definition.UID -or !$security.readOnlyRootFilesystem -or
            $security.allowPrivilegeEscalation -ne $false -or $security.privileged -or
            $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add) {
            throw "$($definition.Name) image, privileges, ports or secret source did not match."
        }
        if ($definition.Name -ceq 'voice-browser') {
            $unexpectedEnv = @($container.env | Where-Object {
                $_.valueFrom.configMapKeyRef.name -cne 'voice-route-config' -and
                !($protectedStationStandby -and $_.name -ceq 'VOICE_BROWSER_ENABLED' -and $_.value -ceq 'false' -and !$_.valueFrom)
            })
            $portReserved = $container.env | Where-Object { $_.name -ceq 'VOICE_BROWSER_ENABLED' -and $_.value -ceq 'false' -and !$_.valueFrom }
            if ($secretRef.Count -or $container.envFrom -or $container.env.Count -ne 3 -or
                $unexpectedEnv.Count -or ($protectedStationStandby -and !$portReserved)) {
                throw 'Voice browser adapter configuration exceeds its three V2 route keys.'
            }
        } elseif ($secretRef.Count -ne 1 -or $secretRef[0].valueFrom.secretKeyRef.name -cne 'voice-switch-esl' -or
            $secretRef[0].valueFrom.secretKeyRef.key -cne 'password') {
            throw "$($definition.Name) does not have its private ESL credential."
        }
        $paths = @($container.volumeMounts.mountPath | Sort-Object) -join '|'
        $expected = switch ($definition.Name) {
            'voice-switch' { '/voice-config|/voice-runtime' }
            'voice-observer' { '/voice-ingress-tls|/voice-observations' }
            'voice-browser' { '/voice-browser-tls' }
        }
        if ($pod.metadata.annotations.'projectpoutine.voice-voicemail' -ceq 'v1' -and $definition.Name -cne 'voice-browser') {
            $expected = "/voice-capture|$expected"
            $captureMount = @($container.volumeMounts | Where-Object mountPath -CEQ '/voice-capture')
            if ($captureMount.Count -ne 1 -or $captureMount[0].name -cne 'capture' -or $captureMount[0].readOnly) {
                throw 'The recording scratch must be the dedicated writable native capture mount.'
            }
        }
        $stationMount = @($container.volumeMounts | Where-Object name -CEQ 'callback-station-native')
        if ($definition.Name -ceq 'voice-switch' -and $stationMount.Count) {
            $stationVolume = @($pod.spec.volumes | Where-Object name -CEQ 'callback-station-native')
            $bootstrap = [IO.File]::ReadAllText((Join-Path $PSScriptRoot '../local/callback-station-native-runtime.sh')).Replace([string][char]13,'').TrimEnd()
            if ($stationMount.Count -ne 1 -or $stationMount[0].mountPath -cne '/callback-station-native' -or
                !$stationMount[0].readOnly -or $stationMount[0].subPath -or $stationMount[0].subPathExpr -or
                $stationVolume.Count -ne 1 -or $stationVolume[0].secret.secretName -cnotmatch '^callback-station-native-[0-9a-f]{12}$' -or
                $stationVolume[0].secret.defaultMode -ne 288 -or $stationVolume[0].secret.optional -ne $false -or
                $pod.spec.securityContext.fsGroup -ne 65532 -or $container.args.Count -ne 1 -or
                !$container.args[0].Contains($bootstrap + [char]10 + 'unset ESL_PASSWORD') -or
                (Invoke-Kube -n $namespace get secret $stationVolume[0].secret.secretName -o 'jsonpath={.immutable}') -cne 'true') {
                throw 'The native Station mount does not match the restricted installed bootstrap.'
            }
            $expected = "/callback-station-native|$expected"
        }
        if ($protectedStationStandby -and $definition.Name -ceq 'voice-switch') {
            $workerMounts = @($container.volumeMounts | Where-Object mountPath -CLike '/station-*' | ForEach-Object {
                "$($_.name),$($_.mountPath),$($_.subPath),$([int][bool]$_.readOnly)"
            }) -join '|'
            if ($workerMounts -cne ('station-executor-input,/station-executor,private,0|station-relay-control,/station-relay-control/input,input,0|' +
                'station-handoff,/station-handoff,private,0|station-sip-plan,/station-sip-plan,private,0|' +
                'station-pair-executor,/station-pair-executor,private,1|station-witness-scope,/station-witness-provision,private,0')) {
                throw 'The switch does not have the exact standby Station mounts.'
            }
            $expected = '/callback-station-native|/station-executor|/station-handoff|/station-pair-executor|/station-relay-control/input|/station-sip-plan|/station-witness-provision|/voice-capture|/voice-config|/voice-runtime'
        }
        if ($paths -cne $expected) {
            throw "$($definition.Name) does not have exactly its restricted mounts."
        }
        if ($definition.Name -ceq 'voice-observer') {
            $observationsMount = @($container.volumeMounts | Where-Object mountPath -CEQ '/voice-observations')
            $identityMount = @($container.volumeMounts | Where-Object mountPath -CEQ '/voice-ingress-tls')
            if ($observationsMount.Count -ne 1 -or $observationsMount[0].name -cne 'observations' -or
                $identityMount.Count -ne 1 -or $identityMount[0].name -cne 'ingress-identity' -or !$identityMount[0].readOnly) {
                throw 'Voice observer journal or ingress identity mount did not match.'
            }
        }
        if ($definition.Name -ceq 'voice-browser' -and
            ($container.volumeMounts[0].name -cne 'browser-identity' -or !$container.volumeMounts[0].readOnly)) {
            throw 'Voice browser adapter must mount only its dedicated read-only identity.'
        }
    }
    $observations = @($pod.spec.volumes | Where-Object name -CEQ 'observations')
    if ($observations.Count -ne 1 -or $observations[0].persistentVolumeClaim.claimName -cne 'voice-observations') {
        throw 'Voice observer is missing its own V2 persistent claim.'
    }
    if ($pod.metadata.annotations.'projectpoutine.voice-voicemail' -ceq 'v1') {
        $capture = @($pod.spec.volumes | Where-Object name -CEQ 'capture')
        if ($capture.Count -ne 1 -or $capture[0].emptyDir.sizeLimit -cne '2Mi' -or
            $capture[0].emptyDir.medium -cne 'Memory' -or $pod.spec.securityContext.fsGroup -ne 65532) {
            throw 'Expected a bounded memory-backed private group-owned recording emptyDir.'
        }
    }
    $identity = @($pod.spec.volumes | Where-Object name -CEQ 'ingress-identity')
    if ($identity.Count -ne 1 -or $identity[0].secret.secretName -cne 'voice-ingress-client' -or !$identity[0].secret.optional) {
        throw 'Voice observer must use the dedicated V2 ingress identity.'
    }
    $browserIdentity = @($pod.spec.volumes | Where-Object name -CEQ 'browser-identity')
    if ($browserIdentity.Count -ne 1 -or $browserIdentity[0].secret.secretName -cne 'voice-ingress-browser' -or !$browserIdentity[0].secret.optional) {
        throw 'Voice browser adapter must use its purpose-specific V2 ingress identity.'
    }
    return $pod
}

function Get-VoiceClaim {
    $claim = Invoke-Kube -n $namespace get pvc voice-observations -o json | ConvertFrom-Json
    if ($claim.metadata.namespace -cne $namespace -or $claim.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $claim.status.phase -cne 'Bound' -or $claim.spec.storageClassName -cne 'local-path' -or
        ($claim.spec.accessModes -join '|') -cne 'ReadWriteOnce' -or $claim.spec.resources.requests.storage -cne '64Mi' -or !$claim.spec.volumeName) {
        throw 'Expected the isolated V2 voice observation claim to be bound.'
    }
    return "$($claim.metadata.uid):$($claim.spec.volumeName)"
}

function Assert-NoService($Pod) {
    $services = (Invoke-Kube -n $namespace get service -o json | ConvertFrom-Json).items
    foreach ($service in $services) {
        if (!$service.spec.selector) { continue }
        $selectors = @($service.spec.selector.psobject.Properties)
        $matches = @($selectors | Where-Object { $Pod.metadata.labels.($_.Name) -ceq $_.Value })
        if ($selectors.Count -and $matches.Count -eq $selectors.Count) {
            throw 'A Kubernetes Service selects the local-only voice workload.'
        }
    }
    $policies = (Invoke-Kube -n $namespace get networkpolicy -o json | ConvertFrom-Json).items
    $dedicated = @($policies | Where-Object {
        $_.spec.podSelector.matchLabels.'app.kubernetes.io/name' -eq 'voice-switch' -and
        $_.spec.policyTypes -contains 'Ingress' -and $_.spec.policyTypes -contains 'Egress' -and
        !$_.spec.ingress -and !$_.spec.egress
    })
    if (!$dedicated.Count) { throw 'Expected a dedicated default-deny voice ingress and egress policy.' }
    $bridge = @($policies | Where-Object { $_.metadata.name -ceq 'voice-switch-ingress-client' })
    if ($bridge.Count -ne 1) { throw 'Expected exactly one V2 voice ingress client egress policy.' }
    $scope = $bridge[0].spec
    if ($scope.podSelector.matchLabels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        $scope.podSelector.matchLabels.'projectpoutine.version' -cne 'v2' -or ($scope.policyTypes -join '|') -cne 'Egress' -or
        $scope.ingress -or $scope.egress.Count -ne 1 -or $scope.egress[0].to.Count -ne 1 -or $scope.egress[0].ports.Count -ne 1 -or
        $scope.egress[0].to[0].podSelector.matchLabels.'app.kubernetes.io/name' -cne 'platform-tenant' -or
        $scope.egress[0].to[0].podSelector.matchLabels.'projectpoutine.version' -cne 'v2' -or
        $scope.egress[0].to[0].namespaceSelector -or $scope.egress[0].to[0].ipBlock -or
        $scope.egress[0].ports[0].protocol -cne 'TCP' -or $scope.egress[0].ports[0].port -ne 9443 -or $scope.egress[0].ports[0].endPort) {
        throw 'Voice egress must be restricted to the V2 tenant receiver on TCP 9443.'
    }
}

function Test-NativeVoiceQualification($Voice, [switch] $Hold, [switch] $Voicemail, [switch] $Callback, [switch] $TimedIVR, [switch] $SecurePause) {
    $runtime = Split-Path -Parent $kubeconfig
    $mode = if ($Callback) { 'callback' } elseif ($TimedIVR) { 'timed-ivr' } elseif ($SecurePause) { 'secure-pause' } elseif ($Voicemail) { 'voicemail' } elseif ($Hold) { 'hold' } else { 'transfer' }
    $testName = if ($CallbackStation) { 'TestNativeCallbackStationQualification' } elseif ($CallbackRecipientRevocation) { 'TestNativeCallbackRecipientRevocation' } elseif ($CallbackRecipientAcceptance) { 'TestNativeCallbackRecipientAcceptance' } elseif ($CallbackReceiveTimestamp) { 'TestNativeCallbackReceiveTimestamp' } elseif ($CallbackPeerBye) { 'TestNativeCallbackPeerByeQualification' } elseif ($CallbackNativeBridge) { 'TestNativeCallbackBridgeQualification' } elseif ($CallbackNativeGuard) { 'TestNativeCallbackGuardQualification' } elseif ($Callback) { 'TestNativeCallbackQualification' } elseif ($Voicemail) { 'TestNativeVoicemailQualification' } elseif ($Hold) { 'TestNativeHoldQualification' } else { 'TestNativeColdTransferQualification' }
    $testFilter = '^' + $testName + '$'
    $testTags = @()
    $testPackage = './cmd/voicewatch'
    if ($TimedIVR) { $testTags = @('-tags=timedivrqa') }
    if ($SecurePause) {
        $testName = 'TestNativeSecurePausePCMUQualification'
        $testFilter = '^(TestNativeSecurePausePCMUQualification|TestNativeVoicemailReturnQualification|TestNativePausedTransfer)$'
        if ($CurrentFreeSwitchQualification) { $testFilter = $testFilter.Replace('PausedTransfer)', 'PausedTransfer|TestNativeSurveyQualification|TestNativeSupervisorQualification)') }
        $testTags = @('-tags=securepauseqa')
        if ($SurveyPromptQualification) {
            $testTags = @('-tags=securepauseqa,timedivrqa')
            $testFilter = $testFilter.Replace('SupervisorQualification)', 'SupervisorQualification|TestResolutionSurveySIP|TestServingRecordingControls|TestNativeServingReturn)')
        }
    }
    if ($CallbackStation) {
        $testFilter = '^(TestNativeCallbackStationQualification|TestNativeCallbackStationClientQualification)$'
        $testTags = @('-tags=callbackstationqa')
    }
    if ($CallbackStationRecipient) {
        $testName = 'TestNativeCallbackStationRecipientQualification'
        $testFilter = '^' + $testName + '$'
    }
    if ($CallbackStationBridge) {
        $testName = 'TestNativeCallbackStationBridgeQualification'
        $testFilter = '^(TestNativeCallbackStationBridgeQualification|TestCallbackReceiptSpool)$'
    }
    if ($CallbackStationNativeEnd) {
        $testFilter = '^(TestNativeCallbackStationEndQualification|TestNativeCallbackStationBridgeQualification|TestCallbackReceiptSpool)$'
    }
    if ($CallbackStationRingingCancel) {
        $testFilter = '^(TestNativeCallbackStationRingingCancelQualification|TestNativeCallbackStationBridgeQualification|TestCallbackReceiptSpool)$'
    }
    if ($CallbackStationNoAnswer) {
        $testFilter = '^(TestNativeCallbackStationNoAnswerQualification|TestNativeCallbackStationBridgeQualification|TestCallbackReceiptSpool)$'
    }
    if ($CallbackStationTimerProvenance) {
        $testFilter = '^(TestNativeCallbackStationTimerProvenanceQualification|TestNativeCallbackStationBridgeQualification|TestCallbackReceiptSpool)$'
    }
    if ($CallbackStationTimerWitness) {
        $testFilter = '^(TestNativeCallbackStationTimerWitnessQualification|TestNativeCallbackStationBridgeQualification|TestCallbackReceiptSpool)$'
    }
    if ($CallbackStationRelayProtocol -or $CallbackStationExecutorProtocol) {
        $testName = if ($CallbackStationRelayProtocol) { 'TestStationRelayNative' } else { 'TestStationExecutorProtocol' }
        $testFilter = if ($CallbackStationRelayProtocol) { '^TestStationRelay' } else { '^TestStationExecutor' }
        $testTags = @()
        $testPackage = './internal/stationrelay'
    }
    if ($CallbackStationRelayNativeMode) {
        $testName = 'TestNativeCallbackStationRelayQualification'
        $testFilter = '^' + $testName + '$'
    }
    if ($CallbackStationTerminalCustody) { $testName = 'TestNativeCallbackStationTerminalCustody' }
    if ($CallbackStationAdmissionWindow) {
        $testName = 'TestNativeCallbackStationAdmissionWindow'
        $testFilter = '^' + $testName + '$'
    }
    if ($CallbackStationWindowedBridge) {
        $testName = 'TestNativeCallbackStationWindowedBridge'
        $testFilter = '^' + $testName + '$'
    }
    if ($CallbackStationRecipientProvenance) {
        $testName = 'TestNativeCallbackStationRecipientAdmissionProvenance'
        $testFilter = '^' + $testName + '$'
    }
    if ($ProtectedStationSipNative) {
        $testName = 'TestNativeCallbackStationComposedSIP'
        $testFilter = '^' + $testName + '$'
    }
    $name = "$run-$mode"
    $binary = Join-Path $runtime "$name-linux"
    $binaryRelative = "bin/projectpoutine-v2/$name-linux"
    $labels = @{'projectpoutine.version'='v2'; "projectpoutine.$mode-qualification"=$name}
    $meta = @{ name=$name; namespace=$namespace; labels=$labels }
    $config = if ($ProtectedStationSipConfigScope) { Get-ExactProtectedStationSipConfig }
        else { Invoke-Kube -n $namespace get configmap voice-switch -o json | ConvertFrom-Json }
    $xml = [Xml.XmlDocument]::new()
    $xml.LoadXml($config.data.'freeswitch.xml')
    $dialplan = $xml.SelectSingleNode('/document/section[@name="dialplan"]')
    if (!$dialplan -or $config.data.'freeswitch.xml' -cnotmatch '__VOICE_ESL_PASSWORD__') {
        throw 'Expected the unchanged local V2 dialplan and credential placeholder.'
    }
    if ($Hold -or $Voicemail -or $Callback -or $TimedIVR -or $SecurePause) {
        $route = Invoke-Kube -n $namespace get configmap/voice-route-config --ignore-not-found -o json
        if ($protectedStationStandby) {
            Assert-CallbackProductIdle $Voice
        } elseif ($route -and ($route | ConvertFrom-Json).data.generation) {
            throw "The V2 product voice route must be disabled for disposable $mode qualification."
        }
        if ($Callback -and !$ProtectedStationSipNative) {
            $stationPark = $dialplan.SelectSingleNode('context[@name="voice-switch"]/extension[@name="voice-switch-station"]/condition/action[@data="park_timeout=8:ALLOTTED_TIMEOUT"]')
            $sessionRate = $xml.SelectSingleNode('/document/section[@name="configuration"]/configuration[@name="switch.conf"]/settings/param[@name="sessions-per-second"]')
            if (!$stationPark -or !$sessionRate) { throw 'Expected the fixed local Agent station and switch rate limit.' }
            $stationPark.SetAttribute('data','park_timeout=15:ALLOTTED_TIMEOUT')
            $sessionRate.SetAttribute('value','4')
            $recipientPark = $xml.CreateDocumentFragment()
            $recipientPark.InnerXml = @'
<context name="voice-callback-qualification">
  <extension name="voice-private-recipient-park">
    <condition field="${poutine_voice_observer}" expression="^v2-callback-recipient$" break="on-false"/>
    <condition field="destination_number" expression="^7006$">
      <action application="sched_hangup" data="${poutine_callback_cutoff} ALLOTTED_TIMEOUT"/>
      <action application="set" data="park_timeout=5:ALLOTTED_TIMEOUT"/>
      <action application="park"/>
    </condition>
  </extension>
</context>
'@
            if ($CallbackStationTerminalCustody -or $CallbackStationPhysicalAdmission -or $CallbackStationWindowedBridge -or $CallbackStationRecipientProvenance -ceq 'park') {
                $recipientPark.InnerXml = $recipientPark.InnerXml.Replace('park_timeout=5:ALLOTTED_TIMEOUT','park_timeout=22:ALLOTTED_TIMEOUT')
            }
            if (!$ProtectedStationSipConfigScope) { [void] $dialplan.AppendChild($recipientPark) }
            if ($CallbackNativeGuard -or $CallbackStationRecipient -or $CallbackStationBrowserBridge -or $CallbackStationPhysicalAdmission) {
                $sofia = $xml.SelectSingleNode('/document/section[@name="configuration"]/configuration[@name="sofia.conf"]/profiles')
                $stock = $sofia.SelectSingleNode('profile[@name="voice-switch"]')
                $guard = $stock.CloneNode($true)
                $guard.SetAttribute('name','voice-callback-guard')
                $guard.SelectSingleNode('settings/param[@name="sip-port"]').SetAttribute('value','5072')
                $guard.SelectSingleNode('settings/param[@name="context"]').SetAttribute('value','voice-callback-guard-disabled')
                $bind = $xml.CreateElement('param')
                $bind.SetAttribute('name','bind-params')
                $bind.SetAttribute('value','transport=udp')
                [void] $guard.SelectSingleNode('settings').AppendChild($bind)
                [void] $sofia.AppendChild($guard)
            }
            if ($CallbackStation) {
                $profiles = $xml.SelectSingleNode('/document/section[@name="configuration"]/configuration[@name="sofia.conf"]/profiles')
                $station = $profiles.SelectSingleNode('profile[@name="voice-switch"]').CloneNode($true)
                $station.SetAttribute('name','voice-callback-station')
                $station.SelectSingleNode('settings/param[@name="sip-port"]').SetAttribute('value','5074')
                $station.SelectSingleNode('settings/param[@name="context"]').SetAttribute('value','voice-callback-station')
                $bind = $xml.CreateElement('param')
                $bind.SetAttribute('name','bind-params')
                $bind.SetAttribute('value','transport=udp')
                [void] $station.SelectSingleNode('settings').AppendChild($bind)
                [void] $profiles.AppendChild($station)
                $privateStation = $xml.CreateDocumentFragment()
                $privateStation.InnerXml = @'
<context name="voice-callback-station">
  <extension name="protected-callback-station">
    <condition field="destination_number" expression="^7004$">
      <action application="answer"/>
      <action application="set" data="park_timeout=5:ALLOTTED_TIMEOUT"/>
      <action application="park"/>
    </condition>
  </extension>
</context>
'@
                [void] $dialplan.AppendChild($privateStation)
            }
            $sourceLockPath = Join-Path $root 'deploy/voice/sources.lock.json'
            $sourceLock = Get-Content -LiteralPath $sourceLockPath -Raw | ConvertFrom-Json
            foreach ($archive in $sourceLock.archives) {
                $archivePath = Join-Path (Join-Path $runtime 'voice-sources') $archive.file
                if ((Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant() -cne $archive.sha256) {
                    throw "Source archive does not match the V2 lock ($($archive.file))."
                }
            }
        }
        if ($ProtectedStationSipNative) {
            $sourceLockPath = Join-Path $root 'deploy/voice/sources.lock.json'
            $sourceLock = Get-Content -LiteralPath $sourceLockPath -Raw | ConvertFrom-Json
            foreach ($archive in $sourceLock.archives) {
                if ((Get-FileHash -LiteralPath (Join-Path (Join-Path $runtime 'voice-sources') $archive.file) -Algorithm SHA256).Hash.ToLowerInvariant() -cne $archive.sha256) {
                    throw "Source archive does not match the V2 lock ($($archive.file))."
                }
            }
        }
        if ($Voicemail) {
            $modules = $xml.SelectSingleNode('/document/section[@name="configuration"]/configuration[@name="modules.conf"]/modules')
            $park = $dialplan.SelectSingleNode('context[@name="voice-switch"]/extension[@name="voice-switch-admission"]/condition/action[@application="park"]')
            if (!$modules -or !$park -or !$modules.SelectSingleNode('load[@module="mod_tone_stream"]')) {
                throw 'The expected private cue and caller park are absent.'
            }
            if (!$modules.SelectSingleNode('load[@module="mod_native_file"]')) {
                $nativeModule = $xml.CreateElement('load')
                $nativeModule.SetAttribute('module','mod_native_file')
                [void] $modules.AppendChild($nativeModule)
            }
            $terminators = $xml.CreateElement('action')
            $terminators.SetAttribute('application','set')
            $terminators.SetAttribute('data','playback_terminators=none')
            if (!$park.ParentNode.SelectSingleNode('action[@application="set" and @data="playback_terminators=none"]')) {
                [void] $park.ParentNode.InsertBefore($terminators,$park)
            }
        }
    }
    if ($SecurePause -or !($Hold -or $Voicemail -or $Callback -or $TimedIVR)) {
    $callerPark = $dialplan.SelectSingleNode('context[@name="voice-switch"]/extension[@name="voice-switch-admission"]/condition/action[@application="park"]')
    if (!$callerPark) { throw 'Could not locate the existing V2 caller park.' }
    # FreeSWITCH decrements the caller-local budget first and requires a positive remainder.
    if (!$callerPark.ParentNode.SelectSingleNode('action[@application="set" and @data="max_session_transfers=2"]')) {
        $budget = $xml.CreateElement('action')
        $budget.SetAttribute('application','set')
        $budget.SetAttribute('data','max_session_transfers=2')
        [void] $callerPark.ParentNode.InsertBefore($budget,$callerPark)
    }
    $privatePark = $xml.CreateDocumentFragment()
    $privatePark.InnerXml = @'
<context name="voice-transfer">
  <extension name="voice-private-cold-repark">
    <condition field="${poutine_voice_observer}" expression="^v2-admission$" break="on-false"/>
    <condition field="destination_number" expression="^7005$">
      <action application="set" data="poutine_voice_observer=v2-transfer-park"/>
      <action application="set" data="hangup_after_bridge=true"/>
      <action application="set" data="park_timeout=8:ALLOTTED_TIMEOUT"/>
      <action application="park"/>
    </condition>
  </extension>
</context>
'@
    if (!$dialplan.SelectSingleNode('context[@name="voice-transfer"]')) { [void] $dialplan.AppendChild($privatePark) }
    if ($SurveyPromptQualification) {
        $candidate = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'voice.yaml')
        $fragment = [regex]::Match($candidate,'(?s)<context name="poutine-survey">.*?</context>').Value
        if (!$fragment -or !$fragment.Contains('/opt/freeswitch/resolved.PCMU')) { throw 'Survey context or prompt missing.' }
        $survey = $xml.CreateDocumentFragment()
        $survey.InnerXml = $fragment.Replace('/opt/freeswitch/resolved.PCMU','/voice-config/resolved.PCMU')
        [void] $dialplan.AppendChild($survey)
    }
    }
    $startup = @'
set -eu
umask 077
mkdir -p "$HOME/conf" "$HOME/log" "$HOME/run" "$HOME/db" "$HOME/temp" "$HOME/cache" "$HOME/storage" "$HOME/recordings"
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > "$HOME/transfer-qa-credential"
test "$(wc -c < "$HOME/transfer-qa-credential")" -eq 64
awk 'BEGIN { getline credential < "/voice-runtime/transfer-qa-credential" }
     { gsub(/__VOICE_ESL_PASSWORD__/, credential); print }' /voice-config/freeswitch.xml > "$HOME/conf/freeswitch.xml"
printf '[voice-switch]\nhost => 127.0.0.1\nport => 8021\npassword => %s\n' \
  "$(cat "$HOME/transfer-qa-credential")" > "$HOME/.fs_cli_conf"
__TIMED_IVR_SETUP__
if [ __STATION__ = 1 ]; then
  od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > "$HOME/station-qa-key"
  cat /proc/sys/kernel/random/uuid > "$HOME/station-qa-runtime"
  test "$(wc -c < "$HOME/station-qa-key")" -eq 64
  export POUTINE_STATION_FIXTURE=1 POUTINE_STATION_KEY_FILE="$HOME/station-qa-key" POUTINE_STATION_RUNTIME_FILE="$HOME/station-qa-runtime"
  if [ __STATION_TIMER_OBSERVER__ = 1 ]; then
    cp "$HOME/transfer-qa-credential" /timer-observer-control/esl.new
    chmod 0640 /timer-observer-control/esl.new
    mv /timer-observer-control/esl.new /timer-observer-control/transfer-qa-credential
  fi
  if [ __STATION_TIMER_REPORT_FAULT__ = 1 ]; then
    export POUTINE_STATION_NO_ANSWER_REPORT_QA=1
  fi
  if [ __STATION_ADMISSION_WINDOW__ = 1 ]; then
    export POUTINE_STATION_WINDOW_SEND_HOLD_QA=1
  fi
  if [ __STATION_WINDOWED_BRIDGE__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /voice-runtime/station-bridge-key
    test "$(wc -c < /voice-runtime/station-bridge-key)" -eq 64
    if cmp -s "$HOME/station-qa-key" /voice-runtime/station-bridge-key; then exit 1; fi
    chmod 0400 /voice-runtime/station-bridge-key
    export POUTINE_STATION_BRIDGE_KEY_FILE=/voice-runtime/station-bridge-key POUTINE_STATION_BRIDGE_HOLD_QA=1
  fi
  if [ __RECIPIENT_PROVENANCE__ = 1 ]; then
    for role in station-recipient-admission-key station-recipient-receipt-signing-seed; do
      od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > "/voice-runtime/$role"
      test "$(wc -c < "/voice-runtime/$role")" -eq 64
      if cmp -s "$HOME/station-qa-key" "/voice-runtime/$role"; then exit 1; fi
      chmod 0400 "/voice-runtime/$role"
    done
    if cmp -s /voice-runtime/station-recipient-admission-key /voice-runtime/station-recipient-receipt-signing-seed; then exit 1; fi
    export POUTINE_STATION_RECIPIENT_ADMISSION_KEY_FILE=/voice-runtime/station-recipient-admission-key
    export POUTINE_STATION_RECIPIENT_RECEIPT_SEED_FILE=/voice-runtime/station-recipient-receipt-signing-seed
  fi
  if [ __STATION_PHYSICAL_END__ = 1 ]; then
    key=/voice-runtime/station-physical-end-key
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > "$key"
    test "$(wc -c < "$key")" -eq 64
    for other in "$HOME/station-qa-key" /voice-runtime/station-bridge-key /voice-runtime/station-recipient-admission-key \
        /voice-runtime/station-recipient-receipt-signing-seed "$HOME/transfer-qa-credential"; do
      if cmp -s "$key" "$other"; then exit 1; fi
    done
    chmod 0400 "$key"
    install -m 0440 "$key" /station-physical-end-native/input/end-key
    install -m 0440 "$HOME/transfer-qa-credential" /station-physical-end-native/input/esl-password
    export POUTINE_STATION_PHYSICAL_END_KEY_FILE="$key"
  fi
  if [ __STATION_PHYSICAL_CONNECTED__ = 1 ]; then
    key=/voice-runtime/station-connected-media-key
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > "$key"
    test "$(wc -c < "$key")" -eq 64
    for other in "$HOME/station-qa-key" /voice-runtime/station-bridge-key /voice-runtime/station-recipient-admission-key \
        /voice-runtime/station-recipient-receipt-signing-seed "$HOME/transfer-qa-credential"; do
      test -s "$other"
      if cmp -s "$key" "$other"; then exit 1; fi
    done
    chmod 0400 "$key"
    install -m 0440 "$key" /station-physical-connected-native/input/connected-key
    install -m 0440 "$HOME/transfer-qa-credential" /station-physical-connected-native/input/esl-password
    export POUTINE_STATION_CONNECTED_KEY_FILE="$key"
  fi
fi
if [ __BROWSER_STATION__ = 1 ]; then
  mkdir -m 2750 /station-ipc/control
  od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/password.new
  chmod 0640 /station-db-auth/password.new
  mv /station-db-auth/password.new /station-db-auth/password
  if [ __CLAIM_AUTHORITY__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/runtime-password.new
    test "$(wc -c < /station-db-auth/runtime-password.new)" -eq 64
    chmod 0640 /station-db-auth/runtime-password.new
    mv /station-db-auth/runtime-password.new /station-db-auth/runtime-password
  fi
  if [ __RECEIPT_INGRESS__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/receipt-password.new
    test "$(wc -c < /station-db-auth/receipt-password.new)" -eq 64
    chmod 0640 /station-db-auth/receipt-password.new
    mv /station-db-auth/receipt-password.new /station-db-auth/receipt-password
  fi
  if [ __TIMER_RECEIPT_INGRESS__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/timer-receipt-password.new
    test "$(wc -c < /station-db-auth/timer-receipt-password.new)" -eq 64
    chmod 0640 /station-db-auth/timer-receipt-password.new
    mv /station-db-auth/timer-receipt-password.new /station-db-auth/timer-receipt-password
  fi
  if [ __PICKUP_PROJECTION__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/pickup-password.new
    test "$(wc -c < /station-db-auth/pickup-password.new)" -eq 64
    chmod 0640 /station-db-auth/pickup-password.new
    mv /station-db-auth/pickup-password.new /station-db-auth/pickup-password
  fi
  if [ __TERMINAL_SETTLEMENT__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/settle-password.new
    test "$(wc -c < /station-db-auth/settle-password.new)" -eq 64
    chmod 0640 /station-db-auth/settle-password.new
    mv /station-db-auth/settle-password.new /station-db-auth/settle-password
  fi
  if [ __DURABLE_END__ = 1 ]; then
    for role in end-owner end-worker; do
      path="/station-db-auth/$role-password"
      od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > "$path.new"
      test "$(wc -c < "$path.new")" -eq 64
      chmod 0640 "$path.new"
      mv "$path.new" "$path"
    done
  fi
  if [ __WRAP_RECOVERY__ = 1 ]; then
    for role in wrap-recovery wrap-identity; do
      path="/station-db-auth/$role-password"
      od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > "$path.new"
      test "$(wc -c < "$path.new")" -eq 64
      chmod 0640 "$path.new"
      mv "$path.new" "$path"
    done
  fi
  if [ __NO_ANSWER_CLASSIFICATION__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/no-answer-classification-password.new
    test "$(wc -c < /station-db-auth/no-answer-classification-password.new)" -eq 64
    chmod 0640 /station-db-auth/no-answer-classification-password.new
    mv /station-db-auth/no-answer-classification-password.new /station-db-auth/no-answer-classification-password
  fi
  if [ __NO_ANSWER_CONSUME__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/no-answer-consume-password.new
    test "$(wc -c < /station-db-auth/no-answer-consume-password.new)" -eq 64
    chmod 0640 /station-db-auth/no-answer-consume-password.new
    mv /station-db-auth/no-answer-consume-password.new /station-db-auth/no-answer-consume-password
  fi
  if [ __RINGING_CANCEL__ = 1 ]; then
    od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-db-auth/ringing-cancel-password.new
    test "$(wc -c < /station-db-auth/ringing-cancel-password.new)" -eq 64
    chmod 0640 /station-db-auth/ringing-cancel-password.new
    mv /station-db-auth/ringing-cancel-password.new /station-db-auth/ringing-cancel-password
  fi
fi
exec /opt/freeswitch/bin/freeswitch -nf -nc -nonat -nonatmap \
  -base "$HOME" -conf "$HOME/conf" -mod /opt/freeswitch/mod -log "$HOME/log" -run "$HOME/run" \
  -db "$HOME/db" -temp "$HOME/temp" -cache "$HOME/cache" -storage "$HOME/storage" -recordings "$HOME/recordings"
'@
    $stationFlag = if ($CallbackStation) { '1' } else { '0' }
    $stationTimerProvenanceFlag = if ($CallbackStationTimerProvenance) { '1' } else { '0' }
    $stationTimerWitnessFlag = if ($CallbackStationTimerWitness) { '1' } else { '0' }
    $stationAdmissionWindowFlag = if ($CallbackStationAdmissionWindow) { '1' } else { '0' }
    $stationWindowedBridgeFlag = if ($CallbackStationWindowedBridge -or $CallbackStationPhysicalBridge) { '1' } else { '0' }
    $recipientProvenanceFlag = if ($CallbackStationRecipientProvenance -or $CallbackStationPhysicalParkProof) { '1' } else { '0' }
    $timedIVRSetup = if ($TimedIVR) { Get-TimedIVRSwitchSetup } else { '' }
    $startup = $startup.Replace('__TIMED_IVR_SETUP__',$timedIVRSetup).
        Replace('__STATION__',$stationFlag).
        Replace('__STATION_ADMISSION_WINDOW__',$stationAdmissionWindowFlag).
        Replace('__STATION_WINDOWED_BRIDGE__',$stationWindowedBridgeFlag).
        Replace('__STATION_PHYSICAL_END__',$(if ($physicalEndFixture) { '1' } else { '0' })).
        Replace('__STATION_PHYSICAL_CONNECTED__',$(if ($CallbackStationPhysicalConnectedMedia) { '1' } else { '0' })).
        Replace('__RECIPIENT_PROVENANCE__',$recipientProvenanceFlag).
        Replace('__STATION_TIMER_REPORT_FAULT__',$(if ($CallbackStationTimerProvenance -or $CallbackStationTimerWitness) { '1' } else { '0' })).
        Replace('__STATION_TIMER_OBSERVER__',$(if ($CallbackStationTimerObserver -or $CallbackStationBrowserRingingReceipt) { '1' } else { '0' })).
        Replace('__BROWSER_STATION__',$(if ($CallbackStationBrowser) { '1' } else { '0' })).
        Replace('__CLAIM_AUTHORITY__',$(if ($CallbackStationClaimAuthority) { '1' } else { '0' })).
        Replace('__RECEIPT_INGRESS__',$(if ($CallbackStationReceiptIngress -or $CallbackStationObserverRecovery -or $CallbackStationBrowserRingingReceipt -or $CallbackStationBrowserRingingCancel) { '1' } else { '0' })).
        Replace('__TIMER_RECEIPT_INGRESS__',$(if ($CallbackTimerReceiptIngress -or $CallbackStationBrowserRingingReceipt) { '1' } else { '0' })).
        Replace('__PICKUP_PROJECTION__',$(if ($CallbackPickupProjection) { '1' } else { '0' })).
        Replace('__TERMINAL_SETTLEMENT__',$(if ($CallbackTerminalSettlement) { '1' } else { '0' })).
        Replace('__DURABLE_END__',$(if ($CallbackDurableEnd -or $CallbackStationBrowserNativeEnd) { '1' } else { '0' })).
        Replace('__WRAP_RECOVERY__',$(if ($CallbackWrapRecovery) { '1' } else { '0' })).
        Replace('__NO_ANSWER_CLASSIFICATION__',$(if ($CallbackNoAnswerClassification -or $CallbackStationBrowserRingingApply) { '1' } else { '0' })).
        Replace('__NO_ANSWER_CONSUME__',$(if ($CallbackNoAnswerConsume -or $CallbackStationBrowserRingingApply) { '1' } else { '0' })).
        Replace('__RINGING_CANCEL__',$(if ($CallbackStationBrowserRingingCancel) { '1' } else { '0' }))
    if ($CurrentFreeSwitchQualification) { $startup = $startup.Replace([string][char]13,'') }
    $image = ($Voice.spec.containers | Where-Object name -CEQ 'voice-switch').image
    if ($image -cnotmatch '^(docker\.io/)?projectpoutine-v2/voice@sha256:[0-9a-f]{64}$' -or
        !$image.EndsWith("@$ExpectedDigest")) { throw 'Expected the verified V2 voice image by digest.' }
    $fixtureDigest = $ExpectedDigest
    if ($TimedIVR -or $SecurePause -or $Voicemail -or ($Callback -and $QualificationImageDigest)) {
        $fixtureDigest = $QualificationImageDigest
        $image = "docker.io/projectpoutine-v2/voice@$fixtureDigest"
    }
    $policy = @{
        apiVersion='networking.k8s.io/v1'; kind='NetworkPolicy'; metadata=$meta
        spec=@{podSelector=@{matchLabels=$labels}; policyTypes=@('Ingress','Egress'); ingress=@(); egress=@()}
    }
    $map = @{
        apiVersion='v1'; kind='ConfigMap'; metadata=$meta; immutable=$true
        data=@{'freeswitch.xml'=$(if ($ProtectedStationSipNative) { $config.data.'freeswitch.xml' } else { $xml.OuterXml })}
    }
    if ($SurveyPromptQualification) {
        $map.binaryData = @{'resolved.PCMU'=[Convert]::ToBase64String([IO.File]::ReadAllBytes((Join-Path $PSScriptRoot 'resolved.PCMU')))}
    }
    $pod = @{
        apiVersion='v1'; kind='Pod'; metadata=$meta
        spec=@{
            restartPolicy='Never'; activeDeadlineSeconds=$(if ($CurrentFreeSwitchQualification) { 190 } elseif ($CallbackPlatformRetry -and !$CallbackPlatformRetryHTTP) { 345 } elseif ($CallbackManualDeferral -or $CallbackLifecycleChrome) { 240 } elseif ($Callback) { 135 } else { 110 }); automountServiceAccountToken=$false; enableServiceLinks=$false
            securityContext=@{runAsNonRoot=$true; runAsUser=65532; runAsGroup=65532; fsGroup=65532; seccompProfile=@{type='RuntimeDefault'}}
            containers=@(@{
                name='voice-switch'; image=$image; imagePullPolicy='Never'; command=@('/bin/sh','-ec'); args=@($startup)
                env=@(@{name='HOME';value='/voice-runtime'},@{name='TMPDIR';value='/voice-runtime/temp'})
                securityContext=@{allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
                readinessProbe=@{exec=@{command=@('/bin/sh','-ec',"/opt/freeswitch/bin/fs_cli -n -x 'sofia status' voice-switch | grep -Eqi 'voice-switch[[:space:]].*RUNNING'")};timeoutSeconds=3;periodSeconds=2}
                resources=@{requests=@{cpu='100m';memory='96Mi'};limits=@{cpu='1';memory='384Mi'}}
                volumeMounts=@(@{name='config';mountPath='/voice-config';readOnly=$true},@{name='runtime';mountPath='/voice-runtime'})
            })
            volumes=@(@{name='config';configMap=@{name=$name}},@{name='runtime';emptyDir=@{sizeLimit='128Mi'}})
        }
    }
    $environment = @{
        GOOS='linux'; GOARCH='amd64'; CGO_ENABLED='0'; GOCACHE=(Join-Path $runtime 'go-cache')
        GOMODCACHE=(Join-Path $runtime 'go-module-cache'); GOTOOLCHAIN='local'; GOPROXY='off'; GOSUMDB='off'
        GOENV='off'; GOWORK='off'; GOFLAGS=''; GOTELEMETRY='off'
    }
    if ($Voicemail -or $SurveyPromptQualification) {
        $pod.spec.volumes += @{name='capture';emptyDir=@{medium='Memory';sizeLimit='2Mi'}}
        $pod.spec.containers[0].volumeMounts += @{name='capture';mountPath='/voice-capture'}
    }
    if ($TimedIVR) { Add-TimedIVRContainers $pod $image }
    if ($CallbackStationBrowser) { Add-BrowserStationContainers $pod $image }
    if ($CallbackDeferral) { Add-CallbackDeferralRedis $pod }
    if ($CallbackDeferralWorker) { Add-CallbackDeferralWorker $pod }
    if ($CallbackStationTimerObserver -or $CallbackStationBrowserRingingReceipt) { Add-NoAnswerObserverContainer $pod $image }
    if ($CallbackStationRelayNativeMode) { Add-StationRelayNativeContainers $pod $image }
    if ($CallbackStationTerminalCustody) { Add-StationTerminalCustodyContainers $pod $image }
    if ($stationPairDelivery) { Add-StationPairDeliveryContainers $pod $image }
    if ($stationExecutorNative) { Add-StationExecutorNativeContainer $pod $image }
    if ($CallbackStationParkCheckpoint -or $CallbackStationRecipientProof) { Add-StationParkCheckpointMounts $pod }
    if ($CallbackStationRecipientProof) { Add-StationRecipientProofMounts $pod $image }
    if ($CallbackStationPhysicalCustody) { Add-StationPhysicalCustodyMounts $pod $image }
    if ($CallbackStationPhysicalTransfer) { Add-StationPhysicalTransferMounts $pod $image }
    if ($CallbackStationPhysicalAdmission) { Add-StationPhysicalAdmissionMounts $pod $image }
    if ($CallbackStationRecipientProvenance) { Add-RecipientAdmissionProvenance $pod $image }
    if ($CallbackStationPhysicalParkProof) { Add-RecipientAdmissionProvenance $pod $image -PhysicalPark }
    if ($CallbackStationPhysicalParkIntake) { Add-StationPhysicalParkIntake $pod $image }
    if ($CallbackStationPhysicalBridge) { Add-StationPhysicalBridge $pod $image }
    if ($CallbackStationPhysicalPickup) { Add-StationPhysicalPickup $pod $image }
    if ($CallbackStationPhysicalConnectedMedia) { Add-StationPhysicalConnected $pod $image }
    if ($physicalEndFixture) { Add-StationPhysicalEnd $pod $image }
    if ($CallbackStationPhysicalWrap) { Add-StationPhysicalTerminalWrap $pod $image }
    $previous = @{}
    $created = @()
    $recipientProvenanceRun = $null
    $recipientProvenanceBinary = "bin/projectpoutine-v2/$name-admission-actors-linux"
    Push-Location -LiteralPath $root
    try {
        foreach ($key in $environment.Keys) {
            $previous[$key] = [Environment]::GetEnvironmentVariable($key,'Process')
            [Environment]::SetEnvironmentVariable($key,$environment[$key],'Process')
        }
        if (!$CallbackStationBrowser) {
            & go.exe test @testTags -c -trimpath -o $binary $testPackage
            if ($LASTEXITCODE -ne 0) { throw "Could not compile the disposable V2 $mode fixture." }
            $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
            if ($Callback) {
                Write-Output "Callback candidate $fixtureDigest. Fixture binary SHA-256 $sha. All three local source archives match the repository lock."
            }
        }
        if ($Callback335Baseline -and $TransferQualification) {
            & go.exe build -trimpath -o "$binary-media" ./deploy/voice/mediaqa
            if ($LASTEXITCODE) { throw 'Could not build the disposable inbound fixture.' }
            $mediaSHA = (Get-FileHash -LiteralPath "$binary-media").Hash.ToLowerInvariant()
        }
        if ($CurrentFreeSwitchQualification) {
            Write-Output "FreeSWITCH $($Voice.metadata.uid) installed $ExpectedDigest fixture $fixtureDigest native test SHA256 $sha"
        }
        if ($Callback335Baseline) {
            Write-Output "3.35 installed $ExpectedDigest fixture $fixtureDigest"
            if (!$CallbackStationBrowser) { Write-Output "Native test SHA256 $sha" }
        }
        if ($CallbackStationRecipientProvenance) {
            & go.exe build -trimpath -o $recipientProvenanceBinary ./cmd/voicewatch
            if ($LASTEXITCODE) { throw 'Could not build the untagged recipient admission roles.' }
            $recipientProvenanceSHA = (Get-FileHash -LiteralPath $recipientProvenanceBinary -Algorithm SHA256).Hash.ToLowerInvariant()
        }
        $OutputEncoding = [Text.UTF8Encoding]::new($false)
        foreach ($resource in @(
            @{Body=$policy; URI="/apis/networking.k8s.io/v1/namespaces/$namespace/networkpolicies/$name"},
            @{Body=$map; URI="/api/v1/namespaces/$namespace/configmaps/$name"},
            @{Body=$pod; URI="/api/v1/namespaces/$namespace/pods/$name"}
        )) {
            $response = $resource.Body | ConvertTo-Json -Depth 18 -Compress |
                & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace create -f - -o json
            if ($LASTEXITCODE -ne 0) { throw 'Could not create the disposable V2 resource.' }
            $receipt = $response | ConvertFrom-Json
            if ($receipt.metadata.name -cne $name -or $receipt.metadata.namespace -cne $namespace -or
                $receipt.metadata.uid -cnotmatch '^[0-9a-f-]{36}$') { throw 'Could not verify the disposable V2 identity.' }
            $created += @{URI=$resource.URI; UID=$receipt.metadata.uid}
        }
        Invoke-Kube -n $namespace wait "--for=condition=Ready" "pod/$name" --timeout=45s
        $current = Invoke-Kube -n $namespace get "pod/$name" -o json | ConvertFrom-Json
        $expectedVolumes = if ($TimedIVR) { 7 } elseif ($stationBrowserNative) { 13 } elseif ($stationExecutorNative) { 12 } elseif ($stationPairDelivery) { 9 } elseif ($CallbackStationRelayNativeMode -or $CallbackStationTimerObserver) { 4 } elseif ($CallbackStationBrowserRingingReceipt) { 8 } elseif ($CallbackStationBrowser) { 6 } elseif ($Voicemail) { 3 } else { 2 }
        if ($SurveyPromptQualification) { $expectedVolumes += 1 }
        if ($CallbackStationParkCheckpoint) { $expectedVolumes += 2 }
        if ($CallbackStationRecipientProof) { $expectedVolumes += 5 }
        if ($CallbackStationPhysicalCustody) { $expectedVolumes += 5 }
        if ($CallbackStationPhysicalTransfer) { $expectedVolumes += 3 }
        if ($CallbackStationPhysicalAdmission) { $expectedVolumes += 2 }
        if ($CallbackStationTerminalCustody) { $expectedVolumes = 7 }
        if ($CallbackDeferral) { $expectedVolumes += 1 }
        if ($CallbackDeferralWorker) { $expectedVolumes += 5 }
        if ($CallbackStationRecipientProvenance) { $expectedVolumes += 5 }
        if ($CallbackStationPhysicalParkProof) { $expectedVolumes += 6 }
        if ($CallbackStationPhysicalParkIntake) { $expectedVolumes += 4 }
        if ($CallbackStationPhysicalBridge) { $expectedVolumes += 6 }
        if ($CallbackStationPhysicalPickup) { $expectedVolumes += 6 }
        if ($CallbackStationPhysicalConnectedMedia) { $expectedVolumes += 5 }
        if ($physicalEndFixture) { $expectedVolumes += 4 }
        if ($CallbackStationPhysicalWrap) { $expectedVolumes += 5 }
        $switchStatus = $current.status.containerStatuses | Where-Object name -CEQ 'voice-switch'
        if ($current.metadata.uid -cne $created[-1].UID -or $switchStatus.imageID -notlike "*@$fixtureDigest" -or
            $current.spec.volumes.Count -ne $expectedVolumes -or $current.spec.automountServiceAccountToken -ne $false) {
            throw 'Disposable switch scope or image changed before the test.'
        }
        if ($Callback -or $TimedIVR -or $SecurePause) { Assert-CallbackNetwork $current $name }
        if ($ProtectedStationSipNative) {
            $hash = Get-CallbackStationProtectedSipSHA256 $config.data.'freeswitch.xml'
            if ((Invoke-PodScript $name (Get-CallbackStationProtectedSipNativeProbe -SHA256 $hash)) -cne 'protected-station-sip-ready') {
                throw 'The isolated switch did not start the exact composed protected SIP endpoints.'
            }
        }
        if ($TimedIVR) {
            Assert-TimedIVRContainers $current $fixtureDigest
            Invoke-TimedIVRQualification $current $runtime $binaryRelative $sha $fixtureDigest
            return
        }
        if ($CallbackDeferral) { Assert-CallbackDeferralRedis $current }
        if ($CallbackDeferralWorker) { Assert-CallbackDeferralWorker $current }
        if ($CallbackStationRecipientProvenance -or $CallbackStationPhysicalParkProof) { Assert-RecipientAdmissionProvenance $current }
        if ($CallbackStationPhysicalParkIntake) { Assert-StationPhysicalParkIntake $current }
        if ($CallbackStationPhysicalBridge) { Assert-StationPhysicalBridge $current }
        if ($CallbackStationPhysicalPickup) { Assert-StationPhysicalPickup $current }
        if ($CallbackStationPhysicalConnectedMedia) { Assert-StationPhysicalConnected $current }
        if ($physicalEndFixture) { Assert-StationPhysicalEnd $current }
        if ($CallbackStationPhysicalWrap) { Assert-StationPhysicalTerminalWrap $current }
        if ($Voicemail -and ($current.spec.volumes[-1].emptyDir.medium -cne 'Memory' -or
            $current.spec.volumes[-1].emptyDir.sizeLimit -cne '2Mi')) {
            throw 'Disposable raw capture scratch is not the bounded memory volume.'
        }
        if ($CallbackStationBrowser) {
            Invoke-BrowserStation $name $runtime
            return
        }
        if ($CallbackStationTimerObserver) {
            Invoke-NoAnswerReceiptObserver $current $runtime $binaryRelative $sha
            return
        }
        if ($CallbackStationRelayNativeMode) {
            Invoke-StationRelayNative $current $runtime $binaryRelative $sha $CallbackStationRelayNativeMode
            return
        }
        if ($CallbackStationTerminalCustody) {
            Invoke-StationTerminalCustody $current $runtime $binaryRelative $sha $CallbackStationTerminalCustody
            return
        }
        Invoke-Kube -n $namespace cp $binaryRelative "${name}:/voice-runtime/transfer-qa" -c voice-switch
        if ($CallbackStationRecipientProvenance) {
            $recipientProvenanceRun = Start-RecipientAdmissionProvenance $current $runtime $recipientProvenanceBinary $recipientProvenanceSHA `
                -Park:($CallbackStationRecipientProvenance -ceq 'park')
        }
        $probe = @'
set -eu
test "$(id -u)" -eq 65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
awk '$4 == "0A" && $2 !~ /^0100007F:/ { bad=1 } END { exit bad }' /proc/net/tcp
awk '$4 == "0A" { bad=1 } END { exit bad }' /proc/net/tcp6
awk 'NR > 1 && $2 !~ /^0100007F:/ { bad=1 } END { exit bad }' /proc/net/udp
awk 'NR > 1 { bad=1 } END { exit bad }' /proc/net/udp6
if [ __GUARD__ = 1 ]; then
  grep -qw '0100007F:13D0' /proc/net/udp
  if grep -qw '0100007F:13D0' /proc/net/tcp; then exit 1; fi
fi
if [ __STATION__ = 1 ]; then
  grep -qw '0100007F:13D2' /proc/net/udp
  if grep -qw '0100007F:13D2' /proc/net/tcp; then exit 1; fi
fi
test "$(sha256sum /voice-runtime/transfer-qa | cut -d ' ' -f 1)" = "__SHA__"
chmod 700 /voice-runtime/transfer-qa
if [ '__MODE__' = SECURE_PAUSE ]; then
  mkdir -m 700 /voice-runtime/secure-pause-capture
  chmod g-s /voice-runtime/secure-pause-capture
fi
TMPDIR=/voice-runtime V2_VOICE___MODE___QA=1 V2_VOICE_CALLBACK_GUARD_QA=__GUARD__ V2_VOICE_CALLBACK_BRIDGE_QA=__BRIDGE__ V2_VOICE_CALLBACK_PEER_BYE_QA=__PEER_BYE__ V2_VOICE_CALLBACK_RECIPIENT_REVOKE_QA=__RECIPIENT_REVOKE__ V2_VOICE_CALLBACK_STATION_QA=__STATION__ V2_VOICE_CALLBACK_STATION_RECIPIENT_QA=__STATION_RECIPIENT__ V2_VOICE_CALLBACK_STATION_BRIDGE_QA=__STATION_BRIDGE__ V2_VOICE_CALLBACK_STATION_NATIVE_END_QA=__STATION_END__ V2_VOICE_CALLBACK_STATION_NO_ANSWER_QA=__STATION_NO_ANSWER__ \
  V2_VOICE_CALLBACK_STATION_TIMER_PROVENANCE_QA=__STATION_TIMER_PROVENANCE__ V2_VOICE_CALLBACK_STATION_TIMER_WITNESS_QA=__STATION_TIMER_WITNESS__ \
  V2_VOICE_CALLBACK_STATION_RINGING_CANCEL_QA=__STATION_RINGING_CANCEL__ \
  V2_CALLBACK_STATION_ADMISSION_WINDOW_QA=__STATION_ADMISSION_WINDOW__ \
  V2_CALLBACK_STATION_WINDOWED_BRIDGE_QA=__STATION_WINDOWED_BRIDGE__ \
  V2_CALLBACK_STATION_RECIPIENT_ADMISSION_PROVENANCE_QA=__RECIPIENT_PROVENANCE__ \
  V2_CALLBACK_STATION_RECIPIENT_ADMISSION_PROVENANCE_CASE='__RECIPIENT_PROVENANCE_CASE__' \
  V2_VOICE___MODE___QA_PASSWORD="$(cat "$HOME/transfer-qa-credential")" \
  /voice-runtime/transfer-qa -test.run '__TEST_RE__' -test.v -test.timeout __TIMEOUT__s
for attempt in 1 2 3 4 5; do
  channels=$(/opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch | awk '$2 == "total." {print $1}')
  if [ "$channels" = 0 ]; then exit 0; fi
  sleep 1
done
echo 'Disposable FreeSWITCH did not drain its channels.' >&2
exit 1
'@
        $testTimeout = if ($SurveyPromptQualification) { 155 } elseif ($CurrentFreeSwitchQualification) { 125 } elseif ($Callback) { 80 } else { 60 }
        $requestTimeout = $testTimeout + 5
        $guardFlag = if ($CallbackNativeGuard -or $CallbackStationRecipient) { '1' } else { '0' }
        $bridgeFlag = if ($CallbackNativeBridge) { '1' } else { '0' }
        $peerByeFlag = if ($CallbackPeerBye) { '1' } else { '0' }
        $recipientRevokeFlag = if ($CallbackRecipientRevocation) { '1' } else { '0' }
        $stationRecipientFlag = if ($CallbackStationRecipient) { '1' } else { '0' }
        $stationBridgeFlag = if ($CallbackStationBridge) { '1' } else { '0' }
        $stationEndFlag = if ($CallbackStationNativeEnd) { '1' } else { '0' }
        $stationRingingCancelFlag = if ($CallbackStationRingingCancel) { '1' } else { '0' }
        $stationNoAnswerFlag = if ($CallbackStationNoAnswer) { '1' } else { '0' }
        $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($probe.Replace('__SHA__',$sha).
            Replace('__MODE__',$mode.ToUpperInvariant().Replace('-','_')).Replace('__TEST_RE__',$testFilter).
            Replace('__TIMEOUT__',"$testTimeout").Replace('__GUARD__',$guardFlag).
            Replace('__BRIDGE__',$bridgeFlag).Replace('__PEER_BYE__',$peerByeFlag).Replace('__RECIPIENT_REVOKE__',$recipientRevokeFlag).
            Replace('__STATION__',$stationFlag).Replace('__STATION_RECIPIENT__',$stationRecipientFlag).
            Replace('__STATION_BRIDGE__',$stationBridgeFlag).Replace('__STATION_END__',$stationEndFlag).
            Replace('__STATION_RINGING_CANCEL__',$stationRingingCancelFlag).
            Replace('__STATION_NO_ANSWER__',$stationNoAnswerFlag).
            Replace('__STATION_ADMISSION_WINDOW__',$stationAdmissionWindowFlag).
            Replace('__STATION_WINDOWED_BRIDGE__',$stationWindowedBridgeFlag).
            Replace('__RECIPIENT_PROVENANCE__',$recipientProvenanceFlag).
            Replace('__RECIPIENT_PROVENANCE_CASE__',[string]$CallbackStationRecipientProvenance).
            Replace('__STATION_TIMER_PROVENANCE__',$stationTimerProvenanceFlag).
            Replace('__STATION_TIMER_WITNESS__',$stationTimerWitnessFlag).Replace("`r`n","`n")))
        $probeOutput = @(& $kubectl --kubeconfig $kubeconfig --context $context -n $namespace "--request-timeout=${requestTimeout}s" `
            exec $name -c voice-switch -- sh -ec "printf %s $encoded | base64 -d | sh -se")
        $status = $LASTEXITCODE
        $probeOutput
        if ($status -ne 0 -or !($probeOutput -match "--- PASS: $testName") -or
            ($CurrentFreeSwitchQualification -and !($probeOutput -match 'NATIVE_SUPERVISOR_VERIFIED')) -or
            ($CurrentFreeSwitchQualification -and !($probeOutput -match 'NATIVE_SURVEY_VERIFIED')) -or
            ($SurveyPromptQualification -and !($probeOutput -match 'RESOLUTION_SURVEY_SIP_VERIFIED')) -or
            ($SurveyPromptQualification -and !($probeOutput -match 'NATIVE_MONITOR_WORKER_VERIFIED')) -or
            ($SurveyPromptQualification -and !($probeOutput -match '^--- PASS: TestServingRecordingControls ')) -or
            ($SurveyPromptQualification -and !($probeOutput -match '^--- PASS: TestNativeServingReturn ')) -or
            ($SecurePause -and !($probeOutput -match 'PAUSED_TRANSFER_VERIFIED')) -or
            ($SecurePause -and !($probeOutput -match 'NATIVE_RECORDING_REVIEW_VERIFIED')) -or
            ($SecurePause -and !($probeOutput -match 'SECURE_PAUSE_PCMU_VERIFIED ')) -or
            ($SecurePause -and !($probeOutput -match 'VOICEMAIL_RETURN_RECIPIENT_FIRST_VERIFIED')) -or
            ($CallbackStationBridge -and !($probeOutput -match '^--- PASS: TestCallbackReceiptSpool\s')) -or
            ($CallbackStationNativeEnd -and !($probeOutput -match '^--- PASS: TestNativeCallbackStationEndQualification\s')) -or
            ($CallbackStationRingingCancel -and !($probeOutput -match '^--- PASS: TestNativeCallbackStationRingingCancelQualification\s')) -or
            ($CallbackStationNoAnswer -and !($probeOutput -match '^--- PASS: TestNativeCallbackStationNoAnswerQualification\s')) -or
            ($CallbackStationTimerProvenance -and !($probeOutput -match '^--- PASS: TestNativeCallbackStationTimerProvenanceQualification\s')) -or
            ($CallbackStationTimerWitness -and !($probeOutput -match '^--- PASS: TestNativeCallbackStationTimerWitnessQualification\s')) -or
            ($CallbackStationRelayProtocol -and !($probeOutput -match '^--- PASS: TestStationRelaySocket')) -or
            ($CallbackStationExecutorProtocol -and !($probeOutput -match '^--- PASS: TestStationExecutorHandoffSocket')) -or
            ($CallbackStation -and !$CallbackStationRecipient -and !$CallbackStationRelayProtocol -and !$CallbackStationExecutorProtocol -and
                !($probeOutput -match '--- PASS: TestNativeCallbackStationClientQualification'))) {
            if ($Callback) {
                Invoke-Kube -n $namespace logs $name -c voice-switch --tail=30
            }
            throw "The disposable native $mode qualification failed."
        }
        if ($CallbackStationRecipientProvenance) {
            Confirm-RecipientAdmissionProvenance $name $recipientProvenanceRun $CallbackStationRecipientProvenance
        }
        if ($Callback335Baseline -and $TransferQualification) {
            # Keep 7003 away from the installed observer's retained ingress configuration.
            Invoke-Kube -n $namespace cp "$binaryRelative-media" "${name}:/voice-runtime/mediaqa" -c voice-switch
            Write-Output "7003 media fixture SHA256 $mediaSHA"
            Invoke-PodScript $name (@'
cd /voice-runtime
echo '__SHA__  mediaqa' | sha256sum -c - || { echo voice-qa-media-digest; exit 1; }
chmod 0700 mediaqa
for mode in admission-client-bye admission-switch-bye; do
  timeout 34 ./mediaqa "$mode" </dev/null || { echo "voice-qa-$mode"; exit 1; }
  for attempt in 1 2 3 4 5; do
    channels=$(/opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch </dev/null | awk '$2 == "total." {print $1}')
    if [ "$channels" = 0 ]; then break; fi
    sleep 1
  done
  test "$channels" = 0 || { echo voice-qa-media-drain; exit 1; }
done
'@).Replace('__SHA__',$mediaSHA)
        }
    } finally {
        try {
            if ($recipientProvenanceRun) { Stop-RecipientAdmissionProvenance $recipientProvenanceRun.Actors }
            for ($i=$created.Count-1; $i -ge 0; $i--) {
                $item = $created[$i]
                $options = @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$item.UID}}
                $options | ConvertTo-Json -Compress |
                    & $kubectl --kubeconfig $kubeconfig --context $context delete --raw $item.URI -f - | Out-Null
                if ($LASTEXITCODE -ne 0) { throw 'Could not remove the disposable V2 resource by UID.' }
                if ($item.URI -like '*/pods/*') {
                    Invoke-Kube -n $namespace wait '--for=delete' "pod/$name" --timeout=35s | Out-Null
                }
            }
        } finally {
            if (Test-Path -LiteralPath $binary) { Remove-Item -LiteralPath $binary }
            if ($mediaSHA -and (Test-Path -LiteralPath "$binary-media")) { Remove-Item -LiteralPath "$binary-media" }
            if ($CallbackStationRecipientProvenance -and (Test-Path -LiteralPath $recipientProvenanceBinary -PathType Leaf)) {
                Remove-Item -LiteralPath $recipientProvenanceBinary
            }
            foreach ($key in $previous.Keys) { [Environment]::SetEnvironmentVariable($key,$previous[$key],'Process') }
            Pop-Location
        }
    }
    Write-Output "Disposable native $mode pod, configuration and deny-all policy removed by UID."
}

function Assert-CallbackNetwork($Pod, [string] $Name) {
    $fixtureExtras = if ($CallbackDeferral) { 1 } elseif ($CallbackStationRecipientProvenance -or $CallbackStationPhysicalParkProof) { 3 } else { 0 }
    if ($CallbackDeferralWorker) { $fixtureExtras++ }
    if ($CallbackStationPhysicalParkIntake) { $fixtureExtras++ }
    if ($CallbackStationPhysicalBridge) { $fixtureExtras++ }
    if ($CallbackStationPhysicalPickup) { $fixtureExtras++ }
    if ($CallbackStationPhysicalConnectedMedia) { $fixtureExtras++ }
    if ($physicalEndFixture) { $fixtureExtras++ }
    if ($CallbackStationPhysicalWrap) { $fixtureExtras++ }
    if ($Pod.spec.hostNetwork -or $Pod.spec.hostPID -or $Pod.spec.hostIPC -or $Pod.spec.enableServiceLinks -ne $false -or
        $Pod.spec.shareProcessNamespace -or ($Pod.spec.containers.Count - $fixtureExtras) -ne $(if ($TimedIVRQualification) { 3 } elseif ($CallbackStationPhysicalAdmission) { 12 } elseif ($CallbackStationPhysicalTransfer) { 11 } elseif ($CallbackStationPhysicalCustody) { 10 } elseif ($CallbackStationRecipientProof) { 7 } elseif ($stationExecutorNative) { 6 } elseif ($stationPairDelivery) { 5 } elseif ($CallbackStationBrowserRingingReceipt -or $CallbackStationTerminalCustody) { 4 } elseif ($CallbackStationBrowser -or $CallbackStationRelayNativeMode) { 3 } elseif ($CallbackStationTimerObserver) { 2 } else { 1 }) -or
        $Pod.spec.containers[0].ports -or $Pod.spec.containers[0].envFrom) {
        throw 'Unexpected disposable callback host, Service or credential exposure.'
    }
    $services = (Invoke-Kube -n $namespace get service -o json | ConvertFrom-Json).items
    foreach ($service in $services) {
        $selector = @($service.spec.selector.PSObject.Properties)
        if ($service.spec.selector -and $selector.Count -and !($selector | Where-Object { $Pod.metadata.labels.($_.Name) -cne $_.Value })) {
            throw 'A Service selects the disposable callback switch.'
        }
    }
    $policies = (Invoke-Kube -n $namespace get networkpolicy -o json | ConvertFrom-Json).items
    $candidatePolicy = $null
    foreach ($policy in $policies) {
        $selector = @($policy.spec.podSelector.matchLabels.PSObject.Properties)
        if ($policy.spec.podSelector.matchLabels -and ($selector | Where-Object { $Pod.metadata.labels.($_.Name) -cne $_.Value })) { continue }
        if ($policy.spec.ingress -or $policy.spec.egress) {
            throw "A policy could allow traffic to the disposable callback switch ($($policy.metadata.name))."
        }
        if ($policy.metadata.name -ceq $Name) { $candidatePolicy = $policy }
    }
    if (!$candidatePolicy -or (($candidatePolicy.spec.policyTypes | Sort-Object) -join ',') -cne 'Egress,Ingress') {
        throw 'Expected a dedicated callback ingress and egress deny-all policy.'
    }
    $map = Invoke-Kube -n $namespace get configmap $Name -o json | ConvertFrom-Json
    if ($map.immutable -ne $true -or $Pod.spec.volumes[0].configMap.name -cne $Name -or !$Pod.spec.volumes[1].emptyDir) {
        throw 'Expected only immutable configuration and disposable callback scratch storage.'
    }
    if ($CallbackStationBrowser) { Assert-BrowserStationContainers $Pod }
    if ($CallbackStationTimerObserver -or $CallbackStationBrowserRingingReceipt) { Assert-NoAnswerObserverContainer $Pod }
    if ($CallbackStationRelayNativeMode -or $CallbackStationTerminalCustody) { Assert-StationRelayNativeContainers $Pod }
    if ($TimedIVRQualification) {
        Write-Output 'Timed IVR fixture has one private pod, no matching Service or allow policy, and immutable configuration.'
    } else {
        Write-Output 'Callback fixture has one private pod, no matching Service or allow policy, and immutable configuration.'
    }
}

function Get-CallbackProtectedInventory {
    $resources = 'deployment,statefulset,pod,pvc,service,configmap,secret,networkpolicy,serviceaccount,role,rolebinding'
    return @(Invoke-Kube -n $namespace get $resources --no-headers `
        -o 'custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid' | Sort-Object)
}

function Read-InstalledCompositionReplacement {
    $platform = Invoke-Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
    $pods = @((Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items)
    $template = $platform.spec.template
    $image = 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'
    if ($CompositionReplacementScope -cin @('332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')) {
        $image = if ($CompositionReplacementScope -ceq '332dec13ff') { $diagnosticComposition.nineteenthPlatform }
            elseif ($CompositionReplacementScope -ceq '332dec13fe') { $diagnosticComposition.eighteenthPlatform }
            elseif ($CompositionReplacementScope -ceq '332dec13fd') { $diagnosticComposition.seventeenthPlatform }
            elseif ($CompositionReplacementScope -ceq '332dec13fc') { $diagnosticComposition.sixteenthPlatform }
            elseif ($CompositionReplacementScope -cin @('332dec13fa','332dec13fb')) { $diagnosticComposition.fourteenthPlatform } else { $diagnosticComposition.twelfthPlatform }
        if ($image -ceq $diagnosticComposition.platform -or
            $image -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
            throw 'The exact Browser answer Platform candidate is not commissioned.'
        }
    } elseif ($diagnosticComposition) { $image = $diagnosticComposition.platform }
    if ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or
        $platform.metadata.labels.'projectpoutine.version' -cne 'v2' -or $platform.status.readyReplicas -ne 1 -or
        $platform.status.observedGeneration -ne $platform.metadata.generation -or $pods.Count -ne 1 -or $pods[0].metadata.deletionTimestamp -or
        $pods[0].spec.nodeName -cne "$context-server-0" -or $pods[0].status.containerStatuses.Count -ne 1 -or
        !$pods[0].status.containerStatuses[0].ready -or $pods[0].status.containerStatuses[0].imageID -cne $image -or
        ($template.spec.containers.name -join '|') -cne 'platform' -or $template.spec.containers[0].image -cne $image -or
        $template.metadata.annotations.'projectpoutine.station-replacement' -cne $CompositionReplacementScope -or
        $pods[0].metadata.annotations.'projectpoutine.station-replacement' -cne $CompositionReplacementScope) {
        throw 'The ordinary qualification requires the exact Ready replacement Tenant Platform.'
    }
    $pod = $pods[0]
    $owner = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owner.Count -ne 1) { throw 'Replacement Tenant Platform lost its controller.' }
    $rs = Invoke-Kube -n $namespace get rs $owner[0].name -o json | ConvertFrom-Json
    if ($rs.metadata.uid -cne $owner[0].uid -or
        @($rs.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $platform.metadata.uid }).Count -ne 1) {
        throw 'Replacement Tenant Platform is outside the exact installed Deployment.'
    }
    $tenant = @($template.spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_ENROLLMENT_TENANT')
    $uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
    if ($tenant.Count -ne 1 -or $tenant[0].valueFrom -or $tenant[0].value -cnotmatch $uuid -or
        $tenant[0].value -ceq 'f5bbc6f9-e004-477e-8953-0788632f00cc') { throw 'Replacement Tenant Platform identity is invalid.' }
    foreach ($actor in @($template.spec.containers[0],$pod.spec.containers[0])) {
        $selectors = @{V2_CALLBACK_ENROLLMENT_TENANT=$tenant[0].value;V2_CALLBACK_ENROLLMENT_PROFILE='installed-local';
            V2_CALLBACK_BROWSER_ACTIVATION_PROFILE='installed-local';V2_CALLBACK_PHYSICAL_DELIVERY_TENANT=$tenant[0].value}
        foreach ($key in $selectors.Keys) {
            $entry = @($actor.env | Where-Object name -CEQ $key)
            if ($entry.Count -ne 1 -or $entry[0].valueFrom -or $entry[0].value -cne $selectors[$key]) {
                throw 'The replacement tenant and live Station activation scope do not match.'
            }
        }
        $end = @($actor.env | Where-Object name -CEQ 'V2_CALLBACK_PHYSICAL_END_WORKER_DB')
        if ($actor.envFrom -or $end.Count -ne 1 -or $end[0].value -or $end[0].valueFrom.secretKeyRef.optional -or
            $end[0].valueFrom.secretKeyRef.key -cne 'V2_CALLBACK_PHYSICAL_END_WORKER_DB' -or
            $end[0].valueFrom.secretKeyRef.name -cne "callback-station-delivery-$CompositionDeliveryScope") {
            throw 'The replacement Platform is outside its independently selected delivery scope.'
        }
    }
    $format = 'jsonpath={.metadata.uid}|{.immutable}|{.type}|{.metadata.labels.projectpoutine\.callback-replacement}|{.data.tenantSlug}'
    $fields = (Invoke-Kube -n $namespace get secret "callback332-acceptance-login-$CompositionReplacementScope" -o $format) -split '\|',5
    if ($fields.Count -ne 5 -or $fields[0] -cnotmatch $uuid -or ($fields[1..3] -join '|') -cne "true|Opaque|$CompositionReplacementScope") {
        throw 'The selected replacement login does not identify the exact immutable synthetic scope.'
    }
    $slug = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($fields[4]))
    if ($slug -cnotmatch "\Acallback332-$CompositionReplacementScope[0-9a-f]{10}\z") { throw 'The replacement tenant slug changed.' }
    [pscustomobject]@{tenant=$tenant[0].value;slug=$slug}
}

function Assert-CallbackProductIdle($Voice) {
    $route = Invoke-Kube -n $namespace get configmap/voice-route-config --ignore-not-found -o json
    $arguments = @('-n',$namespace,'exec',$Voice.metadata.name,'-c','voice-observer','--','/opt/freeswitch/bin/voicewatch','delivery-status')
    $status = Invoke-Kube @arguments | ConvertFrom-Json
    if ($Callback335Baseline -or $CurrentFreeSwitchQualification) {
        # The observer retains its boot configuration after SQL admission is disabled.
        $sql = @'
SELECT (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
 AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled)
 AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>now())
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>clock_timestamp())
'@
        $unexpectedObserver = if ($CurrentFreeSwitchQualification) {
            $status.enabled -ne $false -or $status.mediaEnabled -ne $false -or $status.observing -ne $false
        } else { !$status.observing }
        if (!$route -or ($route | ConvertFrom-Json).data.generation -or $unexpectedObserver -or $status.pending -ne 0 -or
            @((Get-ObserverSnapshot $Voice).observations | Where-Object state -CEQ 'open').Count -or
            (Invoke-Kube -n $namespace exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $sql) -cne 't') {
            throw 'FreeSWITCH qualification requires drained V2 with all bindings disabled.'
        }
    } elseif ($protectedStationStandby) {
        $installedRoute = $route | ConvertFrom-Json
        $binding = if ($CompositionReplacementScope) { $CompositionBinding } else { '1a53a236-fce9-4d4c-a41f-c4651cf9450d' }
        if ($installedRoute.metadata.labels.'projectpoutine.version' -cne 'v2' -or
            $installedRoute.data.generation -cne $binding -or
            $installedRoute.data.mediaEnabled -cne 'true' -or $installedRoute.data.browserEnabled -cne 'true' -or
            !$status.enabled -or !$status.mediaEnabled -or $status.pending -ne 0) {
            throw 'The exact synthetic Voice route must remain idle.'
        }
        $journal = Get-ObserverSnapshot $Voice
        if (@($journal.observations | Where-Object state -CEQ 'open').Count) {
            throw 'The installed Voice observer still has an open native call.'
        }
        $postgres = Invoke-Kube -n $namespace get pod postgres-0 -o json | ConvertFrom-Json
        $expectedPostgresUID = if ($replacementPostgresPinned) { $CompositionPostgresPodUID.ToString() } else { 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' }
        if ($postgres.metadata.uid -cne $expectedPostgresUID -or $postgres.metadata.deletionTimestamp -or
            @($postgres.status.containerStatuses).Count -ne 1 -or !$postgres.status.containerStatuses[0].ready -or
            $postgres.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37') {
            throw 'Expected the pins for the local Voice database.'
        }
        $bindingClause = "(tenant_id,queue_id,generation)=('f5bbc6f9-e004-477e-8953-0788632f00cc','8583d7d5-420e-4197-bc1e-b9dedc099f26','$binding')"
        if ($CompositionReplacementScope) {
            $replacement = Read-InstalledCompositionReplacement
            $bindingClause = @"
(tenant_id,generation)=('$($replacement.tenant)','$binding')
 AND queue_id<>'8583d7d5-420e-4197-bc1e-b9dedc099f26' AND media_enabled AND browser_enabled
 AND tenant_id IN (SELECT id FROM v2_identity.tenants WHERE slug='$($replacement.slug)')
"@
        }
        $sql = @"
BEGIN READ ONLY;
SELECT (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
    AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
    AND (SELECT count(*) FROM v2_voice.bindings WHERE enabled)=1
    AND EXISTS (SELECT FROM v2_voice.bindings WHERE enabled AND NOT drained AND local_callback_offers AND local_callback_reservations
        AND $bindingClause)
    AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
    AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL);
ROLLBACK;
"@
        if ((Invoke-Kube -n $namespace exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $sql) -cne 't') {
            throw 'Installed Voice is not idle within the pinned synthetic route.'
        }
        if ($CallbackCompositionInstalled) {
            $authority = @'
BEGIN READ ONLY;
SELECT NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>clock_timestamp());
ROLLBACK;
'@
            if ((Invoke-Kube -n $namespace exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $authority) -cne 't') {
                throw 'The installed physical callback authority is active.'
            }
        }
        $standby = 'test ! -e /station-executor/provision.json && test ! -e /station-sip-plan/browser.json && test ! -s /station-witness-provision/scope.json'
        Invoke-PodScript $Voice.metadata.name $standby | Out-Null
    } elseif (($route -and ($route | ConvertFrom-Json).data.generation) -or $status.enabled -or $status.mediaEnabled -or $status.pending -ne 0) {
        throw 'The V2 product voice route or observer deliveries are active.'
    }
    $native = Invoke-PodScript $Voice.metadata.name '/opt/freeswitch/bin/fs_cli -n -x "show channels count" voice-switch'
    if ($native -notcontains '0 total.') { throw 'The V2 product switch has active channels.' }
    $forward = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() |
        Where-Object Port -eq 28572
    if ($forward) { throw 'The loopback browser media forward is open.' }
}

function Get-VoiceConfiguration {
    $settings = Invoke-Kube -n $namespace get configmap/voice-switch networkpolicy/voice-switch networkpolicy/voice-switch-ingress-client -o json | ConvertFrom-Json
    if ($settings.items.Count -ne 3) { throw 'Expected the V2 voice config and network policies.' }
    $settings.items | ForEach-Object { "$($_.metadata.name)=$($_.metadata.uid):$($_.metadata.resourceVersion)" }
    if ($protectedStationStandby) {
        $route = Invoke-Kube -n $namespace get configmap voice-route-config -o json | ConvertFrom-Json
        "$($route.metadata.name)=$($route.metadata.uid):$($route.metadata.resourceVersion)"
    }
    if ($CompositionReplacementScope) {
        $platform = Invoke-Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
        "$($platform.metadata.name)=$($platform.metadata.uid):$($platform.metadata.resourceVersion)"
    }
    if ($ProtectedStationSipConfigScope) {
        $stationConfig = Get-ExactProtectedStationSipConfig
        "$($stationConfig.metadata.name)=$($stationConfig.metadata.uid):$($stationConfig.metadata.resourceVersion)"
    }
}

function Get-ExactProtectedStationSipConfig {
    if ($Callback335Baseline -or $CurrentFreeSwitchQualification) { $ProtectedStationSipConfigScope = '03fdf6a911' }
    $stock = Invoke-Kube -n $namespace get configmap voice-switch -o json | ConvertFrom-Json
    $plan = New-CallbackStationProtectedSipConfigMap -Baseline $stock -Scope $ProtectedStationSipConfigScope
    $candidate = Invoke-Kube -n $namespace get configmap $plan.Manifest.metadata.name -o json | ConvertFrom-Json
    Assert-CallbackStationProtectedSipConfigMap -Candidate $candidate -Plan $plan
    return $candidate
}

function Test-InstalledProtectedStationSipConfig($Voice) {
    $config = Get-ExactProtectedStationSipConfig
    $volume = @($Voice.spec.volumes | Where-Object name -CEQ 'config')
    $users = @($Voice.spec.containers | Where-Object { @($_.volumeMounts | Where-Object name -CEQ 'config').Count })
    $mount = @($users[0].volumeMounts | Where-Object name -CEQ 'config')
    if ($volume.Count -ne 1 -or $volume[0].configMap.name -cne $config.metadata.name -or $volume[0].configMap.defaultMode -ne 420 -or
        $volume[0].configMap.optional -or $volume[0].configMap.items -or $users.Count -ne 1 -or $users[0].name -cne 'voice-switch' -or
        $mount.Count -ne 1 -or $mount[0].mountPath -cne '/voice-config' -or !$mount[0].readOnly -or $mount[0].subPath -or $mount[0].subPathExpr) {
        throw 'The installed switch did not mount the exact immutable protected SIP ConfigMap.'
    }
    $hash = Get-CallbackStationProtectedSipSHA256 $config.data.'freeswitch.xml'
    if ((Invoke-PodScript $Voice.metadata.name (Get-CallbackStationProtectedSipNativeProbe -SHA256 $hash)) -cne 'protected-station-sip-ready') {
        throw 'The installed switch did not start the exact protected SIP endpoints.'
    }
    Write-Output 'The exact immutable protected SIP configuration binds IPv4 loopback UDP 5072 and 5074 with no TCP exposure.'
}

function Invoke-MediaFixture([string] $PodName, [string] $Path, [string] $Script, [scriptblock] $During, [switch] $ExpectReplacement) {
    if ($PodName -cnotmatch '^voice-switch-[a-z0-9-]+$') { throw 'Unexpected voice pod name.' }
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    # Pass the shell script as an argument so stdin stays available for the binary.
    $command = '"eval \"$(printf %s ' + $encoded + ' | base64 -d)\""'
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $kubectl
    $start.Arguments = "--kubeconfig `"$kubeconfig`" --context $context -n $namespace --request-timeout=55s exec -i $PodName -c voice-switch -- sh -ec $command"
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $process = [Diagnostics.Process]::Start($start)
    try {
        $fixture = [IO.File]::OpenRead($Path)
        try {
            if (!$fixture.CopyToAsync($process.StandardInput.BaseStream).Wait(15000)) { throw 'Timed out streaming the V2 media fixture.' }
        } finally {
            $fixture.Dispose()
            $process.StandardInput.Close()
        }
        if ($During) {
            try { & $During } catch {
                # Let the bounded local SIP client finish its cleanup even if
                # an independent readback or assertion fails.
                [void] $process.WaitForExit(42000)
                throw
            }
        }
        if (!$process.WaitForExit(48000) -or (!$ExpectReplacement -and $process.ExitCode -ne 0)) { throw 'V2 loopback media verification failed.' }
    } finally {
        if (!$process.HasExited) { $process.Kill() }
        $process.Dispose()
    }
}

function Test-LoopbackMedia($Pod, [string] $ExpectedConfig, [string] $Mode = '', [scriptblock] $During, [switch] $ExpectReplacement) {
    if ($Mode -cnotin @('','park-client-bye','park-switch-bye','admission-client-bye','admission-switch-bye')) {
        throw 'Unsupported fixed voice fixture mode.'
    }
    $runtime = Split-Path -Parent $kubeconfig
    $binary = Join-Path $runtime "$run-media"
    $envNames = @('GOOS','GOARCH','CGO_ENABLED','GOCACHE','GOTOOLCHAIN','GOPROXY','GOSUMDB','GOENV','GOWORK','GOFLAGS')
    $previous = @{}
    foreach ($name in $envNames) { $previous[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
    Push-Location -LiteralPath $root
    try {
        $env:GOOS = 'linux'
        $env:GOARCH = 'amd64'
        $env:CGO_ENABLED = '0'
        $env:GOCACHE = Join-Path $runtime 'go-cache'
        $env:GOTOOLCHAIN = 'local'
        $env:GOPROXY = 'off'
        $env:GOSUMDB = 'off'
        $env:GOENV = 'off'
        $env:GOWORK = 'off'
        $env:GOFLAGS = ''
        & go.exe build -trimpath -ldflags '-s -w' -o $binary ./deploy/voice/mediaqa
        if ($LASTEXITCODE -ne 0) { throw 'Could not compile the V2 media fixture.' }
        $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
        $remote = @'
set -eu
test "$(id -u)" = 65532
channel_count() {
  /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch | awk '$2 == "total." {print $1}'
}
test "$(channel_count)" = 0 || { echo 'The local switch must be idle before the media check.' >&2; exit 1; }
umask 077
scratch=$(mktemp -d /voice-runtime/__RUN__-media.XXXXXX)
cleanup() { rm -f "$scratch/fixture"; rmdir "$scratch"; }
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
cat > "$scratch/fixture"
printf '%s  %s\n' __SHA__ "$scratch/fixture" | sha256sum -c --status -
chmod 0700 "$scratch/fixture"
result=0
timeout 34 "$scratch/fixture" __MODE__ || result=$?
for attempt in 1 2 3 4 5; do
  if [ "$(channel_count)" = 0 ]; then exit "$result"; fi
  sleep 1
done
echo 'FreeSWITCH still has an active channel after media verification.' >&2
exit 1
'@
        $remote = $remote.Replace('__SHA__',$sha).Replace('__RUN__',$run).Replace('__MODE__',$Mode)
        $current = Get-VoicePod
        if ($current.metadata.uid -ne $Pod.metadata.uid -or (@(Get-VoiceConfiguration) -join '|') -ne $ExpectedConfig) {
            throw 'Voice pod or its configuration changed before media verification.'
        }
        Assert-NoService $current
        try {
            Invoke-MediaFixture $Pod.metadata.name $binary $remote -During $During -ExpectReplacement:$ExpectReplacement
        } finally {
            if (!$ExpectReplacement) {
                Invoke-PodScript $Pod.metadata.name ('for probe in /voice-runtime/' + $run + '-media.*; do test ! -e "$probe" || exit 1; done') | Out-Null
            }
        }
    } finally {
        Pop-Location
        foreach ($name in $envNames) { [Environment]::SetEnvironmentVariable($name,$previous[$name],'Process') }
        if (Test-Path -LiteralPath $binary) { Remove-Item -LiteralPath $binary }
    }
}

function Get-ObserverSnapshot($Pod) {
    $arguments = @('-n',$namespace,'exec',$Pod.metadata.name,'-c','voice-observer','--','/opt/freeswitch/bin/voicewatch','snapshot')
    $text = @(Invoke-Kube @arguments) -join "`n"
    if ([Text.Encoding]::UTF8.GetByteCount($text) -gt 65536) { throw 'Observer response exceeded its journal bound.' }
    $snapshot = $text | ConvertFrom-Json
    $keys = @('version','connection','authenticatedAt','heartbeatAt','saturated','observations')
    if ($snapshot.version -ne 1 -or $snapshot.connection -cnotin @('listening','disconnected') -or
        $snapshot.observations.Count -gt 128 -or $snapshot.saturated -or
        @($snapshot.PSObject.Properties.Name | Where-Object { $_ -cnotin $keys }).Count) {
        throw 'Unexpected voice observer snapshot or observation retention exhausted.'
    }
    $known = @{}
    foreach ($entry in $snapshot.observations) {
        $key = "$($entry.coreId)/$($entry.legId)"
        $uuid = '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
        if ($entry.coreId -cnotmatch $uuid -or $entry.legId -cnotmatch $uuid -or $known.ContainsKey($key) -or
            $entry.state -cnotin @('open','closed','interrupted','unmatched') -or
            @($entry.PSObject.Properties.Name | Where-Object { $_ -cnotin @('coreId','legId','state','parkedAt','hangupAt') }).Count) {
            throw 'Observer exposed an unexpected field, duplicated a leg or accepted an invalid key.'
        }
        $known[$key] = $true
    }
    return $snapshot
}

function Test-ObserverRuntime($Pod) {
    $script = @'
set -eu
test "$(id -u)" = 65533
test "$(awk '/^Uid:/ {print $2}' /proc/1/status)" = 65533
test "$(awk '/^CapEff:/ {print $2}' /proc/1/status)" = 0000000000000000
awk '$2 == "/" && $4 ~ /^ro(,|$)/ {found=1} END {exit !found}' /proc/mounts
awk '$2 == "/voice-observations" && $4 ~ /^rw(,|$)/ {found=1} $2 == "/voice-runtime" || $2 == "/voice-config" {wrong=1} END {exit (!found || wrong)}' /proc/mounts
awk '$2 == "/voice-ingress-tls" && $4 ~ /^ro(,|$)/ {found=1} END {exit !found}' /proc/mounts
awk '$4 == "0A" && $2 != "0100007F:1F55" && $2 != "0100007F:13C4" && $2 != "0100007F:6F9C" {wrong=1} END {exit wrong}' /proc/net/tcp
if [ -r /proc/net/tcp6 ]; then
  awk '$4 == "0A" {wrong=1} END {exit wrong}' /proc/net/tcp6
fi
/opt/freeswitch/bin/voicewatch health
'@
    Invoke-PodScript $Pod.metadata.name $script voice-observer | Out-Null
    $snapshot = Get-ObserverSnapshot $Pod
    if ($snapshot.connection -cne 'listening' -or !$snapshot.authenticatedAt -or @($snapshot.observations | Where-Object state -CEQ 'open').Count) {
        throw 'Expected a healthy authenticated observer and no previous open fixture leg.'
    }
    Write-Output 'The observer has no added TCP listener, runs as UID 65533 and reads its own persistent journal.'
}

function Test-BrowserRuntime($Pod) {
    $script = @'
set -eu
test "$(id -u)" = 65534
test "$(awk '/^CapEff:/ {print $2}' /proc/1/status)" = 0000000000000000
test -z "${ESL_PASSWORD:-}"
test ! -e /voice-observations
test ! -e /voice-ingress-tls
test ! -e /voice-capture
awk '$2 == "/voice-browser-tls" && $4 ~ /^ro(,|$)/ {found=1} END {exit !found}' /proc/mounts
/opt/freeswitch/bin/browsermedia health
if [ "${VOICE_BROWSER_ENABLED:-}" = true ]; then
    awk '$4 == "0A" && $2 == "0100007F:6F9C" {count++} END {exit count != 1}' /proc/net/tcp
else
    awk '$4 == "0A" && $2 ~ /:6F9C$/ {bad=1} END {exit bad}' /proc/net/tcp
fi
awk '$4 == "0A" && $2 ~ /:6F9C$/ && $2 != "0100007F:6F9C" {bad=1} END {exit bad}' /proc/net/tcp
echo browser-identity-and-loopback-ok
'@
    if ((Invoke-PodScript $Pod.metadata.name $script voice-browser) -notcontains 'browser-identity-and-loopback-ok') {
        throw 'Browser adapter identity or media listener verification failed.'
    }
    Write-Output 'Browser adapter uses its own credential mount and only opens the fixed loopback TCP port when enabled.'
}

function Get-ObservationSignatures($Snapshot) {
    return ConvertTo-Json -Compress -Depth 6 -InputObject @($Snapshot.observations)
}

function Get-NewObservations($Prior, $Current) {
    $known = @{}
    foreach ($row in $Prior.observations) { $known["$($row.coreId)/$($row.legId)"] = $true }
    foreach ($row in $Current.observations) {
        if (!$known.ContainsKey("$($row.coreId)/$($row.legId)")) { $row }
    }
}

function Assert-RealParkLeg($Pod, $Row) {
    $script = @'
set -eu
api() { /opt/freeswitch/bin/fs_cli -n -x "$1" voice-switch; }
test "$(api 'uuid_exists __LEG__')" = true || { echo voice-qa-park-leg; exit 1; }
test "$(api 'uuid_getvar __LEG__ poutine_voice_observer')" = v2-park || { echo voice-qa-park-marker; exit 1; }
snapshot="$(api 'uuid_dump __LEG__')"
printf '%s\n' "$snapshot" | awk -F': ' '
  $1=="Core-UUID" && $2=="__CORE__" {core=1}
  $1=="Unique-ID" && $2=="__LEG__" {leg=1}
  $1=="Caller-Destination-Number" && $2=="7002" {dest=1}
  $1=="Caller-Context" && $2=="voice-switch" {ctx=1}
  $1=="Call-Direction" && $2=="inbound" {inbound=1}
  END {exit !(core && leg && dest && ctx && inbound)}' || { echo voice-qa-park-identity; exit 1; }
'@
    $uuid = '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
    if ($Row.coreId -cnotmatch $uuid -or $Row.legId -cnotmatch $uuid) { throw 'Unexpected Park row identity.' }
    Invoke-PodScript $Pod.metadata.name $script.Replace('__CORE__',$Row.coreId).Replace('__LEG__',$Row.legId) | Out-Null
}

function Wait-NewPark($Pod, $Prior) {
    for ($attempt = 0; $attempt -lt 12; $attempt++) {
        $snapshot = Get-ObserverSnapshot $Pod
        $rows = @(Get-NewObservations $Prior $snapshot)
        if ($rows.Count -gt 0) {
            if ($rows.Count -ne 1 -or $rows[0].state -cne 'open' -or !$rows[0].parkedAt -or $rows[0].hangupAt) {
                throw 'Expected exactly one new open Park row while the local 7002 dialog was live.'
            }
            Assert-RealParkLeg $Pod $rows[0]
            return $rows[0]
        }
        Start-Sleep -Milliseconds 230
    }
    throw 'The real loopback call did not yield an observed Park record.'
}

function Confirm-ParkState($Pod, $Prior, $Open, [string] $State) {
    for ($attempt = 0; $attempt -lt 12; $attempt++) {
        $snapshot = Get-ObserverSnapshot $Pod
        $added = @(Get-NewObservations $Prior $snapshot)
        if ($added.Count -ne 1 -or $added[0].coreId -cne $Open.coreId -or $added[0].legId -cne $Open.legId -or
            $added[0].parkedAt -cne $Open.parkedAt) {
            throw 'The original Park row was lost or duplicated after the fixture.'
        }
        if ($added[0].state -ceq $State) {
            if (($State -eq 'closed' -and (!$added[0].hangupAt -or [DateTimeOffset] $added[0].hangupAt -lt [DateTimeOffset] $added[0].parkedAt)) -or
                ($State -eq 'interrupted' -and $added[0].hangupAt)) {
                throw 'Park completion did not preserve actual terminal evidence.'
            }
            $retained = [pscustomobject] @{ observations = @($snapshot.observations | Where-Object { $_.coreId -cne $Open.coreId -or $_.legId -cne $Open.legId }) }
            if ((Get-ObservationSignatures $retained) -cne (Get-ObservationSignatures $Prior)) { throw 'Previously persisted observation rows changed.' }
            return $snapshot
        }
        Start-Sleep -Milliseconds 230
    }
    throw "Original Park row did not become $State."
}

function Test-ParkedObservation($Pod, [string] $ExpectedConfig, [string] $ExpectedClaim) {
    $prior = Get-ObserverSnapshot $Pod
    if ($prior.observations.Count -gt 124) { throw 'Too few journal slots remain for independent fixtures.' }
    Test-LoopbackMedia $Pod $ExpectedConfig
    if ((Get-ObservationSignatures (Get-ObserverSnapshot $Pod)) -cne (Get-ObservationSignatures $prior)) {
        throw 'The ordinary 7001 echo dialogs must never affect the observer journal.'
    }
    Write-Output 'Verified 7001 echo is unchanged and excluded from observation.'
    foreach ($mode in @('park-client-bye','park-switch-bye')) {
        $progress = @{ open = $null }
        $during = { $progress.open = Wait-NewPark $Pod $prior }
        Test-LoopbackMedia $Pod $ExpectedConfig $mode $during
        if (!$progress.open) { throw 'Live observation evidence was not captured.' }
        $prior = Confirm-ParkState $Pod $prior $progress.open closed
    }
    Write-Output 'Two actual 7002 calls recorded same-leg PARK and HANGUP exactly once, with no added journal fields.'
    if (!$RestartVoice) { return }
    $progress = @{ open = $null; updatedPod = $null }
    $during = {
        $progress.open = Wait-NewPark $Pod $prior
        $current = Get-VoicePod
        if ($current.metadata.uid -cne $Pod.metadata.uid -or $current.metadata.uid -cne $ExpectedOriginalPodUID -or
            (Get-VoiceClaim) -cne $ExpectedClaim -or (@(Get-VoiceConfiguration) -join '|') -cne $ExpectedConfig) {
            throw 'Exact voice target pod, claim or configuration changed before the requested recreation.'
        }
        Write-Output "Recreating the verified V2 voice pod $($Pod.metadata.uid) during its own synthetic parked call."
        Invoke-Kube -n $namespace rollout restart deployment/voice-switch | Out-Null
        $script:voiceRestartBegan = $true
        Invoke-Kube -n $namespace rollout status deployment/voice-switch --timeout=85s | Out-Null
        $progress.updatedPod = Get-VoicePod
        if ($progress.updatedPod.metadata.uid -ceq $Pod.metadata.uid) { throw 'Expected a replacement V2 voice pod.' }
    }
    Test-LoopbackMedia $Pod $ExpectedConfig 'park-switch-bye' $during -ExpectReplacement
    if (!$progress.updatedPod -or !$progress.open) { throw 'Single scoped voice recreation evidence did not complete.' }
    Confirm-ParkState $progress.updatedPod $prior $progress.open interrupted | Out-Null
    Test-ObserverRuntime $progress.updatedPod
    Write-Output "V2 voice pod $($progress.updatedPod.metadata.uid) retained prior terminal rows and interrupted its open observation without inventing hangup."
}

function Test-FreeSwitchRuntime($Pod) {
    $expectedLoadedModules = if ($Pod.metadata.annotations.'projectpoutine.voice-ivr' -ceq 'v1') { $compiledModules } else { $loadedModules }
    $expectedCompiledModules = $compiledModules
    if ($Pod.metadata.annotations.'projectpoutine.voice-voicemail' -ceq 'v1') {
        $expectedCompiledModules = $compiledModules + 'mod_native_file'
        $expectedLoadedModules = $expectedLoadedModules + 'mod_native_file'
    }
    $script = @'
set -eu
test "$(id -u)" = 65532
test "$(awk '/^Uid:/ {print $2}' /proc/1/status)" = 65532
test "$(awk '/^CapEff:/ {print $2}' /proc/1/status)" = 0000000000000000
awk '$2 == "/" && $4 ~ /^ro(,|$)/ {found=1} END {exit !found}' /proc/mounts
test -n "$ESL_PASSWORD" && test "$ESL_PASSWORD" != ClueCon
cli="$(command -v fs_cli || true)"
if [ -z "$cli" ]; then
    for path in /opt/freeswitch/bin/fs_cli /usr/local/freeswitch/bin/fs_cli /usr/bin/fs_cli; do
        if [ -x "$path" ]; then cli="$path"; break; fi
    done
fi
test -n "$cli"
api() { "$cli" -n -x "$1" voice-switch; }
status="$(api status 2>/dev/null)"
if ! printf '%s' "$status" | grep -Eq 'FreeSWITCH.*1\.11\.4'; then echo voice-qa-status-version; exit 24; fi
bash -se <<'AUTH'
probe() (
    local kind="$1"
    local credential="$2"
    exec 3<>/dev/tcp/127.0.0.1/8021
    IFS= read -r -t 2 challenge <&3
    [[ "$challenge" == *auth/request* ]]
    IFS= read -r -t 2 blank <&3
    printf 'auth %s\n\n' "$credential" >&3
    for i in 1 2 3 4; do
        IFS= read -r -t 2 line <&3 || exit 1
        if [[ "$line" == *Reply-Text:* ]]; then
            if [[ "$kind" == correct ]]; then [[ "$line" == *"+OK accepted"* ]];
            else [[ "$line" == *"-ERR"* && "$line" != *"+OK accepted"* ]]; fi
            exit
        fi
    done
    exit 1
)
probe invalid ClueCon
probe correct "$ESL_PASSWORD"
AUTH
moddir=/opt/freeswitch/mod
test -d "$moddir"
for module in "$moddir"/mod_*.so; do
    test -f "$module"
    name="$(basename "$module" .so)"
    printf 'compiled:%s\n' "$name"
    loaded="$(api "module_exists $name" 2>/dev/null)"
    case "$loaded" in
        true) printf 'loaded:%s\n' "$name" ;;
        false) ;;
        *) echo voice-qa-module-readback; exit 27 ;;
    esac
done
if [ -r /proc/1/maps ]; then
    grep -oE '/opt/freeswitch/mod/mod_[A-Za-z0-9_]+\.so' /proc/1/maps |
        sed -E 's|.*/(mod_[A-Za-z0-9_]+)\.so|mapped:\1|' | sort -u
fi
if find /opt/freeswitch -type f | grep -Eqi '/(mod_signalwire|mod_verto|libsignalwire|libks)'; then
    echo voice-qa-hosted-artifact
    exit 26
fi
test -f /voice-config/freeswitch.xml
if grep -Eqi '<gateway([[:space:]>]|s>)|stun:|turn:|mod_signalwire|mod_verto' /voice-config/freeswitch.xml; then
    echo voice-qa-external-config
    exit 28
fi
grep -q 'name="disable-register" value="true"' /voice-config/freeswitch.xml
soft="$(api 'sofia status' 2>/dev/null)"
printf '%s\n' "$soft" | grep -Eqi 'voice-switch[[:space:]].*RUNNING'
if printf '%s\n' "$soft" | grep -Eqi '[[:space:]]gateway[[:space:]]'; then
    echo voice-qa-gateway-detected
    exit 29
fi
awk '$4 == "0A" && $2 == "0100007F:1F55" {found=1} END {exit !found}' /proc/net/tcp
awk '$2 == "0100007F:13C4" {found=1} END {exit !found}' /proc/net/udp
for table in /proc/net/tcp /proc/net/udp; do
    awk '$2 ~ /:(1F55|13C4)$/ && $2 !~ /^0100007F:/ {bad=1} END {exit bad}' "$table"
done
for table in /proc/net/tcp6 /proc/net/udp6; do
    if [ -r "$table" ]; then
        awk '$2 ~ /:(1F55|13C4)$/ {bad=1} END {exit bad}' "$table"
    fi
done
echo loopback-and-auth-ok
'@
    $result = @(Invoke-PodScript $Pod.metadata.name $script)
    foreach ($prefix in @('loaded:','compiled:')) {
        $names = @($result | Where-Object { $_.StartsWith($prefix) } |
            ForEach-Object { $_.Substring($prefix.Length) } | Sort-Object -Unique)
        $expected = if ($prefix -eq 'loaded:') { $expectedLoadedModules } else { $expectedCompiledModules }
        if (($names -join ',') -cne (($expected | Sort-Object) -join ',')) {
            throw "$prefix module allowlist mismatch. Observed $($names -join ', ')."
        }
    }
    $mapped = @($result | Where-Object { $_.StartsWith('mapped:') } |
        ForEach-Object { $_.Substring(7) } | Sort-Object -Unique)
    if ($mapped.Count -gt 0 -and ($mapped -join ',') -cne (($expectedLoadedModules | Sort-Object) -join ',')) {
        throw 'Mapped FreeSWITCH modules differ from the runtime allowlist.'
    }
    if ($result -notcontains 'loopback-and-auth-ok') { throw 'Actual IPv4 loopback and ESL auth checks did not complete.' }
    Write-Output 'FreeSWITCH 1.11.4, exact module lists, non-root UID, correct/bad ESL auth and IPv4 loopback sockets passed.'
}

function New-ProbePod([string] $Name, [string] $Role, [string[]] $Command) {
    return @{
        apiVersion='v1';kind='Pod';metadata=@{name=$Name;namespace=$namespace;labels=@{'qa-voice'=$run;'qa-role'=$Role}}
        spec=@{automountServiceAccountToken=$false;restartPolicy='Never';terminationGracePeriodSeconds=3;containers=@(
            @{name='probe';image=$image;imagePullPolicy='IfNotPresent';command=$Command}
        )}
    }
}

function Test-Canary($Pod) {
    $whichClient = @{matchLabels=@{'qa-voice'=$run;'qa-role'='client'}}
    $whichCanary = @{matchLabels=@{'qa-voice'=$run;'qa-role'='canary'}}
    $whichVoice = @{matchLabels=@{'app.kubernetes.io/name'='voice-switch'}}
    $fixture = @{
        apiVersion='v1';kind='List';items=@(
            (New-ProbePod $client client @('sleep','100'))
            (New-ProbePod $canary canary @('sh','-ec','mkdir -p /tmp/www; echo voice-qa-canary > /tmp/www/index.html; exec httpd -f -p 8080 -h /tmp/www'))
            @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name=$client;namespace=$namespace;labels=@{'qa-voice'=$run}}
              spec=@{podSelector=$whichClient;policyTypes=@('Egress');egress=@(
                @{to=@(@{podSelector=$whichCanary});ports=@(@{protocol='TCP';port=8080})}
                @{to=@(@{podSelector=$whichVoice});ports=@(@{protocol='TCP';port=8021})}
                @{to=@(@{podSelector=$whichVoice});ports=@(@{protocol='TCP';port=28572})}
              )}}
            @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name=$canary;namespace=$namespace;labels=@{'qa-voice'=$run}}
              spec=@{podSelector=$whichCanary;policyTypes=@('Ingress');ingress=@(
                @{from=@(@{podSelector=$whichClient},@{podSelector=$whichVoice});ports=@(@{protocol='TCP';port=8080})}
              )}}
        )
    }
    try {
        $fixture | ConvertTo-Json -Compress -Depth 20 |
            & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace create -f -
        if ($LASTEXITCODE -ne 0) { throw 'Could not create isolated canary controls.' }
        Invoke-Kube -n $namespace wait --for=condition=Ready "pod/$client" "pod/$canary" --timeout=65s
        $canaryIP = Invoke-Kube -n $namespace get pod $canary -o 'jsonpath={.status.podIP}'
        $voiceIP = $Pod.status.podIP
        foreach ($address in @($canaryIP,$voiceIP)) {
            if ($address -notmatch '^\d{1,3}(\.\d{1,3}){3}$') { throw 'Expected numeric isolated V2 IPv4 addresses.' }
        }
        $positive = @'
for attempt in 1 2 3 4 5; do
    if [ "$(wget -qO- -T 2 http://VOICE_QA_CANARY:8080/ || true)" = voice-qa-canary ]; then exit 0; fi
    sleep 1
done
echo voice-qa-canary-unreachable
exit 30
'@
        Invoke-PodScript $client $positive.Replace('VOICE_QA_CANARY',$canaryIP)
        Invoke-PodScript $client "if nc -w 2 $voiceIP 8021 </dev/null >/dev/null 2>&1; then exit 31; fi"
        Invoke-PodScript $client "if nc -w 2 $voiceIP 28572 </dev/null >/dev/null 2>&1; then exit 33; fi"
        $egress = @'
command -v bash >/dev/null
if timeout 3 bash -c 'exec 3<>/dev/tcp/VOICE_QA_CANARY/8080' >/dev/null 2>&1; then exit 32; fi
echo canary-denied
'@
        if ((Invoke-PodScript $Pod.metadata.name $egress.Replace('VOICE_QA_CANARY',$canaryIP)) -ne 'canary-denied') {
            throw 'Expected actual switch egress to fail against the controlled canary.'
        }
        Write-Output 'Canary positive control passed. Switch egress and direct non-loopback ESL reachability were denied.'
    } finally {
        Invoke-Kube -n $namespace delete 'pod,networkpolicy' -l "qa-voice=$run" --ignore-not-found --timeout=50s
    }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to verify voice outside the V2 local cluster.'
}
$before = Get-ExternalInventory
$foundation = Get-Dependencies
$voice = Get-VoicePod
if ($RestartVoice -and (!$Observe -or !$ExpectedOriginalPodUID -or $ExpectedOriginalPodUID -cne $voice.metadata.uid)) {
    throw 'A voice recreation requires -Observe and the independently checked exact original V2 voice pod UID.'
}
Assert-NoService $voice
$voiceConfig = @(Get-VoiceConfiguration) -join '|'
$voiceClaim = Get-VoiceClaim
$protectedVoice = if ($Callback335Baseline -or $CallbackQualification -or $TimedIVRQualification -or $SecurePauseQualification) { @(Get-CallbackProtectedInventory) -join "`n" }
$voiceRestartBegan = $false
try {
    if ($Callback335Baseline -or $CallbackQualification -or $TimedIVRQualification -or $SecurePauseQualification) { Assert-CallbackProductIdle $voice }
    Test-FreeSwitchRuntime $voice
    if ($Callback335Baseline -or $CurrentFreeSwitchQualification -or $ProtectedStationSipConfigScope) { Test-InstalledProtectedStationSipConfig $voice }
    Test-ObserverRuntime $voice
    Test-BrowserRuntime $voice
    if (!$CallbackQualification -and !$TimedIVRQualification -and !$SecurePauseQualification) { Test-Canary $voice }
    if ($Observe) {
        Test-ParkedObservation $voice $voiceConfig $voiceClaim
    } elseif ($Media) {
        Test-LoopbackMedia $voice $voiceConfig
    }
    if ($Admission) {
        $fixtureVoice = if ($RestartVoice) { Get-VoicePod } else { $voice }
        Test-LoopbackMedia $fixtureVoice $voiceConfig 'admission-client-bye'
        Test-LoopbackMedia $fixtureVoice $voiceConfig 'admission-switch-bye'
    }
    if ($TransferQualification -or $HoldQualification -or $VoicemailQualification -or $TimedIVRQualification -or $SecurePauseQualification -or $CallbackQualification) {
        $fixtureVoice = if ($RestartVoice) { Get-VoicePod } else { $voice }
        Test-NativeVoiceQualification $fixtureVoice -Hold:$HoldQualification -Voicemail:$VoicemailQualification -Callback:$CallbackQualification `
            -TimedIVR:$TimedIVRQualification -SecurePause:$SecurePauseQualification
    }
} finally {
    $after = Get-VoicePod
    Assert-NoService $after
    $baselineChanges = @(
        if (($after.metadata.uid -cne $voice.metadata.uid) -ne $voiceRestartBegan) { 'voice pod UID' }
        if ((Get-VoiceClaim) -cne $voiceClaim) { 'voice PVC identity' }
        if ((@(Get-VoiceConfiguration) -join '|') -cne $voiceConfig) { 'voice configuration' }
        if ((Get-Dependencies) -cne $foundation) { 'V2 foundation workload identities' }
        $externalBefore = $before | ConvertFrom-Json
        $externalAfter = Get-ExternalInventory | ConvertFrom-Json
        foreach ($key in @('containers','networks','volumes','kubeconfig')) {
            if (($externalBefore.$key -join "`n") -cne ($externalAfter.$key -join "`n")) { "external $key" }
        }
    )
    if ($baselineChanges.Count) {
        throw "Unexpected baseline change during voice QA ($($baselineChanges -join ', '))."
    }
    if ($Callback335Baseline -or $CallbackQualification -or $TimedIVRQualification -or $SecurePauseQualification) {
        Assert-CallbackProductIdle $after
        $protected = @(Get-CallbackProtectedInventory)
        if (($protected -join "`n") -cne $protectedVoice) { throw 'Protected V2 identities changed or disposable voice resources remain.' }
        Write-Output "$($protected.Count) protected V2 resource identities and the idle product voice baseline matched."
    }
}
Write-Output 'Local FreeSWITCH readiness, runtime isolation and unchanged V1/dependencies passed.'
