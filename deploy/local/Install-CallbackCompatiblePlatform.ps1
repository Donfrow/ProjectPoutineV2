[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $MigrationSHA256,
    [switch] $ReceiverCandidate,
    [switch] $ConfirmedBindCandidate,
    [switch] $CompletionCandidate,
    [switch] $StationActivationCandidate
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=70s')
$old = 'docker.io/projectpoutine-v2/platform@sha256:fd299966dbf8fd6891024348bf8b3288affe14eee4a3487899b6f10d9d06ffed'
$candidate = 'docker.io/projectpoutine-v2/platform@sha256:b253efe185686afc2e54d0f8e1fad13ed1b7805e263f72b4e8f8056915c46a2e'
if (@($ReceiverCandidate,$ConfirmedBindCandidate,$CompletionCandidate,$StationActivationCandidate | Where-Object { $_ }).Count -gt 1) {
    throw 'Specify one exact Platform release.'
}
if ($ReceiverCandidate) {
    $old = $candidate
    $candidate = 'docker.io/projectpoutine-v2/platform@sha256:1940479dbbbffac7d788c7a3f49b46383fc0d8aa6917b29f1b54f8c9cf2f8086'
}
if ($ConfirmedBindCandidate) {
    $old = 'docker.io/projectpoutine-v2/platform@sha256:1940479dbbbffac7d788c7a3f49b46383fc0d8aa6917b29f1b54f8c9cf2f8086'
    $candidate = 'docker.io/projectpoutine-v2/platform@sha256:e097c13b031ec8bc49a5b6d74d14446e943cc8103b596352536d3fee406c0f59'
}
if ($CompletionCandidate) {
    $old = 'docker.io/projectpoutine-v2/platform@sha256:e097c13b031ec8bc49a5b6d74d14446e943cc8103b596352536d3fee406c0f59'
    $candidate = 'docker.io/projectpoutine-v2/platform@sha256:76d32f32400bd10803dda46cb648ac298dd03020d0b72a6933cf562888356cb8'
}
if ($StationActivationCandidate) {
    $old = 'docker.io/projectpoutine-v2/platform@sha256:76d32f32400bd10803dda46cb648ac298dd03020d0b72a6933cf562888356cb8'
    $candidate = 'docker.io/projectpoutine-v2/platform@sha256:8d2312a710a199f422dc12b01c3f4e680e5470a2fbc36809f93b70880ed3dca9'
}
$names = @('platform-system','platform-tenant')
$original = @{}
$patched = [Collections.Generic.List[string]]::new()
$patchFile = Join-Path $root ('bin/projectpoutine-v2/platform-compat-patch-' + [Guid]::NewGuid().ToString('N') + '.json')

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped local V2 Kubernetes command failed.' }
}

function Invoke-InstalledRead([string] $Sql) {
    Kube exec postgres-0 '--' psql -XqAt -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c "BEGIN READ ONLY; $Sql COMMIT;"
}

function Get-ExactDeployment([string] $Name, [string] $Image) {
    $d = (Kube get deployment $Name -o json) | ConvertFrom-Json
    $containers = @($d.spec.template.spec.containers)
    $unavailable = [string]$d.spec.strategy.rollingUpdate.maxUnavailable
    $surge = [string]$d.spec.strategy.rollingUpdate.maxSurge
    if ($d.metadata.labels.'projectpoutine.version' -cne 'v2' -or $containers.Count -ne 1 -or $containers[0].name -cne 'platform' -or
        ($Image -and $containers[0].image -cne $Image) -or $containers[0].imagePullPolicy -cne 'Never' -or
        $d.spec.replicas -ne 1 -or $d.spec.strategy.type -cne 'RollingUpdate' -or $unavailable -cnotin @('0','25%') -or $surge -cnotin @('1','25%') -or
        @($containers[0].env | Where-Object { $_.name -match 'V2_CALLBACK|VOICE_CALLBACK|PHYSICAL_END' }).Count -or $containers[0].envFrom) {
        throw "$Name does not satisfy the pinned default-off rolling deployment contract."
    }
    return $d
}

