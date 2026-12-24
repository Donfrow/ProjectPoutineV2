param([Parameter(Mandatory)][string]$Root)

$ErrorActionPreference = 'Stop'
$operator = Join-Path $Root 'deploy/local/Invoke-CallbackStationOperator.ps1'
$tokens = $null
$errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($operator,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw 'The installed operator did not parse.' }
$definition = $ast.Find({ param($item) $item -is [System.Management.Automation.Language.FunctionDefinitionAst] -and
    $item.Name -ceq 'Read-PhysicalResealProof' },$false)
if (!$definition) { throw 'The installed readback function was not found.' }
. ([scriptblock]::Create($definition.Extent.Text))

$planSQL = '''{"scope":"manual-reseal-clone"}''::jsonb'
$generation = '333a0000-0000-0000-0000-000000000044'
$seed = @"
BEGIN;
SET LOCAL session_replication_role='replica';
INSERT INTO v2_voice.callback_local_station_operator_plans(tenant_id,station_generation,plan_digest)
SELECT tenant_id,'$generation',sha256(convert_to(($planSQL)::text,'UTF8')) FROM station_retirement_qa.input;
INSERT INTO v2_voice.callback_local_station_native_arms(tenant_id,station_generation,attempt_id,runtime_id,claim_role,
    witness_role,claim_leaf,witness_leaf,armed_at,deadline,witness_report_until)
SELECT c.tenant_id,'$generation',c.attempt_id,c.runtime_id,'v2_callback_station_service_executor'::regrole,
    'v2_callback_station_witness'::regrole,decode(repeat('11',32),'hex'),decode(repeat('22',32),'hex'),
    c.issued_at,c.deadline,c.deadline FROM v2_voice.callback_station_claims c JOIN station_retirement_qa.input i USING(tenant_id,attempt_id);
INSERT INTO v2_voice.callback_enrollment_qa_authority(tenant_id,binding,queue_id,observation_id,station_generation,voice_pod,
    switch_core,adapter_boot,launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,not_before,not_after,enabled)
SELECT c.tenant_id,c.binding,c.queue_id,c.observation_id,'$generation',i.old_pod,c.switch_core,c.adapter_boot,
    decode(repeat('33',32),'hex'),decode(repeat('44',32),'hex'),decode(repeat('11',32),'hex'),decode(repeat('22',32),'hex'),
    c.issued_at,c.deadline,false FROM v2_voice.callback_station_claims c JOIN station_retirement_qa.input i USING(tenant_id,attempt_id);
COMMIT;
"@
$null = Invoke-CloneSQL $seed
$meta = Invoke-CloneSQL @'
SELECT json_build_object('tenant',i.tenant_id,'runtime',i.runtime_id,'voicePod',i.old_pod,'switchCore',i.switch_core,
    'adapterBoot',c.adapter_boot,'reserveRequest',r.request_id,'interaction',i.interaction_id,'agent',i.agent_id,
    'binding',r.binding,'queue',r.queue_id,'sessionFingerprint',encode(r.session_hash,'hex'),'offerRevision',r.offer_revision,
    'attempt',i.attempt_id,'callLaterRequest',i.request_id,'digest',i.receipt_digest,'station',i.station_leg,'recipient',i.recipient_leg)
FROM station_retirement_qa.input i JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id);
'@
$plan = $meta | ConvertFrom-Json
$plan | Add-Member -NotePropertyName generation -NotePropertyValue $generation
$physicalCallLaterRequestId = $plan.callLaterRequest
$physicalTerminalDigest = $plan.digest
$physicalCompletionRequestId = ''
$pod = @{metadata=@{name='disposable-voice'}}
$native = @{core=$plan.switchCore; pod=$plan.voicePod; exists='false'; calls=[Collections.Generic.List[string]]::new()}

function Invoke-OperatorSQL([string]$Sql) {
    if (!$Sql.StartsWith("BEGIN READ ONLY;",[StringComparison]::Ordinal)) { throw 'The query attempted a write.' }
    Invoke-CloneSQL $Sql
}
function Invoke-ScopedKube {
    $arguments = $args -join ' '
    $native.calls.Add($arguments)
    if ($arguments -like 'get pod disposable-voice *') { return $native.pod }
    if ($arguments -like '*global_getvar core_uuid*') { return $native.core }
    if ($arguments -like "*uuid_exists $($plan.station) *" -or $arguments -like "*uuid_exists $($plan.recipient) *") { return $native.exists }
    throw 'Unexpected native readback command.'
}

$readback = Read-PhysicalResealProof $planSQL $pod
if ((Invoke-CloneSQL "BEGIN READ ONLY; SELECT EXISTS ($readback); ROLLBACK;") -cne 't' -or $native.calls.Count -ne 6) {
    throw 'The final immutable pair check failed or omitted a native fence.'
}
function Assert-Rejected([scriptblock]$Check,[string]$Expected) {
    try { $null = & $Check } catch {
        if ($_.Exception.Message -like "*$Expected*") { return }
        throw
    }
    throw 'The manual reseal accepted a changed proof.'
}
$native.calls.Clear()
Assert-Rejected { $physicalCallLaterRequestId = '333a0000-0000-0000-0000-000000000045'; Read-PhysicalResealProof $planSQL $pod } 'immutable terminal action'
Assert-Rejected { $physicalTerminalDigest = '99'*32; Read-PhysicalResealProof $planSQL $pod } 'immutable terminal action'
Assert-Rejected { Read-PhysicalResealProof '''{}''::jsonb' $pod } 'immutable terminal action'
$binding = $plan.binding
$plan.binding = '333a0000-0000-0000-0000-000000000046'
Assert-Rejected { Read-PhysicalResealProof $planSQL $pod } 'immutable terminal action'
$plan.binding = $binding
if ($native.calls.Count) { throw 'A changed immutable proof reached the native surface.' }
$native.exists = 'False'
Assert-Rejected { Read-PhysicalResealProof $planSQL $pod } 'terminal leg was absent'
$native.exists = 'false'
$native.core = '333a0000-0000-0000-0000-000000000047'
Assert-Rejected { Read-PhysicalResealProof $planSQL $pod } 'exact original live Voice core'
Write-Output 'Manual operator reseal SQL and exact native pair checks passed against the isolated clone.'
