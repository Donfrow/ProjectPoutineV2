[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $VoicePodUID,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $RolloutScope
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
if ($deployment.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
    $deployment.status.readyReplicas -ne 1 -or $deployment.status.observedGeneration -ne $deployment.metadata.generation -or
    $deployment.spec.template.metadata.annotations.$annotation -cne $RolloutScope -or
    $pods.Count -ne 1 -or $pods[0].metadata.uid -cne $VoicePodUID -or
    $pods[0].metadata.annotations.$annotation -cne $RolloutScope -or $pods[0].spec.nodeName -cne "$context-server-0" -or
    (Get-CallbackStationLiveVoicePin $pods[0]) -cne $stationDiagnosticImages.voice) {
    throw 'The original protected SIP workload changed.'
}
$pod = $pods[0]
$owner = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
if ($owner.Count -ne 1) { throw 'Expected the original protected SIP ReplicaSet.' }
$rs = Kube get rs $owner[0].name -o json | ConvertFrom-Json
if ($rs.metadata.uid -cne $owner[0].uid -or @($rs.metadata.ownerReferences | Where-Object {
        $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $deployment.metadata.uid
    }).Count -ne 1) { throw 'The protected SIP pod lost its Deployment lineage.' }

$baseline = Kube get configmap voice-switch -o json | ConvertFrom-Json
$plan = New-CallbackStationProtectedSipConfigMap -Baseline $baseline -Scope $RolloutScope
$map = Kube get configmap $plan.Manifest.metadata.name -o json | ConvertFrom-Json
Assert-CallbackStationProtectedSipConfigMap -Candidate $map -Plan $plan
foreach ($spec in @($deployment.spec.template.spec,$pod.spec)) {
    $volume = @($spec.volumes | Where-Object name -CEQ 'config')
    $mount = @($spec.containers[0].volumeMounts | Where-Object mountPath -CEQ '/voice-config')
    if ($spec.hostNetwork -or $spec.hostPID -or $spec.hostIPC -or $spec.automountServiceAccountToken -ne $false -or
        @($spec.containers.ports | Where-Object { $_.hostPort }).Count -or
        $volume.Count -ne 1 -or $volume[0].configMap.name -cne $map.metadata.name -or $volume[0].configMap.optional -or
        $volume[0].configMap.items -or $mount.Count -ne 1 -or $mount[0].name -cne 'config' -or !$mount[0].readOnly -or
        $mount[0].subPath -or $mount[0].subPathExpr) { throw 'The mounted protected SIP configuration changed.' }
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
$probe = Get-CallbackStationProtectedSipNativeProbe -SHA256 $plan.SHA256
$encoding = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($probe.Replace([string][char]13,'')))
if ((Kube @native /bin/bash -ec "source <(printf %s $encoding | base64 -d)") -cne 'protected-station-sip-ready' -or
    (Kube @native $binary -n -x 'global_getvar core_uuid' voice-switch) -cne $core -or
    (Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $VoicePodUID -or
    (Kube get deployment voice-switch -o 'jsonpath={.metadata.resourceVersion}') -cne $deployment.metadata.resourceVersion -or
    (Kube get configmap $map.metadata.name -o 'jsonpath={.metadata.uid}') -cne $map.metadata.uid) {
    throw 'The exact mounted protected SIP profiles did not pass readback.'
}
[ordered]@{voicePod=$VoicePodUID;core=$core;rollout=$RolloutScope;configUID=$map.metadata.uid;sha256=$plan.SHA256} | ConvertTo-Json -Compress
