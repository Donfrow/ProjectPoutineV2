[CmdletBinding()]
param([switch] $Apply)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Get-Callback333NoAnswerInstalledCohortSQL.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
. (Join-Path $PSScriptRoot 'Switch-CallbackStationPhysicalWorkerTenant.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$pins = ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json')) | ConvertFrom-Json).installedNoAnswer333
$previous = Get-Callback333PlatformPreflightIdentity '333dec1605'
$evidence = Join-Path $root '.cache/ppv2-333-installed-candidate/platform-fifth-chrome.json'
$sql = Get-Callback333NoAnswerInstalledCohortSQL -EvidencePath $evidence
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev',
    '-n','projectpoutine-v2','--request-timeout=15s')

function Read-Kube {
    $result = & kubectl.exe @kube @args
    if ($LASTEXITCODE) { throw 'Could not read the exact cold 06 workload.' }
    return $result
}

function Read-ColdWorkload([string] $Name,[string] $DeploymentUID,[string] $PodUID,[string] $ReplicaSetUID,[string] $TemplateSHA,[string] $Image,[string] $FeaturePattern) {
    $deployment = Read-Kube get deployment $Name -o json | ConvertFrom-Json
    $pods = @((Read-Kube get pods -l "app.kubernetes.io/name=$Name" -o json | ConvertFrom-Json).items |
        Where-Object { !$_.metadata.deletionTimestamp })
    $pod = $pods[0]
    $owner = @($pod.metadata.ownerReferences | Where-Object { $_.kind -ceq 'ReplicaSet' -and $_.controller })
    $observedSHA = if ($Name -ceq 'platform-tenant') { Get-CallbackStationStandbyTemplateSHA $deployment.spec.template }
        else { Get-CallbackStationPhysicalRekeySHA256 $deployment.spec.template }
    if ($deployment.metadata.uid -cne $DeploymentUID -or $deployment.metadata.deletionTimestamp -or $deployment.spec.replicas -ne 1 -or
        $deployment.status.readyReplicas -ne 1 -or $deployment.status.observedGeneration -ne $deployment.metadata.generation -or
        $observedSHA -cne $TemplateSHA -or
        $pods.Count -ne 1 -or $pod.metadata.uid -cne $PodUID -or $owner.Count -ne 1 -or $owner[0].uid -cne $ReplicaSetUID -or
        $pod.spec.nodeName -cne 'k3d-projectpoutine-v2-dev-server-0' -or
        @($pod.status.containerStatuses).Count -ne @($pod.spec.containers).Count -or
        @($pod.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $Image }).Count -or
        @($deployment.spec.template.spec.containers.env + $pod.spec.containers.env | Where-Object name -CMatch $FeaturePattern).Count) {
        throw 'The pinned 05 standby or cold 06 Voice workload changed.'
    }
    $rs = Read-Kube get replicaset $owner[0].name -o json | ConvertFrom-Json
    if ($rs.metadata.uid -cne $ReplicaSetUID -or $rs.metadata.deletionTimestamp -or
        @($rs.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $DeploymentUID }).Count -ne 1) {
        throw 'A pinned cold-workload ReplicaSet has a different owner.'
    }
    return [pscustomobject]@{ pod=$pod; generation=$deployment.metadata.generation }
}

function Read-ColdBoundary {
    if ((Read-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Read-Kube get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
        throw 'Expected the dedicated local V2 namespace and endpoint.'
    }
    $db = Read-Kube get pod postgres-0 -o json | ConvertFrom-Json
    if ($db.metadata.uid -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or $db.metadata.uid -cne $pins.postgresPod -or
        $db.metadata.deletionTimestamp -or !$db.status.containerStatuses[0].ready -or
        $db.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37') {
        throw 'Expected the original PostgreSQL Pod and image.'
    }
    $platform = Read-ColdWorkload 'platform-tenant' '53183434-8527-418d-b7d5-0410d96e5c8b' $previous.standbyPlatformPod `
        $previous.standbyPlatformReplicaSet $previous.standbyPlatformTemplateSHA256 $previous.platform '^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER)'
    $voice = Read-ColdWorkload 'voice-switch' '4a0a8333-d8c8-4ca5-8475-36fb6679e559' $pins.preparedVoicePod `
        $pins.preparedReplicaSet $pins.preparedTemplateSHA256 $previous.voice '^V2_CALLBACK_STATION_(PREFLIGHT_FAULT|PHYSICAL_RINGING|NO_ANSWER)'
    $native = @('exec',$voice.pod.metadata.name,'-c','voice-switch','--')
    $map = "voice-station-sip-$($previous.rollout)"
    if (@($voice.pod.spec.containers).Count -ne 24 -or
        ($voice.pod.spec.volumes | Where-Object name -CEQ 'callback-station-native').secret.secretName -cne $pins.nativeSecret -or
        (Read-Kube get secret $pins.nativeSecret -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.deletionTimestamp}') -cne "$($pins.nativeSecretUID)|true|" -or
        ($voice.pod.spec.volumes | Where-Object name -CEQ 'config').configMap.name -cne $map -or
        (Read-Kube get configmap $map -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.deletionTimestamp}') -cne "$($previous.restoredSipUID)|true|" -or
        (Read-Kube @native /bin/cat /voice-runtime/station-qa-runtime) -cne $pins.runtime -or
        (Read-Kube @native /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $pins.preparedCore -or
        (Read-Kube @native /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -cnotcontains '0 total.') {
        throw 'The cold 06 native generation, idle core, or restored guarded SIP map changed.'
    }
    $route = Read-Kube get configmap voice-route-config -o json | ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $route '10.43.44.85' ''
    return "$($db.metadata.uid)|$($platform.generation)|$($voice.generation)|$($platform.pod.metadata.uid)|$($voice.pod.metadata.uid)|$($route.metadata.resourceVersion)"
}

$before = Read-ColdBoundary
$preview = if ($Apply) { 'false' } else { 'true' }
$finish = $sql | & kubectl.exe @kube exec -i postgres-0 '--' /bin/sh -ec 'tr -d ''\015'' | psql "$@"' sh `
    -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -v "preview=$preview"
if ($LASTEXITCODE -or (!$Apply -and $finish -cne 'ready') -or ($Apply -and $finish -cnotin @('staged','replayed'))) {
    throw 'The exact cold 06 catalog and its immutable receipt could not be verified.'
}
if ((Read-ColdBoundary) -cne $before) { throw 'A pinned workload changed during the cold 06 catalog operation.' }
if ($Apply) { Write-Output "Cold 06 no-answer ownership catalog $finish." }
else { Write-Output 'Exact 06 cold no-answer ownership catalog preview passed.' }
