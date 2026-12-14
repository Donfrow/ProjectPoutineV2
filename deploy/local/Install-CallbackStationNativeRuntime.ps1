[CmdletBinding()]
param([switch] $Qualification, [switch] $Readback)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$node = "$context-server-0"
$deploymentUID = '4a0a8333-d8c8-4ca5-8475-36fb6679e559'
$image = 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=45s')
$mount = 'callback-station-native'
$keyNames = @('station-qa-key','station-bridge-key','station-recipient-admission-key',
    'station-recipient-receipt-signing-seed','station-physical-end-key','station-connected-media-key')
$startup = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-native-runtime.sh')).Replace([string][char]13,'').TrimEnd()
$watch = '/opt/freeswitch/bin/voicewatch'

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Exact local V2 Kubernetes command failed ($($args[0]))." }
}

function Json($Value) { ConvertTo-Json -InputObject $Value -Depth 45 -Compress }
function Clone($Value) { Json $Value | ConvertFrom-Json }
function New-ID { [Guid]::NewGuid().ToString() }

function New-Credential {
    $bytes = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    [BitConverter]::ToString($bytes).Replace('-','').ToLowerInvariant()
}

function New-Resource([string] $Kind, [string] $Name, $Fields) {
    $api = if ($Kind -ceq 'NetworkPolicy') { 'networking.k8s.io/v1' } else { 'v1' }
    $resource = @{apiVersion=$api;kind=$Kind;metadata=@{namespace=$namespace;name=$Name;labels=$labels}}
    foreach ($key in $Fields.Keys) { $resource[$key] = $Fields[$key] }
    $body = Json $resource
    $uid = if ($Kind -ceq 'Secret') {
        $body | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    } else {
        $body | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}'
    }
    if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch '^[a-f0-9-]{36}$') { throw "Creation failed for $Kind/$Name." }
    @{kind=$Kind;name=$Name;uid=$uid}
}

function Remove-Resource($Resource) {
    $base = switch ($Resource.kind) {
        'Pod' { "/api/v1/namespaces/$namespace/pods" }
        'Secret' { "/api/v1/namespaces/$namespace/secrets" }
        'NetworkPolicy' { "/apis/networking.k8s.io/v1/namespaces/$namespace/networkpolicies" }
    }
    Json @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$Resource.uid}} |
        & $kubectl @scope delete --raw "$base/$($Resource.name)" -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "UID-scoped cleanup failed for $($Resource.kind)/$($Resource.name)." }
}

function New-Material([string] $Name) {
    $data = @{'station-qa-runtime'=(New-ID)}
    foreach ($key in $keyNames) { $data[$key] = New-Credential }
    if (@($data.Values | Select-Object -Unique).Count -ne $data.Count -or $data.Values -contains ('0' * 64)) {
        throw 'Native Station credentials must be distinct and nonzero.'
    }
    $created = New-Resource 'Secret' $Name @{immutable=$true;stringData=$data}
    @{resource=$created;runtime=$data['station-qa-runtime'];stationKey=$data['station-qa-key'];admissionKey=$data['station-recipient-admission-key']}
}

function NativeVolume([string] $Secret) {
    [pscustomobject]@{name=$mount;secret=@{secretName=$Secret;defaultMode=288;optional=$false}}
}

function Set-Bootstrap($Container) {
    $stock = 'unset ESL_PASSWORD'
    if ($Container.args.Count -ne 1 -or ([regex]::Matches($Container.args[0], '(?m)^unset ESL_PASSWORD$')).Count -ne 1 -or
        $Container.args[0].Contains('POUTINE_STATION_') -or $Container.volumeMounts.name -contains $mount) {
        throw 'The exact default FreeSWITCH startup boundary is absent.'
    }
    $Container.args[0] = $Container.args[0].Replace($stock, ($startup + [char]10 + $stock))
    $Container.volumeMounts += [pscustomobject]@{name=$mount;mountPath="/$mount";readOnly=$true}
}

