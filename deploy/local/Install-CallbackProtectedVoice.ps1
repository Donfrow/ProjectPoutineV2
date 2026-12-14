[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9-]{36}$')][string] $ExpectedDeploymentUID,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $RehearsalSHA256
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$dockerBin = 'C:/Program Files/Docker/Docker/resources/bin'
$kubectl = Join-Path $dockerBin 'kubectl.exe'
$docker = Join-Path $dockerBin 'docker.exe'
$context = 'k3d-projectpoutine-v2-dev'
$node = "$context-server-0"
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $runtime 'kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=70s')
$old = 'docker.io/projectpoutine-v2/voice@sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
$digest = 'sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'
$candidate = "docker.io/projectpoutine-v2/voice@$digest"
$names = @('voice-switch','voice-observer','voice-browser')
$watch = '/opt/freeswitch/bin/voicewatch'
$patchFile = Join-Path $runtime ('protected-voice-patch-' + [Guid]::NewGuid().ToString('N') + '.json')

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Scoped local V2 Kubernetes command failed ($($args[0]))." }
}

function Docker {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw "Scoped local Docker command failed ($($args[0]))." }
}

function Get-Target([string] $Image) {
    $target = Kube get deployment voice-switch -o json | ConvertFrom-Json
    $spec = $target.spec.template.spec
    if ($target.metadata.namespace -cne $namespace -or $target.metadata.uid -cne $ExpectedDeploymentUID -or
        $target.metadata.labels.'projectpoutine.version' -cne 'v2' -or $target.spec.replicas -ne 1 -or
        $target.spec.strategy.type -cne 'Recreate' -or ($spec.containers.name -join '|') -cne ($names -join '|') -or
        $spec.automountServiceAccountToken -ne $false -or $spec.hostNetwork -or $spec.hostPID -or $spec.shareProcessNamespace -or
        $spec.initContainers -or $spec.ephemeralContainers -or ($spec.nodeName -and $spec.nodeName -cne $node) -or
        @($spec.containers | Where-Object { $_.image -cne $Image -or $_.imagePullPolicy -cne 'Never' -or $_.envFrom -or
            $_.ports -or !$_.securityContext.readOnlyRootFilesystem -or $_.securityContext.allowPrivilegeEscalation -ne $false -or
            @($_.env | Where-Object name -Match 'CALLBACK|STATION|PHYSICAL|_QA').Count }).Count -or
        @($spec.volumes | Where-Object persistentVolumeClaim).Count -ne 1 -or
        @($spec.volumes | Where-Object { $_.name -ceq 'observations' -and $_.persistentVolumeClaim.claimName -ceq 'voice-observations' }).Count -ne 1) {
        throw 'The Deployment is outside the reviewed default-off Recreate contract.'
    }
    return $target
}

function Get-TemplateSignature($Target) {
    $copy = ($Target.spec.template | ConvertTo-Json -Depth 40 -Compress) | ConvertFrom-Json
    foreach ($item in $copy.spec.containers) { $item.image = 'reviewed-image-pin' }
    return ConvertTo-Json -InputObject $copy -Depth 40 -Compress
}

function Get-ClaimSignature {
    $claim = Kube get pvc voice-observations -o json | ConvertFrom-Json
    if ($claim.metadata.uid -cne 'fb66a268-e224-495b-9252-eacadfb8394e' -or
        $claim.status.phase -cne 'Bound' -or $claim.spec.storageClassName -cne 'local-path' -or
        ($claim.spec.accessModes -join '|') -cne 'ReadWriteOnce' -or !$claim.spec.volumeName) {
        throw 'The original voice observation claim is unavailable.'
    }
    $pv = Kube get pv $claim.spec.volumeName -o json | ConvertFrom-Json
    if (!$pv.metadata.uid -or $pv.status.phase -cne 'Bound' -or $pv.spec.claimRef.uid -cne $claim.metadata.uid -or
        $pv.spec.claimRef.namespace -cne $namespace -or $pv.spec.claimRef.name -cne 'voice-observations') {
        throw 'The original voice observation volume binding is unavailable.'
    }
    return "$($claim.metadata.uid)|$($pv.metadata.name)|$($pv.metadata.uid)"
}

