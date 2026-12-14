[CmdletBinding(DefaultParameterSetName='Qualification')]
param(
    [Parameter(Mandatory,ParameterSetName='Qualification')][switch] $Qualification,
    [Parameter(Mandatory,ParameterSetName='Install')][switch] $Install,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$')][string] $TenantId,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$')][string] $QueueId,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$')][string] $BindingGeneration,
    [Parameter(Mandatory)][ValidatePattern('^callback-station-bootstrap-[a-f0-9]{10}$')][string] $CredentialScope,
    [switch] $ReserveProtectedBrowserPort
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationWorkerLayout.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$node = "$context-server-0"
$deploymentUID = '4a0a8333-d8c8-4ca5-8475-36fb6679e559'
$image = 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n',$namespace,'--request-timeout=40s')
$stockNames = @('voice-switch','voice-observer','voice-browser')
$workerNames = @('station-relay','station-witness','station-browser-adapter')

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Exact V2 Kubernetes command failed ($($args[0]))." }
}

function Json($Value) { ConvertTo-Json -InputObject $Value -Depth 55 -Compress }

function Get-Deployment {
    $target = Kube get deployment voice-switch -o json | ConvertFrom-Json
    if ($target.metadata.uid -cne $deploymentUID -or $target.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $target.spec.strategy.type -cne 'Recreate' -or $target.spec.replicas -ne 1 -or
        $target.spec.template.spec.containers[0].image -cne $image) {
        throw 'The installed FreeSWITCH Deployment did not match the exact V2 target.'
    }
    return $target
}

function Get-PinnedSecretLeaf([string] $Name) {
    $encoded = Kube get secret $Name -o 'jsonpath={.data.tls\.crt}'
    $pem = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($encoded))
    $match = [regex]::Match($pem,'\A\s*-----BEGIN CERTIFICATE-----\s+([A-Za-z0-9+/=\s]+)-----END CERTIFICATE-----\s*\z')
    if (!$match.Success) { throw 'Expected one public ingress or client leaf certificate.' }
    $hash = [Security.Cryptography.SHA256]::Create()
    try { ([BitConverter]::ToString($hash.ComputeHash([Convert]::FromBase64String($match.Groups[1].Value)))).Replace('-','').ToLowerInvariant() }
    finally { $hash.Dispose() }
}

function Read-Route {
    $route = Kube get configmap voice-route-config -o json | ConvertFrom-Json
    if ($route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $route.data.generation -cne $BindingGeneration -or
        $route.data.ingressAddress -cne $service.spec.clusterIP -or $route.data.mediaEnabled -cne 'true' -or
        $route.data.browserEnabled -cne 'true') { throw 'The input does not match the exact installed synthetic Browser route.' }
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d') {
        throw 'Expected the original installed V2 PostgreSQL pod.'
    }
    $query = @"
SELECT count(*) FROM v2_voice.bindings b JOIN v2_identity.tenants t ON t.id=b.tenant_id
WHERE b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers
AND b.local_callback_reservations AND t.slug ~ '^callback332-[0-9a-f]{20}$'
AND (b.tenant_id,b.queue_id,b.generation)=('$TenantId','$QueueId','$BindingGeneration');
"@
    if ((Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $query) -cne '1') {
        throw 'Expected the one enabled callback test binding in the named synthetic tenant and queue.'
    }
    return $route
}