function Assert-VoiceIdle {
    $busy = Invoke-InstalledRead @'
SELECT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
    OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
    OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'));
'@
    if ($busy -cne 'f') { throw 'Active V2 voice or callback work prevents overlapping Platform replicas.' }
}

function Get-StationReleaseVoicePod {
    $route = Kube get configmap/voice-route-config --ignore-not-found -o json
    if ($route -and (($route -join "`n") | ConvertFrom-Json).data.generation) { throw 'A V2 voice route is enabled.' }
    $channels = Kube exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    if ($channels -notcontains '0 total.') { throw 'The V2 switch has active channels.' }
    $pods = @(((Kube get pods -l 'app.kubernetes.io/name=voice-switch' -o json) | ConvertFrom-Json).items)
    $pin = 'docker.io/projectpoutine-v2/voice@sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'
    if ($pods.Count -ne 1 -or $pods[0].metadata.deletionTimestamp -or $pods[0].status.containerStatuses.Count -ne 3 -or
        @($pods[0].status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $pin }).Count) {
        throw 'The protected voice pod or its image IDs differ from the qualified baseline.'
    }
    return $pods[0].metadata.uid
}

function Get-StationReleaseCanary {
    $directory = Join-Path $root 'bin/projectpoutine-v2/callback-332-station-activation-candidate-r2'
    $pins = @{
        'Run-PostStationActivationPlatformCanary.ps1'='B44EF0F945BE330210B53C6FE30D3BC9B336A3BEB40DD5CBBEB195E09FCE3E9F'
        'canary-smoke.cjs'='3377C7EA7C543E3344394E161A72DA181EB5222E24391A2F647B55B49F8795E9'
        'voice-admission-independent-qa.cjs'='02E895D4513D61C0220FB4BE4D820C548EB66177F57BF98AB29DDD2802653AA0'
    }
    foreach ($file in $pins.Keys) {
        if ((Get-FileHash -LiteralPath (Join-Path $directory $file)).Hash -cne $pins[$file]) {
            throw 'The post-rollout Station image canary differs from its reviewed inputs.'
        }
    }
    return Join-Path $directory 'Run-PostStationActivationPlatformCanary.ps1'
}

function Assert-ReceiverRelease {
    if (!$ReceiverCandidate -and !$ConfirmedBindCandidate -and !$CompletionCandidate -and !$StationActivationCandidate) { return }
    $installer = Join-Path $PSScriptRoot 'Install-CallbackReceiverReadiness.ps1'
    if ((Get-FileHash -LiteralPath $installer).Hash.ToLowerInvariant() -cne 'dcaf3bc4ac43c45590f023753d8eba775c3ffce6e87707a8f25136993da9c52d') {
        throw 'Installed receiver readiness reader differs from the reviewed wrapper.'
    }
    & $installer -RendererSHA256 f30ea69900f8e53e33da21f813e2fe2eb97e5c25074ce4137e1dfc430ccb28d2 -WrapperSHA256 9b500e1454be9182e14262f4161f594c799ede5b7a8543e290b15d524a811afa -Readback
    if ($ConfirmedBindCandidate -or $CompletionCandidate -or $StationActivationCandidate) {
        $confirmed = Invoke-InstalledRead @'
SELECT EXISTS (SELECT FROM v2_voice.callback_sealed_browser_binding_install
    WHERE (version,wrapper_sha256,epoch_sha256,catalog_sha256)=(1,
        'b629c8d39bcf7acfe513ca4026eda30d0839a0a2504ee4973507f11cfef8fa60',
        '80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d',
        'c6653606727a8d2d0b2e240c42df64bedf6c88d4be21533d3efbe0124bbbad2b'))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_promotions)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_station_links)
    AND NOT EXISTS (SELECT FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_control','v2_callback_browser_link_runtime')
        AND (rolcanlogin OR rolpassword IS NOT NULL));
'@
        if ($confirmed -cne 't') { throw 'The exact sealed Browser binding baseline did not match.' }
    }
    if ($CompletionCandidate -or $StationActivationCandidate) {
        $delivery = Invoke-InstalledRead @'
SELECT EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install
    WHERE (version,wrapper_sha256,checks_sha256,guard_sha256)=(1,
        '4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d',
        '230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6',
        '92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261'))
    AND NOT EXISTS (SELECT FROM pg_authid WHERE starts_with(rolname::text,'v2_callback_') AND (rolcanlogin OR rolpassword IS NOT NULL))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts);
