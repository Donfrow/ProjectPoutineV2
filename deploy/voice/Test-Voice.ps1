[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^sha256:[0-9a-f]{64}$')][string] $ExpectedDigest,
    [switch] $Media,
    [switch] $Observe,
    [switch] $Admission,
    [switch] $RestartVoice,
    [string] $ExpectedOriginalPodUID
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$run = 'voice-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$client = "$run-client"
$canary = "$run-canary"
$image = 'docker.io/library/busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec'
$loadedModules = @('mod_commands','mod_console','mod_dialplan_xml','mod_dptools','mod_event_socket','mod_sofia')
$compiledModules = $loadedModules + 'mod_tone_stream'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes voice QA failed for $($args[0])." }
}

function Invoke-DockerRead {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'Docker inventory could not be verified.' }
}

function Get-ExternalInventory {
    $ids = @(Invoke-DockerRead ps -aq --no-trunc)
    $inventory = [ordered]@{
        containers = @()
        networks = @(Invoke-DockerRead network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-DockerRead volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @('projectpoutine-v2-dev-storage',"$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($ids.Count) {
        $inventory.containers = @(Invoke-DockerRead inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @ids |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) { $inventory.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash }
    return $inventory | ConvertTo-Json -Depth 5 -Compress
}

function Get-Dependencies {
    $pods = Invoke-Kube -n $namespace get pod -o json | ConvertFrom-Json
    $claims = Invoke-Kube -n $namespace get pvc -o json | ConvertFrom-Json
    $identities = @()
    foreach ($name in @('postgres','redis','jetstream','workflow','history-relay','history-projector','platform-system','platform-tenant')) {
        $matched = @($pods.items | Where-Object { $_.metadata.labels.'app.kubernetes.io/name' -eq $name -and !$_.metadata.deletionTimestamp })
        if ($matched.Count -ne 1 -or !$matched[0].status.containerStatuses[0].ready) { throw "$name is not Ready exactly once." }
        $identities += "$name=$($matched[0].metadata.uid):$($matched[0].status.containerStatuses[0].imageID)"
    }
    foreach ($name in @('data-postgres-0','data-redis-0','data-jetstream-0')) {
        $matched = @($claims.items | Where-Object { $_.metadata.name -eq $name -and $_.status.phase -eq 'Bound' })
        if ($matched.Count -ne 1 -or !$matched[0].spec.volumeName) { throw "$name is not bound." }
        $identities += "$name=$($matched[0].metadata.uid):$($matched[0].spec.volumeName)"
    }
    return $identities -join '|'
}

function Invoke-PodScript([string] $Pod, [string] $Script, [string] $Container = 'voice-switch') {
    if ($Pod -in @($client,$canary)) { $Container = 'probe' }
    if ($Container -cnotin @('voice-switch','voice-observer','probe')) { throw 'Unexpected voice QA container.' }
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n") + "`n"))
    $arguments = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec',$Pod,'-c',$Container,'--','sh','-ec',"printf %s $encoded | base64 -d | sh -se")
    $lines = & $kubectl @arguments
    if ($LASTEXITCODE -ne 0) {
        $reason = @($lines | Where-Object {$_ -match '^voice-qa-[a-z-]+$'})
        throw "Voice runtime check failed in $Pod. $($reason -join ' ')"
    }
    return $lines
}

function Get-VoicePod {
    $deployment = Invoke-Kube -n $namespace get deployment voice-switch -o json | ConvertFrom-Json
    $items = (Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items
    $pods = @($items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or $deployment.metadata.namespace -cne $namespace -or
        $deployment.spec.replicas -ne 1 -or $deployment.spec.strategy.type -cne 'Recreate' -or
        $deployment.status.readyReplicas -ne 1 -or $pods.Count -ne 1) {
        throw 'Expected one Ready V2 voice pod.'
    }
    $pod = $pods[0]
    if ($pod.metadata.labels.'projectpoutine.version' -cne 'v2' -or $pod.spec.containers.Count -ne 2 -or
        $pod.spec.hostNetwork -or $pod.spec.hostPID -or $pod.spec.shareProcessNamespace -or
        $pod.spec.automountServiceAccountToken -ne $false -or $pod.metadata.ownerReferences[0].kind -cne 'ReplicaSet') {
        throw 'Voice pod network, scope or process identity is outside the approved fixture.'
    }
    $owner = Invoke-Kube -n $namespace get replicaset $pod.metadata.ownerReferences[0].name -o json | ConvertFrom-Json
    if ($owner.metadata.ownerReferences[0].uid -cne $deployment.metadata.uid) { throw 'Voice pod is not owned by the verified V2 deployment.' }
    foreach ($definition in @(@{Name='voice-switch';UID=65532},@{Name='voice-observer';UID=65533})) {
        $containers = @($pod.spec.containers | Where-Object name -CEQ $definition.Name)
        $statuses = @($pod.status.containerStatuses | Where-Object name -CEQ $definition.Name)
        if ($containers.Count -ne 1 -or $statuses.Count -ne 1 -or !$statuses[0].ready) { throw "Expected one Ready $($definition.Name) container." }
        $container = $containers[0]
        $security = $container.securityContext
        $secretRef = @($container.env | Where-Object name -eq 'ESL_PASSWORD')
        $uid = if ($null -ne $security.runAsUser) { $security.runAsUser } else { $pod.spec.securityContext.runAsUser }
        if ($container.image -cnotlike "*@$ExpectedDigest" -or $statuses[0].imageID -cnotlike "*$ExpectedDigest" -or
            $container.ports -or $uid -ne $definition.UID -or !$security.readOnlyRootFilesystem -or
            $security.allowPrivilegeEscalation -ne $false -or $security.privileged -or
            $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or
            $secretRef.Count -ne 1 -or $secretRef[0].valueFrom.secretKeyRef.name -cne 'voice-switch-esl' -or
            $secretRef[0].valueFrom.secretKeyRef.key -cne 'password') {
            throw "$($definition.Name) image, privileges, ports or secret source did not match."
        }
        $paths = @($container.volumeMounts.mountPath | Sort-Object) -join '|'
        $expected = if ($definition.Name -eq 'voice-switch') { '/voice-config|/voice-runtime' } else { '/voice-ingress-tls|/voice-observations' }
        if ($paths -cne $expected) {
            throw "$($definition.Name) does not have exactly its restricted mounts."
        }
        if ($definition.Name -ceq 'voice-observer') {
            $observationsMount = @($container.volumeMounts | Where-Object mountPath -CEQ '/voice-observations')
            $identityMount = @($container.volumeMounts | Where-Object mountPath -CEQ '/voice-ingress-tls')
            if ($observationsMount.Count -ne 1 -or $observationsMount[0].name -cne 'observations' -or
                $identityMount.Count -ne 1 -or $identityMount[0].name -cne 'ingress-identity' -or !$identityMount[0].readOnly) {
                throw 'Voice observer journal or ingress identity mount did not match.'
            }
        }
    }
    $observations = @($pod.spec.volumes | Where-Object name -CEQ 'observations')
    if ($observations.Count -ne 1 -or $observations[0].persistentVolumeClaim.claimName -cne 'voice-observations') {
        throw 'Voice observer is missing its own V2 persistent claim.'
    }
    $identity = @($pod.spec.volumes | Where-Object name -CEQ 'ingress-identity')
    if ($identity.Count -ne 1 -or $identity[0].secret.secretName -cne 'voice-ingress-client' -or !$identity[0].secret.optional) {
        throw 'Voice observer must use the dedicated V2 ingress identity.'
    }
    return $pod
}

function Get-VoiceClaim {
    $claim = Invoke-Kube -n $namespace get pvc voice-observations -o json | ConvertFrom-Json
    if ($claim.metadata.namespace -cne $namespace -or $claim.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $claim.status.phase -cne 'Bound' -or $claim.spec.storageClassName -cne 'local-path' -or
        ($claim.spec.accessModes -join '|') -cne 'ReadWriteOnce' -or $claim.spec.resources.requests.storage -cne '64Mi' -or !$claim.spec.volumeName) {
        throw 'Expected the isolated V2 voice observation claim to be bound.'
    }
    return "$($claim.metadata.uid):$($claim.spec.volumeName)"
}

function Assert-NoService($Pod) {
    $services = (Invoke-Kube -n $namespace get service -o json | ConvertFrom-Json).items
    foreach ($service in $services) {
        if (!$service.spec.selector) { continue }
        $selectors = @($service.spec.selector.psobject.Properties)
        $matches = @($selectors | Where-Object { $Pod.metadata.labels.($_.Name) -ceq $_.Value })
        if ($selectors.Count -and $matches.Count -eq $selectors.Count) {
            throw 'A Kubernetes Service selects the local-only voice workload.'
        }
    }
    $policies = (Invoke-Kube -n $namespace get networkpolicy -o json | ConvertFrom-Json).items
    $dedicated = @($policies | Where-Object {
        $_.spec.podSelector.matchLabels.'app.kubernetes.io/name' -eq 'voice-switch' -and
        $_.spec.policyTypes -contains 'Ingress' -and $_.spec.policyTypes -contains 'Egress' -and
        !$_.spec.ingress -and !$_.spec.egress
    })
    if (!$dedicated.Count) { throw 'Expected a dedicated default-deny voice ingress and egress policy.' }
    $bridge = @($policies | Where-Object { $_.metadata.name -ceq 'voice-switch-ingress-client' })
    if ($bridge.Count -ne 1) { throw 'Expected exactly one V2 voice ingress client egress policy.' }
    $scope = $bridge[0].spec
    if ($scope.podSelector.matchLabels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        $scope.podSelector.matchLabels.'projectpoutine.version' -cne 'v2' -or ($scope.policyTypes -join '|') -cne 'Egress' -or
        $scope.ingress -or $scope.egress.Count -ne 1 -or $scope.egress[0].to.Count -ne 1 -or $scope.egress[0].ports.Count -ne 1 -or
        $scope.egress[0].to[0].podSelector.matchLabels.'app.kubernetes.io/name' -cne 'platform-tenant' -or
        $scope.egress[0].to[0].podSelector.matchLabels.'projectpoutine.version' -cne 'v2' -or
        $scope.egress[0].to[0].namespaceSelector -or $scope.egress[0].to[0].ipBlock -or
        $scope.egress[0].ports[0].protocol -cne 'TCP' -or $scope.egress[0].ports[0].port -ne 9443 -or $scope.egress[0].ports[0].endPort) {
        throw 'Voice egress must be restricted to the V2 tenant receiver on TCP 9443.'
    }
}

function Get-VoiceConfiguration {
    $settings = Invoke-Kube -n $namespace get configmap/voice-switch networkpolicy/voice-switch networkpolicy/voice-switch-ingress-client -o json | ConvertFrom-Json
    if ($settings.items.Count -ne 3) { throw 'Expected the V2 voice config and network policies.' }
    $settings.items | ForEach-Object { "$($_.metadata.name)=$($_.metadata.uid):$($_.metadata.resourceVersion)" }
}

function Invoke-MediaFixture([string] $PodName, [string] $Path, [string] $Script, [scriptblock] $During, [switch] $ExpectReplacement) {
    if ($PodName -cnotmatch '^voice-switch-[a-z0-9-]+$') { throw 'Unexpected voice pod name.' }
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    # Pass the shell script as an argument so stdin stays available for the binary.
    $command = '"eval \"$(printf %s ' + $encoded + ' | base64 -d)\""'
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $kubectl
    $start.Arguments = "--kubeconfig `"$kubeconfig`" --context $context -n $namespace --request-timeout=55s exec -i $PodName -c voice-switch -- sh -ec $command"
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $process = [Diagnostics.Process]::Start($start)
    try {
        $fixture = [IO.File]::OpenRead($Path)
        try {
            if (!$fixture.CopyToAsync($process.StandardInput.BaseStream).Wait(15000)) { throw 'Timed out streaming the V2 media fixture.' }
        } finally {
            $fixture.Dispose()
            $process.StandardInput.Close()
        }
        if ($During) {
            try { & $During } catch {
                # Let the bounded local SIP client finish its cleanup even if
                # an independent readback or assertion fails.
                [void] $process.WaitForExit(42000)
                throw
            }
        }
        if (!$process.WaitForExit(48000) -or (!$ExpectReplacement -and $process.ExitCode -ne 0)) { throw 'V2 loopback media verification failed.' }
    } finally {
        if (!$process.HasExited) { $process.Kill() }
        $process.Dispose()
    }
}

function Test-LoopbackMedia($Pod, [string] $ExpectedConfig, [string] $Mode = '', [scriptblock] $During, [switch] $ExpectReplacement) {
    if ($Mode -cnotin @('','park-client-bye','park-switch-bye','admission-client-bye','admission-switch-bye')) {
        throw 'Unsupported fixed voice fixture mode.'
    }
    $runtime = Split-Path -Parent $kubeconfig
    $binary = Join-Path $runtime "$run-media"
    $envNames = @('GOOS','GOARCH','CGO_ENABLED','GOCACHE','GOTOOLCHAIN','GOPROXY','GOSUMDB','GOENV','GOWORK','GOFLAGS')
    $previous = @{}
    foreach ($name in $envNames) { $previous[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
    Push-Location -LiteralPath $root
    try {
        $env:GOOS = 'linux'
        $env:GOARCH = 'amd64'
        $env:CGO_ENABLED = '0'
        $env:GOCACHE = Join-Path $runtime 'go-cache'
        $env:GOTOOLCHAIN = 'local'
        $env:GOPROXY = 'off'
        $env:GOSUMDB = 'off'
        $env:GOENV = 'off'
        $env:GOWORK = 'off'
        $env:GOFLAGS = ''
        & go.exe build -trimpath -ldflags '-s -w' -o $binary ./deploy/voice/mediaqa
        if ($LASTEXITCODE -ne 0) { throw 'Could not compile the V2 media fixture.' }
        $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
        $remote = @'
set -eu
test "$(id -u)" = 65532
channel_count() {
  /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch | awk '$2 == "total." {print $1}'
}
test "$(channel_count)" = 0 || { echo 'The local switch must be idle before the media check.' >&2; exit 1; }
umask 077
scratch=$(mktemp -d /voice-runtime/__RUN__-media.XXXXXX)
cleanup() { rm -f "$scratch/fixture"; rmdir "$scratch"; }
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
cat > "$scratch/fixture"
printf '%s  %s\n' __SHA__ "$scratch/fixture" | sha256sum -c --status -
chmod 0700 "$scratch/fixture"
result=0
timeout 34 "$scratch/fixture" __MODE__ || result=$?
for attempt in 1 2 3 4 5; do
  if [ "$(channel_count)" = 0 ]; then exit "$result"; fi
  sleep 1
done
echo 'FreeSWITCH still has an active channel after media verification.' >&2
exit 1
'@
        $remote = $remote.Replace('__SHA__',$sha).Replace('__RUN__',$run).Replace('__MODE__',$Mode)
        $current = Get-VoicePod
        if ($current.metadata.uid -ne $Pod.metadata.uid -or (@(Get-VoiceConfiguration) -join '|') -ne $ExpectedConfig) {
            throw 'Voice pod or its configuration changed before media verification.'
        }
        Assert-NoService $current
        try {
            Invoke-MediaFixture $Pod.metadata.name $binary $remote -During $During -ExpectReplacement:$ExpectReplacement
        } finally {
            if (!$ExpectReplacement) {
                Invoke-PodScript $Pod.metadata.name ('for probe in /voice-runtime/' + $run + '-media.*; do test ! -e "$probe" || exit 1; done') | Out-Null
            }
        }
    } finally {
        Pop-Location
        foreach ($name in $envNames) { [Environment]::SetEnvironmentVariable($name,$previous[$name],'Process') }
        if (Test-Path -LiteralPath $binary) { Remove-Item -LiteralPath $binary }
    }
}

function Get-ObserverSnapshot($Pod) {
    $arguments = @('-n',$namespace,'exec',$Pod.metadata.name,'-c','voice-observer','--','/opt/freeswitch/bin/voicewatch','snapshot')
    $text = @(Invoke-Kube @arguments) -join "`n"
    if ([Text.Encoding]::UTF8.GetByteCount($text) -gt 65536) { throw 'Observer response exceeded its journal bound.' }
    $snapshot = $text | ConvertFrom-Json
    $keys = @('version','connection','authenticatedAt','heartbeatAt','saturated','observations')
    if ($snapshot.version -ne 1 -or $snapshot.connection -cnotin @('listening','disconnected') -or
        $snapshot.observations.Count -gt 128 -or $snapshot.saturated -or
        @($snapshot.PSObject.Properties.Name | Where-Object { $_ -cnotin $keys }).Count) {
        throw 'Unexpected voice observer snapshot or observation retention exhausted.'
    }
    $known = @{}
    foreach ($entry in $snapshot.observations) {
        $key = "$($entry.coreId)/$($entry.legId)"
        $uuid = '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
        if ($entry.coreId -cnotmatch $uuid -or $entry.legId -cnotmatch $uuid -or $known.ContainsKey($key) -or
            $entry.state -cnotin @('open','closed','interrupted','unmatched') -or
            @($entry.PSObject.Properties.Name | Where-Object { $_ -cnotin @('coreId','legId','state','parkedAt','hangupAt') }).Count) {
            throw 'Observer exposed an unexpected field, duplicated a leg or accepted an invalid key.'
        }
        $known[$key] = $true
    }
    return $snapshot
}

function Test-ObserverRuntime($Pod) {
    $script = @'
set -eu
test "$(id -u)" = 65533
test "$(awk '/^Uid:/ {print $2}' /proc/1/status)" = 65533
test "$(awk '/^CapEff:/ {print $2}' /proc/1/status)" = 0000000000000000
awk '$2 == "/" && $4 ~ /^ro(,|$)/ {found=1} END {exit !found}' /proc/mounts
awk '$2 == "/voice-observations" && $4 ~ /^rw(,|$)/ {found=1} $2 == "/voice-runtime" || $2 == "/voice-config" {wrong=1} END {exit (!found || wrong)}' /proc/mounts
awk '$2 == "/voice-ingress-tls" && $4 ~ /^ro(,|$)/ {found=1} END {exit !found}' /proc/mounts
awk '$4 == "0A" && $2 != "0100007F:1F55" && $2 != "0100007F:13C4" {wrong=1} END {exit wrong}' /proc/net/tcp
if [ -r /proc/net/tcp6 ]; then
  awk '$4 == "0A" {wrong=1} END {exit wrong}' /proc/net/tcp6
fi
/opt/freeswitch/bin/voicewatch health
'@
    Invoke-PodScript $Pod.metadata.name $script voice-observer | Out-Null
    $snapshot = Get-ObserverSnapshot $Pod
    if ($snapshot.connection -cne 'listening' -or !$snapshot.authenticatedAt -or @($snapshot.observations | Where-Object state -CEQ 'open').Count) {
        throw 'Expected a healthy authenticated observer and no previous open fixture leg.'
    }
    Write-Output 'The observer has no added TCP listener, runs as UID 65533 and reads its own persistent journal.'
}

function Get-ObservationSignatures($Snapshot) {
    return ConvertTo-Json -Compress -Depth 6 -InputObject @($Snapshot.observations)
}

function Get-NewObservations($Prior, $Current) {
    $known = @{}
    foreach ($row in $Prior.observations) { $known["$($row.coreId)/$($row.legId)"] = $true }
    foreach ($row in $Current.observations) {
        if (!$known.ContainsKey("$($row.coreId)/$($row.legId)")) { $row }
    }
}

function Assert-RealParkLeg($Pod, $Row) {
    $script = @'
set -eu
api() { /opt/freeswitch/bin/fs_cli -n -x "$1" voice-switch; }
test "$(api 'uuid_exists __LEG__')" = true || { echo voice-qa-park-leg; exit 1; }
test "$(api 'uuid_getvar __LEG__ poutine_voice_observer')" = v2-park || { echo voice-qa-park-marker; exit 1; }
snapshot="$(api 'uuid_dump __LEG__')"
printf '%s\n' "$snapshot" | awk -F': ' '
  $1=="Core-UUID" && $2=="__CORE__" {core=1}
  $1=="Unique-ID" && $2=="__LEG__" {leg=1}
  $1=="Caller-Destination-Number" && $2=="7002" {dest=1}
  $1=="Caller-Context" && $2=="voice-switch" {ctx=1}
  $1=="Call-Direction" && $2=="inbound" {inbound=1}
  END {exit !(core && leg && dest && ctx && inbound)}' || { echo voice-qa-park-identity; exit 1; }
'@
    $uuid = '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
    if ($Row.coreId -cnotmatch $uuid -or $Row.legId -cnotmatch $uuid) { throw 'Unexpected Park row identity.' }
    Invoke-PodScript $Pod.metadata.name $script.Replace('__CORE__',$Row.coreId).Replace('__LEG__',$Row.legId) | Out-Null
}

function Wait-NewPark($Pod, $Prior) {
    for ($attempt = 0; $attempt -lt 12; $attempt++) {
        $snapshot = Get-ObserverSnapshot $Pod
        $rows = @(Get-NewObservations $Prior $snapshot)
        if ($rows.Count -gt 0) {
            if ($rows.Count -ne 1 -or $rows[0].state -cne 'open' -or !$rows[0].parkedAt -or $rows[0].hangupAt) {
                throw 'Expected exactly one new open Park row while the local 7002 dialog was live.'
            }
            Assert-RealParkLeg $Pod $rows[0]
            return $rows[0]
        }
        Start-Sleep -Milliseconds 230
    }
    throw 'The real loopback call did not yield an observed Park record.'
}

function Confirm-ParkState($Pod, $Prior, $Open, [string] $State) {
    for ($attempt = 0; $attempt -lt 12; $attempt++) {
        $snapshot = Get-ObserverSnapshot $Pod
        $added = @(Get-NewObservations $Prior $snapshot)
        if ($added.Count -ne 1 -or $added[0].coreId -cne $Open.coreId -or $added[0].legId -cne $Open.legId -or
            $added[0].parkedAt -cne $Open.parkedAt) {
            throw 'The original Park row was lost or duplicated after the fixture.'
        }
        if ($added[0].state -ceq $State) {
            if (($State -eq 'closed' -and (!$added[0].hangupAt -or [DateTimeOffset] $added[0].hangupAt -lt [DateTimeOffset] $added[0].parkedAt)) -or
                ($State -eq 'interrupted' -and $added[0].hangupAt)) {
                throw 'Park completion did not preserve actual terminal evidence.'
            }
            $retained = [pscustomobject] @{ observations = @($snapshot.observations | Where-Object { $_.coreId -cne $Open.coreId -or $_.legId -cne $Open.legId }) }
            if ((Get-ObservationSignatures $retained) -cne (Get-ObservationSignatures $Prior)) { throw 'Previously persisted observation rows changed.' }
            return $snapshot
        }
        Start-Sleep -Milliseconds 230
    }
    throw "Original Park row did not become $State."
}

function Test-ParkedObservation($Pod, [string] $ExpectedConfig, [string] $ExpectedClaim) {
    $prior = Get-ObserverSnapshot $Pod
    if ($prior.observations.Count -gt 124) { throw 'Too few journal slots remain for independent fixtures.' }
    Test-LoopbackMedia $Pod $ExpectedConfig
    if ((Get-ObservationSignatures (Get-ObserverSnapshot $Pod)) -cne (Get-ObservationSignatures $prior)) {
        throw 'The ordinary 7001 echo dialogs must never affect the observer journal.'
    }
    Write-Output 'Verified 7001 echo is unchanged and excluded from observation.'
    foreach ($mode in @('park-client-bye','park-switch-bye')) {
        $progress = @{ open = $null }
        $during = { $progress.open = Wait-NewPark $Pod $prior }
        Test-LoopbackMedia $Pod $ExpectedConfig $mode $during
        if (!$progress.open) { throw 'Live observation evidence was not captured.' }
        $prior = Confirm-ParkState $Pod $prior $progress.open closed
    }
    Write-Output 'Two actual 7002 calls recorded same-leg PARK and HANGUP exactly once, with no added journal fields.'
    if (!$RestartVoice) { return }
    $progress = @{ open = $null; updatedPod = $null }
    $during = {
        $progress.open = Wait-NewPark $Pod $prior
        $current = Get-VoicePod
        if ($current.metadata.uid -cne $Pod.metadata.uid -or $current.metadata.uid -cne $ExpectedOriginalPodUID -or
            (Get-VoiceClaim) -cne $ExpectedClaim -or (@(Get-VoiceConfiguration) -join '|') -cne $ExpectedConfig) {
            throw 'Exact voice target pod, claim or configuration changed before the requested recreation.'
        }
        Write-Output "Recreating the verified V2 voice pod $($Pod.metadata.uid) during its own synthetic parked call."
        Invoke-Kube -n $namespace rollout restart deployment/voice-switch | Out-Null
        $script:voiceRestartBegan = $true
        Invoke-Kube -n $namespace rollout status deployment/voice-switch --timeout=85s | Out-Null
        $progress.updatedPod = Get-VoicePod
        if ($progress.updatedPod.metadata.uid -ceq $Pod.metadata.uid) { throw 'Expected a replacement V2 voice pod.' }
    }
    Test-LoopbackMedia $Pod $ExpectedConfig 'park-switch-bye' $during -ExpectReplacement
    if (!$progress.updatedPod -or !$progress.open) { throw 'Single scoped voice recreation evidence did not complete.' }
    Confirm-ParkState $progress.updatedPod $prior $progress.open interrupted | Out-Null
    Test-ObserverRuntime $progress.updatedPod
    Write-Output "V2 voice pod $($progress.updatedPod.metadata.uid) retained prior terminal rows and interrupted its open observation without inventing hangup."
}

function Test-FreeSwitchRuntime($Pod) {
    $script = @'
set -eu
test "$(id -u)" = 65532
test "$(awk '/^Uid:/ {print $2}' /proc/1/status)" = 65532
test "$(awk '/^CapEff:/ {print $2}' /proc/1/status)" = 0000000000000000
awk '$2 == "/" && $4 ~ /^ro(,|$)/ {found=1} END {exit !found}' /proc/mounts
test -n "$ESL_PASSWORD" && test "$ESL_PASSWORD" != ClueCon
cli="$(command -v fs_cli || true)"
if [ -z "$cli" ]; then
    for path in /opt/freeswitch/bin/fs_cli /usr/local/freeswitch/bin/fs_cli /usr/bin/fs_cli; do
        if [ -x "$path" ]; then cli="$path"; break; fi
    done
fi
test -n "$cli"
api() { "$cli" -n -x "$1" voice-switch; }
status="$(api status 2>/dev/null)"
if ! printf '%s' "$status" | grep -Eq 'FreeSWITCH.*1\.11\.4'; then echo voice-qa-status-version; exit 24; fi
bash -se <<'AUTH'
probe() (
    local kind="$1"
    local credential="$2"
    exec 3<>/dev/tcp/127.0.0.1/8021
    IFS= read -r -t 2 challenge <&3
    [[ "$challenge" == *auth/request* ]]
    IFS= read -r -t 2 blank <&3
    printf 'auth %s\n\n' "$credential" >&3
    for i in 1 2 3 4; do
        IFS= read -r -t 2 line <&3 || exit 1
        if [[ "$line" == *Reply-Text:* ]]; then
            if [[ "$kind" == correct ]]; then [[ "$line" == *"+OK accepted"* ]];
            else [[ "$line" == *"-ERR"* && "$line" != *"+OK accepted"* ]]; fi
            exit
        fi
    done
    exit 1
)
probe invalid ClueCon
probe correct "$ESL_PASSWORD"
AUTH
moddir=/opt/freeswitch/mod
test -d "$moddir"
for module in "$moddir"/mod_*.so; do
    test -f "$module"
    name="$(basename "$module" .so)"
    printf 'compiled:%s\n' "$name"
    loaded="$(api "module_exists $name" 2>/dev/null)"
    case "$loaded" in
        true) printf 'loaded:%s\n' "$name" ;;
        false) ;;
        *) echo voice-qa-module-readback; exit 27 ;;
    esac
done
if [ -r /proc/1/maps ]; then
    grep -oE '/opt/freeswitch/mod/mod_[A-Za-z0-9_]+\.so' /proc/1/maps |
        sed -E 's|.*/(mod_[A-Za-z0-9_]+)\.so|mapped:\1|' | sort -u
fi
if find /opt/freeswitch -type f | grep -Eqi '/(mod_signalwire|mod_verto|libsignalwire|libks)'; then
    echo voice-qa-hosted-artifact
    exit 26
fi
test -f /voice-config/freeswitch.xml
if grep -Eqi '<gateway([[:space:]>]|s>)|stun:|turn:|mod_signalwire|mod_verto' /voice-config/freeswitch.xml; then
    echo voice-qa-external-config
    exit 28
fi
grep -q 'name="disable-register" value="true"' /voice-config/freeswitch.xml
soft="$(api 'sofia status' 2>/dev/null)"
printf '%s\n' "$soft" | grep -Eqi 'voice-switch[[:space:]].*RUNNING'
if printf '%s\n' "$soft" | grep -Eqi '[[:space:]]gateway[[:space:]]'; then
    echo voice-qa-gateway-detected
    exit 29
fi
awk '$4 == "0A" && $2 == "0100007F:1F55" {found=1} END {exit !found}' /proc/net/tcp
awk '$2 == "0100007F:13C4" {found=1} END {exit !found}' /proc/net/udp
for table in /proc/net/tcp /proc/net/udp; do
    awk '$2 ~ /:(1F55|13C4)$/ && $2 !~ /^0100007F:/ {bad=1} END {exit bad}' "$table"
done
for table in /proc/net/tcp6 /proc/net/udp6; do
    if [ -r "$table" ]; then
        awk '$2 ~ /:(1F55|13C4)$/ {bad=1} END {exit bad}' "$table"
    fi
done
echo loopback-and-auth-ok
'@
    $result = @(Invoke-PodScript $Pod.metadata.name $script)
    foreach ($prefix in @('loaded:','compiled:')) {
        $names = @($result | Where-Object { $_.StartsWith($prefix) } |
            ForEach-Object { $_.Substring($prefix.Length) } | Sort-Object -Unique)
        $expected = if ($prefix -eq 'loaded:') { $loadedModules } else { $compiledModules }
        if (($names -join ',') -cne (($expected | Sort-Object) -join ',')) {
            throw "$prefix module allowlist mismatch. Observed $($names -join ', ')."
        }
    }
    $mapped = @($result | Where-Object { $_.StartsWith('mapped:') } |
        ForEach-Object { $_.Substring(7) } | Sort-Object -Unique)
    if ($mapped.Count -gt 0 -and ($mapped -join ',') -cne (($loadedModules | Sort-Object) -join ',')) {
        throw 'Mapped FreeSWITCH modules differ from the runtime allowlist.'
    }
    if ($result -notcontains 'loopback-and-auth-ok') { throw 'Actual IPv4 loopback and ESL auth checks did not complete.' }
    Write-Output 'FreeSWITCH 1.11.4, exact module lists, non-root UID, correct/bad ESL auth and IPv4 loopback sockets passed.'
}

function New-ProbePod([string] $Name, [string] $Role, [string[]] $Command) {
    return @{
        apiVersion='v1';kind='Pod';metadata=@{name=$Name;namespace=$namespace;labels=@{'qa-voice'=$run;'qa-role'=$Role}}
        spec=@{automountServiceAccountToken=$false;restartPolicy='Never';terminationGracePeriodSeconds=3;containers=@(
            @{name='probe';image=$image;imagePullPolicy='IfNotPresent';command=$Command}
        )}
    }
}

function Test-Canary($Pod) {
    $whichClient = @{matchLabels=@{'qa-voice'=$run;'qa-role'='client'}}
    $whichCanary = @{matchLabels=@{'qa-voice'=$run;'qa-role'='canary'}}
    $whichVoice = @{matchLabels=@{'app.kubernetes.io/name'='voice-switch'}}
    $fixture = @{
        apiVersion='v1';kind='List';items=@(
            (New-ProbePod $client client @('sleep','100'))
            (New-ProbePod $canary canary @('sh','-ec','mkdir -p /tmp/www; echo voice-qa-canary > /tmp/www/index.html; exec httpd -f -p 8080 -h /tmp/www'))
            @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name=$client;namespace=$namespace;labels=@{'qa-voice'=$run}}
              spec=@{podSelector=$whichClient;policyTypes=@('Egress');egress=@(
                @{to=@(@{podSelector=$whichCanary});ports=@(@{protocol='TCP';port=8080})}
                @{to=@(@{podSelector=$whichVoice});ports=@(@{protocol='TCP';port=8021})}
              )}}
            @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name=$canary;namespace=$namespace;labels=@{'qa-voice'=$run}}
              spec=@{podSelector=$whichCanary;policyTypes=@('Ingress');ingress=@(
                @{from=@(@{podSelector=$whichClient},@{podSelector=$whichVoice});ports=@(@{protocol='TCP';port=8080})}
              )}}
        )
    }
    try {
        $fixture | ConvertTo-Json -Compress -Depth 20 |
            & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace create -f -
        if ($LASTEXITCODE -ne 0) { throw 'Could not create isolated canary controls.' }
        Invoke-Kube -n $namespace wait --for=condition=Ready "pod/$client" "pod/$canary" --timeout=65s
        $canaryIP = Invoke-Kube -n $namespace get pod $canary -o 'jsonpath={.status.podIP}'
        $voiceIP = $Pod.status.podIP
        foreach ($address in @($canaryIP,$voiceIP)) {
            if ($address -notmatch '^\d{1,3}(\.\d{1,3}){3}$') { throw 'Expected numeric isolated V2 IPv4 addresses.' }
        }
        $positive = @'
for attempt in 1 2 3 4 5; do
    if [ "$(wget -qO- -T 2 http://VOICE_QA_CANARY:8080/ || true)" = voice-qa-canary ]; then exit 0; fi
    sleep 1
done
echo voice-qa-canary-unreachable
exit 30
'@
        Invoke-PodScript $client $positive.Replace('VOICE_QA_CANARY',$canaryIP)
        Invoke-PodScript $client "if nc -w 2 $voiceIP 8021 </dev/null >/dev/null 2>&1; then exit 31; fi"
        $egress = @'
command -v bash >/dev/null
if timeout 3 bash -c 'exec 3<>/dev/tcp/VOICE_QA_CANARY/8080' >/dev/null 2>&1; then exit 32; fi
echo canary-denied
'@
        if ((Invoke-PodScript $Pod.metadata.name $egress.Replace('VOICE_QA_CANARY',$canaryIP)) -ne 'canary-denied') {
            throw 'Expected actual switch egress to fail against the controlled canary.'
        }
        Write-Output 'Canary positive control passed. Switch egress and direct non-loopback ESL reachability were denied.'
    } finally {
        Invoke-Kube -n $namespace delete 'pod,networkpolicy' -l "qa-voice=$run" --ignore-not-found --timeout=50s
    }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to verify voice outside the V2 local cluster.'
}
$before = Get-ExternalInventory
$foundation = Get-Dependencies
$voice = Get-VoicePod
if ($RestartVoice -and (!$Observe -or !$ExpectedOriginalPodUID -or $ExpectedOriginalPodUID -cne $voice.metadata.uid)) {
    throw 'A voice recreation requires -Observe and the independently checked exact original V2 voice pod UID.'
}
Assert-NoService $voice
$voiceConfig = @(Get-VoiceConfiguration) -join '|'
$voiceClaim = Get-VoiceClaim
$voiceRestartBegan = $false
try {
    Test-FreeSwitchRuntime $voice
    Test-ObserverRuntime $voice
    Test-Canary $voice
    if ($Observe) {
        Test-ParkedObservation $voice $voiceConfig $voiceClaim
    } elseif ($Media) {
        Test-LoopbackMedia $voice $voiceConfig
    }
    if ($Admission) {
        $fixtureVoice = if ($RestartVoice) { Get-VoicePod } else { $voice }
        Test-LoopbackMedia $fixtureVoice $voiceConfig 'admission-client-bye'
        Test-LoopbackMedia $fixtureVoice $voiceConfig 'admission-switch-bye'
    }
} finally {
    $after = Get-VoicePod
    Assert-NoService $after
    if (($after.metadata.uid -cne $voice.metadata.uid) -ne $voiceRestartBegan -or (Get-VoiceClaim) -cne $voiceClaim -or
        (@(Get-VoiceConfiguration) -join '|') -ne $voiceConfig -or
        (Get-ExternalInventory) -ne $before -or (Get-Dependencies) -ne $foundation) {
        throw 'Unexpected voice pod, PVC, configuration, V1 inventory, kubeconfig or protected foundation identity change during QA.'
    }
}
Write-Output 'Local FreeSWITCH readiness, runtime isolation and unchanged V1/dependencies passed.'
