[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubeconfig = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$dockerBin = 'C:/Program Files/Docker/Docker/resources/bin'
$docker = Join-Path $dockerBin 'docker.exe'
$kubectl = Join-Path $dockerBin 'kubectl.exe'
$cluster = 'projectpoutine-v2-dev'
$context = "k3d-$cluster"
$server = "$context-server-0"
$namespace = 'projectpoutine-v2'
$secretName = 'platform-matcher-redis'
$kube = @('--kubeconfig', $kubeconfig, '--context', $context)
$inV2 = $kube + @('-n', $namespace)
$utf8 = [Text.Encoding]::UTF8

function Invoke-Docker {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Docker command failed.' }
}

function Invoke-Kube {
    & $kubectl @kube --request-timeout=45s @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Kubernetes command failed.' }
}

function Get-OtherDockerMetadata {
    $containers = @(Invoke-Docker ps -aq --no-trunc)
    $inventory = [ordered]@{
        containers = @()
        networks = @(Invoke-Docker network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-Docker volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @("$cluster-storage", "$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($containers.Count -gt 0) {
        $inventory.containers = @(Invoke-Docker inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @containers |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) {
        $inventory.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash
    }
    return ($inventory | ConvertTo-Json -Compress -Depth 5)
}

function Get-RedisRuntime {
    $stateful = Invoke-Kube -n $namespace get statefulset redis -o json | ConvertFrom-Json
    $pod = Invoke-Kube -n $namespace get pod redis-0 -o json | ConvertFrom-Json
    $claim = Invoke-Kube -n $namespace get pvc data-redis-0 -o json | ConvertFrom-Json
    $svc = Invoke-Kube -n $namespace get service redis -o json | ConvertFrom-Json
    $container = $pod.spec.containers[0]
    $config = @($pod.spec.volumes | Where-Object { $_.name -eq 'config' })
    $data = @($pod.spec.volumes | Where-Object { $_.name -eq 'data' })
    $owner = @($pod.metadata.ownerReferences | Where-Object { $_.kind -eq 'StatefulSet' -and $_.name -eq 'redis' })
    if ($owner.Count -ne 1 -or $owner[0].uid -ne $stateful.metadata.uid -or $stateful.spec.replicas -ne 1 -or
        $pod.spec.nodeName -ne $server -or $pod.metadata.labels.'app.kubernetes.io/component' -ne 'foundation-data' -or
        $container.name -ne 'redis' -or $container.args -notcontains '/config/redis.conf' -or
        $config.Count -ne 1 -or $config[0].secret.secretName -ne 'foundation-auth' -or
        $data.Count -ne 1 -or $data[0].persistentVolumeClaim.claimName -ne 'data-redis-0' -or
        $claim.status.phase -ne 'Bound' -or !$claim.spec.volumeName -or
        $svc.spec.type -ne 'ClusterIP' -or $svc.spec.externalIPs -or $svc.spec.selector.'app.kubernetes.io/name' -ne 'redis' -or
        @($svc.spec.ports).Count -ne 1 -or $svc.spec.ports[0].port -ne 6379 -or
        !$pod.status.containerStatuses[0].ready) {
        throw 'V2 Redis workload, private service, configuration or storage could not be confirmed.'
    }
    return [pscustomobject]@{ Stateful = $stateful.metadata.uid; Claim = "$($claim.metadata.uid)|$($claim.spec.volumeName)" }
}

function New-MatcherPassword {
    $bytes = New-Object byte[] 32
    $generator = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $generator.GetBytes($bytes) } finally { $generator.Dispose() }
    return [BitConverter]::ToString($bytes).Replace('-', '').ToLowerInvariant()
}

function Get-SecretText {
    param([string] $Value)
    return $utf8.GetString([Convert]::FromBase64String($Value))
}

function Set-RedisConfig {
    param([string] $Expected, [string] $Replacement)
    $foundation = Invoke-Kube -n $namespace get secret foundation-auth -o json | ConvertFrom-Json
    if ($foundation.data.'redis.conf' -cne $Expected) { throw 'V2 Redis configuration changed during setup.' }
    $foundation.data.'redis.conf' = $Replacement
    $foundation | ConvertTo-Json -Compress -Depth 12 |
        & $kubectl @inV2 --request-timeout=45s replace -f - 2>$null | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not update the V2 Redis configuration.' }
}

function Restart-Redis {
    Invoke-Kube -n $namespace rollout restart statefulset/redis | Out-Null
    & $kubectl @inV2 --request-timeout=165s rollout status statefulset/redis --timeout=150s | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'V2 Redis did not return to Ready.' }
}

function Confirm-RedisStorage {
    param($Before)
    $after = Get-RedisRuntime
    if ($Before.Stateful -ne $after.Stateful -or $Before.Claim -ne $after.Claim) {
        throw 'The V2 Redis controller or persistent volume claim changed.'
    }
}

function Confirm-MatcherAccess {
    param([string] $Password)
    $probe = @'
test "$(redis-cli --raw ping)" = PONG || exit 31
REDISCLI_AUTH='MATCHER_CREDENTIAL'
export REDISCLI_AUTH
test "$(redis-cli --user v2_matcher --raw PING)" = PONG || exit 32
key="poutine:v2:match:installer:$(cat /proc/sys/kernel/random/uuid)"
test "$(redis-cli --user v2_matcher --raw EVAL "return redis.call('SET', KEYS[1], 'probe', 'PX', '1000')" 1 "$key")" = OK || exit 33
case "$(redis-cli --user v2_matcher --raw GET "$key" 2>&1)" in
    NOPERM*) ;;
    *) exit 34 ;;
esac
case "$(redis-cli --user v2_matcher --raw SET "poutine:v2:matcher-installer-test" probe PX 1000 2>&1)" in
    NOPERM*) ;;
    *) exit 35 ;;
