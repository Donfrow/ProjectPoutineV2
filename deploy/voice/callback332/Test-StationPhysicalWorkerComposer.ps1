[CmdletBinding()]
param([switch] $CompositionCandidate)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackStationPhysicalWorkerLayout.ps1')
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=30s')
$run = [Guid]::NewGuid().ToString('N').Substring(0,10)
$name = "station-physical-qa-$run"
$delivery = "callback-station-delivery-$run"
$pin = "callback-station-completion-pin-$run"
$pickupSourceConfig = "callback-station-pickup-sources-$run"
$connectedSigner = "callback-station-connected-signer-$run"
$labels = @{'app.kubernetes.io/name'=$name;'projectpoutine.version'='v2';'projectpoutine.qualification'='station-physical-composer'}
$objects = [Collections.Generic.List[object]]::new()

function Json($Value) { ConvertTo-Json -InputObject $Value -Depth 60 -Compress }
function Copy-Layout($Value) { Json $Value | ConvertFrom-Json }
function New-TestKey { [Guid]::NewGuid().ToString('N') + [Guid]::NewGuid().ToString('N') }

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact physical composer V2 qualification command failed.' }
}

function New-ScratchObject([string] $Kind,[string] $Resource,$Fields) {
    $version = if ($Kind -ceq 'NetworkPolicy') { 'networking.k8s.io/v1' } else { 'v1' }
    $object = @{apiVersion=$version;kind=$Kind;metadata=@{namespace=$namespace;name=$Resource;labels=$labels}}
    foreach ($key in $Fields.Keys) { $object[$key] = $Fields[$key] }
    $uid = (Json $object) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch '^[a-f0-9-]{36}$') { throw "Could not create disposable $Kind." }
    $objects.Add(@{kind=$Kind;name=$Resource;uid=$uid})
}

function Remove-ScratchObjects {
    $failed = @()
    for ($i=$objects.Count-1; $i -ge 0; $i--) {
        $item = $objects[$i]
        $base = switch ($item.kind) {
            'Pod' { "/api/v1/namespaces/$namespace/pods" }
            'Secret' { "/api/v1/namespaces/$namespace/secrets" }
            'ConfigMap' { "/api/v1/namespaces/$namespace/configmaps" }
            'NetworkPolicy' { "/apis/networking.k8s.io/v1/namespaces/$namespace/networkpolicies" }
        }
        @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$item.uid}} | ConvertTo-Json -Compress |
            & $kubectl @scope delete --raw "$base/$($item.name)" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { $failed += "$($item.kind)/$($item.name)"; continue }
        if ($item.kind -ceq 'Pod') {
            & $kubectl @scope wait --for=delete "pod/$($item.name)" --timeout=15s | Out-Null
            if ($LASTEXITCODE -ne 0) { $failed += "Pod/$($item.name)" }
        }
    }
    if ($failed.Count) { throw ('Disposable UID cleanup failed for ' + ($failed -join ', ')) }
}

function Assert-Rejected([string] $Expected,[scriptblock] $Case) {
    try { $null = & $Case }
    catch {
        if ($_.Exception.Message -ceq $Expected) { return }
        throw
    }
    throw "The composer accepted invalid input expected to fail with '$Expected'"
}