function Assert-WorkerCredentials {
    $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    if ($platform.status.readyReplicas -ne 1 -or $platform.status.observedGeneration -ne $platform.metadata.generation -or
        @($platform.spec.template.spec.containers).Count -ne 1 -or $platform.spec.template.spec.containers[0].envFrom) {
        throw 'Expected the Ready installed callback Platform profile.'
    }
    $settings = $platform.spec.template.spec.containers[0].env
    $expect = [ordered]@{ V2_CALLBACK_ENROLLMENT_TENANT=$TenantId; V2_CALLBACK_BROWSER_ACTIVATION_PROFILE='installed-local';
        V2_CALLBACK_STATION_ACTIVATION_PROFILE='installed-local' }
    foreach ($lane in @('browser','claim','witness')) {
        $secret = "$CredentialScope-$lane"
        if ((Kube get secret $secret -o 'jsonpath={.immutable}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.callback-tenant}') -cne "true|v2|$TenantId" -or
            (Kube get secret $secret -o 'jsonpath={.data.ca\.crt}') -cne $publicBundle.ca) {
            throw "The installed $lane credential is outside the exact immutable tenant scope."
        }
        $setting = if ($lane -ceq 'browser') { 'V2_CALLBACK_BROWSER_ACTIVATION_LEAF_SHA256' }
            else { 'V2_CALLBACK_STATION_ACTIVATION_' + $lane.ToUpperInvariant() + '_LEAF_SHA256' }
        $expect[$setting] = Get-PinnedSecretLeaf $secret
    }
    foreach ($name in $expect.Keys) {
        $entries = @($settings | Where-Object name -CEQ $name)
        if ($entries.Count -ne 1 -or $entries[0].valueFrom -or $entries[0].value -cne $expect[$name]) {
            throw "The installed Platform did not pin the exact Station worker scope at $name."
        }
    }
}

function Get-ReadyVoice($Target, [string[]] $Names) {
    $pods = @((Kube get pod -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items)
    if ($Target.status.readyReplicas -ne 1 -or $Target.status.observedGeneration -ne $Target.metadata.generation -or
        $pods.Count -ne 1 -or $pods[0].metadata.deletionTimestamp -or $pods[0].spec.nodeName -cne $node -or
        ($pods[0].spec.containers.name -join '|') -cne ($Names -join '|') -or
        @($pods[0].status.containerStatuses).Count -ne $Names.Count -or
        @($pods[0].status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $image }).Count) {
        throw 'Expected the one Ready and digest-pinned V2 Voice pod.'
    }
    $owner = @($pods[0].metadata.ownerReferences | Where-Object { $_.kind -ceq 'ReplicaSet' -and $_.controller })
    if ($owner.Count -ne 1) { throw 'The voice pod is missing its original controller lineage.' }
    $replica = Kube get replicaset $owner[0].name -o json | ConvertFrom-Json
    if ($replica.metadata.uid -cne $owner[0].uid -or
        @($replica.metadata.ownerReferences | Where-Object { $_.controller -and $_.uid -ceq $deploymentUID }).Count -ne 1) {
        throw 'The voice pod is outside the exact installed Deployment ownership.'
    }
    return $pods[0]
}

function Assert-IdleVoice([string] $PodName) {
    $count = Kube exec $PodName -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    $work = Kube exec $PodName -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
    $rows = @((Kube exec $PodName -c voice-observer '--' /opt/freeswitch/bin/voicewatch snapshot | ConvertFrom-Json).observations)
    $busy = Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c @'
SELECT EXISTS (SELECT FROM v2_voice.calls WHERE state <> 'closed')
    OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
    OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
    OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL);
'@
    if (@($count | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1 -or $work.pending -ne 0 -or
        @($rows | Where-Object state -CEQ 'open').Count -or $busy -cne 'f') {
        throw 'The voice pod has open channels, delivery work, or an existing callback authority.'
    }
}

