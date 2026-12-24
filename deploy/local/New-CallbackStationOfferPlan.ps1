[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$')][string] $InteractionId,
    [Parameter(Mandatory)][ValidatePattern('^(?!0{64}$)[a-f0-9]{64}$')][string] $SessionFingerprint,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')]
    [string] $ReserveRequestId,
    [Parameter(Mandatory)][ValidatePattern('\A[1-9][0-9]{0,15}\z')][string] $OfferRevision,
    [ValidateSet('333dec1601','333dec1602','333dec1603','333dec1604','333dec1605','333dec1606','333dec1611')][string] $AcceptanceScope,
    [Parameter(Mandatory)][string] $PlanPath
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
$revision = 0L
if (![long]::TryParse($OfferRevision,[Globalization.NumberStyles]::None,[Globalization.CultureInfo]::InvariantCulture,[ref]$revision) -or
    $revision -gt 9007199254740991) {
    throw 'Expected the exact Browser Reserve offer revision.'
}
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$destination = if ([IO.Path]::IsPathRooted($PlanPath)) { [IO.Path]::GetFullPath($PlanPath) } else {
    [IO.Path]::GetFullPath((Join-Path $root $PlanPath))
}
if (!$destination.StartsWith($root + [IO.Path]::DirectorySeparatorChar,[StringComparison]::OrdinalIgnoreCase) -or
    (Test-Path -LiteralPath $destination)) {
    throw 'Use a new offer plan path inside the local V2 workspace.'
}
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=12s')

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact local V2 offer-plan command failed.' }
}

