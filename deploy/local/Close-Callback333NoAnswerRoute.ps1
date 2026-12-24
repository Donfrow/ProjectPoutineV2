[CmdletBinding()]
param([Parameter(Mandatory)][string] $EvidencePath,[Parameter(Mandatory)][string] $NativeEvidencePath,[switch] $Successor,[switch] $Retry,[switch] $Ninth,[switch] $Eleventh,[switch] $Tenth,[switch] $ProofOnly,[switch] $Apply)

$ErrorActionPreference = 'Stop'
if ($ProofOnly -and $Apply) { throw 'Choose proof rendering or an exact trial route close.' }
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
if (($Successor -and $Retry) -or ($Ninth -and ($Successor -or $Retry))) { throw 'Choose only one exact trial.' }
if ($Eleventh -and ($Tenth -or $Retry -or $Ninth -or $Successor)) { throw 'Select only one scoped trial.' }
if ($Tenth -and ($Retry -or $Ninth -or $Successor)) { throw 'Select only one scoped trial.' }
$pin = if ($Eleventh) { Get-Callback333EleventhIdentity } elseif ($Tenth) { Get-Callback333TenthIdentity } elseif ($Ninth) { Get-Callback333NinthIdentity } elseif ($Retry) { Get-Callback333RetryIdentity } elseif ($Successor) { Get-Callback333SuccessorIdentity } else { Get-Callback333NoAnswerIdentity }
$trial = if ($Eleventh) { '11' } elseif ($Tenth) { '10' } elseif ($Ninth) { '09' } elseif ($Retry) { '08' } elseif ($Successor) { '07' } else { '06' }
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
$digest = '\A(?!0{64}\z)[a-f0-9]{64}\z'
$stamp = '\A[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?Z\z'
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev',
    '-n','projectpoutine-v2','--request-timeout=15s')

function Read-NoAnswerCloseFile([string] $Path,[int] $Limit) {
    $file = Get-Item -LiteralPath $Path -Force
    $cache = (Join-Path $root '.cache') + [IO.Path]::DirectorySeparatorChar
    if (!$file.FullName.StartsWith($cache,[StringComparison]::OrdinalIgnoreCase) -or $file.PSIsContainer -or $file.Length -lt 1 -or
        $file.Length -gt $Limit -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Expected original protected trial evidence.' }
    for ($directory = $file.Directory; $directory -and $directory.FullName -cne $root; $directory = $directory.Parent) {
        if ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'The trial evidence path crosses a reparse point.' }
    }
    if (!$directory) { throw 'The trial evidence path cannot be tied to this workspace.' }
    [IO.File]::ReadAllText($file.FullName)
}

