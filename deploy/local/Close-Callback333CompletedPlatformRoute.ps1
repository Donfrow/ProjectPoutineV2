[CmdletBinding()]
param(
    [string] $EvidencePath,
    [ValidatePattern('\A(?-i:333dec160[45])\z')][string] $AcceptanceScope = '333dec1604',
    [switch] $FailedReadyPreflight,
    [switch] $RetainedHistory,
    [switch] $Apply,
    [switch] $ProofOnly
)

$ErrorActionPreference = 'Stop'
if (($Apply -and $ProofOnly) -or ([bool]$FailedReadyPreflight -eq [bool]$EvidencePath) -or
    ($FailedReadyPreflight -and $AcceptanceScope -cne '333dec1604')) {
    throw 'Choose exact completed evidence or the failed Ready attempt, and either proof rendering or apply.'
}
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev',
    '-n','projectpoutine-v2','--request-timeout=20s')
$pin = Get-Callback333PlatformPreflightIdentity $AcceptanceScope
$scopeLabel = $AcceptanceScope.Substring(8)
$binding = if ($AcceptanceScope -ceq '333dec1605') { '53f972eb-8f8d-4c13-b24a-7b37676b93d2' }
    else { '1b4eee28-0d0d-4ea7-ad15-1e3462f3de46' }
$ip = '10.43.44.85'
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
$digest = '\A(?!0{64}\z)[a-f0-9]{64}\z'
$stamp = '\A[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]{1,6})?Z\z'

function Read-Callback333CloseEvidence([string] $Path,[int] $Limit) {
    $file = Get-Item -LiteralPath $Path -Force
    $roots = @((Join-Path $root '.cache'),(Join-Path $root 'bin'))
    $within = @($roots | Where-Object { $file.FullName.StartsWith($_ + [IO.Path]::DirectorySeparatorChar,[StringComparison]::OrdinalIgnoreCase) })
    if ($within.Count -ne 1 -or $file.PSIsContainer -or $file.Length -lt 1 -or $file.Length -gt $Limit -or
        ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'The exact local evidence file is unavailable.' }
    for ($directory = $file.Directory; $directory -and $directory.FullName -ine $root; $directory = $directory.Parent) {
        if ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'The evidence path crosses a reparse point.' }
    }
    if (!$directory) { throw 'The evidence path is outside the exact workspace.' }
    [IO.File]::ReadAllText($file.FullName)
}

if ($FailedReadyPreflight) {
    $result = [pscustomobject]@{
        attempt='b48cd7e0-cf60-4458-9081-791c63eb3ea3';interaction='19e1feed-47bd-474e-ac9f-d0abb0363f1a';
        voicePod='630845d6-e869-4d60-b3ed-bddfd8f45998';switchCore='e43395d4-92b1-4904-a21a-95c3fe19abb6'
    }
    if ($pin.acceptanceVoicePod -cne $result.voicePod -or $pin.binding -cne $binding) {
        throw 'The failed Ready 04 original Voice and binding identities changed.'
    }
    $unclaimed = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333PlatformReadyUnclaimed.sql')).Trim().TrimEnd(';')
    # The default SQL is part of the immutable 06 commission digest.
    $callProof = "(SELECT count(*) FROM v2_voice.calls WHERE tenant_id='$($pin.tenant)')=1"
    if ($RetainedHistory) {
        if (!$ProofOnly) { throw 'Retained history is only for successor evidence.' }
        $callProof = @"
($callProof OR (
      NOT EXISTS (SELECT FROM v2_voice.calls WHERE tenant_id='$($pin.tenant)')
      AND EXISTS (SELECT FROM v2_voice.callback_requests WHERE tenant_id='$($pin.tenant)'
          AND id='372249fa-5c70-44aa-96fb-9c9e02c09945' AND binding='$binding' AND recipient_kind='local_fixture'
          AND inbound_ended_at='2026-12-17T04:09:11.011739Z' AND inbound_ended_at<=clock_timestamp()-interval '24 hours')))
"@
    }
    $proof = @"
SELECT count(*)=1 FROM ($unclaimed) f WHERE f.cleaned AND f.attempt_id='$($result.attempt)'
  AND EXISTS (SELECT FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i
      ON (i.tenant_id,i.id,i.queue_id)=(r.tenant_id,r.interaction_id,r.queue_id)
    WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.binding,r.state,i.state,i.revision,i.enqueued_at,i.callback_source_id)=
      ('$($pin.tenant)','$($result.attempt)','$($result.interaction)','$binding','expired','callback_waiting',8,
       '2026-12-17T04:09:10.457786Z','f4a4502d-5c96-44d1-a40a-25e8dcffc043') AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL)
  AND (SELECT count(*) FROM v2_voice.callback_requests WHERE tenant_id='$($pin.tenant)')=1
  AND $callProof
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL OR tenant_id='$($pin.tenant)')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults WHERE tenant_id='$($pin.tenant)')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes WHERE tenant_id='$($pin.tenant)')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_transitions WHERE tenant_id='$($pin.tenant)')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
  AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp())
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
     'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility',
     'v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer') AND NOT rolcanlogin AND rolpassword IS NULL)=7
  AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
     'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility',
     'v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer'))
