[CmdletBinding()]
param(
    [switch] $Successor,
    [switch] $Retry,
    [Parameter(Mandatory)][ValidateSet('Preview','Apply')][string] $Mode,
    [Parameter(Mandatory)][ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $Cohort
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Get-Callback333NoAnswerLiveCommissionSQL.ps1')
. (Join-Path $PSScriptRoot 'Get-Callback333NoAnswerInstalledCohortSQL.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
. (Join-Path $PSScriptRoot 'Switch-CallbackStationPhysicalWorkerTenant.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$profiles = ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json')) | ConvertFrom-Json)
$pins = if ($Retry) { $profiles.installedNoAnswer333Eleventh } elseif ($Successor) { $profiles.installedNoAnswer333Successor } else { $profiles.installedNoAnswer333 }
$trial = if ($Retry) { '11' } elseif ($Successor) { "07" } else { "06" }
$trialScope = "333dec16$trial"
if ($pins.replacementScope -cne $trialScope) { throw "Unexpected $trialScope commissioning profile." }
$flags = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev',
    '-n','projectpoutine-v2','--request-timeout=15s')

function Read-Target {
    $output = & kubectl.exe @flags @args 2>$null
    if ($LASTEXITCODE) { throw 'Could not verify the local trial commissioning target.' }
    $output
}

function Read-PinnedWorkload($Name,$Deployment,$Pod,$ReplicaSet,$SHA,$Image) {
    $live = Read-Target get deployment $Name -o json | ConvertFrom-Json
    $pods = @((Read-Target get pod -l "app.kubernetes.io/name=$Name" -o json | ConvertFrom-Json).items)
    $member = $pods[0]
    $owner = @($member.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    $template = $live.spec.template
    $observed = if ($Name -ceq 'voice-switch') { Get-CallbackStationPhysicalRekeySHA256 $template }
        else { Get-CallbackStationStandbyTemplateSHA $template }
    $scopeAnnotation = if ($Name -ceq 'voice-switch') { 'projectpoutine.station-no-answer-candidate' }
        else { 'projectpoutine.station-replacement' }
    if ($live.metadata.uid -cne $Deployment -or $live.metadata.deletionTimestamp -or $live.status.readyReplicas -ne 1 -or
        $live.status.observedGeneration -ne $live.metadata.generation -or $observed -cne $SHA -or
        $pods.Count -ne 1 -or $member.metadata.uid -cne $Pod -or $member.metadata.deletionTimestamp -or
        $member.spec.nodeName -cne 'k3d-projectpoutine-v2-dev-server-0' -or $owner.Count -ne 1 -or $owner[0].uid -cne $ReplicaSet -or
        $member.metadata.annotations.$scopeAnnotation -cne $trialScope -or
        @($member.status.containerStatuses).Count -ne @($template.spec.containers).Count -or
        @($member.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $Image }).Count) {
        throw 'The commissioned local trial workload changed.'
    }
    $rs = Read-Target get replicaset $owner[0].name -o json | ConvertFrom-Json
    if ($rs.metadata.uid -cne $ReplicaSet -or $rs.metadata.deletionTimestamp -or
        @($rs.metadata.ownerReferences | Where-Object { $_.kind -ceq 'Deployment' -and $_.controller -and $_.uid -ceq $Deployment }).Count -ne 1) {
        throw 'The commissioned workload ReplicaSet lost its original owner.'
    }
    [pscustomobject]@{Pod=$member;Template=$template;Version=$live.metadata.resourceVersion}
}

