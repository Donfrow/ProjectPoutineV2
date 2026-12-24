[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateSet('Stage','Enroll','Arm','Reseal','Recover','RegistrationPreflight','SealExpiredTerminal','RecoverNoAnswerTrial')][string] $Action,
    [Parameter(Mandatory)][string] $PlanPath,
    [string] $LauncherCertificatePath,
    [string] $SignaturePath,
    [ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $PhysicalCompletionRequestId,
    [ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $PhysicalCallLaterRequestId,
    [ValidatePattern('\A(?-i:(?!0{64}\z)[a-f0-9]{64})\z')][string] $PhysicalTerminalDigest,
    [switch] $OpenWorkers,
    [switch] $PlatformPreflightFault,
    [switch] $PlatformPreflightReadyUnclaimed,
    [switch] $ApplyPlatformPreflightReadyUnclaimed,
    [ValidatePattern('\A(?-i:(?!0{64}\z)[a-f0-9]{64})\z')][string] $NoAnswerStationDigest,
    [ValidatePattern('\A(?-i:(?!0{64}\z)[a-f0-9]{64})\z')][string] $NoAnswerRecipientDigest,
    [switch] $DrainUnarmedRuntime,
    [switch] $DrainArmedUnusedRuntime,
    [switch] $DrainPublishedUnusedRuntime,
    [switch] $DrainReadyUnclaimedRuntime,
    [switch] $DrainAnsweredUnclaimedRuntime,
    [switch] $DrainClaimedRuntime,
    [switch] $PreviewClaimedRuntimeDrain,
    [switch] $PreviewNoAnswerRecovery,
    [switch] $ApplyExpiredSeal
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
. (Join-Path $PSScriptRoot 'Get-CallbackStationUnarmedDrainSQL.ps1')
. (Join-Path $PSScriptRoot 'Get-CallbackStationArmedUnusedDrainSQL.ps1')
. (Join-Path $PSScriptRoot 'Assert-CallbackStationPublishedUnusedInputs.ps1')
. (Join-Path $PSScriptRoot 'Invoke-CallbackStationClaimRecovery.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=15s')
$voiceImage = $stationStandbyVoiceImage
$actorImage = 'docker.io/projectpoutine-v2/voice@sha256:eb991593f926b46f7ac9d18975d4c259587dc94ce4b392a7ab83720bfe2ee626'
$platformImages = @(
    'docker.io/projectpoutine-v2/platform@sha256:a0b585ce0a29c2879fd6737b83af960b3006f4a84b194b8c37e173b69a97aaad',
    'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'
)
if ([bool]$LauncherCertificatePath -ne [bool]$SignaturePath) { throw 'Provide both public certificate and signature files or use the installed signer.' }
if ($OpenWorkers -and $Action -cne 'Arm') { throw 'OpenWorkers applies only to Arm.' }
if ($PlatformPreflightFault -and $Action -cne 'Reseal') { throw 'PlatformPreflightFault applies only to exact fault reseal.' }
$drainPresent = @($DrainUnarmedRuntime,$DrainArmedUnusedRuntime,$DrainPublishedUnusedRuntime,$DrainReadyUnclaimedRuntime,$DrainAnsweredUnclaimedRuntime,$DrainClaimedRuntime | Where-Object IsPresent).Count
if (($PlatformPreflightReadyUnclaimed -and ($Action -cne 'Recover' -or $drainPresent)) -or
    ($ApplyPlatformPreflightReadyUnclaimed -and !$PlatformPreflightReadyUnclaimed)) {
    throw 'Select the exact 04 Ready-unclaimed recovery before requesting its apply step.'
}
$drainArmed = $DrainArmedUnusedRuntime -or $DrainPublishedUnusedRuntime -or $DrainReadyUnclaimedRuntime -or $DrainAnsweredUnclaimedRuntime
if ($drainPresent -and $Action -cne 'Recover') { throw 'Runtime drain applies only to Recover.' }
if ($drainPresent -gt 1) { throw 'Select exactly one explicit runtime drain.' }
if ($PreviewClaimedRuntimeDrain -and !$DrainClaimedRuntime) { throw 'The read-only preview applies only to claimed-runtime recovery.' }
if ($ApplyExpiredSeal -and $Action -cne 'SealExpiredTerminal') { throw 'ApplyExpiredSeal requires exact expired terminal reseal.' }
if ($PreviewNoAnswerRecovery -and $Action -cne 'RecoverNoAnswerTrial') { throw 'The read-only preview requires exact 06 trial recovery.' }
$noAnswerReseal = [bool]$NoAnswerStationDigest -and [bool]$NoAnswerRecipientDigest
if (([bool]$NoAnswerStationDigest -ne [bool]$NoAnswerRecipientDigest) -or
    ($noAnswerReseal -and ($Action -cne 'Reseal' -or $NoAnswerStationDigest -ceq $NoAnswerRecipientDigest))) {
    throw '06 worker reseal requires two distinct exact no-answer receipt digests.'
}
$physicalRequest = $PhysicalCompletionRequestId -or $PhysicalCallLaterRequestId
if (($PhysicalCompletionRequestId -and $PhysicalCallLaterRequestId) -or
    $physicalRequest -ne [bool]$PhysicalTerminalDigest -or ($physicalRequest -and $Action -cne 'Reseal')) {
    throw 'Physical reseal requires one exact terminal action request and the terminal receipt digest.'
}

function Invoke-ScopedKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact local V2 Kubernetes command failed.' }
}

function Read-BoundedFile([string] $Path, [int] $Maximum) {
    $file = Get-Item -LiteralPath $Path -Force
    if ($file.PSIsContainer -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
        $file.Length -lt 1 -or $file.Length -gt $Maximum) { throw 'Invalid bounded Station operator input.' }
    return ,([IO.File]::ReadAllBytes($file.FullName))
}

function Read-ExactLiteral($Container, [string] $Name) {
    $entry = @($Container.env | Where-Object name -CEQ $Name)
    if ($entry.Count -ne 1 -or $entry[0].valueFrom -or !$entry[0].value) {
        throw "Expected installed literal callback scope $Name."
    }
    return $entry[0].value
}

function Read-WorkerSecretReference($Container, [string] $Name, [string] $Prefix) {
    $entry = @($Container.env | Where-Object name -CEQ $Name)
    $reference = $entry[0].valueFrom.secretKeyRef
    if ($entry.Count -ne 1 -or $entry[0].value -or $reference.key -cne $Name -or $reference.optional -or
        $reference.name -cnotmatch "^callback-station-$Prefix-[0-9a-f]{10}$") {
        throw "Expected an exact scoped credential reference for $Name."
    }
    return $reference.name
}

function New-PlanWorkerVerifier([string] $Password, [string] $Role, [string] $PlanDigest) {
    # Plan-bound salt lets reseal prove verifier ownership without a stored receipt or password.
    $passwordBytes = [Text.Encoding]::ASCII.GetBytes($Password)
    $saltMAC = [Security.Cryptography.HMACSHA256]::new($passwordBytes)
    try {
        $label = [Text.Encoding]::ASCII.GetBytes("callback-station-worker-v1/$Role/$PlanDigest")
        [byte[]]$salt = $saltMAC.ComputeHash($label)[0..15]
        $derive = [Security.Cryptography.Rfc2898DeriveBytes]::new($Password,$salt,4096,[Security.Cryptography.HashAlgorithmName]::SHA256)
        try { $salted = $derive.GetBytes(32) } finally { $derive.Dispose() }
    } finally {
        $saltMAC.Dispose()
        [Array]::Clear($passwordBytes,0,$passwordBytes.Length)
    }
    $hmac = [Security.Cryptography.HMACSHA256]::new($salted)
    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        $stored = $hash.ComputeHash($hmac.ComputeHash([Text.Encoding]::ASCII.GetBytes('Client Key')))
        $server = $hmac.ComputeHash([Text.Encoding]::ASCII.GetBytes('Server Key'))
        'SCRAM-SHA-256$4096:' + [Convert]::ToBase64String($salt) + '$' +
            [Convert]::ToBase64String($stored) + ':' + [Convert]::ToBase64String($server)
    } finally {
        $hmac.Dispose()
        $hash.Dispose()
        [Array]::Clear($salted,0,$salted.Length)
    }
}

function Read-WorkerVerifiers($Platform, $LivePlatform, [string] $Tenant, [string] $PlanDigest, [switch] $FaultOnly) {
    $roles = [ordered]@{
        V2_CALLBACK_BROWSER_ACTIVATION_DB='v2_callback_browser_link_runtime'
        V2_CALLBACK_STATION_ACTIVATION_CLAIM_DB='v2_callback_station_service_executor'
        V2_CALLBACK_STATION_ACTIVATION_WITNESS_DB='v2_callback_station_witness'
        V2_CALLBACK_RECIPIENT_ACTIVATION_CHECKPOINT_DB='v2_callback_park_witness'
        V2_CALLBACK_RECIPIENT_ACTIVATION_ELIGIBILITY_DB='v2_callback_recipient_eligibility'
        V2_CALLBACK_RECIPIENT_ACTIVATION_CUSTODY_WITNESS_DB='v2_callback_physical_custody_witness'
        V2_CALLBACK_RECIPIENT_ACTIVATION_PHYSICAL_TRANSFER_DB='v2_callback_physical_custody_transfer'
    }
    $verifiers = [ordered]@{}
    $scopes = @{}
    $passwords = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    foreach ($entry in $roles.GetEnumerator()) {
        if ($FaultOnly -and $entry.Value -cnotin @('v2_callback_browser_link_runtime','v2_callback_station_service_executor')) { continue }
        $prefix = if ($entry.Key.StartsWith('V2_CALLBACK_RECIPIENT_')) { 'delivery' } else { 'bootstrap' }
        $name = Read-WorkerSecretReference $Platform $entry.Key $prefix
        if ((Read-WorkerSecretReference $LivePlatform $entry.Key $prefix) -cne $name -or
            ($scopes.ContainsKey($prefix) -and $scopes[$prefix] -cne $name)) {
            throw 'Active Platform worker credential scope does not match its deployment.'
        }
        $scopes[$prefix] = $name
        $query = 'jsonpath={.metadata.namespace}|{.metadata.name}|{.immutable}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.callback-tenant}|{.data.' + $entry.Key + '}'
        $reply = @(& $kubectl @scope get secret $name -o $query 2>$null)
        if ($LASTEXITCODE -ne 0 -or $reply.Count -ne 1 -or $reply[0].Length -gt 512) {
            throw 'Could not read the exact installed immutable worker credential.'
        }
        $fields = $reply[0] -split '\|'
        if ($fields.Count -ne 6 -or $fields[0] -cne $namespace -or $fields[1] -cne $name -or
            $fields[2] -cne 'true' -or $fields[3] -cne 'v2' -or $fields[4] -cne $Tenant -or
            $fields[5] -cnotmatch '^[A-Za-z0-9+/]+={0,2}$') {
            throw 'Worker credential Secret is outside the exact installed tenant scope.'
        }
        try {
            $dsn = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($fields[5]))
        } catch { throw 'Could not decode the exact installed worker credential.' }
        $pattern = '^postgres://' + $entry.Value + ':((?!0{64})[a-f0-9]{64})@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$'
        $match = [regex]::Match($dsn,$pattern)
        if (!$match.Success -or !$passwords.Add($match.Groups[1].Value)) {
            throw 'The installed DSN does not identify its own separately scoped worker role.'
        }
        $verifiers[$entry.Value] = New-PlanWorkerVerifier $match.Groups[1].Value $entry.Value $PlanDigest
    }
    $passwords.Clear()
    return @{verifiers=$verifiers;bootstrap=$scopes.bootstrap;delivery=$scopes.delivery}
}