$successor = $AcceptanceScope -ceq '333dec1611'
$trialScope = $AcceptanceScope
$postgresUID = if ($successor) { '86ef0fae-7166-41d5-9391-5ddd881b969b' } elseif ($AcceptanceScope) { '36740ce8-b923-4849-82e0-903180fd8c94' } else { 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' }
$profile = @($stationDiagnosticImages.manual333,$stationDiagnosticImages.manual333Retry,$stationDiagnosticImages.manual333Next,
    $stationDiagnosticImages.platformPreflight333,$stationDiagnosticImages.platformPreflight333Retry) |
    Where-Object scope -CEQ $AcceptanceScope
$platformFault = $AcceptanceScope -cin @('333dec1604','333dec1605')
$noAnswer = $successor -or $AcceptanceScope -ceq '333dec1606'
$trialTenant = if ($successor) { 'a5de83dc-eb7d-436d-afa0-ffff366c56c3' } else { 'a98956e3-ae77-4dae-b490-ace2946ead01' }
if ($successor) { $profile = $stationDiagnosticImages.installedNoAnswer333Eleventh }
elseif ($noAnswer) { $profile = $stationDiagnosticImages.installedNoAnswer333 }
$profilePlatform = if ($noAnswer) { $profile.acceptancePlatformImage } else { $profile.platform }
$feature = if ($noAnswer) { 'V2_CALLBACK_NO_ANSWER_APPLY_ENABLED' }
    elseif ($platformFault) { 'V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED' } else { 'V2_CALLBACK_CALL_LATER_ENABLED' }
if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) {
    throw 'The target is outside the exact dedicated local V2 stack.'
}
$platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
$settings = @{}
foreach ($item in $platform.spec.template.spec.containers[0].env) { $settings[$item.name] = $item.value }
if ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or
    $platform.status.readyReplicas -ne 1 -or $platform.status.observedGeneration -ne $platform.metadata.generation -or
    $settings.V2_CALLBACK_ENROLLMENT_PROFILE -cne 'installed-local' -or $settings.V2_CALLBACK_STATION_ACTIVATION_PROFILE -cne 'installed-local') {
    throw 'The installed Station Platform profile is not Ready.'
}
$tenant = $settings.V2_CALLBACK_ENROLLMENT_TENANT
if ($AcceptanceScope -and (!$profile -or $platform.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne $AcceptanceScope -or
    $platform.spec.template.spec.containers[0].image -cne $profilePlatform -or
    $tenant -cne $profile.tenant -or $settings[$feature] -cne 'true' -or
    ($noAnswer -and ($profile.replacementScope -cne $trialScope -or $tenant -cne $trialTenant -or
      $settings.V2_CALLBACK_NO_ANSWER_RECEIPT_PROFILE -cne 'installed-local' -or
      @($settings.Keys | Where-Object { $_ -cmatch '^V2_CALLBACK_(PLATFORM_PREFLIGHT|CALL_LATER)' }).Count)) -or
    ($platformFault -and @($settings.Keys | Where-Object { $_ -cmatch '^V2_CALLBACK_(NO_ANSWER|CALL_LATER)' }).Count))) {
    throw 'The exact 3.33 acceptance profile is not open.'
}
$generation = $settings.V2_CALLBACK_ENROLLMENT_GENERATION
$runtime = $settings.V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME
$uuid = '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$'
if (@(@($tenant,$generation,$runtime) -cnotmatch $uuid).Count) { throw 'Station profile identity is invalid.' }
$binding = Kube get configmap voice-route-config -o 'jsonpath={.data.generation}'
$pods = @((Kube get pods -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items |
    Where-Object { !$_.metadata.deletionTimestamp })
if ($binding -cnotmatch $uuid -or $pods.Count -ne 1 -or $pods[0].spec.nodeName -cne "$context-server-0") {
    throw 'The installed native Station worker layout is unavailable.'
}
$pod = $pods[0]
$voiceImage = Get-CallbackStationLiveVoicePin $pod
if ($AcceptanceScope -and ($binding -cne $profile.binding -or $voiceImage -cne $profile.voice -or
    $pod.metadata.annotations.'projectpoutine.station-physical-rollout' -cne $profile.rollout -or
    ($profile.runtime -and $runtime -cne $profile.runtime))) { throw 'The 3.33 offer is outside its exact native generation.' }
$core = Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
if ($core -cnotmatch $uuid -or $pod.metadata.uid -cnotmatch $uuid) { throw 'The installed FreeSWITCH core identity is unavailable.' }
if ($noAnswer -and ($generation -cne $profile.generation -or $pod.metadata.uid -cne $profile.podUID -or
    $core -cne $profile.acceptanceVoiceCore -or $pod.metadata.annotations.'projectpoutine.station-no-answer-candidate' -cne $trialScope -or
    (Kube get pods -l 'app.kubernetes.io/name=platform-tenant' -o 'jsonpath={.items[*].metadata.uid}') -cne $profile.acceptancePlatformPod)) {
    throw 'The exact commissioned 06 Voice and Platform identities changed.'
}

$offerQuery = @"
BEGIN READ ONLY;
SELECT concat_ws('|',i.queue_id,c.observation,i.assigned_agent_id,i.revision)
FROM v2_routing.interactions i
JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.queue_id)=(i.tenant_id,i.id,i.queue_id)
JOIN v2_voice.calls c ON (c.tenant_id,c.id,c.binding,c.queue_id)=(q.tenant_id,q.call_id,q.binding,q.queue_id)
JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(c.tenant_id,c.binding,c.queue_id)
JOIN v2_voice.observations o ON (o.tenant_id,o.id,o.binding)=(c.tenant_id,c.observation,c.binding)
JOIN v2_voice.callback_browser_link_epochs e ON e.tenant_id=i.tenant_id
JOIN v2_identity.sessions s ON (s.tenant_id,s.user_id,s.token_hash)=(i.tenant_id,i.assigned_agent_id,decode('$SessionFingerprint','hex'))
WHERE (i.tenant_id,i.id)=('$tenant','$InteractionId') AND i.state='callback_offered' AND i.work_kind='callback'
  AND i.revision=$OfferRevision AND i.offer_expires_at>clock_timestamp() AND s.expires_at>clock_timestamp() AND e.epoch=0
  AND c.binding='$binding' AND c.core_uuid='$core' AND c.state='closed' AND o.retired_at IS NULL
  AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
  AND b.enabled AND NOT b.drained AND b.local_callback_offers AND b.local_callback_reservations
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans p
      WHERE (p.tenant_id,p.station_generation)=('$tenant','$generation'));
