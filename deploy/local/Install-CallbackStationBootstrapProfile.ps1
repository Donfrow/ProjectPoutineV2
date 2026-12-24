[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$')][string] $TenantId,
    [Parameter(Mandatory)][ValidatePattern('^sha256:[0-9a-f]{64}$')][string] $PlatformDigest,
    [ValidatePattern('^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$')][string] $DeliveryBinding,
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $ReplacementScope,
    [string] $PredecessorEvidencePath,
    [Alias('Preview')][switch] $PreviewManual333
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$namespace = 'projectpoutine-v2'
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=45s')
$image = "docker.io/projectpoutine-v2/platform@$PlatformDigest"
$diagnosticImage = Get-CallbackStationDiagnosticPlatformImage '332dec13e2'
$scopeImage = Get-CallbackStationDiagnosticPlatformImage $ReplacementScope
$diagnosticScope = [bool]$scopeImage
if (($diagnosticScope -and $image -cne $scopeImage) -or (!$diagnosticScope -and $image -ceq $diagnosticImage)) {
    throw 'The diagnostic Platform image requires an exact commissioned replacement.'
}
$oldImage = 'docker.io/projectpoutine-v2/platform@sha256:a0b585ce0a29c2879fd6737b83af960b3006f4a84b194b8c37e173b69a97aaad'
$platformUID = '53183434-8527-418d-b7d5-0410d96e5c8b'
$manualNext = $ReplacementScope -ceq '333dec1603'
$faultRetry = $ReplacementScope -ceq '333dec1605'
$platformFault = $ReplacementScope -ceq '333dec1604' -or $faultRetry
$eleventh = $ReplacementScope -ceq '333dec1611'
$tenth = $eleventh -or $ReplacementScope -ceq '333dec1610'
$ninth = $tenth -or $ReplacementScope -ceq '333dec1609'
$retry08 = $ninth -or $ReplacementScope -ceq '333dec1608'
$successor = $retry08 -or $ReplacementScope -ceq '333dec1607'
$noAnswer = $successor -or $ReplacementScope -ceq '333dec1606'
if (($noAnswer -and !$successor) -ne [bool]$PredecessorEvidencePath) { throw 'The exact 06 scope requires its completed 05 predecessor evidence.' }
$manualRetry = $noAnswer -or $ReplacementScope -cin @('333dec1602','333dec1603','333dec1604','333dec1605')
$manual333 = $manualRetry -or $ReplacementScope -ceq '333dec1601'
$retry = $null
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
if ($manualRetry) {
    $locator = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json')) | ConvertFrom-Json
    $retry = if ($eleventh) { Get-Callback333EleventhIdentity } elseif ($tenth) { Get-Callback333TenthIdentity } elseif ($ninth) { Get-Callback333NinthIdentity } elseif ($retry08) { Get-Callback333RetryIdentity } elseif ($successor) { Get-Callback333SuccessorIdentity } elseif ($noAnswer) { Get-Callback333NoAnswerIdentity }
        elseif ($faultRetry) { Get-Callback333PlatformPreflightIdentity -Scope '333dec1605' }
        elseif ($platformFault) { Get-Callback333PlatformPreflightIdentity }
        elseif ($manualNext) { $locator.manual333Next } else { $locator.manual333Retry }
    $voiceUID = if ($DeliveryBinding) { $retry.deliveryVoiceUID } else { $retry.bootstrapVoiceUID }
    $fixture = if ($successor) { @($retry.tenant,$retry.queue,$retry.workflow) } elseif ($noAnswer) {
        @('a98956e3-ae77-4dae-b490-ace2946ead01','d172e812-14c5-4941-bc25-7c7239e480dd','12666acb-d7cf-41ab-97cd-6f84d92f7804')
    } elseif ($faultRetry) {
        @('d1baf3e5-28e1-483f-ada1-68b50cfd7841','50b173f6-d4bd-4e1a-939a-851cf59bfe37','4213c03d-29c2-4f17-b7fa-8afe4ac7f3ff')
    } elseif ($platformFault) {
        @('ca715421-25df-4076-9a3e-359b29984e04','21a34ac9-6c4a-42a7-aa71-b940e20beb0c','f0868ca0-7668-49ec-bf67-ef22b907b121')
    } elseif ($manualNext) {
        @('3a02c610-cf7d-4d2e-b376-aef696e5f9fd','1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4','2f74d157-61fb-4e3b-84ce-fb7ff334cb76')
    } else { @('1248ef6c-2b59-4a36-b496-772549d4ac45','2657b2fa-2ca7-47d3-89a5-8284f88a9b9b','01c5a95a-493f-45a2-b782-a1dd70183273') }
    if ($platformFault -and @($retry.launcherUID,$retry.launcherCredentialUID,$retry.launcherTrustUID |
        Where-Object { $_ -cnotmatch $uuid }).Count) { throw 'Expected the exact commissioned preflight Launcher, credential Secret, and trust ConfigMap UIDs.' }
    $registryScope = if ($noAnswer) { $retry.replacementScope } else { $retry.scope }
    if ($registryScope -cne $ReplacementScope -or $TenantId -cne $retry.tenant -or
        (@($retry.tenant,$retry.queue,$retry.workflow) -join '|') -cne ($fixture -join '|') -or
        $retry.workflowRevision -ne 1 -or $retry.platform -cne $image -or (!$successor -and $retry.postgresPod -cne '36740ce8-b923-4849-82e0-903180fd8c94') -or
        (!$manualNext -and !$platformFault -and !$noAnswer -and ($retry.runtime -cne '58de509d-1f5d-4838-ba43-fe9712ebaef8' -or $retry.generation -cne 'c2c322df-546c-40eb-b5c7-b6f559e7216a')) -or
        ($manualNext -and ($retry.runtime -cne '7950b76b-aef8-4841-a6e6-42348c914d6c' -or
            $retry.generation -cne 'cce296f7-b46e-4bf8-8fc8-cb0a5f72921d')) -or
        @($voiceUID,$retry.launcherUID,$retry.launcherCredentialUID,$retry.launcherTrustUID,$retry.runtime,$retry.generation |
            Where-Object { $_ -cnotmatch $uuid }).Count -or
        ($DeliveryBinding -and ($retry.binding -cnotmatch $uuid -or $DeliveryBinding -cne $retry.binding))) {
        throw 'Expected the exact commissioned 3.33 retry profile and stage identities.'
    }
}
if ((($ReplacementScope -ceq '333dec1601') -and ($TenantId -cne '4a2495a6-a6a1-4d3d-9015-582e245dfd47' -or
        ($DeliveryBinding -and $DeliveryBinding -cne '8e80eb1d-e619-45e3-951e-ddcef2c8cd35'))) -or
    ($PreviewManual333 -and !$manual333)) { throw 'Expected the commissioned 3.33 scope and exact delivery binding.' }
$postgresUID = if ($successor) { $retry.postgresPod } elseif ($manual333) { '36740ce8-b923-4849-82e0-903180fd8c94' } else { 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' }
$name = 'callback-station-bootstrap-' + [Guid]::NewGuid().ToString('N').Substring(0,10)
$profileRoot = '/callback-station-profile-tls'
$generation = if ($manualRetry) { $retry.generation } else { [Guid]::NewGuid().ToString() }
$roles = [ordered]@{
    V2_CALLBACK_ENROLLMENT_DB='v2_callback_enrollment_executor_local'
    V2_CALLBACK_BROWSER_BINDING_DB='v2_callback_browser_link_control'
    V2_CALLBACK_BROWSER_ACTIVATION_DB='v2_callback_browser_link_runtime'
    V2_CALLBACK_STATION_ACTIVATION_CLAIM_DB='v2_callback_station_service_executor'
    V2_CALLBACK_STATION_ACTIVATION_WITNESS_DB='v2_callback_station_witness'
}
$eager = @($roles.Values | Select-Object -First 2)
$lanes = @()
if ($DeliveryBinding) {
    $lanes = @(
        @('recipient','checkpoint','RECIPIENT_ACTIVATION_CHECKPOINT','v2_callback_park_witness',$false),
        @('recipient','eligibility','RECIPIENT_ACTIVATION_ELIGIBILITY','v2_callback_recipient_eligibility',$false),
        @('recipient','custodyWitness','RECIPIENT_ACTIVATION_CUSTODY_WITNESS','v2_callback_physical_custody_witness',$false),
        @('recipient','physicalTransfer','RECIPIENT_ACTIVATION_PHYSICAL_TRANSFER','v2_callback_physical_custody_transfer',$false),
        @('delivery','bridge','PHYSICAL_DELIVERY_BRIDGE','v2_callback_physical_bridge_grant_runtime_local',$true),
        @('delivery','native','PHYSICAL_DELIVERY_NATIVE','v2_callback_pickup_native_witness_local',$true),
        @('delivery','station','PHYSICAL_DELIVERY_STATION','v2_callback_pickup_station_media_local',$true),
        @('delivery','recipient','PHYSICAL_DELIVERY_RECIPIENT','v2_callback_pickup_recipient_media_local',$true),
        @('delivery','project','PHYSICAL_DELIVERY_PROJECT','v2_callback_pickup_physical_runtime_local',$true),
        @('park','proof','PHYSICAL_PARK','v2_callback_physical_park_proof_runtime_local',$true),
        # The tenant health check pings the Connected Broker pool.
        @('connected','broker','CONNECTED_ACTIVATION_BROKER','v2_callback_connected_broker_local',$true),
        @('end','worker','PHYSICAL_END_WORKER','v2_callback_physical_end_worker_local',$true),
        @('terminal','reporter','PHYSICAL_TERMINAL_REPORT','v2_callback_physical_terminal_report_runtime_local',$true),
        @('terminal','projector','PHYSICAL_TERMINAL_WRAP','v2_callback_physical_terminal_wrap_runtime_local',$true)
    )
    $roles = [ordered]@{}
    $eager = @(foreach ($lane in $lanes) { if ($lane[4]) { $lane[3] } })
    foreach ($lane in $lanes) { $roles["V2_CALLBACK_$($lane[2])_DB"] = $lane[3] }
    $name = 'callback-station-delivery-' + [Guid]::NewGuid().ToString('N').Substring(0,10)
    $profileRoot = '/callback-station-delivery-tls'
}
$roleSQL = (@($roles.Values | ForEach-Object { "'$_'" }) -join ',')
$created = [Collections.Generic.List[object]]::new()

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Exact local V2 Kubernetes command failed ($($args[0]))." }
}

function Json($Value) { ConvertTo-Json -InputObject $Value -Depth 45 -Compress }
function Decode([string] $Bytes) { [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($Bytes)) }

function Invoke-SQL([string] $SQL, [switch] $Sensitive) {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) {
        throw 'Expected the original installed local PostgreSQL pod.'
    }
    if ($Sensitive) {
        $SQL | & $kubectl @scope exec -i postgres-0 '--' env 'PGOPTIONS=-c jit=off -c join_collapse_limit=1 -c from_collapse_limit=1 -c work_mem=256kB' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 2>$null
    } else {
        $SQL | & $kubectl @scope exec -i postgres-0 '--' env 'PGOPTIONS=-c jit=off -c join_collapse_limit=1 -c from_collapse_limit=1 -c work_mem=256kB' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    }
    if ($LASTEXITCODE -ne 0) { throw 'Scoped Station bootstrap database operation failed.' }
}

