[CmdletBinding(DefaultParameterSetName = 'Enable')]
param(
    [Parameter(Mandatory, ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $TenantId,
    [Parameter(Mandatory, ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $QueueId,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('\A[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\z')]
    [string] $TenantDIDId,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidateRange(1,9223372036854775807)]
    [long] $TenantSetupRevision,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableMedia,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableBrowserMedia,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableHold,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $TransferAgentId,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $TransferQueueId,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$')]
    [string] $WorkflowId,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidateRange(1,100)]
    [int] $WorkflowRevision,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableIVR,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableVoicemail,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableCallback,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableLocalMixedIVR,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableLocalCallbackStation,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')]
    [string] $ReplacementScope,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $Preview333Manual,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $Preview333PlatformPreflight,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $Preview333NoAnswer,
    [Parameter(ParameterSetName = 'Enable')]
    [string] $PredecessorEvidencePath,
    [Parameter(ParameterSetName = 'Disable')]
    [switch] $RetireThirdScopePredecessor,
    [Parameter(ParameterSetName = 'Disable')]
    [ValidateSet('332dec13bf','332dec13c0','332dec13d1','332dec13e2','332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff','333dec1601','333dec1602')]
    [string] $RetireReplacementPredecessor,
    [Parameter(ParameterSetName = 'Disable')]
    [switch] $Preview333ManualRetirement,
    [Parameter(Mandatory, ParameterSetName = 'Disable')]
    [switch] $Disable
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
$config = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$hasMedia = $EnableMedia -or $EnableBrowserMedia
if ($EnableHold -and !$hasMedia) { throw 'Agent Hold requires an enabled media route.' }
$transferEnabled = [bool]($TransferAgentId -or $TransferQueueId)
$workflowEnabled = [bool]($WorkflowId -or $WorkflowRevision)
if ([bool]$TenantDIDId -ne [bool]$TenantSetupRevision) {
    throw 'A tenant route requires both TenantDIDId and TenantSetupRevision.'
}
if ($TenantDIDId -and ($EnableCallback -or $EnableLocalCallbackStation -or $ReplacementScope -or $transferEnabled)) {
    throw 'Tenant DID routes do not support callbacks, station replacement or transfer grants.'
}
if ($workflowEnabled -and (!$WorkflowId -or !$WorkflowRevision)) {
    throw 'Voice workflow intake requires a workflow ID and an exact published revision.'
}
if ($EnableIVR -and !$workflowEnabled) { throw 'IVR requires an exact published voice workflow.' }
if ($EnableVoicemail -and !$EnableIVR) { throw 'Voicemail requires a pinned local IVR workflow.' }
if ($EnableCallback -and !$EnableIVR) { throw 'Queue callback requires a pinned local IVR workflow.' }
if ($EnableLocalMixedIVR -ne ($EnableVoicemail -and $EnableCallback)) {
    throw 'A combined route requires EnableLocalMixedIVR, EnableIVR, EnableVoicemail and EnableCallback together.'
}
if ($EnableLocalMixedIVR -and ($EnableLocalCallbackStation -or $ReplacementScope -or $transferEnabled)) {
    throw 'Use a dedicated local route without station offers, station replacement or transfer grants for a combined IVR.'
}
if ($EnableLocalMixedIVR -and !$hasMedia) {
    throw 'Enable Media or Browser Media so the combined IVR can route callers to an answering agent.'
}
if ($EnableLocalCallbackStation -and (!$EnableCallback -or !$EnableBrowserMedia)) {
    throw 'Local Station offers require callback IVR and Browser media on the same route.'
}
if ($transferEnabled -and (!$TransferAgentId -or !$TransferQueueId -or !$hasMedia -or $TransferQueueId -eq $QueueId)) {
    throw 'Cold transfer requires media, a source Agent and a distinct target queue.'
}

function Invoke-V2Kube {
    & $kubectl --kubeconfig $config --context $context --request-timeout=45s @args
    if ($LASTEXITCODE -ne 0) { throw 'The V2 Kubernetes command failed.' }
}

function Invoke-V2VoiceSql([string] $Sql) {
    $Sql | & $kubectl --kubeconfig $config --context $context -n $namespace --request-timeout=10s `
        exec -i postgres-0 '--' env 'PGOPTIONS=-c jit=off -c join_collapse_limit=1 -c from_collapse_limit=1 -c work_mem=256kB' psql -XqAt -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1
    if ($LASTEXITCODE -ne 0) { throw 'The V2 voice binding operation failed.' }
}

if (!(Test-Path -LiteralPath $config) -or (Invoke-V2Kube config current-context) -ne $context -or
    (Invoke-V2Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472' -or
    (Invoke-V2Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'The dedicated V2 Kubernetes endpoint could not be verified.'
}
foreach ($resource in @('deployment/voice-switch', 'service/voice-ingress', 'secret/voice-ingress-client')) {
    if ((Invoke-V2Kube -n $namespace get $resource -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
        throw "The $resource does not belong to V2."
    }
}
$postgres = Invoke-V2Kube -n $namespace get statefulset postgres -o json | ConvertFrom-Json
$postgresPod = Invoke-V2Kube -n $namespace get pod postgres-0 -o json | ConvertFrom-Json
$postgresOwner = @($postgresPod.metadata.ownerReferences | Where-Object {
    $_.controller -and $_.kind -eq 'StatefulSet' -and $_.uid -eq $postgres.metadata.uid
})
if ($postgres.metadata.namespace -ne $namespace -or $postgres.spec.serviceName -ne 'postgres' -or
    $postgres.spec.template.metadata.labels.'app.kubernetes.io/component' -ne 'foundation-data' -or
    $postgresPod.metadata.labels.'app.kubernetes.io/name' -ne 'postgres' -or $postgresOwner.Count -ne 1) {
    throw 'The PostgreSQL pod does not match the V2 foundation.'
}
$currentJson = Invoke-V2Kube -n $namespace get configmap voice-route-config --ignore-not-found -o json
$current = if ($currentJson) { $currentJson | ConvertFrom-Json } else { $null }
if ($current -and $current.metadata.labels.'projectpoutine.version' -ne 'v2') {
    throw 'The existing voice route configuration does not belong to V2.'
}
$ip = Invoke-V2Kube -n $namespace get service voice-ingress -o 'jsonpath={.spec.clusterIP}'
$address = $null
if (![Net.IPAddress]::TryParse($ip, [ref] $address) -or
    $address.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or [Net.IPAddress]::IsLoopback($address)) {
    throw 'The V2 voice receiver has no valid ClusterIP.'
}
if ($RetireThirdScopePredecessor -and $RetireReplacementPredecessor) {
    throw 'Choose one protected predecessor route.'
}
$retireScope = if ($RetireThirdScopePredecessor) { '332dec13bf' } else { $RetireReplacementPredecessor }
if ($Preview333ManualRetirement -and $retireScope -cne '333dec1602') { throw 'The retirement preview applies only to the commissioned manual retry.' }
if ($retireScope -ceq '333dec1602' -and $postgresPod.metadata.uid -cne '36740ce8-b923-4849-82e0-903180fd8c94') {
    throw 'The exact manual predecessor retirement PostgreSQL Pod changed.'
}
$manualRetry = !$Disable -and $ReplacementScope -ceq '333dec1602'
$manualNext = !$Disable -and $ReplacementScope -ceq '333dec1603'
$manual333 = !$Disable -and $ReplacementScope -cin @('333dec1601','333dec1602','333dec1603')
$platformRetry = !$Disable -and $ReplacementScope -ceq '333dec1605'
$platformPreflight = !$Disable -and $ReplacementScope -cin @('333dec1604','333dec1605')
$eleventh = !$Disable -and $ReplacementScope -ceq '333dec1611'
$tenth = $eleventh -or (!$Disable -and $ReplacementScope -ceq '333dec1610')
$ninth = $tenth -or (!$Disable -and $ReplacementScope -ceq '333dec1609')
$retry08 = $ninth -or (!$Disable -and $ReplacementScope -ceq '333dec1608')
$successor = $retry08 -or (!$Disable -and $ReplacementScope -ceq '333dec1607')
$noAnswer = $successor -or (!$Disable -and $ReplacementScope -ceq '333dec1606')
$guarded333Route = $platformPreflight -or $noAnswer
$preflight = if ($platformPreflight) { Get-Callback333PlatformPreflightIdentity $ReplacementScope }
    elseif ($eleventh) { Get-Callback333EleventhIdentity } elseif ($tenth) { Get-Callback333TenthIdentity } elseif ($ninth) { Get-Callback333NinthIdentity } elseif ($retry08) { Get-Callback333RetryIdentity } elseif ($successor) { Get-Callback333SuccessorIdentity }
    elseif ($noAnswer) { Get-Callback333NoAnswerIdentity }
$guardedPredecessor = if ($eleventh) { Get-Callback333TenthIdentity } elseif ($tenth) { Get-Callback333NinthIdentity } elseif ($ninth) { Get-Callback333RetryIdentity } elseif ($retry08) { Get-Callback333SuccessorIdentity } elseif ($successor) { Get-Callback333NoAnswerIdentity } elseif ($noAnswer) { Get-Callback333PlatformPreflightIdentity '333dec1605' }
$guardedVoiceImage = if ($noAnswer) { $guardedPredecessor.voice } else { $preflight.predecessorVoiceImage }
$guardedSipUID = if ($successor) { $guardedPredecessor.sipConfigUID } elseif ($noAnswer) { $guardedPredecessor.restoredSipUID } else { $preflight.predecessorSipUID }
$preflightBinding = if ($noAnswer) { $preflight.binding }
    elseif ($platformRetry) { '53f972eb-8f8d-4c13-b24a-7b37676b93d2' } else { '1b4eee28-0d0d-4ea7-ad15-1e3462f3de46' }
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
$nextIdentity = if ($manualNext) { Get-Callback333ManualNextIdentity }
$manualTenant = if ($manualNext) { $nextIdentity.tenant } elseif ($manualRetry) { '1248ef6c-2b59-4a36-b496-772549d4ac45' } else { '4a2495a6-a6a1-4d3d-9015-582e245dfd47' }
$manualQueue = if ($manualNext) { $nextIdentity.queue } elseif ($manualRetry) { '2657b2fa-2ca7-47d3-89a5-8284f88a9b9b' } else { '77b1273a-89be-4ecc-91a3-1bc90167a058' }
$manualWorkflow = if ($manualNext) { $nextIdentity.workflow } elseif ($manualRetry) { '01c5a95a-493f-45a2-b782-a1dd70183273' } else { '7a5775ff-b22c-41ab-a16d-3d4fa86eecee' }
if ($Preview333Manual -and !$manual333) { throw 'The preview applies only to the commissioned 3.33 manual route.' }
if ($Preview333PlatformPreflight -and !$platformPreflight) { throw 'The platform preflight preview requires a commissioned exact route.' }
if (($Preview333NoAnswer -and !$noAnswer) -or ([bool]$PredecessorEvidencePath -ne ($noAnswer -and !$successor))) {
    throw 'The exact 06 no-answer route requires its completed 05 predecessor evidence.'
}
if ($guarded333Route -and ($TenantId -cne $preflight.tenant -or $QueueId -cne $preflight.queue -or $WorkflowId -cne $preflight.workflow -or
    $WorkflowRevision -ne $preflight.workflowRevision -or $preflight.binding -cne $preflightBinding -or
    !$EnableBrowserMedia -or !$EnableIVR -or !$EnableCallback -or !$EnableLocalCallbackStation -or
    $EnableMedia -or $EnableHold -or $EnableVoicemail -or $transferEnabled -or $current.data.generation -or
    $postgresPod.metadata.uid -cne $preflight.postgresPod -or
    @($preflight.bootstrapVoiceUID,$preflight.platformPod,$preflight.launcherUID,$preflight.launcherCredentialUID,$preflight.launcherTrustUID |
        Where-Object { $_ -cnotmatch $uuid }).Count)) {
    throw 'The exact idle Platform bootstrap, workflow and route boundary could not be verified.'
}
if ($manual333 -and ($TenantId -cne $manualTenant -or $QueueId -cne $manualQueue -or $WorkflowId -cne $manualWorkflow -or
    $WorkflowRevision -ne 1 -or !$EnableBrowserMedia -or !$EnableIVR -or !$EnableCallback -or !$EnableLocalCallbackStation -or
    $EnableMedia -or $EnableHold -or $EnableVoicemail -or $transferEnabled -or $current.data.generation -or
    $postgresPod.metadata.uid -cne '36740ce8-b923-4849-82e0-903180fd8c94')) {
    throw 'The commissioned 3.33 manual route requires the exact fresh workflow, idle switch and original DB target.'
}
$transition = Get-CallbackStationReplacementTransition $(if ($Disable) { $retireScope } else { $ReplacementScope })
$failed04Proof = if ($platformRetry) { & (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -FailedReadyPreflight -ProofOnly }
$completed05Proof = if ($eleventh) { Get-Callback333EleventhProof } elseif ($tenth) { Get-Callback333TenthProof } elseif ($ninth) { Get-Callback333NinthProof } elseif ($retry08) { Get-Callback333RetryProof } elseif ($successor) { Get-Callback333SuccessorProof } elseif ($noAnswer) { Get-Callback333NoAnswerPredecessorProof $PredecessorEvidencePath }
if ($platformRetry -and ($failed04Proof -isnot [string] -or !$failed04Proof.StartsWith('SELECT count(*)=1',[StringComparison]::Ordinal))) {
    throw 'The exact failed 04 predecessor proof is unavailable for the 05 retry.'
}
if ($retireScope -and !$transition) { throw 'The exact replacement route transition is unavailable.' }
if ($manualNext -or $guarded333Route) {
    $login = Invoke-V2Kube -n $namespace get secret "callback332-acceptance-login-$ReplacementScope" -o `
        'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-replacement}|{.metadata.deletionTimestamp}'
    if ($login -cne "$($transition.acceptanceSecretUID)|true|$ReplacementScope|") {
        throw 'The exact commissioned synthetic login identity changed.'
    }
}
if ($transition) {
    $configured = [string]$current.data.generation
    if (($retireScope -and $configured -and $configured -cne $transition.binding) -or
        (!$Disable -and (!$EnableLocalCallbackStation -or $TenantId -cin $transition.retiredTenants))) {
        throw 'The protected replacement route has an unrelated binding or tenant.'
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13fb') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.fifteenthTenant -or $QueueId -cne $identity.fifteenthQueue) {
            throw 'The fifteenth replacement route requires the commissioned tenant and queue.'
        }
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13fc') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.sixteenthTenant -or $QueueId -cne $identity.sixteenthQueue) {
            throw 'The sixteenth replacement route requires the commissioned tenant and queue.'
        }
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13fd') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.seventeenthTenant -or $QueueId -cne $identity.seventeenthQueue) {
            throw 'The seventeenth replacement route requires the commissioned tenant and queue.'
        }
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13fe') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.eighteenthTenant -or $QueueId -cne $identity.eighteenthQueue) {
            throw 'The eighteenth replacement route requires the commissioned tenant and queue.'
        }
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13ff') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.nineteenthTenant -or $QueueId -cne $identity.nineteenthQueue) {
            throw 'The nineteenth replacement route requires the commissioned tenant and queue.'
        }
    }
    Assert-CallbackStationThirdRouteConfig $current $ip $configured
    if (!$Disable -and $configured -and (Invoke-V2VoiceSql @"
BEGIN READ ONLY;
SELECT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled AND NOT drained
    AND (generation,tenant_id,queue_id)=('$configured','$TenantId','$QueueId'));
ROLLBACK;
"@) -cne 't') { throw 'The replacement route configuration belongs to another binding.' }
}
function Set-ThirdRouteConfig($Data,[switch] $DryRun) {
    $ops = @(New-CallbackStationThirdRouteCAS $current $Data)
    $patchFile = [IO.Path]::GetTempFileName()
    try {
        [IO.File]::WriteAllText($patchFile,(ConvertTo-Json -InputObject $ops -Depth 12 -Compress))
        $mode = @()
        if ($DryRun) { $mode += '--dry-run=server' }
        Invoke-V2Kube -n $namespace patch configmap voice-route-config --type=json --patch-file $patchFile @mode | Out-Null
    } finally { Remove-Item -LiteralPath $patchFile }
}
$switchStatus = $null
for ($attempt = 0; $attempt -lt 3; $attempt++) {
    $switchStatus = & $kubectl --kubeconfig $config --context $context -n $namespace --request-timeout=10s `
        exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    if ($LASTEXITCODE -eq 0) { break }
    if ($attempt -lt 2) { Start-Sleep -Milliseconds 350 }
}
if ($LASTEXITCODE -ne 0) { throw 'The V2 switch channel count could not be read.' }
if (@($switchStatus | Where-Object { $_ -match '^\s*0 total\.\s*$' }).Count -ne 1) {
    throw 'Wait for the V2 test switch to become idle before changing its route.'
}

$generation = $null
if ($Disable) {
    if ($retireScope) {
        if ($configured) { Set-ThirdRouteConfig @{ingressAddress=$ip} -DryRun }
        Invoke-V2VoiceSql (Get-CallbackStationThirdRouteDisableSQL $retireScope -Preview:$Preview333ManualRetirement) | Out-Null
        if ($Preview333ManualRetirement) { Write-Output 'Verified the exact 01 predecessor route and immutable history for retirement.'; return }
    } else {
        Invoke-V2VoiceSql @'
BEGIN;
SELECT pg_advisory_xact_lock(7468827104);
SELECT pg_advisory_xact_lock(hashtextextended(tenant_id::text,963634)) FROM v2_voice.bindings WHERE enabled;
UPDATE v2_voice.bindings SET enabled=false, disabled_at=clock_timestamp() WHERE enabled;
COMMIT;
'@ | Out-Null
    }
    $until = [DateTime]::UtcNow.AddSeconds(25)
    do {
        $draining = if ($retireScope) {
            Invoke-V2VoiceSql "SELECT CASE WHEN EXISTS(SELECT FROM v2_voice.bindings WHERE generation='$($transition.binding)' AND NOT enabled AND drained) AND NOT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained) THEN 0 ELSE 1 END;"
        } else { Invoke-V2VoiceSql 'SELECT count(*) FROM v2_voice.bindings WHERE NOT enabled AND NOT drained;' }
        if ($draining -eq '0') { break }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $until)
    if ($draining -ne '0') { throw 'The V2 route is disabled and still draining. Retry after tenant platform recovery.' }
} else {
    $switch = Invoke-V2Kube -n $namespace get deployment/voice-switch -o json | ConvertFrom-Json
    $observer = @($switch.spec.template.spec.containers | Where-Object { $_.name -eq 'voice-observer' })
    $fixtureConfig = @($observer.env | Where-Object {
        $_.name -eq 'VOICE_BINDING_GENERATION' -and $_.valueFrom.configMapKeyRef.name -eq 'voice-route-config'
    })
    if ($fixtureConfig.Count -ne 1) { throw 'Install the V2 queue-admission switch and observer before enabling voice intake.' }
    if ($hasMedia -or $workflowEnabled -or $TenantDIDId) {
        $platform = Invoke-V2Kube -n $namespace get deployment/platform-tenant -o json | ConvertFrom-Json
        if ($switch.spec.template.metadata.annotations.'projectpoutine.voice-media' -ne 'v2' -or
            $platform.metadata.labels.'projectpoutine.version' -ne 'v2' -or
            $platform.spec.template.metadata.annotations.'projectpoutine.voice-media' -ne 'v2' -or
            $platform.status.observedGeneration -ne $platform.metadata.generation -or
            $platform.status.updatedReplicas -ne $platform.spec.replicas -or
            $platform.status.availableReplicas -ne $platform.spec.replicas -or
            $platform.status.replicas -ne $platform.spec.replicas) {
            throw 'Wait for the V2 Agent media platform and switch to roll out.'
        }
        if ($EnableBrowserMedia -and
            ($switch.spec.template.metadata.annotations.'projectpoutine.browser-media' -ne 'v1' -or
             $platform.spec.template.metadata.annotations.'projectpoutine.browser-media' -ne 'v1' -or
             (Invoke-V2Kube -n $namespace get secret voice-ingress-browser -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2')) {
            throw 'Wait for the V2 browser media platform and switch peer to roll out.'
        }
        if ($transferEnabled -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-transfer' -ne 'v1' -or
            $platform.spec.template.metadata.annotations.'projectpoutine.voice-transfer' -ne 'v1')) {
            throw 'Wait for the V2 cold transfer platform and observer to roll out.'
        }
        if ($transferEnabled -and $EnableBrowserMedia -and
            ($switch.spec.template.metadata.annotations.'projectpoutine.browser-transfer' -ne 'v1' -or
             $platform.spec.template.metadata.annotations.'projectpoutine.browser-transfer' -ne 'v1')) {
            throw 'Wait for the V2 browser-transfer platform and adapter to roll out.'
        }
        if ($EnableHold -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-hold' -ne 'v1' -or
            $platform.spec.template.metadata.annotations.'projectpoutine.voice-hold' -ne 'v1')) {
            throw 'Wait for the V2 Hold platform and observer to roll out.'
        }
    }
    if ($TenantDIDId -and ($platform.spec.template.metadata.annotations.'projectpoutine.tenant-inbound' -cne 'v1' -or
        $platform.spec.replicas -lt 1)) {
        throw 'Wait for the tenant inbound v1 platform to roll out before enabling DID intake.'
    }
    if ($workflowEnabled -and $platform.spec.template.metadata.annotations.'projectpoutine.voice-workflow' -ne 'v1') {
        throw 'Wait for the V2 pinned voice workflow platform to roll out.'
    }
    if ($EnableIVR -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-ivr' -ne 'v1' -or
        $platform.spec.template.metadata.annotations.'projectpoutine.voice-ivr' -ne 'v1')) {
        throw 'Wait for the V2 IVR platform and observer to roll out.'
    }
    if ($EnableVoicemail -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-voicemail' -ne 'v1' -or
        $platform.spec.template.metadata.annotations.'projectpoutine.voice-voicemail' -ne 'v1')) {
        throw 'Wait for the V2 voicemail capture and private archive to roll out.'
    }
    if ($EnableCallback -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-callback' -ne 'v1' -or
        $platform.spec.template.metadata.annotations.'projectpoutine.voice-callback' -ne 'v1')) {
        throw 'Wait for the V2 callback workflow platform and observer to roll out.'
    }
    if ($EnableLocalMixedIVR) {
        . (Join-Path $PSScriptRoot 'LocalMixedIVR.ps1')
        Assert-LocalMixedIVRPlatform $platform $TenantId
        Write-Warning 'Disposable tenant only. Confirmed callbacks consume test queue capacity without dialing or agent delivery.'
    }
    if ($EnableLocalCallbackStation) {
        $profile = @{
            V2_CALLBACK_ENROLLMENT_PROFILE='installed-local'; V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS='true'
            V2_CALLBACK_ENROLLMENT_TENANT=$TenantId.ToLowerInvariant(); V2_CALLBACK_BROWSER_BINDING_PROFILE='installed-local'
            V2_CALLBACK_BROWSER_ACTIVATION_PROFILE='installed-local'; V2_CALLBACK_STATION_ACTIVATION_PROFILE='installed-local'
        }
        $platformContainer = @($platform.spec.template.spec.containers | Where-Object name -CEQ 'platform')
        if ($platformContainer.Count -ne 1 -or $platformContainer[0].envFrom) { throw 'Expected one local Station Platform container.' }
        foreach ($name in $profile.Keys) {
            $settings = @($platformContainer[0].env | Where-Object name -CEQ $name)
            if ($settings.Count -ne 1 -or $settings[0].valueFrom -or $settings[0].value -cne $profile[$name]) {
                throw "Local Station requires the installed callback profile for the exact tenant at $name."
            }
        }
        if ([string]$platform.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne [string]$ReplacementScope) {
            throw 'Voice route does not match the verified V2 replacement scope.'
        }
        $launcherArgs = if ($ReplacementScope) { @{ReplacementScope=$ReplacementScope;TenantId=$TenantId.ToLowerInvariant()} } else { @{} }
        $manualTrust = if ($guarded333Route) { $preflight } elseif ($manualNext) {
            if (@($nextIdentity.launcherUID,$nextIdentity.launcherCredentialUID,$nextIdentity.launcherTrustUID |
                Where-Object { $_ -cnotmatch '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z' }).Count) {
                throw 'The commissioned 03 launcher and both trust identities are required.'
            }
            $nextIdentity
        } elseif ($manualRetry) {
            $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).manual333Retry
            if ($identity.scope -cne $ReplacementScope -or $identity.tenant -cne $TenantId -or $identity.queue -cne $QueueId -or
                $identity.workflow -cne $WorkflowId -or $identity.workflowRevision -ne $WorkflowRevision -or
                $identity.loginSecretUID -cne '17ac5e8c-4a53-4545-bb16-03875e52ca6f' -or
                @($identity.launcherUID,$identity.launcherCredentialUID,$identity.launcherTrustUID |
                    Where-Object { $_ -cnotmatch '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z' }).Count) {
                throw 'The manual retry requires its exact commissioned launcher and trust UIDs.'
            }
            $identity
        } elseif ($manual333) {
            [pscustomobject]@{launcherUID='9173191b-f2ca-4adb-82b4-007fefee9f09';
                launcherCredentialUID='e35e09ca-edd3-48c9-8474-fbf106a1a808';launcherTrustUID='810b856f-e61f-407a-b1b3-549ab695ad14'}
        }
        if ($manual333 -or $guarded333Route) { $launcherArgs.ExpectedLauncherUID = $manualTrust.launcherUID }
        $launcher = & (Join-Path $PSScriptRoot 'Install-CallbackStationLauncher.ps1') -Readback @launcherArgs
        if (($manual333 -or $guarded333Route) -and ($platformContainer[0].image -cne (Get-CallbackStationDiagnosticPlatformImage $ReplacementScope) -or
            @($platformContainer[0].env | Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER|PHYSICAL_DELIVERY_PROFILE)').Count -or
            $launcher.credentialSecretUID -cne $manualTrust.launcherCredentialUID -or
            $launcher.trustConfigMapUID -cne $manualTrust.launcherTrustUID)) {
            throw 'The exact fresh 3.33 bootstrap or launcher trust has changed.'
        }
        if ($guarded333Route) {
            $platformPods = @((Invoke-V2Kube -n $namespace get pods -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items |
                Where-Object { !$_.metadata.deletionTimestamp })
            $voicePods = @((Invoke-V2Kube -n $namespace get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items |
                Where-Object { !$_.metadata.deletionTimestamp })
            $publishedBootstrap = @{
                V2_CALLBACK_ENROLLMENT_GENERATION=$preflight.generation
                V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME=$preflight.runtime
            }
            if ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or
                $switch.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or $platformPods.Count -ne 1 -or $voicePods.Count -ne 1 -or
                $platformPods[0].metadata.uid -cne $preflight.platformPod -or $voicePods[0].metadata.uid -cne $preflight.bootstrapVoiceUID -or
                $platformPods[0].status.containerStatuses[0].imageID -cne $preflight.platform -or !$platformPods[0].status.containerStatuses[0].ready -or
                $platformPods[0].metadata.annotations.'projectpoutine.station-replacement' -cne $ReplacementScope -or
                $voicePods[0].spec.nodeName -cne "$context-server-0" -or $switch.status.observedGeneration -ne $switch.metadata.generation -or
                $switch.status.readyReplicas -ne 1 -or $voicePods[0].status.containerStatuses[0].imageID -cne $guardedVoiceImage -or
                !$voicePods[0].status.containerStatuses[0].ready) {
                throw 'The original installed Voice or Platform bootstrap workload changed before 04 route opening.'
            }
            foreach ($key in $publishedBootstrap.Keys) {
                foreach ($container in @($platformContainer[0],$platformPods[0].spec.containers[0])) {
                    $entry = @($container.env | Where-Object name -CEQ $key)
                    if ($entry.Count -ne 1 -or $entry[0].valueFrom -or $entry[0].value -cne $publishedBootstrap[$key]) {
                        throw "The 04 Platform bootstrap has a different commissioned identity at $key."
                    }
                }
            }
            if ((Invoke-V2Kube -n $namespace exec $voicePods[0].metadata.name -c voice-switch '--' /bin/cat /voice-runtime/station-qa-runtime) -cne
                $preflight.runtime) { throw 'The 04 mounted native generation does not match the Platform bootstrap.' }
            $sipArgs = if ($noAnswer) { @{RolloutScope=$guardedPredecessor.rollout;GuardedPredecessor=$true;ReplacementScope=$ReplacementScope} }
                elseif ($platformRetry) { @{RolloutScope='54feb01873';GuardedPredecessor=$true} }
                else { @{RolloutScope='c76116beaf'} }
            $guardedSip = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') `
                -VoicePodUID $preflight.bootstrapVoiceUID @sipArgs | ConvertFrom-Json
            if ($guardedSip.voicePod -cne $preflight.bootstrapVoiceUID -or $guardedSip.configUID -cne $guardedSipUID -or
                $guardedSip.sha256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -or $guardedSip.kind) {
                throw 'The route must open on the exact healthy guarded SIP predecessor before fault rekey.'
            }
            if ($noAnswer) {
                $voicePod = $voicePods[0]
                $ringing = @($voicePod.spec.containers | Where-Object {
                    @($_.env | Where-Object { $_.name -ceq 'V2_CALLBACK_STATION_PHYSICAL_RINGING' -and $_.value -ceq '1' }).Count -eq 1
                } | Select-Object -ExpandProperty name | Sort-Object)
                $expectedRinging = if ($successor) {
                    'station-no-answer-apply|station-no-answer-recipient|station-no-answer-station|station-physical-admission'
                } else { '' }
                $owners = @($voicePod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
                if ($preflight.bootstrapVoiceUID -cne $preflight.preparedVoicePod -or $guardedSip.core -cne $preflight.preparedCore -or
                    $owners.Count -ne 1 -or $owners[0].uid -cne $preflight.preparedVoiceReplicaSet -or
                    (!$successor -and $preflight.nativeSecret -cne 'callback-station-native-d62fd12feaba') -or $preflight.nativeSecretUID -cnotmatch $uuid -or
                    @($voicePod.spec.volumes | Where-Object { $_.name -ceq 'callback-station-native' -and
                        $_.secret.secretName -ceq $preflight.nativeSecret }).Count -ne 1 -or
                    (Invoke-V2Kube -n $namespace get secret $preflight.nativeSecret -o 'jsonpath={.metadata.uid}|{.immutable}') -cne "$($preflight.nativeSecretUID)|true" -or
                    ($ringing -join '|') -cne $expectedRinging -or
                    @($voicePod.spec.containers.env | Where-Object name -CMatch '^V2_CALLBACK_STATION_(PREFLIGHT_FAULT|PHYSICAL_RINGING)').Count -ne $ringing.Count -or
                    $platformContainer[0].envFrom -or $platformPods[0].spec.containers[0].envFrom -or
                    (Invoke-V2Kube -n $namespace exec $voicePod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -cnotcontains '0 total.') {
                    throw 'The 06 route requires the exact dark Voice runtime, sealed Platform exposure and zero native channels.'
                }
            }
        }
    }
    if ($manual333 -or $guarded333Route) {
        $histories = @($transition.historyFiles | ForEach-Object { [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)) }) -join "`n"
        $historyCount = $transition.historyFiles.Count
        if ($platformRetry) { $histories += "`n$failed04Proof;"; $historyCount++ }
        if ($noAnswer) { $histories += "`n$completed05Proof;"; $historyCount++ }
        $verified = Invoke-V2VoiceSql "BEGIN READ ONLY; SET LOCAL jit=off; SET LOCAL join_collapse_limit=1;`n$histories`nROLLBACK;"
        if (($verified -join '|') -cne ((@('t') * $historyCount) -join '|')) {
            throw 'The exact predecessor history or local Voice idle state changed.'
        }
        $roles = Invoke-V2VoiceSql @'
SELECT count(*)=2 AND bool_and(rolname IN ('v2_callback_enrollment_executor_local','v2_callback_browser_link_control'))
FROM pg_authid WHERE rolname LIKE 'v2_callback_%' AND rolcanlogin
AND rolname NOT IN ('v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime');
'@
        if ($roles -cne 't') { throw 'The route requires only the exact bootstrap identities open.' }
        Invoke-V2Kube -n $namespace exec deployment/callback-deferral -c worker '--' /callbackdeferral --check | Out-Null
        if ($Preview333Manual) { Write-Output 'Verified the fresh commissioned 3.33 manual route and sealed producer roles.'; return }
    }
    foreach ($component in @('history-relay', 'history-projector')) {
        $history = Invoke-V2Kube -n $namespace get "deployment/$component" -o json | ConvertFrom-Json
        $supported = if ($EnableCallback) { @('v5') } elseif ($transferEnabled) { @('v4','v5') }
            elseif ($hasMedia) { @('v3','v4','v5') } else { @('v1','v2','v3','v4','v5') }
        if ($history.metadata.labels.'projectpoutine.version' -ne 'v2' -or
            $history.spec.template.metadata.annotations.'projectpoutine.voice-events' -notin $supported -or
            $history.status.observedGeneration -ne $history.metadata.generation -or
            $history.status.updatedReplicas -ne $history.spec.replicas -or
            $history.status.availableReplicas -ne $history.spec.replicas -or
            $history.status.replicas -ne $history.spec.replicas) {
            throw "Wait for the compatible V2 $component to roll out before enabling voice intake."
        }
    }
    $routeSql = @'
