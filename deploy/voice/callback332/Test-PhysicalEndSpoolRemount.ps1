[CmdletBinding()]
param([switch] $TerminalReporter)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$node = "$context-server-0"
$scope = @('--kubeconfig',(Join-Path $runtime 'kubeconfig.yaml'),'--context',$context,'--request-timeout=60s')
$nonce = [Guid]::NewGuid().ToString('N').Substring(0,12)
$prefix = if ($TerminalReporter) { 'voice-terminal-spool' } else { 'voice-end-spool' }
$namespace = "$prefix-$nonce"
$installed = 'projectpoutine-v2'
$claim = if ($TerminalReporter) { 'physical-terminal-pair-spool' } else { 'physical-end-spool' }
$labelName = if ($TerminalReporter) { 'projectpoutine.qa/terminal-spool' } else { 'projectpoutine.qa/end-spool' }
$reporterUID = if ($TerminalReporter) { 65544 } else { 65543 }
$spoolMount = "/station-$claim"
$image = 'docker.io/projectpoutine-v2/voice@sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'
$build = Join-Path $runtime "$prefix-$nonce"
$namespaceUID = ''
$claimUID = ''
$volumeName = ''
$volumeUID = ''
$pods = [Collections.Generic.Dictionary[string,string]]::new()

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Scoped physical End PVC qualification command failed ($($args[0]))." }
}

function New-DisposableResource($Document) {
    $raw = $Document | ConvertTo-Json -Depth 22 -Compress | & $kubectl @scope create -f - -o json
    if ($LASTEXITCODE -ne 0) { throw "Could not create disposable $($Document.kind)." }
    $value = ($raw -join "`n") | ConvertFrom-Json
    if ($value.metadata.name -cne $Document.metadata.name -or $value.metadata.namespace -cne $Document.metadata.namespace -or
        $value.metadata.uid -cnotmatch '^[a-f0-9-]{36}$' -or $value.metadata.labels.$labelName -cne $nonce) {
        throw "Unexpected identity for disposable $($Document.kind)."
    }
    return $value
}

function Remove-DisposableResource([string] $Kind, [string] $Name, [string] $UID) {
    if ($Kind -cnotin @('namespaces','persistentvolumeclaims','pods') -or $UID -cnotmatch '^[a-f0-9-]{36}$' -or
        $namespace -cnotmatch '^voice-(end|terminal)-spool-[a-f0-9]{12}$') { throw 'Invalid UID-scoped cleanup target.' }
    if ($Kind -ceq 'namespaces' -and $Name -cne $namespace) { throw 'Refusing cleanup outside the exact disposable namespace.' }
    $path = if ($Kind -ceq 'namespaces') { "/api/v1/namespaces/$Name" } else { "/api/v1/namespaces/$namespace/$Kind/$Name" }
    $options = @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$UID}} | ConvertTo-Json -Compress
    $options | & $kubectl @scope delete --raw $path -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "Could not delete exact disposable $Kind/$Name UID." }
    Kube -n $namespace wait --for=delete "$Kind/$Name" --timeout=60s | Out-Null
}

function Get-InstalledIdentity {
    $items = (Kube -n $installed get 'deployment,statefulset,pod,pvc,service,configmap,secret,networkpolicy' -o json | ConvertFrom-Json).items
    return (($items | ForEach-Object { "$($_.kind)/$($_.metadata.name)/$($_.metadata.uid)" } | Sort-Object) -join '|')
}

function Confirm-DisposableVolume {
    $pvc = (Kube -n $namespace get pvc $claim -o json) | ConvertFrom-Json
    if ($pvc.metadata.uid -cne $claimUID -or $pvc.status.phase -cne 'Bound' -or $pvc.spec.storageClassName -cne 'local-path' -or
        $pvc.spec.volumeMode -cne 'Filesystem' -or ($pvc.spec.accessModes -join ',') -cne 'ReadWriteOnce' -or !$pvc.spec.volumeName) {
        throw 'The real local-path claim did not bind to its expected PVC identity.'
    }
    $pv = (Kube get pv $pvc.spec.volumeName -o json) | ConvertFrom-Json
    if ($pv.metadata.uid -cnotmatch '^[a-f0-9-]{36}$' -or $pv.spec.claimRef.uid -cne $claimUID -or
        $pv.spec.claimRef.namespace -cne $namespace -or $pv.spec.claimRef.name -cne $claim -or $pv.status.phase -cne 'Bound' -or
        $pv.spec.storageClassName -cne 'local-path' -or $pv.spec.persistentVolumeReclaimPolicy -cne 'Delete' -or
        $pv.metadata.annotations.'pv.kubernetes.io/provisioned-by' -cne 'rancher.io/local-path' -or
        !$pv.spec.local.path -or $pv.spec.local.path -cnotlike "*pvc-${claimUID}_${namespace}_${claim}") {
        throw 'The dynamically provisioned local PV or exact claim reference changed.'
    }
    if ($volumeUID -and ($pv.metadata.name -cne $volumeName -or $pv.metadata.uid -cne $volumeUID)) {
        throw 'The replacement worker received a different backing PV.'
    }
    return $pv.metadata
}

