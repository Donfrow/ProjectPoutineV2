[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
foreach ($layout in @('PreBridge','Completion','Middle')) { . (Join-Path $root "deploy/local/CallbackStation${layout}WorkerLayout.ps1") }
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$node = "$context-server-0"
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),
    '--context',$context,'-n',$namespace,'--request-timeout=40s')
$image = 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'
$run = [Guid]::NewGuid().ToString('N').Substring(0,10)
$name = "middle-layout-qa-$run"
$credential = "callback-station-delivery-$run"
$pickupConfig = "callback-station-pickup-sources-$run"
$signer = "callback-station-connected-signer-$run"
$bridgeClaim = "callback-station-bridge-spool-$run"
$connectedClaim = "callback-station-connected-spool-$run"
$publisher = 'station-completion-plan-publisher'
$labels = @{'app.kubernetes.io/name'=$name;'projectpoutine.version'='v2';'projectpoutine.middle-layout-qa'=$run}
$inventoryTypes = 'deployment,statefulset,pod,pvc,service,configmap,secret,networkpolicy,serviceaccount,role,rolebinding'
$created = [Collections.Generic.List[object]]::new()
$pvNames = [Collections.Generic.HashSet[string]]::new()
$readers = [ordered]@{
    'station-physical-bridge' = @{uid=65541;purpose='delivery-bridge';lane='bridge';tls='/station-physical-bridge-tls/input';
        spool='/station-physical-bridge-spool';allow='/station-physical-bridge-grant-audit|/station-physical-bridge-native|/station-physical-bridge-plan|/station-physical-bridge-handoff'}
    'station-physical-pickup-native' = @{uid=65542;purpose='delivery-native';lane='native';tls='/station-physical-pickup-native-tls/input';
        allow='/station-physical-bridge-grant-audit|/station-physical-pickup-native-handoff'}
    'station-browser-adapter' = @{uid=65534;purpose='delivery-station';lane='station';tls='/station-physical-pickup-media-tls/input';
        allow='/station-physical-pickup-audit'}
    'station-recipient-reader' = @{uid=65534;purpose='delivery-recipient';lane='recipient';tls='/station-physical-pickup-media-tls/input';
        allow='/station-physical-pickup-audit'}
    'station-physical-connected' = @{uid=65545;purpose='connected-broker';lane='connected';tls='/station-physical-connected-tls/input';
        spool='/station-physical-connected-spool';allow='/station-physical-connected-plan|/station-physical-connected-native|/station-physical-connected-attestation'}
}

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Exact disposable middle-layout Kubernetes command failed ($($args[0]))." }
}
function Json($Value) { ConvertTo-Json -InputObject $Value -Depth 50 -Compress }
function Inventory { @(Kube get $inventoryTypes --no-headers -o 'custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid' | Sort-Object) -join "`n" }
function New-Resource([string] $Kind,[string] $Name,$Fields) {
    $apiVersion = if ($Kind -ceq 'NetworkPolicy') { 'networking.k8s.io/v1' } else { 'v1' }
    $body = @{apiVersion=$apiVersion;kind=$Kind;metadata=@{name=$Name;namespace=$namespace;labels=$labels}}
    foreach ($entry in $Fields.GetEnumerator()) { $body[$entry.Key] = $entry.Value }
    $uid = (Json $body) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch '^[a-f0-9-]{36}$') { throw "Could not create disposable $Kind/$Name." }
    $item = @{kind=$Kind;name=$Name;uid=$uid}
    $created.Add($item)
    return $item
}
function Remove-Resource($Item) {
    $api = if ($Item.kind -ceq 'NetworkPolicy') { '/apis/networking.k8s.io/v1' } else { '/api/v1' }
    $plural = if ($Item.kind -ceq 'NetworkPolicy') { 'networkpolicies' } else { $Item.kind.ToLowerInvariant() + 's' }
    (Json @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$Item.uid}}) |
        & $kubectl @scope delete --raw "$api/namespaces/$namespace/$plural/$($Item.name)" -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "Could not remove disposable $($Item.kind)/$($Item.name) by UID." }
    Kube wait --for=delete "$($Item.kind.ToLowerInvariant())/$($Item.name)" --timeout=40s | Out-Null
    $null = $created.Remove($Item)
}
function New-Hex {
    $value = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($value) } finally { $rng.Dispose() }
    return ([BitConverter]::ToString($value)).Replace('-','').ToLowerInvariant()
}
function Script-InPod([string] $Pod,[string] $Actor,[string] $Body) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Body.Replace([string][char]13,'')))
    try { Kube exec $Pod -c $Actor '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se" }
    catch { throw "Middle-layout probe failed in $Pod/$Actor. $($_.Exception.Message)" }
}
function Assert-Ready($Probe) {
    Kube wait --for=condition=Ready "pod/$($Probe.name)" --timeout=65s | Out-Null
    $ready = Kube get pod $Probe.name -o json | ConvertFrom-Json
    if ($ready.metadata.uid -cne $Probe.uid -or $ready.status.initContainerStatuses[0].state.terminated.exitCode -ne 0 -or
        @($ready.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $image }).Count) {
        throw 'The isolated middle layout did not start on the exact Voice pin.'
    }
}
function Volume-Identity([string] $Claim) {
    $pvc = Kube get pvc $Claim -o json | ConvertFrom-Json
    if ($pvc.status.phase -cne 'Bound' -or $pvc.spec.storageClassName -cne 'local-path' -or
        ($pvc.spec.accessModes -join '|') -cne 'ReadWriteOnce' -or !$pvc.spec.volumeName) { throw 'A writer claim failed to bind as RWO.' }
    $volume = Kube get pv $pvc.spec.volumeName -o json | ConvertFrom-Json
    if ($volume.spec.claimRef.uid -cne $pvc.metadata.uid -or $volume.spec.claimRef.name -cne $Claim -or
        $volume.spec.claimRef.namespace -cne $namespace -or $volume.spec.persistentVolumeReclaimPolicy -cne 'Delete' -or
        ($volume.spec.nodeAffinity.required.nodeSelectorTerms.matchExpressions.values -join '|') -cne $node) {
        throw 'A replay volume is outside its exact claim or local V2 node.'
    }
    $null = $pvNames.Add($volume.metadata.name)
    return "$($pvc.metadata.uid)|$($volume.metadata.uid)"
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get node $node -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') { throw 'Expected the dedicated local V2 stack.' }
$target = Kube get deployment voice-switch -o json | ConvertFrom-Json
$live = @((Kube get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items |
    Where-Object { !$_.metadata.deletionTimestamp })
if ($target.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or $target.status.readyReplicas -ne 1 -or
    $target.status.observedGeneration -ne $target.metadata.generation -or $live.Count -ne 1 -or
    $live[0].spec.nodeName -cne $node -or $live[0].status.containerStatuses.Count -ne 6 -or
    @($live[0].status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $image }).Count) { throw 'Expected the checked current six-worker Voice Pod.' }
$service = Kube get service voice-ingress -o json | ConvertFrom-Json
if ($service.spec.type -cne 'ClusterIP' -or $service.spec.ports.Count -ne 1 -or $service.spec.ports[0].port -ne 9443 -or
    $service.spec.selector.'app.kubernetes.io/name' -cne 'platform-tenant' -or
    ($target.spec.template.spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_INGRESS').value -cne "$($service.spec.clusterIP):9443") {
    throw 'The exact local worker ingress changed.'
}
$publicBundle = @{
    ca=(Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}');
    leaf=(Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}')
}

$pre = New-CallbackStationPreBridgeWorkerTemplate -Template $target.spec.template -DeliveryCredentialScope $credential -Qualification
$completion = New-CallbackStationCompletionWorkerTemplate -Template $target.spec.template -DeliveryCredentialScope $credential `
    -NativePinConfigMap "callback-station-completion-pin-$run" -EndSpoolClaim "callback-station-end-spool-$run" `
    -TerminalSpoolClaim "callback-station-terminal-spool-$run"
$pre.spec.containers += @($completion.spec.containers | Select-Object -Skip 6)
$pre.spec.initContainers += @($completion.spec.initContainers | Select-Object -Skip 1)
$pre.spec.volumes += @($completion.spec.volumes | Where-Object name -CLike 'completion-*')
$pre.spec.securityContext | Add-Member -NotePropertyName fsGroupChangePolicy -NotePropertyValue 'OnRootMismatch' -Force
$writer = $pre.spec.containers | Where-Object name -CEQ 'station-terminal-writer'
$writer.volumeMounts += @(
    @{name='completion-terminal-source';mountPath='/station-physical-terminal-pair-source'},
    @{name='completion-terminal-audit';mountPath='/station-physical-terminal-pair-audit';readOnly=$true}
)
$composed = Add-CallbackStationMiddleWorkerLayout -Template $pre -DeliveryCredentialScope $credential -PickupSourceConfigMap $pickupConfig `
    -ConnectedSignerSecret $signer -BridgeSpoolClaim $bridgeClaim -ConnectedSpoolClaim $connectedClaim
if ((Json $composed.spec.containers[0..2]) -cne (Json $pre.spec.containers[0..2]) -or
    (Json $composed.spec.initContainers[0..3]) -cne (Json $pre.spec.initContainers[0..3]) -or
    !(($composed.spec.containers.name -join '|').EndsWith('|station-physical-bridge|station-physical-pickup-native|station-physical-connected'))) {
    throw 'The middle overlay changed stock processes, existing initializers, or its actor order.'
}
$before = Inventory

try {
    $null = New-Resource NetworkPolicy $name @{spec=@{podSelector=@{matchLabels=$labels};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $cache = $env:GOCACHE
    Push-Location -LiteralPath $root
    try {
        $env:GOCACHE = Join-Path $root '.cache/go-build'
        $bundle = (Json $publicBundle) | & go.exe run ./cmd/callbackstationpki delivery | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or
            $bundle.serverSha256 -cne ($target.spec.template.spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_SERVER_SHA256').value) {
            throw 'Could not generate isolated purpose identities pinned to the public receiver.'
        }
    } finally {
        $env:GOCACHE = $cache
        Pop-Location
    }
    $identities = [ordered]@{
        'delivery-bridge'=$bundle.groups.delivery.identities.bridge
        'delivery-native'=$bundle.groups.delivery.identities.native
        'delivery-station'=$bundle.groups.delivery.identities.station
        'delivery-recipient'=$bundle.groups.delivery.identities.recipient
        'connected-broker'=$bundle.groups.connected.identities.broker
    }
    if (@($identities.Values.clientSha256 | Select-Object -Unique).Count -ne $readers.Count) { throw 'Expected separate purpose leafs.' }
    foreach ($leaf in $identities.GetEnumerator()) { $null = New-Resource Secret "$credential-$($leaf.Key)" @{immutable=$true;data=$leaf.Value.tls} }
    $null = New-Resource Secret "$name-native" @{immutable=$true;stringData=@{
        'station-bridge-key'=(New-Hex);'station-connected-media-key'=(New-Hex)}}
    $null = New-Resource Secret "$name-esl" @{immutable=$true;stringData=@{password=(New-Hex)}}
    $null = New-Resource Secret $signer @{immutable=$true;stringData=@{seed=(New-Hex)}}
    $sources = @{}
    foreach ($lane in @('native','station','recipient')) { $sources[$lane] = [Guid]::NewGuid().ToString() }
    $null = New-Resource ConfigMap $pickupConfig @{immutable=$true;data=$sources}
    foreach ($claim in @($bridgeClaim,$connectedClaim)) {
        $null = New-Resource PersistentVolumeClaim $claim @{spec=@{storageClassName='local-path';accessModes=@('ReadWriteOnce');resources=@{requests=@{storage='16Mi'}}}}
    }
    $spec = $composed.spec
    $keep = @($readers.Keys) + @('station-relay','station-park-proof-reporter',$publisher)
    $spec.containers = @($spec.containers | Where-Object name -CIn $keep)
    foreach ($actor in $spec.containers) { $actor.volumeMounts = @($actor.volumeMounts | Where-Object name -CLike 'middle-*') }
    $spec.initContainers = @($spec.initContainers | Where-Object name -CEQ 'station-middle-worker-init')
    $spec.volumes = @($spec.volumes | Where-Object name -CLike 'middle-*')
    ($spec.volumes | Where-Object name -CEQ 'middle-native-source').secret.secretName = "$name-native"
    ($spec.volumes | Where-Object name -CEQ 'middle-esl-source').secret.secretName = "$name-esl"
    $allowed = @("$name-native","$name-esl",$signer) + @($identities.Keys | ForEach-Object { "$credential-$_" })
    if ($spec.containers.Count -ne $keep.Count -or $spec.initContainers.Count -ne 1 -or @($spec.volumes | Where-Object {
        ($_.secret -and $_.secret.secretName -cnotin $allowed) -or ($_.configMap -and $_.configMap.name -cne $pickupConfig) -or
        ($_.persistentVolumeClaim -and $_.persistentVolumeClaim.claimName -cnotin @($bridgeClaim,$connectedClaim))
    }).Count) { throw 'The scratch Pod retained an unrelated live mount.' }
    $spec.restartPolicy = 'Never'
    $spec | Add-Member -NotePropertyName nodeSelector -NotePropertyValue @{'kubernetes.io/hostname'=$node} -Force
    $spec | Add-Member -NotePropertyName terminationGracePeriodSeconds -NotePropertyValue 3 -Force
    $spec | Add-Member -NotePropertyName activeDeadlineSeconds -NotePropertyValue 170 -Force
    $probe = New-Resource Pod "$name-a" @{spec=$spec}
    Assert-Ready $probe
    $bridgeVolume = Volume-Identity $bridgeClaim
    $connectedVolume = Volume-Identity $connectedClaim
    if ($bridgeVolume -ceq $connectedVolume) { throw 'The two replay workers share a volume.' }

    $common = @'
set -eu
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test ! -e /voice-runtime && test ! -e /station-executor && test ! -e /sources
test "$(awk '/^CapEff:/ {print $2}' /proc/1/status)" = 0000000000000000
mode() { awk -v path="$1" -v wanted="$2" '$5==path && $6~("^" wanted "(,|$)") {found=1} END {exit !found}' /proc/self/mountinfo; }
dir() { test "$(stat -c '%u:%g:%a' "$1")" = "65532:65532:$2"; }
file() { test ! -L "$1" && test "$(stat -c '%u:%g:%a:%h' "$1")" = 65532:65532:440:1; }
'@
    $paths = @('/station-physical-bridge-plan','/station-physical-bridge-native','/station-physical-bridge-handoff',
        '/station-physical-bridge-grant-audit','/station-physical-pickup-audit','/station-physical-pickup-native-handoff',
        '/station-physical-connected-plan','/station-physical-connected-native','/station-physical-connected-attestation',
        '/station-physical-bridge-spool','/station-physical-connected-spool')
    $tlsPaths = @($readers.Values | ForEach-Object { $_.tls -replace '/input$','' } | Select-Object -Unique)
    foreach ($actor in $readers.GetEnumerator()) {
        $worker = $actor.Value
        $tlsRoot = $worker.tls -replace '/input$',''
        $body = @"
test "`$(id -u)" = $($worker.uid)
mode '$tlsRoot' ro
dir '$($worker.tls)' 2750
for key in ca.crt tls.crt tls.key; do file '$($worker.tls)'/"`$key"; done
fingerprint=`$(sed '1d;`$d' '$($worker.tls)/tls.crt' | base64 -d | sha256sum | cut -d ' ' -f 1)
test "`$fingerprint" = $($identities[$worker.purpose].clientSha256)
"@
        foreach ($path in ($tlsPaths | Where-Object { $_ -cne $tlsRoot })) { $body += "`ntest ! -e '$path'" }
        if ($worker.lane -cin @('native','station','recipient')) {
            $sourceFile = "$($worker.tls)/source-id"
            $body += "`nmode '$sourceFile' ro`nfile '$sourceFile'`ntest `"`$(cat '$sourceFile')`" = '$($sources[$worker.lane])'"
        }
        foreach ($path in $paths) {
            if ($path -ceq $worker.spool) {
                $body += "`nmode '$path' rw`ntest `"`$(stat -c '%u:%g' '$path')`" = 0:65532 && test -g '$path'"
            } elseif ($path -cin ($worker.allow -split '\|')) {
                $expectedMode = if ($worker.lane -ceq 'bridge' -and $path -ceq '/station-physical-bridge-grant-audit') { 'rw' } else { 'ro' }
                $body += "`nmode '$path' $expectedMode"
            } else { $body += "`ntest ! -e '$path'" }
        }
        Script-InPod $probe.name $actor.Key ($common + "`n" + $body)
    }
    Script-InPod $probe.name 'station-park-proof-reporter' ($common + "`n" + @'
mode /station-physical-bridge-plan ro
mode /station-physical-bridge-handoff rw
test ! -e /station-physical-bridge-handoff/control
test ! -e /station-physical-bridge-tls && test ! -e /station-physical-bridge-spool
'@)
    Script-InPod $probe.name 'station-relay' ($common + "`n" + @'
mode /station-physical-bridge-grant-audit ro
mode /station-physical-pickup-native-handoff rw
dir /station-physical-pickup-native-handoff/control 2750
test ! -e /station-physical-bridge-grant-audit/input/grant.json
test ! -e /station-physical-pickup-native-tls && test ! -e /station-physical-bridge-native
'@)
    $publisherBody = @'
for path in /station-physical-bridge-plan/input /station-physical-connected-plan/input /station-physical-pickup-audit/input; do
    mode "$path" rw
    dir "$path" 2750
    test -z "$(ls -A "$path")"
done
'@
    foreach ($path in ($tlsPaths + @('/station-physical-bridge-native','/station-physical-connected-native',
        '/station-physical-connected-attestation','/station-physical-bridge-spool','/station-physical-connected-spool',
        '/station-physical-bridge-grant-audit','/station-physical-pickup-native-handoff'))) { $publisherBody += "`ntest ! -e '$path'" }
    foreach ($lane in @('native','station','recipient')) {
        $path = "/station-pickup-source-ids/$lane"
        $publisherBody += "`nmode '$path' ro`nfile '$path'`ntest `"`$(cat '$path')`" = '$($sources[$lane])'"
    }
    Script-InPod $probe.name $publisher ($common + "`n" + $publisherBody)

    Script-InPod $probe.name 'station-physical-bridge' @'
set -eu
if reply=$(/opt/freeswitch/bin/voicewatch station-physical-bridge-grant 2>&1); then exit 1; fi
printf '%s\n' "$reply" | grep -Fq 'broker provision is invalid'
test -z "$(ls -A /station-physical-bridge-spool)"
test ! -e /station-physical-bridge-grant-audit/input/grant.json
'@
    Script-InPod $probe.name 'station-physical-pickup-native' @'
set -eu
rc=0
reply=$(timeout 1 /opt/freeswitch/bin/voicewatch station-witness-physical-pickup-native 2>&1) || rc=$?
test "$rc" = 124
printf '%s\n' "$reply" | grep -Fq 'STATION_PHYSICAL_PICKUP_NATIVE_REPORTER_READY '
'@
    Script-InPod $probe.name 'station-physical-connected' @'
set -eu
rc=0
reply=$(timeout 1 /opt/freeswitch/bin/voicewatch station-physical-connected 2>&1) || rc=$?
test "$rc" = 124
printf '%s\n' "$reply" | grep -Fxq 'STATION_PHYSICAL_CONNECTED_WAITING'
test "$(ls -A /station-physical-connected-spool/store)" = .writer.lock
'@
    $network = "if timeout 3 /bin/bash -c 'exec 3<>/dev/tcp/`$1/9443' sh $($service.spec.clusterIP) >/dev/null 2>&1; then echo allowed; else echo blocked; fi"
    if ((Script-InPod $live[0].metadata.name 'voice-observer' $network) -cne 'allowed' -or
        (Script-InPod $probe.name 'station-physical-bridge' $network) -cne 'blocked') { throw 'The reachable receiver escaped the disposable deny-all policy.' }

    $markers = @{}
    foreach ($actor in ($readers.GetEnumerator() | Where-Object { $_.Value.spool })) {
        $path = "$($actor.Value.spool)/.middle-layout-marker"
        $markers[$actor.Key] = New-Hex
        Script-InPod $probe.name $actor.Key "set -eu`numask 077`nprintf %s $($markers[$actor.Key]) > '$path'`nchmod 0400 '$path'`nsync '$path'"
    }
    Remove-Resource $probe
    # One isolated variant attempts the well-formed but wrong purpose leaf after remount.
    ($spec.volumes | Where-Object name -CEQ 'middle-native-tls-source').secret.secretName = "$credential-delivery-station"
    $replacement = New-Resource Pod "$name-b" @{spec=$spec}
    Assert-Ready $replacement
    if ($replacement.uid -ceq $probe.uid -or (Volume-Identity $bridgeClaim) -cne $bridgeVolume -or
        (Volume-Identity $connectedClaim) -cne $connectedVolume) { throw 'A replay PVC/PV identity changed across replacement.' }
    foreach ($actor in $markers.GetEnumerator()) {
        $worker = $readers[$actor.Key]
        $path = "$($worker.spool)/.middle-layout-marker"
        $actual = Script-InPod $replacement.name $actor.Key "set -eu`ntest `"`$(cat '$path')`" = '$($actor.Value)'`nstat -c '%u:%g:%a:%h' '$path'"
        if ($actual -cne "$($worker.uid):65532:400:1") { throw "Replacement changed the $($actor.Key) replay marker mode: $actual." }
    }
    Script-InPod $replacement.name 'station-physical-pickup-native' @'
set -eu
if reply=$(/opt/freeswitch/bin/voicewatch station-witness-physical-pickup-native 2>&1); then exit 1; fi
printf '%s\n' "$reply" | grep -Fq 'TLS identity has the wrong purpose'
'@
    Remove-Resource $replacement
    $badSources = $sources.Clone()
    $badSources.recipient = $badSources.native
    $null = New-Resource ConfigMap "$name-bad-source" @{immutable=$true;data=$badSources}
    ($spec.volumes | Where-Object name -CEQ 'middle-pickup-source-config').configMap.name = "$name-bad-source"
    ($spec.volumes | Where-Object name -CEQ 'middle-native-tls-source').secret.secretName = "$credential-delivery-native"
    $rejected = New-Resource Pod "$name-c" @{spec=$spec}
    Kube wait '--for=jsonpath={.status.phase}=Failed' "pod/$($rejected.name)" --timeout=45s | Out-Null
    $failed = Kube get pod $rejected.name -o json | ConvertFrom-Json
    if ($failed.metadata.uid -cne $rejected.uid -or $failed.status.initContainerStatuses[0].state.terminated.exitCode -ne 1 -or
        @($failed.status.containerStatuses | Where-Object { $_.ready -or $_.state.running }).Count) {
        throw 'Duplicate Pickup source IDs did not fail before any worker started.'
    }
    Write-Output 'Bridge, native and media Pickup, and Connected standby boundaries passed on the exact Voice pin. The wrong Pickup leaf was denied.'
    Write-Output 'Duplicate Pickup source IDs were denied before any worker started.'
    Write-Output 'Bridge and Connected preserved independent replay PVCs, marker bytes and writer-only modes across replacement.'
} finally {
    foreach ($claim in @($created | Where-Object kind -CEQ 'PersistentVolumeClaim')) {
        $pvc = Kube get pvc $claim.name -o json | ConvertFrom-Json
        if ($pvc.metadata.uid -cne $claim.uid) { throw 'Disposable middle worker PVC identity changed before cleanup.' }
        if ($pvc.spec.volumeName) { $null = $pvNames.Add($pvc.spec.volumeName) }
    }
    for ($index = $created.Count - 1; $index -ge 0; $index--) { Remove-Resource $created[$index] }
    foreach ($pv in $pvNames) { Kube wait --for=delete "pv/$pv" --timeout=55s | Out-Null }
    $after = Inventory
    if ($after -cne $before) {
        $changes = Compare-Object ($before -split "`n") ($after -split "`n") | ForEach-Object { "$($_.SideIndicator) $($_.InputObject)" }
        throw "Protected V2 identities changed or disposable middle layout resources remain. $($changes -join ' | ')"
    }
    Write-Output 'Protected V2 identities matched and all disposable middle layout resources were removed.'
}
