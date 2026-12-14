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
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d') {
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
$matching = @((Kube get pods -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items |
    Where-Object { !$_.metadata.deletionTimestamp })
if ($matching.Count -ne 1 -or $matching[0].metadata.uid -cne $plan.voicePod -or
    $matching[0].spec.nodeName -cne "$context-server-0" -or
    (Kube exec $matching[0].metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
    throw 'The signed plan no longer refers to the installed native worker core.'
}
$pod = $matching[0]
$null = Get-CallbackStationLiveVoicePin $pod
if ($WaitForArm) {
    [Console]::WriteLine('{"phase":"ready"}')
    if ([Console]::ReadLine() -cne 'publish-after-arm' -or [Console]::ReadLine() -ne $null -or
        (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' -or
        (Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $pod.metadata.uid -or
        (Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $plan.switchCore) {
        throw 'The prepared worker publication lost its exact native target.'
    }
}
$encoded = [Convert]::ToBase64String($bytes)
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
  AND clock_timestamp()<r.deadline;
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
$witness = [ordered]@{
    tenant=$plan.tenant; attempt=$facts[0]; runtime=$plan.runtime; switchCore=$plan.switchCore
    adapterBoot=$plan.adapterBoot; observationId=$plan.observation
}
$lines = @(@($executor,$browser,$witness) | ForEach-Object {
    [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes((ConvertTo-Json -InputObject $_ -Compress)))
})
$deadline = ([DateTimeOffset]::Parse($facts[1],[Globalization.CultureInfo]::InvariantCulture)).ToUnixTimeMilliseconds()
if ($deadline -le [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()) { throw 'The original Station deadline has elapsed.' }
$publish = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-worker-inputs.sh'))
$inputScript = @'
program=$(cat <<'STATION_PROGRAM'
{0}
STATION_PROGRAM
)
/bin/sh -ec "$program" sh {1} {2} <<'STATION_INPUT'
{3}
STATION_INPUT
'@ -f $publish,$plan.tokenDigest,$deadline,($lines -join [char]10)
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