"@
} else {
    $result = Read-Callback333CloseEvidence $EvidencePath 12160 | ConvertFrom-Json
    $planBody = Read-Callback333CloseEvidence $result.planPath 4096
    $plan = $planBody | ConvertFrom-Json
    $fault = $result.proof
    $resume = $result.resume
    $idFields = @($pin.tenant,$pin.runtime,$pin.generation,$pin.queue,$binding,$result.attempt,$result.interaction,
        $result.voicePod,$result.switchCore,$fault.requestId,$resume.source,$plan.adapterBoot,$plan.agent)
    if (@($idFields | Where-Object { $_ -isnot [string] -or $_ -cnotmatch $uuid }).Count -or
    @(@($fault.observedAt,$fault.occurredAt,$fault.dueAt,$resume.originalEnqueuedAt,$resume.resumedAt) |
        Where-Object { $_ -isnot [string] -or $_ -cnotmatch $stamp }).Count -or
    $fault.bodyDigest -cnotmatch $digest -or $plan.claimLeaf -cnotmatch $digest -or
    $pin.binding -cne $binding -or $result.binding -cne $binding -or $result.runtime -cne $pin.runtime -or
    $result.voicePod -cne $pin.acceptanceVoicePod -or
    $plan.tenant -cne $pin.tenant -or $plan.queue -cne $pin.queue -or $plan.binding -cne $binding -or $plan.runtime -cne $pin.runtime -or
    $plan.generation -cne $pin.generation -or $plan.voicePod -cne $result.voicePod -or $plan.switchCore -cne $result.switchCore -or
    $plan.interaction -cne $result.interaction -or $plan.nativeRequest -cne $fault.requestId -or
    $result.sealed -isnot [bool] -or !$result.sealed -or $fault.state -cne 'before_due' -or $fault.faultCount -ne 1 -or $null -ne $fault.resumedAt -or
    [string]$fault.revision -cnotmatch '\A[1-9][0-9]{0,14}\z' -or [string]$plan.offerRevision -cnotmatch '\A[1-9][0-9]{0,14}\z' -or
    $fault.revision -ne ($plan.offerRevision+2) -or $resume.revision -ne ($fault.revision+1)) {
    throw 'The installed result, signed plan or natural resume does not match the exact scope.'
    }
    $plan64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($planBody))
    $fields = @{
    TENANT=$pin.tenant; RUNTIME=$pin.runtime; GENERATION=$pin.generation; BINDING=$binding; QUEUE=$pin.queue;
    ATTEMPT=$result.attempt; INTERACTION=$result.interaction; REQUEST=$fault.requestId; CORE=$result.switchCore;
    BOOT=$plan.adapterBoot; BODY_DIGEST=$fault.bodyDigest; CLAIM_LEAF=$plan.claimLeaf; VOICE_POD=$result.voicePod;
    SOURCE=$resume.source; AGENT=$plan.agent; OBSERVED=$fault.observedAt; OCCURRED=$fault.occurredAt; DUE=$fault.dueAt;
    REVISION=$fault.revision; ORIGINAL_ENQUEUED=$resume.originalEnqueuedAt; RESUMED=$resume.resumedAt;
    PLAN="convert_from(decode('$plan64','base64'),'UTF8')::jsonb"
    }
    $proof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333CompletedPlatformPreflight.sql')).Trim().TrimEnd(';')
    foreach ($key in $fields.Keys) { $proof = $proof.Replace("__${key}__",[string]$fields[$key]) }
    if ($proof -cmatch '__[A-Z_]+__') { throw 'An unresolved acceptance proof field remains.' }
    if ($AcceptanceScope -ceq '333dec1605') {
        $failedProof = & $PSCommandPath -FailedReadyPreflight -ProofOnly -RetainedHistory:$RetainedHistory
        if ($failedProof -isnot [string] -or !$failedProof.StartsWith('SELECT count(*)=1',[StringComparison]::Ordinal)) {
            throw 'The immutable failed Ready 04 proof is unavailable.'
        }
        $proof += "`n  AND ($failedProof)"
    }
}
if ($ProofOnly) { Write-Output $proof; return }
$disposition = if ($FailedReadyPreflight) { 'failed Ready' } else { 'completed fault' }