BEGIN;
SELECT pg_advisory_xact_lock(7468827104);
SELECT pg_advisory_xact_lock(hashtextextended('V2_TENANT_ID'::uuid::text,963634)) WHERE V2_LOCAL_STATION OR V2_XFER_AGENT IS NOT NULL;
DO $route$
BEGIN
    IF V2_LOCAL_STATION THEN
      -- Parse optional station catalog checks only when commissioned.
      IF (
        current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
        OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
        OR to_regprocedure('v2_voice.stage_local_callback_station_operator_plan(jsonb)') IS NULL
        OR NOT V2_BROWSER_ENABLED OR NOT V2_CB_ENABLED OR NOT V2_IVR_ENABLED
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE tenant_id='V2_TENANT_ID'::uuid)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs WHERE tenant_id='V2_TENANT_ID'::uuid
                   AND (epoch<>0 OR control_role_oid<>'v2_callback_browser_link_control'::regrole::oid))) THEN
        RAISE EXCEPTION 'Local Station requires its original unclaimed tenant and installed operator catalog';
      END IF;
    END IF;
    -- TENANT_INBOUND_BEFORE
    IF EXISTS (SELECT FROM v2_voice.bindings WHERE NOT enabled AND NOT drained) THEN
        RAISE EXCEPTION 'The previous local voice route is still draining';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.bindings b LEFT JOIN v2_voice.workflow_bindings p ON p.binding=b.generation
        WHERE b.enabled AND (to_jsonb(b)->>'tenant_did_id' IS NOT NULL
            OR b.tenant_id <> 'V2_TENANT_ID'::uuid OR b.queue_id <> 'V2_QUEUE_ID'::uuid
            OR b.media_enabled <> V2_MEDIA_ENABLED OR b.browser_enabled <> V2_BROWSER_ENABLED OR b.hold_enabled <> V2_HOLD_ENABLED
            OR b.local_callback_offers <> V2_LOCAL_STATION OR b.local_callback_reservations <> V2_LOCAL_STATION
            OR coalesce((to_jsonb(b)->>'local_mixed_ivr')::boolean,false) <> V2_MIXED
            OR coalesce((to_jsonb(p)->>'local_mixed_ivr')::boolean,false) <> V2_MIXED
            OR b.transfer_agent_id IS DISTINCT FROM V2_XFER_AGENT OR b.transfer_queue_id IS DISTINCT FROM V2_XFER_QUEUE
            OR p.workflow_id IS DISTINCT FROM V2_WORKFLOW_ID OR p.revision IS DISTINCT FROM V2_WORKFLOW_REVISION
            OR coalesce(p.effects_enabled,false) <> V2_IVR_ENABLED OR coalesce(p.voicemail_enabled,false) <> V2_VM_ENABLED
            OR coalesce(p.callback_enabled,false) <> V2_CB_ENABLED)) THEN
        RAISE EXCEPTION 'Disable and drain the active voice route before rebinding';
    END IF;
    IF V2_XFER_AGENT IS NOT NULL AND (NOT EXISTS (SELECT FROM v2_routing.queue_members qm
        JOIN v2_identity.users u ON u.tenant_id=qm.tenant_id AND u.id=qm.agent_id
        WHERE qm.tenant_id='V2_TENANT_ID'::uuid AND qm.queue_id='V2_QUEUE_ID'::uuid AND qm.agent_id=V2_XFER_AGENT
          AND u.active AND u.role='agent') OR NOT EXISTS (SELECT FROM v2_routing.queues q
        WHERE q.tenant_id='V2_TENANT_ID'::uuid AND q.id=V2_XFER_QUEUE)) THEN
        RAISE EXCEPTION 'The transfer grant requires an active source member and a target in the same tenant';
    END IF;
    INSERT INTO v2_voice.bindings (generation,tenant_id,queue_id,enabled,media_enabled,browser_enabled,hold_enabled,transfer_agent_id,
        transfer_queue_id,local_callback_offers,local_callback_reservations /*MIXED_COLUMN*/)
        SELECT gen_random_uuid(),'V2_TENANT_ID'::uuid,'V2_QUEUE_ID'::uuid,true,V2_MEDIA_ENABLED,V2_BROWSER_ENABLED,V2_HOLD_ENABLED,
               V2_XFER_AGENT,V2_XFER_QUEUE,V2_LOCAL_STATION,V2_LOCAL_STATION /*MIXED_VALUE*/
        WHERE NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled);
    IF V2_WORKFLOW_ID IS NOT NULL THEN
        INSERT INTO v2_voice.workflow_bindings (tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,voicemail_enabled,callback_enabled /*MIXED_COLUMN*/)
        SELECT b.tenant_id,b.generation,b.queue_id,r.workflow_id,r.number,r.digest,r.snapshot,V2_IVR_ENABLED,V2_VM_ENABLED,V2_CB_ENABLED /*MIXED_VALUE*/
        FROM v2_voice.bindings b
        JOIN v2_workflow.workflows w ON w.tenant_id=b.tenant_id AND w.id=V2_WORKFLOW_ID
        JOIN v2_workflow.publications p ON p.tenant_id=w.tenant_id AND p.workflow_id=w.id AND p.number=V2_WORKFLOW_REVISION
        JOIN v2_workflow.revisions r ON r.tenant_id=p.tenant_id AND r.workflow_id=p.workflow_id AND r.number=p.number
        WHERE b.enabled AND w.channel='voice' AND w.role='standard'
          AND (NOT V2_MIXED OR (w.active=r.number AND encode(sha256(r.snapshot),'hex')=r.digest
            AND EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
              WHERE n->>'kind'='voicemail')))
          AND NOT EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
            WHERE n->>'kind' IN ('enqueue','voicemail','callback') AND n->'config'->>'queueId' IS DISTINCT FROM b.queue_id::text)
          AND (V2_IVR_ENABLED OR NOT EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
            WHERE n->>'kind' IN ('audio','menu','musicOnHold','voicemail','callback')))
          AND (V2_VM_ENABLED OR NOT EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
            WHERE n->>'kind'='voicemail'))
          AND (V2_CB_ENABLED = EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
            WHERE n->>'kind'='callback'))
        ON CONFLICT (binding) DO NOTHING;
        IF NOT EXISTS (SELECT FROM v2_voice.bindings b JOIN v2_voice.workflow_bindings p ON p.binding=b.generation
            WHERE b.enabled AND p.workflow_id=V2_WORKFLOW_ID AND p.revision=V2_WORKFLOW_REVISION) THEN
            RAISE EXCEPTION 'Use a published standard voice workflow matching this tenant, authorized queue and enabled voice effects';
        END IF;
    END IF;
    -- TENANT_INBOUND_AFTER
    IF V2_LOCAL_STATION THEN
        INSERT INTO v2_voice.callback_browser_link_epochs (tenant_id,epoch)
        VALUES ('V2_TENANT_ID'::uuid,0) ON CONFLICT (tenant_id) DO NOTHING;
        IF NOT EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs WHERE tenant_id='V2_TENANT_ID'::uuid
                       AND epoch=0 AND control_role_oid='v2_callback_browser_link_control'::regrole::oid) THEN
            RAISE EXCEPTION 'Local Station route did not retain its original Browser control epoch';
        END IF;
    END IF;