function Get-Deployment {
    $target = Kube get deployment voice-switch -o json | ConvertFrom-Json
    $spec = $target.spec.template.spec
    if ($target.metadata.uid -cne $deploymentUID -or $target.metadata.namespace -cne $namespace -or
        $target.metadata.labels.'projectpoutine.version' -cne 'v2' -or $target.spec.replicas -ne 1 -or
        $target.spec.strategy.type -cne 'Recreate' -or ($spec.containers.name -join '|') -cne 'voice-switch|voice-observer|voice-browser' -or
        $spec.hostNetwork -or $spec.hostPID -or $spec.shareProcessNamespace -or $spec.initContainers -or
        $spec.automountServiceAccountToken -ne $false -or $spec.securityContext.runAsUser -ne 65532 -or
        $spec.securityContext.runAsGroup -ne 65532 -or $spec.securityContext.fsGroup -ne 65532 -or
        @($spec.containers | Where-Object { $_.image -cne $image -or $_.imagePullPolicy -cne 'Never' }).Count -or
        ($spec.containers[0].command -join '|') -cne '/bin/sh|-ec' -or
        @($spec.containers[1,2].volumeMounts | Where-Object { $_.name -cin @($mount,'runtime') }).Count) {
        throw 'Installed FreeSWITCH does not match the pinned local V2 template.'
    }
    $target
}

function Get-ReadyVoice($Target) {
    $items = @((Kube get pod -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items)
    if ($Target.status.readyReplicas -ne 1 -or $Target.status.observedGeneration -ne $Target.metadata.generation -or
        $items.Count -ne 1 -or $items[0].metadata.deletionTimestamp -or $items[0].spec.nodeName -cne $node -or
        $items[0].status.containerStatuses.Count -ne 3 -or
        @($items[0].status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $image }).Count) {
        throw 'Expected one Ready pinned FreeSWITCH pod on the local node.'
    }
    $pod = $items[0]
    $owner = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owner.Count -ne 1) { throw 'Installed pod ownership did not match.' }
    $replica = Kube get replicaset $owner[0].name -o json | ConvertFrom-Json
    if ($replica.metadata.uid -cne $owner[0].uid -or
        @($replica.metadata.ownerReferences | Where-Object { $_.controller -and $_.uid -ceq $deploymentUID }).Count -ne 1) {
        throw 'The pod does not belong to the pinned FreeSWITCH Deployment.'
    }
    $pod
}

function Switch-API([string] $Pod, [string] $Command) {
    (Kube exec $Pod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x $Command voice-switch | Out-String).Trim()
}

function Get-IdleSnapshot($Pod) {
    $podName = $Pod.metadata.name
    $route = Kube get configmap voice-route-config --ignore-not-found -o json
    if ($route) {
        $values = ($route | ConvertFrom-Json).data
        if ($values.generation -or $values.mediaEnabled -ceq 'true' -or $values.browserEnabled -ceq 'true') {
            throw 'The installed voice route is active.'
        }
    }
    $status = Kube exec $podName -c voice-observer '--' $watch delivery-status | ConvertFrom-Json
    $rows = @((Kube exec $podName -c voice-observer '--' $watch snapshot | ConvertFrom-Json).observations)
    $busy = @'
SELECT EXISTS (SELECT FROM v2_voice.calls WHERE state <> 'closed')
    OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
    OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
    OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
    OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL);
'@ | & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    if ($LASTEXITCODE -ne 0 -or $busy -cne 'f' -or (Switch-API $podName 'show channels count') -cnotmatch '^0 total\.$' -or
        $status.enabled -or $status.mediaEnabled -or $status.observing -or $status.pending -ne 0 -or
        @($rows | Where-Object state -CEQ 'open').Count) {
        throw 'Active calls, Station authority or delivery prevents a FreeSWITCH restart.'
    }
    $claim = Kube get pvc voice-observations -o json | ConvertFrom-Json
    if ($claim.metadata.uid -cne 'fb66a268-e224-495b-9252-eacadfb8394e' -or $claim.status.phase -cne 'Bound') {
        throw 'The original local observations claim is unavailable.'
    }
    $delivery = Kube exec $podName -c voice-observer '--' sha256sum /voice-observations/delivery.json
    $pv = Kube get pv $claim.spec.volumeName -o json | ConvertFrom-Json
    if ($pv.spec.claimRef.uid -cne $claim.metadata.uid -or $delivery -cnotmatch '^[0-9a-f]{64}  /voice-observations/delivery\.json$') {
        throw 'The original observation volume or delivery journal is unavailable.'
    }
    Json ([ordered]@{claim=$claim.metadata.uid;volume=$pv.metadata.uid;rows=$rows;delivery=$delivery})
}

