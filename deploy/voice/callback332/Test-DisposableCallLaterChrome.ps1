[CmdletBinding()]
param([switch]$PlatformPreflight, [switch]$CustomerNoAnswer, [string]$NativeNoAnswerEvidence)

$ErrorActionPreference = 'Stop'
if ($PlatformPreflight -and $CustomerNoAnswer) { throw 'Select one disposable callback qualification.' }
if ($NativeNoAnswerEvidence -and !$CustomerNoAnswer) { throw 'Native evidence requires the customer no-answer qualification.' }
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')
$postgres = & kubectl @scope get pod postgres-0 -o json | ConvertFrom-Json
$image = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
if ($postgres.status.containerStatuses[0].imageID -cne $image -or !$postgres.status.containerStatuses[0].ready) { throw 'Installed PostgreSQL baseline changed.' }
$postgresExec = $scope + @('exec','postgres-0','--')
$roleStatement = "SELECT 'CREATE ROLE '||quote_ident(rolname)||' NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;' FROM pg_roles WHERE rolname ~ '^v2_[a-z0-9_]+$' AND rolname<>'v2_bootstrap' ORDER BY rolname;"
$roles = & kubectl @postgresExec psql -XqAtw -U v2_bootstrap -d poutine_v2 -c $roleStatement
if ($LASTEXITCODE -or !$roles -or ($roles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;$')) { throw 'Scoped clone role shape unavailable.' }
$schema = & kubectl @postgresExec pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -or !$schema -or ($schema -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) { throw 'Scoped clone catalogue unavailable.' }
$markers = & kubectl @postgresExec pg_dump --data-only --inserts --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2 -t v2_voice.callback_sealed_physical_install -t v2_routing.callback_delivery_compatibility_install
if ($LASTEXITCODE -or !$markers -or ($markers -cmatch '^INSERT INTO (?!(?:v2_voice.callback_sealed_physical_install|v2_routing.callback_delivery_compatibility_install) )') -or
    @($markers -cmatch '^INSERT INTO v2_voice.callback_sealed_physical_install ').Count -ne 1 -or
    @($markers -cmatch '^INSERT INTO v2_routing.callback_delivery_compatibility_install ').Count -ne 1) { throw 'Scoped clone marker shape unavailable.' }
function New-FixtureHex([int]$length) {
    $data = New-Object byte[] $length
    $generator = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $generator.GetBytes($data) } finally { $generator.Dispose() }
    [BitConverter]::ToString($data).Replace('-','').ToLowerInvariant()
}
$bootPassword = New-FixtureHex 32
$routePassword = New-FixtureHex 32
$identityPassword = New-FixtureHex 32
$applierPassword = New-FixtureHex 32
$recipientPassword = New-FixtureHex 32
$agentPassword = New-FixtureHex 24
$salt = New-FixtureHex 16
$env:V2_CALL_LATER_CHROME_AGENT_PASSWORD = $agentPassword
$env:V2_CALL_LATER_CHROME_SALT = $salt
$hash = & node -e "process.stdout.write(require('node:crypto').pbkdf2Sync(process.env.V2_CALL_LATER_CHROME_AGENT_PASSWORD, Buffer.from(process.env.V2_CALL_LATER_CHROME_SALT, 'hex'), 600000, 32, 'sha256').toString('hex'))"
if ($LASTEXITCODE -or $hash -notmatch '^[a-f0-9]{64}$') { throw 'Could not derive the disposable Agent credential.' }
$name = 'ppv2-disposable-call-later-' + (New-FixtureHex 6)
$dockerArgs = @('--context','desktop-linux')
$container = & docker @dockerArgs run --detach --name $name --label ppv2.fixture=call-later-chrome --publish 127.0.0.1:29348:5432 --env POSTGRES_USER=v2_bootstrap --env POSTGRES_DB=poutine_v2 --env "POSTGRES_PASSWORD=$bootPassword" $image
if ($LASTEXITCODE -or $container -notmatch '^[a-f0-9]{64}$') { throw 'Could not start the isolated PostgreSQL clone.' }
try {
    $ready = $false
    for ($pass = 0; $pass -lt 50; $pass++) {
        & docker @dockerArgs exec $container pg_isready -q -h 127.0.0.1 -U v2_bootstrap -d poutine_v2
        if (!$LASTEXITCODE) { $ready = $true; break }
        Start-Sleep -Milliseconds 300
    }
    if (!$ready) { throw 'The disposable clone did not reach readiness.' }
    $exec = $dockerArgs + @('exec','-i','--env','PGOPTIONS=-c client_min_messages=warning',$container,'psql','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2')
    $cloneId = 'SELECT system_identifier FROM pg_control_system();' | & docker @exec
    if ($LASTEXITCODE -or $cloneId -notmatch '^[0-9]{15,20}$' -or $cloneId -eq '7714077369538420775') { throw 'Could not verify the exact isolated clone.' }
    $roles | & docker @exec
    if ($LASTEXITCODE) { throw 'Restore clone roles failed.' }
    $schema | & docker @exec
    if ($LASTEXITCODE) { throw 'Restore clone schema failed.' }
    $markers | & docker @exec
    if ($LASTEXITCODE) { throw 'Restore clone markers failed.' }
    $modules = @('internal/voice/callback_local_deferral.sql')
    if ($PlatformPreflight) { $modules += 'internal/voice/callback_local_preflight_fault.sql' }
    elseif ($CustomerNoAnswer) { $modules += @('internal/voice/callback_local_physical_no_answer_receipts.sql','internal/voice/callback_local_physical_no_answer_apply.sql','internal/voice/callback_local_no_answer_custody.sql') }
    else { $modules += 'internal/voice/callback_local_manual_deferral.sql' }
    foreach ($path in $modules) {
        Get-Content (Join-Path $root $path) -Raw | & docker @exec -1
        if ($LASTEXITCODE) { throw "Apply failed for $path." }
    }
    $credentials = if ($PlatformPreflight) {
        "ALTER ROLE v2_callback_station_service_executor LOGIN PASSWORD '$identityPassword'; ALTER ROLE v2_routing LOGIN PASSWORD '$routePassword';"
    } elseif ($CustomerNoAnswer) {
        "ALTER ROLE v2_callback_no_answer_station_report LOGIN PASSWORD '$identityPassword'; ALTER ROLE v2_callback_no_answer_recipient_report LOGIN PASSWORD '$recipientPassword'; ALTER ROLE v2_callback_no_answer_apply LOGIN PASSWORD '$applierPassword'; ALTER ROLE v2_routing LOGIN PASSWORD '$routePassword';"
    } else {
        "ALTER ROLE v2_routing LOGIN PASSWORD '$routePassword'; ALTER ROLE v2_identity LOGIN PASSWORD '$identityPassword';"
    }
    $credentials | & docker @exec
    if ($LASTEXITCODE) { throw 'Could not provision clone-only credentials.' }
    $env:V2_CALL_LATER_CHROME_BOOTSTRAP_DSN = "postgres://v2_bootstrap:${bootPassword}@127.0.0.1:29348/poutine_v2?sslmode=disable"
    if ($PlatformPreflight) {
        $env:V2_PLATFORM_PREFLIGHT_MTLS_CLONE_ID = $cloneId
        $env:V2_PLATFORM_PREFLIGHT_MTLS_EXECUTOR_PASSWORD = $identityPassword
        $env:V2_CALL_LATER_CHROME_ROUTING_PASSWORD = $routePassword
        $test = '^TestInstalledPlatformPreflightDisposableMTLS$'
    } elseif ($CustomerNoAnswer) {
        $env:V2_NO_ANSWER_MTLS_CLONE_ID = $cloneId
        $env:V2_NO_ANSWER_MTLS_STATION_PASSWORD = $identityPassword
        $env:V2_NO_ANSWER_MTLS_RECIPIENT_PASSWORD = $recipientPassword
        $env:V2_NO_ANSWER_MTLS_APPLY_PASSWORD = $applierPassword
        $env:V2_CALL_LATER_CHROME_ROUTING_PASSWORD = $routePassword
        $env:V2_NO_ANSWER_MTLS_SEED = Join-Path $PSScriptRoot 'Seed-DisposableNoAnswerMTLS.sql'
        $env:V2_NO_ANSWER_MTLS_NATIVE_EVIDENCE = if ($NativeNoAnswerEvidence) { (Resolve-Path -LiteralPath $NativeNoAnswerEvidence).Path } else { '' }
        $test = '^TestInstalledNoAnswerDisposableMTLS$'
    } else {
        Get-Content (Join-Path $PSScriptRoot 'Seed-DisposableCallLaterChrome.sql') -Raw | & docker @exec -v "clone_system_id=$cloneId" -v "qa_salt=$salt" -v "qa_password_hash=$hash" -v "qa_session_hash=$(New-FixtureHex 32)"
        if ($LASTEXITCODE) { throw 'Could not seed the clone-only signed-in Wrap-up.' }
        $env:V2_CALL_LATER_CHROME_CLONE_ID = $cloneId
        $env:V2_CALL_LATER_CHROME_ROUTING_PASSWORD = $routePassword
        $env:V2_CALL_LATER_CHROME_IDENTITY_PASSWORD = $identityPassword
        $env:V2_CALL_LATER_CHROME_AGENT_PASSWORD = $agentPassword
        $test = '^TestInstalledCallLaterDisposableChrome$'
    }
    $env:GOTELEMETRY = 'off'
    $env:GOCACHE = (Join-Path $root '.cache/go-build')
    go -C $root test ./cmd/platform -count=1 -run $test -v
    if ($LASTEXITCODE) { throw 'Disposable callback qualification failed.' }
} finally {
    & docker @dockerArgs rm --force --volumes $container | Out-Null
}