END
$route$;
SELECT generation FROM v2_voice.bindings WHERE enabled;
COMMIT;
'@
    if ($manualNext) {
        $recoveredProof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333RecoveredPhysicalPair.sql')).Trim().TrimEnd(';')
        $routeSql = $routeSql.Replace("`r`n","`n").Replace('BEGIN;' , "BEGIN;`nSET LOCAL lock_timeout='500ms';").
            Replace('DO $route$', "SELECT pg_advisory_xact_lock(hashtextextended('$($transition.tenant)'::uuid::text,963634));`nDO `$route`$").
            Replace('BEGIN' + "`n    IF V2_LOCAL_STATION", "BEGIN`n    IF NOT ($recoveredProof) THEN RAISE EXCEPTION 'Recovered 02 route proof changed'; END IF;`n    IF V2_LOCAL_STATION")
        if ($routeSql -cnotmatch 'Recovered 02 route proof changed') { throw 'The exact recovered 02 transaction guard was not rendered.' }
    }
    if ($guarded333Route) {
        $priorProof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333CompletedManual.sql')).Trim().TrimEnd(';')
        if ($platformRetry) { $priorProof = "SELECT ($priorProof) AND ($failed04Proof)" }
        if ($noAnswer) { $priorProof = "SELECT ($priorProof) AND ($completed05Proof)" }
        $workflowDigest = if ($noAnswer) { $preflight.workflowDigest }
            elseif ($platformRetry) { 'c326d032337d73ef37d0911a60fe1ef46c1144732ecae5ac0ba0bd6911101b6e' }
            else { '802a5455b35a2b6f46a18f8fa1dbda30e685ddc03b3a8d0d2034f5f40fb35c34' }
        $noAnswerSeal = if ($noAnswer) { @'
       OR (SELECT count(*) FROM pg_authid r WHERE r.rolname IN ('v2_callback_no_answer_station_report',
            'v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply') AND NOT r.rolcanlogin AND r.rolpassword IS NULL
            AND NOT EXISTS (SELECT FROM pg_stat_activity s WHERE s.usesysid=r.oid))<>3
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry WHERE enabled)
       OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry WHERE enabled)