function Sign-Challenge([string] $Key, [string] $Body) {
    if ($Key -cnotmatch '^[0-9a-f]{64}$') { throw 'Native Station signing key has an invalid shape.' }
    $bytes = New-Object byte[] 32
    for ($i=0; $i -lt $bytes.Length; $i++) { $bytes[$i] = [Convert]::ToByte($Key.Substring(2*$i,2),16) }
    $mac = [Security.Cryptography.HMACSHA256]::new($bytes)
    try {
        [BitConverter]::ToString($mac.ComputeHash([Text.Encoding]::ASCII.GetBytes("station-v2 $Body"))).Replace('-','').ToLowerInvariant()
    } finally {
        $mac.Dispose()
        [Array]::Clear($bytes,0,$bytes.Length)
    }
}

function Assert-Challenge([string] $Pod, [string] $Body, [string] $Key, [string] $Expected, [string] $Rejected) {
    $mac = Sign-Challenge $Key $Body
    $wrong = $(if ($mac[0] -ceq '0') { '1' } else { '0' }) + $mac.Substring(1)
    if ((Switch-API $Pod "poutine_station_guard $Body $wrong") -cne $Rejected -or
        (Switch-API $Pod "poutine_station_guard $Body $mac") -cne $Expected) {
        throw "Native FreeSWITCH failed its read-only $($Body.Split(' ')[0]) challenge."
    }
}

function Test-NativeCore([string] $Pod, $Material) {
    $core = Switch-API $Pod 'global_getvar core_uuid'
    if ($core -cnotmatch '^[a-f0-9-]{36}$' -or $Material.runtime -cnotmatch '^[a-f0-9-]{36}$') {
        throw 'The exact FreeSWITCH core identity is unavailable.'
    }
    $subject = "$core $($Material.runtime) $(New-ID) $(New-ID) $(New-Credential)"
    Assert-Challenge $Pod "status $subject 0 -" $Material.stationKey '-ERR station-identity' '-ERR station-auth'
    Assert-Challenge $Pod "recipient-admission-status $subject $(New-ID) $(New-ID) 2 1" $Material.admissionKey '-ERR recipient-admission-unconfirmed' '-ERR station-auth'
    Write-Output "PASS. FreeSWITCH $Pod authenticated both read-only Station and recipient receipt challenges on core $core."
}

function Invoke-Qualification($Template) {
    $name = 'station-native-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
    $labels = @{'app.kubernetes.io/name'=$name;'projectpoutine.version'='v2'}
    $created = [Collections.Generic.List[object]]::new()
    try {
        $created.Add((New-Resource 'NetworkPolicy' $name @{spec=@{
            podSelector=@{matchLabels=$labels};policyTypes=@('Ingress','Egress');ingress=@();egress=@()
        }}))
        $material = New-Material $name
        $created.Add($material.resource)
        $created.Add((New-Resource 'Secret' "$name-esl" @{immutable=$true;stringData=@{password=(New-Credential)}}))
        $spec = Clone $Template.spec
        $container = $spec.containers[0]
        Set-Bootstrap $container
        ($container.env | Where-Object name -CEQ 'ESL_PASSWORD').valueFrom.secretKeyRef.name = "$name-esl"
        $spec.containers = @($container)
        $spec.volumes = @($spec.volumes | Where-Object { $_.name -cin @('config','runtime','capture') }) + @((NativeVolume $name))
        $spec.restartPolicy = 'Never'
        $spec | Add-Member -NotePropertyName activeDeadlineSeconds -NotePropertyValue 110
        $spec | Add-Member -NotePropertyName nodeName -NotePropertyValue $node
        $created.Add((New-Resource 'Pod' $name @{spec=$spec}))
        Kube wait --for=condition=Ready "pod/$name" --timeout=40s | Out-Host
        $pod = Kube get pod $name -o json | ConvertFrom-Json
        if ($pod.metadata.uid -cne $created[$created.Count-1].uid -or $pod.status.containerStatuses[0].imageID -cne $image) {
            throw 'Isolated FreeSWITCH ran outside the exact candidate pin.'
        }
        Test-NativeCore $name $material
    } finally {
        for ($i=$created.Count-1; $i -ge 0; $i--) {
            Remove-Resource $created[$i]
            if ($created[$i].kind -ceq 'Pod') { Kube wait --for=delete "pod/$name" --timeout=40s | Out-Null }
        }
    }
}