function New-RandomBytes([int] $Length) {
    $bytes = [byte[]]::new($Length)
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    return ,$bytes
}

function Hex([byte[]] $Bytes) { ([BitConverter]::ToString($Bytes)).Replace('-','').ToLowerInvariant() }

function New-ScramVerifier([string] $Password) {
    $salt = New-RandomBytes 16
    $derive = [Security.Cryptography.Rfc2898DeriveBytes]::new($Password,$salt,4096,[Security.Cryptography.HashAlgorithmName]::SHA256)
    try { $salted = $derive.GetBytes(32) } finally { $derive.Dispose() }
    $hmac = [Security.Cryptography.HMACSHA256]::new($salted)
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $client = $hmac.ComputeHash([Text.Encoding]::ASCII.GetBytes('Client Key'))
        $stored = [Convert]::ToBase64String($sha.ComputeHash($client))
        $server = [Convert]::ToBase64String($hmac.ComputeHash([Text.Encoding]::ASCII.GetBytes('Server Key')))
        'SCRAM-SHA-256$4096:' + [Convert]::ToBase64String($salt) + '$' + $stored + ':' + $server
    } finally {
        $hmac.Dispose()
        $sha.Dispose()
        [Array]::Clear($salted,0,$salted.Length)
    }
}

function New-Resource([string] $Kind, [string] $ResourceName, $Data) {
    $resource = @{apiVersion='v1';kind=$Kind;immutable=$true;metadata=@{
        name=$ResourceName;namespace=$namespace;labels=@{'projectpoutine.version'='v2';'projectpoutine.callback-tenant'=$TenantId}
    }}
    $field = if ($Kind -ceq 'Secret') { 'stringData' } else { 'data' }
    $resource[$field] = $Data
    $uid = (Json $resource) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch '^[a-f0-9-]{36}$') { throw "Could not create $Kind/$ResourceName." }
    $collection = if ($Kind -ceq 'Secret') { 'secrets' } else { 'configmaps' }
    $created.Add(@{name=$ResourceName;collection=$collection;uid=$uid})
}

