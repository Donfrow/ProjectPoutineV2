[CmdletBinding()]
param([Parameter(Mandatory)][string[]] $DockerPsql,[Parameter(Mandatory)][string] $SystemID,[Parameter(Mandatory)][string] $DatabaseOID)

$ErrorActionPreference='Stop'
function Invoke-FixtureSQL([string] $SQL,[string] $Refusal='') {
    $prior=$ErrorActionPreference
    try { $ErrorActionPreference='Continue'; $out=@($SQL | & docker @DockerPsql 2>&1); $exitCode=$LASTEXITCODE }
    finally { $ErrorActionPreference=$prior }
    if ($Refusal) {
        if (!$exitCode -or ($out -join "`n") -cnotmatch $Refusal) { throw "Expected exact isolated 06 recovery refusal: $($out -join ' ')" }
    } elseif ($exitCode) { throw "Isolated 06 recovery SQL failed: $($out -join ' ')" }
    else { return $out }
}
if ($SystemID -cnotmatch '^[1-9][0-9]{14,19}$' -or $SystemID -ceq '7714077369538420775' -or $DatabaseOID -cnotmatch '^[1-9][0-9]{0,9}$' -or
    (Invoke-FixtureSQL "SELECT system_identifier::text||'|'||oid FROM pg_control_system(),pg_database WHERE datname=current_database() AND inet_server_addr() IS NULL;") -cne "$SystemID|$DatabaseOID") {
    throw '06 trial recovery fixture is restricted to the exact disposable socket.'
}
$roles = 'v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_park_witness',
    'v2_callback_recipient_eligibility','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer'
$catalog = "rolname IN ('" + ($roles -join "','") + "')"
$ownerSQL = @'
SELECT jsonb_build_object('tenant',r.tenant_id,'interaction',r.interaction_id,'agent',r.agent_id,'binding',r.binding,'queue',r.queue_id,
    'reserveRequest',r.request_id,'sessionFingerprint',encode(r.session_hash,'hex'),'offerRevision',r.offer_revision,'runtime',v.runtime_id,
    'generation',e.station_generation,'voicePod',e.voice_pod,'switchCore',e.switch_core,'adapterBoot',e.adapter_boot,'observation',e.observation_id,
    'launcherLeaf',encode(e.launcher_leaf,'hex'),'adapterLeaf',encode(e.adapter_leaf,'hex'),'claimLeaf',encode(e.claim_leaf,'hex'),
    'witnessLeaf',encode(e.witness_leaf,'hex'))::text