function Set-Template($Target, $Expected, $Template) {
    $patchFile = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString() + '.json')
    try {
        [IO.File]::WriteAllText($patchFile, (Json @(
            @{op='test';path='/metadata/uid';value=$deploymentUID},
            @{op='test';path='/metadata/resourceVersion';value=$Target.metadata.resourceVersion},
            @{op='test';path='/spec/template';value=$Expected},
            @{op='replace';path='/spec/template';value=$Template}
        )))
        Kube patch deployment/voice-switch --type=json --patch-file $patchFile | Out-Host
    } finally {
        if (Test-Path -LiteralPath $patchFile -PathType Leaf) { Remove-Item -LiteralPath $patchFile }
    }
}

if ($Qualification -and $Readback) { throw 'Select one verification mode.' }
if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'The target is outside the exact dedicated local V2 cluster.'
}
$target = Get-Deployment
$installed = @($target.spec.template.spec.volumes | Where-Object name -CEQ $mount)
if ($Readback -or $installed.Count) {
    $secret = $installed[0].secret.secretName
    if ($Qualification -or $installed.Count -ne 1 -or $secret -cnotmatch '^callback-station-native-[0-9a-f]{12}$' -or
        @($target.spec.template.spec.containers[0].volumeMounts | Where-Object {
            $_.name -ceq $mount -and $_.readOnly -and $_.mountPath -ceq "/$mount"
        }).Count -ne 1 -or !$target.spec.template.spec.containers[0].args[0].Contains($startup)) {
        throw 'Readback requires the reviewed installed bootstrap. Qualification requires the default startup.'
    }
    $pod = Get-ReadyVoice $target
    $material = @{}
    foreach ($pair in @(@('runtime','station-qa-runtime'),@('stationKey','station-qa-key'),@('admissionKey','station-recipient-admission-key'))) {
        $encoded = Kube get secret $secret -o ("jsonpath={.data." + $pair[1] + '}')
        $material[$pair[0]] = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($encoded))
    }
    Test-NativeCore $pod.metadata.name $material
    return
}
Invoke-Qualification $target.spec.template
if ($Qualification) { return }

$pod = Get-ReadyVoice $target
$snapshot = Get-IdleSnapshot $pod
$name = $mount + '-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$labels = @{'projectpoutine.version'='v2'}
$material = New-Material $name
$candidate = Clone $target.spec.template
$patched = $false
try {
    Set-Bootstrap $candidate.spec.containers[0]
    $candidate.spec.volumes += (NativeVolume $name)
    $current = Get-Deployment
    $ready = Get-ReadyVoice $current
    if ((Json $current.spec.template) -cne (Json $target.spec.template) -or
        $ready.metadata.uid -cne $pod.metadata.uid -or (Get-IdleSnapshot $ready) -cne $snapshot) {
        throw 'Installed FreeSWITCH changed during Station preflight.'
    }
    Set-Template $current $current.spec.template $candidate
    $patched = $true
    Kube rollout status deployment/voice-switch --timeout=40s | Out-Host
    $after = Get-ReadyVoice (Get-Deployment)
    if ($after.metadata.uid -ceq $pod.metadata.uid -or (Get-IdleSnapshot $after) -cne $snapshot) {
        throw 'Station rollout did not preserve the idle switch and original journal.'
    }
    Test-NativeCore $after.metadata.name $material
    Write-Output "Installed native Station runtime $($material.runtime) on Ready local V2 pod $($after.metadata.uid)."
} catch {
    $failure = $_
    $current = Get-Deployment
    if ($patched -or @($current.spec.template.spec.volumes | Where-Object { $_.secret.secretName -ceq $name }).Count) {
        Set-Template $current $candidate $target.spec.template
        Kube rollout status deployment/voice-switch --timeout=40s | Out-Host
        $restored = Get-ReadyVoice (Get-Deployment)
        if ((Get-IdleSnapshot $restored) -cne $snapshot) { throw 'Station rollback journal verification failed.' }
    }
    Remove-Resource $material.resource
    throw $failure
}