esac
case "$(redis-cli --user v2_matcher --raw CONFIG GET dir 2>&1)" in
    NOPERM*) ;;
    *) exit 36 ;;
esac
exit 0 #
'@
    $script = $probe.Replace(([string][char]13 + [char]10), [string][char]10).Replace('MATCHER_CREDENTIAL', $Password)
    $script | & $kubectl @inV2 --request-timeout=30s exec -i redis-0 '--' sh -se | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'V2 Redis matcher authentication or restricted ACL verification failed.' }
}

function Install-MatcherNetwork {
    foreach ($name in @('platform-matcher-redis-egress', 'platform-matcher-redis-ingress')) {
        $existing = Invoke-Kube -n $namespace get networkpolicy $name --ignore-not-found -o json
        if ($existing -and ($existing | ConvertFrom-Json).metadata.labels.'projectpoutine.version' -ne 'v2') {
            throw 'An existing matcher policy is outside V2 ownership.'
        }
    }
    @'
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: platform-matcher-redis-egress
  namespace: projectpoutine-v2
  labels: {projectpoutine.version: v2}
spec:
  podSelector:
    matchLabels: {app.kubernetes.io/name: platform-tenant, projectpoutine.version: v2}
  policyTypes: [Egress]
  egress:
    - to:
        - podSelector:
            matchLabels: {app.kubernetes.io/name: redis, app.kubernetes.io/component: foundation-data}
      ports:
        - {protocol: TCP, port: 6379}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: platform-matcher-redis-ingress
  namespace: projectpoutine-v2
  labels: {projectpoutine.version: v2}
spec:
  podSelector:
    matchLabels: {app.kubernetes.io/name: redis, app.kubernetes.io/component: foundation-data}
  policyTypes: [Ingress]
  ingress:
    - from:
        - podSelector:
            matchLabels: {app.kubernetes.io/name: platform-tenant, projectpoutine.version: v2}
      ports:
        - {protocol: TCP, port: 6379}
'@ | & $kubectl @inV2 --request-timeout=45s apply --server-side --field-manager=projectpoutine-v2-matcher -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not install the V2 matcher network policies.' }
}