function Remove-CreatedResources {
    foreach ($item in $created) {
        $path = "/api/v1/namespaces/$namespace/$($item.collection)/$($item.name)"
        (Json @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$item.uid}}) |
            & $kubectl @scope delete --raw $path -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw "Exact credential cleanup failed for $($item.name)." }
    }
}

function Get-Platform {
    $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    if ($platform.metadata.uid -cne $platformUID -or $platform.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $platform.spec.replicas -ne 1 -or $platform.spec.template.spec.containers.Count -ne 1 -or
        $platform.spec.template.spec.containers[0].name -cne 'platform' -or $platform.spec.template.spec.containers[0].envFrom -or
        $platform.spec.template.spec.containers[0].image -cnotin @($oldImage,$image) -or
        ($diagnosticScope -and $platform.spec.template.spec.containers[0].image -cne $scopeImage)) {
        throw 'Expected the exact installed local tenant Platform deployment.'
    }
    $platform
}

function Set-Template($Target, $Expected, $Template) {
    $file = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString() + '.json')
    try {
        [IO.File]::WriteAllText($file,(Json @(
            @{op='test';path='/metadata/uid';value=$platformUID},
            @{op='test';path='/metadata/resourceVersion';value=$Target.metadata.resourceVersion},
            @{op='test';path='/spec/template';value=$Expected},
            @{op='replace';path='/spec/template';value=$Template}
        )))
        Kube patch deployment/platform-tenant --type=json --patch-file $file | Out-Host
    } finally {
        if (Test-Path -LiteralPath $file -PathType Leaf) { Remove-Item -LiteralPath $file }
    }
}

