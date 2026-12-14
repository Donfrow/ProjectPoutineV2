[CmdletBinding()]
param([Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $MigrationSHA256)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'--request-timeout=85s')
$installed = 'projectpoutine-v2'
$suffix = [Guid]::NewGuid().ToString('N').Substring(0,12)
$namespace = "voice-epoch-zero-$suffix"
$database = 'poutine_v2'
$image = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$uid = ''

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped V2 enrollment rehearsal command failed.' }
}

function Invoke-EnrollmentSQL([string] $Statement, [string] $ExpectedError = '', [switch] $Maintenance) {
    $target = if ($Maintenance) { 'postgres' } else { $database }
    $saved = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $reply = @($Statement | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec `
            'export PGPASSWORD=$(cat /station-db/pg-password); exec psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d $1' `
            sh $target 2>&1)
        $status = $LASTEXITCODE
    } finally { $ErrorActionPreference = $saved }
    $body = ($reply -join "`n").Trim()
    if ($ExpectedError) {
        if ($status -eq 0 -or $body -notmatch $ExpectedError) { throw "Expected scratch SQL refusal failed: $body" }
        return
    }
    if ($status -ne 0) { throw "Enrollment scratch SQL failed: $body" }
    return $body
}

function Get-EnrollmentIdentity([string] $Namespace, [string] $Pod, [string] $Name) {
    Kube -n $Namespace exec $Pod '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d $Name -c `
        'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database())'
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $installed -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 context.'
}
$postgresUid = Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}'
$sourceIdentity = Get-EnrollmentIdentity $installed 'postgres-0' 'poutine_v2'
if ($postgresUid -cnotmatch '^[a-f0-9-]{36}$' -or $sourceIdentity -cnotmatch '^[1-9][0-9]{9,19}\|[1-9][0-9]{0,9}$') {
    throw 'Could not identify the installed PostgreSQL server.'
}
$sourceRoleSQL = @'
SELECT 'CREATE ROLE '||quote_ident(rolname)||CASE WHEN rolcanlogin THEN ' LOGIN' ELSE ' NOLOGIN' END||
        ' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;'
FROM pg_roles WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap'
    AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls)