'@ }
        $requiresFreshPreflight = @"
    IF NOT ($priorProof) OR NOT EXISTS (SELECT FROM v2_voice.bindings
         WHERE (tenant_id,queue_id,generation)=('$($transition.tenant)','$($transition.queue)','$($transition.binding)')
           AND NOT enabled AND drained AND disabled_at IS NOT NULL)
       OR EXISTS (SELECT FROM v2_voice.bindings WHERE generation<>'$preflightBinding' AND (enabled OR NOT drained))
       OR EXISTS (SELECT FROM v2_voice.bindings WHERE generation='$preflightBinding'
         AND ((tenant_id,queue_id) IS DISTINCT FROM (uuid '$TenantId',uuid '$QueueId') OR NOT enabled OR drained))
       OR EXISTS (SELECT FROM v2_voice.bindings WHERE tenant_id='$TenantId' AND generation<>'$preflightBinding')
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed' OR tenant_id='$TenantId')
       OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected') OR tenant_id='$TenantId')
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL OR tenant_id='$TenantId')
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled OR tenant_id='$TenantId')
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy WHERE tenant_id='$TenantId')
       OR (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_enrollment_executor_local','v2_callback_browser_link_control',
           'v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime') AND rolcanlogin)<>4
       OR EXISTS (SELECT FROM pg_authid WHERE rolname LIKE 'v2_callback_%' AND rolcanlogin AND rolname NOT IN
           ('v2_callback_enrollment_executor_local','v2_callback_browser_link_control',
            'v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime'))