function Get-ReadyVoice($Target, [string] $Image) {
    $items = @((Kube get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items)
    if ($items.Count -ne 1 -or $items[0].metadata.deletionTimestamp -or $items[0].spec.nodeName -cne $node -or
        $Target.status.readyReplicas -ne 1 -or $Target.status.observedGeneration -ne $Target.metadata.generation) {
        throw 'Expected one Ready voice Pod on the exact local node.'
    }
    $pod = $items[0]
    $owners = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owners.Count -ne 1 -or $pod.spec.containers.Count -ne 3 -or $pod.status.containerStatuses.Count -ne 3 -or
        @($pod.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $Image -or $_.name -cnotin $names }).Count) {
        throw 'The actual voice Pod owner or running digest did not match.'
    }
    $replica = Kube get replicaset $owners[0].name -o json | ConvertFrom-Json
    if ($replica.metadata.uid -cne $owners[0].uid -or @($replica.metadata.ownerReferences | Where-Object {
        $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $ExpectedDeploymentUID
    }).Count -ne 1) { throw 'The Pod is outside the reviewed Deployment.' }
    return $pod
}

function Get-Observations($Voice) {
    (Kube exec $Voice.metadata.name -c voice-observer '--' $watch snapshot | ConvertFrom-Json).observations
}

function Get-DeliveryHash($Voice) {
    Kube exec $Voice.metadata.name -c voice-observer '--' sha256sum /voice-observations/delivery.json
}

function Assert-Idle($Voice) {
    $route = Kube get configmap voice-route-config --ignore-not-found -o json
    if ($route) {
        $values = ($route | ConvertFrom-Json).data
        # The idle route ConfigMap retains the internal ingress address. Generation
        # and the capability flags control delivery, independently verified below.
        if ($values.generation -or $values.mediaEnabled -ceq 'true' -or $values.browserEnabled -ceq 'true') {
            throw 'Local voice routing is active.'
        }
    }
    $busy = Kube exec postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c @'
BEGIN READ ONLY;
SELECT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
    OR EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR local_callback_offers OR local_callback_reservations)
    OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
    OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
    OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL);
COMMIT;
'@
    $status = Kube exec $Voice.metadata.name -c voice-observer '--' $watch delivery-status | ConvertFrom-Json
    $channels = Kube exec $Voice.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    $forward = @([Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() |
        Where-Object Port -EQ 28572).Count
    $fixturePods = @((Kube get pods --no-headers -o 'custom-columns=NAME:.metadata.name') |
        Where-Object { $_ -cmatch '^voice-qa-' })
    if ($busy -cne 'f' -or $channels -notcontains '0 total.' -or $status.enabled -or $status.mediaEnabled -or $status.observing -or
        $status.pending -ne 0 -or $forward -or $fixturePods.Count -or
        @(Get-Observations $Voice | Where-Object state -CEQ 'open').Count) {
        throw 'Active calls, routing, fixtures, browser forwarding, Station authority or delivery prevents an image change.'
    }
}

function Get-ProtectedSignature {
    $kinds = 'deployment,statefulset,pod,replicaset,pvc,service,configmap,secret,networkpolicy,serviceaccount,role,rolebinding'
    $resources = @(Kube get $kinds --no-headers -o 'custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid')
    $inventory = @($resources | Where-Object { $_ -cnotmatch '^(Pod|ReplicaSet)\s+voice-switch-[a-z0-9-]+\s+' })
    $config = @(Kube get 'service,configmap,secret,networkpolicy' --no-headers -o 'custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid,RV:.metadata.resourceVersion')
    $ids = @(Docker ps -aq --no-trunc)
    if (!$ids.Count) { throw 'The local Docker inventory is unavailable.' }
    $external = @(Docker inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}}' @ids |
        Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" })
    return (($inventory + $config + $external | Sort-Object) -join "`n")
}

function Get-ObservationSignature([object[]] $Rows) {
    return ConvertTo-Json -Depth 12 -Compress -InputObject $Rows
}

if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'The Kubernetes target is outside the dedicated local V2 cluster.'
}
$receipt = Join-Path $runtime 'callback-332-protected-release/ordinary-observer-journal.log'
if ((Get-FileHash -LiteralPath $receipt -Algorithm SHA256).Hash.ToLowerInvariant() -cne $RehearsalSHA256 -or
    !(Select-String -LiteralPath $receipt -SimpleMatch -Quiet 'Both ordinary 7002 calls matched native identity and bounded timestamps.') -or
    !(Select-String -LiteralPath $receipt -SimpleMatch -Quiet 'Disposable Pod and isolation policy removed.')) {
    throw 'The exact review-approved ordinary-call rollback rehearsal receipt is missing.'
}
$images = @(Docker exec $node /bin/ctr --namespace k8s.io images list -q)
if ($images -cnotcontains $old -or $images -cnotcontains $candidate) { throw 'Both reviewed images must be on the V2 node.' }
$target = Get-Target $old
$voice = Get-ReadyVoice $target $old
Assert-Idle $voice
$claim = Get-ClaimSignature
$template = Get-TemplateSignature $target
$protected = Get-ProtectedSignature
$before = @(Get-Observations $voice)
$delivery = Get-DeliveryHash $voice
if ($before.Count -gt 124 -or $delivery -cnotmatch '^[0-9a-f]{64}  /voice-observations/delivery\.json$') {
    throw 'Insufficient observer retention or missing delivery bytes.'
}