'@
        if ($delivery -cne 't') { throw 'The installed delivery receipt or sealed actor baseline did not match.' }
    }
    if ($StationActivationCandidate) {
        $physical = Invoke-InstalledRead @'
SELECT EXISTS (SELECT FROM v2_voice.callback_sealed_physical_install
    WHERE (version,wrapper_sha256,inputs_sha256)=(1,
        '4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4',
        '18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims)
    AND to_regclass('v2_voice.callback_local_station_native_arms') IS NULL
    AND to_regclass('v2_voice.callback_local_station_native_escrows') IS NULL
    AND to_regprocedure('v2_voice.pilot_activate_callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid)') IS NULL;
'@
        if ($physical -cne 't') { throw 'The exact dormant physical release baseline did not match.' }
    }
}

function Get-BusinessKeys {
    Invoke-InstalledRead @'
SELECT 'work|'||tenant_id||'|'||id FROM v2_routing.interactions WHERE state IN ('offered','active','wrap_up')
UNION ALL SELECT 'chat|'||tenant_id||'|'||id FROM v2_chat.threads WHERE interaction_id IS NULL AND left_at IS NULL
UNION ALL SELECT 'session|'||encode(sha256(token_hash),'hex') FROM v2_identity.sessions WHERE expires_at>clock_timestamp()+interval '5 minutes';
'@
}

function Assert-BusinessKeys([string[]] $Before) {
    $found = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    $quoted = $Before | ForEach-Object {
        if ($_ -cnotmatch '^(?:(?:work|chat)\|[0-9a-f-]{36}\|[0-9a-f-]{36}|session\|[0-9a-f]{64})$') { throw 'Unexpected baseline record key.' }
        "'$_'"
    }
    if (!$quoted) { return }
    $sql = @"
WITH existing AS (
 SELECT 'work|'||tenant_id||'|'||id AS key FROM v2_routing.interactions
 UNION ALL SELECT 'chat|'||tenant_id||'|'||id FROM v2_chat.threads
 UNION ALL SELECT 'session|'||encode(sha256(token_hash),'hex') FROM v2_identity.sessions
) SELECT key FROM existing WHERE key IN ($($quoted -join ','));
"@
    foreach ($value in @(Invoke-InstalledRead $sql)) { [void]$found.Add($value) }
    if (@($Before | Where-Object { !$found.Contains($_) }).Count) { throw 'A pre-existing work, Chat or unexpired session key disappeared during rollout.' }
}

function Get-PinnedReadyPod([string] $Name, [string] $UID, [string] $Image, [switch] $ExistingBaseline) {
    Kube rollout status "deployment/$Name" --timeout=55s | Out-Host
    $d = Get-ExactDeployment $Name $Image
    $deadline = [DateTime]::UtcNow.AddSeconds(35)
    do {
        $pods = @(((Kube get pods -l "app.kubernetes.io/name=$Name" -o json) | ConvertFrom-Json).items)
        if ($pods.Count -eq 1 -and !$pods[0].metadata.deletionTimestamp -and $pods[0].status.containerStatuses[0].imageID -ceq $Image) { break }
        Start-Sleep -Milliseconds 500
    } while ([DateTime]::UtcNow -lt $deadline)
    $status = if ($pods.Count -eq 1) { $pods[0].status.containerStatuses[0] }
    $durablyReady = $status -and $status.restartCount -eq 0
    if ($ExistingBaseline -and $status -and $status.restartCount -gt 0 -and $status.state.running.startedAt) {
        $durablyReady = [DateTimeOffset]$status.state.running.startedAt -lt [DateTimeOffset]::UtcNow.AddMinutes(-2)
    }
    if ($d.metadata.uid -cne $UID -or $d.status.observedGeneration -ne $d.metadata.generation -or
        $d.status.availableReplicas -ne 1 -or $pods.Count -ne 1 -or
        $pods[0].metadata.deletionTimestamp -or $status.ready -ne $true -or
        $status.imageID -cne $Image -or !$durablyReady) {
        throw "The exact $Name image is not the sole available, healthy replica."
    }
    $owner = @($pods[0].metadata.ownerReferences | Where-Object { $_.kind -ceq 'ReplicaSet' -and $_.controller })
    if ($owner.Count -ne 1) { throw 'The Platform pod does not have an exact ReplicaSet owner.' }
    $rs = (Kube get replicaset $owner[0].name -o json) | ConvertFrom-Json
    if ($rs.metadata.uid -cne $owner[0].uid -or @($rs.metadata.ownerReferences | Where-Object {
        $_.kind -ceq 'Deployment' -and $_.name -ceq $Name -and $_.uid -ceq $UID -and $_.controller
    }).Count -ne 1) { throw 'The Platform replica does not belong to the original Deployment UID.' }
    $podUID = $pods[0].metadata.uid
    foreach ($service in @($Name) + $(if ($Name -ceq 'platform-tenant') { @('voice-ingress') } else { @() })) {
        $endpoints = @(((Kube get endpointslice -l "kubernetes.io/service-name=$service" -o json) | ConvertFrom-Json).items |
            ForEach-Object { $_.endpoints } | Where-Object { $_.conditions.ready })
        if ($endpoints.Count -ne 1 -or $endpoints[0].targetRef.uid -cne $podUID) { throw "The $service endpoint does not match the Platform pod UID." }
    }
    return $podUID
}

function Get-ProtectedInventory {
    $resources = 'statefulset,pvc,service,configmap,secret,networkpolicy,serviceaccount,role,rolebinding'
    $identities = @(Kube get $resources --no-headers -o 'custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid')
    $containers = @(& $docker --context desktop-linux ps -aq --no-trunc)
    if ($LASTEXITCODE -ne 0 -or !$containers.Count) { throw 'Cannot fingerprint the installed Docker inventory.' }
    $external = @(& $docker --context desktop-linux inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}}' @containers |
        Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" })
    if ($LASTEXITCODE -ne 0) { throw 'Cannot fingerprint the external Docker inventory.' }
    return (($identities + $external | Sort-Object) -join "`n")
}