ROLLBACK;
"@
$offer = @($offerQuery | & $kubectl @scope exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
$record = $offer[0] -split '\|'
if ($LASTEXITCODE -ne 0 -or $offer.Count -ne 1 -or $record.Count -ne 4 -or
    @($record[0..2] -cnotmatch $uuid).Count -or $record[3] -cne $OfferRevision -or
    ($AcceptanceScope -and $record[0] -cne $profile.queue) -or ($noAnswer -and $record[2] -cne $profile.agent)) {
    throw 'The current native core has no matching open offer for this exact signed-in Agent.'
}

$plan = [ordered]@{
    tenant=$tenant; binding=$binding; queue=$record[0]; observation=$record[1]; generation=$generation
    voicePod=$pod.metadata.uid; switchCore=$core; adapterBoot=[Guid]::NewGuid().ToString()
    launcherLeaf=$settings.V2_CALLBACK_ENROLLMENT_LEAF_SHA256; adapterLeaf=$settings.V2_CALLBACK_BROWSER_ACTIVATION_LEAF_SHA256
    claimLeaf=$settings.V2_CALLBACK_STATION_ACTIVATION_CLAIM_LEAF_SHA256
    witnessLeaf=$settings.V2_CALLBACK_STATION_ACTIVATION_WITNESS_LEAF_SHA256
    interaction=$InteractionId; agent=$record[2]; sessionFingerprint=$SessionFingerprint
    reserveRequest=$ReserveRequestId; prepareRequest=[Guid]::NewGuid().ToString()
    runtime=$runtime; nativeRequest=[Guid]::NewGuid().ToString(); adapterGrant=[Guid]::NewGuid().ToString()
    tokenDigest=''; offerRevision=$revision
}
if (@(@($plan.launcherLeaf,$plan.adapterLeaf,$plan.claimLeaf,$plan.witnessLeaf) -cnotmatch '^(?!0{64}$)[a-f0-9]{64}$').Count) {
    throw 'The installed Station leaf pins are invalid.'
}
$publish = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
cd /station-executor
test "$(stat -c '%u:%g:%a' .)" = 65532:65532:700
umask 077
mkdir .capability-lock
temporary=
trap 'if test -n "$temporary"; then rm -f -- "$temporary"; fi; rmdir .capability-lock' EXIT
test ! -e capability && test ! -L capability
temporary=$(mktemp .capability.XXXXXXXX)
od -An -tx1 -N32 /dev/urandom | tr -d ' \n' > "$temporary"
test "$(wc -c < "$temporary")" -eq 64
chmod 0400 "$temporary"
ln "$temporary" capability
rm -f "$temporary"
temporary=
sha256sum capability | cut -d ' ' -f 1
'@
$encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($publish.Replace([string][char]13,'')))
$plan.tokenDigest = Kube exec $pod.metadata.name -c voice-switch '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se"
if ($plan.tokenDigest -cnotmatch '^(?!0{64}$)[a-f0-9]{64}$' -or
    (Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $pod.metadata.uid) {
    throw 'The installed native capability was not published to its exact executor.'
}
$file = [IO.File]::Open($destination,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write)
try {
    $bytes = [Text.Encoding]::UTF8.GetBytes((ConvertTo-Json -InputObject $plan -Compress))
    $file.Write($bytes,0,$bytes.Length)
} finally { $file.Dispose() }
Write-Output "Wrote the installed Station plan for offer $InteractionId to $destination."