try {
    $target = Get-Target $old
    $latest = Get-ReadyVoice $target $old
    if ($latest.metadata.uid -cne $voice.metadata.uid -or (Get-TemplateSignature $target) -cne $template -or
        (Get-ClaimSignature) -cne $claim -or (Get-ProtectedSignature) -cne $protected -or
        (Get-ObservationSignature @(Get-Observations $latest)) -cne (Get-ObservationSignature $before) -or
        (Get-DeliveryHash $latest) -cne $delivery) {
        throw 'Voice or protected inventory changed during preflight.'
    }
    Assert-Idle $latest
    $operations = @(
        @{op='test';path='/metadata/uid';value=$ExpectedDeploymentUID},
        @{op='test';path='/metadata/resourceVersion';value=$target.metadata.resourceVersion},
        @{op='test';path='/spec/replicas';value=1},
        @{op='test';path='/spec/strategy/type';value='Recreate'}
    )
    for ($index=0; $index -lt $names.Count; $index++) {
        $base = "/spec/template/spec/containers/$index"
        $operations += @(
            @{op='test';path="$base/name";value=$names[$index]},
            @{op='test';path="$base/image";value=$old},
            @{op='replace';path="$base/image";value=$candidate}
        )
    }
    [IO.File]::WriteAllText($patchFile,($operations | ConvertTo-Json -Depth 5 -Compress))
    Kube patch deployment/voice-switch --type=json --patch-file $patchFile | Out-Host
    Kube rollout status deployment/voice-switch --timeout=65s | Out-Host
    $afterTarget = Get-Target $candidate
    $afterPod = Get-ReadyVoice $afterTarget $candidate
    if ($afterPod.metadata.uid -ceq $voice.metadata.uid -or (Kube get pod $voice.metadata.name --ignore-not-found -o name) -or
        (Get-ClaimSignature) -cne $claim -or (Get-TemplateSignature $afterTarget) -cne $template -or
        (Get-ProtectedSignature) -cne $protected -or (Get-DeliveryHash $afterPod) -cne $delivery -or
        (Get-ObservationSignature @(Get-Observations $afterPod)) -cne (Get-ObservationSignature $before)) {
        throw 'The candidate changed the original template, volume, inventory or journal.'
    }
    Assert-Idle $afterPod
    Write-Output "All three installed containers are Ready on the protected image in Pod $($afterPod.metadata.uid)."
    & (Join-Path $root 'deploy/voice/Test-Voice.ps1') -Observe -Admission -ExpectedDigest $digest
    if (!$?) { throw 'Installed observer and admission verification failed.' }
    Assert-Idle $afterPod
    $records = @(Get-Observations $afterPod)
    $retained = @($records | Select-Object -First $before.Count)
    $added = @($records | Select-Object -Skip $before.Count)
    if ($added.Count -ne 2 -or @($added | Where-Object { $_.state -cne 'closed' -or !$_.parkedAt -or !$_.hangupAt }).Count -or
        (Get-ObservationSignature $retained) -cne (Get-ObservationSignature $before) -or
        (Get-DeliveryHash $afterPod) -cne $delivery -or (Get-ClaimSignature) -cne $claim -or
        (Get-ProtectedSignature) -cne $protected -or
        (Get-ReadyVoice (Get-Target $candidate) $candidate).metadata.uid -cne $afterPod.metadata.uid) {
        throw 'Installed smoke did not preserve the original journal, delivery spool, Pod or dependencies.'
    }
    Write-Output 'PASS. Protected voice installed with callbacks off, the original claim intact, and exactly two expected ordinary journal additions.'
} catch {
    $observed = Kube get deployment voice-switch -o json | ConvertFrom-Json
    $pins = @($observed.spec.template.spec.containers.image | Select-Object -Unique)
    if ($observed.metadata.uid -ceq $ExpectedDeploymentUID -and $pins.Count -eq 1 -and $pins[0] -cin @($old,$candidate)) {
        Write-Output "Fresh API read after failure reports $($pins[0])."
    } else { Write-Output 'Fresh API read could not classify the exact installed voice pin.' }
    throw
} finally {
    if (Test-Path -LiteralPath $patchFile -PathType Leaf) { Remove-Item -LiteralPath $patchFile }
}