function Start-DisposableWorker([ValidateSet('before','after')][string] $Phase) {
    $document = @{apiVersion='v1';kind='Pod';metadata=@{name="spool-$Phase";namespace=$namespace;
        labels=@{$labelName=$nonce}};spec=@{
        nodeSelector=@{'kubernetes.io/hostname'=$node};automountServiceAccountToken=$false;enableServiceLinks=$false;
        restartPolicy='Never';activeDeadlineSeconds=100;terminationGracePeriodSeconds=0;
        securityContext=@{runAsNonRoot=$true;runAsUser=$reporterUID;runAsGroup=65532;fsGroup=65532;fsGroupChangePolicy='OnRootMismatch';
            seccompProfile=@{type='RuntimeDefault'}};
        volumes=@(@{name='spool';persistentVolumeClaim=@{claimName=$claim}},@{name='test';emptyDir=@{medium='Memory';sizeLimit='24Mi'}});
        containers=@(@{name='worker';image=$image;imagePullPolicy='Never';command=@('/bin/sleep','100');
            securityContext=@{allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}};
            resources=@{requests=@{cpu='25m';memory='16Mi'};limits=@{cpu='350m';memory='96Mi'}};
            volumeMounts=@(@{name='spool';mountPath=$spoolMount},@{name='test';mountPath='/qa-test'})})}}
    $created = New-DisposableResource $document
    $name = $created.metadata.name
    $pods.Add($name,$created.metadata.uid)
    Kube -n $namespace wait --for=condition=Ready "pod/$name" --timeout=55s | Out-Null
    $actual = (Kube -n $namespace get pod $name -o json) | ConvertFrom-Json
    $container = $actual.spec.containers[0]
    $security = $actual.spec.securityContext
    if ($actual.metadata.uid -cne $created.metadata.uid -or $actual.spec.nodeName -cne $node -or $actual.spec.hostNetwork -or
        $actual.spec.automountServiceAccountToken -ne $false -or $actual.spec.enableServiceLinks -ne $false -or
        $actual.spec.initContainers -or $actual.spec.ephemeralContainers -or @($actual.spec.containers).Count -ne 1 -or
        @($actual.spec.volumes).Count -ne 2 -or @($container.volumeMounts).Count -ne 2 -or
        $container.env -or $container.envFrom -or $container.ports -or $container.securityContext.privileged -or
        $security.runAsUser -ne $reporterUID -or $security.runAsGroup -ne 65532 -or $security.fsGroup -ne 65532 -or
        $security.fsGroupChangePolicy -cne 'OnRootMismatch' -or $container.image -cne $image -or
        $actual.status.containerStatuses[0].imageID -cne $image -or $actual.status.containerStatuses[0].restartCount -ne 0 -or
        $container.securityContext.allowPrivilegeEscalation -ne $false -or !$container.securityContext.readOnlyRootFilesystem -or
        ($container.securityContext.capabilities.drop -join ',') -cne 'ALL' -or $container.securityContext.capabilities.add -or
        ($actual.spec.volumes | Where-Object name -CEQ 'spool').persistentVolumeClaim.claimName -cne $claim -or
        ($container.volumeMounts | Where-Object name -CEQ 'spool').mountPath -cne $spoolMount) {
        throw 'The disposable worker differs from the approved isolated mount, image or identity.'
    }
    Enable-DisposableTest $name
    return $created.metadata
}

function Enable-DisposableTest([string] $Name) {
    Push-Location $build
    try { Kube -n $namespace cp voicewatch-test "${Name}:/qa-test/voicewatch-test" -c worker | Out-Null }
    finally { Pop-Location }
    Kube -n $namespace exec $Name -c worker '--' chmod 0550 /qa-test/voicewatch-test | Out-Null
}

