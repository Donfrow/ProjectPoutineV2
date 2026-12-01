[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$k3d = Join-Path $runtime 'k3d.exe'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$dockerBin = 'C:/Program Files/Docker/Docker/resources/bin'
$docker = Join-Path $dockerBin 'docker.exe'
$kubectl = Join-Path $dockerBin 'kubectl.exe'
$cluster = 'projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$context = "k3d-$cluster"
$network = "k3d-$cluster"
$dataVolume = "$cluster-storage"
$server = "k3d-$cluster-server-0"
$tools = "k3d-$cluster-tools"
$apiPort = 26472
$k3dHash = '49d0b9c796f5b8ba6f58a1dd5469e8b7b34bf9b6ce9078633eedb2789680a034'
$nodeImage = 'rancher/k3s:v1.35.10-k3s1@sha256:8262ca99a558dca0c0437443421986480b2359f9118f2371359f88a41514522f'

function Invoke-Docker {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'Docker Desktop Linux command failed.' }
}

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Kubernetes command failed.' }
}

function Get-DefaultConfigFingerprint {
    $path = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $path) { return (Get-FileHash -LiteralPath $path).Hash }
    return 'absent'
}

function Get-OtherDockerMetadata {
    $containers = @(Invoke-Docker ps -aq --no-trunc)
    $result = [ordered]@{
        containers = @()
        networks = @(Invoke-Docker network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $network } | Sort-Object)
        volumes = @(Invoke-Docker volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @($dataVolume, "k3d-$cluster-images") } | Sort-Object)
    }
    if ($containers.Count -gt 0) {
        $result.containers = @(Invoke-Docker inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @containers |
            Where-Object { ($_ -split ' ')[1] -notlike "/k3d-$cluster-*" } | Sort-Object)
    }
    return ($result | ConvertTo-Json -Compress -Depth 5)
}

function New-Password {
    $bytes = New-Object byte[] 32
    $generator = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $generator.GetBytes($bytes) } finally { $generator.Dispose() }
    return ([BitConverter]::ToString($bytes).Replace('-', '').ToLowerInvariant())
}

$endpoint = (& $docker context inspect desktop-linux --format '{{.Endpoints.docker.Host}}')
if ($LASTEXITCODE -ne 0 -or $endpoint -ne 'npipe:////./pipe/dockerDesktopLinuxEngine') {
    throw 'The named Docker Desktop Linux context does not point to the expected local endpoint.'
}
if ((Invoke-Docker info --format '{{.OSType}}') -ne 'linux') { throw 'Expected a Linux Docker engine.' }
$before = Get-OtherDockerMetadata
$defaultConfig = Get-DefaultConfigFingerprint
$env:DOCKER_HOST = $endpoint
Remove-Item Env:DOCKER_CONTEXT -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $runtime | Out-Null
if (!(Test-Path -LiteralPath $k3d)) {
    $download = "$k3d.download"
    Invoke-WebRequest -UseBasicParsing -TimeoutSec 90 -Uri 'https://github.com/k3d-io/k3d/releases/download/v5.9.0/k3d-windows-amd64.exe' -OutFile $download
    if ((Get-FileHash -LiteralPath $download -Algorithm SHA256).Hash -ne $k3dHash) { throw 'k3d download checksum mismatch.' }
    Move-Item -LiteralPath $download -Destination $k3d
}
if ((Get-FileHash -LiteralPath $k3d -Algorithm SHA256).Hash -ne $k3dHash) { throw 'k3d binary checksum mismatch.' }

