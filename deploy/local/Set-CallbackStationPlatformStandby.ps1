[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $ReplacementScope,
    [switch] $Apply,
    [switch] $RecoveredManual333,
    [switch] $CompletedManual333,
    [switch] $CompletedPlatformPreflight333,
    [switch] $FailedReadyPreflight,
    [string] $EvidencePath,
    [switch] $PreviewServer
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n',$namespace,'--request-timeout=25s')
$uid = '53183434-8527-418d-b7d5-0410d96e5c8b'
$pin = 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'
$pgUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
if ($Apply -and $PreviewServer) { throw 'Choose server preview or apply.' }
if (@($RecoveredManual333,$CompletedManual333,$CompletedPlatformPreflight333,$FailedReadyPreflight | Where-Object { $_ }).Count -gt 1 -or
    [bool]$CompletedPlatformPreflight333 -ne [bool]$EvidencePath -or
    ($FailedReadyPreflight -and $ReplacementScope -cne '333dec1604')) {
    throw 'Choose one exact standby with evidence for the completed scope.'
}
$platformStandby = $CompletedPlatformPreflight333 -or $FailedReadyPreflight
$finalStandby = $RecoveredManual333 -or $CompletedManual333 -or $platformStandby
$transition = if ($RecoveredManual333) { Get-Callback333RecoveredStandbyTransition $ReplacementScope }
    elseif ($CompletedManual333) { Get-Callback333CompletedStandbyTransition $ReplacementScope }
    elseif ($platformStandby) { Get-Callback333CompletedPlatformStandbyTransition $ReplacementScope }
    else { Get-CallbackStationReplacementTransition $ReplacementScope }
if ($ReplacementScope -cin @('333dec1601','333dec1602') -or $CompletedManual333 -or $platformStandby) {
    $pgUID = '36740ce8-b923-4849-82e0-903180fd8c94'
    $pin = 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a'
}
if ($ReplacementScope -cin @('332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')) {
    $pin = Get-CallbackStationDiagnosticPlatformImage $transition.priorScope
}
$tenant = if ($transition) { $transition.tenant } else { 'f5bbc6f9-e004-477e-8953-0788632f00cc' }
$originalBinding = if ($transition) { $transition.binding } else { 'ca991572-791d-441f-a713-48c1edf8b8a2' }
$oldBootstrap = if ($transition) { $transition.bootstrap } else { 'callback-station-bootstrap-7cd303931b' }
$oldDelivery = if ($transition) { $transition.delivery } else { 'callback-station-delivery-db7cb79948' }
$oldCredentialUID = @{$oldBootstrap=$transition.bootstrapSecretUID; $oldDelivery=$transition.deliverySecretUID}
$oldRootUID = @{$oldBootstrap=$transition.bootstrapRootUID; $oldDelivery=$transition.deliveryRootUID}
$scopeChoice = Get-CallbackStationReceiverRoleScope
$roleSQL = ($scopeChoice.Values | ForEach-Object { "'$_'" }) -join ','
$retryHistoryPredicate = if ($platformStandby) {
    $proofArgs = if ($FailedReadyPreflight) { @{FailedReadyPreflight=$true} }
        else { @{EvidencePath=$EvidencePath;AcceptanceScope=$ReplacementScope} }
    $proof = & (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -ProofOnly @proofArgs
    if ($proof -isnot [string] -or !$proof.StartsWith('SELECT count(*)=1',[StringComparison]::Ordinal)) {
        throw 'The selected immutable attempt proof is unavailable.'
    }
    $histories = ($transition.historyFiles | ForEach-Object {
        $history = [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)).Trim().TrimEnd(';')
        "AND ($history)"
    }) -join "`n"
    @"
$histories
AND ($proof)
AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation)=('$tenant','$originalBinding')
    AND NOT enabled AND drained AND disabled_at IS NOT NULL)
AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime') AND rolcanlogin)=2
AND NOT EXISTS (SELECT FROM pg_authid WHERE rolname LIKE 'v2_callback_%' AND rolcanlogin
    AND rolname NOT IN ($roleSQL,'v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime'))