$bindingScope = if ($DeliveryBinding) {
    "EXISTS (SELECT FROM v2_voice.bindings WHERE generation='$DeliveryBinding' AND tenant_id='$TenantId' AND enabled AND NOT drained AND local_callback_offers AND local_callback_reservations) AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE generation<>'$DeliveryBinding' AND (enabled OR NOT drained))"
} else { 'NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)' }
$authorization = @"
SELECT current_user='v2_bootstrap' AND current_database()='poutine_v2'
  AND (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
  AND EXISTS (SELECT FROM v2_identity.tenants WHERE id='$TenantId' AND slug ~ '^callback332-[a-f0-9]{20}$')
  AND $bindingScope
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'));
"@
$sealed = "SELECT count(*)=$($roles.Count) AND bool_and(NOT rolcanlogin AND rolpassword IS NULL AND NOT (rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)) FROM pg_authid WHERE rolname IN ($roleSQL);"
if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Invoke-SQL $authorization) -cne 't' -or (Invoke-SQL $sealed) -cne 't') {
    throw 'Bootstrap requires a new synthetic callback tenant, idle local V2 voice and sealed actors.'
}
$target = Get-Platform
$preparedFromRecovered = $manualNext -and !$DeliveryBinding
$preparedFromCompleted = $platformFault -and !$faultRetry -and !$DeliveryBinding
$preparedFromFailedReady = $faultRetry -and !$DeliveryBinding
$preparedFromPlatformRetry = !$successor -and $noAnswer -and !$DeliveryBinding
$preparedFromCold = $successor -and !$DeliveryBinding
if ($preparedFromCold) {
    . (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')
    $source = Get-CallbackStationReplacementTransition $ReplacementScope
    $actual = Kube get pods -l 'app.kubernetes.io/name=platform-tenant' -o 'jsonpath={.items[*].metadata.uid}|{.items[*].metadata.ownerReferences[0].uid}'
    if ((Get-CallbackStationStandbyTemplateSHA $target.spec.template) -cne $source.platformSHA -or
        $actual -cne "$($source.platformPod)|$($source.platformReplicaSet)") { throw 'The neutral 06 predecessor changed.' }
}
$expectedReplacement = if ($preparedFromCold) { (Get-CallbackStationReplacementTransition $ReplacementScope).priorScope } elseif ($preparedFromPlatformRetry) { '333dec1605' } elseif ($preparedFromFailedReady) { '333dec1604' } elseif ($preparedFromCompleted) { '333dec1603' }
    elseif ($preparedFromRecovered) { '333dec1602' } else { $ReplacementScope }
if ([string]$target.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne [string]$expectedReplacement) {
    throw 'The bootstrap does not match the verified V2 replacement scope.'
}
if ($preparedFromRecovered -or $preparedFromCompleted -or $preparedFromFailedReady -or $preparedFromPlatformRetry) {
    . (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')
    $standbyBackup = if ($preparedFromPlatformRetry) { '.cache/platform-completed-fault-standby-333dec1605.json' }
        elseif ($preparedFromFailedReady) { '.cache/platform-failed-ready-standby-333dec1604.json' }
        elseif ($preparedFromCompleted) { '.cache/platform-completed-standby-333dec1603.json' }
        else { '.cache/platform-recovered-standby-333dec1602.json' }
    $backup = Get-Item -LiteralPath (Join-Path $root $standbyBackup) -Force
    if ($backup.PSIsContainer -or $backup.Length -gt 100000 -or ($backup.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'The original recovered standby template is unavailable.'
    }
    $original = [IO.File]::ReadAllText($backup.FullName) | ConvertFrom-Json
    $standby = New-CallbackStationPlatformStandby $original $expectedReplacement -RecoveredManual333:$preparedFromRecovered `
        -CompletedManual333:$preparedFromCompleted -FailedReadyPreflight:$preparedFromFailedReady `
        -CompletedPlatformPreflight333:$preparedFromPlatformRetry
    $actualSHA = Get-CallbackStationStandbyTemplateSHA $target.spec.template
    if ($actualSHA -cne (Get-CallbackStationStandbyTemplateSHA $standby)) {
        throw 'The exact Ready predecessor standby changed before bootstrap.'
    }
    if ($preparedFromFailedReady -or $preparedFromPlatformRetry) {
        $prior = Get-Callback333PlatformPreflightIdentity $expectedReplacement
        $platformIdentity = Kube get pods -l 'app.kubernetes.io/name=platform-tenant' -o 'jsonpath={.items[*].metadata.uid}|{.items[*].metadata.ownerReferences[0].uid}'
        if ($actualSHA -cne $prior.standbyPlatformTemplateSHA256 -or
            $platformIdentity -cne "$($prior.standbyPlatformPod)|$($prior.standbyPlatformReplicaSet)") {
            throw 'The pinned neutral predecessor standby Platform generation changed.'
        }
    }
}
$oldSettings = @{}
foreach ($entry in $target.spec.template.spec.containers[0].env) { $oldSettings[$entry.name] = $entry.value }
$switch = Kube get deployment voice-switch -o json | ConvertFrom-Json
$mount = @($switch.spec.template.spec.volumes | Where-Object name -CEQ 'callback-station-native')
if ($target.status.readyReplicas -ne 1 -or $target.status.observedGeneration -ne $target.metadata.generation -or
    $switch.status.readyReplicas -ne 1 -or $mount.Count -ne 1 -or
    $mount[0].secret.secretName -cnotmatch '^callback-station-native-[0-9a-f]{12}$') {
    throw 'Expected a default Platform tenant pod and a Ready commissioned native Station.'
}
function Assert-Manual333BootstrapBoundary {
    if (!$manual333) { return }
    $transition = Get-CallbackStationReplacementTransition $ReplacementScope
    $expectedPrior = if ($eleventh) { '333dec1610' } elseif ($tenth) { '333dec1609' } elseif ($ninth) { '333dec1608' } elseif ($retry08) { '333dec1607' } elseif ($successor) { '333dec1606' } elseif ($noAnswer) { '333dec1605' } elseif ($faultRetry) { '333dec1604' } elseif ($platformFault) { '333dec1603' } elseif ($manualNext) { '333dec1602' } else { '333dec1601' }
    if (!$transition -or !$transition.historyFiles -or ($manualRetry -and $transition.priorScope -cne $expectedPrior) -or
        ($manualNext -and 'Read-Callback333RecoveredPhysicalPair.sql' -cnotin $transition.historyFiles) -or
        ($platformFault -and 'Read-Callback333CompletedManual.sql' -cnotin $transition.historyFiles)) {
        throw 'The commissioned 3.33 predecessor history is unavailable.'
    }
    $histories = @($transition.historyFiles | ForEach-Object { [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)) }) -join "`n"
    $result = @(Invoke-SQL $histories)
    $expectedPod = if ($manualRetry) { $voiceUID }
        elseif ($DeliveryBinding) { '790214a7-6fa0-49bf-9b3e-a2099d638036' } else { '01be6f2d-0588-4c13-9837-ae926a33bf7b' }
    $queue = if ($manualRetry) { $retry.queue } else { '77b1273a-89be-4ecc-91a3-1bc90167a058' }
    $workflow = if ($manualRetry) { $retry.workflow } else { '7a5775ff-b22c-41ab-a16d-3d4fa86eecee' }
    $policyCount = if ($eleventh) { 10 } elseif ($tenth) { 9 } elseif ($ninth) { 8 } elseif ($retry08) { 7 } elseif ($successor) { 6 } elseif ($noAnswer) { 5 } elseif ($faultRetry) { 4 } elseif ($platformFault) { 3 } elseif ($manualNext) { 2 } else { 1 }
    $policyCheck = if ($manualRetry) { @"
    (SELECT count(*) FROM v2_voice.callback_local_deferral_policy)=$policyCount
    AND EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy WHERE
        (tenant_id,queue_id,binding,customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults)=
        ('4a2495a6-a6a1-4d3d-9015-582e245dfd47','77b1273a-89be-4ecc-91a3-1bc90167a058','8e80eb1d-e619-45e3-951e-ddcef2c8cd35',1,3,5,3))
"@ } else { 'NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy)' }
    if ($manualNext -or $platformFault -or $noAnswer) {
        $policyCheck += @"
    AND EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy WHERE
        (tenant_id,queue_id,binding,customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults)=
        ('1248ef6c-2b59-4a36-b496-772549d4ac45','2657b2fa-2ca7-47d3-89a5-8284f88a9b9b','29a3e4f4-f570-469b-a58c-9297babc6184',1,3,5,3))
"@
    }
    if ($platformFault -or $noAnswer) {
        $policyCheck += @"
    AND EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy WHERE
        (tenant_id,queue_id,binding,customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults)=
        ('3a02c610-cf7d-4d2e-b376-aef696e5f9fd','1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4','4d0c3643-2e38-4eb6-aa4d-c51140e3f5ed',1,3,5,3))
"@
        if ($faultRetry -or $noAnswer) {
            $oldProof = (& (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -FailedReadyPreflight -ProofOnly -RetainedHistory:$successor).Trim().TrimEnd(';')
            $policyCheck += @"
    AND ($oldProof)
    AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation)=
        ('ca715421-25df-4076-9a3e-359b29984e04','1b4eee28-0d0d-4ea7-ad15-1e3462f3de46') AND NOT enabled AND drained)
"@
        }
        if ($noAnswer) {
            $prior = if ($eleventh) { Get-Callback333TenthIdentity } elseif ($tenth) { Get-Callback333NinthIdentity } elseif ($ninth) { Get-Callback333RetryIdentity } elseif ($retry08) { Get-Callback333SuccessorIdentity } elseif ($successor) { Get-Callback333NoAnswerIdentity } else { Get-Callback333PlatformPreflightIdentity '333dec1605' }
            $priorProof = if ($eleventh) { Get-Callback333EleventhProof } elseif ($tenth) { Get-Callback333TenthProof } elseif ($ninth) { Get-Callback333NinthProof } elseif ($retry08) { Get-Callback333RetryProof } elseif ($successor) { Get-Callback333SuccessorProof } else { (& (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -AcceptanceScope '333dec1605' `
                -EvidencePath $PredecessorEvidencePath -ProofOnly).Trim().TrimEnd(';') }
            $policyCheck += @"
    AND ($priorProof)
    AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation)=('$($prior.tenant)','$($prior.binding)') AND NOT enabled AND drained)
    AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
        AND NOT rolcanlogin AND rolpassword IS NULL)=3
"@
            if ($ninth) {
                $archived = "(tenant_id,attempt_id,runtime_id) IN (
                    ('c7f6483a-b1a1-42fe-8e0e-823160274055','d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b','96fc19eb-f513-4bf6-af0b-70aa1b6ee287'),
                    ('f4a62238-19d4-418c-9228-cf6876564821','c792676c-9c82-43cc-8abb-ebec8e604f09','0975fa9e-4ad2-4131-b470-39b14d312fb9')"
                $count = 2
                if ($tenth) {
                    $archived += ",('c0992620-b20f-491d-9cc2-783e89778a4e','ca60efd2-2bae-4d4f-bac8-38b4436449f2','8f309fc0-c0c8-4d42-821d-10e6a987d5da')"
                    $count++
                }
                if ($eleventh) {
                    $archived += ",('$($prior.tenant)','c0966594-35ab-43ab-9636-e1a156fcd6e8','$($prior.runtime)')"
                    $count++
                }
                $archived += ')'
                $policyCheck += @"
    AND (SELECT count(*)=$($count*2) AND count(DISTINCT attempt_id)=$count AND bool_and(NOT enabled AND $archived)
         FROM v2_voice.callback_local_no_answer_receipt_registry)
    AND (SELECT count(*)=$count AND count(DISTINCT attempt_id)=$count AND bool_and(NOT enabled AND $archived)
         FROM v2_voice.callback_local_no_answer_apply_registry)
"@
            } elseif ($retry08) {
                $policyCheck += @"
    AND (SELECT count(*)=2 AND bool_and(NOT enabled AND (tenant_id,attempt_id,runtime_id)=
         ('$($prior.tenant)','d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b','$($prior.runtime)'))
         FROM v2_voice.callback_local_no_answer_receipt_registry)
    AND (SELECT count(*)=1 AND bool_and(NOT enabled AND (tenant_id,attempt_id,runtime_id)=
         ('$($prior.tenant)','d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b','$($prior.runtime)'))
         FROM v2_voice.callback_local_no_answer_apply_registry)
"@
            } else {
                $policyCheck += ' AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry) AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry)'
            }
        }
        $login = Kube get secret "callback332-acceptance-login-$ReplacementScope" -o `
            'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-replacement}|{.metadata.deletionTimestamp}'
        if ($login -cne "$($retry.loginSecretUID)|true|$ReplacementScope|" -or
            (Invoke-SQL "BEGIN READ ONLY; SET LOCAL jit=off; SET LOCAL join_collapse_limit=1; SELECT $policyCheck; ROLLBACK;") -cne 't') {
            throw 'The exact Platform preflight login Secret or unchanged predecessor policies are unavailable.'
        }
    }
    $route = [string](Kube get configmap voice-route-config -o 'jsonpath={.data.generation}')
    if (($result -join '|') -cne ((@('t') * $transition.historyFiles.Count) -join '|')) { throw 'The exact retired predecessor histories changed.' }
    if (($DeliveryBinding -and $route -cne $DeliveryBinding) -or (!$DeliveryBinding -and $route)) {
        throw 'The exact 3.33 bootstrap route changed.'
    }
    if ((Kube get pod -l 'app.kubernetes.io/name=voice-switch' -o 'jsonpath={.items[*].metadata.uid}') -cne $expectedPod) {
        throw 'The exact 3.33 bootstrap Voice Pod changed.'
    }
    if ($DeliveryBinding -and (Invoke-SQL @"
SET jit=off; SET join_collapse_limit=1;
SELECT EXISTS (SELECT FROM v2_voice.bindings b JOIN v2_voice.workflow_bindings w USING (tenant_id,queue_id)
  WHERE (b.tenant_id,b.generation,b.queue_id,w.binding,w.workflow_id,w.revision)=
    ('$TenantId','$DeliveryBinding','$queue','$DeliveryBinding','$workflow',1)
  AND b.enabled AND b.media_enabled AND b.browser_enabled AND NOT b.drained AND w.callback_enabled)
AND $policyCheck
AND (SELECT count(*) FROM v2_voice.bindings WHERE enabled)=1;
"@) -cne 't') {
        throw 'The exact fresh 3.33 workflow binding changed.'
    }
    $check = @('exec','deployment/callback-deferral','-c','worker','--','/callbackdeferral','--check')
    Kube @check | Out-Null
}
Assert-Manual333BootstrapBoundary
$runtime = Decode (Kube get secret $mount[0].secret.secretName -o 'jsonpath={.data.station-qa-runtime}')
if ($runtime -cnotmatch '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$') { throw 'Commissioned Station runtime is invalid.' }
if ($manualRetry) {
    $voicePod = Kube get pods -l 'app.kubernetes.io/name=voice-switch' -o 'jsonpath={.items[0].metadata.name}|{.items[0].metadata.uid}'
    $voiceIdentity = $voicePod -split '\|'
    if ($runtime -cne $retry.runtime -or $voiceIdentity.Count -ne 2 -or $voiceIdentity[1] -cne $voiceUID -or
        (Kube exec $voiceIdentity[0] -c voice-switch '--' /bin/cat /voice-runtime/station-qa-runtime) -cne $retry.runtime) {
        throw 'The 3.33 retry native Secret and running Voice runtime do not match.'
    }
    if ($platformFault -or $noAnswer) {
        $nativeUID = Kube get secret $mount[0].secret.secretName -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.deletionTimestamp}'
        $liveVoice = Kube get pod $voiceIdentity[0] -o json | ConvertFrom-Json
        $liveSwitch = @($liveVoice.status.containerStatuses | Where-Object name -CEQ 'voice-switch')
        $preRekeyImage = if ($successor) { $retry.voice } elseif ($faultRetry -or $noAnswer) { 'docker.io/projectpoutine-v2/voice@sha256:542cb0c2a2a00d2f1ed0f410b82c8e3f40b78287b7afaa7f52ec77bf3da5f811' }
            else { 'docker.io/projectpoutine-v2/voice@sha256:666a518fb8524c263ad2820ab720368db8f93cbb5984623a29ce45ecd558d678' }
        if ($mount[0].secret.secretName -cne $retry.nativeSecret -or $retry.nativeSecretUID -cnotmatch $uuid -or
            $nativeUID -cne "$($retry.nativeSecretUID)|true|" -or $liveVoice.metadata.uid -cne $voiceUID -or
            $liveVoice.metadata.deletionTimestamp -or $liveVoice.spec.nodeName -cne "$context-server-0" -or
            $retry.predecessorVoiceImage -cne $preRekeyImage -or
            $liveSwitch.Count -ne 1 -or !$liveSwitch[0].ready -or $liveSwitch[0].imageID -cne $retry.predecessorVoiceImage -or
            ($switch.spec.template.spec.containers | Where-Object name -CEQ 'voice-switch').image -cne $retry.predecessorVoiceImage) {
            throw 'The exact immutable preflight native Secret or pinned pre-rekey Voice image changed.'
        }
        if ($noAnswer) {
            $prior = if ($eleventh) { Get-Callback333TenthIdentity } elseif ($tenth) { Get-Callback333NinthIdentity } elseif ($ninth) { Get-Callback333RetryIdentity } elseif ($retry08) { Get-Callback333SuccessorIdentity } elseif ($successor) { Get-Callback333NoAnswerIdentity } else { Get-Callback333PlatformPreflightIdentity '333dec1605' }
            $native = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $voiceUID `
                -RolloutScope $prior.rollout -GuardedPredecessor -ReplacementScope $ReplacementScope | ConvertFrom-Json
            $expectedCore = if ($DeliveryBinding) { $retry.deliveryVoiceCore } else { $retry.preparedCore }
            if ($native.voicePod -cne $voiceUID -or $native.core -cne $expectedCore -or $native.configUID -cne $retry.predecessorSipUID -or
                $native.sha256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de') {
                throw 'The exact 06 prepared Voice core or previously restored healthy guard changed.'
            }
        }
    }
}
if ($DeliveryBinding) {
    if ($oldSettings.V2_CALLBACK_ENROLLMENT_TENANT -cne $TenantId -or
        $oldSettings.V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME -cne $runtime -or
        $oldSettings.V2_CALLBACK_STATION_ACTIVATION_PROFILE -cne 'installed-local' -or
        $oldSettings.ContainsKey('V2_CALLBACK_PHYSICAL_DELIVERY_PROFILE') -or
        ($manualRetry -and $oldSettings.V2_CALLBACK_ENROLLMENT_GENERATION -cne $retry.generation) -or
        ($noAnswer -and @($oldSettings.Keys -cmatch '^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER)').Count) -or
        (($faultRetry -or $noAnswer) -and ($retry.bootstrapPlatformPod -cnotmatch $uuid -or
            (Kube get pod -l 'app.kubernetes.io/name=platform-tenant' -o 'jsonpath={.items[*].metadata.uid}') -cne $retry.bootstrapPlatformPod)) -or
        (Kube get configmap voice-route-config -o 'jsonpath={.data.generation}') -cne $DeliveryBinding) {
        throw 'Delivery requires the exact installed Station bootstrap and its synthetic route.'
    }
    $generation = $oldSettings.V2_CALLBACK_ENROLLMENT_GENERATION
} elseif (@($oldSettings.Keys -cmatch '^(V2_CALLBACK_|VOICE_CALLBACK_)').Count) {
    throw 'Enrollment bootstrap requires the default tenant profile.'
}
$launcherArgs = if ($ReplacementScope) { @{ReplacementScope=$ReplacementScope;TenantId=$TenantId} } else { @{} }
if ($noAnswer) { $launcherArgs.PredecessorEvidencePath = $PredecessorEvidencePath }
if ($manual333) {
    $launcherArgs.ExpectedLauncherUID = if ($manualRetry) { $retry.launcherUID } else { '9173191b-f2ca-4adb-82b4-007fefee9f09' }
}
$trust = & (Join-Path $PSScriptRoot 'Install-CallbackStationLauncher.ps1') -Readback @launcherArgs
if ($manual333) {
    $expectedCredential = if ($manualRetry) { $retry.launcherCredentialUID } else { 'e35e09ca-edd3-48c9-8474-fbf106a1a808' }
    $expectedTrust = if ($manualRetry) { $retry.launcherTrustUID } else { '810b856f-e61f-407a-b1b3-549ab695ad14' }
    if ($trust.credentialSecretUID -cne $expectedCredential -or $trust.trustConfigMapUID -cne $expectedTrust) {
        throw 'The commissioned launcher trust objects changed.'
    }
}
$launcherName = if ($ReplacementScope) { "station-enrollment-launcher-$ReplacementScope" } else { 'station-enrollment-launcher' }
$launcher = Kube get configmap $launcherName -o json | ConvertFrom-Json
if (!$launcher.immutable -or $launcher.data.'client-leaf.sha256' -cnotmatch '^[0-9a-f]{64}$' -or
    !$launcher.data.'client-ca.crt') { throw 'Station enrollment launcher trust is unavailable.' }
$receipt = (Invoke-SQL 'SELECT concat_ws(''|'',wrapper_sha256,preparation_sha256,promotion_sha256) FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1;') -split '\|'
if ($receipt.Count -ne 3 -or @($receipt -cnotmatch '^[0-9a-f]{64}$').Count) { throw 'Installed enrollment receipt is invalid.' }
if ($PreviewManual333) {
    if ($platformFault -or $noAnswer) {
        $scopeSuffix = $ReplacementScope.Substring(8)
        if ($DeliveryBinding) { Write-Output "Verified the exact $scopeSuffix Platform delivery profile preview and sealed actor roles." }
        else { Write-Output "Verified the exact unbound $scopeSuffix Platform bootstrap preview and sealed actor roles." }
    } else { Write-Output 'Verified the exact unbound 3.33 bootstrap and sealed actor roles.' }
    return
}

$ingress = @{ca=(Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}');leaf=(Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}')}
$go = (Get-Command go.exe).Source
Push-Location $root
try {
    $env:GOCACHE = Join-Path $root '.cache/go-build'
    $mode = if ($DeliveryBinding) { 'delivery' } else { 'workers' }
    $workerJSON = (Json $ingress) | & $go run -buildvcs=false ./cmd/callbackstationpki $mode
    if ($LASTEXITCODE -ne 0) { throw 'Scoped Browser and Station PKI generation failed.' }
    $workers = $workerJSON | ConvertFrom-Json
} finally { Pop-Location }
if ($workers.serverSha256 -cne $launcher.data.'server-leaf.sha256') {
    throw 'Generated worker identity does not match the installed ingress.'
}

$credentialData = @{}
$verifiers = @{}
foreach ($key in $roles.Keys) {
    $password = Hex (New-RandomBytes 32)
    $role = $roles[$key]
    $credentialData[$key] = "postgres://${role}:$password@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
    if ($role -cin $eager) { $verifiers[$role] = New-ScramVerifier $password }
}
$literal = [ordered]@{
    VOICE_CALLBACK_BROWSER_PENDING_ENABLED='true'
    V2_CALLBACK_ENROLLMENT_PROFILE='installed-local'
    V2_CALLBACK_ENROLLMENT_TENANT=$TenantId
    V2_CALLBACK_ENROLLMENT_GENERATION=$generation
    V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS='true'
    V2_CALLBACK_ENROLLMENT_CLIENT_CA="$profileRoot/enrollment.crt"
    V2_CALLBACK_ENROLLMENT_LEAF_SHA256=$launcher.data.'client-leaf.sha256'
    V2_CALLBACK_ENROLLMENT_WRAPPER_SHA256=$receipt[0]
    V2_CALLBACK_ENROLLMENT_PREPARATION_SHA256=$receipt[1]
    V2_CALLBACK_ENROLLMENT_PROMOTION_SHA256=$receipt[2]
    V2_CALLBACK_BROWSER_BINDING_PROFILE='installed-local'
    V2_CALLBACK_BROWSER_ACTIVATION_PROFILE='installed-local'
    V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME=$runtime
    V2_CALLBACK_BROWSER_ACTIVATION_CLIENT_CA="$profileRoot/browser.crt"
    V2_CALLBACK_BROWSER_ACTIVATION_LEAF_SHA256=$workers.browserAdapter.clientSha256
    V2_CALLBACK_STATION_ACTIVATION_PROFILE='installed-local'
    V2_CALLBACK_STATION_ACTIVATION_CLIENT_CA="$profileRoot/station.crt"
    V2_CALLBACK_STATION_ACTIVATION_CLAIM_LEAF_SHA256=$workers.claim.clientSha256
    V2_CALLBACK_STATION_ACTIVATION_WITNESS_LEAF_SHA256=$workers.witness.clientSha256
}
$clientRoots = @{'enrollment.crt'=$launcher.data.'client-ca.crt';'browser.crt'=$workers.browserIssuer;'station.crt'=$workers.stationIssuer}
$identities = @{'browser'=$workers.browserAdapter;'claim'=$workers.claim;'witness'=$workers.witness}
if ($DeliveryBinding) {
    $release = (Invoke-SQL 'SELECT concat_ws(''|'',wrapper_sha256,inputs_sha256) FROM v2_voice.callback_sealed_physical_install WHERE version=1;') -split '\|'
    $nativePublic = Kube exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/voicewatch station-recipient-admission-public-key
    if ($release.Count -ne 2 -or @($release -cnotmatch '^[a-f0-9]{64}$').Count -or $nativePublic -cnotmatch '^[a-f0-9]{64}$') {
        throw 'The installed physical receiver receipt or native verification key is unavailable.'
    }
    $literal = [ordered]@{
        V2_CALLBACK_RECIPIENT_ACTIVATION_PROFILE='installed-local'
        V2_CALLBACK_RECIPIENT_ACTIVATION_CA="$profileRoot/recipient.crt"
        V2_CALLBACK_PHYSICAL_DELIVERY_PROFILE='installed-local'
        V2_CALLBACK_PHYSICAL_DELIVERY_CA="$profileRoot/delivery.crt"
        V2_CALLBACK_PHYSICAL_PARK_PROFILE='installed-local'
        V2_CALLBACK_PHYSICAL_PARK_CA="$profileRoot/park.crt"
        V2_CALLBACK_CONNECTED_ACTIVATION_PROFILE='installed-local'
        V2_CALLBACK_CONNECTED_ACTIVATION_BROKER_CA="$profileRoot/connected.crt"
        V2_CALLBACK_PHYSICAL_END_PROFILE='installed-local'
        V2_CALLBACK_PHYSICAL_END_CLIENT_CA="$profileRoot/end.crt"
        V2_CALLBACK_PHYSICAL_END_WRAPPER_SHA256=$release[0]
        V2_CALLBACK_PHYSICAL_END_INPUTS_SHA256=$release[1]
        V2_CALLBACK_PHYSICAL_TERMINAL_PROFILE='installed-local'
        V2_CALLBACK_PHYSICAL_TERMINAL_CLIENT_CA="$profileRoot/terminal.crt"
        V2_CALLBACK_PHYSICAL_TERMINAL_NATIVE_KEY=$nativePublic
        V2_CALLBACK_PHYSICAL_TERMINAL_WRAPPER_SHA256=$release[0]
        V2_CALLBACK_PHYSICAL_TERMINAL_INPUTS_SHA256=$release[1]
        V2_CALLBACK_PHYSICAL_OWNER_PROFILE='installed-local'
    }
    foreach ($group in @('DELIVERY','PARK','END','TERMINAL')) {
        $literal["V2_CALLBACK_PHYSICAL_${group}_TENANT"] = $TenantId
        $literal["V2_CALLBACK_PHYSICAL_${group}_RUNTIME"] = $runtime
    }
    $identities = @{}
    $clientRoots = @{}
    foreach ($lane in $lanes) {
        $group = $workers.groups.($lane[0])
        $identity = $group.identities.($lane[1])
        $clientRoots["$($lane[0]).crt"] = $group.issuer
        $identities["$($lane[0])-$($lane[1].ToLowerInvariant())"] = $identity
        if ($lane[0] -cne 'end') { $literal["V2_CALLBACK_$($lane[2])_LEAF_SHA256"] = $identity.clientSha256 }
    }
}
if (@($identities.Values | Where-Object { $_.clientSha256 -cnotmatch '^[a-f0-9]{64}$' }).Count -or
    @($clientRoots.Values | Where-Object { $_ -cnotmatch '^-----BEGIN CERTIFICATE-----' }).Count) {
    throw 'The generated Station actor lanes are incomplete.'
}
$candidate = Json $target.spec.template | ConvertFrom-Json
if ($preparedFromCold) {
    $candidate.metadata.annotations.'projectpoutine.station-replacement' = $ReplacementScope
    $candidate.metadata.annotations.PSObject.Properties.Remove('projectpoutine.station-completed-no-answer-standby')
}
if ($preparedFromRecovered -or $preparedFromCompleted -or $preparedFromFailedReady -or $preparedFromPlatformRetry) {
    $candidate.metadata.annotations.'projectpoutine.station-replacement' = $ReplacementScope
    $standbyMarker = if ($preparedFromPlatformRetry) { 'projectpoutine.station-completed-platform-standby' }
        elseif ($preparedFromFailedReady) { 'projectpoutine.station-failed-ready-standby' }
        elseif ($preparedFromCompleted) { 'projectpoutine.station-completed-standby' } else { 'projectpoutine.station-recovered-standby' }
    $candidate.metadata.annotations.PSObject.Properties.Remove($standbyMarker)
}
$container = $candidate.spec.containers[0]
$container.image = $image
foreach ($entry in $literal.GetEnumerator()) { $container.env += [pscustomobject]@{name=$entry.Key;value=$entry.Value} }
foreach ($key in $roles.Keys) {
    $container.env += [pscustomobject]@{name=$key;valueFrom=@{secretKeyRef=@{name=$name;key=$key}}}
}
$container.volumeMounts += [pscustomobject]@{name=$name;mountPath=$profileRoot;readOnly=$true}
$candidate.spec.volumes += [pscustomobject]@{name=$name;configMap=@{name=$name;defaultMode=292}}
$rolesOpened = $false
$patched = $false
$sqlTag = '$station_bootstrap$'
try {
    New-Resource 'Secret' $name $credentialData
    New-Resource 'ConfigMap' $name $clientRoots
    foreach ($lane in $identities.Keys) {
        $tls = @{}
        foreach ($element in $identities[$lane].tls.PSObject.Properties) { $tls[$element.Name] = Decode $element.Value }
        New-Resource 'Secret' "$name-$lane" $tls
    }
    $changes = @($eager | ForEach-Object { "ALTER ROLE $_ LOGIN PASSWORD '$($verifiers[$_])';" }) -join [char]10
    $check = $sealed.TrimEnd(';')
    Invoke-SQL @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SELECT pg_advisory_xact_lock(963634);
DO $sqlTag
BEGIN
  IF NOT ($check) THEN RAISE EXCEPTION 'Station actors changed during bootstrap'; END IF;
END
$sqlTag;
$changes
COMMIT;
"@ -Sensitive | Out-Null
    $rolesOpened = $true
    if ((Invoke-SQL $authorization) -cne 't') { throw 'Installed Station bootstrap scope changed.' }
    Set-Template (Get-Platform) $target.spec.template $candidate
    $patched = $true
    Kube rollout status deployment/platform-tenant --timeout=40s | Out-Host
    $after = Get-Platform
    $pods = @((Kube get pods -l app.kubernetes.io/name=platform-tenant -o json | ConvertFrom-Json).items |
        Where-Object { !$_.metadata.deletionTimestamp })
    if ($after.status.readyReplicas -ne 1 -or $after.status.observedGeneration -ne $after.metadata.generation -or
        $pods.Count -ne 1 -or !$pods[0].status.containerStatuses[0].ready -or $pods[0].status.containerStatuses[0].imageID -cne $image) {
        throw 'The scoped installed Platform profile did not become Ready.'
    }
    if ($noAnswer -and ($after.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne $ReplacementScope -or
        $pods[0].metadata.annotations.'projectpoutine.station-replacement' -cne $ReplacementScope)) {
        throw 'The Ready 06 Platform did not adopt its exact replacement annotation.'
    }
    Assert-Manual333BootstrapBoundary
    [pscustomobject]@{tenant=$TenantId;generation=$generation;runtime=$runtime;credentialScope=$name;platformPod=$pods[0].metadata.uid}
} catch {
    $failure = $_
    $current = Get-Platform
    if ($patched -or @($current.spec.template.spec.volumes | Where-Object name -CEQ $name).Count) {
        Set-Template $current $candidate $target.spec.template
        Kube rollout status deployment/platform-tenant --timeout=40s | Out-Host
    }
    if ($rolesOpened) {
        $owned = @($eager | ForEach-Object { "(rolname='$_' AND rolpassword='$($verifiers[$_])' AND rolcanlogin)" }) -join ' OR '
        $close = @($eager | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join [char]10
        Invoke-SQL @"
BEGIN;
SELECT pg_advisory_xact_lock(963634);
DO $sqlTag
BEGIN
  IF (SELECT count(*) FROM pg_authid WHERE $owned) <> $($eager.Count) THEN RAISE EXCEPTION 'Station actors changed during rollback'; END IF;
END
$sqlTag;
$close
COMMIT;
"@ -Sensitive | Out-Null
    }
    Remove-CreatedResources
    throw $failure
}