function Test-WorkerMounts([string] $PodName, [string] $ExpectedUID) {
    $pod = Kube get pod $PodName -o json | ConvertFrom-Json
    $init = @($pod.status.initContainerStatuses | Where-Object name -CEQ 'station-worker-init')
    if ($pod.metadata.uid -cne $ExpectedUID -or $pod.spec.nodeName -cne $node -or $init.Count -ne 1 -or
        $init[0].imageID -cne $image -or !$init[0].state.terminated -or $init[0].state.terminated.exitCode -ne 0 -or
        @($pod.status.containerStatuses | Where-Object { $_.imageID -cne $image -or !$_.ready }).Count) {
        throw 'The exact worker initializer or standby pod did not finish startup.'
    }
    $checks = @{
        'voice-switch' = @'
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /station-pair-witness && test ! -e /station-browser-adapter-tls && test ! -e /station-relay
check_dir /station-executor 700 rw
check_dir /station-relay-control/input 700 rw
check_dir /station-handoff 2750 rw
check_dir /station-sip-plan 2750 rw
check_dir /station-witness-provision 700 rw
check_file /station-executor/esl-password 400
check_file /station-executor/signing-key 400
check_file /station-witness-provision/scope.json 440
test ! -s /station-witness-provision/scope.json
check_tls /station-pair-executor
'@
        'station-relay' = @'
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /station-executor && test ! -e /station-handoff && test ! -e /station-pair-witness
check_dir /station-relay-input 700 ro
check_dir /station-relay 2750 rw
test -w /station-relay/control
'@
        'station-witness' = @'
test "$(id -u):$(id -g)" = 65533:65533
test ! -e /station-executor && test ! -e /station-pair-executor && test ! -e /station-browser-adapter-tls
check_dir /station-relay 2750 ro
check_tls /station-pair-witness
check_file /station-pair-witness/scope.json 440
check_mount /station-pair-witness/scope.json ro
test ! -s /station-pair-witness/scope.json
'@
        'station-browser-adapter' = @'
test "$(id -u):$(id -g)" = 65534:65534
test ! -e /station-executor && test ! -e /station-pair-executor && test ! -e /station-pair-witness && test ! -e /station-relay
check_dir /station-handoff 2750 ro
check_dir /station-sip-plan 2750 ro
check_tls /station-browser-adapter-tls
'@
    }
    $common = @'
set -eu
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test ! -e /sources
check_mount() {
  awk -v path="$1" -v mode="$2" '$5==path && $6~("^" mode "(,|$)") { found=1 } END{exit !found}' /proc/self/mountinfo
}
check_dir() {
  test -d "$1" && test ! -L "$1"
  test "$(stat -c '%u:%g:%a' "$1")" = "65532:65532:$2"
  check_mount "$1" "$3"
}
check_file() {
  test -f "$1" && test ! -L "$1" && test -r "$1"
  test "$(stat -c '%u:%g:%a:%h' "$1")" = "65532:65532:$2:1"
}
check_tls() {
  check_dir "$1" 2750 ro
  for file in ca.crt tls.crt tls.key; do check_file "$1/$file" 440; done
}
'@
    foreach ($actor in @('voice-switch') + $workerNames) {
        $script = ($common + "`n" + $checks[$actor]).Replace([string][char]13,'')
        $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($script))
        Kube exec $PodName -c $actor '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se" | Out-Null
    }
    if ((Kube get pod $PodName -o 'jsonpath={.metadata.uid}') -cne $ExpectedUID) { throw 'The tested pod changed during readback.' }
}

function New-Credential {
    $bytes = [byte[]]::new(32)
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes); ([BitConverter]::ToString($bytes)).Replace('-','').ToLowerInvariant() }
    finally { $rng.Dispose(); [Array]::Clear($bytes,0,$bytes.Length) }
}

