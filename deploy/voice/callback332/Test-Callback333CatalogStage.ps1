[CmdletBinding()]
param([string]$CloneId,[string]$DatabaseOid,[string[]]$Psql,[switch]$StageAlreadyPresent)

$ErrorActionPreference = 'Stop'
if ($PSBoundParameters.Count -eq 0) {
    & (Join-Path $PSScriptRoot 'Test-CompletedStationRetirement.ps1') -CatalogStage
    return
}
if ($CloneId -cnotmatch '^[0-9]{15,20}$' -or $CloneId -ceq '7714077369538420775' -or
    $DatabaseOid -cnotmatch '^[0-9]{1,10}$' -or !$Psql -or !(Get-Command Invoke-CloneSQL -CommandType Function -ErrorAction SilentlyContinue)) {
    throw 'Expected the scoped network-isolated catalog rehearsal.'
}
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../../..')).Path
$identity = Invoke-CloneSQL 'SELECT system_identifier::text||''|''||oid::text FROM pg_control_system(),pg_database WHERE datname=current_database() AND inet_server_addr() IS NULL AND session_user=''v2_bootstrap'';'
if ($identity -cne "$CloneId|$DatabaseOid") { throw 'Refusing the catalog stage outside the exact disposable SQL endpoint.' }
. (Join-Path $root 'deploy/local/Get-Callback333CatalogStageSQL.ps1')
$sql = Get-Callback333CatalogStageSQL
$stageArgs = @('-v',"expected_system=$CloneId",'-v',"expected_db_oid=$DatabaseOid",'-v','live=false')
$catalogState = Invoke-CloneSQL 'SELECT to_regclass(''v2_voice.callback_local_deferral_install'') IS NOT NULL;'
if ($catalogState -cne $(if ($StageAlreadyPresent) { 't' } else { 'f' })) { throw 'Restored clone stage differs from the verified source.' }
$fingerprint = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Read-Callback333CatalogStageFingerprint.sql') -Raw
$before = Invoke-CloneSQL $fingerprint
if ($before -cnotmatch '^[a-f0-9]{64}$') { throw 'Could not snapshot the original clone catalog.' }

# Force an exception after all modules/marker work, before the only commit.
$commit = [regex]::Matches($sql,'(?m)^COMMIT;[ \t]*$')
if ($commit.Count -ne 1) { throw 'Expected one reviewed transaction commit.' }
$abort = 'DO $fixture$ BEGIN RAISE EXCEPTION ''intentional late 3.33 rollback''; END; $fixture$;'
$rollback = $sql.Insert($commit[0].Index,$abort + "`n")
$oldPreference = $ErrorActionPreference
try {
    $ErrorActionPreference = 'Continue'
    $diagnostics = $rollback | & docker @Psql @stageArgs 2>&1
    $exit = $LASTEXITCODE
} finally {
    $ErrorActionPreference = $oldPreference
}
if (!$exit -or ($diagnostics | Out-String) -notmatch 'intentional late 3\.33 rollback') {
    throw "The staged SQL did not reach the deliberate post-DDL rollback. $($diagnostics | Out-String)"
}
if ((Invoke-CloneSQL $fingerprint) -cne $before) {
    throw 'Rollback changed shared checks, role authority or the original catalog.'
}

$first = Invoke-CloneSQL $sql $stageArgs
$expectedFirst = if ($StageAlreadyPresent) { 'replayed' } else { 'staged' }
if ($first -cne $expectedFirst) { throw "Unexpected initial catalog result $first. Expected $expectedFirst." }
$acl = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Check-Callback333CatalogStage.sql') -Raw
$null = Invoke-CloneSQL $acl
$installed = Invoke-CloneSQL $fingerprint
if ($installed -cnotmatch '^[a-f0-9]{64}$' -or (($installed -ceq $before) -ne [bool]$StageAlreadyPresent)) {
    throw 'Catalog footprint changed unexpectedly for this source stage.'
}
$again = Invoke-CloneSQL $sql $stageArgs
if ($again -cne 'replayed') { throw "Unexpected exact replay result $again." }
$null = Invoke-CloneSQL $acl
if ((Invoke-CloneSQL $fingerprint) -cne $installed) { throw 'Exact replay changed an installed catalog object or grant.' }

# Keep the exact dark-state snapshot and independently exercise the preexisting
# authenticated completion against the newly staged shared routing checks.
$seed = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Seed-DisposableCallLaterChrome.sql') -Raw
$null = Invoke-CloneSQL $seed @('-v',"clone_system_id=$CloneId",'-v',"qa_salt=$('05'*16)",'-v',"qa_password_hash=$('06'*32)",'-v',"qa_session_hash=$('03'*32)")
$null = Invoke-CloneSQL (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Seed-CompletedStationRetirement.sql') -Raw)
$complete = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Check-CompletedStationRetirementComplete.sql') -Raw
$null = Invoke-CloneSQL $complete @('-v','expected_outcome=stored')
$null = Invoke-CloneSQL $complete @('-v','expected_outcome=replayed')
Write-Output "3.33 dark catalog rehearsal passed rollback, exact ACL/emptiness, replay, and legacy authenticated Complete ($first / $again)."