$noAnswerSeal
       OR NOT EXISTS (SELECT FROM v2_workflow.publications p JOIN v2_workflow.revisions r
          ON (r.tenant_id,r.workflow_id,r.number)=(p.tenant_id,p.workflow_id,p.number)
          WHERE (r.tenant_id,r.workflow_id,r.number,r.digest)=('$TenantId','$WorkflowId',1,
          '$workflowDigest')) THEN
        RAISE EXCEPTION 'The exact platform preflight route, idle authority or immutable predecessor changed';
    END IF;
"@
        $routeSql = $routeSql.Replace("`r`n","`n").Replace('BEGIN;' , "BEGIN;`nSET LOCAL lock_timeout='500ms';`nSET LOCAL statement_timeout='6s';").
            Replace('DO $route$', "SELECT pg_advisory_xact_lock(hashtextextended('$($transition.tenant)'::uuid::text,963634));`nDO `$route`$").
            Replace('BEGIN' + "`n    IF V2_LOCAL_STATION", "BEGIN`n$requiresFreshPreflight`n    IF V2_LOCAL_STATION").
            Replace("SELECT gen_random_uuid(),'V2_TENANT_ID'", "SELECT '$preflightBinding'::uuid,'V2_TENANT_ID'")
        if ($routeSql -cnotmatch 'exact platform preflight route, idle authority' -or !$routeSql.Contains("SELECT '$preflightBinding'::uuid")) {
            throw 'The exact platform preflight route transaction guard was not rendered.'
        }
        Set-ThirdRouteConfig @{ingressAddress=$ip;generation=$preflightBinding;mediaEnabled='true';browserEnabled='true'} -DryRun
        if ($Preview333PlatformPreflight -or $Preview333NoAnswer) { $routeSql = $routeSql.Replace('COMMIT;','ROLLBACK;') }
    }
    $mediaSql = if ($hasMedia) { 'true' } else { 'false' }
    $browserSql = if ($EnableBrowserMedia) { 'true' } else { 'false' }
    $holdSql = if ($EnableHold) { 'true' } else { 'false' }
    $transferAgentSql = if ($transferEnabled) { "'$TransferAgentId'::uuid" } else { 'NULL::uuid' }
    $transferQueueSql = if ($transferEnabled) { "'$TransferQueueId'::uuid" } else { 'NULL::uuid' }
    $workflowIdSql = if ($workflowEnabled) { "'$WorkflowId'::uuid" } else { 'NULL::uuid' }
    $workflowRevisionSql = if ($workflowEnabled) { "${WorkflowRevision}::bigint" } else { 'NULL::bigint' }
    $ivrSql = if ($EnableIVR) { 'true' } else { 'false' }
    $voicemailSql = if ($EnableVoicemail) { 'true' } else { 'false' }
    $callbackSql = if ($EnableCallback) { 'true' } else { 'false' }
    # Omit the optional columns entirely for legacy, single-purpose deployments.
    if ($EnableLocalMixedIVR) {
        $routeSql = $routeSql.Replace('/*MIXED_COLUMN*/', ',local_mixed_ivr').Replace('/*MIXED_VALUE*/', ',true').Replace('V2_MIXED', 'true')
    } else {
        $routeSql = $routeSql.Replace('V2_MIXED', 'false')
    }
    $localStationSql = if ($EnableLocalCallbackStation) { 'true' } else { 'false' }
    if ($TenantDIDId) {
        # Bind only a fresh generation, atomically with the workflow snapshot. Existing
        # operator routes continue to work without the optional tenant setup schema.
        $before = @'
    PERFORM pg_advisory_xact_lock(hashtextextended('V2_TENANT_ID'::uuid::text,963634));
    PERFORM set_config('app.current_tenant','V2_TENANT_ID'::uuid::text,true);
    IF EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained) THEN
        RAISE EXCEPTION 'Disable and drain the previous generation before mapping a DID';
    END IF;