"@
} elseif ($ReplacementScope -ceq '333dec1602' -or $CompletedManual333) {
    $files = @('Read-Callback333ManualPredecessor.sql','Read-Callback333ManualFailedPredecessor.sql')
    if ($RecoveredManual333) { $files += 'Read-Callback333RecoveredPhysicalPair.sql' }
    if ($CompletedManual333) { $files += @('Read-Callback333RecoveredPhysicalPair.sql','Read-Callback333CompletedManual.sql') }
    ($files | ForEach-Object {
        $history = [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)).Trim().TrimEnd(';')
        "AND ($history)"
    }) -join "`n"
}

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Exact local V2 Platform check failed ($($args[0]))." }
}
function SQL([string] $Statement) {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $pgUID) { throw 'PostgreSQL pod identity changed.' }
    $Statement | & $kubectl @scope exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 2>$null
    if ($LASTEXITCODE -ne 0) { throw 'The guarded callback role operation was refused.' }
}
function Get-Platform {
    $value = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    if ($value.metadata.uid -cne $uid -or $value.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $value.spec.replicas -ne 1 -or $value.spec.template.spec.containers.Count -ne 1 -or
        $value.spec.template.spec.containers[0].image -cne $pin) {
        throw 'Unexpected installed V2 Platform scope.'
    }
    $value
}
function Get-PlatformPod {
    $pods = @((Kube get pod -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items)
    if ($pods.Count -ne 1 -or $pods[0].metadata.deletionTimestamp -or $pods[0].metadata.labels.'projectpoutine.version' -cne 'v2' -or
        !$pods[0].status.containerStatuses[0].ready -or $pods[0].spec.nodeName -cne "$context-server-0" -or
        $pods[0].status.containerStatuses[0].imageID -cne $pin) {
        throw 'Expected one Ready pinned Platform pod.'
    }
    $owners = @($pods[0].metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owners.Count -ne 1) { throw 'Platform pod owner is unavailable.' }
    $controller = Kube get replicaset $owners[0].name -o json | ConvertFrom-Json
    if ($controller.metadata.uid -cne $owners[0].uid -or
        @($controller.metadata.ownerReferences | Where-Object { $_.controller -and $_.uid -ceq $uid }).Count -ne 1) {
        throw 'The Platform pod is outside the exact installed controller.'
    }
    $pods[0]
}

$idlePredicate = @"
session_user='v2_bootstrap' AND current_user='v2_bootstrap' AND current_database()='poutine_v2'
AND (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
AND EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE tenant_id='$tenant' AND NOT enabled AND not_after<=clock_timestamp())
AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE (enabled OR NOT drained) AND generation<>'$originalBinding')
$retryHistoryPredicate
"@
function Read-RoleScope {
    $result = @(SQL @"
BEGIN READ ONLY;
SELECT concat_ws('|',rolname,oid,rolcanlogin::text,COALESCE(rolpassword,'-')) FROM pg_authid r
WHERE rolname IN ($roleSQL) AND NOT (rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE r.oid IN (m.roleid,m.member))
ORDER BY rolname;
ROLLBACK;
"@)
    if ($result.Count -ne $scopeChoice.Count) { throw 'The exact callback role set changed.' }
    $verified = [ordered]@{}
    foreach ($name in $scopeChoice.Keys) {
        $role = $scopeChoice[$name]
        $line = @($result | Where-Object { $_.StartsWith("$role|",[StringComparison]::Ordinal) })
        if ($line.Count -ne 1) { throw 'An original callback role was missing.' }
        $fields = $line[0] -split '\|'
        if ($fields.Count -ne 4 -or $fields[1] -cnotmatch '^\d+$' -or $fields[2] -cnotin @('true','false')) {
            throw 'An original callback role had unexpected catalog data.'
        }
        if ($fields[2] -ceq 'true') {
            $secret = if ($name -cin @('ENROLLMENT','BROWSER_BINDING')) { $oldBootstrap } else { $oldDelivery }
            $key = "V2_CALLBACK_${name}_DB"
            $credential = Kube get secret $secret -o ('jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-tenant}|{.data.' + $key + '}')
            $token = $credential -split '\|'
            if ($token.Count -ne 4 -or ($transition -and $token[0] -cne $oldCredentialUID[$secret]) -or
                $token[1] -cne 'true' -or $token[2] -cne $tenant) {
                throw 'Original callback credentials escaped their immutable tenant scope.'
            }
            $dsn = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($token[3]))
            $match = [regex]::Match($dsn, ('\Apostgres://' + $role +
                ':([a-f0-9]{64})@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable\z'))
            if (!$match.Success -or !(Test-CallbackStationScramVerifier $fields[3] $match.Groups[1].Value)) {
                throw 'An active role no longer matches its exact immutable old credential.'
            }
        } elseif ($fields[3] -cne '-') { throw 'A sealed callback role retained an unexpected password.' }
        $verified[$role] = @{oid=$fields[1];login=$fields[2];verifier=$fields[3]}
    }
    $verified
}