function Set-Image([string] $Name, [string] $From, [string] $To, [switch] $Recovery) {
    $d = if ($Recovery) { (Kube get deployment $Name -o json) | ConvertFrom-Json } else { Get-ExactDeployment $Name $From }
    if ($d.metadata.uid -cne $original[$Name].uid -or
        $d.spec.template.spec.containers[0].name -cne 'platform' -or
        $d.spec.template.spec.containers[0].image -cne $From) { throw 'The installed Deployment UID or image changed.' }
    if (!$Recovery -and ($d.spec.template | ConvertTo-Json -Depth 70 -Compress) -cne $original[$Name].template) {
        throw "The $Name template changed before the image patch."
    }
    $operations = @(
        @{op='test';path='/metadata/uid';value=$d.metadata.uid},
        @{op='test';path='/metadata/resourceVersion';value=$d.metadata.resourceVersion},
        @{op='test';path='/spec/template/spec/containers/0/name';value='platform'},
        @{op='test';path='/spec/template/spec/containers/0/image';value=$From},
        @{op='replace';path='/spec/template/spec/containers/0/image';value=$To}
    )
    [IO.File]::WriteAllText($patchFile,($operations | ConvertTo-Json -Depth 4 -Compress))
    Kube patch "deployment/$Name" --type=json --patch-file $patchFile | Out-Host
}

