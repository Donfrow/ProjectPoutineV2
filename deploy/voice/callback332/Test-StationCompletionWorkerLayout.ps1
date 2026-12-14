[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackStationCompletionWorkerLayout.ps1')
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$node = "$context-server-0"
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),
    '--context',$context,'-n',$namespace,'--request-timeout=40s')
$image = 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'
$run = [Guid]::NewGuid().ToString('N').Substring(0,10)
$name = "completion-layout-qa-$run"
$credential = "callback-station-delivery-$run"
$pinConfig = "callback-station-completion-pin-$run"
$endClaim = "callback-station-end-spool-$run"
$terminalClaim = "callback-station-terminal-spool-$run"
$labels = @{'app.kubernetes.io/name'=$name;'projectpoutine.version'='v2';'projectpoutine.completion-layout-qa'=$run}
$resources = 'deployment,statefulset,pod,pvc,service,configmap,secret,networkpolicy,serviceaccount,role,rolebinding'
$created = [Collections.Generic.List[object]]::new()
$pvNames = [Collections.Generic.HashSet[string]]::new()
$actors = [ordered]@{
    'station-physical-end' = @{uid=65543;plan='/station-physical-end-plan/input';tls='/station-physical-end-tls/input';
        pin='end-worker';spool='/station-physical-end-spool';native='/station-physical-end-native/input';paths=@(
            '/station-physical-end-plan','/station-physical-end-tls','/station-physical-end-spool','/station-physical-end-native')}
    'station-physical-terminal-pair' = @{uid=65544;plan='/station-physical-terminal-pair-plan/input';
        tls='/station-physical-terminal-pair-tls/input';pin='terminal-reporter';spool='/station-physical-terminal-pair-spool';paths=@(
            '/station-physical-terminal-pair-plan','/station-physical-terminal-pair-tls','/station-physical-terminal-pair-spool',
            '/station-physical-terminal-pair-source','/station-recipient-park-pins')}
    'station-physical-wrap' = @{uid=65548;plan='/station-wrap-plan';tls='/station-wrap-tls';pin='terminal-projector';
        paths=@('/station-wrap-plan','/station-wrap-tls')}
    'station-physical-pickup-project' = @{uid=65549;plan='/station-pickup-project-plan';tls='/station-pickup-project-tls';pin='delivery-project';
        paths=@('/station-pickup-project-plan','/station-pickup-project-tls')}
}
$publisher = 'station-completion-plan-publisher'

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Exact disposable completion layout command failed ($($args[0]))." }
}
function Json($Value) { ConvertTo-Json -InputObject $Value -Depth 50 -Compress }
function New-Resource([string] $Kind, [string] $Name, $Fields) {
    $apiVersion = if ($Kind -ceq 'NetworkPolicy') { 'networking.k8s.io/v1' } else { 'v1' }
    $body = @{apiVersion=$apiVersion;kind=$Kind;metadata=@{name=$Name;namespace=$namespace;labels=$labels}}
    foreach ($entry in $Fields.GetEnumerator()) { $body[$entry.Key] = $entry.Value }
    $uid = (Json $body) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch '^[a-f0-9-]{36}$') { throw "Disposable $Kind/$Name could not be created." }
    $item = @{kind=$Kind;name=$Name;uid=$uid}
    $created.Add($item)
    return $item
}
function Remove-Resource($Item) {
    $base = if ($Item.kind -ceq 'NetworkPolicy') {
        "/apis/networking.k8s.io/v1/namespaces/$namespace/networkpolicies"
    } else { "/api/v1/namespaces/$namespace/$($Item.kind.ToLowerInvariant())s" }
    (Json @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$Item.uid}}) |
        & $kubectl @scope delete --raw "$base/$($Item.name)" -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "UID-scoped cleanup failed for $($Item.kind)/$($Item.name)." }
    Kube wait --for=delete "$($Item.kind.ToLowerInvariant())/$($Item.name)" --timeout=40s | Out-Null
    $null = $created.Remove($Item)
}
function Inventory { @(Kube get $resources --no-headers -o 'custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid' | Sort-Object) -join "`n" }
function New-Hex {
    $value = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($value) } finally { $rng.Dispose() }
    return ([BitConverter]::ToString($value)).Replace('-','').ToLowerInvariant()
}
function Pin([string] $Base64PEM) {
    $pem = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($Base64PEM))
    $leaf = [regex]::Match($pem,'\A\s*-----BEGIN CERTIFICATE-----\s+([A-Za-z0-9+/=\s]+)-----END CERTIFICATE-----\s*\z')
    if (!$leaf.Success) { throw 'Expected one scoped public TLS leaf.' }
    $sha = [Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($sha.ComputeHash([Convert]::FromBase64String($leaf.Groups[1].Value)))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose() }
}
function PodShell([string] $Pod, [string] $Actor, [string] $Body) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Body.Replace([string][char]13,'')))
    try { Kube exec $Pod -c $Actor '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se" }
    catch { throw "Disposable completion probe failed in $Pod/$Actor. $($_.Exception.Message)" }
}
function Verify-VolumeIdentity([string] $Claim, [string] $Pod) {
    $pvc = Kube get pvc $Claim -o json | ConvertFrom-Json
    if ($pvc.status.phase -cne 'Bound' -or $pvc.spec.storageClassName -cne 'local-path' -or
        ($pvc.spec.accessModes -join '|') -cne 'ReadWriteOnce' -or !$pvc.spec.volumeName) {
        throw "The scoped RWO PVC $Claim did not bind."
    }
    $pv = Kube get pv $pvc.spec.volumeName -o json | ConvertFrom-Json
    $podUID = Kube get pod $Pod -o 'jsonpath={.metadata.uid}'
    if ($pv.spec.claimRef.uid -cne $pvc.metadata.uid -or $pv.spec.claimRef.namespace -cne $namespace -or
        $pv.spec.claimRef.name -cne $Claim -or $pv.spec.persistentVolumeReclaimPolicy -cne 'Delete' -or
        ($pv.spec.nodeAffinity.required.nodeSelectorTerms.matchExpressions.values -join '|') -cne $node -or !$podUID) {
        throw "The scoped $Claim volume is outside its original node and namespace."
    }
    $null = $pvNames.Add($pv.metadata.name)
    return "$($pvc.metadata.uid)|$($pv.metadata.uid)"
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get node $node -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 context and namespace.'
}
$target = Kube get deployment voice-switch -o json | ConvertFrom-Json
$livePods = @((Kube get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items |
    Where-Object { !$_.metadata.deletionTimestamp })
$stock = $target.spec.template
if ($target.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or $target.status.readyReplicas -ne 1 -or
    $target.status.observedGeneration -ne $target.metadata.generation -or $livePods.Count -ne 1 -or
    $livePods[0].spec.nodeName -cne $node -or $livePods[0].status.containerStatuses.Count -ne 6 -or
    @($livePods[0].status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $image }).Count) {
    throw 'Expected one exact live six-actor Voice template.'
}
$service = Kube get service voice-ingress -o json | ConvertFrom-Json
$publicBundle = @{
    ca=(Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}');
    leaf=(Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}')
}
$expectedAddress = "$($service.spec.clusterIP):9443"
$expectedPin = Pin $publicBundle.leaf
$endCredential = ($stock.spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_INGRESS').value
$serverPin = ($stock.spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_SERVER_SHA256').value
if ($endCredential -cne $expectedAddress -or $serverPin -cne $expectedPin -or
    $service.spec.selector.'app.kubernetes.io/name' -cne 'platform-tenant' -or
    $service.spec.selector.'projectpoutine.version' -cne 'v2' -or $service.spec.type -cne 'ClusterIP' -or
    $service.spec.ports.Count -ne 1 -or $service.spec.ports[0].port -ne 9443) {
    throw 'The exact local V2 Voice ingress did not match the checked template.'
}
$before = Inventory

try {
    $null = New-Resource 'NetworkPolicy' $name @{spec=@{podSelector=@{matchLabels=$labels};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    Push-Location -LiteralPath $root
    $goCache = $env:GOCACHE
    try {
        $env:GOCACHE = Join-Path $root '.cache/go-build'
        $bundle = (Json $publicBundle) | & go.exe run ./cmd/callbackstationpki delivery | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or $bundle.serverSha256 -cne $expectedPin) { throw 'Could not generate fresh qualification-only identities.' }
    } finally {
        $env:GOCACHE = $goCache
        Pop-Location
    }
    $identities = [ordered]@{
        'end-worker'=$bundle.groups.end.identities.worker
        'terminal-reporter'=$bundle.groups.terminal.identities.reporter
        'terminal-projector'=$bundle.groups.terminal.identities.projector
        'delivery-project'=$bundle.groups.delivery.identities.project
    }
    foreach ($leaf in $identities.GetEnumerator()) {
        if ((Pin $leaf.Value.tls.'tls.crt') -cne $leaf.Value.clientSha256) { throw 'Synthetic leaf fingerprint did not match its purpose input.' }
        $null = New-Resource 'Secret' "$credential-$($leaf.Key)" @{immutable=$true;data=$leaf.Value.tls}
    }
    if (@($identities.Values.clientSha256 | Select-Object -Unique).Count -ne $actors.Count) { throw 'Synthetic purpose leafs are not distinct.' }
    $null = New-Resource 'Secret' "$name-native" @{immutable=$true;stringData=@{'station-physical-end-key'=(New-Hex)}}
    $null = New-Resource 'Secret' "$name-esl" @{immutable=$true;stringData=@{password=(New-Hex)}}
    $null = New-Resource 'ConfigMap' $pinConfig @{immutable=$true;data=@{'public-key'=(New-Hex)}}
    foreach ($claim in @($endClaim,$terminalClaim)) {
        $null = New-Resource 'PersistentVolumeClaim' $claim @{spec=@{storageClassName='local-path';accessModes=@('ReadWriteOnce');
            resources=@{requests=@{storage='16Mi'}}}}
    }

    $overlay = New-CallbackStationCompletionWorkerTemplate -Template $stock -DeliveryCredentialScope $credential `
        -NativePinConfigMap $pinConfig -EndSpoolClaim $endClaim -TerminalSpoolClaim $terminalClaim
    $spec = $overlay.spec
    if ((Json @($spec.containers[0..5])) -cne (Json @($stock.spec.containers)) -or
        (Json $spec.initContainers[0]) -cne (Json $stock.spec.initContainers[0])) { throw 'The overlay changed a commissioned Voice actor.' }
    $spec.containers = @($spec.containers | Where-Object name -CIn (@($actors.Keys) + @($publisher)))
    $spec.initContainers = @($spec.initContainers | Where-Object name -CEQ 'station-completion-worker-init')
    $spec.volumes = @($spec.volumes | Where-Object name -CLike 'completion-*')
    ($spec.volumes | Where-Object name -CEQ 'completion-end-key-source').secret.secretName = "$name-native"
    ($spec.volumes | Where-Object name -CEQ 'completion-end-esl-source').secret.secretName = "$name-esl"
    $syntheticSecrets = @("$name-native","$name-esl") + @($identities.Keys | ForEach-Object { "$credential-$_" })
    if (@($spec.volumes | Where-Object {
            ($_.secret -and $_.secret.secretName -cnotin $syntheticSecrets) -or
            ($_.configMap -and $_.configMap.name -cne $pinConfig) -or
            ($_.persistentVolumeClaim -and $_.persistentVolumeClaim.claimName -cnotin @($endClaim,$terminalClaim))
        }).Count -or $spec.containers.Count -ne 5 -or $spec.initContainers.Count -ne 1) {
        throw 'The disposable Pod retained a live mount or an unexpected actor.'
    }
    $spec.restartPolicy = 'Never'
    $spec | Add-Member -NotePropertyName terminationGracePeriodSeconds -NotePropertyValue 3 -Force
    $spec | Add-Member -NotePropertyName nodeSelector -NotePropertyValue @{'kubernetes.io/hostname'=$node} -Force
    $spec | Add-Member -NotePropertyName activeDeadlineSeconds -NotePropertyValue 145 -Force
    $probe = New-Resource Pod "$name-a" @{spec=$spec}
    Kube wait --for=condition=Ready "pod/$($probe.name)" --timeout=65s | Out-Null
    $ready = Kube get pod $probe.name -o json | ConvertFrom-Json
    if ($ready.metadata.uid -cne $probe.uid -or $ready.status.initContainerStatuses[0].state.terminated.exitCode -ne 0 -or
        @($ready.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $image }).Count) {
        throw 'The isolated actors did not run on the exact Voice image and UID.'
    }
    $endVolume = Verify-VolumeIdentity $endClaim $probe.name
    $terminalVolume = Verify-VolumeIdentity $terminalClaim $probe.name
    if ($endVolume -ceq $terminalVolume) { throw 'The two disposable workers share one spool volume.' }

    $common = @'
set -eu
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test ! -e /voice-runtime && test ! -e /station-executor && test ! -e /sources
test "$(awk '/^CapEff:/ {print $2}' /proc/1/status)" = 0000000000000000
mount_mode() {
    awk -v path="$1" -v mode="$2" '$5==path && $6~("^" mode "(,|$)") {found=1} END {exit !found}' /proc/self/mountinfo
}
private_dir() { test "$(stat -c '%u:%g:%a' "$1")" = 65532:65532:2750; }
private_file() { test ! -L "$1" && test "$(stat -c '%u:%g:%a:%h' "$1")" = 65532:65532:440:1; }
'@
    $paths = @($actors.Values | ForEach-Object { $_.paths } | Select-Object -Unique)
    $publisherPaths = @($spec.containers[-1].volumeMounts.mountPath)
    foreach ($actor in $actors.GetEnumerator()) {
        $worker = $actor.Value
        $body = @"
test "`$(id -u):`$(id -g)" = $($worker.uid):65532
private_dir '$($worker.plan)'
private_dir '$($worker.tls)'
test -z "`$(ls -A '$($worker.plan)')"
for key in ca.crt tls.crt tls.key; do private_file '$($worker.tls)'/"`$key"; done
digest=`$(sed '1d;`$d' '$($worker.tls)/tls.crt' | base64 -d | sha256sum | cut -d ' ' -f 1)
test "`$digest" = $($identities[$worker.pin].clientSha256)
"@
        foreach ($path in $paths) {
            if ($path -ceq $worker.spool) {
                $body += "`nmount_mode '$path' rw`ntest `"`$(stat -c '%u:%g' '$path')`" = 0:65532 && test -g '$path'"
            } elseif ($path -cin $worker.paths) { $body += "`nmount_mode '$path' ro" }
            else { $body += "`ntest ! -e '$path'" }
        }
        if ($worker.native) {
            $body += "`nprivate_dir '$($worker.native)'`nprivate_file '$($worker.native)/end-key'`nprivate_file '$($worker.native)/esl-password'"
        }
        if ($actor.Key -ceq 'station-physical-terminal-pair') {
            $body += "`ntest ! -e /station-physical-terminal-pair-source/input`nprivate_file /station-recipient-park-pins/input/public-key"
        }
        PodShell $probe.name $actor.Key ($common + "`n" + $body)
    }
    $publisherBody = 'test "$(id -u):$(id -g)" = 65532:65532'
    foreach ($path in $publisherPaths) {
        $publisherBody += "`nmount_mode '$path' rw`nprivate_dir '$path'`ntest -z `"`$(ls -A '$path')`""
    }
    foreach ($path in ($paths | Where-Object { $_ -cnotlike '*-plan' })) { $publisherBody += "`ntest ! -e '$path'" }
    PodShell $probe.name $publisher ($common + "`n" + $publisherBody)

    $voicewatch = '/opt/freeswitch/bin/voicewatch'
    PodShell $probe.name 'station-physical-end' @"
set -eu
rc=0
timeout 1 $voicewatch station-dispatch-physical-end >/dev/null 2>&1 || rc=`$?
test "`$rc" = 124
test -z "`$(ls -A /station-physical-end-spool)"
"@
    PodShell $probe.name 'station-physical-terminal-pair' @"
set -eu
if result=`$($voicewatch station-witness-terminal-pair-submit 2>&1); then exit 1; fi
printf '%s\n' "`$result" | grep -Fq 'scope is invalid'
test -z "`$(ls -A /station-physical-terminal-pair-spool)"
"@
    PodShell $probe.name 'station-physical-wrap' @"
set -eu
if result=`$($voicewatch station-project-physical-wrap 2>&1); then exit 1; fi
printf '%s\n' "`$result" | grep -Fq 'Wrap-up projection failed'
"@
    $pickupState = PodShell $probe.name 'station-physical-pickup-project' @"
set -eu
if result=`$($voicewatch station-project-physical-pickup 2>&1); then exit 1; fi
case "`$result" in
    *'pickup projection failed'*) echo 'packaged Pickup command refused absent scope' ;;
    'voicewatch accepts '*) echo 'Pickup command packaging remains pending on this Voice pin' ;;
    *) exit 1 ;;