'@
        $after = @"
    UPDATE v2_voice.bindings SET tenant_did_id='$TenantDIDId'::uuid, tenant_setup_revision=$TenantSetupRevision
    WHERE enabled AND tenant_id='V2_TENANT_ID'::uuid AND queue_id='V2_QUEUE_ID'::uuid;
    IF NOT EXISTS (SELECT FROM v2_voice.bindings b
        CROSS JOIN LATERAL v2_voice.inbound_settings(b.tenant_id,b.generation) s
        WHERE b.enabled AND b.tenant_id='V2_TENANT_ID'::uuid AND b.tenant_did_id='$TenantDIDId'::uuid) THEN
        RAISE EXCEPTION 'Verify the current tenant setup revision, DID, queue, skills and active voice workflow';
    END IF;
"@
        if (!$routeSql.Contains('-- TENANT_INBOUND_BEFORE') -or !$routeSql.Contains('-- TENANT_INBOUND_AFTER')) {
            throw 'Tenant admission guards are missing from the voice route transaction.'
        }
        $routeSql = $routeSql.Replace('-- TENANT_INBOUND_BEFORE', $before).Replace('-- TENANT_INBOUND_AFTER', $after)
    }
    $generation = Invoke-V2VoiceSql ($routeSql.Replace('V2_TENANT_ID', $TenantId).Replace('V2_QUEUE_ID', $QueueId).
        Replace('V2_MEDIA_ENABLED', $mediaSql).Replace('V2_BROWSER_ENABLED', $browserSql).Replace('V2_HOLD_ENABLED', $holdSql).
        Replace('V2_XFER_AGENT', $transferAgentSql).Replace('V2_XFER_QUEUE', $transferQueueSql).
        Replace('V2_WORKFLOW_ID', $workflowIdSql).Replace('V2_WORKFLOW_REVISION', $workflowRevisionSql).Replace('V2_IVR_ENABLED', $ivrSql).
        Replace('V2_VM_ENABLED', $voicemailSql).Replace('V2_CB_ENABLED', $callbackSql).Replace('V2_LOCAL_STATION', $localStationSql)) |
        Where-Object { $_ -match '^[0-9a-f-]{36}$' }
    if (@($generation).Count -ne 1) { throw 'The voice route generation could not be resolved.' }
    if ($guarded333Route -and $generation -cne $preflightBinding) { throw 'The guarded route did not match the commissioned binding.' }
    if ($Preview333PlatformPreflight -or $Preview333NoAnswer) {
        Write-Output "Verified the exact $ReplacementScope guarded route, rolled-back SQL and server dry-run for $preflightBinding."
        return
    }
}

