[CmdletBinding(DefaultParameterSetName='Install')]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $ModuleSHA256,
    [Parameter(Mandatory,ParameterSetName='Install')][ValidatePattern('^[a-f0-9-]{36}$')][string] $ExpectedPostgresUID,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{0,9}$')][string] $ExpectedDatabaseOID,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $ExpectedSystemIdentifier,
    [Parameter(Mandatory,ParameterSetName='Render')][switch] $RenderOnly
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$reviewedModuleSHA256 = '48815a6c9231bb9a2cd81308d1e04bd8216735ae4873616b5bee4d28b5176287'
if ($ModuleSHA256 -cne $reviewedModuleSHA256) { throw 'The routing module does not match the tested scratch revision.' }

function Read-ReviewedSQL([string] $RelativePath, [string] $ExpectedSHA256) {
    $bytes = [IO.File]::ReadAllBytes((Join-Path $root $RelativePath))
    $hasher = [Security.Cryptography.SHA256]::Create()
    try { $digest = ([BitConverter]::ToString($hasher.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
    finally { $hasher.Dispose() }
    if ($digest -cne $ExpectedSHA256) { throw "The reviewed SQL hash changed for $RelativePath." }
    return [Text.UTF8Encoding]::new($false,$true).GetString($bytes).Replace("`r`n","`n")
}

$scratch = Read-ReviewedSQL 'internal/routing/callback_offer_reservation_compatibility.sql' $ModuleSHA256
$template = Read-ReviewedSQL 'internal/routing/callback_offer_reservation_install.sql' $WrapperSHA256
$scratchGuard = @'
    IF current_user <> 'v2_schema_owner' OR current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback offer and reservation compatibility requires the disposable V2 schema owner';
    END IF;
'@.Replace("`r`n","`n")
$installedGuard = @'
    IF current_user <> 'v2_schema_owner' THEN
        RAISE EXCEPTION 'callback offer and reservation compatibility requires the V2 schema owner';
    END IF;
'@.Replace("`r`n","`n")
if ($scratch.IndexOf($scratchGuard,[StringComparison]::Ordinal) -lt 0 -or
    $scratch.IndexOf($scratchGuard,[StringComparison]::Ordinal) -ne $scratch.LastIndexOf($scratchGuard,[StringComparison]::Ordinal) -or
    ([regex]::Matches($template,'__REVIEWED_ROUTING_BODY__')).Count -ne 1) {
    throw 'Could not isolate the exact reviewed scratch target check.'
}
$module = $scratch.Replace($scratchGuard,$installedGuard)
$stream = $template.Replace('__DATABASE_OID__',$ExpectedDatabaseOID).Replace('__SYSTEM_IDENTIFIER__',$ExpectedSystemIdentifier).
    Replace('__WRAPPER_SHA256__',$WrapperSHA256).Replace('__MODULE_SHA256__',$ModuleSHA256).Replace('__REVIEWED_ROUTING_BODY__',$module)
if ($stream -match '__[A-Z_]+__') { throw 'The installed routing transaction contains an unresolved placeholder.' }
if ($RenderOnly) {
    Write-Output $stream
    return
}

$kubectl = (Get-Command kubectl.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=25s')
$platform = 'docker.io/projectpoutine-v2/platform@sha256:b253efe185686afc2e54d0f8e1fad13ed1b7805e263f72b4e8f8056915c46a2e'
$voice = 'docker.io/projectpoutine-v2/voice@sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'

function Invoke-RoutingInstallKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped V2 Kubernetes verification failed.' }
}

function Assert-RoutingInstallPostgres {
    $pod = (Invoke-RoutingInstallKube get pod postgres-0 -o json) | ConvertFrom-Json
    if ($pod.metadata.uid -cne $ExpectedPostgresUID -or
        !($pod.metadata.ownerReferences | Where-Object { $_.kind -ceq 'StatefulSet' -and $_.name -ceq 'postgres' -and $_.controller }) -or
        @($pod.status.conditions | Where-Object { $_.type -ceq 'Ready' -and $_.status -ceq 'True' }).Count -ne 1) {
        throw 'The audited installed PostgreSQL pod identity or readiness changed.'
    }
}

function Assert-RoutingInstallDefaultOff {
    foreach ($name in @('platform-system','platform-tenant','voice-switch')) {
        $deployment = (Invoke-RoutingInstallKube get deployment $name -o json) | ConvertFrom-Json
        $containers = @($deployment.spec.template.spec.containers)
        $pin = if ($name -ceq 'voice-switch') { $voice } else { $platform }
        $names = if ($name -ceq 'voice-switch') { @('voice-browser','voice-observer','voice-switch') } else { @('platform') }
        if ($deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or $deployment.spec.replicas -ne 1 -or
            $deployment.status.readyReplicas -ne 1 -or $deployment.status.observedGeneration -ne $deployment.metadata.generation -or
            (@($containers.name | Sort-Object) -join ',') -cne ($names -join ',') -or
            @($containers | Where-Object { $_.image -cne $pin -or $_.envFrom }).Count -ne 0 -or
            @($containers.env | Where-Object name -cmatch '^(V2_CALLBACK_|VOICE_CALLBACK_|POUTINE_STATION_)').Count -ne 0) {
            throw "Installed $name is outside its exact reviewed default-off baseline."
        }
    }
    $route = Invoke-RoutingInstallKube get configmap voice-route-config --ignore-not-found -o json
    if ($route -and ($route | ConvertFrom-Json).data.generation) { throw 'The installed voice route is enabled.' }
    $state = (Invoke-RoutingInstallKube exec deployment/voice-switch -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status) | ConvertFrom-Json
    if ($state.enabled -or $state.mediaEnabled -or $state.observing -or $state.pending -ne 0 -or
        (Invoke-RoutingInstallKube exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -notcontains '0 total.') {
        throw 'The installed observer and switch must be drained.'
    }
}

if ((Invoke-RoutingInstallKube config current-context) -cne $context -or
    (Invoke-RoutingInstallKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-RoutingInstallKube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'The target is outside the dedicated local V2 namespace.'
}
Assert-RoutingInstallPostgres
Assert-RoutingInstallDefaultOff
Assert-RoutingInstallPostgres
$stream | & $kubectl @scope exec -i postgres-0 '--' psql -Xq -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -ne 0) { throw 'Callback routing was not acknowledged. Inspect the exact receipt before retrying.' }
Assert-RoutingInstallPostgres
$receiptSQL = @'
BEGIN READ ONLY;
SELECT concat_ws('|',(SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database()),
    wrapper_sha256,module_sha256,catalog_sha256) FROM v2_routing.callback_offer_reservation_install WHERE version=1;
COMMIT;
'@
$receipt = $receiptSQL | & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
$expectedPrefix = "$ExpectedSystemIdentifier|$ExpectedDatabaseOID|$WrapperSHA256|$ModuleSHA256|"
if ($LASTEXITCODE -ne 0 -or $receipt -cnotmatch ('^'+[regex]::Escape($expectedPrefix)+'[a-f0-9]{64}$')) {
    throw 'A fresh connection did not verify the exact routing catalog receipt.'
}
Assert-RoutingInstallDefaultOff
Write-Output "Installed default-off callback offer and reservation compatibility on PostgreSQL $ExpectedPostgresUID. Verified receipt $receipt."