function Get-LiveWorkerPlatform($Deployment, [string] $ExactPriorUID) {
    $pods = @((Invoke-ScopedKube get pods -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items |
        Where-Object { !$_.metadata.deletionTimestamp })
    if ($ExactPriorUID) { $pods = @($pods | Where-Object { $_.metadata.uid -ceq $ExactPriorUID }) }
    if ($Deployment.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or
        $Deployment.metadata.namespace -cne $namespace -or $Deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $pods.Count -ne 1 -or $pods[0].spec.nodeName -cne "$context-server-0" -or $pods[0].spec.containers.Count -ne 1 -or
        $pods[0].spec.containers[0].envFrom -or $pods[0].spec.containers[0].image -cne $Deployment.spec.template.spec.containers[0].image -or
        $pods[0].status.containerStatuses.Count -ne 1 -or !$pods[0].status.containerStatuses[0].ready -or
        $pods[0].status.containerStatuses[0].imageID -cne $Deployment.spec.template.spec.containers[0].image) {
        throw 'The active tenant Platform pod is outside the installed worker profile.'
    }
    $owner = @($pods[0].metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owner.Count -ne 1) { throw 'The active tenant Platform pod has an unexpected owner.' }
    $replica = Invoke-ScopedKube get replicaset $owner[0].name -o json | ConvertFrom-Json
    if ($replica.metadata.uid -cne $owner[0].uid -or @($replica.metadata.ownerReferences | Where-Object {
        $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $Deployment.metadata.uid
    }).Count -ne 1) { throw 'The active tenant Platform pod does not belong to the enrolled deployment.' }
    return $pods[0]
}

function Get-WorkerMounts($Container) {
    (($Container.volumeMounts | ForEach-Object {
        '{0},{1},{2},{3}' -f $_.name,$_.mountPath,$_.subPath,[int][bool]$_.readOnly
    }) -join '|')
}

function Assert-ReadyWorkerLayout($Pod, [string] $CredentialScope) {
    $liveImage = Get-CallbackStationLiveVoicePin $Pod
    $containers = $Pod.spec.containers
    $init = @($Pod.spec.initContainers | Where-Object name -CEQ 'station-worker-init')
    $initStatus = @($Pod.status.initContainerStatuses | Where-Object name -CEQ 'station-worker-init')
    if ($Pod.spec.hostNetwork -or $Pod.spec.hostPID -or $Pod.spec.hostIPC -or $Pod.spec.shareProcessNamespace -or
        $Pod.spec.automountServiceAccountToken -ne $false -or $Pod.spec.enableServiceLinks -ne $false -or
        $Pod.spec.securityContext.fsGroup -ne 65532 -or $Pod.spec.securityContext.runAsUser -ne 65532 -or
        $init.Count -ne 1 -or $initStatus.Count -ne 1 -or
        $initStatus[0].state.terminated.reason -cne 'Completed' -or $initStatus[0].state.terminated.exitCode -ne 0 -or
        $initStatus[0].imageID -cne $liveImage -or $init[0].securityContext.runAsUser -ne 65532 -or
        (Read-ExactLiteral $containers[2] 'VOICE_BROWSER_ENABLED') -cne 'false') {
        throw 'Worker activation requires the live Ready and port-fenced installed Voice layout.'
    }
    $expectedMounts = @(
        'station-relay-control,/station-relay-input,input,1|station-relay-control,/station-relay,ipc,0',
        'station-relay-control,/station-relay,ipc,1|station-pair-witness,/station-pair-witness,private,1|station-witness-scope,/station-pair-witness/scope.json,private/scope.json,1',
        'station-handoff,/station-handoff,private,1|station-sip-plan,/station-sip-plan,private,1|station-browser-adapter-tls,/station-browser-adapter-tls,private,1'
    )
    for ($index=0; $index -lt 3; $index++) {
        $worker = $containers[$index + 3]
        $security = $worker.securityContext
        $mounts = Get-WorkerMounts $worker
        if ($Pod.metadata.annotations.'projectpoutine.station-physical-rollout') {
            $mounts = ($mounts.Split('|') | Where-Object { $_ -cnotmatch '^(prebridge|middle)-' }) -join '|'
        }
        if ($worker.image -cne $liveImage -or $worker.imagePullPolicy -cne 'Never' -or $worker.envFrom -or
            $security.runAsUser -ne (65532 + $index) -or $security.runAsGroup -ne (65532 + $index) -or
            !$security.runAsNonRoot -or !$security.readOnlyRootFilesystem -or $security.allowPrivilegeEscalation -ne $false -or
            $security.capabilities.add -or ($security.capabilities.drop -join '|') -cne 'ALL' -or
            $mounts -cne $expectedMounts[$index]) {
            throw 'The live Station worker mount or process isolation changed.'
        }
    }
    foreach ($mount in @('station-executor-input,/station-executor,private,0',
        'station-relay-control,/station-relay-control/input,input,0','station-handoff,/station-handoff,private,0',
        'station-sip-plan,/station-sip-plan,private,0','station-pair-executor,/station-pair-executor,private,1',
        'station-witness-scope,/station-witness-provision,private,0')) {
        if ((Get-WorkerMounts $containers[0]).Split('|') -cnotcontains $mount) { throw 'The live Station executor mount changed.' }
    }
    foreach ($lane in @('claim','witness','browser')) {
        $volume = @($Pod.spec.volumes | Where-Object name -CEQ "station-$lane-tls-source")
        if ($volume.Count -ne 1 -or $volume[0].secret.secretName -cne "$CredentialScope-$lane" -or
            $volume[0].secret.optional -or ($volume[0].secret.items.path -join '|') -cne 'ca.crt|tls.crt|tls.key' -or
            ($volume[0].secret.items.key -join '|') -cne 'ca.crt|tls.crt|tls.key') {
            throw 'The live Station worker TLS volume changed.'
        }
    }
    $pins = Invoke-ScopedKube get configmap $launcherName -o json | ConvertFrom-Json
    $service = Invoke-ScopedKube get service voice-ingress -o json | ConvertFrom-Json
    if (!$pins.immutable -or $pins.data.'server-leaf.sha256' -cnotmatch '^[0-9a-f]{64}$' -or
        $service.spec.type -cne 'ClusterIP' -or $service.spec.selector.'app.kubernetes.io/name' -cne 'platform-tenant' -or
        $service.spec.ports.Count -ne 1 -or $service.spec.ports[0].port -ne 9443) {
        throw 'The pinned worker receiver identity changed.'
    }
    foreach ($worker in $containers[0,4,5]) {
        if ((Read-ExactLiteral $worker 'V2_CALLBACK_WORKER_SERVER_SHA256') -cne $pins.data.'server-leaf.sha256' -or
            (Read-ExactLiteral $worker 'V2_CALLBACK_WORKER_INGRESS') -cne "$($service.spec.clusterIP):9443") {
            throw 'A live Station worker receiver pin or address changed.'
        }
    }
}

function Get-ExactLauncher {
    $pod = Invoke-ScopedKube get pod $launcherName -o json | ConvertFrom-Json
    if ($replacement -and ($pod.metadata.labels.'projectpoutine.callback-replacement' -cne $replacement -or
        $pod.metadata.labels.'projectpoutine.callback-tenant' -cne $plan.tenant)) {
        throw 'The installed launcher is outside the exact replacement tenant.'
    }
    $enroller = @($pod.spec.containers | Where-Object name -CEQ 'station-enrollment')
    $enrollmentStatus = @($pod.status.containerStatuses | Where-Object name -CEQ 'station-enrollment')
    $publisher = @($pod.spec.containers | Where-Object name -CEQ 'station-plan-publisher')
    $publisherStatus = @($pod.status.containerStatuses | Where-Object name -CEQ 'station-plan-publisher')
    $prepare = @($pod.spec.initContainers | Where-Object name -CEQ 'prepare')
    $prepareStatus = @($pod.status.initContainerStatuses | Where-Object name -CEQ 'prepare')
    if ($enroller.Count -ne 1 -or $enroller[0].securityContext.runAsUser -ne 65547 -or
        $enroller[0].securityContext.runAsGroup -ne 65532 -or !$enroller[0].securityContext.readOnlyRootFilesystem -or
        $enroller[0].securityContext.allowPrivilegeEscalation -ne $false -or $pod.spec.automountServiceAccountToken -ne $false -or
        $pod.metadata.deletionTimestamp -or $pod.metadata.labels.'projectpoutine.station-enrollment' -cne 'launcher' -or
        $pod.spec.hostNetwork -or $pod.spec.hostIPC -or $pod.spec.hostPID -or $pod.spec.nodeName -cne "$context-server-0" -or
        @($pod.spec.containers).Count -ne 2 -or @($pod.spec.initContainers).Count -ne 1 -or
        $prepare.Count -ne 1 -or $prepare[0].image -cne $voiceImage -or
        $prepareStatus.Count -ne 1 -or $prepareStatus[0].imageID -cne $voiceImage -or
        $publisher.Count -ne 1 -or $publisher[0].image -cne $voiceImage -or $publisherStatus.Count -ne 1 -or
        !$publisherStatus[0].ready -or $publisherStatus[0].imageID -cne $voiceImage -or
        $publisher[0].securityContext.runAsUser -ne 65532 -or @($publisher[0].volumeMounts).Count -ne 1 -or
        $publisher[0].volumeMounts[0].name -cne 'plan' -or $publisher[0].volumeMounts[0].readOnly -or
        @($enroller[0].volumeMounts).Count -ne 2 -or @($enroller[0].volumeMounts | Where-Object {
            !$_.readOnly -or $_.mountPath -cnotin @('/station-enrollment-plan','/station-enrollment-tls')
        }).Count -or @($enroller[0].volumeMounts | Select-Object -ExpandProperty mountPath -Unique).Count -ne 2 -or
        $enroller[0].image -cne $actorImage -or $enroller[0].imagePullPolicy -cne 'Never' -or
        $enrollmentStatus.Count -ne 1 -or !$enrollmentStatus[0].ready -or $enrollmentStatus[0].imageID -cne $actorImage) {
        throw 'The installed Station enrollment launcher does not match the protected workload contract.'
    }
    return $pod
}

if ((Invoke-ScopedKube config current-context) -cne $context -or
    (Invoke-ScopedKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-ScopedKube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 cluster.'
}

$bytes = Read-BoundedFile $PlanPath 4096
$planText = [Text.UTF8Encoding]::new($false,$true).GetString($bytes)
$plan = $planText | ConvertFrom-Json
$keys = @('tenant','binding','queue','observation','generation','voicePod','switchCore','adapterBoot','launcherLeaf','adapterLeaf',
    'claimLeaf','witnessLeaf','interaction','agent','sessionFingerprint','reserveRequest','prepareRequest','runtime','nativeRequest','adapterGrant','tokenDigest','offerRevision')
if (!$plan -or ($plan.PSObject.Properties.Name -join '|') -cne ($keys -join '|') -or
    ($plan | ConvertTo-Json -Compress) -cne $planText) { throw 'The Station operator plan must have its exact canonical fields.' }
foreach ($key in $keys) {
    if ($key -ceq 'offerRevision') {
        $revision = $plan.offerRevision
        if (($revision -isnot [int] -and $revision -isnot [long]) -or $revision -lt 1 -or $revision -gt 9007199254740991) {
            throw 'The Station operator plan contains an invalid offer revision.'
        }
        continue
    }
    $pattern = if ($key -cmatch 'Leaf$|Fingerprint$|Digest$') { '^(?!0{64}$)[a-f0-9]{64}$' } else { '^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$' }
    if ($plan.$key -isnot [string] -or $plan.$key -cnotmatch $pattern) { throw 'The Station operator plan contains an invalid field.' }
}

$tenantDeployment = Invoke-ScopedKube get deployment platform-tenant -o json | ConvertFrom-Json
$platform = @($tenantDeployment.spec.template.spec.containers)
$replacement = [string]$tenantDeployment.spec.template.metadata.annotations.'projectpoutine.station-replacement'
if ($replacement -and $replacement -cnotmatch '\A[a-f0-9]{10}\z') { throw 'Invalid installed Station replacement scope.' }
$manualProfile = @($stationDiagnosticImages.manual333,$stationDiagnosticImages.manual333Retry,$stationDiagnosticImages.manual333Next) |
    Where-Object scope -CEQ $replacement
$manual333 = [bool]$manualProfile
$faultRetry = $replacement -ceq '333dec1605'
$faultScope = $replacement -ceq '333dec1604' -or $faultRetry
$faultProfile = if ($faultRetry) { $stationDiagnosticImages.platformPreflight333Retry } elseif ($faultScope) { $stationDiagnosticImages.platformPreflight333 }
$faultTenant = if ($faultRetry) { 'd1baf3e5-28e1-483f-ada1-68b50cfd7841' } else { 'ca715421-25df-4076-9a3e-359b29984e04' }
$faultQueue = if ($faultRetry) { '50b173f6-d4bd-4e1a-939a-851cf59bfe37' } else { '21a34ac9-6c4a-42a7-aa71-b940e20beb0c' }
$successor = $replacement -ceq '333dec1611'
$trialScope = $replacement
$trialTenant = if ($successor) { 'a5de83dc-eb7d-436d-afa0-ffff366c56c3' } else { 'a98956e3-ae77-4dae-b490-ace2946ead01' }
$trialNumber = if ($successor) { '11' } else { '06' }
$noAnswer = $successor -or $replacement -ceq '333dec1606'
$noAnswerProfile = if ($successor) { $stationDiagnosticImages.installedNoAnswer333Eleventh } else { $stationDiagnosticImages.installedNoAnswer333 }
$postgresUID = if ($successor) { '86ef0fae-7166-41d5-9391-5ddd881b969b' } elseif ($manual333 -or $faultScope -or $noAnswer) { '36740ce8-b923-4849-82e0-903180fd8c94' } else { 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' }
function Assert-NoAnswerOperatorFlags($Container) {
    if ((Read-ExactLiteral $Container 'V2_CALLBACK_NO_ANSWER_RECEIPT_PROFILE') -cne 'installed-local' -or
        (Read-ExactLiteral $Container 'V2_CALLBACK_NO_ANSWER_APPLY_ENABLED') -cne 'true' -or
        @($Container.env | Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT)').Count) {
        throw 'The exact no-answer-only Platform profile changed.'
    }
    foreach ($lane in @('station','recipient','apply')) {
        if ((Read-ExactLiteral $Container "V2_CALLBACK_NO_ANSWER_RECEIPT_$($lane.ToUpperInvariant())_LEAF_SHA256") -cne $noAnswerProfile."${lane}Leaf") {
            throw 'The exact no-answer purpose leaf changed.'
        }
    }
}
if ($noAnswerReseal -and !$noAnswer) { throw 'No-answer reseal requires the exact 06 scope.' }
if ($Action -ceq 'RecoverNoAnswerTrial' -and !$noAnswer) { throw 'No-answer trial recovery requires the exact 06 scope.' }
if ($noAnswer) {
    if ($noAnswerProfile.replacementScope -cne $trialScope -or $plan.tenant -cne $trialTenant -or
        $plan.tenant -cne $noAnswerProfile.tenant -or $plan.queue -cne $noAnswerProfile.queue -or $plan.binding -cne $noAnswerProfile.binding -or
        $plan.runtime -cne $noAnswerProfile.runtime -or $plan.generation -cne $noAnswerProfile.generation -or $plan.agent -cne $noAnswerProfile.agent -or
        $plan.voicePod -cne $noAnswerProfile.podUID -or $plan.switchCore -cne $noAnswerProfile.acceptanceVoiceCore -or
        $Action -cnotin @('Stage','Enroll','Arm','RegistrationPreflight','Reseal','RecoverNoAnswerTrial') -or ($Action -ceq 'Arm' -and !$OpenWorkers) -or
        ($Action -ceq 'Reseal' -and !$noAnswerReseal) -or $physicalRequest -or $drainPresent) {
        throw 'The exact no-answer signed operator scope changed.'
    }
    Assert-NoAnswerOperatorFlags $platform[0]
}
if (($PlatformPreflightFault -and !$faultScope) -or ($PlatformPreflightReadyUnclaimed -and $replacement -cne '333dec1604') -or
    ($faultScope -and ($faultProfile.scope -cne $replacement -or
    $faultProfile.tenant -cne $faultTenant -or $faultProfile.queue -cne $faultQueue -or
    $plan.tenant -cne $faultProfile.tenant -or $plan.queue -cne $faultProfile.queue -or $plan.binding -cne $faultProfile.binding -or
    ($faultRetry -and ($plan.voicePod -cne $faultProfile.acceptanceVoicePod -or $plan.switchCore -cne $faultProfile.acceptanceVoiceCore)) -or
    $plan.runtime -cne $faultProfile.runtime -or $plan.generation -cne $faultProfile.generation -or $drainPresent -or $physicalRequest -or
    $Action -cnotin @('Stage','Enroll','Arm','RegistrationPreflight','Reseal','Recover') -or ($Action -ceq 'Reseal' -and !$PlatformPreflightFault) -or
    ($Action -ceq 'Recover' -and (!$PlatformPreflightReadyUnclaimed -or $plan.interaction -cne '19e1feed-47bd-474e-ac9f-d0abb0363f1a' -or
        $plan.reserveRequest -cne '76f08469-26a7-4041-89f0-0ac06aa5a8ac' -or $plan.offerRevision -ne 6 -or
        $plan.voicePod -cne $faultProfile.acceptanceVoicePod -or $plan.switchCore -cne $faultProfile.acceptanceVoiceCore)) -or
    ($Action -ceq 'Arm' -and !$OpenWorkers) -or (Read-ExactLiteral $platform[0] 'V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED') -cne 'true' -or
    @($platform[0].env | Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|NO_ANSWER)').Count))) {
    throw 'The exact fault-only Station profile or action changed.'
}
$manualUnarmedCleanup = $replacement -ceq '333dec1601' -and $Action -ceq 'Recover' -and $DrainUnarmedRuntime -and
    $plan.interaction -ceq '5e165613-def2-4975-9573-9140898da5b4' -and
    $plan.voicePod -ceq '37247408-28b3-4456-af81-fdbcd1a47a2f' -and
    $plan.switchCore -ceq 'a6959177-1f61-4e1d-aa25-137d2068383d'
$expiredSeal = $Action -ceq 'SealExpiredTerminal'
if ($expiredSeal -and ($replacement -cne '333dec1602' -or $drainPresent -or
    $plan.interaction -cne '0c4db951-7f25-4feb-a6c6-e3aa3ed3b4f9' -or
    $plan.voicePod -cne 'a2f43c4c-db4f-4f9f-83d5-d38133f2c256' -or
    $plan.switchCore -cne '90928bd8-9914-4ea4-8c56-296edc71b3f9' -or
    @($platform[0].env | Where-Object name -CEQ 'V2_CALLBACK_CALL_LATER_ENABLED').Count)) {
    throw 'Expired terminal reseal requires the original attempted scope with Call Later closed.'
}
if ($manual333 -and ($plan.tenant -cne $manualProfile.tenant -or $plan.queue -cne $manualProfile.queue -or
    $plan.binding -cne $manualProfile.binding -or ($manualProfile.runtime -and $plan.runtime -cne $manualProfile.runtime) -or
    (!$expiredSeal -and (Read-ExactLiteral $platform[0] 'V2_CALLBACK_CALL_LATER_ENABLED') -cne 'true') -or
    $PhysicalCompletionRequestId -or ($drainPresent -and !$manualUnarmedCleanup))) {
    throw 'The exact 3.33 manual Station scope or terminal action does not match.'
}
$diagnosticScope = $replacement -cin @($stationDiagnosticImages.replacement,$stationDiagnosticImages.subsequentReplacement,
    $stationDiagnosticImages.protectedReplacement,$stationDiagnosticImages.preparedReplacement,$stationDiagnosticImages.tenthReplacement,
    $stationDiagnosticImages.eleventhReplacement,$stationDiagnosticImages.twelfthReplacement,
    $stationDiagnosticImages.thirteenthReplacement,$stationDiagnosticImages.fourteenthReplacement,
    $stationDiagnosticImages.fifteenthReplacement,$stationDiagnosticImages.sixteenthReplacement,
    $stationDiagnosticImages.seventeenthReplacement,$stationDiagnosticImages.eighteenthReplacement,
    $stationDiagnosticImages.nineteenthReplacement,'333dec1601','333dec1602','333dec1603','333dec1604','333dec1605','333dec1606','333dec1611')
if ($diagnosticScope) {
    $diagnosticPlatform = if ($noAnswer) { $noAnswerProfile.acceptancePlatformImage } elseif ($faultScope) {
        $faultProfile.platform
    } elseif ($manual333) {
        $manualProfile.platform
    } elseif ($replacement -ceq '332dec13ff') {
        $stationDiagnosticImages.nineteenthPlatform
    } elseif ($replacement -ceq '332dec13fe') {
        $stationDiagnosticImages.eighteenthPlatform
    } elseif ($replacement -ceq '332dec13fd') {
        $stationDiagnosticImages.seventeenthPlatform
    } elseif ($replacement -ceq '332dec13fc') {
        $stationDiagnosticImages.sixteenthPlatform
    } elseif ($replacement -cin @('332dec13fa','332dec13fb')) {
        $stationDiagnosticImages.fourteenthPlatform
    } elseif ($replacement -cin @('332dec13f8','332dec13f9')) {
        $stationDiagnosticImages.twelfthPlatform
    } else { $stationDiagnosticImages.platform }
    if ($diagnosticPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') { throw 'The exact diagnostic Platform image is unavailable.' }
    if ($replacement -ceq '332dec13ff' -and
        $diagnosticPlatform -cne 'docker.io/projectpoutine-v2/platform@sha256:a8b8b3989a01461c481c9709c9da7387767f2accaa8d40cfa8b0ec75c5b4cb52') {
        throw 'The nineteenth Station Platform digest does not match its qualified image.'
    }
    if ($replacement -ceq '332dec13fe' -and
        $diagnosticPlatform -cne 'docker.io/projectpoutine-v2/platform@sha256:45629f6321a42724e7e96497490952a9a8f8f888ee41c07ed1f57701db205251') {
        throw 'The eighteenth Station Platform digest does not match its qualified image.'
    }
    if ($replacement -ceq '332dec13fd' -and
        $diagnosticPlatform -cne 'docker.io/projectpoutine-v2/platform@sha256:c2101b523f3ab5f40da388894f66ac4fd9bd9c4a57186e085d5f40893b212f9b') {
        throw 'The seventeenth Station Platform digest does not match its qualified image.'
    }
    if ($replacement -ceq '332dec13fc' -and
        $diagnosticPlatform -cne 'docker.io/projectpoutine-v2/platform@sha256:4df85c16586f38dfaf85a3e7ed5cccf87b30a1ff6b36eb235e5dee2a41d2a68a') {
        throw 'The sixteenth Station Platform digest does not match its qualified image.'
    }
    if ($replacement -cin @('332dec13fa','332dec13fb') -and
        $diagnosticPlatform -cne 'docker.io/projectpoutine-v2/platform@sha256:cb5e802162ba650fe790b2236b440ba6917c1c9b9031d394a94684a24156754f') {
        throw 'The fourteenth Station Platform digest does not match its qualified image.'
    }
    $platformImages = @($diagnosticPlatform)
    $diagnosticTenant = if ($noAnswer) { $noAnswerProfile.tenant } elseif ($faultScope) {
        $faultProfile.tenant
    } elseif ($manual333) {
        $manualProfile.tenant
    } elseif ($replacement -ceq '332dec13ff') {
        $stationDiagnosticImages.nineteenthTenant
    } elseif ($replacement -ceq '332dec13fe') {
        $stationDiagnosticImages.eighteenthTenant
    } elseif ($replacement -ceq '332dec13fd') {
        $stationDiagnosticImages.seventeenthTenant
    } elseif ($replacement -ceq '332dec13fc') {
        $stationDiagnosticImages.sixteenthTenant
    } elseif ($replacement -ceq '332dec13fb') {
        $stationDiagnosticImages.fifteenthTenant
    } elseif ($replacement -ceq '332dec13fa') {
        $stationDiagnosticImages.fourteenthTenant
    } elseif ($replacement -ceq '332dec13f9') {
        $stationDiagnosticImages.thirteenthTenant
    } elseif ($replacement -ceq '332dec13f8') {
        $stationDiagnosticImages.twelfthTenant
    } elseif ($replacement -and $replacement -ceq $stationDiagnosticImages.eleventhReplacement) {
        $stationDiagnosticImages.eleventhTenant
    } elseif ($replacement -ceq $stationDiagnosticImages.tenthReplacement) {
        $stationDiagnosticImages.tenthTenant
    } elseif ($replacement -ceq $stationDiagnosticImages.preparedReplacement) {
        $stationDiagnosticImages.preparedTenant
    } elseif ($replacement -ceq $stationDiagnosticImages.protectedReplacement) {
        $stationDiagnosticImages.protectedTenant
    } elseif ($replacement -ceq $stationDiagnosticImages.subsequentReplacement) {
        $stationDiagnosticImages.subsequentTenant
    } else { '0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd' }
    if ($replacement -ceq '332dec13fd' -and $diagnosticTenant -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z') {
        throw 'The seventeenth Station enrollment tenant has not been commissioned.'
    }
    if ($replacement -ceq '332dec13fe' -and $diagnosticTenant -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z') {
        throw 'The eighteenth Station enrollment tenant has not been commissioned.'
    }
    if ($replacement -ceq '332dec13ff' -and $diagnosticTenant -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z') {
        throw 'The nineteenth Station enrollment tenant has not been commissioned.'
    }
    if ($plan.tenant -cne $diagnosticTenant) { throw 'Expected the exact diagnostic enrollment tenant.' }
}
if ($tenantDeployment.status.readyReplicas -ne 1 -or $tenantDeployment.status.observedGeneration -ne $tenantDeployment.metadata.generation -or
    $platform.Count -ne 1 -or $platform[0].image -cnotin $platformImages -or $platform[0].envFrom) {
    throw 'Expected the exact enrolled Platform deployment.'
}
$selectors = @{
    V2_CALLBACK_ENROLLMENT_PROFILE='installed-local'; V2_CALLBACK_ENROLLMENT_TENANT=$plan.tenant
    V2_CALLBACK_ENROLLMENT_GENERATION=$plan.generation; V2_CALLBACK_ENROLLMENT_LEAF_SHA256=$plan.launcherLeaf
    V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS='true'
    V2_CALLBACK_BROWSER_ACTIVATION_PROFILE='installed-local'; V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME=$plan.runtime
    V2_CALLBACK_BROWSER_ACTIVATION_LEAF_SHA256=$plan.adapterLeaf; V2_CALLBACK_BROWSER_BINDING_PROFILE='installed-local'
    V2_CALLBACK_STATION_ACTIVATION_PROFILE='installed-local'; V2_CALLBACK_STATION_ACTIVATION_CLAIM_LEAF_SHA256=$plan.claimLeaf
    V2_CALLBACK_STATION_ACTIVATION_WITNESS_LEAF_SHA256=$plan.witnessLeaf
}
foreach ($name in $selectors.Keys) {
    if ((Read-ExactLiteral $platform[0] $name) -cne $selectors[$name]) { throw "Installed callback scope changed at $name." }
}
$launcherName = if ($replacement) { "station-enrollment-launcher-$replacement" } else { 'station-enrollment-launcher' }

$voice = @((Invoke-ScopedKube get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items)
if ($voice.Count -eq 1) { $liveVoiceImage = Get-CallbackStationLiveVoicePin $voice[0] }
if ($voice.Count -ne 1 -or $voice[0].metadata.deletionTimestamp -or $voice[0].metadata.uid -cne $plan.voicePod -or
    ($faultScope -and ($liveVoiceImage -cne $faultProfile.voice -or
        $voice[0].metadata.annotations.'projectpoutine.station-physical-rollout' -cne $faultProfile.rollout)) -or
    ($manual333 -and ($liveVoiceImage -cne $manualProfile.voice -or
        $voice[0].metadata.annotations.'projectpoutine.station-physical-rollout' -cne $manualProfile.rollout)) -or
    ($noAnswer -and ($liveVoiceImage -cne $noAnswerProfile.voice -or $voice[0].metadata.annotations.'projectpoutine.station-no-answer-candidate' -cne $trialScope)) -or
    (!$manual333 -and !$faultScope -and !$noAnswer -and ($diagnosticScope -ne ($liveVoiceImage -ceq $stationDiagnosticImages.voice))) -or
    $voice[0].spec.nodeName -cne "$context-server-0" -or
    @($voice[0].status.containerStatuses | Where-Object { $_.name -ceq 'voice-switch' -and $_.ready -and $_.imageID -ceq $liveVoiceImage }).Count -ne 1 -or
    (Invoke-ScopedKube exec $voice[0].metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
    throw 'Station operator scope does not match the live installed switch.'
}

$launcher = if (!$LauncherCertificatePath -or $Action -ceq 'Enroll') { Get-ExactLauncher }
if ($noAnswer) {
    $launcherIdentity = Invoke-ScopedKube get configmap $launcherName -o 'jsonpath={.metadata.uid}|{.immutable}'
    if (($launcher -and $launcher.metadata.uid -cne $noAnswerProfile.launcherUID) -or
        $launcherIdentity -cne "$($noAnswerProfile.launcherTrustUID)|true") { throw 'The exact signed launcher changed.' }
}
$planEncoding = [Convert]::ToBase64String($bytes)
if ($LauncherCertificatePath) {
    $certBytes = Read-BoundedFile $LauncherCertificatePath 8192
    $signature = Read-BoundedFile $SignaturePath 1024
} else {
    $pins = Invoke-ScopedKube get configmap $launcherName -o json | ConvertFrom-Json
    if (!$pins.immutable -or $pins.data.'client-leaf.sha256' -cne $plan.launcherLeaf) {
        throw 'The plan does not match the installed launcher certificate pin.'
    }
    $hash = [Security.Cryptography.SHA256]::Create()
    try { $unsignedPin = ([BitConverter]::ToString($hash.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
    finally { $hash.Dispose() }
    $sign = 'tr -d ''\015'' | base64 -d | /opt/freeswitch/bin/voicewatch station-sign-operator-plan'
    $reply = @($planEncoding | & $kubectl @scope exec -i $launcher.metadata.name -c station-enrollment '--' `
        /usr/bin/env "V2_CALLBACK_STATION_UNSIGNED_PLAN_SHA256=$unsignedPin" /bin/sh -ec $sign)
    if ($LASTEXITCODE -ne 0 -or $reply.Count -ne 1 -or $reply[0].Length -gt 16384 -or
        (Invoke-ScopedKube get pod $launcher.metadata.name -o 'jsonpath={.metadata.uid}') -cne $launcher.metadata.uid) {
        throw 'The exact Station enrollment actor did not sign the plan.'
    }
    $signed = $reply[0] | ConvertFrom-Json
    if (($signed.PSObject.Properties.Name -join '|') -cne 'certificate|signature' -or
        $signed.certificate -isnot [string] -or $signed.signature -isnot [string]) {
        throw 'The Station signer did not return its public certificate and signature.'
    }
    $certBytes = [Convert]::FromBase64String($signed.certificate)
    $signature = [Convert]::FromBase64String($signed.signature)
    if ($certBytes.Length -lt 1 -or $certBytes.Length -gt 8192 -or $signature.Length -lt 1 -or $signature.Length -gt 1024) {
        throw 'The Station signer returned invalid public material.'
    }
}
if ([Security.Cryptography.X509Certificates.X509Certificate2]::GetCertContentType($certBytes) -ne
    [Security.Cryptography.X509Certificates.X509ContentType]::Cert) { throw 'Expected only the public launcher certificate.' }
$certificate = [Security.Cryptography.X509Certificates.X509Certificate2]::new($certBytes)
$hash = [Security.Cryptography.SHA256]::Create()
$key = $null
try {
    $fingerprint = ([BitConverter]::ToString($hash.ComputeHash($certificate.RawData))).Replace('-','').ToLowerInvariant()
    $now = [DateTime]::UtcNow
    if ($fingerprint -cne $plan.launcherLeaf -or $now -lt $certificate.NotBefore.ToUniversalTime() -or
        $now -ge $certificate.NotAfter.ToUniversalTime()) { throw 'Station operator source certificate is outside its enrollment pin or validity.' }
    $signedBytes = [Text.Encoding]::UTF8.GetBytes("callback-station-operator-plan-v1`n" + $planText)
    $key = [Security.Cryptography.X509Certificates.RSACertificateExtensions]::GetRSAPublicKey($certificate)
    if ($key) {
        $valid = $key.VerifyData($signedBytes,$signature,[Security.Cryptography.HashAlgorithmName]::SHA256,[Security.Cryptography.RSASignaturePadding]::Pkcs1)
    } else {
        $key = [Security.Cryptography.X509Certificates.ECDsaCertificateExtensions]::GetECDsaPublicKey($certificate)
        $valid = $key -and $key.VerifyData($signedBytes,$signature,[Security.Cryptography.HashAlgorithmName]::SHA256)
    }
    if (!$valid) { throw 'Station operator source did not sign this exact plan.' }
} finally {
    if ($key) { $key.Dispose() }
    $hash.Dispose()
    $certificate.Dispose()
}

function Invoke-OperatorSQL([string] $SQL, [switch] $Sensitive) {
    $target = Invoke-ScopedKube get pod postgres-0 -o json | ConvertFrom-Json
    if ($target.metadata.uid -cne $postgresUID -or $target.metadata.deletionTimestamp) {
        throw 'The installed PostgreSQL pod identity changed.'
    }
    $shell = "tr -d '\015' | psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2"
    if ($noAnswerReseal) { $SQL = "SET jit=off; SET join_collapse_limit=1; SET from_collapse_limit=1; " + $SQL }
    $result = if ($Sensitive) {
        @($SQL | & $kubectl @scope exec -i postgres-0 '--' /bin/sh -ec $shell 2>$null)
    } else {
        @($SQL | & $kubectl @scope exec -i postgres-0 '--' /bin/sh -ec $shell)
    }
    if ($LASTEXITCODE -ne 0) { throw 'The bounded Station operator transaction failed.' }
    return ($result -join "`n").Trim()
}

function Read-RegistrationCertificate([string] $EncodedPEM) {
    if ($EncodedPEM.Length -gt 8192) { throw 'Station registration certificate exceeded its size bound.' }
    $pem = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($EncodedPEM))
    $match = [regex]::Match($pem,'\A-----BEGIN CERTIFICATE-----\s+([A-Za-z0-9+/=\s]+?)\s+-----END CERTIFICATE-----\s*\z')
    if (!$match.Success) { throw 'Expected one public Station registration certificate.' }
    return [Security.Cryptography.X509Certificates.X509Certificate2]::new([Convert]::FromBase64String($match.Groups[1].Value))
}

function Read-RegistrationEndPin([string] $Tenant, $DeploymentContainer, $PodContainer) {
    $scopeName = Read-WorkerSecretReference $DeploymentContainer 'V2_CALLBACK_PHYSICAL_END_WORKER_DB' 'delivery'
    $mountPath = '/callback-station-delivery-tls'
    $caPath = "$mountPath/end.crt"
    foreach ($container in @($DeploymentContainer,$PodContainer)) {
        $mount = @($container.volumeMounts | Where-Object { $_.mountPath -ceq $mountPath })
        if ((Read-WorkerSecretReference $container 'V2_CALLBACK_PHYSICAL_END_WORKER_DB' 'delivery') -cne $scopeName -or
            (Read-ExactLiteral $container 'V2_CALLBACK_PHYSICAL_END_CLIENT_CA') -cne $caPath -or
            $mount.Count -ne 1 -or !$mount[0].readOnly -or $mount[0].name -cne $scopeName -or $mount[0].subPath -or $mount[0].subPathExpr) {
            throw 'The End worker trust mount did not match the exact Platform profile.'
        }
    }
    $roots = Invoke-ScopedKube get configmap $scopeName -o json | ConvertFrom-Json
    $metadata = '{.immutable}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.callback-tenant}|'
    $leafFields = (Invoke-ScopedKube get secret "$scopeName-end-worker" -o "jsonpath=$metadata{.data.tls\.crt}") -split '\|',4
    if (!$roots.immutable -or $roots.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $roots.metadata.labels.'projectpoutine.callback-tenant' -cne $Tenant -or
        $leafFields.Count -ne 4 -or ($leafFields[0..2] -join '|') -cne "true|v2|$Tenant") {
        throw 'The End worker public trust materials are outside the immutable tenant scope.'
    }
    $rootCert = $null
    $leaf = $null
    $chain = [Security.Cryptography.X509Certificates.X509Chain]::new()
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $rootCert = Read-RegistrationCertificate ([Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($roots.data.'end.crt')))
        $leaf = Read-RegistrationCertificate $leafFields[3]
        [void]$chain.ChainPolicy.ExtraStore.Add($rootCert)
        $chain.ChainPolicy.VerificationFlags = 'AllowUnknownCertificateAuthority'
        $chain.ChainPolicy.RevocationMode = 'NoCheck'
        [void]$chain.ChainPolicy.ApplicationPolicy.Add([Security.Cryptography.Oid]::new('1.3.6.1.5.5.7.3.2'))
        $purpose = 'callback-physical-end-executor.projectpoutine-v2.internal'
        $eku = $leaf.Extensions['2.5.29.37']
        if ($leaf.Subject -cne "CN=$purpose" -or $leaf.GetNameInfo('DnsName',$false) -cne $purpose -or
            !$eku -or $eku.EnhancedKeyUsages.Count -ne 1 -or $eku.EnhancedKeyUsages[0].Value -cne '1.3.6.1.5.5.7.3.2' -or
            !$chain.Build($leaf) -or $chain.ChainElements.Count -ne 2 -or $chain.ChainElements[1].Certificate.Thumbprint -cne $rootCert.Thumbprint) {
            throw 'The installed End leaf did not verify against its exact trust root and purpose.'
        }
        return ([BitConverter]::ToString($sha.ComputeHash($leaf.RawData))).Replace('-','').ToLowerInvariant()
    } finally {
        $sha.Dispose()
        $chain.Dispose()
        if ($leaf) { $leaf.Dispose() }
        if ($rootCert) { $rootCert.Dispose() }
    }
}

if ($Action -ceq 'RegistrationPreflight') {
    $expectedPod = if ($noAnswer) { $noAnswerProfile.acceptancePlatformPod } else { '' }
    $live = Get-LiveWorkerPlatform $tenantDeployment $expectedPod
    $template = $tenantDeployment.spec.template.spec
    $liveContainer = $live.spec.containers[0]
    if ($noAnswer) { Assert-NoAnswerOperatorFlags $liveContainer }
    if ($faultScope -and ((Read-ExactLiteral $liveContainer 'V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED') -cne 'true' -or
        @($liveContainer.env | Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|NO_ANSWER)').Count)) {
        throw 'The active Platform registration readback is outside the fault-only flag scope.'
    }
    $profile = [ordered]@{}
    foreach ($lane in @('RECIPIENT_ACTIVATION','PHYSICAL_DELIVERY','PHYSICAL_PARK','CONNECTED_ACTIVATION','PHYSICAL_END','PHYSICAL_TERMINAL','PHYSICAL_OWNER')) {
        $profile["V2_CALLBACK_${lane}_PROFILE"] = 'installed-local'
    }
    foreach ($lane in @('DELIVERY','PARK','END','TERMINAL')) {
        $profile["V2_CALLBACK_PHYSICAL_${lane}_TENANT"] = $plan.tenant
        $profile["V2_CALLBACK_PHYSICAL_${lane}_RUNTIME"] = $plan.runtime
    }
    foreach ($name in @($selectors.Keys) + @($profile.Keys)) {
        $expected = if ($selectors.ContainsKey($name)) { $selectors[$name] } else { $profile[$name] }
        if ((Read-ExactLiteral $template.containers[0] $name) -cne $expected -or (Read-ExactLiteral $liveContainer $name) -cne $expected) {
            throw "Installed Station registration scope changed at $name."
        }
    }
    $pinSettings = [ordered]@{
        checkpointLeaf='RECIPIENT_ACTIVATION_CHECKPOINT'; eligibilityLeaf='RECIPIENT_ACTIVATION_ELIGIBILITY'
        custodyWitnessLeaf='RECIPIENT_ACTIVATION_CUSTODY_WITNESS'; physicalTransferLeaf='RECIPIENT_ACTIVATION_PHYSICAL_TRANSFER'
        parkLeaf='PHYSICAL_PARK'; bridgeLeaf='PHYSICAL_DELIVERY_BRIDGE'; pickupNativeLeaf='PHYSICAL_DELIVERY_NATIVE'
        pickupStationLeaf='PHYSICAL_DELIVERY_STATION'; pickupRecipientLeaf='PHYSICAL_DELIVERY_RECIPIENT'
        pickupProjectLeaf='PHYSICAL_DELIVERY_PROJECT'; brokerLeaf='CONNECTED_ACTIVATION_BROKER'
        terminalReportLeaf='PHYSICAL_TERMINAL_REPORT'; terminalWrapLeaf='PHYSICAL_TERMINAL_WRAP'
    }
    $pins = [ordered]@{}
    foreach ($key in $pinSettings.Keys) {
        $name = "V2_CALLBACK_$($pinSettings[$key])_LEAF_SHA256"
        $pin = Read-ExactLiteral $template.containers[0] $name
        if ($pin -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z' -or (Read-ExactLiteral $liveContainer $name) -cne $pin) {
            throw "Installed Station registration leaf changed at $name."
        }
        $pins[$key] = $pin
    }
    $endScope = Read-WorkerSecretReference $template.containers[0] 'V2_CALLBACK_PHYSICAL_END_WORKER_DB' 'delivery'
    foreach ($spec in @($template,$live.spec)) {
        $volume = @($spec.volumes | Where-Object name -CEQ $endScope)
        if ($volume.Count -ne 1 -or $volume[0].configMap.name -cne $endScope -or $volume[0].configMap.optional -or $volume[0].configMap.items) {
            throw 'The installed End trust volume did not refer to its immutable scoped ConfigMap.'
        }
    }
    $pins.endLeaf = Read-RegistrationEndPin $plan.tenant $template.containers[0] $liveContainer
    if (@($pins.Values | Sort-Object -Unique).Count -ne $pins.Count) { throw 'Station registration leaf purposes must remain distinct.' }
    $nativePublicKey = Invoke-ScopedKube exec $voice[0].metadata.name -c voice-switch '--' /opt/freeswitch/bin/voicewatch station-recipient-admission-public-key
    $nativeSetting = 'V2_CALLBACK_PHYSICAL_TERMINAL_NATIVE_KEY'
    if ($nativePublicKey -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z' -or
        (Read-ExactLiteral $template.containers[0] $nativeSetting) -cne $nativePublicKey -or
        (Read-ExactLiteral $liveContainer $nativeSetting) -cne $nativePublicKey) {
        throw 'The installed native recipient verification key changed.'
    }
    $identity = Invoke-OperatorSQL "SELECT concat_ws('|',system_identifier,(SELECT oid FROM pg_database WHERE datname=current_database())) FROM pg_control_system();"
    if ($identity -cne '7714077369538420775|16384' -or
        (Invoke-ScopedKube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $tenantDeployment.metadata.resourceVersion -or
        (Invoke-ScopedKube get pod $live.metadata.name -o 'jsonpath={.metadata.uid}') -cne $live.metadata.uid -or
        (Invoke-ScopedKube get pod $voice[0].metadata.name -o 'jsonpath={.metadata.uid}') -cne $plan.voicePod) {
        throw 'The installed Station registration workload or database changed during preflight.'
    }
    $registration = [ordered]@{plan=$planText;pins=$pins;nativePublicKey=$nativePublicKey;postgresUID=$postgresUID;
        system='7714077369538420775';oid='16384';kubectl=$kubectl;kubeconfig=$scope[1];context=$context;namespace=$namespace}
    if ($noAnswer) {
        $registration.planDigest = Invoke-OperatorSQL -Sensitive "SELECT encode(sha256(convert_to((convert_from(decode('$planEncoding','base64'),'UTF8')::jsonb)::text,'UTF8')),'hex');"
        if ($registration.planDigest -cnotmatch '\A[a-f0-9]{64}\z') { throw 'The exact signed PostgreSQL plan digest is unavailable.' }
    }
    $registration | ConvertTo-Json -Depth 4 -Compress
    return
}

function Read-PhysicalResealProof([string] $PlanSQL, $SwitchPod) {
    $proofJoin = @'
JOIN LATERAL v2_voice.callback_physical_completion_scope(r.tenant_id,r.agent_id,r.attempt_id,r.session_hash) s ON true
JOIN LATERAL v2_voice.callback_physical_completion_receipt(r.tenant_id,r.agent_id,r.attempt_id,s.linked_interaction,
    s.original_queue,s.wrap_revision,s.pickup_event,s.wrap_event,s.receipt_digest) c ON true
'@
    $terminalMatch = @"
    AND (s.linked_interaction,s.original_queue,s.work_state,s.work_revision)=
        (r.interaction_id,r.queue_id,'callback_completed',c.revision)
    AND r.state='completed' AND t.digest=s.receipt_digest AND c.request_id='$PhysicalCompletionRequestId'
"@
    if ($PhysicalCallLaterRequestId) {
        $proofJoin = @'
JOIN v2_voice.callback_local_manual_deferral_receipts m ON (m.tenant_id,m.attempt_id,m.runtime_id,m.interaction_id,m.agent_id,
    m.session_hash,m.wrap_receipt_digest)=(r.tenant_id,r.attempt_id,t.runtime_id,r.interaction_id,r.agent_id,r.session_hash,t.digest)
JOIN v2_voice.callback_physical_terminal_pilot_wraps w ON (w.tenant_id,w.attempt_id,w.interaction_id,w.agent_id,w.revision,w.receipt_digest)=
    (m.tenant_id,m.attempt_id,m.interaction_id,m.agent_id,m.wrap_revision,m.wrap_receipt_digest)
JOIN v2_voice.callback_local_deferral_episodes d ON (d.tenant_id,d.attempt_id,d.interaction_id,d.binding,d.queue_id,d.agent_id,
    d.source_kind,d.source_key,d.deferred_revision)=(m.tenant_id,m.attempt_id,m.interaction_id,r.binding,r.queue_id,m.agent_id,
    'manual',m.request_id,m.wrap_revision+1)
JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core,c.adapter_boot,c.binding,c.queue_id,
    c.deadline,c.settled_at,c.settlement_kind,c.station_leg,c.evidence_at)=(r.tenant_id,r.attempt_id,t.runtime_id,t.switch_core,
    e.adapter_boot,r.binding,r.queue_id,r.deadline,d.occurred_at,'station-terminal',t.station_leg,t.station_raw_at)
'@
        $terminalMatch = @"
    AND r.state='manual_deferred' AND m.request_id='$PhysicalCallLaterRequestId'
    AND m.wrap_revision=r.offer_revision+3 AND sha256(t.canonical_body)=t.digest
    AND greatest(t.station_raw_at,t.recipient_raw_at)=w.occurred_at AND w.projected_at<=d.occurred_at
    AND c.stop_reason IS NULL AND least(t.station_raw_at,t.recipient_raw_at)>=c.issued_at
    AND greatest(t.station_raw_at,t.recipient_raw_at)<=c.deadline
    AND (SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_sequences s
        WHERE (s.tenant_id,s.attempt_id,s.switch_core)=(t.tenant_id,t.attempt_id,t.switch_core)
          AND (s.leg,s.native_sequence) IN ((t.station_leg,t.station_sequence),(t.recipient_leg,t.recipient_sequence)))=2
    AND EXISTS (SELECT FROM v2_routing.outbox o
        WHERE (o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)=
            (w.tenant_id,w.event_id,w.interaction_id,w.revision,'interaction.callback_wrap_up',w.agent_id,w.occurred_at))
    AND (SELECT count(*) FROM v2_routing.outbox o
        WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)=
            (d.tenant_id,d.interaction_id,d.deferred_revision,'interaction.callback_deferred',d.agent_id,d.occurred_at))=1
"@
    }
    $query = @"
SELECT r.attempt_id, t.station_leg, t.recipient_leg
FROM v2_voice.callback_local_station_operator_plans p
JOIN v2_voice.callback_local_station_native_arms a USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_authority e USING (tenant_id,station_generation)
JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON
    (t.tenant_id,t.attempt_id,t.runtime_id,t.switch_core)=(r.tenant_id,r.attempt_id,a.runtime_id,e.switch_core)
$proofJoin
WHERE (p.tenant_id,p.station_generation,a.runtime_id,e.voice_pod,e.switch_core,e.adapter_boot)=
    ('$($plan.tenant)','$($plan.generation)','$($plan.runtime)','$($plan.voicePod)','$($plan.switchCore)','$($plan.adapterBoot)')
    AND p.plan_digest=sha256(convert_to(($PlanSQL)::text,'UTF8'))
    AND (r.request_id,r.interaction_id,r.agent_id,r.binding,r.queue_id,r.session_hash,r.offer_revision)=
        ('$($plan.reserveRequest)','$($plan.interaction)','$($plan.agent)','$($plan.binding)','$($plan.queue)',
        decode('$($plan.sessionFingerprint)','hex'),$($plan.offerRevision))
    AND a.deadline=r.deadline AND e.not_after<=r.deadline
    AND clock_timestamp()>=r.deadline AND t.station_leg<>t.recipient_leg
    AND t.digest=decode('$PhysicalTerminalDigest','hex')
$terminalMatch
"@
    $observed = Invoke-OperatorSQL @"
BEGIN READ ONLY;
SET LOCAL statement_timeout='3s';
SET LOCAL app.current_tenant='$($plan.tenant)';
SELECT concat_ws('|',attempt_id,station_leg,recipient_leg) FROM ($query) proof;
ROLLBACK;
"@
    $pair = $observed -split '\|'
    $uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
    if ($pair.Count -ne 3 -or @($pair -cnotmatch $uuid).Count -or $pair[1] -ceq $pair[2]) {
        throw 'The immutable terminal action did not identify one exact expired native pair.'
    }
    $name = $SwitchPod.metadata.name
    function Assert-PhysicalResealCore {
        if ((Invoke-ScopedKube get pod $name -o 'jsonpath={.metadata.uid}') -cne $plan.voicePod -or
            (Invoke-ScopedKube exec $name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
            throw 'Physical reseal requires the exact original live Voice core.'
        }
    }
    Assert-PhysicalResealCore
    foreach ($leg in $pair[1..2]) {
        if ((Invoke-ScopedKube exec $name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x "uuid_exists $leg" voice-switch) -cne 'false') {
            throw 'The native switch did not confirm the terminal leg was absent.'
        }
    }
    Assert-PhysicalResealCore
    return "SELECT FROM ($query) proof WHERE (proof.attempt_id,proof.station_leg,proof.recipient_leg)=('$($pair[0])','$($pair[1])','$($pair[2])')"
}

if ($OpenWorkers -or $Action -cin @('Reseal','Recover','SealExpiredTerminal','RecoverNoAnswerTrial')) {
    # The replacement starts only after the original Browser worker role is sealed.
    $priorPlatformUID = if ($noAnswer) { $noAnswerProfile.acceptancePlatformPod } elseif ($expiredSeal) { $manualProfile.acceptancePlatformPod }
        elseif ($PlatformPreflightReadyUnclaimed) { $faultProfile.acceptancePlatformPod } else { '' }
    $live = Get-LiveWorkerPlatform $tenantDeployment $priorPlatformUID
    if ($noAnswer) { Assert-NoAnswerOperatorFlags $live.spec.containers[0] }
    if ($expiredSeal -and ($live.metadata.annotations.'projectpoutine.station-replacement' -cne '333dec1602' -or
        (Read-ExactLiteral $live.spec.containers[0] 'V2_CALLBACK_CALL_LATER_ENABLED') -cne 'true')) {
        throw 'The original still-Ready acceptance Platform identity changed during closure.'
    }
    foreach ($name in $selectors.Keys) {
        if ((Read-ExactLiteral $live.spec.containers[0] $name) -cne $selectors[$name]) {
            throw "Active Platform callback scope changed at $name."
        }
    }
    if ($faultScope -and ((Read-ExactLiteral $live.spec.containers[0] 'V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED') -cne 'true' -or
        @($live.spec.containers[0].env | Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|NO_ANSWER)').Count)) {
        throw 'The active Platform is outside the exact 04 fault-only flag scope.'
    }
    if ((Read-ExactLiteral $platform[0] 'V2_CALLBACK_RECIPIENT_ACTIVATION_PROFILE') -cne 'installed-local' -or
        (Read-ExactLiteral $live.spec.containers[0] 'V2_CALLBACK_RECIPIENT_ACTIVATION_PROFILE') -cne 'installed-local') {
        throw 'Worker role action requires the installed Recipient profile for this tenant.'
    }
    $hash = [Security.Cryptography.SHA256]::Create()
    try { $planDigest = ([BitConverter]::ToString($hash.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
    finally { $hash.Dispose() }
    $workerCredentials = Read-WorkerVerifiers $platform[0] $live.spec.containers[0] $plan.tenant $planDigest -FaultOnly:$faultScope
    if ($OpenWorkers) { Assert-ReadyWorkerLayout $voice[0] $workerCredentials.bootstrap }
    $sealedOtherRoles = "'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer'"
    $faultRoleFence = if ($faultScope) {
        "IF (SELECT count(*) FROM pg_authid WHERE rolname IN ($sealedOtherRoles) AND NOT rolcanlogin AND rolpassword IS NULL)<>5
           OR EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($sealedOtherRoles)) THEN
           RAISE EXCEPTION '04 must leave the five other Station worker roles sealed'; END IF;"
    }
    $noAnswerSealedRoles = "'v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'"
    $noAnswerRoleFence = if ($noAnswer) {
        "IF (SELECT count(*) FROM pg_authid WHERE rolname IN ($noAnswerSealedRoles) AND NOT rolcanlogin AND rolpassword IS NULL)<>3
           OR EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($noAnswerSealedRoles)) THEN
           RAISE EXCEPTION '06 must prove all three independently managed no-answer roles sealed'; END IF;"
    }
    if ($faultScope) {
        $executor = @($voice[0].spec.containers | Where-Object name -CEQ 'voice-switch')
        if ($executor.Count -ne 1 -or @($executor[0].env | Where-Object name -CEQ 'V2_CALLBACK_STATION_PREFLIGHT_FAULT').Count) {
            throw '04 requires the fault-only executor flag to be command-scoped.'
        }
        $sipProof = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $plan.voicePod -RolloutScope $faultProfile.rollout
        $sip = $sipProof | ConvertFrom-Json
        if ($sip.kind -cne 'platform-preflight-absent' -or $sip.replacementScope -cne $replacement -or
            $sip.voicePod -cne $plan.voicePod -or $sip.core -cne $plan.switchCore -or $sip.rollout -cne $faultProfile.rollout -or
            $sip.configUID -cnotmatch '^[a-f0-9-]{36}$' -or $sip.sha256 -cnotmatch '^[a-f0-9]{64}$') {
            throw '04 requires the same protected native switch and certified absent recipient guard.'
        }
    }
    if ((Invoke-ScopedKube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $tenantDeployment.metadata.resourceVersion -or
        (Invoke-ScopedKube get pod $live.metadata.name -o 'jsonpath={.metadata.uid}') -cne $live.metadata.uid -or
        ($OpenWorkers -and (Invoke-ScopedKube get pod $voice[0].metadata.name -o 'jsonpath={.metadata.uid}') -cne $plan.voicePod)) {
        throw 'The installed worker workload changed immediately before its protected transaction.'
    }

    $verifiers = $workerCredentials.verifiers
    $roleList = @($verifiers.Keys | ForEach-Object { "'$_'" }) -join ','
    $planSQL = "convert_from(decode('$planEncoding','base64'),'UTF8')::jsonb"
    $catalog = @"
        rolname IN ($roleList)
        AND NOT (rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
        AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE oid IN (m.roleid,m.member))
"@
    $logging = @'
SET LOCAL log_statement = 'none';
SET LOCAL log_min_error_statement = 'panic';
SET LOCAL log_error_verbosity = 'terse';
SET LOCAL log_min_duration_statement = -1;
SET LOCAL log_min_duration_sample = -1;
SET LOCAL log_transaction_sample_rate = 0;
SET LOCAL statement_timeout = '3s';
SET LOCAL lock_timeout = '250ms';
'@
    $operatorAction = '$operator_action$'
    if ($OpenWorkers) {
        $openCount = if ($faultScope) { 2 } else { 7 }
        $armReplayFence = if ($faultScope) {
            $ownedArm = @($verifiers.Keys | ForEach-Object { "(rolname='$_' AND rolpassword='$($verifiers[$_])')" }) -join ' OR '
            "IF (SELECT count(*) FROM pg_authid WHERE $catalog AND rolcanlogin AND ($ownedArm))<>2 THEN
                RAISE EXCEPTION 'The two exact 04 roles are no longer owned by this arm'; END IF;"
        }
        $changes = @($verifiers.Keys | ForEach-Object { "ALTER ROLE $_ LOGIN PASSWORD '$($verifiers[$_])';" }) -join [char]10
        try {
            $result = Invoke-OperatorSQL -Sensitive @"
BEGIN;
$logging
DO $operatorAction
DECLARE arm_result text;
BEGIN
    PERFORM pg_advisory_xact_lock(963634);
    $faultRoleFence
    $noAnswerRoleFence
    arm_result := v2_voice.arm_local_callback_station_operator_plan($planSQL);
    IF arm_result='replayed' THEN
        $armReplayFence
        PERFORM set_config('app.callback_station_operator_result','replayed',true);
        RETURN;
    END IF;
    IF arm_result IS DISTINCT FROM 'armed' OR (SELECT count(*) FROM pg_authid WHERE $catalog
        AND NOT rolcanlogin AND rolpassword IS NULL) <> $openCount THEN
        RAISE EXCEPTION 'Fresh scoped worker arm did not own its exact sealed roles';
    END IF;
    $changes
    IF NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms a
        WHERE (a.tenant_id,a.station_generation,a.runtime_id)=('$($plan.tenant)','$($plan.generation)','$($plan.runtime)')
          AND clock_timestamp()<a.deadline) THEN
        RAISE EXCEPTION 'The original attempt deadline closed before worker credentials opened';
    END IF;
    PERFORM set_config('app.callback_station_operator_result','armed',true);
END;
$operatorAction;
SELECT current_setting('app.callback_station_operator_result');
COMMIT;
"@
        } finally { $changes = $null; $verifiers.Clear() }
        if ($result -cnotin @('armed','replayed')) { throw 'The original attempt did not authorize worker activation.' }
        Write-Output "Station operator plan $result."
        return
    }

    $owned = @($verifiers.Keys | ForEach-Object { "(rolname='$_' AND rolpassword='$($verifiers[$_])')" }) -join ' OR '
    if ($Action -ceq 'RecoverNoAnswerTrial') {
        $native = @('exec',$voice[0].metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
        function Assert-IdleNoAnswerRecoveryTarget {
            if ((Invoke-ScopedKube get pod $voice[0].metadata.name -o 'jsonpath={.metadata.uid}') -cne $plan.voicePod -or
                (Invoke-ScopedKube @native 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore -or
                (Invoke-ScopedKube @native 'show channels count' voice-switch) -cnotcontains '0 total.' -or
                (Invoke-ScopedKube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $tenantDeployment.metadata.resourceVersion -or
                (Invoke-ScopedKube get pod $live.metadata.name -o 'jsonpath={.metadata.uid}') -cne $live.metadata.uid) {
                throw '06 trial recovery requires the original idle Voice core and credential owner.'
            }
        }
        try {
            Assert-IdleNoAnswerRecoveryTarget
            $oids = Invoke-OperatorSQL "BEGIN READ ONLY; SELECT string_agg(oid::text,',' ORDER BY rolname) FROM pg_authid WHERE $catalog; ROLLBACK;"
            if ($oids -cnotmatch '\A[1-9][0-9]{0,9}(?:,[1-9][0-9]{0,9}){6}\z') { throw 'The original seven 06 role OIDs are unavailable.' }
            $seal = @($verifiers.Keys | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join [char]10
            $query = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Recover-Callback333NoAnswerTrial.sql')).
                Replace('callback_333_06_live_intake',"callback_333_${trialNumber}_live_intake").
                Replace('__PLAN__',$planSQL).Replace('__LOGGING__',$logging).Replace('__ROLE_OIDS__',$oids).
                Replace('__CATALOG__',$catalog).Replace('__OWNED__',$owned).Replace('__SEAL__',$seal)
            $check = $query.Replace('__PREVIEW__','true').Replace('BEGIN;', 'BEGIN READ ONLY;').
                Replace('__LOCK_RESERVATION__','').Replace('__LOCK_AUTHORITY__','')
            $phase = Invoke-OperatorSQL -Sensitive $check
            if ($phase -cnotin @('sealed','never-staged','never-armed','replayed')) { throw 'The exact trial recovery could not qualify.' }
            if ($PreviewNoAnswerRecovery) { Write-Output "$trialNumber no-answer trial recovery preview: $phase."; return }
            Assert-IdleNoAnswerRecoveryTarget
            $result = Invoke-OperatorSQL -Sensitive ($query.Replace('__PREVIEW__','false').
                Replace('__LOCK_RESERVATION__','FOR UPDATE OF r').Replace('__LOCK_AUTHORITY__','FOR UPDATE OF e'))
            if ($result -cnotin @('sealed','never-staged','never-armed','replayed')) { throw 'The exact trial recovery did not seal.' }
            Assert-IdleNoAnswerRecoveryTarget
            $readback = Invoke-OperatorSQL -Sensitive $check
            if ($readback -cne $(if ($result -ceq 'sealed') { 'replayed' } else { $result })) {
                throw 'Independent 06 recovery readback did not confirm the resulting seal.'
            }
            Write-Output "$trialNumber no-answer trial legacy credentials $result."
            return
        } finally { $owned = $null; $seal = $null; $query = $null; $check = $null; $verifiers.Clear() }
    }
    if ($noAnswerReseal) {
        $proof = @"
SELECT f.attempt_id,s.station_leg,b.recipient_leg,e.enabled
FROM v2_voice.callback_local_no_answer_outcomes f
JOIN v2_voice.callback_333_${trialNumber}_live_intake i USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_local_no_answer_actor_ownership o USING (tenant_id,attempt_id,runtime_id,nonce,acquisition_token)
JOIN v2_voice.callback_333_${trialNumber}_live_commission m USING (cohort_id,tenant_id,runtime_id)
JOIN v2_voice.callback_enrollment_qa_authority e ON (e.tenant_id,e.station_generation,e.voice_pod,e.switch_core,e.adapter_boot)=
   (m.tenant_id,m.generation,m.voice_pod,m.core,'$($plan.adapterBoot)')
JOIN v2_voice.callback_local_no_answer_receipts s ON (s.tenant_id,s.attempt_id,s.runtime_id,s.kind,s.digest)=
   (f.tenant_id,f.attempt_id,f.runtime_id,'station',f.station_digest)
JOIN v2_voice.callback_local_no_answer_receipts b ON (b.tenant_id,b.attempt_id,b.runtime_id,b.kind,b.digest)=
   (f.tenant_id,f.attempt_id,f.runtime_id,'recipient',f.recipient_digest)
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id)=(f.tenant_id,f.attempt_id,f.interaction_id,f.agent_id)
JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.station_leg,c.evidence_at,c.settled_at,c.settlement_kind)=
   (f.tenant_id,f.attempt_id,f.runtime_id,s.station_leg,s.terminal_raw_at,f.occurred_at,'station-terminal')
JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.final_outcome,j.finalized_at)=
   (f.tenant_id,f.attempt_id,s.station_leg,b.recipient_leg,'no-bridge',f.occurred_at)
WHERE (m.tenant_id,m.queue_id,m.binding,m.runtime_id,m.generation,m.voice_pod,m.core,r.interaction_id,r.request_id,r.offer_revision)=
   ('$($plan.tenant)','$($plan.queue)','$($plan.binding)','$($plan.runtime)','$($plan.generation)','$($plan.voicePod)','$($plan.switchCore)',
    '$($plan.interaction)','$($plan.reserveRequest)',$($plan.offerRevision))
  AND i.plan_digest=sha256(convert_to(($planSQL)::text,'UTF8')) AND o.closed_at IS NOT NULL
  AND f.station_digest=decode('$NoAnswerStationDigest','hex') AND f.recipient_digest=decode('$NoAnswerRecipientDigest','hex')
  AND s.digest=sha256(s.canonical_body) AND b.digest=sha256(b.canonical_body) AND j.bridge_at IS NULL
  AND r.state='no_answer_deferred' AND f.interaction_state='callback_deferred' AND f.customer_attempt_count=1
  AND f.occurred_at>=r.deadline AND clock_timestamp()>=r.deadline AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed');
"@
        $proof = $proof.Trim().TrimEnd(';')
        try {
            $legs = Invoke-OperatorSQL -Sensitive "SELECT station_leg||'|'||recipient_leg FROM ($proof) exact;"
            $pair = $legs -split '\|'
            if ($pair.Count -ne 2 -or @($pair -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z').Count -or $pair[0] -ceq $pair[1]) {
                throw 'The original settled terminal pair did not verify.'
            }
            $native = @('exec',$voice[0].metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
            if ((Invoke-ScopedKube @native 'show channels count' voice-switch) -cnotcontains '0 total.' -or
                (Invoke-ScopedKube @native "uuid_exists $($pair[0])" voice-switch) -cne 'false' -or
                (Invoke-ScopedKube @native "uuid_exists $($pair[1])" voice-switch) -cne 'false' -or
                (Invoke-ScopedKube @native 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
                throw 'The original native pair is still live or the core changed.'
            }
            $seal = @($verifiers.Keys | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join [char]10
            $result = Invoke-OperatorSQL -Sensitive @"
SET lock_timeout='250ms';
SELECT pg_advisory_lock(963634) \gset
BEGIN;
$logging
DO $operatorAction
DECLARE original boolean;
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended('$($plan.tenant)',963634));
    $noAnswerRoleFence
    SELECT enabled INTO STRICT original FROM ($proof) exact;
    IF NOT original AND (SELECT count(*) FROM pg_authid WHERE $catalog AND NOT rolcanlogin AND rolpassword IS NULL)=7 THEN
        PERFORM set_config('app.callback_station_operator_result','replayed',true); RETURN;
    END IF;
    IF NOT original OR (SELECT count(*) FROM pg_authid WHERE $catalog AND rolcanlogin AND ($owned))<>7 THEN
        RAISE EXCEPTION 'The seven legacy worker credentials are no longer owned by the signed plan'; END IF;
    UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE (tenant_id,station_generation,voice_pod,switch_core,adapter_boot)=
        ('$($plan.tenant)','$($plan.generation)','$($plan.voicePod)','$($plan.switchCore)','$($plan.adapterBoot)') AND enabled;
    IF NOT FOUND THEN RAISE EXCEPTION 'The no-answer enrollment authority changed'; END IF;
    $seal
    PERFORM set_config('app.callback_station_operator_result','resealed',true);
END;
$operatorAction;
SELECT current_setting('app.callback_station_operator_result') AS outcome \gset
COMMIT;
DO $operatorAction
DECLARE worker record;
BEGIN
    FOR worker IN SELECT pid FROM pg_stat_activity WHERE usename IN ($roleList) LOOP
        PERFORM pg_terminate_backend(worker.pid,1000);
    END LOOP;
    PERFORM pg_stat_clear_snapshot();
    IF EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roleList)) THEN RAISE EXCEPTION 'Legacy worker sessions remained'; END IF;
END;
$operatorAction;
\echo :outcome
"@
            if ($result -cnotin @('resealed','replayed')) { throw 'Exact no-answer legacy credentials did not reseal.' }
            Write-Output "No-answer Station worker credentials $result."
            return
        } finally { $owned = $null; $seal = $null; $verifiers.Clear() }
    }
    if ($PlatformPreflightReadyUnclaimed) {
        $proof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333PlatformReadyUnclaimed.sql')).Trim().TrimEnd(';')
        $attempt = 'b48cd7e0-cf60-4458-9081-791c63eb3ea3'
        $podName = $voice[0].metadata.name
        $native = @('exec',$podName,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
        $nativeFiles = @'
set -eu
exact_file() {
    test -f "$1" && test ! -L "$1"
    test "$(stat -c '%u:%g:%a:%h:%s' "$1")" = "$2"
    test "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$3"
}
exact_file /station-executor/provision.json 65532:65532:400:1:723 ed7b954c7c226f03cd75999e297cfff617bf266c871d35bf4623e7e131d3eb60
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 21e3bf0a84134607969ed50c876ad8f5ac6e599f22583bdcbce474b0b4c46735
exact_file /station-witness-provision/scope.json 65532:65532:440:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
for entry in /station-executor/ready /station-executor/ready.consumed /station-relay-control/input/scope.json; do
    test ! -e "$entry" && test ! -L "$entry"
done
for entry in /proc/[0-9]*/comm; do
    name=$(cat "$entry" 2>/dev/null) || continue
    case "$name" in voicewatch|browsermedia|timeout) exit 1 ;; esac
done
'@
        $nativeData = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes(($nativeFiles -replace "`r",'')))
        function Assert-Expired04UnclaimedCore {
            if ((Invoke-ScopedKube get pod $podName -o 'jsonpath={.metadata.uid}') -cne $plan.voicePod -or
                (Invoke-ScopedKube @native 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore -or
                (Invoke-ScopedKube @native 'show channels count' voice-switch) -cnotcontains '0 total.' -or
                (Invoke-ScopedKube @native "poutine_callback_guard recipient-status $attempt" voice-switch) -cne '-ERR unknown-permit' -or
                (Invoke-ScopedKube @native "poutine_callback_guard status $attempt" voice-switch) -cne '-ERR unknown-permit') {
                throw 'The original 04 native core has channels, prior permits, or a different identity.'
            }
            Invoke-ScopedKube exec $podName -c voice-switch '--' /bin/sh -ec "printf %s $nativeData | base64 -d | /bin/sh -se" | Out-Null
            $delivery = Invoke-ScopedKube exec $podName -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
            if (!$delivery.observing -or $null -eq $delivery.pending -or $delivery.pending -ne 0 -or
                (Invoke-ScopedKube @native 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
                throw 'The original 04 switch or its idle observer could not be verified.'
            }
        }
        try {
            Assert-Expired04UnclaimedCore
            $readyScope = "(tenant_id,attempt_id,runtime_id)=('$($plan.tenant)','$attempt','$($plan.runtime)')"
            $generationScope = "(tenant_id,station_generation)=('$($plan.tenant)','$($plan.generation)')"
            $runtimeScope = "(tenant_id,runtime_id)=('$($plan.tenant)','$($plan.runtime)')"
            $matchesPlan = "sha256(convert_to(($planSQL)::text,'UTF8'))=decode('e064068bf9636e201728116e3cf96d2ce7e654285e26cbec90fd064905f28873','hex')"
            $proofState = @"
SELECT cleaned FROM ($proof) exact
WHERE $matchesPlan AND exact.attempt_id='$attempt'
  AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND current_database()='poutine_v2' AND session_user='v2_bootstrap' AND current_user='v2_bootstrap'
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
"@
            $fence = @"
$faultRoleFence
IF original THEN
    IF (SELECT count(*) FROM pg_authid WHERE $catalog AND NOT rolcanlogin AND rolpassword IS NULL)<>2 THEN
        RAISE EXCEPTION 'The two drained 04 roles did not stay sealed'; END IF;
ELSIF (SELECT count(*) FROM pg_authid WHERE $catalog AND rolcanlogin AND ($owned))<>2 THEN
    RAISE EXCEPTION 'The two exact 04 roles were not owned by the original plan';
END IF;
"@
            if (!$ApplyPlatformPreflightReadyUnclaimed) {
                $preview = Invoke-OperatorSQL -Sensitive @"
BEGIN READ ONLY;
$logging
DO $operatorAction
DECLARE original boolean;
BEGIN
    SELECT * INTO STRICT original FROM ($proofState) proof;
    $fence
END;
$operatorAction;
SELECT 'ready';
ROLLBACK;
"@
                if ($preview -cne 'ready') { throw 'Exact expired 04 Browser Ready recovery preview did not pass.' }
                Write-Output 'Exact expired 04 Browser Ready and unclaimed Station recovery is ready.'
                return
            }
            $seal = @($verifiers.Keys | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join [char]10
            $result = Invoke-OperatorSQL -Sensitive @"
SET lock_timeout = '250ms';
SELECT pg_advisory_lock(963634) \gset
BEGIN;
$logging
SET LOCAL synchronous_commit='on';
DO $operatorAction
DECLARE original boolean;
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended('$($plan.tenant)',963634));
    SELECT * INTO STRICT original FROM ($proofState) proof;
    $fence
    IF original THEN
        PERFORM set_config('app.callback_station_operator_result','replayed',true);
        RETURN;
    END IF;
    UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE $generationScope AND enabled;
    IF NOT FOUND THEN RAISE EXCEPTION 'The original 04 enrollment authority changed'; END IF;
    IF (SELECT count(*) FROM v2_voice.callback_browser_station_links WHERE $readyScope AND NOT enabled)<>1 OR
       (SELECT count(*) FROM v2_voice.callback_station_service_grants WHERE $readyScope AND NOT enabled)<>2 THEN
        RAISE EXCEPTION 'The original 04 Browser link and Station grants did not revoke with the authority';
    END IF;
    UPDATE v2_voice.callback_station_service_intents SET enabled=false WHERE $readyScope AND enabled AND claimed_at IS NULL;
    IF NOT FOUND THEN RAISE EXCEPTION 'The original 04 Station intent changed'; END IF;
    UPDATE v2_voice.callback_station_runtimes SET retired_at=statement_timestamp(),drained_at=statement_timestamp()
        WHERE $runtimeScope AND retired_at IS NULL AND drained_at IS NULL;
    IF NOT FOUND THEN RAISE EXCEPTION 'The original 04 Station runtime changed'; END IF;
    $seal
    SELECT * INTO STRICT original FROM ($proofState) proof;
    IF NOT original THEN RAISE EXCEPTION 'The 04 runtime did not drain'; END IF;
    $fence
    PERFORM set_config('app.callback_station_operator_result','resealed',true);
END;
$operatorAction;
SELECT current_setting('app.callback_station_operator_result') AS outcome \gset
COMMIT;
DO $operatorAction
DECLARE worker record;
BEGIN
    FOR worker IN SELECT a.pid FROM pg_stat_activity a JOIN pg_authid r ON r.oid=a.usesysid
        WHERE r.rolname IN ($roleList) AND NOT r.rolcanlogin AND r.rolpassword IS NULL LOOP
        PERFORM pg_terminate_backend(worker.pid,1000);
    END LOOP;
    PERFORM pg_stat_clear_snapshot();
    IF EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roleList)) THEN
        RAISE EXCEPTION 'The exact sealed 04 worker sessions did not close'; END IF;
END;
$operatorAction;
\echo :outcome
"@
            if ($result -cnotin @('resealed','replayed')) { throw 'Exact expired 04 Browser Ready recovery did not finish.' }
            Assert-Expired04UnclaimedCore
            Write-Output "Expired 04 Browser Ready and unclaimed Station runtime $result."
            return
        } finally { $owned = $null; $seal = $null; $verifiers.Clear() }
    }
    if ($PlatformPreflightFault) {
        $proof = @"
SELECT f.attempt_id,h.deadline,a.enabled,v.retired_at,v.drained_at
FROM v2_voice.callback_local_preflight_faults f
JOIN v2_voice.callback_local_station_native_arms h ON (h.tenant_id,h.attempt_id,h.runtime_id)=(f.tenant_id,f.attempt_id,f.runtime_id)
JOIN v2_voice.callback_local_station_operator_plans p ON (p.tenant_id,p.station_generation)=(h.tenant_id,h.station_generation)
JOIN v2_voice.callback_enrollment_qa_authority a ON (a.tenant_id,a.station_generation,a.switch_core,a.adapter_boot)=(h.tenant_id,h.station_generation,f.switch_core,f.adapter_boot)
JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.switch_core,v.adapter_boot)=(f.tenant_id,f.runtime_id,f.switch_core,f.adapter_boot)
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.deadline)=(f.tenant_id,f.attempt_id,f.interaction_id,f.agent_id,h.deadline)
JOIN v2_voice.callback_station_service_intents n ON (n.tenant_id,n.attempt_id,n.runtime_id,n.request_id)=(f.tenant_id,f.attempt_id,f.runtime_id,f.request_id)
JOIN v2_voice.callback_local_deferral_episodes d ON (d.tenant_id,d.attempt_id,d.interaction_id,d.source_kind,d.source_key,d.deferred_revision,d.due_at,d.original_enqueued_at)
    =(f.tenant_id,f.attempt_id,f.interaction_id,'platform_fault',f.request_id,f.revision,f.due_at,f.original_enqueued_at)
WHERE (f.tenant_id,f.interaction_id,f.runtime_id,f.request_id,f.switch_core,f.adapter_boot,f.leaf_fingerprint,h.station_generation,r.binding,r.queue_id,a.voice_pod)
    =('$($plan.tenant)','$($plan.interaction)','$($plan.runtime)','$($plan.nativeRequest)','$($plan.switchCore)','$($plan.adapterBoot)',
      decode('$($plan.claimLeaf)','hex'),'$($plan.generation)','$($plan.binding)','$($plan.queue)','$($plan.voicePod)')
  AND p.plan_digest=sha256(convert_to(($planSQL)::text,'UTF8')) AND f.stage='trunk_lookup_failed'
  AND f.platform_fault_count=1 AND f.max_platform_faults=3 AND f.interaction_state='callback_deferred'
  AND r.state='platform_fault_deferred' AND n.claimed_at IS NULL
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts j WHERE (j.tenant_id,j.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants z WHERE (z.tenant_id,z.attempt_id)=(f.tenant_id,f.attempt_id))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts z WHERE (z.tenant_id,z.attempt_id)=(f.tenant_id,f.attempt_id))
  AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.agent_id,o.occurred_at)
        =(f.tenant_id,f.interaction_id,f.revision,'interaction.callback_platform_fault_deferred',f.agent_id,f.occurred_at))=1
"@
        try {
            $observed = Invoke-OperatorSQL -Sensitive @"
BEGIN READ ONLY;
$logging
SELECT concat_ws('|',attempt_id,ceil(greatest(0,extract(epoch FROM deadline-clock_timestamp()))*1000)::bigint) FROM ($proof) z;
ROLLBACK;
"@
            if ($observed -cnotmatch '\A([a-f0-9-]{36})\|([0-9]{1,5})\z' -or [int]$Matches[2] -gt 45000) {
                throw 'Expected one committed exact 04 fault at the original deadline.'
            }
            $attempt = $Matches[1]
            $cutoff = [int]$Matches[2]
            if ($cutoff -gt 0) { Start-Sleep -Milliseconds ($cutoff+50) }
            $native = @('exec',$voice[0].metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
            if ((Invoke-ScopedKube get pod $voice[0].metadata.name -o 'jsonpath={.metadata.uid}') -cne $plan.voicePod -or
                (Invoke-ScopedKube @native 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore -or
                (Invoke-ScopedKube @native 'show channels count' voice-switch) -cnotcontains '0 total.' -or
                (Invoke-ScopedKube @native "poutine_callback_guard recipient-status $attempt" voice-switch) -cne '-ERR unknown-permit' -or
                (Invoke-ScopedKube @native "poutine_callback_guard status $attempt" voice-switch) -cne '-ERR unknown-permit' -or
                (Invoke-ScopedKube exec $voice[0].metadata.name -c voice-switch '--' /bin/sh -ec `
                    'test ! -e /station-relay-control/input/scope.json && printf %s preflight-no-relay') -cne 'preflight-no-relay' -or
                (Invoke-ScopedKube @native 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
                throw 'The exact 04 original idle core or no-native-claim proof changed.'
            }
            $seal = @($verifiers.Keys | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join [char]10
            $result = Invoke-OperatorSQL -Sensitive @"
BEGIN;
$logging
SET LOCAL synchronous_commit='on';
DO $operatorAction
DECLARE original record;
BEGIN
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended('$($plan.tenant)',963634));
    $faultRoleFence
    SELECT * INTO STRICT original FROM ($proof) z WHERE z.attempt_id='$attempt' AND clock_timestamp()>z.deadline;
    IF original.retired_at IS NOT NULL AND original.drained_at=original.retired_at AND NOT original.enabled
       AND (SELECT count(*) FROM pg_authid WHERE $catalog AND NOT rolcanlogin AND rolpassword IS NULL)=2 THEN
        PERFORM set_config('app.callback_station_operator_result','replayed',true);
        RETURN;
    END IF;
    IF NOT original.enabled OR original.retired_at IS NOT NULL OR original.drained_at IS NOT NULL
       OR (SELECT count(*) FROM pg_authid WHERE $catalog AND rolcanlogin AND ($owned))<>2 THEN
        RAISE EXCEPTION 'The exact 04 Browser and Executor role ownership changed'; END IF;
    UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false
        WHERE (tenant_id,station_generation,voice_pod,switch_core,adapter_boot)=('$($plan.tenant)','$($plan.generation)','$($plan.voicePod)','$($plan.switchCore)','$($plan.adapterBoot)') AND enabled;
    IF NOT FOUND OR EXISTS (SELECT FROM v2_voice.callback_station_service_grants g WHERE (g.tenant_id,g.attempt_id,g.runtime_id)=('$($plan.tenant)','$attempt','$($plan.runtime)') AND g.enabled)
       OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links l WHERE (l.tenant_id,l.attempt_id,l.runtime_id)=('$($plan.tenant)','$attempt','$($plan.runtime)') AND l.enabled) THEN
        RAISE EXCEPTION 'The exact 04 claim and Browser authority did not revoke'; END IF;
    UPDATE v2_voice.callback_station_service_intents SET enabled=false
        WHERE (tenant_id,attempt_id,runtime_id,request_id)=('$($plan.tenant)','$attempt','$($plan.runtime)','$($plan.nativeRequest)') AND enabled AND claimed_at IS NULL;
    IF NOT FOUND THEN RAISE EXCEPTION 'The exact unused native intent changed'; END IF;
    UPDATE v2_voice.callback_station_runtimes SET retired_at=statement_timestamp(),drained_at=statement_timestamp()
        WHERE (tenant_id,runtime_id,switch_core,adapter_boot)=('$($plan.tenant)','$($plan.runtime)','$($plan.switchCore)','$($plan.adapterBoot)') AND retired_at IS NULL AND drained_at IS NULL;
    IF NOT FOUND THEN RAISE EXCEPTION 'The original unclaimed runtime changed'; END IF;
    $seal
    PERFORM set_config('app.callback_station_operator_result','resealed',true);
END;
$operatorAction;
SELECT current_setting('app.callback_station_operator_result') AS outcome \gset
COMMIT;
DO $operatorAction
DECLARE worker record;
BEGIN
    FOR worker IN SELECT pid FROM pg_stat_activity WHERE datname='poutine_v2' AND usename IN ($roleList) LOOP
        IF NOT pg_terminate_backend(worker.pid,1000) AND EXISTS (SELECT FROM pg_stat_activity WHERE pid=worker.pid) THEN
            RAISE EXCEPTION 'An exact 04 worker connection did not close';
        END IF;
    END LOOP;
END;
$operatorAction;
\echo :outcome
"@
            if ($result -cnotin @('resealed','replayed')) { throw 'The exact 04 worker roles did not reseal.' }
            Write-Output "Platform preflight worker credentials $result."
            return
        } finally { $owned = $null; $seal = $null; $verifiers.Clear() }
    }
    if ($expiredSeal) {
        try {
            $proof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333ExpiredPhysicalPair.sql')).Replace('__PLAN__',$planSQL)
            $expected = '17ab01da-f83e-43c3-a7ef-12771359dc48|df679561-1351-4bb7-be65-4101092d56ab|4202b0c4-9b81-40a2-bb97-8c8fc47341f3'
            $native = @('exec',$voice[0].metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
            function Assert-ExpiredTerminalCore {
                if ((Invoke-ScopedKube get pod $voice[0].metadata.name -o 'jsonpath={.metadata.uid}') -cne $plan.voicePod -or
                    (Invoke-ScopedKube @native 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore -or
                    (Invoke-ScopedKube @native 'show channels count' voice-switch) -cnotcontains '0 total.' -or
                    (Invoke-ScopedKube @native 'uuid_exists df679561-1351-4bb7-be65-4101092d56ab' voice-switch) -cne 'false' -or
                    (Invoke-ScopedKube @native 'uuid_exists 4202b0c4-9b81-40a2-bb97-8c8fc47341f3' voice-switch) -cne 'false') {
                    throw 'The original native core or terminal pair changed before worker reseal.'
                }
            }
            Assert-ExpiredTerminalCore
            $before = Invoke-OperatorSQL -Sensitive @"
BEGIN READ ONLY;
$logging
SELECT concat_ws('|',attempt_id,station_leg,recipient_leg) FROM ($proof) AS terminal
WHERE (SELECT count(*) FROM pg_authid WHERE $catalog AND rolcanlogin AND ($owned))=7;
ROLLBACK;
"@
            if ($before -cne $expected) { throw 'The exact paired receipt or its seven owned role verifiers changed.' }
            if (!$ApplyExpiredSeal) { Write-Output 'Exact expired paired terminal worker reseal is ready.'; return }
            $close = @($verifiers.Keys | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join [char]10
            $sealed = Invoke-OperatorSQL -Sensitive @"
BEGIN;
$logging
DO $operatorAction
BEGIN
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended('$($plan.tenant)',963634));
    IF (SELECT count(*) FROM ($proof) AS terminal)<>1 OR
       (SELECT count(*) FROM pg_authid WHERE $catalog AND rolcanlogin AND ($owned))<>7 THEN
        RAISE EXCEPTION 'Original expired terminal evidence or worker ownership changed';
    END IF;
    $close
END;
$operatorAction;
COMMIT;
DO $operatorAction
DECLARE worker record;
BEGIN
    IF (SELECT count(*) FROM pg_authid WHERE $catalog AND NOT rolcanlogin AND rolpassword IS NULL)<>7 OR
       (SELECT count(*) FROM ($proof) AS terminal)<>1 THEN RAISE EXCEPTION 'Exact role seal readback changed'; END IF;
    FOR worker IN SELECT a.pid FROM pg_stat_activity a JOIN pg_authid r ON r.oid=a.usesysid
      WHERE a.datname='poutine_v2' AND r.rolname IN ($roleList) AND NOT r.rolcanlogin AND r.rolpassword IS NULL
    LOOP PERFORM pg_terminate_backend(worker.pid,1000); END LOOP;
    PERFORM pg_stat_clear_snapshot();
    IF EXISTS (SELECT FROM pg_stat_activity a JOIN pg_authid r ON r.oid=a.usesysid WHERE r.rolname IN ($roleList)) THEN
        RAISE EXCEPTION 'Exact role sessions remained after reseal';
    END IF;
END;
$operatorAction;
SELECT 'sealed';
"@
            if ($sealed -cne 'sealed') { throw 'The exact expired terminal roles could not be confirmed sealed.' }
            Assert-ExpiredTerminalCore
            Write-Output 'Seven expired terminal worker credentials were resealed.'
            return
        } finally { $owned = $null; $verifiers.Clear() }
    }
    if ($DrainClaimedRuntime) {
        try {
            $profile = ''
            $file = '.cache/callback332-claim-recovery'
            $binaryHash = '0b695c19da2adccec6c76b158fece08630ff2499c2bf7ade7ea2488f9dae1bd5'
            $expectedNative = 'STATION_CLAIM_NATIVE_RETIRED'
            $expectedNativeCheck = ''
            if ($replacement -ceq '332dec13fe' -and $plan.interaction -ceq 'b2ef859b-f584-4535-8e24-2fc5e16d2f49' -and
                $plan.generation -ceq '8a44d429-8271-4729-8d59-679f7a7480b9') {
                $profile = 'eighteenth'
                $file = '.cache/callback332-claim-recovery-eighteenth'
                $binaryHash = '7c22f4edd684500cdadd144267c882cd9e476d5b3377ae17ea40268d16460373'
                $expectedNative = 'STATION_CLAIM_NATIVE_RETIRED terminal dab46052-bda7-40f5-9bb8-b5591c0085f8 1797215213989331 prepared-recipient-absent 54128d37-5b67-46d6-90e4-236242ca05cf'
                $expectedNativeCheck = 'STATION_CLAIM_NATIVE_TERMINAL_CHECKED dab46052-bda7-40f5-9bb8-b5591c0085f8 1797215213989331 prepared-recipient-absent 54128d37-5b67-46d6-90e4-236242ca05cf'
            } elseif ($replacement -ceq '332dec13fd' -and $plan.interaction -ceq 'e80f41c8-1a24-4750-b664-940379007143' -and
                $plan.generation -ceq '6319a47a-3ed9-42f6-9153-310c23e3e6ed') {
                $profile = 'seventeenth'
                $file = '.cache/callback332-claim-recovery-seventeenth'
                $binaryHash = '4f946aff123c7bd3ecd88c15cb3cb9ee16903421e7373d6cf8b297b71caf415a'
                $expectedNative = 'STATION_CLAIM_NATIVE_RETIRED terminal 068c3011-c06f-4421-8f10-d99254e06a9b 1797213367007753 bridged-fixture-recipient-closed 48adab43-1749-46d8-b40d-ca9901764e6f'
                $expectedNativeCheck = 'STATION_CLAIM_NATIVE_TERMINAL_CHECKED 068c3011-c06f-4421-8f10-d99254e06a9b 1797213367007753 bridged-fixture-recipient-closed 48adab43-1749-46d8-b40d-ca9901764e6f'
            } elseif ($replacement -ceq '332dec13fb' -and $plan.interaction -ceq '76137a8e-9846-420c-b642-3566c869de94' -and
                $plan.generation -ceq '73117f24-7bc7-482e-9bd8-6c0d067d999a') {
                $profile = 'fifteenth'
                $file = '.cache/callback332-claim-recovery-fifteenth'
                $binaryHash = '0125ace7429a929a8bbe8c8116af56d1c90bab9aac5e8a02a71f89eb3b0f6bf0'
                $expectedNative = 'STATION_CLAIM_NATIVE_RETIRED terminal 57c045bd-ca6a-4bb3-afa0-94dc3ef1cb85 1797210523492067 bridged-fixture-recipient-closed 9530e368-84ba-4222-a1ab-8369f71c784f'
                $expectedNativeCheck = 'STATION_CLAIM_NATIVE_TERMINAL_CHECKED 57c045bd-ca6a-4bb3-afa0-94dc3ef1cb85 1797210523492067 bridged-fixture-recipient-closed 9530e368-84ba-4222-a1ab-8369f71c784f'
            } elseif ($replacement -ceq '332dec13fa' -and $plan.interaction -ceq 'a0e1ff0a-4dce-4b06-87b4-74233575f6ea' -and
                $plan.generation -ceq '7be81e3a-4ca4-4044-a101-9497af804e69') {
                $profile = 'fourteenth'
                $file = '.cache/callback332-claim-recovery-fourteenth'
                $binaryHash = '9deb3f10bed19549b9d7f573fb0dbd10ee44e1aec8fc7efeea97bc0eaa9e6441'
                $expectedNative = 'STATION_CLAIM_NATIVE_RETIRED terminal 64d12b8f-0438-4bee-a76e-e536c54c2c2c 1797208781063009 admitted-recipient-closed 52531700-1cda-40c3-915c-b68cd6e7caa5'
                $expectedNativeCheck = 'STATION_CLAIM_NATIVE_TERMINAL_CHECKED 64d12b8f-0438-4bee-a76e-e536c54c2c2c 1797208781063009 admitted-recipient-closed 52531700-1cda-40c3-915c-b68cd6e7caa5'
            } elseif ($replacement -ceq '332dec13f8' -and $plan.interaction -ceq '110db11d-0695-49d0-981e-079a20be27a5' -and
                $plan.generation -ceq '14423cdf-2ce9-4613-acca-9d31f127902d') {
                $profile = 'twelfth'
                $file = '.cache/callback332-claim-recovery-twelfth'
                $binaryHash = '6c4acf997a6e91eff63d53ddc1c2a565fe38ff8aa4a528012eaeb970dbad400e'
                $expectedNative = 'STATION_CLAIM_NATIVE_RETIRED terminal 50f7cb92-7818-41c9-9448-e77152fa337e 1797205470846845 recipient-absent 8cdaa874-90c6-4071-bd34-a600dcfd4ae5'
                $expectedNativeCheck = 'STATION_CLAIM_NATIVE_TERMINAL_CHECKED 50f7cb92-7818-41c9-9448-e77152fa337e 1797205470846845 recipient-absent 8cdaa874-90c6-4071-bd34-a600dcfd4ae5'
            } elseif ($replacement -ceq '332dec13f5' -and $plan.interaction -ceq 'b9d078bb-3d88-4bfc-afaa-db1941e4d5e2' -and
                $plan.generation -ceq 'f0c810c7-d315-486d-b736-a72ac400e108') {
                $profile = 'ninth'
                $file = '.cache/callback332-claim-recovery-ninth'
                $binaryHash = 'a1cfaea6770f4f3c1e747fc6fdb4b60df51006600e07a1cb76908bbff9c49ae1'
                $expectedNative = 'STATION_CLAIM_NATIVE_RETIRED terminal bc06a8de-0ef9-48e0-a1a3-7ce10dc1d6af 1797201317659940'
                $expectedNativeCheck = 'STATION_CLAIM_NATIVE_TERMINAL_CHECKED bc06a8de-0ef9-48e0-a1a3-7ce10dc1d6af 1797201317659940'
            } elseif ($replacement -cne '332dec13f3' -or $plan.interaction -cne '3075477f-b797-486f-b04e-ca7369b33bb0' -or
                $plan.generation -cne 'dc0760fc-c23b-4a25-9edb-20f362dda9d8') {
                throw 'The signed plan does not identify the exact expired claim.'
            }
            $binary = Get-Item -LiteralPath (Join-Path $root $file) -Force
            if ($binary.PSIsContainer -or ($binary.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
                $binary.Length -gt 16777216 -or
                (Get-FileHash -LiteralPath $binary.FullName -Algorithm SHA256).Hash.ToLowerInvariant() -cne $binaryHash) {
                throw 'The exact offline claim recovery binary changed.'
            }
            Assert-CallbackStationClaimRecoveryPhysical $voice[0]
            $admission = ''
            if ($profile -cin @('fourteenth','fifteenth','seventeenth')) {
                $admission = Invoke-CallbackStationClaimRecoveryBinary $binary $binaryHash $voice[0].metadata.name $plan.voicePod 'station-relay' 'admission-check' -Profile $profile
                if ($admission -cne 'STATION_CLAIM_ORIGINAL_ADMISSION_VERIFIED') { throw 'The signed original recipient admission did not qualify.' }
            }
            $inputJSON = @{plan=$plan;verifiers=$verifiers;native='';admission=$admission} | ConvertTo-Json -Depth 4 -Compress
            $qualified = Invoke-CallbackStationClaimRecoveryBinary $binary $binaryHash 'postgres-0' 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' 'postgres' 'check' $inputJSON -Profile $profile
            if ($qualified -cne 'STATION_CLAIM_RECOVERY_CHECKED') { throw 'The exact isolated signed claim ledger did not qualify.' }
            if ($PreviewClaimedRuntimeDrain) {
                if (!$expectedNativeCheck) { throw 'The exact terminal recovery preview requires a pinned signed plan.' }
                $nativeCheck = Invoke-CallbackStationClaimRecoveryBinary $binary $binaryHash $voice[0].metadata.name $plan.voicePod 'voice-switch' 'native-check' -Profile $profile
                if ($nativeCheck -cne $expectedNativeCheck) {
                    throw 'The original exact native terminal did not qualify for recovery.'
                }
                Write-Output $qualified
                if ($admission) { Write-Output $admission }
                Write-Output $nativeCheck
                return
            }
            $native = Invoke-CallbackStationClaimRecoveryBinary $binary $binaryHash $voice[0].metadata.name $plan.voicePod 'voice-switch' 'native' -Profile $profile
            if ($native -cne $expectedNative) { throw 'The signed native generation did not confirm retirement.' }
            Assert-CallbackStationClaimRecoveryPhysical $voice[0]
            if ((Invoke-ScopedKube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $tenantDeployment.metadata.resourceVersion -or
                (Invoke-ScopedKube get pod $live.metadata.name -o 'jsonpath={.metadata.uid}') -cne $live.metadata.uid) {
                throw 'The exact worker owner changed before durable claim recovery.'
            }
            $inputJSON = @{plan=$plan;verifiers=$verifiers;native=$native;admission=$admission} | ConvertTo-Json -Depth 4 -Compress
            $result = Invoke-CallbackStationClaimRecoveryBinary $binary $binaryHash 'postgres-0' 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' 'postgres' 'settle' $inputJSON -Profile $profile
            $receiptPattern = if ($profile -cin @('twelfth','fourteenth','fifteenth','seventeenth','eighteenth')) {
                '\ASTATION_CLAIM_SETTLED_AND_SEALED (?<stamp>[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,6})?Z)\z'
            } else { '\ASTATION_CLAIM_SETTLED_AND_SEALED 2026-12-13T[0-9:.]+Z\z' }
            $earliest = if ($profile -ceq 'twelfth') { '2026-12-13T23:45:31.239008Z' }
                elseif ($profile -ceq 'fourteenth') { '2026-12-14T00:40:40.282455Z' }
                elseif ($profile -ceq 'fifteenth') { '2026-12-14T01:09:40.654481Z' }
                elseif ($profile -ceq 'seventeenth') { '2026-12-14T01:57:07.273934Z' }
                elseif ($profile -ceq 'eighteenth') { '2026-12-14T02:27:06.034943Z' }
            if ($result -cnotmatch $receiptPattern -or
                ($earliest -and [DateTimeOffset]::Parse($Matches.stamp) -le [DateTimeOffset]::Parse($earliest))) {
                throw 'Durable Station claim recovery did not confirm its exact receipt.'
            }
            Assert-CallbackStationClaimRecoveryPhysical $voice[0]
            if ($profile -cin @('ninth','twelfth','fourteenth','fifteenth','seventeenth','eighteenth')) { Write-Output $native }
            Write-Output $result
            return
        } finally { $owned = $null; $inputJSON = $null; $verifiers.Clear() }
    }
    $changes = @($verifiers.Keys | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join [char]10
    $closeSessions = '$close_worker_sessions$'
    $checkLegacy = 'true'
    $verifyPhysical = ''
    $unusedRuntimeDrain = ''
    $verifyArmedDrainSessions = ''
    $verifyArmedDrainCommitted = ''
    $verifyPhysicalReplay = ''
    $revokePhysical = ''
    $closeOutcomes = "'resealed'"
    try {
        if ($physicalRequest) {
            $proof = Read-PhysicalResealProof $planSQL $voice[0]
            $checkLegacy = 'false'
            $verifyPhysical = "IF NOT EXISTS ($proof) THEN RAISE EXCEPTION 'The exact terminal attempt changed before reseal'; END IF;"
            $authorityScope = "(tenant_id,station_generation,voice_pod,switch_core,adapter_boot)=('$($plan.tenant)','$($plan.generation)','$($plan.voicePod)','$($plan.switchCore)','$($plan.adapterBoot)')"
            $verifyPhysicalReplay = @"
        IF EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE $authorityScope AND enabled) THEN
            RAISE EXCEPTION 'Physical reseal replay found enabled enrollment authority';
        END IF;
"@
            $revokePhysical = "UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE $authorityScope AND enabled;"
            $closeOutcomes = "'resealed','replayed'"
        }
        if ($Action -ceq 'Recover') {
            $nativeCLI = @('exec',$voice[0].metadata.name,'-c','voice-switch','--',
                '/opt/freeswitch/bin/fs_cli','-n','-x')
            function Assert-UnoccupiedRecoveryCore {
                if ((Invoke-ScopedKube @nativeCLI 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
                    throw 'The signed plan native core is unavailable for recovery.'
                }
                $channels = Invoke-ScopedKube @nativeCLI 'show channels count' voice-switch
                if ($DrainArmedUnusedRuntime) {
                    $targetPod = $voice[0].metadata.name
                    $nativeGuard = @'
set -eu
for entry in /station-executor/provision.json /station-sip-plan/browser.json; do
    test ! -e "$entry"
    test ! -L "$entry"
done
marker=/station-witness-provision/scope.json
test -f "$marker"
test ! -L "$marker"
test "$(stat -c '%u:%g:%a:%h:%s' "$marker")" = 65532:65532:440:1:0
'@
                    $guardData = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes(($nativeGuard -replace "`r",'')))
                    Invoke-ScopedKube exec $targetPod -c voice-switch '--' /bin/sh -ec "printf %s $guardData | base64 -d | /bin/sh -se" | Out-Null
                }
                if ($DrainPublishedUnusedRuntime -or $DrainReadyUnclaimedRuntime -or $DrainAnsweredUnclaimedRuntime) {
                    Assert-CallbackStationPublishedUnusedInputs $plan $voice[0] -ReadyUnclaimed:$DrainReadyUnclaimedRuntime -AnsweredUnclaimed:$DrainAnsweredUnclaimedRuntime
                }
                if ($drainArmed) {
                    $delivery = Invoke-ScopedKube exec $voice[0].metadata.name -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
                    if (!$delivery.observing -or $null -eq $delivery.pending -or $delivery.pending -ne 0) {
                        throw 'Armed-unused recovery requires zero pending delivery on the original observer.'
                    }
                }
                if (@($channels | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1 -or
                    (Invoke-ScopedKube @nativeCLI 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore -or
                    (Invoke-ScopedKube get pod $voice[0].metadata.name -o 'jsonpath={.metadata.uid}') -cne $plan.voicePod) {
                    throw 'Recovery requires the original native switch to have zero open channels.'
                }
            }
            Assert-UnoccupiedRecoveryCore
            if ($DrainUnarmedRuntime) { $unusedRuntimeDrain = Get-CallbackStationUnarmedDrainSQL $planSQL }
            if ($drainArmed) {
                $unusedRuntimeDrain = Get-CallbackStationArmedUnusedDrainSQL $planSQL -Published:$DrainPublishedUnusedRuntime -ReadyUnclaimed:$DrainReadyUnclaimedRuntime -AnsweredUnclaimed:$DrainAnsweredUnclaimedRuntime
                $verifyArmedDrainSessions = @"
        IF EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roleList)) THEN
            RAISE EXCEPTION 'Armed-unused Station recovery requires all seven worker roles disconnected';
        END IF;
"@
                $verifyArmedDrainCommitted = @"
    IF (SELECT count(*) FROM pg_authid WHERE $catalog AND NOT rolcanlogin AND rolpassword IS NULL)<>7
        OR EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roleList)) THEN
        RAISE EXCEPTION 'Armed-unused Station recovery credential readback changed';
    END IF;
"@
            }
            $checkLegacy = 'false'
            $authorityScope = "(tenant_id,station_generation,voice_pod,switch_core,adapter_boot)=('$($plan.tenant)','$($plan.generation)','$($plan.voicePod)','$($plan.switchCore)','$($plan.adapterBoot)')"
            $verifyPhysical = @"
    IF NOT EXISTS (
        SELECT FROM v2_voice.callback_local_station_operator_plans p
        JOIN v2_voice.callback_enrollment_qa_authority e USING (tenant_id,station_generation)
        WHERE (p.tenant_id,p.station_generation,e.voice_pod,e.switch_core,e.adapter_boot)=
          ('$($plan.tenant)','$($plan.generation)','$($plan.voicePod)','$($plan.switchCore)','$($plan.adapterBoot)')
          AND p.plan_digest=sha256(convert_to(($planSQL)::text,'UTF8')) AND clock_timestamp()>=e.not_after
    ) OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE tenant_id='$($plan.tenant)' AND state IN ('reserved','connected'))
      OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
      OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE tenant_id='$($plan.tenant)' AND settled_at IS NULL)
    THEN RAISE EXCEPTION 'The expired signed attempt still has active authority or unsettled work'; END IF;
"@
            $verifyPhysicalReplay = "UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE $authorityScope AND enabled;"
            $revokePhysical = $verifyPhysicalReplay
            $closeOutcomes = "'resealed','replayed'"
        }
        $result = Invoke-OperatorSQL -Sensitive @"
SET lock_timeout = '250ms';
SELECT pg_advisory_lock(963634);
BEGIN;
$logging
DO $operatorAction
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR (SELECT system_identifier::text FROM pg_control_system())<>'7714077369538420775'
        OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384 THEN
        RAISE EXCEPTION 'Unexpected local database identity';
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended('$($plan.tenant)',963634));
    PERFORM set_config('app.current_tenant','$($plan.tenant)',true);
    IF $checkLegacy AND NOT EXISTS (
        SELECT FROM v2_voice.callback_local_station_operator_plans p
        JOIN v2_voice.callback_local_station_native_arms a USING (tenant_id,station_generation)
        JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
        WHERE (p.tenant_id,p.station_generation,a.runtime_id)=('$($plan.tenant)','$($plan.generation)','$($plan.runtime)')
          AND p.plan_digest=sha256(convert_to(($planSQL)::text,'UTF8'))
          AND (r.request_id,r.interaction_id,r.agent_id,r.binding,r.queue_id)=
              ('$($plan.reserveRequest)','$($plan.interaction)','$($plan.agent)','$($plan.binding)','$($plan.queue)')
          AND r.state IN ('completed','expired','cancelled','withdrawn')
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c
              WHERE (c.tenant_id,c.attempt_id,c.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id) AND c.settled_at IS NULL)
          AND (v.drained_at IS NOT NULL OR EXISTS (SELECT FROM v2_voice.callback_station_claims c
              WHERE (c.tenant_id,c.attempt_id,c.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id) AND c.settled_at IS NOT NULL))
    ) THEN RAISE EXCEPTION 'The exact armed attempt has not settled'; END IF;
    $verifyPhysical
    IF (SELECT count(*) FROM pg_authid WHERE $catalog AND NOT rolcanlogin AND rolpassword IS NULL)=7 THEN
        $verifyArmedDrainSessions
        $unusedRuntimeDrain
        $verifyPhysicalReplay
        PERFORM set_config('app.callback_station_operator_result','replayed',false);
        RETURN;
    END IF;
    IF $(($drainPresent -gt 0).ToString().ToLowerInvariant()) THEN
        RAISE EXCEPTION 'Unused Station recovery requires all seven worker roles already sealed';
    END IF;
    IF (SELECT count(*) FROM pg_authid WHERE $catalog AND rolcanlogin AND ($owned))<>7 THEN
        RAISE EXCEPTION 'The settled plan no longer owns all its worker role credentials';
    END IF;
    $revokePhysical
    $changes
    PERFORM set_config('app.callback_station_operator_result','resealed',false);
END;
$operatorAction;
COMMIT;
DO $closeSessions
DECLARE worker record;
BEGIN
    $verifyArmedDrainCommitted
    IF current_setting('app.callback_station_operator_result') IN ($closeOutcomes) THEN
        FOR worker IN SELECT pid FROM pg_stat_activity WHERE datname='poutine_v2' AND usename IN ($roleList) LOOP
            IF NOT pg_terminate_backend(worker.pid,1000) AND EXISTS (SELECT FROM pg_stat_activity WHERE pid=worker.pid) THEN
                RAISE EXCEPTION 'A resealed worker connection did not close';
            END IF;
        END LOOP;
    END IF;
END;
$closeSessions;
SELECT current_setting('app.callback_station_operator_result');
"@
    } finally { $owned = $null; $changes = $null; $verifiers.Clear() }
    if ($result -cnotin @('resealed','replayed')) { throw 'The settled attempt did not authorize worker reseal.' }
    if ($drainPresent) {
        Assert-UnoccupiedRecoveryCore
        if ($DrainAnsweredUnclaimedRuntime) { Write-Output 'Original answered Browser and unclaimed Station runtime drained with sealed credentials.' }
        elseif ($DrainReadyUnclaimedRuntime) { Write-Output 'Original Browser Ready and unclaimed Station runtime drained with sealed credentials.' }
        elseif ($DrainPublishedUnusedRuntime) { Write-Output 'Original published-unused Station runtime drained with sealed credentials.' }
        elseif ($DrainArmedUnusedRuntime) { Write-Output 'Original armed-unused Station runtime drained with sealed credentials.' }
        else { Write-Output 'Original unarmed Station runtime drained with sealed credentials.' }
        return
    }
    Write-Output "Station worker credentials $result."
    return
}

if ($Action -cin @('Stage','Arm')) {
    $procedure = if ($Action -ceq 'Stage') { 'stage_local_callback_station_operator_plan' } else { 'arm_local_callback_station_operator_plan' }
    $expected = if ($Action -ceq 'Stage') { 'staged' } else { 'armed' }
    $result = Invoke-OperatorSQL "BEGIN; SELECT v2_voice.$procedure(convert_from(decode('$planEncoding','base64'),'UTF8')::jsonb); COMMIT;"
    if ($result -cnotin @($expected,'replayed')) { throw 'The original attempt did not authorize this operation.' }
    Write-Output "Station operator plan $result."
    return
}

$reserved = Invoke-OperatorSQL @"
BEGIN READ ONLY;
SELECT r.attempt_id||'|'||regexp_replace(regexp_replace(to_char(r.deadline AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US'),'0+$',''),'\.$','')||'Z'
FROM v2_voice.callback_reservations r WHERE r.tenant_id='$($plan.tenant)'
  AND r.request_id='$($plan.reserveRequest)' AND r.interaction_id='$($plan.interaction)' AND r.agent_id='$($plan.agent)'
  AND r.session_hash=decode('$($plan.sessionFingerprint)','hex') AND r.offer_revision=$($plan.offerRevision)
  AND r.state='reserved' AND r.deadline>clock_timestamp();
ROLLBACK;
"@
$parts = $reserved -split '\|'
if ($parts.Count -ne 2 -or $parts[0] -cnotmatch '^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$' -or
    $parts[1] -cnotmatch '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,6})?Z$') {
    throw 'The exact signed-in reserved attempt is unavailable.'
}
$pins = Invoke-ScopedKube get configmap $launcherName -o json | ConvertFrom-Json
$service = Invoke-ScopedKube get service voice-ingress -o json | ConvertFrom-Json
$serverLeaf = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String((Invoke-ScopedKube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}')))
$pem = [regex]::Match($serverLeaf,'\A\s*-----BEGIN CERTIFICATE-----\s+([A-Za-z0-9+/=\s]+)-----END CERTIFICATE-----\s*\z')
$ip = $null
if (!$pem.Success -or !$pins.immutable -or $pins.data.'client-leaf.sha256' -cne $plan.launcherLeaf -or
    $service.spec.selector.'app.kubernetes.io/name' -cne 'platform-tenant' -or
    @($service.spec.ports).Count -ne 1 -or $service.spec.ports[0].port -ne 9443 -or
    ![Net.IPAddress]::TryParse($service.spec.clusterIP,[ref]$ip) -or $ip.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork) {
    throw 'The launcher credential or Platform endpoint changed.'
}
$hash = [Security.Cryptography.SHA256]::Create()
try {
    $serverPin = ([BitConverter]::ToString($hash.ComputeHash([Convert]::FromBase64String($pem.Groups[1].Value)))).Replace('-','').ToLowerInvariant()
    if ($serverPin -cne $pins.data.'server-leaf.sha256') { throw 'The installed Platform ingress leaf changed.' }
    $mountedText = [ordered]@{tenant=$plan.tenant;attempt=$parts[0];request=$plan.prepareRequest;reserveRequest=$plan.reserveRequest;
        generation=$plan.generation;pod=$plan.voicePod;core=$plan.switchCore;adapterBoot=$plan.adapterBoot;
        endpoint="$($service.spec.clusterIP):9443";serverSha256=$serverPin;clientSha256=$plan.launcherLeaf;deadline=$parts[1]} | ConvertTo-Json -Compress
    $mountedBytes = [Text.Encoding]::UTF8.GetBytes($mountedText)
    $mountedPin = ([BitConverter]::ToString($hash.ComputeHash($mountedBytes))).Replace('-','').ToLowerInvariant()
}
finally { $hash.Dispose() }
$publication = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'callback-station-plan-publish.sh') -Raw
$publicationScript = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($publication.Replace("`r",'')))
$entry = "source <(printf %s $publicationScript | base64 -d)"
[Convert]::ToBase64String($mountedBytes) | & $kubectl @scope exec -i $launcher.metadata.name -c station-plan-publisher '--' /bin/bash -ec $entry
if ($LASTEXITCODE -ne 0 -or (Invoke-ScopedKube get pod $launcher.metadata.name -o 'jsonpath={.metadata.uid}') -cne $launcher.metadata.uid) {
    throw 'The exact launcher did not retain its immutable enrollment publication.'
}
$enrollment = Invoke-ScopedKube exec $launcher.metadata.name -c station-enrollment '--' /usr/bin/env `
    "V2_CALLBACK_ENROLLMENT_OPERATOR_PLAN_SHA256=$mountedPin" /opt/freeswitch/bin/voicewatch station-enroll-callback-pinned
if ($enrollment -cnotin @('STATION_CALLBACK_ENROLLMENT promoted','STATION_CALLBACK_ENROLLMENT replayed')) {
    throw 'Station enrollment did not acknowledge the exact promotion.'
}
Write-Output $enrollment