function Read-Boundary {
    if ((Read-Target config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Read-Target get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
        (Read-Target get pod postgres-0 -o 'jsonpath={.metadata.uid}|{.status.containerStatuses[0].ready}') -cne "$($pins.postgresPod)|true" -or
        (Read-Target get secret callback332-acceptance-login-$trialScope -o 'jsonpath={.metadata.uid}|{.metadata.deletionTimestamp}') -cne "$($pins.loginSecretUID)|") {
        throw 'The commissioning namespace, database or trial login changed.'
    }
    $voice = Read-PinnedWorkload 'voice-switch' '4a0a8333-d8c8-4ca5-8475-36fb6679e559' $pins.podUID `
        $pins.replicaSetUID $pins.acceptanceVoiceTemplateSHA256 $pins.voice
    $platform = Read-PinnedWorkload 'platform-tenant' '53183434-8527-418d-b7d5-0410d96e5c8b' $pins.acceptancePlatformPod `
        $pins.acceptancePlatformReplicaSet $pins.acceptancePlatformTemplateSHA256 $pins.acceptancePlatformImage
    if (@($voice.Pod.spec.containers).Count -ne 27 -or @($voice.Pod.spec.initContainers).Count -ne 6 -or
        (Read-Target exec $voice.Pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $pins.acceptanceVoiceCore -or
        (Read-Target exec $voice.Pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -cnotcontains '0 total.') {
        throw 'The original trial native core is outside the idle boundary.'
    }
    $null = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $pins.podUID -RolloutScope $pins.rollout
    $route = Read-Target get configmap voice-route-config -o json | ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $route '10.43.44.85' $pins.binding
    $envs = @{}
    foreach ($entry in $platform.Template.spec.containers[0].env) { $envs.Add($entry.name,$entry) }
    if ($envs.V2_CALLBACK_NO_ANSWER_RECEIPT_PROFILE.value -cne 'installed-local' -or
        $envs.V2_CALLBACK_NO_ANSWER_APPLY_ENABLED.value -cne 'true' -or
        (Read-Target get cm callback-station-no-answer-ca-$trialScope -o 'jsonpath={.metadata.uid}|{.immutable}') -cne "$($pins.receiverCAUID)|true") {
        throw 'The exact trial receipt and cutoff-applier configuration changed.'
    }
    $leaves = foreach ($lane in @('station','recipient','apply')) {
        $prefix = 'V2_CALLBACK_NO_ANSWER_RECEIPT_' + $lane.ToUpperInvariant()
        $dsn = "callback-station-no-answer-$lane-db-$trialScope"
        $trust = "callback-station-delivery-$($pins.deliveryCredentialScope)-no-answer-$lane"
        $leaf = $pins."${lane}Leaf"
        if ($envs["${prefix}_LEAF_SHA256"].value -cne $leaf -or
            $envs["${prefix}_DB"].valueFrom.secretKeyRef.name -cne $dsn -or
            (Read-Target get secret $dsn -o 'jsonpath={.metadata.uid}|{.immutable}') -cne "$($pins."${lane}DSNSecretUID")|true" -or
            (Read-Target get secret $trust -o 'jsonpath={.metadata.uid}|{.immutable}') -cne "$($pins."${lane}TLSSecretUID")|true") {
            throw 'A distinct trial actor trust input changed.'
        }
        $leaf
    }
    [pscustomobject]@{Fence="$($voice.Version)|$($platform.Version)|$($route.metadata.resourceVersion)";Leaves=@($leaves)}
}

$before = Read-Boundary
$priorEvidence = Join-Path $root '.cache/ppv2-333-installed-candidate/platform-fifth-chrome.json'
$coldSource = Get-Callback333NoAnswerInstalledCohortSQL -EvidencePath $priorEvidence
$coldPins = @([regex]::Matches($coldSource,"source_sha256=decode\('([a-f0-9]{64})','hex'\)") |
    ForEach-Object { $_.Groups[1].Value } | Sort-Object -Unique)
if ($coldPins.Count -ne 1) { throw 'The exact cold release source signature is unavailable.' }
$now = [DateTime]::UtcNow
$format = "yyyy-MM-dd'T'HH:mm:ss'Z'"
$sql = Get-Callback333NoAnswerLiveCommissionSQL -Successor:$Successor -Retry:$Retry -Cohort $Cohort -PlatformPod $pins.acceptancePlatformPod `
    -VoicePod $pins.podUID -SwitchCore $pins.acceptanceVoiceCore -Leaves $before.Leaves -ColdSourceSHA256 $coldPins[0] `
    -NotBefore $now.AddSeconds(-5).ToString($format,[Globalization.CultureInfo]::InvariantCulture) `
    -NotAfter $now.AddMinutes(10).ToString($format,[Globalization.CultureInfo]::InvariantCulture)
if ($sql.TrimEnd() -cnotmatch 'COMMIT;\z') { throw 'Unexpected commissioning transaction boundary.' }
if ($Mode -ceq 'Preview') { $sql = $sql.TrimEnd() -creplace 'COMMIT;\z','ROLLBACK;' }
if ((Read-Boundary).Fence -cne $before.Fence) { throw 'A pinned trial workload changed before commissioning.' }
$sql | & kubectl.exe @flags exec -i postgres-0 '--' /bin/sh -ec 'tr -d ''\015'' | psql "$@"' sh `
    -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1
if ($LASTEXITCODE) { throw 'The exact scoped commissioning transaction failed.' }
if ((Read-Boundary).Fence -cne $before.Fence) { throw 'Read back the exact commissioning receipt before proceeding.' }
$policy = "(tenant_id,queue_id,binding)=('$($pins.tenant)','$($pins.queue)','$($pins.binding)')"
$receipt = if ($Mode -ceq 'Preview') {
    "SELECT to_regclass('v2_voice.callback_333_${trial}_live_commission') IS NULL AND to_regclass('v2_voice.callback_333_${trial}_live_intake') IS NULL AND NOT EXISTS(SELECT FROM v2_voice.callback_local_deferral_policy WHERE $policy);"
} else {
    @"
SELECT (SELECT count(*) FROM v2_voice.callback_333_${trial}_live_commission WHERE scope='$trialScope' AND cohort_id='$Cohort'
    AND (voice_pod,platform_pod,core)=('$($pins.podUID)','$($pins.acceptancePlatformPod)','$($pins.acceptanceVoiceCore)')
    AND not_before<=clock_timestamp() AND not_after>clock_timestamp()+interval '60 seconds')=1
  AND (SELECT count(*) FROM v2_voice.callback_local_deferral_policy WHERE $policy
    AND (customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults)=(1,3,5,3))=1
  AND NOT EXISTS (SELECT FROM v2_voice.callback_333_${trial}_live_intake)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership WHERE closed_at IS NULL OR tenant_id='$($pins.tenant)')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry WHERE enabled OR tenant_id='$($pins.tenant)')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry WHERE enabled OR tenant_id='$($pins.tenant)');
"@
}
if ((Read-Target exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $receipt) -cne 't') {
    throw 'The exact trial commissioning or preview rollback receipt did not match.'
}
Write-Output "The exact trial no-answer commissioning $Mode transaction passed."