function Invoke-Qualification($Template) {
    $nonce = [Guid]::NewGuid().ToString('N')
    $name = 'station-workers-qa-' + $nonce.Substring(0,10)
    $qaScope = 'callback-station-bootstrap-' + $nonce.Substring(0,10)
    $qaNative = 'callback-station-native-' + $nonce.Substring(0,12)
    $labels = @{'app.kubernetes.io/name'=$name;'projectpoutine.version'='v2'}
    $objects = [Collections.Generic.List[object]]::new()
    function New-ObjectScoped([string] $Kind, [string] $Name, $Fields) {
        $api = if ($Kind -ceq 'NetworkPolicy') { 'networking.k8s.io/v1' } else { 'v1' }
        $definition = @{apiVersion=$api;kind=$Kind;metadata=@{name=$Name;namespace=$namespace;labels=$labels}}
        foreach ($key in $Fields.Keys) { $definition[$key] = $Fields[$key] }
        $uid = (Json $definition) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
        if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch '^[a-f0-9-]{36}$') { throw "Isolated $Kind/$Name could not be created." }
        $objects.Add(@{kind=$Kind;name=$Name;uid=$uid})
    }
    try {
        New-ObjectScoped 'NetworkPolicy' $name @{spec=@{podSelector=@{matchLabels=$labels};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
        Push-Location -LiteralPath $root
        try {
            $bundle = (Json $publicBundle) | & go.exe run ./cmd/callbackstationpki workers | ConvertFrom-Json
            if ($LASTEXITCODE -ne 0 -or $bundle.serverSha256 -cne $serverPin) { throw 'The isolated worker certificate bundle could not be generated.' }
        } finally { Pop-Location }
        New-ObjectScoped 'Secret' "$qaScope-claim" @{immutable=$true;data=$bundle.claim.tls}
        New-ObjectScoped 'Secret' "$qaScope-witness" @{immutable=$true;data=$bundle.witness.tls}
        New-ObjectScoped 'Secret' "$qaScope-browser" @{immutable=$true;data=$bundle.browserAdapter.tls}
        $native = @{'station-qa-runtime'=[Guid]::NewGuid().ToString()}
        foreach ($key in @('station-qa-key','station-bridge-key','station-recipient-admission-key',
            'station-recipient-receipt-signing-seed','station-physical-end-key','station-connected-media-key')) { $native[$key] = New-Credential }
        New-ObjectScoped 'Secret' $qaNative @{immutable=$true;stringData=$native}
        New-ObjectScoped 'Secret' "$name-esl" @{immutable=$true;stringData=@{password=(New-Credential)}}
        $isolated = New-CallbackStationWorkerTemplate -Template $Template -CredentialScope $qaScope -IngressServerSHA256 $serverPin `
            -IngressAddress $endpoint -ReserveProtectedBrowserPort:$ReserveProtectedBrowserPort
        $spec = $isolated.spec
        $spec.containers = @($spec.containers | Where-Object name -CIn (@('voice-switch') + $workerNames))
        $spec.volumes = @($spec.volumes | Where-Object name -CNotIn @('observations','ingress-identity','browser-identity'))
        @($spec.volumes | Where-Object name -CIn @('callback-station-native','station-executor-key-source')) |
            ForEach-Object { $_.secret.secretName = $qaNative }
        ($spec.volumes | Where-Object name -CEQ 'station-executor-esl-source').secret.secretName = "$name-esl"
        ($spec.containers[0].env | Where-Object name -CEQ 'ESL_PASSWORD').valueFrom.secretKeyRef.name = "$name-esl"
        if (@($spec.volumes | Where-Object { !$_.emptyDir -and !$_.configMap -and !$_.secret }).Count -or
            @($spec.volumes | Where-Object { $_.secret -and $_.secret.secretName -cnotin @($qaNative,"$name-esl","$qaScope-claim","$qaScope-witness","$qaScope-browser") }).Count) {
            throw 'The isolated Station pod referenced persistent storage or installed credentials.'
        }
        $spec.restartPolicy = 'Never'
        $spec | Add-Member -NotePropertyName nodeName -NotePropertyValue $node -Force
        $spec | Add-Member -NotePropertyName activeDeadlineSeconds -NotePropertyValue 100 -Force
        New-ObjectScoped 'Pod' $name @{spec=$spec}
        Kube wait --for=condition=Ready "pod/$name" --timeout=45s | Out-Null
        Test-WorkerMounts $name $objects[$objects.Count-1].uid
        $connect = 'if timeout 3 /bin/bash -c ''exec 3<>/dev/tcp/$1/9443'' sh $1 >/dev/null 2>&1; then echo allowed; else echo blocked; fi'
        if ((Kube exec $oldPod.metadata.name -c voice-observer '--' /bin/sh -ec $connect sh $service.spec.clusterIP) -cne 'allowed' -or
            (Kube exec $name -c station-relay '--' /bin/sh -ec $connect sh $service.spec.clusterIP) -cne 'blocked') {
            throw 'The isolated pod did not deny egress to the reachable installed ingress.'
        }
        Write-Output 'Isolated Station worker qualification passed for the exact image, private mount modes, worker UIDs, and deny-all network.'
    } finally {
        for ($i=$objects.Count-1; $i -ge 0; $i--) {
            $item = $objects[$i]
            $base = switch ($item.kind) {
                'Secret' { '/api/v1/namespaces/' + $namespace + '/secrets' }
                'Pod' { '/api/v1/namespaces/' + $namespace + '/pods' }
                'NetworkPolicy' { '/apis/networking.k8s.io/v1/namespaces/' + $namespace + '/networkpolicies' }
            }
            (Json @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$item.uid}}) |
                & $kubectl @scope delete --raw "$base/$($item.name)" -f - | Out-Null
            if ($LASTEXITCODE -ne 0) { throw "UID-scoped cleanup failed for $($item.kind)/$($item.name)." }
            if ($item.kind -ceq 'Pod') { Kube wait --for=delete "pod/$name" --timeout=30s | Out-Null }
        }
    }
}

function Set-Template($Target, $Expected, $Replacement) {
    $file = [IO.Path]::GetTempFileName()
    try {
        [IO.File]::WriteAllText($file,(Json @(
            @{op='test';path='/metadata/uid';value=$deploymentUID},
            @{op='test';path='/metadata/resourceVersion';value=$Target.metadata.resourceVersion},
            @{op='test';path='/spec/template';value=$Expected},
            @{op='replace';path='/spec/template';value=$Replacement}
        )))
        Kube patch deployment/voice-switch --type=json --patch-file $file -o json | ConvertFrom-Json
    } finally { Remove-Item -LiteralPath $file }
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get node $node -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 Kubernetes cluster.'
}
$service = Kube get service voice-ingress -o json | ConvertFrom-Json
if ($service.metadata.labels.'projectpoutine.version' -cne 'v2' -or $service.spec.type -cne 'ClusterIP' -or
    $service.spec.selector.'app.kubernetes.io/name' -cne 'platform-tenant' -or
    $service.spec.selector.'projectpoutine.version' -cne 'v2' -or @($service.spec.ports).Count -ne 1 -or
    $service.spec.ports[0].port -ne 9443) { throw 'Expected the dedicated Platform ingress Service.' }
$endpoint = "$($service.spec.clusterIP):9443"
$serverPin = Get-PinnedSecretLeaf 'voice-ingress-server'
$publicBundle = @{
    ca=(Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}')
    leaf=(Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}')
}
$route = Read-Route
Assert-WorkerCredentials
$target = Get-Deployment
$oldPod = Get-ReadyVoice $target $stockNames
if ($Qualification) {
    Invoke-Qualification $target.spec.template
    return
}

$candidate = New-CallbackStationWorkerTemplate -Template $target.spec.template -CredentialScope $CredentialScope `
    -IngressServerSHA256 $serverPin -IngressAddress $endpoint -ReserveProtectedBrowserPort:$ReserveProtectedBrowserPort
$runID = [Guid]::NewGuid().ToString()
$candidate.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-workers-rollout' -NotePropertyValue $runID
Assert-IdleVoice $oldPod.metadata.name
if ((Read-Route).metadata.resourceVersion -cne $route.metadata.resourceVersion -or
    (Get-ReadyVoice (Get-Deployment) $stockNames).metadata.uid -cne $oldPod.metadata.uid) {
    throw 'The installed synthetic route or voice pod changed before the worker rollout.'
}
$patched = $null
try {
    $patched = Set-Template $target $target.spec.template $candidate
    Kube rollout status deployment/voice-switch --timeout=100s | Out-Null
    $live = Get-ReadyVoice (Get-Deployment) ($stockNames + $workerNames)
    if ($live.metadata.uid -ceq $oldPod.metadata.uid -or
        $live.metadata.annotations.'projectpoutine.station-workers-rollout' -cne $runID -or
        (Read-Route).metadata.resourceVersion -cne $route.metadata.resourceVersion) {
        throw 'The deployed Station worker layout did not preserve the exact synthetic route.'
    }
    Test-WorkerMounts $live.metadata.name $live.metadata.uid
    Write-Output "Station workers installed and ready on voice pod $($live.metadata.uid)."
} catch {
    $failed = $_
    $current = Get-Deployment
    if ($current.spec.template.metadata.annotations.'projectpoutine.station-workers-rollout' -ceq $runID) {
        $expected = if ($patched) { $patched.spec.template } else { $current.spec.template }
        $null = Set-Template $current $expected $target.spec.template
        Kube rollout status deployment/voice-switch --timeout=100s | Out-Null
        $null = Get-ReadyVoice (Get-Deployment) $stockNames
    }
    throw $failed
}