$run = Read-NoAnswerCloseFile $EvidencePath 16000 | ConvertFrom-Json
$native = Read-NoAnswerCloseFile $NativeEvidencePath 4096 | ConvertFrom-Json
$planBody = Read-NoAnswerCloseFile $run.planPath 4096
$plan = $planBody | ConvertFrom-Json
$outcome = $run.proof.outcome
$resume = $run.resume
$scopes = @($run.attempt,$run.interaction,$run.runtime,$run.binding,$run.voicePod,$run.switchCore,$resume.source,$plan.adapterBoot,$plan.reserveRequest,$plan.agent)
$clocks = @($outcome.dueAt,$outcome.occurredAt,$outcome.originalEnqueuedAt,$resume.resumedAt)
$hashes = @($run.proof.stationDigest,$run.proof.recipientDigest,$pin.stationLeaf,$pin.recipientLeaf,$pin.applyLeaf)
if (@($scopes | Where-Object { $_ -isnot [string] -or $_ -cnotmatch $uuid }).Count -or
    @($clocks | Where-Object { $_ -isnot [string] -or $_ -cnotmatch $stamp }).Count -or
    @($hashes | Where-Object { $_ -isnot [string] -or $_ -cnotmatch $digest }).Count -or
    $run.proof.stationDigest -ceq $run.proof.recipientDigest -or $run.runtime -cne $pin.runtime -or $run.binding -cne $pin.binding -or
    $run.voicePod -cne $pin.podUID -or $run.switchCore -cne $pin.acceptanceVoiceCore -or $run.sealed -isnot [bool] -or !$run.sealed -or
    $plan.tenant -cne $pin.tenant -or $plan.queue -cne $pin.queue -or $plan.generation -cne $pin.generation -or $plan.agent -cne $pin.agent -or
    $plan.runtime -cne $run.runtime -or $plan.binding -cne $run.binding -or $plan.voicePod -cne $run.voicePod -or
    $plan.switchCore -cne $run.switchCore -or $plan.interaction -cne $run.interaction -or (ConvertTo-Json $plan -Compress) -cne $planBody -or
    $outcome.attempt -cne $run.attempt -or $outcome.interactionId -cne $run.interaction -or $outcome.state -cne 'callback_deferred' -or
    $outcome.customerAttemptCount -ne 1 -or [string]$plan.offerRevision -cnotmatch '\A[1-9][0-9]{0,14}\z' -or
    [string]$outcome.revision -cnotmatch '\A[1-9][0-9]{0,15}\z' -or [string]$resume.revision -cnotmatch '\A[1-9][0-9]{0,15}\z' -or
    $outcome.revision -ne ($plan.offerRevision+2) -or $resume.revision -ne ($outcome.revision+1) -or
    $resume.observedBeforeDue -isnot [bool] -or !$resume.observedBeforeDue -or
    $native.scope -cne $pin.replacementScope -or $native.attempt -cne $run.attempt -or $native.runtime -cne $run.runtime -or
    $native.switchCore -cne $run.switchCore -or $native.voicePod -cne $run.voicePod -or
    $native.stationDigest -cne $run.proof.stationDigest -or $native.recipientDigest -cne $run.proof.recipientDigest -or
    $native.nativeAcknowledgment -cnotmatch "\ASTATION_NO_ANSWER_${trial}_RETIRED $($run.attempt) (?!0{64}\z)[a-f0-9]{64}\z") {
    throw 'The trial signed plan, applied receipts, natural resume, or independent native retirement proof changed.'
}

$encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($planBody))
$roles = "'v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer','v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'"
$fields = [ordered]@{
    TENANT=$pin.tenant; ATTEMPT=$run.attempt; RUNTIME=$pin.runtime; INTERACTION=$run.interaction; STATION_DIGEST=$run.proof.stationDigest
    RECIPIENT_DIGEST=$run.proof.recipientDigest; BINDING=$pin.binding; QUEUE=$pin.queue; SOURCE=$resume.source; GENERATION=$pin.generation
    VOICE_POD=$run.voicePod; CORE=$run.switchCore; ADAPTER_BOOT=$plan.adapterBoot; PLAN="convert_from(decode('$encoded','base64'),'UTF8')::jsonb"
    REQUEST=$plan.reserveRequest; AGENT=$plan.agent; OFFER_REVISION=$plan.offerRevision; STATION_LEAF=$pin.stationLeaf
    RECIPIENT_LEAF=$pin.recipientLeaf; APPLY_LEAF=$pin.applyLeaf; DEFERRED_REVISION=$outcome.revision; DUE_AT=$outcome.dueAt
    OCCURRED_AT=$outcome.occurredAt; ENQUEUED_AT=$outcome.originalEnqueuedAt; RESUMED_AT=$resume.resumedAt; RESUMED_REVISION=$resume.revision; ROLES=$roles
}
$exact = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333ClosedNoAnswer.sql')).Trim().TrimEnd(';')
if ($Successor -or $Retry -or $Ninth -or $Tenth -or $Eleventh) { $exact = $exact.Replace('333_06_live_', "333_${trial}_live_").Replace('333dec1606',$pin.replacementScope) }
if ($Tenth) {
    $exact=$exact.Replace('/*exact-ownership*/ o.closed_at>=f.occurred_at', [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333TenthRecoveredPair.sql')).Trim())
    if ($native.nativeAcknowledgment -cne 'STATION_NO_ANSWER_10_RETIRED c0966594-35ab-43ab-9636-e1a156fcd6e8 c6b47aa09a5bfa355af8f5ae5cd4a825985e6cad4b46367a7abee533bb218e40') { throw 'Unexpected original signed native pair.' }
}
foreach ($field in $fields.GetEnumerator()) { $exact = $exact.Replace("__$($field.Key)__",[string]$field.Value) }
$transition = Get-CallbackStationReplacementTransition $pin.replacementScope
$prior = Get-Callback333NoAnswerPredecessorProof (Join-Path $root '.cache/ppv2-333-installed-candidate/platform-fifth-chrome.json') -RetainedHistory
$failedReady = & (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -FailedReadyPreflight -ProofOnly -RetainedHistory
$histories = @($transition.historyFiles | ForEach-Object { [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)).Trim().TrimEnd(';') })
$history = @($histories + $prior + $failedReady | ForEach-Object { "($($_.Trim().TrimEnd(';')))" }) -join ' AND '
$proof = "SELECT ($exact) AND $history AND EXISTS (SELECT FROM v2_voice.bindings WHERE tenant_id='ca715421-25df-4076-9a3e-359b29984e04' AND generation='1b4eee28-0d0d-4ea7-ad15-1e3462f3de46' AND NOT enabled AND drained)"
if ($Successor -or $Retry -or $Ninth -or $Tenth) {
    $predecessor = if ($Tenth) { Get-Callback333TenthProof } elseif ($Ninth) { Get-Callback333NinthProof } elseif ($Retry) { Get-Callback333RetryProof } else { Get-Callback333SuccessorProof }
    $proof += " AND ($predecessor) AND EXISTS (SELECT FROM v2_voice.bindings WHERE tenant_id='a98956e3-ae77-4dae-b490-ace2946ead01' AND generation='b49d0438-8af6-41e0-8de8-d2fa1b937a88' AND NOT enabled AND drained)"
    if ($Tenth) {
        $proof += " AND EXISTS (SELECT FROM v2_voice.bindings WHERE tenant_id='c0992620-b20f-491d-9cc2-783e89778a4e' AND generation='ec8c27bf-52c0-4590-8e41-adec7863d9de' AND NOT enabled AND drained)"
    }
    if ($Ninth -or $Tenth) {
        $proof += " AND EXISTS (SELECT FROM v2_voice.bindings WHERE tenant_id='f4a62238-19d4-418c-9228-cf6876564821' AND generation='5c95ea84-b614-4802-b672-6ebec4425a4a' AND NOT enabled AND drained)"
    }
    if ($Retry -or $Ninth -or $Tenth) {
        $proof += " AND EXISTS (SELECT FROM v2_voice.bindings WHERE tenant_id='c7f6483a-b1a1-42fe-8e0e-823160274055' AND generation='eb0d3651-d71c-4101-ab23-3977f0b31e73' AND NOT enabled AND drained)"
    }
}
if ($Eleventh) {
    # The complete tenth proof already contains the earlier histories and retired bindings.
    $predecessor=Get-Callback333EleventhProof
    $proof="SELECT ($exact) AND ($predecessor) AND EXISTS (SELECT FROM v2_voice.bindings WHERE tenant_id='50026b51-5001-4a3b-a9db-000a928e09f6' AND generation='e9fcec79-d48b-4b37-9041-e611cfaf35be' AND NOT enabled AND drained)"
}
if ($ProofOnly) { Write-Output $proof; return }

function Close-Kube {
    $result = & kubectl.exe @kube @args
    if ($LASTEXITCODE) { throw 'The exact trial route Kubernetes operation failed.' }
    return $result
}
function Close-SQL([string] $Sql) {
    if ((Close-Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $pin.postgresPod) { throw 'The installed trial PostgreSQL Pod changed.' }
    $result = ("SET jit=off; SET join_collapse_limit=1; SET from_collapse_limit=1; SET work_mem='256kB'; SET statement_timeout='9s'; " + $Sql) | & kubectl.exe @kube exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    if ($LASTEXITCODE) { throw 'The exact trial route database gate refused the operation.' }
    return $result
}
function Assert-ClosedWorkloads {
    $platform = Close-Kube get deployment platform-tenant -o json | ConvertFrom-Json
    $pods = @((Close-Kube get pod -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items | Where-Object { !$_.metadata.deletionTimestamp })
    $owner = @($pods[0].metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    $containers = @($platform.spec.template.spec.containers) + @($pods[0].spec.containers)
    if ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or $platform.status.readyReplicas -ne 1 -or
        $platform.status.observedGeneration -ne $platform.metadata.generation -or $pods.Count -ne 1 -or $owner.Count -ne 1 -or
        $pods[0].metadata.uid -cne $pin.closedPlatformPod -or $owner[0].uid -cne $pin.closedPlatformReplicaSet -or
        !$pods[0].status.containerStatuses[0].ready -or $pods[0].status.containerStatuses[0].imageID -cne $pin.platform -or
        @($containers | Where-Object { $_.envFrom }).Count -or
        @($containers.env | Where-Object name -CMatch '^V2_CALLBACK_(PLATFORM_PREFLIGHT|NO_ANSWER|CALL_LATER)').Count) {
        throw 'The exact Ready neutral trial Platform or its disabled exposure did not verify.'
    }
    $rs = Close-Kube get replicaset $owner[0].name -o json | ConvertFrom-Json
    if ($rs.metadata.uid -cne $pin.closedPlatformReplicaSet -or @($rs.metadata.ownerReferences | Where-Object {
        $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $platform.metadata.uid }).Count -ne 1) {
        throw 'The neutral trial Platform replica owner changed.'
    }
    $voice = @((Close-Kube get pod -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($voice.Count -ne 1 -or $voice[0].metadata.uid -cne $run.voicePod) { throw 'The original retired trial Voice Pod changed.' }
    $sip = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $run.voicePod -RolloutScope $pin.rollout | ConvertFrom-Json
    $cli = @('exec',$voice[0].metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
    if ($sip.kind -or $sip.core -cne $run.switchCore -or $sip.configUID -cne $pin.sipConfigUID -or
        (Close-Kube @cli 'show channels count' voice-switch) -cnotcontains '0 total.' -or
        (Close-Kube @cli 'global_getvar core_uuid' voice-switch) -cne $run.switchCore) {
        throw 'The exact retired trial native core or guarded SIP readback changed.'
    }
    $checked = & node (Join-Path $PSScriptRoot 'Invoke-Callback333NoAnswerRetirement.cjs') --preview $EvidencePath $pin.replacementScope
    if ($LASTEXITCODE) { throw 'The original trial native retirement envelope did not pass an independent readback.' }
    $verification = $checked | ConvertFrom-Json
    $expected = $native.nativeAcknowledgment.Replace("STATION_NO_ANSWER_${trial}_RETIRED ","STATION_NO_ANSWER_${trial}_RETIRE_READY ")
    if ($verification.nativeAcknowledgment -cne $expected -or $verification.attempt -cne $run.attempt -or
        $verification.runtime -cne $run.runtime -or $verification.voicePod -cne $run.voicePod -or
        $verification.stationDigest -cne $run.proof.stationDigest -or $verification.recipientDigest -cne $run.proof.recipientDigest) {
        throw 'The fresh trial native A+B retirement digest did not match the original acknowledgment.'
    }
}

if ((Close-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Close-Kube get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'The exact local V2 endpoint or namespace changed.'
}
$route = Close-Kube get configmap voice-route-config -o json | ConvertFrom-Json
$configured = [string]$route.data.generation
if ($configured -and $configured -cne $pin.binding) { throw 'An unrelated V2 route is configured.' }
$ip = '10.43.44.85'
Assert-CallbackStationThirdRouteConfig $route $ip $configured
Assert-ClosedWorkloads
$matcher = [regex]::Match([IO.File]::ReadAllText((Join-Path $root 'internal/routing/callback.go')),'(?s)const callbackOfferLive = `([^`]+)`').Groups[1].Value
if (!$matcher) { throw 'The production callback eligibility predicate is unavailable.' }
$guard = @"
IF current_database()<>'poutine_v2' OR session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR inet_server_addr() IS NOT NULL
    OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
    OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384 OR NOT ($proof)
    OR EXISTS (SELECT FROM v2_voice.bindings WHERE (enabled OR NOT drained) AND generation<>'$($pin.binding)')
    OR NOT EXISTS (SELECT FROM v2_voice.bindings WHERE (generation,tenant_id,queue_id)=('$($pin.binding)','$($pin.tenant)','$($pin.queue)')
        AND media_enabled AND browser_enabled AND local_callback_offers AND local_callback_reservations
        AND ((enabled AND NOT drained AND disabled_at IS NULL) OR (NOT enabled AND drained AND disabled_at IS NOT NULL)))
THEN RAISE EXCEPTION 'The exact no-answer history or sole trial binding changed'; END IF;
"@
$disabled = @"
SELECT EXISTS (SELECT FROM v2_voice.bindings WHERE (generation,tenant_id,queue_id)=('$($pin.binding)','$($pin.tenant)','$($pin.queue)')
    AND NOT enabled AND drained AND disabled_at IS NOT NULL)
    AND NOT EXISTS (SELECT FROM v2_routing.interactions i WHERE (i.tenant_id,i.id)=('$($pin.tenant)','$($run.interaction)') AND ($matcher));
"@
$tag = '$exact_no_answer_close$'
$matcherDenied = $disabled.Trim().TrimEnd(';')
$read = "BEGIN READ ONLY; DO $tag BEGIN $guard END; $tag; $disabled ROLLBACK;"
$state = Close-SQL $read
if ($state -cnotin @('f','t') -or (!$configured -and $state -cne 't')) { throw 'The trial route ConfigMap and database disagree.' }
if (!$configured) { Write-Output 'The exact trial no-answer route is already disabled and drained.'; return }
$patch = New-CallbackStationThirdRouteCAS $route @{ingressAddress=$ip}
$file = Join-Path $root ('.cache/close-callback333-no-answer-' + [Guid]::NewGuid().ToString('N') + '.json')
try {
    [IO.File]::WriteAllText($file,(ConvertTo-Json -InputObject $patch -Depth 12 -Compress))
    $preview = Close-Kube patch configmap voice-route-config --type=json --patch-file $file --dry-run=server -o json | ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $preview $ip ''
    if (!$Apply) { Write-Output 'Verified the exact trial no-answer history and route-close server preview.'; return }
    Assert-ClosedWorkloads
    $closed = Close-SQL @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL synchronous_commit=on;
SELECT pg_advisory_xact_lock(7468827104) AS route_lock \gset
SELECT pg_advisory_xact_lock(963634) AS bootstrap_lock \gset
SELECT pg_advisory_xact_lock(hashtextextended('$($pin.tenant)',963634)) AS tenant_lock \gset
DO $tag
BEGIN
    $guard
    UPDATE v2_voice.bindings SET enabled=false,drained=true,disabled_at=clock_timestamp()
    WHERE (generation,tenant_id,queue_id)=('$($pin.binding)','$($pin.tenant)','$($pin.queue)') AND enabled AND NOT drained;
    IF NOT ($matcherDenied) THEN
        RAISE EXCEPTION 'The drained trial binding still admits the production matcher';
    END IF;
END;
$tag;
$disabled
COMMIT;
"@
    if ($closed -cne 't') { throw 'The exact trial database binding did not drain and deny the matcher.' }
    # A failed or ambiguous CAS leaves the database safely closed. Re-running
    # this operation proves the same scope and can finish that exact CAS.
    try { Close-Kube patch configmap voice-route-config --type=json --patch-file $file | Out-Null }
    catch {
        $observed = Close-Kube get configmap voice-route-config -o json | ConvertFrom-Json
        if ([string]$observed.data.generation -ceq $pin.binding) {
            throw 'The exact trial binding is safely drained. Re-run the same close to verify and finish its ConfigMap CAS.'
        }
        Assert-CallbackStationThirdRouteConfig $observed $ip ''
    }
    Assert-CallbackStationThirdRouteConfig (Close-Kube get configmap voice-route-config -o json | ConvertFrom-Json) $ip ''
    if ((Close-SQL $read) -cne 't') { throw 'The exact trial post-close database proof changed.' }
    Write-Output 'The exact trial no-answer route is disabled and drained.'
} finally {
    if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
}
