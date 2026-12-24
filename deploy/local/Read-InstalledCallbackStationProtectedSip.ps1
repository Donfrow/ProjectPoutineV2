[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $VoicePodUID,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $RolloutScope,
    [switch] $GuardedPredecessor,
    [switch] $RestartReadback,
    [switch] $NewDeliveryReadback,
    [ValidateSet('333dec1605','333dec1606','333dec1607','333dec1608','333dec1609','333dec1610','333dec1611')][string] $ReplacementScope
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationProtectedSipConfig.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$flags = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n','projectpoutine-v2','--request-timeout=5s')
$annotation = 'projectpoutine.station-physical-rollout'

function Kube {
    $ErrorActionPreference = 'Continue'
    $reply = @(& $kubectl @flags @args 2>$null)
    if ($LASTEXITCODE) { throw 'The exact installed protected SIP proof could not be read.' }
    $reply
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 Voice target.'
}
$deployment = Kube get deployment voice-switch -o json | ConvertFrom-Json
$pods = @((Kube get pod -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items)
$firstFault = $RolloutScope -ceq $stationDiagnosticImages.platformPreflight333.rollout
$fault = if ($firstFault) { $stationDiagnosticImages.platformPreflight333 } else { $stationDiagnosticImages.platformPreflight333Retry }
$platformPreflight = $RolloutScope -ceq $fault.rollout -and !$GuardedPredecessor
$sixth = $ReplacementScope -ceq '333dec1606'
$eleventh = $ReplacementScope -ceq '333dec1611'
$tenth = $eleventh -or $ReplacementScope -ceq '333dec1610'
$ninth = $tenth -or $ReplacementScope -ceq '333dec1609'
$eighth = $ninth -or $ReplacementScope -ceq '333dec1608'
$seventh = $eighth -or $ReplacementScope -ceq '333dec1607'
$noAnswer = $stationDiagnosticImages.installedNoAnswer333
$successor = $stationDiagnosticImages.installedNoAnswer333Successor
if ($eighth) {
    $noAnswer = $successor
    $successor = $stationDiagnosticImages.installedNoAnswer333Retry
}
if ($ninth) {
    $noAnswer = $successor
    $successor = $stationDiagnosticImages.installedNoAnswer333Ninth
}
if ($tenth) {
    $noAnswer = $successor
    $successor = $stationDiagnosticImages.installedNoAnswer333Tenth
}
if ($eleventh) {
    $noAnswer = $successor
    $successor = $stationDiagnosticImages.installedNoAnswer333Eleventh
}
if ($NewDeliveryReadback) {
    if (!$seventh -or !$GuardedPredecessor -or $RestartReadback -or $successor.deliveryVoiceUID -or
        $pods.Count -ne 1 -or $pods[0].metadata.uid -cne $VoicePodUID -or $VoicePodUID -ceq $successor.preparedVoicePod -or
        (Kube get configmap voice-route-config -o 'jsonpath={.data.generation}') -cne $successor.binding -or
        (Kube exec $pods[0].metadata.name -c voice-observer '--' printenv VOICE_BINDING_GENERATION) -cne $successor.binding) {
        throw 'The new Delivery pod must be on the fresh 07 route.'
    }
    # In-memory observation only. Later operations must supply the recorded profile.
    $successor | Add-Member -NotePropertyName deliveryVoiceUID -NotePropertyValue $VoicePodUID -Force
    $successor | Add-Member -NotePropertyName deliveryVoiceReplicaSet -NotePropertyValue $pods[0].metadata.ownerReferences[0].uid -Force
}
if ($RolloutScope -ceq $successor.rollout -and !$seventh) { $noAnswer = $successor }
if (!$seventh -and $RolloutScope -ceq $stationDiagnosticImages.installedNoAnswer333Retry.rollout) {
    $noAnswer = $stationDiagnosticImages.installedNoAnswer333Retry
}
if (!$seventh -and $RolloutScope -ceq $stationDiagnosticImages.installedNoAnswer333Ninth.rollout) {
    $noAnswer = $stationDiagnosticImages.installedNoAnswer333Ninth
}
if (!$seventh -and $RolloutScope -ceq $stationDiagnosticImages.installedNoAnswer333Tenth.rollout) {
    $noAnswer = $stationDiagnosticImages.installedNoAnswer333Tenth
}
if (!$seventh -and $RolloutScope -ceq $stationDiagnosticImages.installedNoAnswer333Eleventh.rollout) {
    $noAnswer = $stationDiagnosticImages.installedNoAnswer333Eleventh
}
$noAnswerRollout = $noAnswer.candidateScope -cin @('333dec1606','333dec1607','333dec1608','333dec1609','333dec1610','333dec1611') -and $noAnswer.replacementScope -ceq $noAnswer.candidateScope -and
    $RolloutScope -ceq $noAnswer.rollout
$next = if ($sixth) { $stationDiagnosticImages.installedNoAnswer333 } else { $stationDiagnosticImages.platformPreflight333Retry }
if ($seventh) {
    $next = $successor
    $fault = $noAnswer
    if (!$GuardedPredecessor -or !$noAnswerRollout -or $next.replacementScope -cne $ReplacementScope -or
        $next.predecessorSipUID -cne $noAnswer.sipConfigUID) { throw 'Wrong 07 predecessor scope.' }
}
if (($ReplacementScope -and !$GuardedPredecessor) -or ($GuardedPredecessor -and (
    ($sixth -and ($firstFault -or $RolloutScope -cne $fault.rollout -or $fault.scope -cne '333dec1605' -or $next.replacementScope -cne '333dec1606')) -or
    (!$sixth -and !$seventh -and (!$firstFault -or $next.scope -cne '333dec1605'))))) {
    throw 'Guarded predecessor proof is restricted to the exact healthy rollout of the selected successor.'
}
$expectedImage = if ($RolloutScope -ceq $stationDiagnosticImages.manual333.rollout) { $stationDiagnosticImages.manual333.voice }
    elseif ($RolloutScope -ceq $stationDiagnosticImages.manual333Retry.rollout) { $stationDiagnosticImages.manual333Retry.voice }
    elseif ($RolloutScope -ceq $stationDiagnosticImages.manual333Next.rollout) { $stationDiagnosticImages.manual333Next.voice }
    elseif ($noAnswerRollout) { $noAnswer.voice }
    elseif ($platformPreflight -or $GuardedPredecessor) { $fault.voice }
    else { $stationDiagnosticImages.voice }
if ($deployment.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
    $deployment.status.readyReplicas -ne 1 -or $deployment.status.observedGeneration -ne $deployment.metadata.generation -or
    $deployment.spec.template.metadata.annotations.$annotation -cne $RolloutScope -or
    $pods.Count -ne 1 -or $pods[0].metadata.uid -cne $VoicePodUID -or
    $pods[0].metadata.annotations.$annotation -cne $RolloutScope -or $pods[0].spec.nodeName -cne "$context-server-0" -or
    (Get-CallbackStationLiveVoicePin $pods[0] -RestartReadback:$RestartReadback -SuccessorPreparation:$seventh) -cne $expectedImage) {
    throw 'The original protected SIP workload changed.'
}
$pod = $pods[0]
$owner = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
if ($owner.Count -ne 1) { throw 'Expected the original protected SIP ReplicaSet.' }
$rs = Kube get rs $owner[0].name -o json | ConvertFrom-Json
if ($RestartReadback -and (!$noAnswerRollout -or $GuardedPredecessor -or
    $rs.metadata.name -cne $noAnswer.replicaSet -or $rs.metadata.deletionTimestamp -or
    @($rs.metadata.ownerReferences).Count -ne 1 -or $deployment.metadata.deletionTimestamp -or
    $deployment.spec.replicas -ne 1 -or $rs.spec.replicas -ne 1)) {
    throw 'The restarted 06 workload lineage changed.'
}
if ($rs.metadata.uid -cne $owner[0].uid -or @($rs.metadata.ownerReferences | Where-Object {
        $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $deployment.metadata.uid
    }).Count -ne 1) { throw 'The protected SIP pod lost its Deployment lineage.' }

$baseline = Kube get configmap voice-switch -o json | ConvertFrom-Json
$plan = if ($platformPreflight) {
    New-CallbackStationPlatformPreflightSipConfigMap -Baseline $baseline -Scope $RolloutScope -ReplacementScope $fault.scope
} else { New-CallbackStationProtectedSipConfigMap -Baseline $baseline -Scope $RolloutScope }
$map = Kube get configmap $plan.Manifest.metadata.name -o json | ConvertFrom-Json
if ($platformPreflight) {
    Assert-CallbackStationPlatformPreflightSipConfigMap -Candidate $map -Plan $plan
    if ($map.metadata.uid -cne $fault.faultSipUID -or $plan.SHA256 -cne $fault.faultSipSHA256 -or
        $map.metadata.labels.'projectpoutine.callback-tenant' -cne $fault.tenant -or
        $map.metadata.labels.'projectpoutine.callback-purpose' -cne 'platform-preflight-sip') {
        throw 'The mounted fault SIP ConfigMap is outside the exact commissioned 04 tenant scope.'
    }
} else {
    Assert-CallbackStationProtectedSipConfigMap -Candidate $map -Plan $plan
    if ($GuardedPredecessor -and ($map.metadata.uid -cne $next.predecessorSipUID -or
        $map.metadata.labels.'projectpoutine.callback-tenant' -cne $fault.tenant -or
        $map.metadata.labels.'projectpoutine.callback-purpose' -cne 'protected-station-sip')) {
        throw 'The exact restored predecessor SIP ConfigMap changed.'
    }
    if ($noAnswerRollout -and ($map.metadata.uid -cne $noAnswer.sipConfigUID -or
        $map.metadata.labels.'projectpoutine.callback-tenant' -cne $noAnswer.tenant -or
        $map.metadata.labels.'projectpoutine.callback-purpose' -cne 'protected-station-sip')) {
        throw 'The installed 06 healthy SIP map does not match the exact commissioning.'
    }
}
foreach ($spec in @($deployment.spec.template.spec,$pod.spec)) {
    $volume = @($spec.volumes | Where-Object name -CEQ 'config')
    $mount = @($spec.containers[0].volumeMounts | Where-Object mountPath -CEQ '/voice-config')
    if ($spec.hostNetwork -or $spec.hostPID -or $spec.hostIPC -or $spec.automountServiceAccountToken -ne $false -or
        @($spec.containers.ports | Where-Object { $_.hostPort }).Count -or
        $volume.Count -ne 1 -or $volume[0].configMap.name -cne $map.metadata.name -or $volume[0].configMap.optional -or
        $volume[0].configMap.items -or $mount.Count -ne 1 -or $mount[0].name -cne 'config' -or !$mount[0].readOnly -or
        $mount[0].subPath -or $mount[0].subPathExpr) { throw 'The mounted protected SIP configuration changed.' }
    if ($sixth -or $seventh) {
        $nativeVolume = @($spec.volumes | Where-Object name -CEQ 'callback-station-native')
        $nativeMount = @($spec.containers[0].volumeMounts | Where-Object name -CEQ 'callback-station-native')
        if ($nativeVolume.Count -ne 1 -or $nativeVolume[0].secret.secretName -cne $next.nativeSecret -or
            $nativeVolume[0].secret.defaultMode -ne 288 -or $nativeVolume[0].secret.optional -or $nativeVolume[0].secret.items -or
            $nativeMount.Count -ne 1 -or $nativeMount[0].mountPath -cne '/callback-station-native' -or
            !$nativeMount[0].readOnly -or $nativeMount[0].subPath -or $nativeMount[0].subPathExpr) {
            throw 'Guarded 06 predecessor does not mount its exact prepared native Secret.'
        }
    }
}
if (($sixth -or $seventh) -and ($next.nativeSecretUID -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z' -or
    (Kube get secret $next.nativeSecret -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-tenant}|{.metadata.labels.projectpoutine\.callback-replacement}|{.metadata.deletionTimestamp}') -cne
        "$($next.nativeSecretUID)|true|$($next.tenant)|$ReplacementScope|" -or
    (Kube exec $pod.metadata.name -c voice-switch '--' cat /voice-runtime/station-qa-runtime) -cne $next.runtime)) {
    throw 'The 06 prepared native Secret or original healthy runtime changed.'
}
$services = @((Kube get services -o json | ConvertFrom-Json).items)
foreach ($service in $services) {
    $selector = @($service.spec.selector.PSObject.Properties | Where-Object { $_ })
    if ($selector.Count -and @($selector | Where-Object { $pod.metadata.labels.($_.Name) -cne $_.Value }).Count -eq 0) {
        throw 'A Kubernetes Service selects the protected SIP switch.'
    }
}

$native = @('exec',$pod.metadata.name,'-c','voice-switch','--')
$binary = '/opt/freeswitch/bin/fs_cli'
$core = Kube @native $binary -n -x 'global_getvar core_uuid' voice-switch
if ($core -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z') {
    throw 'The protected SIP core identity is unavailable.'
}
$probe,$marker = if ($platformPreflight) {
    @((Get-CallbackStationPlatformPreflightSipNativeProbe -SHA256 $plan.SHA256),'platform-preflight-station-sip-ready')
} else { @((Get-CallbackStationProtectedSipNativeProbe -SHA256 $plan.SHA256),'protected-station-sip-ready') }
$encoding = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($probe.Replace([string][char]13,'')))
if ((Kube @native /bin/bash -ec "source <(printf %s $encoding | base64 -d)") -cne $marker -or
    (Kube @native $binary -n -x 'global_getvar core_uuid' voice-switch) -cne $core -or
    (Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $VoicePodUID -or
    (Kube get deployment voice-switch -o 'jsonpath={.metadata.resourceVersion}') -cne $deployment.metadata.resourceVersion -or
    (Kube get configmap $map.metadata.name -o 'jsonpath={.metadata.uid}') -cne $map.metadata.uid) {
    throw 'The exact mounted protected SIP profiles did not pass readback.'
}
$result = [ordered]@{voicePod=$VoicePodUID;core=$core;rollout=$RolloutScope;configUID=$map.metadata.uid;sha256=$plan.SHA256}
if ($RestartReadback) {
    $channels = @((Kube @native $binary -n -x 'show channels count' voice-switch) | Where-Object { $_ })
    if ($core -cne 'c603b02f-0d27-4953-b913-dd2b96600388' -or $channels.Count -ne 1 -or
        $channels[0] -cne '0 total.' -or (Kube @native $binary -n -x 'global_getvar core_uuid' voice-switch) -cne $core) {
        throw 'The restarted 06 core changed or is not idle.'
    }
    $result.podUID = $VoicePodUID
    $result.pod = $pod.metadata.name
}
if ($platformPreflight) {
    $result.kind = 'platform-preflight-absent'
    $result.replacementScope = $fault.scope
}
$result | ConvertTo-Json -Compress