if (!(Test-Path -LiteralPath $kubeconfig) -or
    (Invoke-Docker context inspect desktop-linux --format '{{.Endpoints.docker.Host}}') -ne 'npipe:////./pipe/dockerDesktopLinuxEngine' -or
    (Invoke-Docker info --format '{{.OSType}}') -ne 'linux' -or
    (Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472') {
    throw 'The dedicated V2 Docker and Kubernetes endpoints could not be verified.'
}
$node = (Invoke-Docker inspect $server | ConvertFrom-Json)[0]
$binding = $node.HostConfig.PortBindings.'6443/tcp'
if (!$node.State.Running -or $node.Config.Labels.'projectpoutine.version' -ne 'v2' -or
    $node.Config.Labels.'k3d.cluster' -ne $cluster -or $binding.Count -ne 1 -or
    $binding[0].HostIp -ne '127.0.0.1' -or $binding[0].HostPort -ne '26472' -or
    @($node.NetworkSettings.Networks.PSObject.Properties.Name).Count -ne 1 -or
    $node.NetworkSettings.Networks.PSObject.Properties.Name -ne $context -or
    (Invoke-Kube get node $server -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'The Docker node or Kubernetes namespace does not belong to V2.'
}

$otherDocker = Get-OtherDockerMetadata
$redis = Get-RedisRuntime
$replaced = $false
try {
    $foundation = Invoke-Kube -n $namespace get secret foundation-auth -o json | ConvertFrom-Json
    $original = $foundation.data.'redis.conf'
    $config = Get-SecretText $original
    $defaultPassword = Get-SecretText $foundation.data.'redis-password'
    $requirepass = [regex]::Matches($config, '(?m)^requirepass ([a-f0-9]{64})\r?$')
    if ($requirepass.Count -ne 1 -or $requirepass[0].Groups[1].Value -cne $defaultPassword) {
        throw 'The original V2 Redis authentication does not match the foundation credential.'
    }
    $userLines = [regex]::Matches($config, '(?im)^[ \t]*user[ \t]+v2_matcher(?:[ \t]+[^\r\n]*)?\r?$')
    if ($userLines.Count -gt 1) { throw 'The V2 Redis configuration has duplicate matcher ACLs.' }

    $existing = Invoke-Kube -n $namespace get secret $secretName --ignore-not-found -o json
    if ($existing) {
        $secret = $existing | ConvertFrom-Json
        if ($secret.metadata.labels.'projectpoutine.version' -ne 'v2' -or $secret.type -ne 'Opaque') {
            throw 'The existing matcher credential is outside V2 ownership.'
        }
        $password = Get-SecretText $secret.data.password
        if ($password -cnotmatch '^[a-f0-9]{64}$') { throw 'The V2 matcher credential is malformed.' }
    } else {
        if ($userLines.Count) { throw 'The matcher ACL exists without its V2 credential.' }
        $password = New-MatcherPassword
        @{
            apiVersion = 'v1'; kind = 'Secret'; type = 'Opaque'
            metadata = @{ namespace = $namespace; name = $secretName; labels = @{ 'projectpoutine.version' = 'v2' } }
            data = @{ password = [Convert]::ToBase64String($utf8.GetBytes($password)) }
        } | ConvertTo-Json -Compress -Depth 6 |
            & $kubectl @inV2 --request-timeout=45s create -f - 2>$null | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not create the V2 matcher credential.' }
    }

    $sha = [Security.Cryptography.SHA256]::Create()
    try { $hash = [BitConverter]::ToString($sha.ComputeHash($utf8.GetBytes($password))).Replace('-', '').ToLowerInvariant() }
    finally { $sha.Dispose() }
    $acl = "user v2_matcher reset on #$hash ~poutine:v2:match:* +ping +eval +set"
    if ($userLines.Count) {
        if ($userLines[0].Value.Trim() -cne $acl) { throw 'An unmanaged or mismatched V2 matcher ACL already exists.' }
    } else {
        $lf = [string][char]10
        $crlf = [string][char]13 + $lf
        $lineBreak = if ($config.Contains($crlf)) { $crlf } else { $lf }
        $separator = if ($config.EndsWith($lf)) { '' } else { $lineBreak }
        $replacement = [Convert]::ToBase64String($utf8.GetBytes($config + $separator + $acl + $lineBreak))
        Set-RedisConfig $original $replacement
        $replaced = $true
        Restart-Redis
    }
    Confirm-RedisStorage $redis
    Confirm-MatcherAccess $password
    Install-MatcherNetwork
    Write-Output 'V2 Redis matcher authentication and restricted keys verified. Foundation access and storage retained.'
} catch {
    if ($replaced) {
        Set-RedisConfig $replacement $original
        Restart-Redis
        Confirm-RedisStorage $redis
        $restored = Invoke-Kube -n $namespace get secret foundation-auth -o json | ConvertFrom-Json
        if ($restored.data.'redis.conf' -cne $original) { throw 'V2 Redis rollback did not restore the original config.' }
        Write-Output 'Restored and verified the original V2 Redis configuration.'
    }
    throw
} finally {
    if ((Get-OtherDockerMetadata) -ne $otherDocker) { throw 'Non-V2 Docker inventory or the default Kubernetes configuration changed.' }
}