function Invoke-ScratchProbe([string] $Actor,[string] $Script) {
    $common = @'
set -eu
test ! -e /sources && test ! -e /setup
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
mount_mode() {
    awk -v path="$1" -v mode="$2" '$5==path && $6~("^" mode "(,|$)") {found=1} END{exit !found}' /proc/self/mountinfo
}
source_root=/station-physical-terminal-pair-source
audit_root=/station-physical-terminal-pair-audit
'@
    $probe = ($common + "`n" + $Script).Replace([string][char]13,'')
    $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($probe))
    Kube exec $name -c $Actor '--' /bin/sh -ec "printf %s $payload | base64 -d | /bin/sh -se" | Out-Null
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 qualification context.'
}
$before = Kube get deployment voice-switch -o json | ConvertFrom-Json
$podBefore = @((Kube get pods -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items)
if ($before.status.readyReplicas -ne 1 -or $before.status.observedGeneration -ne $before.metadata.generation -or
    $podBefore.Count -ne 1 -or $podBefore[0].metadata.deletionTimestamp) { throw 'Expected one Ready installed standby for readback.' }
$template = $before.spec.template
$expectedImage = $template.spec.containers[0].image
if ($CompositionCandidate) {
    if ($expectedImage -cne 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec' -or
        $podBefore[0].status.containerStatuses.Count -ne 6 -or
        @($podBefore[0].status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $expectedImage }).Count) {
        throw 'Expected the current six-worker standby before qualifying the composition candidate.'
    }
    $expectedImage = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481'
    $template = Copy-Layout $template
    foreach ($actor in (@($template.spec.containers) + @($template.spec.initContainers))) { $actor.image = $expectedImage }
}
$parameters = @{
    Template=$template;DeliveryCredentialScope=$delivery;NativePinConfigMap=$pin
    CustodyClaim="callback-station-custody-$run";RecipientEvidenceClaim="callback-station-recipient-evidence-$run"
    ParkProofClaim="callback-station-park-proof-$run";EndSpoolClaim="callback-station-end-spool-$run"
    TerminalSpoolClaim="callback-station-terminal-spool-$run"
}
$baseJson = Json $template
$standalone = New-CallbackStationPhysicalWorkerTemplate @parameters
$middle = @{
    PickupSourceConfigMap=$pickupSourceConfig;ConnectedSignerSecret=$connectedSigner
    BridgeSpoolClaim="callback-station-bridge-spool-$run";ConnectedSpoolClaim="callback-station-connected-spool-$run"
}
$candidate = New-CallbackStationPhysicalWorkerTemplate @parameters @middle
$expectedClaims = @($parameters.CustodyClaim,$parameters.RecipientEvidenceClaim,$parameters.ParkProofClaim,$parameters.EndSpoolClaim,
    $parameters.TerminalSpoolClaim,$middle.BridgeSpoolClaim,$middle.ConnectedSpoolClaim)
$observedClaims = @($candidate.spec.volumes | Where-Object persistentVolumeClaim | ForEach-Object { $_.persistentVolumeClaim.claimName })
if ((Json $template) -cne $baseJson -or (Json (New-CallbackStationPhysicalWorkerTemplate @parameters @middle)) -cne (Json $candidate) -or
    (Json (New-CallbackStationPhysicalWorkerTemplate @parameters)) -cne (Json $standalone) -or
    ($candidate.spec.containers.name -join '|') -cne (($standalone.spec.containers.name -join '|') +
        '|station-physical-bridge|station-physical-pickup-native|station-physical-connected') -or
    ($candidate.spec.initContainers.name -join '|') -cne (($standalone.spec.initContainers.name -join '|') + '|station-middle-worker-init') -or
    @($observedClaims | Where-Object { $_ -cin $expectedClaims }).Count -ne 7) {
    throw 'The composer changed its input, emitted an unstable topology or lost its seven purpose claims.'
}
$pre = New-CallbackStationPreBridgeWorkerTemplate -Template $template -DeliveryCredentialScope $delivery `
    -CustodyClaim $parameters.CustodyClaim -RecipientEvidenceClaim $parameters.RecipientEvidenceClaim -ParkProofClaim $parameters.ParkProofClaim
$completion = New-CallbackStationCompletionWorkerTemplate -Template $template -DeliveryCredentialScope $delivery `
    -NativePinConfigMap $pin -EndSpoolClaim $parameters.EndSpoolClaim -TerminalSpoolClaim $parameters.TerminalSpoolClaim

$drift = Copy-Layout $pre
$relay = @($drift.spec.containers | Where-Object name -CEQ 'station-relay')[0]
($relay.volumeMounts | Where-Object mountPath -CEQ '/station-park').readOnly = $true
Assert-Rejected 'A baseline worker received an unapproved pre-bridge mount.' { Join-CallbackStationPhysicalWorkerOverlays $template $drift $completion }
$drift = Copy-Layout $completion
$drift.spec.terminationGracePeriodSeconds++
Assert-Rejected 'An overlay changed installed metadata, security settings or the existing initializer.' {
    Join-CallbackStationPhysicalWorkerOverlays $template $pre $drift
}
$drift = Copy-Layout $completion
$drift.spec.volumes += $drift.spec.volumes[-1]
Assert-Rejected 'The physical worker topology contains a colliding or invalid volume name.' {
    Join-CallbackStationPhysicalWorkerOverlays $template $pre $drift
}
$drift = Copy-Layout $completion
($drift.spec.volumes | Where-Object name -CEQ 'completion-terminal-spool').persistentVolumeClaim.claimName = $parameters.ParkProofClaim
Assert-Rejected 'Physical worker journals must have distinct exact claim names.' {
    Join-CallbackStationPhysicalWorkerOverlays $template $pre $drift
}
$drift = Copy-Layout $completion
($drift.spec.containers | Where-Object name -CEQ 'station-physical-terminal-pair').volumeMounts |
    Where-Object name -CEQ 'completion-terminal-source' | ForEach-Object { $_.readOnly = $false }
