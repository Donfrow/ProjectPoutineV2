[CmdletBinding()]
param([switch] $StageOnly,[switch] $InstalledCohort,[switch] $RenderedInstalledCohort,[switch] $LiveCommission,[switch] $TrialRecovery,[switch] $Successor)

$ErrorActionPreference = 'Stop'
if ($Successor -and (!$LiveCommission -or $TrialRecovery)) { throw 'Successor qualification requires LiveCommission only.' }
if (@($StageOnly,$InstalledCohort,$RenderedInstalledCohort,$LiveCommission | Where-Object { $_ }).Count -gt 1) { throw 'Select one exact qualification path.' }
if ($TrialRecovery -and !$LiveCommission) { throw 'Trial recovery requires the isolated live commissioning fixture.' }
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')
$source = $scope + @('exec','postgres-0','--')
$image = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$installed = & kubectl @scope get pod postgres-0 -o json | ConvertFrom-Json
if ($LASTEXITCODE -or $installed.status.containerStatuses[0].imageID -cne $image -or !$installed.status.containerStatuses[0].ready) {
    throw 'Expected the exact installed schema source.'
}
$roles = & kubectl @source psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c "SELECT 'CREATE ROLE '||quote_ident(rolname)||' NOLOGIN NOINHERIT;' FROM pg_roles WHERE rolname ~ '^v2_[a-z0-9_]+$' AND rolname<>'v2_bootstrap';"
if ($LASTEXITCODE -or !$roles -or ($roles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ NOLOGIN NOINHERIT;$')) { throw 'Unexpected read-only role shape.' }
$schema = & kubectl @source pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -or !$schema -or ($schema -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE )')) { throw 'Unexpected schema-only dump.' }
$docker = @('--context','desktop-linux')
$id = & docker @docker run --detach --network none --label ppv2.fixture=noanswer-actor-ownership `
    --env POSTGRES_USER=v2_bootstrap --env POSTGRES_DB=poutine_v2 --env POSTGRES_HOST_AUTH_METHOD=trust $image
if ($LASTEXITCODE -or $id -cnotmatch '^[a-f0-9]{64}$') { throw 'Could not create the disposable clone.' }
try {
    for ($n=0; $n -lt 40; $n++) {
        & docker @docker exec $id pg_isready -q -h 127.0.0.1 -U v2_bootstrap -d poutine_v2
        if (!$LASTEXITCODE) { break }
        Start-Sleep -Milliseconds 250
    }
    $p = $docker + @('exec','-i',$id,'psql','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2')
    $system = 'SELECT system_identifier FROM pg_control_system();' | & docker @p
    if ($LASTEXITCODE -or $system -cnotmatch '^\d{15,20}$' -or $system -ceq '7714077369538420775') { throw 'The disposable database was not independently identified.' }
    $roles | & docker @p
    if ($LASTEXITCODE) { throw 'Could not restore role shape.' }
    $schema | & docker @p
    if ($LASTEXITCODE) { throw 'Could not restore schema shape.' }
    if ($StageOnly) {
        . (Join-Path $root 'deploy/local/Get-Callback333NoAnswerOwnershipStageSQL.ps1')
        $marker = & kubectl @source psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c 'SELECT count(*)=1 AND bool_and(version=1) FROM v2_voice.callback_local_deferral_install;'
        if ($LASTEXITCODE -or $marker -cne 't') { throw 'Expected the existing nonsecret reviewed 3.33 version marker.' }
        'INSERT INTO v2_voice.callback_local_deferral_install VALUES(1);' | & docker @p
        if ($LASTEXITCODE) { throw 'Could not restore the single nonsecret version marker.' }
        $oid = 'SELECT oid FROM pg_database WHERE datname=current_database();' | & docker @p
        if ($LASTEXITCODE -or $oid -cnotmatch '^[1-9][0-9]*$') { throw 'Could not verify the disposable database OID.' }
        $params = @('-v',"expected_system=$system",'-v',"expected_db_oid=$oid",'-v','live=false')
        $sql = Get-Callback333NoAnswerOwnershipStageSQL
        $rollback = $sql -creplace '(?m)^COMMIT;$','ROLLBACK;'
        $null = $rollback | & docker @p @params
        if ($LASTEXITCODE) { throw 'Early dark staging rollback failed.' }
        $empty = "SELECT to_regclass('v2_voice.callback_333_no_answer_ownership_install') IS NULL
            AND to_regclass('v2_voice.callback_local_no_answer_actor_ownership') IS NULL
            AND NOT EXISTS (SELECT FROM pg_proc WHERE proname='acquire_callback_no_answer_actors');" | & docker @p
        if ($LASTEXITCODE -or $empty -cne 't') { throw 'Dark staging rollback left a partial catalog.' }
        $first = $sql | & docker @p @params
        if ($LASTEXITCODE -or $first -cne 'staged') { throw 'First exact dark staging failed.' }
        $second = $sql | & docker @p @params
        if ($LASTEXITCODE -or $second -cne 'replayed') { throw 'The catalog was not replayable from its immutable receipt.' }
        $tamper = $sql.Replace('CREATE FUNCTION pg_temp.callback_333_no_answer_owned_catalog()', @'
ALTER FUNCTION v2_voice.read_callback_no_answer_actor_ownership(uuid,uuid,uuid) SET statement_timeout='5s';
CREATE FUNCTION pg_temp.callback_333_no_answer_owned_catalog()
'@)
        $originalPreference = $ErrorActionPreference
        try {
            $ErrorActionPreference = 'Continue'
            $failure = @($tamper | & docker @p @params 2>&1)
            $tamperExit = $LASTEXITCODE
            $wrongMode = @(Get-Callback333NoAnswerOwnershipStageSQL 'SELECT true' 'failed-ready-abandoned' | & docker @p @params 2>&1)
            $wrongModeExit = $LASTEXITCODE
        } finally { $ErrorActionPreference = $originalPreference }
        if (!$tamperExit -or ($failure -join "`n") -cnotmatch 'immutable no-answer ownership catalog receipt changed') {
            throw 'Dark replay accepted altered routine configuration.'
        }
        if (!$wrongModeExit -or ($wrongMode -join "`n") -cnotmatch 'Unexpected exact 3.33 no-answer ownership staging target') {
            throw 'An installed proof mode was accepted by the isolated clone.'
        }
        $again = $sql | & docker @p @params
        if ($LASTEXITCODE -or $again -cne 'replayed') { throw 'Refused replay modified the exact dark catalog.' }
        Write-Output 'Inert no-answer catalog stage passed clone rollback, exact receipt replay, altered body/configuration refusal, and sealed empty roles.'
        return
    }
    $haveKernel = "SELECT to_regclass('v2_voice.callback_local_no_answer_actor_ownership') IS NOT NULL;" | & docker @p
    if ($LASTEXITCODE -or $haveKernel -cnotin @('t','f')) { throw 'Could not verify the isolated ownership catalog.' }
    if ($haveKernel -ceq 'f') {
        Get-Content -LiteralPath (Join-Path $root 'internal/voice/callback_local_no_answer_operator.sql') -Raw | & docker @p -1
        if ($LASTEXITCODE) { throw 'Could not install the isolated operator module.' }
    }
    $seed = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Seed-DisposableNoAnswerMTLS.sql') -Raw
    $boundary = $seed.IndexOf('    INSERT INTO v2_voice.callback_station_claims',[StringComparison]::Ordinal)
    if ($boundary -lt 0) { throw 'The base seed no longer has the expected preclaim boundary.' }
    $seed = $seed.Substring(0,$boundary).Replace("interval '30 seconds'","interval '1 second'").
        Replace("cutoff timestamptz:=issued+interval '8 seconds'","cutoff timestamptz:=issued+interval '35 seconds'").
        Replace("ready timestamptz:=issued+interval '4 seconds'","ready timestamptz:=issued+interval '30 seconds'")
    $checks = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Check-NoAnswerActorOwnership.sql') -Raw
    if ($LiveCommission -or $RenderedInstalledCohort) {
        # Installed schema-only dumps contain the cold catalog but no installed
        # marker data. Re-render only those exact catalog objects in this clone.
        @'
DROP TABLE IF EXISTS v2_voice.callback_333_no_answer_cohort_acquisition,
    v2_voice.callback_333_no_answer_installed_cohort,v2_voice.callback_333_06_no_answer_release;
SELECT format('DROP FUNCTION %s',p.oid::regprocedure) FROM pg_proc p
WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname IN (
    'callback_333_06_no_answer_scope','callback_333_06_kernel_acquire','callback_333_06_kernel_read','callback_333_06_kernel_close',
    'acquire_installed_callback_no_answer_actors','read_installed_callback_no_answer_actor_ownership','close_installed_callback_no_answer_actors',
    'keep_callback_333_no_answer_installed_cohort') \gexec
'@ | & docker @p
        if ($LASTEXITCODE) { throw 'Could not reset the exact cold catalog in the disposable schema only.' }
    }
    if ($LiveCommission) {
        . (Join-Path $root 'deploy/local/Get-Callback333NoAnswerInstalledCohortSQL.ps1')
        . (Join-Path $root 'deploy/local/Get-Callback333NoAnswerLiveCommissionSQL.ps1')
        $oid = 'SELECT oid FROM pg_database WHERE datname=current_database();' | & docker @p
        if ($LASTEXITCODE -or $oid -cnotmatch '^[1-9][0-9]*$') { throw 'Expected the exact clone OID.' }
        $cold = Get-Callback333NoAnswerInstalledCohortSQL -CloneSystemID $system -CloneDatabaseOID $oid | & docker @p
        if ($LASTEXITCODE -or $cold -cne 'staged') { throw 'Could not stage the cold prerequisite in the clone.' }
        $trial = if ($Successor) { '07' } else { '06' }
        # A fresh schema dump can already include the trial under test. Rebuild
        # only its empty catalog on the independently identified disposable socket.
        @"
DROP TABLE IF EXISTS v2_voice.callback_333_${trial}_live_intake,v2_voice.callback_333_${trial}_live_commission;
SELECT format('DROP FUNCTION %s',p.oid::regprocedure) FROM pg_proc p
WHERE p.pronamespace='v2_voice'::regnamespace AND
 (p.proname ~ '^(keep_|acquire_|read_|close_)?callback_333_${trial}_live_(records|actors|target|owned|kernel_acquire|kernel_close|ownership)$'
 OR p.proname='check_callback_333_${trial}_predecessor') \gexec
"@ | & docker @p
        if ($LASTEXITCODE) { throw 'Could not prepare the disposable live commissioning catalog.' }
        if ($Successor) {
            Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Seed-NoAnswerExpiredCommission.sql') -Raw | & docker @p
            if ($LASTEXITCODE) { throw 'Could not insert the expired 06 predecessor on the isolated clone.' }
        }
        $sql = Get-Callback333NoAnswerLiveCommissionSQL -Successor:$Successor -CloneSystemID $system -CloneDatabaseOID $oid
        $null = ($sql -creplace '(?m)^COMMIT;\r?$','ROLLBACK;') | & docker @p
        if ($LASTEXITCODE) { throw 'Live commissioning clone rollback did not complete.' }
        $absent = "SELECT to_regclass('v2_voice.callback_333_${trial}_live_intake') IS NULL;" | & docker @p
        if ($LASTEXITCODE -or $absent -cne 't') { throw 'The live commissioning rollback left a partial intake catalog.' }
        $null = $sql | & docker @p
        if ($LASTEXITCODE) { throw 'Live commissioning clone catalog did not stage.' }
        $cold = Get-Callback333NoAnswerInstalledCohortSQL -CloneSystemID $system -CloneDatabaseOID $oid | & docker @p
        if ($LASTEXITCODE -or $cold -cne 'replayed') { throw 'Live commissioning modified the existing cold catalog receipt.' }
        $seed = $seed.Replace("issued+interval '30 seconds'", "issued+interval '5.1 seconds'")
        $cohort = "'333d0000-0000-0000-0000-00000000008c'::uuid,"
        $checks = $checks.Replace('CREATE FUNCTION pg_temp.acquire(', (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Seed-NoAnswerLiveCommission.sql') -Raw) + "`nCREATE FUNCTION pg_temp.acquire(").
            Replace('v2_voice.acquire_callback_no_answer_actors(',"v2_voice.acquire_callback_333_06_live_actors($cohort").
            Replace('v2_voice.read_callback_no_answer_actor_ownership(',"v2_voice.read_callback_333_06_live_ownership($cohort").
            Replace('v2_voice.close_callback_no_answer_actors(',"v2_voice.close_callback_333_06_live_actors($cohort").
            Replace('p_alias boolean DEFAULT false)',"p_alias boolean DEFAULT false,p_clock interval DEFAULT interval '0 seconds',p_altered_plan boolean DEFAULT false)").
            Replace("l.ready_until-interval '1 second'", "l.ready_until-interval '2350ms'").
            Replace('l.ready_until,r.deadline,r.deadline+', 'l.ready_until+p_clock,r.deadline,r.deadline+').
            Replace("repeat('73',32),'hex'),'base64'))", "repeat('73',32),'hex'),'base64'),decode(repeat(CASE WHEN p_altered_plan THEN '56' ELSE '57' END,32),'hex'))").
            Replace("interval '0 seconds',true) THEN", @'
interval '0 seconds',true)
       OR pg_temp.acquire('333d0000-0000-0000-0000-000000000064',interval '0 seconds',false,interval '1 millisecond')
       OR pg_temp.acquire('333d0000-0000-0000-0000-000000000064',interval '0 seconds',false,interval '0 seconds',true) THEN
'@).
            Replace("IF EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership)", "IF EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake) OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership)")
        if ($Successor) {
            $checks = $checks.Replace('333_06_live_', '333_07_live_').Replace('333dec1606','333dec1607')
            $seed = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Check-NoAnswerSuccessor.sql') -Raw) + "`n" + $seed
            # Exercise the final SQL against the current schema before spending a
            # signed trial. An empty successor cannot satisfy any closure proof.
            $close = Get-Content -LiteralPath (Join-Path $root 'deploy/local/Read-Callback333ClosedNoAnswer.sql') -Raw
            $close = $close.Replace('333_06_live_', '333_07_live_').Replace('333dec1606','333dec1607').
                Replace('__PLAN__',"'{}'::jsonb").Replace('__ROLES__',"'v2_callback_no_answer_apply'")
            $close = $close -creplace '__[A-Z_]+_REVISION__','2' -creplace '__[A-Z_]+_(LEAF|DIGEST)__',('a'*64) `
                -creplace '__[A-Z_]+_AT__','2026-12-01T00:00:00Z' -creplace '__[A-Z_]+__','333d0000-0000-0000-0000-000000000001'
            $empty = $close | & docker @p
            if ($LASTEXITCODE -or $empty -cne 'f') { throw 'The empty successor did not deny the final closure proof.' }
        }
        $checks += "`nSELECT '$trial commissioned clone exact intake, rollback and reseal passed.';"
    }
    if ($InstalledCohort -or $RenderedInstalledCohort) {
        if ($RenderedInstalledCohort) {
            . (Join-Path $root 'deploy/local/Get-Callback333NoAnswerInstalledCohortSQL.ps1')
            $oid = 'SELECT oid FROM pg_database WHERE datname=current_database();' | & docker @p
            if ($LASTEXITCODE -or $oid -cnotmatch '^[1-9][0-9]*$') { throw 'Expected the exact clone OID.' }
            $sql = Get-Callback333NoAnswerInstalledCohortSQL -CloneSystemID $system -CloneDatabaseOID $oid
            $preview = $sql | & docker @p -v 'preview=true'
            if ($LASTEXITCODE -or $preview -cne 'ready') { throw 'The rendered 06 read-only preview was not ready.' }
            $withoutCommit = $sql -creplace '(?m)^COMMIT;\r?$','ROLLBACK;'
            $null = $withoutCommit | & docker @p
            if ($LASTEXITCODE) { throw 'The rendered 06 catalog did not reach its final rollback.' }
            $absent = "SELECT to_regclass('v2_voice.callback_333_06_no_answer_release') IS NULL AND NOT EXISTS (SELECT FROM pg_proc WHERE proname='callback_333_06_kernel_acquire');" | & docker @p
            if ($LASTEXITCODE -or $absent -cne 't') { throw 'Rendered 06 staging rollback left a partial catalog.' }
            $wrong = Get-Callback333NoAnswerInstalledCohortSQL -CloneSystemID $system -CloneDatabaseOID '1'
            $oldPreference = $ErrorActionPreference
            try { $ErrorActionPreference = 'Continue'; $refusal = $wrong | & docker @p 2>&1; $refused = $LASTEXITCODE }
            finally { $ErrorActionPreference = $oldPreference }
            if (!$refused -or ($refusal -join "`n") -cnotmatch 'Unexpected exact 06 PostgreSQL target') {
                throw 'The rendered 06 catalog accepted a wrong database OID.'
            }
            $staged = $sql | & docker @p
            if ($LASTEXITCODE -or $staged -cne 'staged') { throw 'Could not stage the rendered 06 catalog on the exact disposable socket.' }
            $replay = $sql | & docker @p
            if ($LASTEXITCODE -or $replay -cne 'replayed') { throw 'The exact cold 06 receipt did not replay.' }
            $tampered = $sql.Replace('DO $verify$', @'
ALTER FUNCTION v2_voice.callback_333_06_no_answer_scope(uuid,uuid,uuid) SET statement_timeout='1s';
DO $verify$
'@)
            try { $ErrorActionPreference = 'Continue'; $refusal = $tampered | & docker @p 2>&1; $refused = $LASTEXITCODE }
            finally { $ErrorActionPreference = $oldPreference }
            if (!$refused -or ($refusal -join "`n") -cnotmatch 'The immutable cold 06 ownership catalog receipt changed') {
                throw 'The rendered 06 receipt accepted a changed routine configuration.'
            }
            $after = $sql | & docker @p -v 'preview=true'
            if ($LASTEXITCODE -or $after -cne 'ready') { throw 'The rejected change altered the cold 06 receipt.' }
            $readbacks = @'
const assert = require('node:assert/strict');
const { readInstalledNoAnswerReceipt, readInstalledNoAnswerOutcome } = require('./deploy/local/Callback333NoAnswerProof.cjs');
const id = n => `333dec16-0000-4000-8000-${String(n).padStart(12, '0')}`;
const scope = { ...Object.fromEntries(['tenant','attempt','runtime','interaction','queue','binding','source','agent','switchCore',
    'adapterBoot','cohort','nonce','acquisitionToken'].map((key, index) => [key,id(index + 1)])), offerRevision: 2,
    claimDeadline: '2027-01-15T08:00:06.123456Z', originalEnqueuedAt: '2027-01-15T07:59:47.654321Z',
    stationLeaf: 'a'.repeat(64), recipientLeaf: 'b'.repeat(64), applyLeaf: 'c'.repeat(64), role: 'recipient' };
const collect = query => { process.stdout.write(query + '\n'); return ''; };
(async () => {
    await assert.rejects(readInstalledNoAnswerReceipt(collect,scope,'d'.repeat(64)), /No exact independent/);
    await assert.rejects(readInstalledNoAnswerOutcome(collect,scope,{ input: { tenant:scope.tenant,attempt:scope.attempt,
        runtime:scope.runtime,stationDigest:'d'.repeat(64),recipientDigest:'e'.repeat(64) }}), /No exact independent/);
})().catch(error => { process.stderr.write(error.message); process.exitCode = 1; });
'@
            Push-Location $root
            try { $queries = $readbacks | & node - } finally { Pop-Location }
            if ($LASTEXITCODE -or $queries.Count -lt 2) { throw 'Could not render both exact no-answer readback queries.' }
            $verified = @(("BEGIN READ ONLY;`n" + ($queries -join "`n") + "`nROLLBACK;") | & docker @p)
            if ($LASTEXITCODE -or $verified.Count) { throw 'The no-answer readbacks failed on the disposable schema or found a foreign attempt.' }
        } else {
            Get-Content -LiteralPath (Join-Path $root 'internal/voice/callback_local_no_answer_installed_cohort.sql') -Raw | & docker @p -1
            if ($LASTEXITCODE) { throw 'Could not install the successor on the disposable socket.' }
        }
        $checks = $checks.Replace('CREATE FUNCTION pg_temp.acquire(', (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Check-NoAnswerInstalledCohort.sql') -Raw) + "`nCREATE FUNCTION pg_temp.acquire(")
        $cohort = "'333d0000-0000-0000-0000-00000000008c'::uuid,"
        $checks = $checks.Replace('v2_voice.acquire_callback_no_answer_actors(',"v2_voice.acquire_installed_callback_no_answer_actors($cohort").
            Replace('v2_voice.read_callback_no_answer_actor_ownership(',"v2_voice.read_installed_callback_no_answer_actor_ownership($cohort").
            Replace('v2_voice.close_callback_no_answer_actors(',"v2_voice.close_installed_callback_no_answer_actors($cohort").
            Replace("CASE WHEN p_alias THEN '51' ELSE", "CASE WHEN p_alias THEN '54' ELSE")
        $checks += Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Check-NoAnswerInstalledCohortClosed.sql') -Raw
    }
    $result = @((($seed + $checks) | & docker @p))
    $expected = if ($LiveCommission) {"$trial commissioned clone exact intake, rollback and reseal passed."}
        elseif ($InstalledCohort -or $RenderedInstalledCohort) {'Exact successor cohort and all three sealed roles passed.'}
        else {'Exact no-answer acquisition, ownership readback, rollback, and three-role reseal passed.'}
    if ($LASTEXITCODE -or $result[-1] -cne $expected) {
        throw 'No-answer actor ownership qualification failed.'
    }
    Write-Output $result[-1]
    if ($TrialRecovery) { & (Join-Path $PSScriptRoot 'Test-NoAnswerTrialRecoveryFixture.ps1') -DockerPsql $p -SystemID $system -DatabaseOID $oid }
} finally {
    & docker @docker rm --force --volumes $id | Out-Null
}
