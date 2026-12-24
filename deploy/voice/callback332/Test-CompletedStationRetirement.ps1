[CmdletBinding()]
param([switch]$CatalogStage,[switch]$ManualSettlement,[switch]$VerifyManualResume,[switch]$VerifyManualReseal)

$ErrorActionPreference = 'Stop'
if ($CatalogStage -and $ManualSettlement) { throw 'Select one clone qualification.' }
if (($VerifyManualResume -or $VerifyManualReseal) -and !$ManualSettlement) { throw 'Manual resume and reseal require the settlement qualification.' }
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../../..')).Path
$source = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')
$postgres = & kubectl @source get pod postgres-0 -o json | ConvertFrom-Json
$image = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
if ($postgres.status.containerStatuses[0].imageID -cne $image -or !$postgres.status.containerStatuses[0].ready) { throw 'Expected the pinned installed PostgreSQL source.' }
$read = $source + @('exec','postgres-0','--')
$roleQuery = "SELECT 'CREATE ROLE '||quote_ident(rolname)||' NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;' FROM pg_roles WHERE rolname ~ '^v2_[a-z0-9_]+$' AND rolname<>'v2_bootstrap' ORDER BY rolname;"
$roles = & kubectl @read psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $roleQuery
if ($LASTEXITCODE -or !$roles -or ($roles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;$')) { throw 'Unexpected nonsecret role shape.' }
$schema = & kubectl @read pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -or !$schema -or ($schema -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) { throw 'Unexpected installed catalog dump.' }
$markers = & kubectl @read pg_dump --data-only --inserts --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2 -t v2_voice.callback_sealed_physical_install -t v2_routing.callback_delivery_compatibility_install
if ($LASTEXITCODE -or @($markers -cmatch '^INSERT INTO v2_voice.callback_sealed_physical_install ').Count -ne 1 -or
    @($markers -cmatch '^INSERT INTO v2_routing.callback_delivery_compatibility_install ').Count -ne 1 -or
    ($markers -cmatch '^INSERT INTO (?!(?:v2_voice.callback_sealed_physical_install|v2_routing.callback_delivery_compatibility_install) )')) {
    throw 'Expected the two reviewed nonsecret release markers.'
}
. (Join-Path $PSScriptRoot 'Read-Callback333CloneMarker.ps1')
$stageMarker = Read-Callback333CloneMarker -Root $root -KubeExec $read
$stageAlreadyPresent = [bool]$stageMarker
if ($stageAlreadyPresent) {
    $markers += $stageMarker
}

$docker = @('--context','desktop-linux')
$kind = if ($CatalogStage) { 'callback333-catalog-stage' } else { 'completed-station-retirement' }
$name = 'ppv2-' + $kind + '-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$container = & docker @docker run --detach --name $name --label "ppv2.fixture=$kind" --network none `
    --env POSTGRES_USER=v2_bootstrap --env POSTGRES_DB=poutine_v2 --env POSTGRES_HOST_AUTH_METHOD=trust $image
if ($LASTEXITCODE -or $container -cnotmatch '^[a-f0-9]{64}$') { throw 'Could not create isolated clone.' }
try {
    $ready = $false
    for ($pass = 0; $pass -lt 60; $pass++) {
        & docker @docker exec $container pg_isready -q -h 127.0.0.1 -U v2_bootstrap -d poutine_v2
        if (!$LASTEXITCODE) { $ready = $true; break }
        Start-Sleep -Milliseconds 250
    }
    if (!$ready) { throw 'The isolated clone did not reach readiness.' }
    $psql = $docker + @('exec','-i','--env','PGOPTIONS=-c client_min_messages=warning',$container,'sh','-ec',
        'tr -d ''\r'' | psql "$@"','sh','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2')
    $identity = 'SELECT system_identifier::text||''|''||oid::text FROM pg_control_system(),pg_database WHERE datname=current_database();' | & docker @psql
    if ($LASTEXITCODE -or $identity -cnotmatch '^([0-9]{15,20})\|([0-9]{1,10})$' -or $Matches[1] -ceq '7714077369538420775') { throw 'Unexpected disposable cluster identity.' }
    $cloneId, $dbOid = $identity.Split('|')
    function Invoke-CloneSQL([string[]]$Text, [string[]]$Arguments = @()) {
        $output = $Text | & docker @psql @Arguments
        if ($LASTEXITCODE) { throw "Disposable psql failed with $LASTEXITCODE." }
        return $output
    }
    $null = Invoke-CloneSQL $roles
    $null = Invoke-CloneSQL $schema
    $null = Invoke-CloneSQL $markers
    if ($CatalogStage) {
        & (Join-Path $PSScriptRoot 'Test-Callback333CatalogStage.ps1') -CloneId $cloneId -DatabaseOid $dbOid -Psql $psql -StageAlreadyPresent:$stageAlreadyPresent
        return
    }
    if (!$stageAlreadyPresent) {
        $null = Invoke-CloneSQL (Get-Content -LiteralPath (Join-Path $root 'internal/voice/callback_local_deferral.sql') -Raw) @('-1')
        if ($ManualSettlement) {
            $null = Invoke-CloneSQL (Get-Content -LiteralPath (Join-Path $root 'internal/voice/callback_local_manual_deferral.sql') -Raw) @('-1')
        }
    }
    $seed = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Seed-DisposableCallLaterChrome.sql') -Raw
    if (!$ManualSettlement -or $VerifyManualReseal) { $seed = $seed.Replace("fingerprint,due,'connected'", "fingerprint,clock_timestamp()-interval '1 second','connected'") }
    $null = Invoke-CloneSQL $seed @('-v',"clone_system_id=$cloneId",'-v',"qa_salt=$('05'*16)",'-v',"qa_password_hash=$('06'*32)",'-v',"qa_session_hash=$('03'*32)")
    if ($ManualSettlement) {
        $migration = Get-Content -LiteralPath (Join-Path $root 'internal/voice/callback_local_manual_deferral_settlement.sql') -Raw
        $null = Invoke-CloneSQL $migration @('-1')
        $null = Invoke-CloneSQL $migration @('-1')
        $fixture = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Seed-CompletedStationRetirement.sql') -Raw
        $null = Invoke-CloneSQL ($fixture.Substring(0,$fixture.IndexOf('UPDATE v2_voice.observations')) + 'COMMIT;')
        $null = Invoke-CloneSQL (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Check-ManualStationSettlement.sql') -Raw)
        if ($VerifyManualResume) {
            $fixture = Invoke-CloneSQL (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Read-ManualStationResumeFixture.sql') -Raw)
            $fixture | & node (Join-Path $PSScriptRoot 'disposable-manual-resume-reader.cjs') $container $cloneId
            if ($LASTEXITCODE) { throw 'The installed Call Later resume reader rejected the clone result.' }
        }
        if ($VerifyManualReseal) {
            & (Join-Path $PSScriptRoot 'Test-ManualStationResealFixture.ps1') -Root $root
            if ($VerifyManualResume) { & (Join-Path $PSScriptRoot 'Test-ManualStationRuntimeRetirementFixture.ps1') -Root $root -CloneId $cloneId }
        }
        Write-Output 'Manual Call Later claim settlement and rollback passed on the installed-schema clone.'
        return
    }
    & (Join-Path $PSScriptRoot 'Test-CompletedStationRetirementFixture.ps1') -Root $root -CloneId $cloneId -DatabaseOid $dbOid -Psql $psql
} finally {
    & docker @docker rm --force --volumes $container | Out-Null
}