Assert-Rejected 'An actor has unauthorized access to a V6 custody exchange volume.' {
    Join-CallbackStationPhysicalWorkerOverlays $template $pre $drift
}
$drift = Copy-Layout $completion
($drift.spec.containers | Where-Object name -CEQ 'station-completion-plan-publisher').volumeMounts +=
    [pscustomobject]@{name='completion-report-tls';mountPath='/unauthorized-tls';readOnly=$true}
Assert-Rejected 'A physical plan publisher escaped its plan-only boundary.' {
    Join-CallbackStationPhysicalWorkerOverlays $template $pre $drift
}
$drift = Copy-Layout $pre
($drift.spec.containers | Where-Object name -CEQ 'station-terminal-inspect').volumeMounts +=
    [pscustomobject]@{name='prebridge-native-source';mountPath='/unauthorized-native';readOnly=$true}
Assert-Rejected 'An overlay projected a private source outside its restricted initializer.' {
    Join-CallbackStationPhysicalWorkerOverlays $template $drift $completion
}
$drift = Copy-Layout $candidate.spec
($drift.containers | Where-Object name -CEQ 'station-completion-plan-publisher').volumeMounts |
    Where-Object name -CEQ 'middle-native-source-id' | ForEach-Object { $_.readOnly = $false }
Assert-Rejected 'A middle plan or source-ID publication mount changed.' { Assert-CallbackStationPhysicalWorkerStorage $drift -IncludeMiddle }
$drift = Copy-Layout $candidate.spec
($drift.containers | Where-Object name -CEQ 'station-physical-bridge').volumeMounts +=
    [pscustomobject]@{name='middle-signer-source';mountPath='/unauthorized-signer';readOnly=$true}
Assert-Rejected 'An overlay projected a private source outside its restricted initializer.' {
    Assert-CallbackStationPhysicalWorkerStorage $drift -IncludeMiddle
}
Write-Output 'PASS deterministic physical composition and rejection of overlay drift, claim collisions and unauthorized mounts.'

$pinInput = @{
    ca=(Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}')
    leaf=(Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}')
}
Push-Location -LiteralPath $root
$goCache = $env:GOCACHE
try {
    $env:GOCACHE = Join-Path $root '.cache/go-build'
    $workers = (Json $pinInput) | & go.exe run ./cmd/callbackstationpki workers | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0) { throw 'The disposable baseline worker credentials failed.' }
    $physical = (Json $pinInput) | & go.exe run ./cmd/callbackstationpki delivery | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or $physical.serverSha256 -cne $workers.serverSha256) { throw 'The disposable physical worker credentials failed.' }
} finally {
    $env:GOCACHE = $goCache
    Pop-Location
}

