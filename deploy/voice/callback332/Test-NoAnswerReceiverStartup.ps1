[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../../..')).Path
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev',
    '-n','projectpoutine-v2','--request-timeout=15s')
$image = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$postgres = & kubectl.exe @kube get pod postgres-0 -o json | ConvertFrom-Json
if ($LASTEXITCODE -or $postgres.metadata.uid -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or
    !$postgres.status.containerStatuses[0].ready -or $postgres.status.containerStatuses[0].imageID -cne $image) {
    throw 'Expected the exact read-only installed schema source.'
}
$source = $kube + @('exec','postgres-0','--')
$roles = & kubectl.exe @source psql -XqAtw -U v2_bootstrap -d poutine_v2 -c `
    "SELECT format('CREATE ROLE %I NOLOGIN NOINHERIT;',rolname) FROM pg_roles WHERE rolname ~ '^v2_[a-z0-9_]+$' AND rolname<>'v2_bootstrap';"
if ($LASTEXITCODE -or !$roles -or ($roles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ NOLOGIN NOINHERIT;$')) {
    throw 'Unexpected source role shape.'
}
$schema = & kubectl.exe @source pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -or !$schema -or ($schema -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE )')) {
    throw 'Unexpected schema-only PostgreSQL snapshot.'
}

function New-FixturePassword {
    $bytes = New-Object byte[] 32
    $random = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $random.GetBytes($bytes); [BitConverter]::ToString($bytes).Replace('-','').ToLowerInvariant() }
    finally { $random.Dispose() }
}
$bootstrap = New-FixturePassword
$routing = New-FixturePassword
$docker = @('--context','desktop-linux')
$name = 'ppv2-no-answer-receiver-startup-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$container = & docker @docker run --detach --name $name --label ppv2.fixture=no-answer-receiver-startup `
    --publish 127.0.0.1:29348:5432 --env POSTGRES_USER=v2_bootstrap --env POSTGRES_DB=poutine_v2 --env "POSTGRES_PASSWORD=$bootstrap" $image
if ($LASTEXITCODE -or $container -cnotmatch '^[a-f0-9]{64}$') { throw 'Could not create the disposable no-answer startup clone.' }

$values = @{V2_NO_ANSWER_MTLS_CLONE_ID='';V2_CALL_LATER_CHROME_BOOTSTRAP_DSN="postgres://v2_bootstrap:${bootstrap}@127.0.0.1:29348/poutine_v2?sslmode=disable";
    V2_CALL_LATER_CHROME_ROUTING_PASSWORD=$routing;GOTELEMETRY='off';GOPROXY='off';GOSUMDB='off';GOCACHE=(Join-Path $root '.cache/go-build')}
$previous = @{}
try {
    $ready = $false
    for ($n=0; $n -lt 50; $n++) {
        & docker @docker exec $container pg_isready -q -h 127.0.0.1 -U v2_bootstrap -d poutine_v2
        if (!$LASTEXITCODE) { $ready = $true; break }
        Start-Sleep -Milliseconds 250
    }
    if (!$ready) { throw 'The no-answer startup clone did not become Ready.' }
    $psql = $docker + @('exec','-i',$container,'psql','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2')
    $cloneID = 'SELECT system_identifier FROM pg_control_system();' | & docker @psql
    if ($LASTEXITCODE -or $cloneID -cnotmatch '^[1-9][0-9]{14,19}$' -or $cloneID -ceq '7714077369538420775') {
        throw 'Unexpected disposable PostgreSQL identity.'
    }
    $roles | & docker @psql
    if ($LASTEXITCODE) { throw 'Could not restore disposable PostgreSQL roles.' }
    $schema | & docker @psql
    if ($LASTEXITCODE) { throw 'Could not restore the exact disposable PostgreSQL schema.' }
    "ALTER ROLE v2_routing LOGIN PASSWORD '$routing';" | & docker @psql
    if ($LASTEXITCODE) { throw 'Could not authorize only the disposable catalog connection.' }
    $values.V2_NO_ANSWER_MTLS_CLONE_ID = $cloneID
    foreach ($name in $values.Keys) {
        $previous[$name] = [Environment]::GetEnvironmentVariable($name,'Process')
        [Environment]::SetEnvironmentVariable($name,$values[$name],'Process')
    }
    & go.exe -C $root test ./cmd/platform -count=1 -run '^(TestInstalledNoAnswerDisposableStartup|TestCallbackNoAnswer.*)$' -v
    if ($LASTEXITCODE) { throw 'No-answer actual sealed receiver startup qualification failed.' }
} finally {
    foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name,$previous[$name],'Process') }
    & docker @docker rm --force --volumes $container | Out-Null
}