if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube config current-context) -cne $context -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') { throw 'Unexpected local V2 target.' }
$loaded = @(& $docker --context desktop-linux exec "$context-server-0" /bin/ctr --namespace k8s.io images list -q)
if ($LASTEXITCODE -ne 0 -or $loaded -cnotcontains $old -or $loaded -cnotcontains $candidate) { throw 'Both exact Platform pins must be present on the V2 node.' }
if ((Invoke-InstalledRead 'SELECT sha256 FROM v2_voice.callback_base_compatibility_install WHERE version=1;') -cne $MigrationSHA256) {
    throw 'Installed base compatibility receipt does not match the tested SQL.'
}
Assert-ReceiverRelease
$stationCanary = if ($StationActivationCandidate) { Get-StationReleaseCanary }
foreach ($name in $names) {
    $d = Get-ExactDeployment $name $old
    $original[$name] = @{uid=$d.metadata.uid;pod=(Get-PinnedReadyPod $name $d.metadata.uid $old -ExistingBaseline:$StationActivationCandidate);
        template=($d.spec.template | ConvertTo-Json -Depth 70 -Compress)}
}
$voice = (Kube get deployment voice-switch -o json) | ConvertFrom-Json
$voicePod = if ($StationActivationCandidate) { Get-StationReleaseVoicePod }
$protected = Get-ProtectedInventory
$before = @(Get-BusinessKeys)
try {
    foreach ($name in $names) {
        Assert-VoiceIdle
        $patched.Add($name)
        Set-Image $name $old $candidate
        $pod = Get-PinnedReadyPod $name $original[$name].uid $candidate
        if ($pod -ceq $original[$name].pod) { throw 'Platform rollout did not replace the original pod.' }
        $updated = Get-ExactDeployment $name $candidate
        $updated.spec.template.spec.containers[0].image = $old
        if (($updated.spec.template | ConvertTo-Json -Depth 70 -Compress) -cne $original[$name].template) {
            throw 'Platform pod template differs beyond the reviewed image field.'
        }
        Assert-BusinessKeys $before
        Write-Output "Installed default-off $name is Ready on exact candidate pod $pod."
    }
    foreach ($name in $names) {
        [void](Get-PinnedReadyPod $name $original[$name].uid $candidate)
        $updated = Get-ExactDeployment $name $candidate
        $updated.spec.template.spec.containers[0].image = $old
        if (($updated.spec.template | ConvertTo-Json -Depth 70 -Compress) -cne $original[$name].template) {
            throw "The final $name template differs beyond the reviewed image."
        }
    }
    $actualVoice = (Kube get deployment voice-switch -o json) | ConvertFrom-Json
    if ($actualVoice.metadata.uid -cne $voice.metadata.uid -or
        ($actualVoice.spec | ConvertTo-Json -Compress -Depth 30) -cne ($voice.spec | ConvertTo-Json -Compress -Depth 30) -or
        (Get-ProtectedInventory) -cne $protected) {
        throw 'Installed voice, Kubernetes or external Docker identities changed during Platform rollout.'
    }
    Assert-VoiceIdle
    if ($StationActivationCandidate -and (Get-StationReleaseVoicePod) -cne $voicePod) {
        throw 'The protected voice pod changed during the Platform rollout.'
    }
    Assert-ReceiverRelease
    Assert-BusinessKeys $before
    if ($stationCanary) {
        & $stationCanary
        if ((Get-ProtectedInventory) -cne $protected) { throw 'Protected resource identities changed during the signed-in canary.' }
        Assert-VoiceIdle
        Assert-ReceiverRelease
        Assert-BusinessKeys $before
    }
    Write-Output "Both default-off Platform Deployments are on the candidate. All $($before.Count) pre-existing work, Chat and session keys are present."
} catch {
    $failure = $_
    $recoveryFailures = [Collections.Generic.List[string]]::new()
    for ($index = $patched.Count - 1; $index -ge 0; $index--) {
        $name = $patched[$index]
        try {
            $d = (Kube get deployment $name -o json) | ConvertFrom-Json
            $actual = $d.spec.template.spec.containers[0].image
            if ($d.metadata.uid -cne $original[$name].uid) { throw 'Deployment UID differs from the original.' }
            if ($actual -ceq $candidate) { Set-Image $name $candidate $old -Recovery }
            elseif ($actual -cne $old) { throw 'Deployment image differs from both reviewed pins.' }
            [void](Get-PinnedReadyPod $name $original[$name].uid $old -ExistingBaseline:($StationActivationCandidate -and $actual -ceq $old))
        } catch {
            $recoveryFailures.Add("$name ($($_.Exception.Message))")
        }
    }
    if ($recoveryFailures.Count) {
        throw "Platform rollout failure: $($failure.Exception.Message) Recovery blockers: $($recoveryFailures -join ', ')"
    }
    throw $failure
} finally {
    if (Test-Path -LiteralPath $patchFile -PathType Leaf) { Remove-Item -LiteralPath $patchFile }
}