esac
"@
    $probeNetwork = "if timeout 3 /bin/bash -c 'exec 3<>/dev/tcp/`$1/9443' sh $($service.spec.clusterIP) >/dev/null 2>&1; then echo allowed; else echo blocked; fi"
    if ((PodShell $livePods[0].metadata.name 'voice-observer' $probeNetwork) -cne 'allowed' -or
        (PodShell $probe.name 'station-physical-terminal-pair' $probeNetwork) -cne 'blocked') {
        throw 'The isolated completion Pod did not deny egress to the reachable Voice ingress.'
    }

    $markers = @{}
    foreach ($actor in ($actors.GetEnumerator() | Where-Object { $_.Value.spool })) {
        $path = "$($actor.Value.spool)/.layout-test-marker"
        $markers[$actor.Key] = New-Hex
        PodShell $probe.name $actor.Key "set -eu`numask 077`nprintf %s $($markers[$actor.Key]) > '$path'`nsync '$path'"
    }
    Remove-Resource $probe
    $replacement = New-Resource Pod "$name-b" @{spec=$spec}
    Kube wait --for=condition=Ready "pod/$($replacement.name)" --timeout=65s | Out-Null
    if ($replacement.uid -ceq $probe.uid -or (Verify-VolumeIdentity $endClaim $replacement.name) -cne $endVolume -or
        (Verify-VolumeIdentity $terminalClaim $replacement.name) -cne $terminalVolume) { throw 'PVC/PV identity changed on Pod replacement.' }
    foreach ($actor in $markers.GetEnumerator()) {
        $worker = $actors[$actor.Key]
        $path = "$($worker.spool)/.layout-test-marker"
        $actual = PodShell $replacement.name $actor.Key "set -eu`ntest `"`$(cat '$path')`" = '$($actor.Value)'`nstat -c '%u:%g:%a:%h' '$path'"
        if ($actual -cne "$($worker.uid):65532:600:1") { throw "The replacement changed the original $($actor.Key) spool mode: $actual." }
    }
    Write-Output 'The exact completion overlay passed actor boundaries, purpose leaves, absent-scope refusal, egress denial and both original PVC/PV remounts.'
    Write-Output $pickupState
} finally {
    foreach ($claim in @($created | Where-Object kind -CEQ 'PersistentVolumeClaim')) {
        $pvc = Kube get pvc $claim.name -o json | ConvertFrom-Json
        if ($pvc.metadata.uid -cne $claim.uid) { throw 'Disposable completion PVC identity changed before cleanup.' }
        if ($pvc.spec.volumeName) { $null = $pvNames.Add($pvc.spec.volumeName) }
    }
    for ($index = $created.Count - 1; $index -ge 0; $index--) { Remove-Resource $created[$index] }
    foreach ($pv in $pvNames) { Kube wait --for=delete "pv/$pv" --timeout=55s | Out-Null }
    if ((Inventory) -cne $before) { throw 'Protected V2 identities changed or qualification resources remain.' }
    Write-Output 'Protected V2 identities matched and all disposable completion layout resources were removed.'
}