function Start-DisposableNetworkPeer {
    $command = @'
set -eu
while ! test -x /qa-test/voicewatch-test; do sleep 0.2; done
test "$(sha256sum /qa-test/voicewatch-test | cut -d ' ' -f 1)" = __TEST_SHA__
export V2_TERMINAL_REPORTER_PVC_QA_CASE=peer
exec /qa-test/voicewatch-test -test.run '^TestPhysicalTerminalReporterPVCNetworkPeer$' -test.v -test.timeout 180s
'@
    $created = New-DisposableResource @{apiVersion='v1';kind='Pod';metadata=@{name='network-peer';namespace=$namespace;
        labels=@{$labelName=$nonce}};spec=@{
        nodeSelector=@{'kubernetes.io/hostname'=$node};automountServiceAccountToken=$false;enableServiceLinks=$false;
        restartPolicy='Never';activeDeadlineSeconds=190;terminationGracePeriodSeconds=0;
        securityContext=@{runAsNonRoot=$true;runAsUser=$reporterUID;runAsGroup=65532;fsGroup=65532;
            seccompProfile=@{type='RuntimeDefault'}};
        volumes=@(@{name='test';emptyDir=@{medium='Memory';sizeLimit='24Mi'}});
        containers=@(@{name='worker';image=$image;imagePullPolicy='Never';
            command=@('/bin/sh','-ec',$command.Replace('__TEST_SHA__',$testSHA).Replace("`r",''));
            securityContext=@{allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}};
            resources=@{requests=@{cpu='10m';memory='16Mi'};limits=@{cpu='100m';memory='64Mi'}};
            volumeMounts=@(@{name='test';mountPath='/qa-test'})})}}
    $name = $created.metadata.name
    $pods.Add($name,$created.metadata.uid)
    Kube -n $namespace wait --for=condition=Ready "pod/$name" --timeout=55s | Out-Null
    $peer = (Kube -n $namespace get pod $name -o json | ConvertFrom-Json)
    if ($peer.metadata.uid -cne $created.metadata.uid -or $peer.spec.nodeName -cne $node -or
        $peer.spec.hostNetwork -or $peer.spec.automountServiceAccountToken -ne $false -or $peer.spec.enableServiceLinks -ne $false -or
        @($peer.spec.volumes).Count -ne 1 -or $peer.spec.volumes[0].name -cne 'test' -or $peer.spec.volumes[0].emptyDir.medium -cne 'Memory' -or
        $peer.status.containerStatuses[0].imageID -cne $image -or $peer.status.podIP -cnotmatch '^\d{1,3}(?:\.\d{1,3}){3}$') {
        throw 'The disposable network peer differs from its expected isolated identity.'
    }
    Enable-DisposableTest $name
    for ($i = 0; $i -lt 20; $i++) {
        if (@(Kube -n $namespace logs $name -c worker) -ccontains 'STATION_TERMINAL_REPORTER_PVC_PEER_READY') {
            return $peer
        }
        Start-Sleep -Milliseconds 200
    }
    throw 'The disposable network peer did not start its synthetic listener.'
}

function Set-DisposableDenyPolicy($Labels) {
    $policy = New-DisposableResource @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny';namespace=$namespace;labels=$Labels};
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    if ($policy.spec.podSelector.matchLabels -or $policy.spec.podSelector.matchExpressions -or $policy.spec.ingress -or $policy.spec.egress -or
        (($policy.spec.policyTypes | Sort-Object) -join ',') -cne 'Egress,Ingress') {
        throw 'Disposable namespace is not denied both ingress and egress.'
    }
}