ORDER BY rolname;
'@
$sourceRoles = @($sourceRoleSQL | & $kubectl @scope -n $installed exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
if ($LASTEXITCODE -ne 0 -or !$sourceRoles -or
    ($sourceRoles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ (LOGIN|NOLOGIN) NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;$')) {
    throw 'Installed nonsecret role shape is outside the reviewed pre-install baseline.'
}
$dump = @(Kube -n $installed exec postgres-0 '--' pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2)
if (!$dump -or ($dump -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) {
    throw 'Installed schema dump contained an unexpected command.'
}

try {
    $definition = @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=@{'projectpoutine.qa/epoch-zero'=$suffix}}}
    $created = ($definition | ConvertTo-Json -Depth 8 -Compress | & $kubectl @scope create -f - -o json) | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or $created.metadata.name -cne $namespace -or $created.metadata.labels.'projectpoutine.qa/epoch-zero' -cne $suffix -or
        $created.metadata.uid -cnotmatch '^[0-9a-f-]{36}$') { throw 'Could not create exact disposable Station namespace.' }
    $uid = $created.metadata.uid
    $start = @'
set -eu
umask 077
mkdir -m 0700 /station-db/data
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >/station-db/pg-password
test "$(wc -c </station-db/pg-password)" = 64
initdb -D /station-db/data -U v2_bootstrap --auth-local=scram-sha-256 --auth-host=reject --pwfile=/station-db/pg-password --no-locale >/dev/null
exec postgres -D /station-db/data -c listen_addresses= -c shared_buffers=32MB -k /station-db
'@
    $policy = @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny';namespace=$namespace};
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $pod = @{apiVersion='v1';kind='Pod';metadata=@{name='postgres';namespace=$namespace;labels=@{'projectpoutine.qa/epoch-zero'=$suffix}};spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=240;
        securityContext=@{fsGroup=999;seccompProfile=@{type='RuntimeDefault'}};
        volumes=@(@{name='database';emptyDir=@{sizeLimit='256Mi'}});containers=@(@{
            name='postgres';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$start.Replace("`r`n","`n"));
            env=@(@{name='PGHOST';value='/station-db'},@{name='HOME';value='/station-db'});
            securityContext=@{runAsUser=999;runAsGroup=999;runAsNonRoot=$true;allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}};
            resources=@{requests=@{memory='128Mi';cpu='100m'};limits=@{memory='448Mi';cpu='2'}};
            readinessProbe=@{exec=@{command=@('pg_isready','-U','v2_bootstrap','-d','postgres')};periodSeconds=1};
            volumeMounts=@(@{name='database';mountPath='/station-db'})})}}
    $policy | ConvertTo-Json -Depth 15 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not deny disposable server network access.' }
    $pod | ConvertTo-Json -Depth 20 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not start independent disposable Station PostgreSQL.' }
    Kube -n $namespace wait --for=condition=Ready pod/postgres --timeout=40s | Out-Null
    $actualPod = (Kube -n $namespace get pod postgres -o json) | ConvertFrom-Json
    $runtimeImage = $image.Replace(':16.16-bookworm@','@')
    if (@($actualPod.status.containerStatuses).Count -ne 1 -or $actualPod.spec.containers[0].image -cne $image -or
        $actualPod.status.containerStatuses[0].imageID -cne $runtimeImage -or
        $actualPod.metadata.uid -ceq $postgresUid) { throw 'Independent PostgreSQL pod identity or image differed.' }
    Invoke-EnrollmentSQL ($sourceRoles -join "`n") -Maintenance | Out-Null
    Invoke-EnrollmentSQL "CREATE DATABASE $database OWNER v2_bootstrap;" -Maintenance | Out-Null
    Invoke-EnrollmentSQL "GRANT CREATE ON DATABASE $database TO v2_schema_owner;" -Maintenance | Out-Null
    $identity = (Invoke-EnrollmentSQL 'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database());') -split '\|'
    if ($identity.Count -ne 2 -or $identity[0] -ceq ($sourceIdentity -split '\|')[0]) { throw 'The release rehearsal server is not independent.' }
    Invoke-EnrollmentSQL ("BEGIN;`n" + ($dump -join "`n") + "`nCOMMIT;") | Out-Null
    $promotionPath = Join-Path $root 'internal/voice/callback_local_station_promotion_epoch_zero.sql'
    $promotion = Get-Content -LiteralPath $promotionPath -Raw -Encoding UTF8
    $promotionHash = (Get-FileHash -LiteralPath $promotionPath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($promotionHash -cne $MigrationSHA256 -or $identity[0] -cnotmatch '^[1-9][0-9]{9,19}$' -or
        $identity[1] -cnotmatch '^[1-9][0-9]{0,9}$') { throw 'Unexpected delta digest or scratch target identity.' }
    $promotion = $promotion.Replace('__OPERATOR_SYSTEM_IDENTIFIER__',$identity[0]).Replace('__OPERATOR_DATABASE_OID__',$identity[1])
    $migration = "BEGIN; SET LOCAL lock_timeout='2s'; SET LOCAL statement_timeout='10s';`n$promotion`n"
    $fingerprint = @"
SELECT encode(sha256(convert_to(pg_get_functiondef('v2_voice.pilot_promote_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid)'::regprocedure),'UTF8')),'hex')
    || '|' || has_column_privilege('v2_callback_enrollment_definer','v2_voice.callback_local_station_operator_plans','tenant_id','SELECT');
"@
    $old = Invoke-EnrollmentSQL $fingerprint
    if ($old -cne 'ede3d3ed5fa5ec651bd97f2c0f6d315eddb44d096be948ca2268f62a8ce91151|false') {
        throw 'The scratch clone did not start at the exact pre-delta function and ACL.'
    }
    Invoke-EnrollmentSQL ($migration + "SELECT 1/0;`nCOMMIT;") -ExpectedError '22012'
    if ((Invoke-EnrollmentSQL $fingerprint) -cne $old) { throw 'A late error left migration effects behind.' }
    Invoke-EnrollmentSQL ($migration + 'COMMIT;') | Out-Null
    $new = Invoke-EnrollmentSQL $fingerprint
    if ($new -cnotmatch '^[a-f0-9]{64}\|true$' -or $new -ceq $old) { throw 'The exact committed promotion delta was absent.' }
    Invoke-EnrollmentSQL ($migration + 'COMMIT;') | Out-Null
    if ((Invoke-EnrollmentSQL $fingerprint) -cne $new) { throw 'Rerunning the delta changed the installed shape again.' }
    Write-Output "Loaded the installed schema-only clone on independent PostgreSQL and checked exact delta rollback and replay. SQL SHA-256 $promotionHash."
    $work = Join-Path $root "bin/projectpoutine-v2/$namespace"
    New-Item -ItemType Directory -Path $work | Out-Null
    try {
        $moduleFile = Join-Path $work 'test.mod'
        Copy-Item -LiteralPath (Join-Path $root 'go.mod') -Destination $moduleFile
        Copy-Item -LiteralPath (Join-Path $root 'go.sum') -Destination (Join-Path $work 'test.sum')
        $runtime = Join-Path $root 'bin/projectpoutine-v2'
        $settings = @{GOOS='linux';GOARCH='amd64';CGO_ENABLED='0';GOCACHE=(Join-Path $runtime 'go-cache');
            GOMODCACHE=(Join-Path $runtime 'go-module-cache');GOTOOLCHAIN='local';GOPROXY='off';GOSUMDB='off';GOENV='off';GOWORK='off';GOFLAGS=''}
        $previous = @{}
        foreach ($name in $settings.Keys) { $previous[$name] = [Environment]::GetEnvironmentVariable($name) }
        Push-Location $root
        try {
            foreach ($name in $settings.Keys) { [Environment]::SetEnvironmentVariable($name,$settings[$name]) }
            $env:GOOS='linux';$env:GOARCH='amd64';$env:CGO_ENABLED='0'
            $binary = Join-Path $work 'promotion-test'
            & go.exe test -mod=mod "-modfile=$moduleFile" -c -trimpath -tags callbackenrollmentqa -o $binary ./internal/routing
            if ($LASTEXITCODE -ne 0) { throw 'Could not compile the offline enrollment qualification.' }
            $digest = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
            Kube -n $namespace cp "bin/projectpoutine-v2/$namespace/promotion-test" 'postgres:/station-db/promotion-test' --no-preserve=true | Out-Null
            Write-Output "Signed-in routing qualification binary SHA-256 $digest."
        } finally {
            foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name,$previous[$name]) }
            Pop-Location
        }
        $probe = @"
