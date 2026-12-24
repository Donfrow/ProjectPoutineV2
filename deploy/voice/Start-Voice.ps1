[CmdletBinding()]
param([switch] $BuildOnly)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$dockerBin = 'C:/Program Files/Docker/Docker/resources/bin'
$docker = Join-Path $dockerBin 'docker.exe'
$kubectl = Join-Path $dockerBin 'kubectl.exe'
$cluster = 'projectpoutine-v2-dev'
$context = "k3d-$cluster"
$server = "$context-server-0"
$namespace = 'projectpoutine-v2'
$repository = 'docker.io/projectpoutine-v2/voice'
$id = [Guid]::NewGuid().ToString('N')
$remoteArchive = "/tmp/voice-$id.tar"

function Invoke-Docker {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'Docker Desktop Linux operation failed.' }
}
function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=150s @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Kubernetes operation failed.' }
}
function Invoke-Ctr {
    Invoke-Docker exec $server /bin/ctr --namespace k8s.io @args
}
function Build-VoiceBinary([string] $BuildRoot, [string] $Package, [string] $Destination, [switch] $Browser) {
    $go = (Get-Command go.exe -CommandType Application).Source
    $settings = @{
        GOOS = 'linux'; GOARCH = 'amd64'; CGO_ENABLED = '0'; GOCACHE = (Join-Path $runtime 'go-cache')
        GOTOOLCHAIN = 'local'; GOPROXY = 'off'; GOSUMDB = 'off'; GOENV = 'off'; GOWORK = 'off'; GOFLAGS = ''
    }
    $previous = @{}
    if ($Browser) {
        $cache = Join-Path $runtime 'webrtc-transport/modules'
        if (!(Test-Path -LiteralPath $cache)) {
            $cache = Join-Path $runtime 'browser-media-modules'
            New-Item -ItemType Directory -Path $cache -Force | Out-Null
        }
        $settings.GOMODCACHE = $cache
        $settings.GOPROXY = 'https://proxy.golang.org'
        $settings.GOSUMDB = 'sum.golang.org'
    }
    Push-Location -LiteralPath $BuildRoot
    try {
        foreach ($name in $settings.Keys) {
            $previous[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
            [Environment]::SetEnvironmentVariable($name, $settings[$name], 'Process')
        }
        if ($Browser) {
            & $go mod download
            if ($LASTEXITCODE -ne 0) { throw 'Could not fetch pinned V2 browser media dependencies.' }
            # The root module is local source and has no downloaded zip.
            # Verify the exact external graph without that local replacement.
            $verifyMod = Join-Path (Split-Path -Parent $Destination) 'browser-media-verify.mod'
            $verifySum = [IO.Path]::ChangeExtension($verifyMod, '.sum')
            Copy-Item -LiteralPath 'go.mod' -Destination $verifyMod
            Copy-Item -LiteralPath 'go.sum' -Destination $verifySum
            try {
                & $go mod edit "-modfile=$verifyMod" -droprequire projectpoutinev2 -dropreplace projectpoutinev2
                if ($LASTEXITCODE -ne 0) { throw 'Could not isolate the V2 browser media verification graph.' }
                & $go mod verify "-modfile=$verifyMod"
                if ($LASTEXITCODE -ne 0) { throw 'V2 browser media dependency verification failed.' }
            } finally {
                Remove-Item -LiteralPath @($verifyMod,$verifySum) -ErrorAction SilentlyContinue
            }
            $env:GOPROXY = 'off'
        }
        & $go build -mod=readonly -trimpath -buildvcs=false -ldflags '-s -w -buildid=' -o $Destination $Package
        if ($LASTEXITCODE -ne 0) { throw "V2 voice binary build failed for $Package." }
    } finally {
        foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name, $previous[$name], 'Process') }
        Pop-Location
    }
}
function Get-ExternalState {
    $names = @(Invoke-Docker ps -aq --no-trunc)
    $baseline = [ordered]@{
        containers = @()
        networks = @(Invoke-Docker network ls --no-trunc --format '{{.ID}} {{.Name}}' | Sort-Object)
        volumes = @(Invoke-Docker volume ls --format '{{.Name}}' | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($names.Count) {
        $baseline.containers = @(Invoke-Docker inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @names |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) { $baseline.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash }
    return ($baseline | ConvertTo-Json -Compress -Depth 5)
}
function Initialize-ESLSecret {
    $current = Invoke-Kube -n $namespace get secret voice-switch-esl --ignore-not-found -o json
    if ($current) {
        $existing = $current | ConvertFrom-Json
        if ($existing.metadata.labels.'projectpoutine.version' -ne 'v2' -or !$existing.data.password) {
            throw 'The existing voice credential is not V2-owned.'
        }
        $stored = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($existing.data.password))
        if ($stored -cnotmatch '^[0-9a-f]{64}$') { throw 'The V2 voice credential format is invalid.' }
        return
    }
    $bytes = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    $password = [BitConverter]::ToString($bytes).Replace('-', '').ToLowerInvariant()
    $secret = @{
        apiVersion = 'v1'; kind = 'Secret'; type = 'Opaque'
        metadata = @{ name = 'voice-switch-esl'; namespace = $namespace; labels = @{ 'projectpoutine.version' = 'v2' } }
        data = @{ password = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($password)) }
    }
    $secret | ConvertTo-Json -Compress -Depth 5 |
        & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace create -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not create the V2 voice credential.' }
}

if (!(Test-Path -LiteralPath $kubeconfig) -or
    (Invoke-Docker context inspect desktop-linux --format '{{.Endpoints.docker.Host}}') -ne 'npipe:////./pipe/dockerDesktopLinuxEngine' -or
    (Invoke-Docker info --format '{{.OSType}}') -ne 'linux' -or
    (Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472') {
    throw 'The dedicated V2 local endpoints could not be verified.'
}
$node = (Invoke-Docker inspect $server | ConvertFrom-Json)[0]
$binding = $node.HostConfig.PortBindings.'6443/tcp'
if (!$node.State.Running -or $node.Config.Labels.'projectpoutine.version' -ne 'v2' -or
    $node.Config.Labels.'k3d.cluster' -ne $cluster -or $binding.Count -ne 1 -or
    $binding[0].HostIp -ne '127.0.0.1' -or $binding[0].HostPort -ne '26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'The Kubernetes node or namespace does not match the V2 deployment.'
}
$deployed = Invoke-Kube -n $namespace get deployment voice-switch --ignore-not-found -o json
if ($deployed -and !$BuildOnly) {
    $existingPodSpec = ($deployed | ConvertFrom-Json).spec.template.spec
    if ($existingPodSpec.PSObject.Properties['initContainers'] -or
        (@($existingPodSpec.containers.name) -join ',') -cne 'voice-switch,voice-observer,voice-browser') {
        throw 'Commissioned voice topology detected. Bootstrap refused. Use the topology-preserving release procedure in deploy/local/VoiceU1.md.'
    }
}
foreach ($resource in @('deployment/voice-switch', 'configmap/voice-switch', 'networkpolicy/voice-switch',
    'networkpolicy/voice-switch-ingress-client', 'pvc/voice-observations')) {
    $existing = Invoke-Kube -n $namespace get $resource --ignore-not-found -o json
    if ($existing -and ($existing | ConvertFrom-Json).metadata.labels.'projectpoutine.version' -ne 'v2') {
        throw "The existing $resource is not labeled as V2."
    }
}
if (Invoke-Kube -n $namespace get service voice-switch --ignore-not-found -o name) {
    throw 'The private V2 voice switch must have no Service.'
}

$lock = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'sources.lock.json') -Encoding utf8 -Raw | ConvertFrom-Json
$sources = @{
    'freeswitch.tar.gz' = 'https://codeload.github.com/signalwire/freeswitch/tar.gz/795228ad43ecc8ebd679d15fc189e66de94c252a'
    'sofia-sip.tar.gz' = 'https://codeload.github.com/freeswitch/sofia-sip/tar.gz/6dce59d35535e6dd3945c7b0f76dbf1ba884202d'
    'spandsp.tar.gz' = 'https://codeload.github.com/freeswitch/spandsp/tar.gz/8f1e1646bdec99eac5fd2cd92c35563f736b9b89'
}
if ($lock.baseImage -cnotmatch '^docker\.io/library/debian:trixie-slim@sha256:[a-f0-9]{64}$' -or
    $lock.archives.Count -ne $sources.Count -or @($lock.archives.file | Sort-Object -Unique).Count -ne $sources.Count) {
    throw 'The V2 voice build requires three pinned archives and an official Debian base digest.'
}
foreach ($source in $lock.archives) {
    if (!$sources.ContainsKey($source.file) -or $source.url -cne $sources[$source.file] -or
        $source.sha256 -cnotmatch '^[a-f0-9]{64}$' -or !$source.url.EndsWith($source.commit)) {
        throw 'An upstream source pin is missing or outside the V2 voice allowlist.'
    }
}
$dockerfile = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Dockerfile') -Encoding utf8 -Raw
if ($dockerfile -notmatch ('(?m)^FROM ' + [regex]::Escape($lock.baseImage) + ' AS debian\s*$')) {
    throw 'The V2 voice Dockerfile base does not match the locked image.'
}
$manifest = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'voice.yaml') -Encoding utf8 -Raw
$placeholder = 'projectpoutine-v2/voice:resolve-local-digest'
if ([regex]::Matches($manifest, [regex]::Escape($placeholder)).Count -ne 3 -or
    $manifest -match '(?im)^kind:\s*(Service|Ingress)\s*$|^\s*(hostPort\s*:|hostNetwork\s*:\s*true)' -or
    $manifest -notmatch '(?m)^\s+egress:\s*\[\]\s*$' -or $manifest -notmatch '(?m)^\s+ingress:\s*\[\]\s*$') {
    throw 'The V2 voice manifest must describe deny-all pod networking and no exposure.'
}

