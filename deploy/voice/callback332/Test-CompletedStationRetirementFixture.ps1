param([string]$Root,[string]$CloneId,[string]$DatabaseOid,[string[]]$Psql)

$ErrorActionPreference = 'Stop'
foreach ($file in @('Seed-CompletedStationRetirement.sql')) {
    $null = Invoke-CloneSQL (Get-Content -LiteralPath (Join-Path $PSScriptRoot $file) -Raw)
}
. (Join-Path $Root 'deploy/local/Get-CallbackCompletedStationRetirementSQL.ps1')
$retirement = Get-CallbackCompletedStationRetirementSQL
$sql = $retirement.SQL
$priorScope = Invoke-CloneSQL 'SELECT encode(sha256(convert_to(prosrc,''UTF8'')),''hex'') FROM pg_proc WHERE oid=''v2_voice.callback_physical_completion_scope(uuid,uuid,uuid,bytea)''::regprocedure;'
if ($priorScope -cnotin @('453a84dd4b15e38cb5d1d080c14c99e834a5a7e2913e8d3035e80c5222eb8cef',$retirement.ScopeHash)) {
    throw "Exact completion scope did not restore: $priorScope."
}
$input = Invoke-CloneSQL 'SELECT tenant_id,attempt_id,runtime_id,switch_core,old_pod,receipt_digest,request_id FROM station_retirement_qa.input;'
$fields = $input -split '\|'
if ($fields.Count -ne 7 -or $fields[5] -cnotmatch '^[0-9a-f]{64}$') { throw 'Missing exact cloned attempt.' }
$base = @('-v',"expected_system=$CloneId",'-v',"expected_db_oid=$DatabaseOid",'-v','live=false','-v',"tenant=$($fields[0])",
    '-v',"attempt=$($fields[1])",'-v',"runtime=$($fields[2])",'-v',"old_core=$($fields[3])",'-v',"old_pod=$($fields[4])",
    '-v',"receipt_digest=$($fields[5])",'-v',"completion_request=$($fields[6])",'-v',"scope_hash=$($retirement.ScopeHash)")

function Expect-RetirementDenial([string]$Description,[string]$Expected,[string[]]$Override = @()) {
    $oldPreference = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $diagnostics = $sql | & docker @Psql @base @Override 2>&1
        if (!$LASTEXITCODE -or ($diagnostics -match '^(retired|replayed)$')) { throw "Unsafe retirement accepted: $Description." }
        $reason = ($diagnostics | Out-String)
        if ($reason -notmatch [regex]::Escape($Expected)) {
            throw "Unexpected denial for $Description. $reason"
        }
    } finally {
        $ErrorActionPreference = $oldPreference
    }
    $state = Invoke-CloneSQL 'SELECT settled_at IS NULL FROM v2_voice.callback_station_claims;'
    if ($state -cne 't') { throw "Denial modified the claim: $Description." }
}

Expect-RetirementDenial 'before authenticated Complete' 'The exact callback is not completed'
$complete = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Check-CompletedStationRetirementComplete.sql') -Raw
$null = Invoke-CloneSQL $complete @('-v','expected_outcome=stored')
Expect-RetirementDenial 'changed Complete request' 'query returned no rows' @('-v','completion_request=333a0000-0000-0000-0000-000000000090')
Expect-RetirementDenial 'foreign tenant' 'query returned no rows' @('-v','tenant=333a0000-0000-0000-0000-000000000091')
Expect-RetirementDenial 'changed terminal digest' 'query returned no rows' @('-v',"receipt_digest=$('af'*32)")
$before = Invoke-CloneSQL (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Read-CompletedStationRetirementHistory.sql') -Raw)
if (($null -eq $before) -or $before -cnotmatch '^[a-f0-9]{64}$') { throw 'Missing protected transaction history hash.' }
$rollback = $sql.Replace('COMMIT;','ROLLBACK;')
if ($rollback -ceq $sql -or (Invoke-CloneSQL $rollback $base) -cne 'retired' -or
    (Invoke-CloneSQL 'SELECT settled_at IS NULL FROM v2_voice.callback_station_claims;') -cne 't' -or
    (Invoke-CloneSQL 'SELECT retired_at IS NULL AND drained_at IS NULL FROM v2_voice.callback_station_runtimes;') -cne 't' -or
    (Invoke-CloneSQL 'SELECT encode(sha256(convert_to(prosrc,''UTF8'')),''hex'') FROM pg_proc WHERE oid=''v2_voice.callback_physical_completion_scope(uuid,uuid,uuid,bytea)''::regprocedure;') -cne $priorScope) {
    throw 'Retirement rollback did not retain the original function, claim and runtime.'
}
if ((Invoke-CloneSQL $sql $base) -cne 'retired') { throw 'Did not retire the exact completed scope.' }
$stamp = Invoke-CloneSQL @'
SELECT c.settled_at FROM v2_voice.callback_station_claims c
JOIN v2_voice.callback_station_runtimes v USING(tenant_id,runtime_id)
JOIN station_retirement_qa.input i USING(tenant_id,attempt_id,runtime_id)
WHERE c.settlement_kind='station-terminal' AND (c.station_leg,c.evidence_at)=(i.station_leg,i.station_raw_at)
    AND c.evidence_at<>i.recipient_raw_at AND c.settled_at=v.retired_at AND c.settled_at=v.drained_at;
'@
if (!$stamp) { throw 'Settlement did not match the original Station leg and raw time.' }
if ((Invoke-CloneSQL $sql $base) -cne 'replayed' -or (Invoke-CloneSQL 'SELECT settled_at FROM v2_voice.callback_station_claims;') -cne $stamp) {
    throw 'Retirement replay changed the original stamp.'
}
$null = Invoke-CloneSQL $complete @('-v','expected_outcome=replayed')
$after = Invoke-CloneSQL (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Read-CompletedStationRetirementHistory.sql') -Raw)
if ($after -cne $before) { throw 'Retirement changed protected completion history.' }
Write-Output 'Completed station retirement passed authenticated Complete, rollback, exact settlement and replay in the isolated clone.'