function Assert-Idle([switch] $RequireDrained) {
    if ($ReplacementScope -cin @('333dec1601','333dec1602') -or $CompletedManual333) {
        $histories = @($transition.historyFiles | ForEach-Object { [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)) }) -join "`n"
        $result = SQL "BEGIN READ ONLY;`n$histories`nROLLBACK;"
        if (($result -join '|') -cne ((@('t') * $transition.historyFiles.Count) -join '|')) {
            throw 'The protected predecessor histories or idle acceptance scope changed.'
        }
    }
    $predicate = if ($RequireDrained) {
        "$idlePredicate AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)"
    } else { $idlePredicate }
    if ((SQL "BEGIN READ ONLY; SELECT ($predicate); ROLLBACK;") -cne 't') {
        throw 'Original Station evidence or route is outside the required idle state.'
    }
    if ($finalStandby) {
        $route = Kube get configmap voice-route-config -o json | ConvertFrom-Json
        if ($route.metadata.uid -cne '9e7e9c29-619f-48f3-a621-f4222c0ca1d2' -or $route.metadata.deletionTimestamp -or
            $route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $route.data.ingressAddress -cne '10.43.44.85' -or
            ($route.data.PSObject.Properties.Name -join '|') -cne 'ingressAddress') {
            throw 'The exact completed Station route ConfigMap is not closed.'
        }
    }
    $native = Kube exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    if (@($native | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1) { throw 'Voice must have zero open native channels.' }
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the exact dedicated localhost V2 context.'
}
$deployment = Get-Platform
$pod = Get-PlatformPod
$backup = if ($RecoveredManual333) { Join-Path $root ".cache/platform-recovered-standby-$ReplacementScope.json" }
    elseif ($CompletedManual333) { Join-Path $root ".cache/platform-completed-standby-$ReplacementScope.json" }
    elseif ($CompletedPlatformPreflight333) { Join-Path $root ".cache/platform-completed-fault-standby-$ReplacementScope.json" }
    elseif ($FailedReadyPreflight) { Join-Path $root ".cache/platform-failed-ready-standby-$ReplacementScope.json" }
    else { Join-Path $root ".cache/platform-station-replacement-$ReplacementScope.json" }