function Invoke-Callback333CloseKube {
    $output = & kubectl.exe @kube @args
    if ($LASTEXITCODE) { throw "The exact $scopeLabel local V2 Kubernetes operation failed." }
    $output
}

function Invoke-Callback333CloseSQL([string] $SQL) {
    if ((Invoke-Callback333CloseKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $pin.postgresPod) {
        throw "The exact $scopeLabel PostgreSQL Pod changed."
    }
    $output = @($SQL | & kubectl.exe @kube exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
    if ($LASTEXITCODE) { throw "The exact $scopeLabel binding database guard refused the operation." }
    $output
}

function Assert-Callback333ClosedExposure {
    $platform = Invoke-Callback333CloseKube get deployment platform-tenant -o json | ConvertFrom-Json
    $pods = @((Invoke-Callback333CloseKube get pods -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items |
        Where-Object { !$_.metadata.deletionTimestamp })
    $containers = @($platform.spec.template.spec.containers) + @($pods[0].spec.containers)
    if ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or $platform.status.readyReplicas -ne 1 -or
        $platform.status.observedGeneration -ne $platform.metadata.generation -or $pods.Count -ne 1 -or
        $platform.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne $pin.scope -or
        $pods[0].metadata.annotations.'projectpoutine.station-replacement' -cne $pin.scope -or !$pods[0].status.containerStatuses[0].ready -or
        $pods[0].status.containerStatuses[0].imageID -cne $pin.platform -or
        @($containers | Where-Object { $_.envFrom }).Count -or
        @($containers.env |
            Where-Object name -CMatch '^V2_CALLBACK_(PLATFORM_PREFLIGHT|NO_ANSWER|CALL_LATER)').Count) {
        throw "Close the exact $scopeLabel Platform fault exposure and wait for the Ready replacement before removing the route."
    }
    $owners = @($pods[0].metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owners.Count -ne 1) { throw "The $scopeLabel Ready Platform Pod ownership changed." }
    $replicaSet = Invoke-Callback333CloseKube get replicaset $owners[0].name -o json | ConvertFrom-Json
    if ($replicaSet.metadata.uid -cne $owners[0].uid -or @($replicaSet.metadata.ownerReferences | Where-Object {
        $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $platform.metadata.uid }).Count -ne 1) {
        throw "The $scopeLabel Ready Platform Deployment lineage changed."
    }
}

function Assert-Callback333ClosedNative {
    $pod = @((Invoke-Callback333CloseKube get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items |
        Where-Object { !$_.metadata.deletionTimestamp })
    if ($pod.Count -ne 1 -or $pod[0].metadata.uid -cne $result.voicePod) { throw "The original $scopeLabel Voice Pod changed." }
    $sip = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') `
        -VoicePodUID $result.voicePod -RolloutScope $pin.rollout | ConvertFrom-Json
    $native = @('exec',$pod[0].metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
    if ($sip.kind -cne 'platform-preflight-absent' -or $sip.replacementScope -cne $AcceptanceScope -or
        $sip.core -cne $result.switchCore -or
        (Invoke-Callback333CloseKube @native 'show channels count' voice-switch) -cnotcontains '0 total.' -or
        (Invoke-Callback333CloseKube @native "poutine_callback_guard recipient-status $($result.attempt)" voice-switch) -cne '-ERR unknown-permit' -or
        (Invoke-Callback333CloseKube @native "poutine_callback_guard status $($result.attempt)" voice-switch) -cne '-ERR unknown-permit' -or
        (Invoke-Callback333CloseKube @native 'global_getvar core_uuid' voice-switch) -cne $result.switchCore) {
        throw "The original idle $scopeLabel core or pre-Claim absence evidence changed."
    }
}

if ((Invoke-Callback333CloseKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472') {
    throw 'The dedicated installed local V2 API changed.'
}
$route = Invoke-Callback333CloseKube get configmap voice-route-config -o json | ConvertFrom-Json
$configured = [string]$route.data.generation
if ($configured -and $configured -cne $binding) { throw 'An unrelated V2 route is configured.' }
Assert-CallbackStationThirdRouteConfig $route $ip $configured
Assert-Callback333ClosedExposure
if ($configured) { Assert-Callback333ClosedNative }
$history = (Get-CallbackStationReplacementTransition $AcceptanceScope).historyFiles
$predicates = @($history | ForEach-Object { '(' + [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)).Trim().TrimEnd(';') + ')' }) -join ' AND '
$matcher = [regex]::Match([IO.File]::ReadAllText((Join-Path $root 'internal/routing/callback.go')),'(?s)const callbackOfferLive = `([^`]+)`').Groups[1].Value
if (!$matcher) { throw 'The production callback eligibility predicate is unavailable.' }
$bindingGuard = @"
IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap'
    OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
    OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
    OR NOT ($predicates) OR NOT ($proof)
    OR EXISTS (SELECT FROM v2_voice.bindings WHERE (enabled OR NOT drained) AND generation<>'$binding')
    OR NOT EXISTS (SELECT FROM v2_voice.bindings WHERE (generation,tenant_id,queue_id)=('$binding','$($pin.tenant)','$($pin.queue)')
        AND media_enabled AND browser_enabled AND local_callback_offers AND local_callback_reservations
        AND ((enabled AND NOT drained AND disabled_at IS NULL) OR (NOT enabled AND drained AND disabled_at IS NOT NULL)))
    THEN RAISE EXCEPTION 'The $scopeLabel fault evidence, original rank, predecessor history or sole binding changed'; END IF;
"@
$block = '$completed_platform_route$'
$disabled = @"
SELECT EXISTS (SELECT FROM v2_voice.bindings WHERE (generation,tenant_id,queue_id)=('$binding','$($pin.tenant)','$($pin.queue)') AND NOT enabled AND drained)
    AND NOT EXISTS (SELECT FROM v2_routing.interactions i WHERE (i.tenant_id,i.id)=('$($pin.tenant)','$($result.interaction)') AND ($matcher));
"@
$before = Invoke-Callback333CloseSQL "BEGIN READ ONLY; DO $block BEGIN $bindingGuard END; $block; $disabled ROLLBACK;"
if ($before -cnotin @('t','f') -or (!$configured -and $before -cne 't')) { throw "The $scopeLabel route ConfigMap and binding database disagree." }
if (!$configured) { Write-Output "The $disposition $scopeLabel route is already disabled and drained."; return }
$patch = New-CallbackStationThirdRouteCAS $route @{ingressAddress=$ip}
$file = Join-Path $root ('.cache/close-callback333-platform-route-' + [Guid]::NewGuid().ToString('N') + '.json')
try {
    [IO.File]::WriteAllText($file,(ConvertTo-Json -InputObject $patch -Depth 12 -Compress))
    $preview = Invoke-Callback333CloseKube patch configmap voice-route-config --type=json --patch-file $file --dry-run=server -o json | ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $preview $ip ''
    if (!$Apply) { Write-Output "Verified $disposition $scopeLabel history and the exact route close server preview."; return }
    Assert-Callback333ClosedExposure
    Assert-Callback333ClosedNative
    $closedDb = Invoke-Callback333CloseSQL @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL synchronous_commit=on;
SELECT pg_advisory_xact_lock(7468827104) AS route_lock \gset
SELECT pg_advisory_xact_lock(963634) AS bootstrap_lock \gset
SELECT pg_advisory_xact_lock(hashtextextended('$($pin.tenant)',963634)) AS tenant_lock \gset
DO $block
BEGIN
    $bindingGuard
    UPDATE v2_voice.bindings SET enabled=false,drained=true,disabled_at=clock_timestamp()
    WHERE (generation,tenant_id,queue_id)=('$binding','$($pin.tenant)','$($pin.queue)') AND enabled AND NOT drained;
END;
$block;
$disabled
COMMIT;
"@
    if ($closedDb -cne 't') { throw "The exact $scopeLabel binding did not drain or deny the matcher." }
    Invoke-Callback333CloseKube patch configmap voice-route-config --type=json --patch-file $file | Out-Null
    $closed = Invoke-Callback333CloseKube get configmap voice-route-config -o json | ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $closed $ip ''
    if ((Invoke-Callback333CloseSQL "BEGIN READ ONLY; DO $block BEGIN $bindingGuard END; $block; $disabled ROLLBACK;") -cne 't') {
        throw "The exact $scopeLabel post-close proof changed."
    }
    Write-Output "The $disposition $scopeLabel route is disabled and drained."
} finally {
    if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
}