FROM v2_voice.callback_reservations r JOIN v2_voice.callback_enrollment_qa_authority e USING (tenant_id)
JOIN v2_voice.callback_station_runtimes v ON v.tenant_id=e.tenant_id;
'@
$plan=Invoke-FixtureSQL $ownerSQL
$encoded=[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes([string]$plan))
$planSQL="convert_from(decode('$encoded','base64'),'UTF8')::jsonb"
$oidList=Invoke-FixtureSQL "SELECT string_agg(oid::text,',' ORDER BY rolname) FROM pg_authid WHERE $catalog;"
$seal=@($roles|ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join "`n"
$open=@($roles|ForEach-Object { "ALTER ROLE $_ LOGIN PASSWORD 'synthetic-recovery-fixture-$_';" }) -join "`n"
$null=Invoke-FixtureSQL $open
$owned=Invoke-FixtureSQL "SELECT string_agg(format('(rolname=%L AND rolpassword=%L)',rolname,rolpassword),' OR ' ORDER BY rolname) FROM pg_authid WHERE $catalog;"
$module=[IO.File]::ReadAllText((Join-Path $PSScriptRoot '../../local/Recover-Callback333NoAnswerTrial.sql'))
$rendered=$module.Replace('7714077369538420775',$SystemID).Replace('<>16384',"<>$DatabaseOID").Replace('__PLAN__',$planSQL).
    Replace('__LOGGING__','SET LOCAL log_error_verbosity=terse;').Replace('__ROLE_OIDS__',$oidList).Replace('__CATALOG__',$catalog).
    Replace('__OWNED__',$owned).Replace('__SEAL__',$seal)
$read=$rendered.Replace('__PREVIEW__','true').Replace('BEGIN;','BEGIN READ ONLY;').Replace('__LOCK_RESERVATION__','').Replace('__LOCK_AUTHORITY__','')
$write=$rendered.Replace('__PREVIEW__','false').Replace('__LOCK_RESERVATION__','FOR UPDATE OF r').Replace('__LOCK_AUTHORITY__','FOR UPDATE OF e')
Invoke-FixtureSQL $read 'The original 06 cutoff'
$null=Invoke-FixtureSQL @"
BEGIN;
SET LOCAL session_replication_role='replica';
UPDATE v2_voice.callback_reservations SET deadline=transaction_timestamp()-interval '10 seconds';
UPDATE v2_voice.callback_enrollment_qa_authority SET not_before=transaction_timestamp()-interval '30 seconds',not_after=transaction_timestamp()-interval '10 seconds';
UPDATE v2_voice.callback_local_station_native_arms SET armed_at=transaction_timestamp()-interval '29 seconds',deadline=transaction_timestamp()-interval '10 seconds',
    witness_report_until=transaction_timestamp()-interval '10 seconds';
UPDATE v2_voice.callback_local_no_answer_actor_ownership SET acquired_at=transaction_timestamp()-interval '28 seconds',
    capture_until=transaction_timestamp()-interval '5 seconds',apply_until=transaction_timestamp()-interval '1 second';
UPDATE v2_voice.callback_local_station_operator_plans SET plan_digest=sha256(convert_to(($planSQL)::text,'UTF8'));
UPDATE v2_voice.callback_333_06_live_intake SET plan_digest=sha256(convert_to(($planSQL)::text,'UTF8'));
COMMIT;
"@
if ((Invoke-FixtureSQL $read) -cne 'sealed') { throw 'Exact armed abandoned 06 preview did not qualify.' }
$history = @'
SELECT encode(sha256(convert_to(jsonb_build_array(
    (SELECT jsonb_agg(r) FROM v2_voice.callback_reservations r),
    (SELECT jsonb_agg(v) FROM v2_voice.callback_station_runtimes v),
    (SELECT jsonb_agg(q) FROM v2_voice.callback_station_claims q),
    (SELECT jsonb_agg(o) FROM v2_voice.callback_local_no_answer_actor_ownership o),
    (SELECT jsonb_agg(k) FROM v2_voice.callback_333_06_live_intake k),
    (SELECT jsonb_agg(f) FROM v2_voice.callback_local_no_answer_outcomes f),
    (SELECT jsonb_agg(d) FROM v2_voice.callback_local_deferral_episodes d),
    (SELECT jsonb_agg(g) FROM v2_voice.callback_local_no_answer_receipt_registry g),
    (SELECT jsonb_agg(a) FROM v2_voice.callback_local_no_answer_apply_registry a))::text,'UTF8')),'hex');
'@
$before=Invoke-FixtureSQL $history
$rollback = $write.Replace('COMMIT;', 'DO $test$ BEGIN RAISE EXCEPTION ''injected 06 recovery rollback''; END; $test$; COMMIT;')
Invoke-FixtureSQL $rollback 'injected 06 recovery rollback'
if ((Invoke-FixtureSQL $read) -cne 'sealed') { throw 'Rollback failed to preserve the original owned roles and authority.' }
$foreign=$write.Replace("sha256(convert_to(p::text,'UTF8'))","decode(repeat('ff',32),'hex')")
Invoke-FixtureSQL $foreign 'original 06 cutoff|staged 06 plan digest'
if ((Invoke-FixtureSQL $write) -cne 'sealed' -or (Invoke-FixtureSQL $write) -cne 'replayed' -or (Invoke-FixtureSQL $read) -cne 'replayed') {
    throw '06 recovery commit and exact replay did not agree.'
}
if ((Invoke-FixtureSQL $history) -cne $before) { throw '06 recovery changed durable routing or no-answer evidence.' }
$null=Invoke-FixtureSQL "ALTER ROLE v2_callback_station_witness LOGIN PASSWORD 'foreign-fixture-owner';"
Invoke-FixtureSQL $write 'seven role OIDs and current SCRAM ownership'
$null=Invoke-FixtureSQL "ALTER ROLE v2_callback_station_witness NOLOGIN PASSWORD NULL;"
$null=Invoke-FixtureSQL @'
BEGIN;
SET LOCAL session_replication_role='replica';
DELETE FROM v2_voice.callback_local_no_answer_actor_ownership;
DELETE FROM v2_voice.callback_333_06_live_intake;
DELETE FROM v2_voice.callback_local_no_answer_receipt_registry;
DELETE FROM v2_voice.callback_local_no_answer_apply_registry;
DELETE FROM v2_voice.callback_local_station_native_arms;
UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=true;
COMMIT;
'@
if ((Invoke-FixtureSQL $read) -cne 'never-armed' -or (Invoke-FixtureSQL $write) -cne 'never-armed') {
    throw 'The exact pre-Arm 06 trial did not remain a distinct safe recovery state.'
}
Write-Output '06 trial recovery passed cutoff, foreign owner and altered plan denial, safe pre-Arm, rollback, history preservation, commit and replay.'
