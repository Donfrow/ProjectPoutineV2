[CmdletBinding()]
param([switch] $CurrentCatalog)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),
    '--context',$context,'-n','projectpoutine-v2','--request-timeout=35s')
$uid = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$image = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'

function Invoke-ProjectorSource {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Read-only local installed-schema capture failed.' }
}

function Assert-ProjectorSource {
    $pod = Invoke-ProjectorSource get pod postgres-0 -o json | ConvertFrom-Json
    if ($pod.metadata.uid -cne $uid -or $pod.metadata.deletionTimestamp -or
        @($pod.status.containerStatuses).Count -ne 1 -or !$pod.status.containerStatuses[0].ready -or
        $pod.status.containerStatuses[0].imageID -cne $image) { throw 'Installed PostgreSQL pod identity changed.' }
    $sql = @'
BEGIN READ ONLY;
SELECT concat_ws('|',(SELECT system_identifier FROM pg_control_system()),
    (SELECT oid FROM pg_database WHERE datname=current_database()),current_database(),SESSION_USER,
    to_regclass('v2_routing.callback_delivery_compatibility_install') IS NULL);
ROLLBACK;
'@
    if ($CurrentCatalog) {
        $catalogCheck = @'
(EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install WHERE version=1
    AND wrapper_sha256='4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d'
    AND checks_sha256='230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6'
    AND guard_sha256='92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261')
    AND to_regprocedure('v2_voice.callback_local_park_receiver_ready()') IS NOT NULL
    AND to_regprocedure('v2_voice.register_local_callback_station_recipient(jsonb,jsonb)') IS NOT NULL
    AND to_regprocedure('v2_voice.register_local_callback_station_delivery(jsonb,jsonb)') IS NOT NULL
    AND to_regprocedure('v2_voice.register_local_callback_station_completion(jsonb,jsonb)') IS NOT NULL)
'@
        $sql = $sql.Replace('to_regclass(''v2_routing.callback_delivery_compatibility_install'') IS NULL',$catalogCheck.Trim())
    }
    $identity = Invoke-ProjectorSource exec postgres-0 '--' psql -XqAt -w -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c $sql
    if ($identity -cne '7714077369538420775|16384|poutine_v2|v2_bootstrap|t') {
        throw 'The pinned installed database did not match the requested catalog stage.'
    }
}

if ((Invoke-ProjectorSource config current-context) -cne $context -or
    (Invoke-ProjectorSource config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-ProjectorSource get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 cluster.'
}
Assert-ProjectorSource
$sql = @'
BEGIN READ ONLY;
SELECT 'CREATE ROLE '||quote_ident(rolname)||CASE WHEN rolcanlogin THEN ' LOGIN' ELSE ' NOLOGIN' END||
    ' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;'
FROM pg_roles WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap' ORDER BY rolname;
ROLLBACK;
'@
$roles = @(Invoke-ProjectorSource exec postgres-0 '--' psql -XqAt -w -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c $sql)
if (!$roles.Count -or @($roles | Where-Object { $_ -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ (LOGIN|NOLOGIN) NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;$' }).Count) {
    throw 'Installed role definitions are outside the sanitized clone contract.'
}
$schema = @(Invoke-ProjectorSource exec postgres-0 '--' pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2)
if (!$schema.Count -or @($schema | Where-Object { $_ -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\connect\b)' }).Count) {
    throw 'Installed schema export is empty or contains database data commands.'
}
$tables = @('v2_routing.callback_offer_reservation_install','v2_voice.callback_sealed_physical_install',
    'v2_voice.callback_sealed_receiver_readiness_install','v2_voice.callback_sealed_enrollment_promotion_install',
    'v2_voice.callback_sealed_browser_binding_install')
if ($CurrentCatalog) { $tables += 'v2_routing.callback_delivery_compatibility_install' }
$argsToDump = @('exec','postgres-0','--','pg_dump','--data-only','--inserts','--column-inserts','--no-owner',
    '--no-privileges','--no-password','--lock-wait-timeout=2s','-U','v2_bootstrap','-d','poutine_v2') +
    @($tables | ForEach-Object { "--table=$_" })
$receipts = @(Invoke-ProjectorSource @argsToDump)
$inserts = @($receipts | Where-Object { $_ -cmatch '^INSERT INTO ' })
foreach ($table in $tables) {
    $prefix = [regex]::Escape("INSERT INTO $table (")
    if (@($inserts | Where-Object { $_ -cmatch "^$prefix" }).Count -ne 1) { throw "Expected one immutable source receipt for $table." }
}
if ($inserts.Count -ne $tables.Count) { throw 'An unrelated row appeared in the source receipt export.' }
Assert-ProjectorSource
# Exclude the randomized psql restrict token only from the comparison hash.
$inventory = @($schema | Where-Object { $_ -cnotmatch '^\\(?:un)?restrict ' })
$bytes = [Text.Encoding]::UTF8.GetBytes((@($roles) + $inventory + @($inserts) -join "`n"))
$sha = [Security.Cryptography.SHA256]::Create()
try { $fingerprint = ([BitConverter]::ToString($sha.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
finally { $sha.Dispose() }
# Actor logins opened by the installed profile have no credentials in the clone.
# Give the disposable fixture its expected sealed preimage so it can open and reseal its own logins.
if ($CurrentCatalog) {
    $roles = $roles -creplace '^(CREATE ROLE v2_callback_[a-z0-9_]+) LOGIN ', '$1 NOLOGIN '
}
[pscustomobject]@{Roles=($roles -join "`n");Schema=($schema -join "`n");Receipts=($inserts -join "`n");Fingerprint=$fingerprint}