$alreadyStandby = if ($RecoveredManual333) {
    $deployment.spec.template.metadata.annotations.'projectpoutine.station-recovered-standby' -ceq $ReplacementScope
} elseif ($CompletedManual333) {
    $deployment.spec.template.metadata.annotations.'projectpoutine.station-completed-standby' -ceq $ReplacementScope
} elseif ($CompletedPlatformPreflight333) {
    $deployment.spec.template.metadata.annotations.'projectpoutine.station-completed-platform-standby' -ceq $ReplacementScope
} elseif ($FailedReadyPreflight) {
    $deployment.spec.template.metadata.annotations.'projectpoutine.station-failed-ready-standby' -ceq $ReplacementScope
} else { $deployment.spec.template.metadata.annotations.'projectpoutine.station-replacement' -ceq $ReplacementScope }
if ($finalStandby -and !$alreadyStandby -and $pod.metadata.uid -cne $transition.platformPod) { throw 'The exact original Platform Pod changed.' }
if ($platformStandby -and !$alreadyStandby -and
    @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' -and $_.uid -ceq $transition.platformReplicaSet }).Count -ne 1) {
    throw 'The exact feature-off Platform ReplicaSet changed.'
}
$oldTemplate = if ($alreadyStandby) {
    $saved = Get-Item -LiteralPath $backup -Force
    if ($saved.PSIsContainer -or ($saved.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $saved.Length -gt 100000) {
        throw 'The original Platform template backup is unavailable.'
    }
    [IO.File]::ReadAllText($saved.FullName) | ConvertFrom-Json
} else { $deployment.spec.template }
$standby = New-CallbackStationPlatformStandby $oldTemplate $ReplacementScope -RecoveredManual333:$RecoveredManual333 `
    -CompletedManual333:$CompletedManual333 -CompletedPlatformPreflight333:$CompletedPlatformPreflight333 -FailedReadyPreflight:$FailedReadyPreflight
if ($transition) {
    foreach ($name in @($oldBootstrap,$oldDelivery)) {
        $identity = Kube get configmap $name -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-tenant}|{.metadata.deletionTimestamp}'
        if ($identity -cne "$($oldRootUID[$name])|true|$tenant|") { throw 'The previous Station trust roots changed.' }
    }
}
if ($alreadyStandby -and (Get-CallbackStationStandbyTemplateSHA $deployment.spec.template) -cne (Get-CallbackStationStandbyTemplateSHA $standby)) {
    throw 'The replacement standby template drifted since its compare-and-swap.'
}
Assert-Idle -RequireDrained:($Apply -or $PreviewServer -or $finalStandby)
$rolesBefore = Read-RoleScope
$active = @($rolesBefore.Values | Where-Object login -CEQ 'true')
if ($active.Count -notin @(0,12) -or (!$alreadyStandby -and $active.Count -ne 12)) { throw 'The old callback roles are partly rotated.' }
if (!$finalStandby -and ($Apply -or $transition.acceptanceSecretUID)) {
    $new = Kube get secret "callback332-acceptance-login-$ReplacementScope" -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-replacement}'
    $login = $new -split '\|'
    if ($login.Count -ne 3 -or $login[1] -cne 'true' -or $login[2] -cne $ReplacementScope -or
        ($transition.acceptanceSecretUID -and $login[0] -cne $transition.acceptanceSecretUID)) {
        throw 'The replacement synthetic login Secret must be commissioned first.'
    }
}
if (!$Apply -and !$PreviewServer) {
    Write-Output "Verified the exact V2 Platform and original role ownership. Current roles with login: $($active.Count)."
    return
}
if (!$alreadyStandby) {
    if ($Apply) {
        $raw = ConvertTo-Json -InputObject $oldTemplate -Depth 65 -Compress
        if (Test-Path -LiteralPath $backup) {
            if ([IO.File]::ReadAllText($backup) -cne $raw) { throw 'The exact original Platform template backup changed.' }
        } else {
            $stream = [IO.File]::Open($backup,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
            try {
                $bytes = [Text.Encoding]::UTF8.GetBytes($raw)
                $stream.Write($bytes,0,$bytes.Length)
            } finally { $stream.Dispose() }
        }
    }
    $patch = Join-Path $root ('.cache/platform-station-cas-' + [Guid]::NewGuid().ToString('N') + '.json')
    try {
        $changes = @(
            @{op='test';path='/metadata/uid';value=$uid},
            @{op='test';path='/metadata/resourceVersion';value=$deployment.metadata.resourceVersion},
            @{op='test';path='/spec/template';value=$oldTemplate},
            @{op='replace';path='/spec/template';value=$standby}
        )
        [IO.File]::WriteAllText($patch,(ConvertTo-Json -InputObject $changes -Depth 65 -Compress))
        Kube patch deployment/platform-tenant --type=json --patch-file $patch --dry-run=server | Out-Null
        Assert-Idle -RequireDrained
        if ($Apply) { Kube patch deployment/platform-tenant --type=json --patch-file $patch | Out-Null }
    } finally {
        if (Test-Path -LiteralPath $patch) { Remove-Item -LiteralPath $patch }
    }
}
if ($PreviewServer) {
    Write-Output "Verified the Platform standby server preview and exact receiver role ownership. Current roles with login: $($active.Count)."
    return
}

Kube rollout status deployment/platform-tenant --timeout=75s | Out-Null
$current = Get-Platform
$end = [DateTime]::UtcNow.AddSeconds(38)
do {
    $items = @((Kube get pod -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items)
    if ($items.Count -eq 1 -and !$items[0].metadata.deletionTimestamp) { break }
    Start-Sleep -Milliseconds 400
} while ([DateTime]::UtcNow -lt $end)
$ready = Get-PlatformPod
if ($current.status.observedGeneration -ne $current.metadata.generation -or $current.status.readyReplicas -ne 1 -or
    (Get-CallbackStationStandbyTemplateSHA $current.spec.template) -cne (Get-CallbackStationStandbyTemplateSHA $standby) -or
    $ready.metadata.annotations.'projectpoutine.station-replacement' -cne $ReplacementScope -or
    (!$alreadyStandby -and $ready.metadata.uid -ceq $pod.metadata.uid)) {
    throw 'The exact unprofiled Platform standby did not replace the original processes.'
}
Assert-Idle -RequireDrained
$owned = ($rolesBefore.Keys | ForEach-Object {
    $original = $rolesBefore[$_]
    $condition = if ($original.login -ceq 'true') { "rolcanlogin AND rolpassword='$($original.verifier)'" }
        else { 'NOT rolcanlogin AND rolpassword IS NULL' }
    "(rolname='$_' AND oid=$($original.oid) AND $condition)"
}) -join ' OR '
$sealRoles = if (!$platformStandby -or $active.Count) {
    ($rolesBefore.Keys | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join [char]10
}
$tenantLock = if ($platformStandby) { "SELECT pg_advisory_xact_lock(hashtextextended('$tenant',963634));" }
$block = '$standby$'
try {
    $reply = SQL @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='4s';
SET LOCAL log_statement='none';
SET LOCAL log_min_error_statement='panic';
SELECT pg_advisory_xact_lock(963634);
$tenantLock
DO $block
BEGIN
    IF NOT ($idlePredicate) OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
       OR (SELECT count(*) FROM pg_authid WHERE $owned)<>12
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roleSQL)) THEN
        RAISE EXCEPTION 'Callback profile transition still has a route, foreign role, or original session';
    END IF;
    $sealRoles
END;
$block;
COMMIT;
SELECT count(*) FROM pg_authid WHERE rolname IN ($roleSQL) AND NOT rolcanlogin AND rolpassword IS NULL;
"@
    if (@($reply)[-1] -cne '12') { throw 'The exact old callback roles did not seal.' }
} finally { $owned = $null; $rolesBefore.Clear() }
if ($platformStandby) {
    Assert-Idle -RequireDrained
    $closedPod = Get-PlatformPod
    $closedDeployment = Get-Platform
    if ($closedPod.metadata.uid -cne $ready.metadata.uid -or
        (Get-CallbackStationStandbyTemplateSHA $closedDeployment.spec.template) -cne (Get-CallbackStationStandbyTemplateSHA $standby) -or
        $closedDeployment.status.observedGeneration -ne $closedDeployment.metadata.generation -or $closedDeployment.status.readyReplicas -ne 1) {
        throw 'The exact Ready neutral Platform changed after receiver resealing.'
    }
    [ordered]@{
        scope=$ReplacementScope;podUID=$closedPod.metadata.uid
        replicaSetUID=@($closedPod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })[0].uid
        templateSHA256=(Get-CallbackStationTemplateSHA $closedDeployment.spec.template)
        normalizedTemplateSHA256=(Get-CallbackStationStandbyTemplateSHA $closedDeployment.spec.template)
        image=$pin;sealedReceiverRoles=12
    } | ConvertTo-Json -Compress
    return
}
Write-Output 'The disabled V2 Platform standby is Ready with all twelve old receiver logins sealed.'