$before = Get-ExternalState
$resolvedRuntime = (Resolve-Path -LiteralPath $runtime).Path
$stageName = "_voice-build-$id"
$stage = Join-Path $resolvedRuntime $stageName
$buildContext = Join-Path $stage 'context'
$archive = Join-Path $stage 'voice.tar'
$tag = "${repository}:local-$id"
$built = $false
$copied = $false
$importedTag = $false
try {
    New-Item -ItemType Directory -Path $buildContext | Out-Null
    foreach ($entry in @('Dockerfile', 'modules.conf', 'sources.lock.json', 'resolved.PCMU')) {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot $entry) -Destination $buildContext
    }
    Build-VoiceBinary $root './cmd/voicewatch' (Join-Path $buildContext 'voicewatch')
    Build-VoiceBinary (Join-Path $PSScriptRoot 'browsermedia') '.' (Join-Path $buildContext 'browsermedia') -Browser
    foreach ($source in $lock.archives) {
        $destination = Join-Path $buildContext $source.file
        $cache = Join-Path (Join-Path $runtime 'voice-sources') $source.file
        if (Test-Path -LiteralPath $cache) {
            Copy-Item -LiteralPath $cache -Destination $destination
        } else {
            Invoke-WebRequest -UseBasicParsing -Uri $source.url -MaximumRedirection 0 -TimeoutSec 120 -OutFile $destination
        }
        if ((Get-FileHash -LiteralPath $destination -Algorithm SHA256).Hash -ne $source.sha256) {
            throw "Upstream checksum mismatch for $($source.file)."
        }
    }
    $buildArgs = @('buildx','build','--builder','desktop-linux','--platform','linux/amd64',
        '--provenance=false','--sbom=false','--load','--tag',$tag,$buildContext)
    $originalPath = $env:Path
    try {
        # Buildx resolves Docker Desktop's credential helper through PATH.
        $env:Path = "$dockerBin;$originalPath"
        Invoke-Docker @buildArgs
    } finally {
        $env:Path = $originalPath
    }
    $built = $true
    $configID = Invoke-Docker image inspect --format '{{.Id}}' $tag
    Invoke-Docker save --output $archive $tag
    $copied = $true
    Invoke-Docker cp $archive "${server}:$remoteArchive"
    Invoke-Ctr images import --platform linux/amd64 $remoteArchive
    $importedTag = $true
    $imported = @(Invoke-Ctr images ls | Where-Object { ($_ -split '\s+')[0] -eq $tag })
    if ($imported.Count -ne 1 -or ($imported[0] -split '\s+')[2] -notmatch '^sha256:[a-f0-9]{64}$') {
        throw 'Could not resolve the V2 voice image digest.'
    }
    $digest = ($imported[0] -split '\s+')[2]
    $image = "$repository@$digest"
    if ($image -notin @(Invoke-Ctr images ls --quiet)) { Invoke-Ctr images tag $tag $image | Out-Null }
    if ($image -notin @(Invoke-Ctr images ls --quiet)) { throw 'The V2 voice image was not imported by digest.' }
    if ($BuildOnly) {
        Write-Output "Imported isolated V2 voice candidate $image without applying runtime resources."
        return
    }
    Initialize-ESLSecret
    $manifest.Replace($placeholder, $image) |
        & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace apply -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not apply the private V2 voice deployment.' }
    Invoke-Kube -n $namespace rollout status deployment/voice-switch --timeout=125s
    $pods = Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json
    $current = @($pods.items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($current.Count -ne 1 -or $current[0].spec.containers.Count -ne 3 -or $current[0].status.containerStatuses.Count -ne 3) {
        throw 'Expected one private V2 voice pod with the switch, observer and browser adapter.'
    }
    foreach ($component in @('voice-switch', 'voice-observer', 'voice-browser')) {
        $container = $current[0].spec.containers | Where-Object name -eq $component
        $status = $current[0].status.containerStatuses | Where-Object name -eq $component
        if ($container.image -ne $image -or !$status.ready -or ($status.imageID -notlike "*@$digest" -and $status.imageID -ne $configID)) {
            throw "The ready V2 $component image does not match the imported digest."
        }
    }
    Write-Output "Private V2 FreeSWITCH is ready with image $image."
} finally {
    if ($importedTag) { Invoke-Ctr images rm $tag | Out-Null }
    if ($copied) { Invoke-Docker exec $server rm -f $remoteArchive }
    if ($built) { Invoke-Docker image rm $tag | Out-Null }
    if (Test-Path -LiteralPath $stage) {
        $resolved = (Resolve-Path -LiteralPath $stage).Path
        if ($resolved -ne (Join-Path $resolvedRuntime $stageName) -or
            ((Get-Item -LiteralPath $resolved).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'The temporary V2 voice build path failed the cleanup boundary check.'
        }
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
    if ((Get-ExternalState) -ne $before) { throw 'Non-V2 inventory, Docker storage or default kubeconfig changed.' }
}
Write-Output 'Existing Docker storage, non-V2 inventory and default kubeconfig matched the baseline.'
