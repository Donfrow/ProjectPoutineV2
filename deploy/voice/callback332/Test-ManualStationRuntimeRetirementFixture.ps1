param([Parameter(Mandatory)][string]$Root,[Parameter(Mandatory)][string]$CloneId)

$ErrorActionPreference = 'Stop'
$operator = Join-Path $Root 'deploy/local/Invoke-Callback333ManualRetirement.ps1'
$tokens = $null
$errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($operator,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw 'The manual runtime retirement operator did not parse.' }
$transaction = $ast.Find({ param($item) $item -is [System.Management.Automation.Language.AssignmentStatementAst] -and
    $item.Left.Extent.Text -ceq '$commit' },$false)
if (!$transaction) { throw 'The exact runtime retirement transaction was not found.' }

$null = Invoke-CloneSQL @'
BEGIN;
SET LOCAL session_replication_role='replica';
WITH p AS (
    SELECT c.tenant_id,c.attempt_id,c.switch_core,j.station_leg,j.park_seq,j.park_at,g.eligibility_id,
        convert_to('fixture original Park checkpoint','UTF8') AS park,convert_to('fixture custody attestation','UTF8') AS custody
    FROM v2_voice.callback_station_claims c JOIN station_retirement_qa.input i USING(tenant_id,attempt_id)
    JOIN v2_voice.callback_joined_attempts j USING(tenant_id,attempt_id)
    JOIN v2_voice.callback_custody_execution_grants g
      ON (g.tenant_id,g.attempt_id,g.runtime_id)=(c.tenant_id,c.attempt_id,c.runtime_id)
), checkpoint AS (
    INSERT INTO v2_voice.callback_station_park_checkpoints(tenant_id,attempt_id,switch_core,station_leg,sequence,raw_at,commit_at,
        observed_at,canonical_body,digest,recorded_at)
    SELECT tenant_id,attempt_id,switch_core,station_leg,park_seq,park_at,park_at,park_at,park,sha256(park),park_at FROM p
), custody AS (
    INSERT INTO v2_voice.callback_custody_attestations(tenant_id,attempt_id,eligibility_id,park_digest,station_leg,park_sequence,
        park_raw_at,park_commit_at,bound_at,expires_at,canonical_body,digest,recorded_at)
    SELECT tenant_id,attempt_id,eligibility_id,sha256(park),station_leg,park_seq,park_at,park_at,park_at,park_at+interval '1 second',
        custody,sha256(custody),park_at FROM p RETURNING tenant_id,attempt_id,digest
)
UPDATE v2_voice.callback_custody_execution_grants g SET custody_digest=z.digest FROM custody z
WHERE (g.tenant_id,g.attempt_id)=(z.tenant_id,z.attempt_id);
COMMIT;
'@

$meta = Invoke-CloneSQL @'
SELECT json_build_object('tenant',i.tenant_id,'binding',r.binding,'queue',r.queue_id,'attempt',i.attempt_id,'runtime',i.runtime_id,
    'request',i.request_id,'voice_pod',i.old_pod,'core',i.switch_core,'terminal_digest',i.receipt_digest,
    'plan_digest',encode(p.plan_digest,'hex')) FROM station_retirement_qa.input i
JOIN v2_voice.callback_reservations r USING(tenant_id,attempt_id)
JOIN v2_voice.callback_local_station_operator_plans p USING(tenant_id);
'@
$parameters = $meta | ConvertFrom-Json
$args = @($parameters.PSObject.Properties | ForEach-Object { '-v'; "$($_.Name)=$($_.Value)" })
$proof = [IO.File]::ReadAllText((Join-Path $Root 'deploy/local/Read-Callback333ManualRetirement.sql'))
$guard = "DO `$$ BEGIN IF (SELECT system_identifier FROM pg_control_system())<>$CloneId OR inet_server_addr() IS NOT NULL THEN RAISE EXCEPTION 'Incorrect clone'; END IF; END `$$;"
$read = "BEGIN READ ONLY; SELECT (station_commit_at<evidence_at AND retired_at IS NULL AND drained_at IS NULL) FROM ($proof) q JOIN v2_voice.callback_station_claims c USING(tenant_id,attempt_id,runtime_id); ROLLBACK;"
if ((Invoke-CloneSQL $read $args) -cne 't') { throw 'The original Park commitment did not qualify independently from terminal time.' }
$altered = @($args | ForEach-Object { if ($_ -like 'plan_digest=*') { 'plan_digest=' + ('11'*32) } else { $_ } })
if (Invoke-CloneSQL $read $altered) { throw 'An altered plan digest obtained manual retirement authority.' }
$commit = & ([scriptblock]::Create($transaction.Extent.Text + "`n`$commit"))
$example = $commit.Replace('COMMIT;','ROLLBACK;')
if ((Invoke-CloneSQL $example $args) -cne 'retired' -or (Invoke-CloneSQL $read $args) -cne 't') {
    throw 'Runtime retirement did not roll back cleanly in the clone.'
}
if ((Invoke-CloneSQL $commit $args) -cne 'retired') { throw 'The exact clone runtime retirement did not commit.' }
if ((Invoke-CloneSQL "BEGIN READ ONLY; SELECT retired_at=drained_at AND retired_at IS NOT NULL FROM ($proof) q; ROLLBACK;" $args) -cne 't') {
    throw 'Committed retirement is not reproducible from the immutable history.'
}
Write-Output 'Exact manual runtime retirement passed Park versus terminal, altered plan, rollback and committed readback checks.'