$nodes = @(Invoke-Docker ps -a --format '{{.Names}}' | Where-Object { $_ -like "k3d-$cluster-*" })
$volumes = @(Invoke-Docker volume ls --format '{{.Name}}')
if ($dataVolume -in $volumes) {
    $storage = (Invoke-Docker volume inspect $dataVolume | ConvertFrom-Json)[0]
    if ($storage.Labels.'projectpoutine.version' -ne 'v2') {
        throw 'The requested V2 storage name is already in use.'
    }
}
if ($nodes.Count -eq 0) {
    if (Test-Path -LiteralPath $kubeconfig) { throw 'V2 kubeconfig exists without its cluster.' }
    if ($network -in @(Invoke-Docker network ls --format '{{.Name}}') -or "k3d-$cluster-images" -in $volumes) {
        throw 'A Docker network or image volume already uses the requested cluster name.'
    }
    if ($dataVolume -in $volumes) { throw 'V2 storage exists without its cluster. Preserve it for explicit recovery.' }
    $bindings = @(Invoke-Docker ps -aq)
    if ($bindings.Count -gt 0 -and
        (Invoke-Docker inspect --format '{{json .HostConfig.PortBindings}}' @bindings |
            Select-String -Pattern ('"HostPort":"' + $apiPort + '"') -Quiet)) {
        throw "Port $apiPort is reserved by an existing Docker container."
    }
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $apiPort)
    try { $listener.Start() } finally { $listener.Stop() }
    Invoke-Docker volume create --label 'projectpoutine.version=v2' $dataVolume | Out-Null
    & $k3d cluster create $cluster --image $nodeImage --servers 1 --agents 0 --no-lb `
        --api-port "127.0.0.1:${apiPort}" --kubeconfig-update-default=false --kubeconfig-switch-context=false `
        --runtime-label 'projectpoutine.version=v2@server:0' --k3s-node-label 'projectpoutine.version=v2@server:0' `
        --volume "${dataVolume}:/var/lib/rancher/k3s/storage@server:0" `
        --k3s-arg '--disable=traefik,servicelb,metrics-server@server:0' --k3s-arg '--secrets-encryption@server:0' `
        --wait --timeout 4m
    if ($LASTEXITCODE -ne 0) { throw 'V2 cluster creation failed. Inspect its resources before retrying.' }
} elseif ($server -notin $nodes -or @($nodes | Where-Object { $_ -notin @($server, $tools) }).Count -gt 0 -or $dataVolume -notin $volumes) {
    throw 'Existing cluster resources do not match the expected standalone V2 layout.'
}

$serverNode = (Invoke-Docker inspect $server | ConvertFrom-Json)[0]
$mount = @($serverNode.Mounts | Where-Object Destination -eq '/var/lib/rancher/k3s/storage')
$binding = $serverNode.HostConfig.PortBindings.'6443/tcp'
if ($serverNode.Config.Labels.'projectpoutine.version' -ne 'v2' -or
    $serverNode.Config.Labels.'k3d.cluster' -ne $cluster -or
    $serverNode.Config.Image -ne $nodeImage -or
    $mount.Count -ne 1 -or $mount[0].Name -ne $dataVolume -or
    $binding.Count -ne 1 -or $binding[0].HostIp -ne '127.0.0.1' -or $binding[0].HostPort -ne "$apiPort" -or
    @($serverNode.NetworkSettings.Networks.PSObject.Properties.Name).Count -ne 1 -or
    $serverNode.NetworkSettings.Networks.PSObject.Properties.Name -ne $network) {
    throw 'The V2 node did not pass ownership, mount, network, and loopback binding checks.'
}
if (!$serverNode.State.Running) {
    & $k3d cluster start $cluster --wait --timeout 2m
    if ($LASTEXITCODE -ne 0) { throw 'V2 cluster start failed.' }
}

$config = & $k3d kubeconfig get $cluster
if ($LASTEXITCODE -ne 0) { throw 'Could not obtain the V2 kubeconfig.' }
if (!(Test-Path -LiteralPath $kubeconfig)) { New-Item -ItemType File -Path $kubeconfig | Out-Null }
$accountSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
& icacls.exe $kubeconfig /inheritance:r /grant:r "*${accountSid}:(F)" '*S-1-5-18:(F)' '*S-1-5-32-544:(F)' | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Could not restrict permissions on the V2 kubeconfig.' }
$config | Set-Content -LiteralPath $kubeconfig -Encoding ascii
if ((Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne "https://127.0.0.1:$apiPort") {
    throw 'V2 kubeconfig is not using the expected loopback API.'
}
Invoke-Kube wait --for=condition=Ready "node/$server" --timeout=150s
if ((Invoke-Kube get node $server -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Kubernetes node ownership could not be verified.'
}
$existing = Invoke-Kube get namespace $namespace --ignore-not-found -o name
if ($existing -and (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'The Kubernetes namespace is not marked as V2.'
}
Invoke-Kube apply -f (Join-Path $PSScriptRoot 'foundation.yaml')
$secret = Invoke-Kube -n $namespace get secret foundation-auth --ignore-not-found -o name
if (!$secret) {
    $pg = New-Password
    $redis = New-Password
    $nats = New-Password
    $data = @{
        'postgres-password' = $pg
        'redis-password' = $redis
        'nats-password' = $nats
        'redis.conf' = "bind 0.0.0.0`nprotected-mode yes`ndir /data`nappendonly yes`nappendfsync always`nmaxmemory 128mb`nmaxmemory-policy noeviction`nrequirepass $redis`n"
        'nats.conf' = "listen: 0.0.0.0:4222`nhttp: 127.0.0.1:8222`nauthorization { users = [{user: foundation, password: $nats}] }`njetstream { store_dir: /data, max_mem_store: 48MB, max_file_store: 1GB }`n"
    }
    $manifest = @{ apiVersion = 'v1'; kind = 'Secret'; metadata = @{ name = 'foundation-auth'; namespace = $namespace }; stringData = $data }
    $manifest | ConvertTo-Json -Compress -Depth 5 | & $kubectl --kubeconfig $kubeconfig --context $context create -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not create V2-only credentials.' }
}

foreach ($service in @('postgres', 'redis', 'jetstream')) {
    Invoke-Kube -n $namespace rollout status "statefulset/$service" --timeout=210s
}
$helperName = Invoke-Docker ps --filter "name=^/$tools$" --format '{{.Names}}'
if ($helperName -eq $tools) {
    $helper = (Invoke-Docker inspect $tools | ConvertFrom-Json)[0]
    if ($helper.Config.Labels.'k3d.cluster' -ne $cluster -or $helper.Config.Labels.app -ne 'k3d') {
        throw 'The running k3d helper is not owned by V2.'
    }
    Invoke-Docker stop $tools | Out-Null
}
Invoke-Kube -n $namespace get 'pods,pvc,svc' -o wide
if ((Get-OtherDockerMetadata) -ne $before -or (Get-DefaultConfigFingerprint) -ne $defaultConfig) {
    throw 'Docker resources outside V2 or the default Kubernetes configuration changed during startup.'
}
Write-Output 'V2 foundation ready. Non-V2 Docker inventory and default Kubernetes configuration match the baseline.'