function Invoke-DisposableWorker([string] $Name,[string] $Phase) {
    $script = @'
set -eu
test "$(id -u):$(id -g)" = __UID__:65532
test "$(stat -c '%u:%g' __SPOOL_MOUNT__)" = 0:65532
test "$(sha256sum /qa-test/voicewatch-test | cut -d ' ' -f 1)" = __TEST_SHA__
for path in /station-physical-end-tls /station-physical-end-native /station-physical-end-plan /voice-runtime /var/run/secrets/kubernetes.io/serviceaccount/token; do
    test ! -e "$path"
done
test -r /proc/net/tcp
for sockets in /proc/net/tcp /proc/net/tcp6; do
    test -r "$sockets" || continue
    if awk '$2 ~ /:(1F55|24E3)$/ && $4 == "0A" {found=1} END {exit !found}' "$sockets"; then exit 1; fi
done
__WORKER_ENV__=__PHASE__
export __WORKER_ENV__
__NETWORK_PROBE__
exec /qa-test/voicewatch-test -test.run '^__TEST_NAME__$' -test.v -test.timeout 15s
'@
    $workerEnv = if ($TerminalReporter) { 'V2_TERMINAL_REPORTER_PVC_QA_CASE' } else { 'V2_PHYSICAL_END_PVC_QA_CASE' }
    $workerTest = if ($TerminalReporter) { 'TestPhysicalTerminalReporterSpoolPVCRemount' } else { 'TestPhysicalEndSpoolPVCRemount' }
    $networkProbe = if ($TerminalReporter) { "export V2_TERMINAL_REPORTER_PVC_DENY_TARGET='$networkTarget'" } else { '' }
    $payload = $script.Replace('__TEST_SHA__',$testSHA).Replace('__PHASE__',$Phase).Replace('__UID__',"$reporterUID").
        Replace('__SPOOL_MOUNT__',$spoolMount).Replace('__WORKER_ENV__',$workerEnv).Replace('__TEST_NAME__',$workerTest).
        Replace('__NETWORK_PROBE__',$networkProbe)
    $ErrorActionPreference = 'Continue'
    $output = @($payload | & $kubectl @scope -n $namespace exec -i $Name -c worker '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se" 2>&1 |
        ForEach-Object { $_.ToString() })
    if ($LASTEXITCODE -ne 0 -or $output -cnotcontains 'PASS') {
        throw "Disposable worker $Phase failed the real spool test.`n$($output -join "`n")"
    }
    return $output
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $installed -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get node $node -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 context and node.'
}
if ((Kube get storageclass local-path -o 'jsonpath={.provisioner}|{.volumeBindingMode}|{.reclaimPolicy}') -cne
    'rancher.io/local-path|WaitForFirstConsumer|Delete') { throw 'Expected the original dynamic local-path storage class.' }
$installedBaseline = Get-InstalledIdentity
$networkTarget = ''

try {
    [void](New-Item -Path $build -ItemType Directory -ErrorAction Stop)
    $go = (Get-Command go.exe).Source
    $settings = @{GOOS='linux';GOARCH='amd64';CGO_ENABLED='0';GOPROXY='off';
        GOCACHE=(Join-Path $runtime 'go-cache');GOMODCACHE=(Join-Path $runtime 'go-module-cache')}
    $previous = @{}
    foreach ($key in $settings.Keys) {
        $previous[$key] = [Environment]::GetEnvironmentVariable($key)
        [Environment]::SetEnvironmentVariable($key,$settings[$key])
    }
    Push-Location $root
    try {
        & $go test -c -trimpath -o (Join-Path $build 'voicewatch-test') ./cmd/voicewatch
        if ($LASTEXITCODE -ne 0) { throw 'Could not build the disposable Linux voicewatch test.' }
    } finally {
        Pop-Location
        foreach ($key in $previous.Keys) { [Environment]::SetEnvironmentVariable($key,$previous[$key]) }
    }
    $testSHA = (Get-FileHash -LiteralPath (Join-Path $build 'voicewatch-test') -Algorithm SHA256).Hash.ToLowerInvariant()
    $labels = @{$labelName=$nonce}
    $created = New-DisposableResource @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=$labels}}
    $namespaceUID = $created.metadata.uid
    if ($TerminalReporter) {
        $peer = Start-DisposableNetworkPeer
        $networkTarget = "$($peer.status.podIP):31944"
    } else { Set-DisposableDenyPolicy $labels }
    $pvc = New-DisposableResource @{apiVersion='v1';kind='PersistentVolumeClaim';metadata=@{name=$claim;namespace=$namespace;labels=$labels};
        spec=@{accessModes=@('ReadWriteOnce');volumeMode='Filesystem';storageClassName='local-path';resources=@{requests=@{storage='32Mi'}}}}
    $claimUID = $pvc.metadata.uid
    $before = Start-DisposableWorker before
    $pv = Confirm-DisposableVolume
    $volumeUID = $pv.uid
    $volumeName = $pv.name
    Write-Output "Pinned voice image $image and test binary SHA-256 $testSHA. PVC $claimUID PV $volumeUID first Pod $($before.uid)."
    if ($TerminalReporter) {
        $positive = @(Invoke-DisposableWorker $before.name positive)
        if ($positive -cnotcontains 'STATION_TERMINAL_REPORTER_PVC_PEER_REACHABLE') {
            throw 'The disposable reporter did not reach the live peer before network isolation.'
        }
        $positive | Write-Output
        Set-DisposableDenyPolicy $labels
    }
    $first = @(Invoke-DisposableWorker $before.name before)
    $first | Write-Output
    $markerPattern = if ($TerminalReporter) {
        '^STATION_TERMINAL_REPORTER_PVC_MARKERS (?:[a-f0-9]{64}:\d+:\d+:\d+ ){3}[a-f0-9]{64}$'
    } else { '^STATION_PHYSICAL_END_PVC_MARKERS [a-f0-9]{64} [a-f0-9]{64}$' }
    $lockMarker = if ($TerminalReporter) { 'STATION_TERMINAL_REPORTER_PVC_LOCK_REFUSED' } else { 'STATION_PHYSICAL_END_PVC_LOCK_REFUSED' }
    $markers = @($first -cmatch $markerPattern)
    if ($markers.Count -ne 1 -or $first -cnotcontains $lockMarker) { throw 'First worker lacked exact lock and marker evidence.' }

    Remove-DisposableResource pods $before.name $before.uid
    [void]$pods.Remove($before.name)
    $remaining = @((Kube -n $namespace get pods -o json | ConvertFrom-Json).items)
    if ((!$TerminalReporter -and $remaining.Count -ne 0) -or
        ($TerminalReporter -and ($remaining.Count -ne 1 -or $remaining[0].metadata.uid -cne $peer.metadata.uid))) {
        throw 'A spool worker still exists before replacement.'
    }
    $after = Start-DisposableWorker after
    if ($after.uid -ceq $before.uid) { throw 'Replacement worker did not have a new Pod UID.' }
    $null = Confirm-DisposableVolume
    $second = @(Invoke-DisposableWorker $after.name after)
    $second | Write-Output
    $readback = @($second -cmatch $markerPattern)
    if ($readback.Count -ne 1 -or $readback[0] -cne $markers[0]) { throw 'The new Pod observed different durable marker bytes.' }
    if ($TerminalReporter) {
        $pairPattern = '^STATION_TERMINAL_REPORTER_PVC_PAIR (?:[a-f0-9-]{36} ){3}[a-f0-9]{64}$'
        $originalPair = @($first -cmatch $pairPattern)
        $replayedPair = @($second -cmatch $pairPattern)
        if ($originalPair.Count -ne 1 -or $replayedPair.Count -ne 1 -or $originalPair[0] -cne $replayedPair[0]) {
            throw 'The terminal reporter did not replay both legs of the original pair.'
        }
        foreach ($marker in @('STATION_TERMINAL_REPORTER_PVC_EGRESS_DENIED','STATION_TERMINAL_REPORTER_PVC_RECAPTURE_REFUSED')) {
            if ($first -cnotcontains $marker -or $second -cnotcontains $marker) { throw "A reporter Pod lacked $marker." }
        }
        $livePeer = (Kube -n $namespace get pod $peer.metadata.name -o json | ConvertFrom-Json)
        if ($livePeer.metadata.uid -cne $peer.metadata.uid -or $livePeer.status.podIP -cne $peer.status.podIP -or
            !$livePeer.status.containerStatuses[0].state.running -or $livePeer.status.containerStatuses[0].restartCount -ne 0) {
            throw 'The positively verified network peer did not stay alive during isolation.'
        }
        Write-Output "Replacement reporter Pod $($after.uid) reopened PVC $claimUID and PV $volumeUID. Both legs and the exact spool bytes, inodes and modification times matched."
    } else {
        Write-Output "Replacement Pod $($after.uid) reopened PVC $claimUID and PV $volumeUID. Both marker digests matched. A new attempt retained its own fence."
    }
} finally {
    foreach ($name in @($pods.Keys)) {
        Remove-DisposableResource pods $name $pods[$name]
        [void]$pods.Remove($name)
    }
    if ($claimUID) {
        if ($volumeUID) { $null = Confirm-DisposableVolume }
        Remove-DisposableResource persistentvolumeclaims $claim $claimUID
    }
    if ($namespaceUID) { Remove-DisposableResource namespaces $namespace $namespaceUID }
    if ($volumeUID) { Kube wait --for=delete "pv/$volumeName" --timeout=60s | Out-Null }
    if (Test-Path -LiteralPath (Join-Path $build 'voicewatch-test')) { Remove-Item -LiteralPath (Join-Path $build 'voicewatch-test') }
    if ((Test-Path -LiteralPath $build) -and @(Get-ChildItem -LiteralPath $build -Force).Count -eq 0) { Remove-Item -LiteralPath $build }
    if ((Get-InstalledIdentity) -cne $installedBaseline) { throw 'Protected installed V2 resource identities changed during the disposable test.' }
    if ($volumeUID) { Write-Output 'Removed disposable Pods, namespace and PVC by UID, and verified the backing PV was reclaimed.' }
    elseif ($namespaceUID) { Write-Output 'Removed the exact disposable namespace and any verified fixture objects.' }
}