set -eu
test "`$(sha256sum /station-db/promotion-test | cut -d ' ' -f1)" = '$digest'
chmod 0500 /station-db/promotion-test
export PGPASSWORD=`$(cat /station-db/pg-password)
export V2_EPOCH_ZERO_QA_SYSTEM='$($identity[0])'
exec /station-db/promotion-test -test.run '^TestCallbackStationPromotionEpochZeroPostgres$' -test.v -test.timeout 45s
"@
        $probe | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
        if ($LASTEXITCODE -ne 0) { throw 'Independent enrollment promotion qualification failed.' }
    } finally {
        if (Test-Path -LiteralPath $work) {
            $resolved = (Resolve-Path -LiteralPath $work).Path
            $expected = Join-Path (Resolve-Path -LiteralPath (Join-Path $root 'bin/projectpoutine-v2')).Path $namespace
            if ($resolved -cne $expected -or $namespace -cnotmatch '^voice-epoch-zero-[a-f0-9]{12}$') { throw 'Unexpected qualification build directory.' }
            Remove-Item -LiteralPath $resolved -Recurse -Force
        }
    }
} finally {
    if ($uid) {
        $object = (Kube get namespace $namespace -o json) | ConvertFrom-Json
        if ($object.metadata.uid -cne $uid -or $object.metadata.labels.'projectpoutine.qa/epoch-zero' -cne $suffix) {
            throw 'Disposable namespace identity changed. Cleanup was refused.'
        }
        $delete = @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$uid}} | ConvertTo-Json -Compress
        $delete | & $kubectl @scope delete --raw "/api/v1/namespaces/$namespace" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not remove the exact disposable namespace.' }
        Kube wait --for=delete "namespace/$namespace" --timeout=65s | Out-Null
        Write-Output "Removed exact disposable promotion namespace $namespace by UID."
    }
    if ((Get-EnrollmentIdentity $installed 'postgres-0' 'poutine_v2') -cne $sourceIdentity -or
        (Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUid) {
        throw 'Installed PostgreSQL identity changed during the independent release rehearsal.'
    }
}
