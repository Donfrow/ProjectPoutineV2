[CmdletBinding()]
param([Parameter(Mandatory)][string] $PlanPath, [switch] $Json, [switch] $WaitForArm, [switch] $IncludeBrowserDigest,
    [switch] $IncludeExecutorDigest)

$ErrorActionPreference = 'Stop'
if ($IncludeBrowserDigest -and !$WaitForArm) { throw 'The Browser digest applies only to the prepared worker publisher.' }
if ($IncludeExecutorDigest -and !($WaitForArm -and $IncludeBrowserDigest)) {
    throw 'The executor digest requires the prepared Browser and worker publisher.'
}
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=12s')
$uuid = '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$'

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact local V2 Station worker publication command failed.' }
}

if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 stack.'
}
$source = Get-Item -LiteralPath $PlanPath -Force
if ($source.PSIsContainer -or ($source.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
    $source.Length -lt 1 -or $source.Length -gt 4096) { throw 'Expected the bounded canonical operator plan.' }
$bytes = [IO.File]::ReadAllBytes($source.FullName)
$raw = [Text.UTF8Encoding]::new($false,$true).GetString($bytes)
$plan = $raw | ConvertFrom-Json
$ids = @('tenant','binding','queue','observation','generation','voicePod','switchCore','adapterBoot',
    'interaction','agent','reserveRequest','prepareRequest','runtime','nativeRequest','adapterGrant')
if ((ConvertTo-Json -InputObject $plan -Compress) -cne $raw -or
    @($ids | Where-Object { $plan.$_ -cnotmatch $uuid }).Count -or
    $plan.tokenDigest -cnotmatch '^(?!0{64}$)[a-f0-9]{64}$' -or
    $plan.sessionFingerprint -cnotmatch '^(?!0{64}$)[a-f0-9]{64}$' -or
    [string]$plan.offerRevision -cnotmatch '^[1-9][0-9]{0,15}$') {
    throw 'Station worker inputs require one exact canonical offer plan.'
}
$manual = @($stationDiagnosticImages.manual333,$stationDiagnosticImages.manual333Retry,$stationDiagnosticImages.manual333Next) |
    Where-Object tenant -CEQ $plan.tenant
$manualScope = [bool]$manual
$successor = $plan.tenant -ceq 'a5de83dc-eb7d-436d-afa0-ffff366c56c3'
$trialScope = if ($successor) { '333dec1611' } else { '333dec1606' }
$noAnswer = $successor -or $plan.tenant -ceq 'a98956e3-ae77-4dae-b490-ace2946ead01'
$noAnswerProfile = if ($successor) { $stationDiagnosticImages.installedNoAnswer333Eleventh } else { $stationDiagnosticImages.installedNoAnswer333 }
if ($noAnswer -and ($noAnswerProfile.replacementScope -cne $trialScope -or $noAnswerProfile.tenant -cne $plan.tenant -or
    $plan.queue -cne $noAnswerProfile.queue -or $plan.binding -cne $noAnswerProfile.binding -or $plan.runtime -cne $noAnswerProfile.runtime -or
    $plan.generation -cne $noAnswerProfile.generation -or $plan.agent -cne $noAnswerProfile.agent -or
    $plan.voicePod -cne $noAnswerProfile.podUID -or $plan.switchCore -cne $noAnswerProfile.acceptanceVoiceCore -or
    !$WaitForArm -or !$IncludeBrowserDigest -or !$IncludeExecutorDigest)) { throw '06 requires exact prepared no-answer worker publication.' }
$faultReplacement = switch -CaseSensitive ($plan.tenant) {
    'ca715421-25df-4076-9a3e-359b29984e04' { '333dec1604' }
    'd1baf3e5-28e1-483f-ada1-68b50cfd7841' { '333dec1605' }
}
$faultScope = [bool]$faultReplacement
$fault = if ($faultReplacement -ceq '333dec1605') { $stationDiagnosticImages.platformPreflight333Retry }
    elseif ($faultScope) { $stationDiagnosticImages.platformPreflight333 }
if ($faultScope -and ($fault.scope -cne $faultReplacement -or $fault.tenant -cne $plan.tenant -or $fault.queue -cne $plan.queue -or
    $fault.binding -cne $plan.binding -or $fault.runtime -cne $plan.runtime -or $fault.generation -cne $plan.generation -or
    ($faultReplacement -ceq '333dec1605' -and ($plan.voicePod -cne $fault.acceptanceVoicePod -or $plan.switchCore -cne $fault.acceptanceVoiceCore)) -or
    !$WaitForArm -or !$IncludeBrowserDigest -or !$IncludeExecutorDigest)) {
    throw 'The fault publisher requires the exact prepared Browser and Executor scope.'
}
if ($manualScope -and ($plan.queue -cne $manual.queue -or $plan.binding -cne $manual.binding -or !$WaitForArm -or
    ($manual.runtime -and $plan.runtime -cne $manual.runtime))) {
    throw 'The manual Station worker publisher requires the exact commissioned and prepared scope.'
}
$postgresUID = if ($successor) { '86ef0fae-7166-41d5-9391-5ddd881b969b' } elseif ($manualScope -or $faultScope -or $noAnswer) { '36740ce8-b923-4849-82e0-903180fd8c94' } else { 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' }
if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) {
    throw 'Expected the commissioned local V2 PostgreSQL generation.'
}
$matching = @((Kube get pods -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items |
    Where-Object { !$_.metadata.deletionTimestamp })
if ($matching.Count -ne 1 -or $matching[0].metadata.uid -cne $plan.voicePod -or
    $matching[0].spec.nodeName -cne "$context-server-0" -or
    (Kube exec $matching[0].metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
    throw 'The signed plan no longer refers to the installed native worker core.'
}
$pod = $matching[0]
$voicePin = Get-CallbackStationLiveVoicePin $pod
if ($noAnswer -and ($voicePin -cne $noAnswerProfile.voice -or $pod.metadata.annotations.'projectpoutine.station-no-answer-candidate' -cne $trialScope)) {
    throw '06 worker publication requires the exact no-answer Voice layout.'
}
if ($faultScope -and ($voicePin -cne $fault.voice -or $pod.metadata.annotations.'projectpoutine.station-physical-rollout' -cne $fault.rollout)) {
    throw '04 fault publication requires the exact pinned fault-only Voice image and rollout.'
}
if ($manualScope -and $pod.metadata.annotations.'projectpoutine.station-physical-rollout' -cne $manual.rollout) {
    throw 'The manual Station worker publisher is outside the commissioned Voice rollout.'
}
if ($WaitForArm) {
    [Console]::WriteLine('{"phase":"ready"}')
    if ([Console]::ReadLine() -cne 'publish-after-arm' -or [Console]::ReadLine() -ne $null -or
        (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID -or
        (Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $pod.metadata.uid -or
        (Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
        throw 'The prepared worker publication lost its exact native target.'
    }
}
$encoded = [Convert]::ToBase64String($bytes)
$faultFence = if ($faultScope) {
    @'
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor') AND rolcanlogin AND rolpassword IS NOT NULL)=2
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility',
      'v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer') AND NOT rolcanlogin AND rolpassword IS NULL)=5
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id))
'@
}
if ($noAnswer) {
    $faultFence = @'
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
      'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness',
      'v2_callback_physical_custody_transfer') AND rolcanlogin AND rolpassword IS NOT NULL)=7
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report',
      'v2_callback_no_answer_apply') AND NOT rolcanlogin AND rolpassword IS NULL)=3
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id))
'@
}
$query = @"
BEGIN READ ONLY;
SELECT concat_ws('|',r.attempt_id,regexp_replace(regexp_replace(
    to_char(r.deadline AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US'),'0+$',''),'\.$','')||'Z',
    l.browser_request_id,l.browser_revision,l.bound_epoch)
FROM v2_voice.callback_local_station_operator_plans p
JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation,attempt_id)
JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_local_station_native_arms h USING (tenant_id,station_generation,attempt_id,runtime_id)
WHERE (p.tenant_id,p.station_generation,p.plan_digest)=('$($plan.tenant)','$($plan.generation)',
      sha256(convert_to((convert_from(decode('$encoded','base64'),'UTF8')::jsonb)::text,'UTF8')))
  AND (r.interaction_id,r.agent_id,r.request_id,r.session_hash,r.offer_revision)=('$($plan.interaction)','$($plan.agent)',
      '$($plan.reserveRequest)',decode('$($plan.sessionFingerprint)','hex'),$($plan.offerRevision))
  AND (e.binding,e.queue_id,e.observation_id,e.voice_pod,e.switch_core,e.adapter_boot,e.request_id)=('$($plan.binding)',
       '$($plan.queue)','$($plan.observation)','$($plan.voicePod)','$($plan.switchCore)','$($plan.adapterBoot)','$($plan.prepareRequest)')
  AND (l.runtime_id,l.adapter_grant_id,l.adapter_boot)=('$($plan.runtime)','$($plan.adapterGrant)','$($plan.adapterBoot)')
  AND a.enabled AND l.enabled AND l.bound_epoch>0 AND r.state='reserved'
  AND r.deadline=m.deadline AND r.deadline=e.deadline AND r.deadline=h.deadline
  AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
  AND clock_timestamp()<r.deadline
  $faultFence;
ROLLBACK;
"@
$row = @($query | & $kubectl @scope exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
$facts = $row[0] -split '\|'
if ($LASTEXITCODE -ne 0 -or $row.Count -ne 1 -or $facts.Count -ne 5 -or $facts[0] -cnotmatch $uuid -or
    $facts[1] -cnotmatch '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,6})?Z$' -or $facts[2] -cnotmatch $uuid -or
    $facts[3] -cnotmatch '^[1-9][0-9]{0,15}$' -or $facts[4] -cnotmatch '^[1-9][0-9]{0,15}$') {
    throw 'No exact live promoted reservation and bound Browser intent were found for the staged plan.'
}
$nonce = [Guid]::NewGuid().ToString()
$executor = [ordered]@{
    nonce=$nonce; tenant=$plan.tenant; attempt=$facts[0]; runtime=$plan.runtime; request=$plan.nativeRequest
    binding=$plan.binding; queue=$plan.queue; switchCore=$plan.switchCore; adapterBoot=$plan.adapterBoot
    observationId=$plan.observation; tokenDigest=$plan.tokenDigest; deadline=$facts[1]
    browserLinked=$true; windowedRecipient=$true; recipientParkReceipt=$true; physicalBridgeMode='live'
}
$browser = [ordered]@{
    nonce=$nonce; tenant=$plan.tenant; attempt=$facts[0]; runtime=$plan.runtime; request=$facts[2]
    grant=$plan.adapterGrant; adapterBoot=$plan.adapterBoot; revision=[long]$facts[3]
    tokenDigest=$plan.tokenDigest; deadline=$facts[1]; connectedLease=$true
}
if ($noAnswer) { $browser['switchCore'] = $plan.switchCore }
$witness = [ordered]@{
    tenant=$plan.tenant; attempt=$facts[0]; runtime=$plan.runtime; switchCore=$plan.switchCore
    adapterBoot=$plan.adapterBoot; observationId=$plan.observation
}
$provision = @($executor,$browser)
if (!$faultScope) { $provision += $witness }
$lines = @($provision | ForEach-Object {
    [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes((ConvertTo-Json -InputObject $_ -Compress)))
})
$deadline = ([DateTimeOffset]::Parse($facts[1],[Globalization.CultureInfo]::InvariantCulture)).ToUnixTimeMilliseconds()
if ($deadline -le [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()) { throw 'The original Station deadline has elapsed.' }
$publish = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-worker-inputs.sh'))
$publishMode = if ($faultScope) { 'fault-only' } else { 'physical' }
$inputScript = @'
program=$(cat <<'STATION_PROGRAM'
{0}
STATION_PROGRAM
)
/bin/sh -ec "$program" sh {1} {2} {4} <<'STATION_INPUT'
{3}
STATION_INPUT
'@ -f $publish,$plan.tokenDigest,$deadline,($lines -join [char]10),$publishMode
$launch = 'tr -d \\015 | /bin/sh -se'
$inputScript | & $kubectl @scope exec -i $pod.metadata.name -c voice-switch '--' /bin/sh -ec $launch 2>$null
if ($LASTEXITCODE -ne 0 -or (Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $pod.metadata.uid) {
    throw 'The exact native Station worker input publication was not acknowledged.'
}
$result = [pscustomobject]@{attempt=$facts[0];nonce=$nonce;deadline=$facts[1];browserRequest=$facts[2];
    browserRevision=[long]$facts[3];epoch=[long]$facts[4]}
if ($IncludeBrowserDigest) {
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $digest = ([BitConverter]::ToString($sha.ComputeHash([Convert]::FromBase64String($lines[1])))).Replace('-','').ToLowerInvariant()
        $result | Add-Member -NotePropertyName browserDigest -NotePropertyValue $digest
        if ($IncludeExecutorDigest) {
            $digest = ([BitConverter]::ToString($sha.ComputeHash([Convert]::FromBase64String($lines[0])))).Replace('-','').ToLowerInvariant()
            $result | Add-Member -NotePropertyName executorDigest -NotePropertyValue $digest
        }
    } finally { $sha.Dispose() }
}
if ($Json) { ConvertTo-Json -InputObject $result -Compress } else { $result }