try {
    New-ScratchObject 'NetworkPolicy' $name @{spec=@{podSelector=@{matchLabels=$labels};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $credentials = [ordered]@{
        "$delivery-recipient-checkpoint"=$physical.groups.recipient.identities.checkpoint.tls
        "$delivery-recipient-eligibility"=$physical.groups.recipient.identities.eligibility.tls
        "$delivery-recipient-custodywitness"=$physical.groups.recipient.identities.custodyWitness.tls
        "$delivery-recipient-physicaltransfer"=$physical.groups.recipient.identities.physicalTransfer.tls
        "$delivery-park-proof"=$physical.groups.park.identities.proof.tls
        "$delivery-end-worker"=$physical.groups.end.identities.worker.tls
        "$delivery-terminal-reporter"=$physical.groups.terminal.identities.reporter.tls
        "$delivery-terminal-projector"=$physical.groups.terminal.identities.projector.tls
        "$delivery-delivery-project"=$physical.groups.delivery.identities.project.tls
        "$delivery-delivery-bridge"=$physical.groups.delivery.identities.bridge.tls
        "$delivery-delivery-native"=$physical.groups.delivery.identities.native.tls
        "$delivery-delivery-station"=$physical.groups.delivery.identities.station.tls
        "$delivery-delivery-recipient"=$physical.groups.delivery.identities.recipient.tls
        "$delivery-connected-broker"=$physical.groups.connected.identities.broker.tls
        "$name-claim"=$workers.claim.tls
        "$name-witness"=$workers.witness.tls
        "$name-browser"=$workers.browserAdapter.tls
    }
    foreach ($entry in $credentials.GetEnumerator()) {
        if (@($entry.Value.PSObject.Properties).Count -ne 3) { throw 'Incomplete disposable TLS lane.' }
        New-ScratchObject 'Secret' $entry.Key @{immutable=$true;type='Opaque';data=$entry.Value}
    }
    New-ScratchObject 'Secret' "$name-native" @{immutable=$true;stringData=@{
        'station-qa-key'=(New-TestKey);'station-recipient-admission-key'=(New-TestKey);'station-physical-end-key'=(New-TestKey)
        'station-bridge-key'=(New-TestKey);'station-connected-media-key'=(New-TestKey)
    }}
    New-ScratchObject 'Secret' "$name-esl" @{immutable=$true;stringData=@{password=(New-TestKey)}}
    New-ScratchObject 'Secret' $connectedSigner @{immutable=$true;stringData=@{seed=(New-TestKey)}}
    New-ScratchObject 'ConfigMap' $pin @{immutable=$true;data=@{'public-key'=(New-TestKey)}}
    $sources = @{native=[Guid]::NewGuid().ToString();station=[Guid]::NewGuid().ToString();recipient=[Guid]::NewGuid().ToString()}
    New-ScratchObject 'ConfigMap' $pickupSourceConfig @{immutable=$true;data=$sources}

    $spec = $candidate.spec
    $spec.containers = @($spec.containers | Where-Object name -CNotIn @('voice-switch','voice-observer','voice-browser'))
    $spec.terminationGracePeriodSeconds = 1
    $spec.restartPolicy = 'Never'
    $spec | Add-Member -NotePropertyName activeDeadlineSeconds -NotePropertyValue 120 -Force
    $attached = @($spec.containers.volumeMounts.name) + @($spec.initContainers.volumeMounts.name)
    $spec.volumes = @($spec.volumes | Where-Object name -CIn $attached)
    $replace = @{
        'station-claim-tls-source'="$name-claim";'station-witness-tls-source'="$name-witness";'station-browser-tls-source'="$name-browser"
        'station-executor-key-source'="$name-native";'station-executor-esl-source'="$name-esl"
        'prebridge-native-source'="$name-native";'completion-end-key-source'="$name-native";'completion-end-esl-source'="$name-esl"
        'middle-native-source'="$name-native";'middle-esl-source'="$name-esl"
    }
    $scratchSecrets = @($objects | Where-Object kind -CEQ 'Secret' | ForEach-Object name)
    $volumeList = foreach ($volume in $spec.volumes) {
        if ($volume.secret) {
            if ($replace.ContainsKey($volume.name)) { $volume.secret.secretName = $replace[$volume.name] }
            if ($volume.secret.secretName -cnotin $scratchSecrets) { throw 'The disposable spec selected a non-disposable Secret.' }
        } elseif ($volume.configMap) {
            if ($volume.configMap.name -cnotin @($pin,$pickupSourceConfig)) { throw 'The disposable spec selected an installed ConfigMap.' }
        } elseif ($volume.persistentVolumeClaim) {
            if ($volume.persistentVolumeClaim.claimName -cnotin $expectedClaims) { throw 'The disposable spec selected an installed claim.' }
            @{name=$volume.name;emptyDir=@{sizeLimit='8Mi'}}
            continue
        } elseif (!$volume.emptyDir) { throw 'The disposable spec selected installed storage.' }
        $volume
    }
    $spec.volumes = @($volumeList)
    New-ScratchObject 'Pod' $name @{spec=$spec}
    Kube wait --for=condition=Ready "pod/$name" --timeout=40s | Out-Null
    $live = Kube get "pod/$name" -o json | ConvertFrom-Json
    if ($live.metadata.uid -cne $objects[$objects.Count-1].uid -or $live.spec.automountServiceAccountToken -ne $false -or
        @($live.status.initContainerStatuses).Count -ne 5 -or @($live.status.containerStatuses).Count -ne 21 -or
        @($live.status.initContainerStatuses | Where-Object { $_.state.terminated.reason -cne 'Completed' -or $_.imageID -cne $expectedImage }).Count -or
        @($live.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $expectedImage }).Count) {
        throw 'The disposable physical topology did not preserve its image and actor identities.'
    }
    if ($CompositionCandidate) {
        Invoke-ScratchProbe 'station-terminal-writer' @'
echo '59510110b2733ccffb42c2927695b9657bef55d7b8469785fc06150aa6847072  /opt/freeswitch/bin/voicewatch' | sha256sum -c
'@
        Write-Output "PASS exact candidate image $expectedImage and packaged voicewatch SHA-256."
    }

    Invoke-ScratchProbe 'station-completion-plan-publisher' @'
test "$(id -u):$(id -g)" = 65532:65532
test ! -e "$source_root" && test ! -e /station-physical-terminal-pair-tls
test ! -e /station-physical-terminal-pair-spool && test ! -e /station-physical-end-native
test ! -e /station-physical-bridge-native && test ! -e /station-physical-bridge-tls
test ! -e /station-physical-connected-attestation && test ! -e /station-physical-bridge-spool
mount_mode /station-pickup-source-ids/native ro
mount_mode /station-physical-pickup-audit/input rw
mount_mode "$audit_root/input" rw
test "$(stat -c '%u:%g:%a' "$audit_root/input")" = 65532:65532:2750
printf %s composer-inert-audit > "$audit_root/input/pickup.json"
chmod 0440 "$audit_root/input/pickup.json"
'@
    Invoke-ScratchProbe 'station-terminal-writer' @'
test "$(id -u):$(id -g)" = 65533:65533
test "$V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6" = 1
mount_mode "$source_root" rw
mount_mode "$audit_root" ro
test "$(stat -c '%u:%g' "$source_root")" = 0:65532
test -g "$source_root" && test ! -e "$source_root/input"
test "$(cat "$audit_root/input/pickup.json")" = composer-inert-audit
test "$(stat -c '%u:%g:%a:%h' "$audit_root/input/pickup.json")" = 65532:65532:440:1
test ! -e /station-physical-terminal-pair-tls && test ! -e /station-physical-terminal-pair-spool
umask 027
mkdir "$source_root/input"
chmod 2750 "$source_root/input"
printf %s composer-inert-evidence > "$source_root/input/proof.json"
chmod 0440 "$source_root/input/proof.json"
'@
    Invoke-ScratchProbe 'station-physical-terminal-pair' @'
test "$(id -u):$(id -g)" = 65544:65532
mount_mode "$source_root" ro
test ! -e "$audit_root" && test ! -e /station-terminal-custody
test "$(stat -c '%u:%g:%a' "$source_root/input")" = 65533:65532:2750
test "$(stat -c '%u:%g:%a:%h' "$source_root/input/proof.json")" = 65533:65532:440:1
test "$(cat "$source_root/input/proof.json")" = composer-inert-evidence
if (printf invalid >> "$source_root/input/proof.json") 2>/dev/null; then exit 1; fi
test "$(stat -c '%u:%g:%a' /station-recipient-park-pins/input/public-key)" = 65532:65532:440
'@
    foreach ($other in @('station-prebridge-plan-publisher','station-terminal-inspect','station-relay','station-physical-end','station-physical-bridge')) {
        Invoke-ScratchProbe $other 'test ! -e "$source_root" && test ! -e "$audit_root"'
    }
    $address = ($template.spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_INGRESS').value.Split(':')[0]
    $connect = 'if timeout 3 /bin/bash -c ''exec 3<>/dev/tcp/$1/9443'' sh "$1" >/dev/null 2>&1; then echo reachable; else echo blocked; fi'
    if ((Kube exec $podBefore[0].metadata.name -c voice-observer '--' /bin/sh -ec $connect sh $address) -cne 'reachable' -or
        (Kube exec $name -c station-physical-terminal-pair '--' /bin/sh -ec $connect sh $address) -cne 'blocked') {
        throw 'The disposable reporter could reach the installed receiver or its control was unavailable.'
    }
    Write-Output 'PASS deny-all runtime custody exchange, writer and reporter ACLs, plan-only audit publication, and excluded actors.'
} finally {
    Remove-ScratchObjects
}

$after = Kube get deployment voice-switch -o json | ConvertFrom-Json
$podAfter = @((Kube get pods -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items)
if ($after.metadata.uid -cne $before.metadata.uid -or $after.metadata.resourceVersion -cne $before.metadata.resourceVersion -or
    $podAfter.Count -ne 1 -or $podAfter[0].metadata.uid -cne $podBefore[0].metadata.uid -or
    (Kube get 'pod,secret,configmap,networkpolicy' -l "app.kubernetes.io/name=$name" -o name)) {
    throw 'Installed standby identity changed or qualification objects remain.'
}
Write-Output 'The installed Voice deployment and pod were preserved. All qualification resources were removed by UID.'