$mediaConfig = if ($generation -and $hasMedia) { 'true' } else { $null }
$browserConfig = if ($generation -and $EnableBrowserMedia) { 'true' } else { $null }
if ($current.data.generation -ne $generation -or $current.data.ingressAddress -ne $ip -or
    $current.data.mediaEnabled -ne $mediaConfig -or $current.data.browserEnabled -ne $browserConfig) {
    # Keep the private destination available so a disabled edge can drain older receipts.
    $data = @{ ingressAddress = $ip }
    if ($generation) { $data.generation = [string] $generation }
    if ($mediaConfig) { $data.mediaEnabled = $mediaConfig }
    if ($browserConfig) { $data.browserEnabled = $browserConfig }
    if ($transition) {
        Set-ThirdRouteConfig $data -DryRun
        Set-ThirdRouteConfig $data
    } else {
        @{
            apiVersion = 'v1'; kind = 'ConfigMap'; data = $data
            metadata = @{
                name = 'voice-route-config'; namespace = $namespace; labels = @{ 'projectpoutine.version' = 'v2' }
            }
        } | ConvertTo-Json -Compress -Depth 6 |
            & $kubectl --kubeconfig $config --context $context -n $namespace apply -f -
        if ($LASTEXITCODE -ne 0) { throw 'The V2 route config was not applied. Rerun the same operation to reconcile it.' }
    }
}
Invoke-V2Kube -n $namespace rollout restart deployment/voice-switch
Invoke-V2Kube -n $namespace rollout status deployment/voice-switch --timeout=40s
if ($guarded333Route) {
    $activeRoute = Invoke-V2Kube -n $namespace get configmap voice-route-config -o json | ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $activeRoute $ip $preflightBinding
    $activeVoice = @((Invoke-V2Kube -n $namespace get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items |
        Where-Object { !$_.metadata.deletionTimestamp })
    if ($activeVoice.Count -ne 1 -or $activeVoice[0].metadata.uid -ceq $preflight.bootstrapVoiceUID -or
        $activeVoice[0].status.containerStatuses[0].imageID -cne $guardedVoiceImage -or
        !$activeVoice[0].status.containerStatuses[0].ready -or
        (Invoke-V2Kube -n $namespace exec $activeVoice[0].metadata.name -c voice-switch '--' /bin/cat /voice-runtime/station-qa-runtime) -cne $preflight.runtime) {
        throw 'The configured route did not reconnect to its exact guarded Voice runtime.'
    }
    if ($noAnswer) {
        $guard = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') `
            -VoicePodUID $activeVoice[0].metadata.uid -RolloutScope $guardedPredecessor.rollout `
            -GuardedPredecessor -ReplacementScope $ReplacementScope -NewDeliveryReadback:$successor | ConvertFrom-Json
        if ($guard.kind -or $guard.configUID -cne $guardedSipUID -or $guard.voicePod -cne $activeVoice[0].metadata.uid) {
            throw 'The installed no-answer route lost its guarded SIP configuration.'
        }
    }
}
if ($generation) { Write-Output "V2 local voice route enabled. Generation $generation." }
else { Write-Output 'V2 local voice route disabled and drained.' }
