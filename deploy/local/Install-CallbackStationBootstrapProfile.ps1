[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$')][string] $TenantId,
    [Parameter(Mandatory)][ValidatePattern('^sha256:[0-9a-f]{64}$')][string] $PlatformDigest,
    [ValidatePattern('^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$')][string] $DeliveryBinding,
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $ReplacementScope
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
$postgresUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$name = 'callback-station-bootstrap-' + [Guid]::NewGuid().ToString('N').Substring(0,10)
$profileRoot = '/callback-station-profile-tls'
$generation = [Guid]::NewGuid().ToString()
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
        $SQL | & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 2>$null
    } else {
        $SQL | & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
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
if ([string]$target.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne [string]$ReplacementScope) {
    throw 'The bootstrap does not match the verified V2 replacement scope.'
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
$runtime = Decode (Kube get secret $mount[0].secret.secretName -o 'jsonpath={.data.station-qa-runtime}')
if ($runtime -cnotmatch '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$') { throw 'Commissioned Station runtime is invalid.' }
if ($DeliveryBinding) {
    if ($oldSettings.V2_CALLBACK_ENROLLMENT_TENANT -cne $TenantId -or
        $oldSettings.V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME -cne $runtime -or
        $oldSettings.V2_CALLBACK_STATION_ACTIVATION_PROFILE -cne 'installed-local' -or
        $oldSettings.ContainsKey('V2_CALLBACK_PHYSICAL_DELIVERY_PROFILE') -or
        (Kube get configmap voice-route-config -o 'jsonpath={.data.generation}') -cne $DeliveryBinding) {
        throw 'Delivery requires the exact installed Station bootstrap and its synthetic route.'
    }
    $generation = $oldSettings.V2_CALLBACK_ENROLLMENT_GENERATION
} elseif (@($oldSettings.Keys -cmatch '^(V2_CALLBACK_|VOICE_CALLBACK_)').Count) {
    throw 'Enrollment bootstrap requires the default tenant profile.'
}
$launcherArgs = if ($ReplacementScope) { @{ReplacementScope=$ReplacementScope;TenantId=$TenantId} } else { @{} }
& (Join-Path $PSScriptRoot 'Install-CallbackStationLauncher.ps1') -Readback @launcherArgs | Out-Null
$launcherName = if ($ReplacementScope) { "station-enrollment-launcher-$ReplacementScope" } else { 'station-enrollment-launcher' }
$launcher = Kube get configmap $launcherName -o json | ConvertFrom-Json
if (!$launcher.immutable -or $launcher.data.'client-leaf.sha256' -cnotmatch '^[0-9a-f]{64}$' -or
    !$launcher.data.'client-ca.crt') { throw 'Station enrollment launcher trust is unavailable.' }
$receipt = (Invoke-SQL 'SELECT concat_ws(''|'',wrapper_sha256,preparation_sha256,promotion_sha256) FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1;') -split '\|'
if ($receipt.Count -ne 3 -or @($receipt -cnotmatch '^[0-9a-f]{64}$').Count) { throw 'Installed enrollment receipt is invalid.' }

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
