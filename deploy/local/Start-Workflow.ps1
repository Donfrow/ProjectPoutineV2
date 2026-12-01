[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$dockerBin = 'C:/Program Files/Docker/Docker/resources/bin'
$docker = Join-Path $dockerBin 'docker.exe'
$kubectl = Join-Path $dockerBin 'kubectl.exe'
$go = (Get-Command go.exe -CommandType Application).Source
$cluster = 'projectpoutine-v2-dev'
$context = "k3d-$cluster"
$server = "$context-server-0"
$namespace = 'projectpoutine-v2'
$repository = 'docker.io/projectpoutine-v2/workflow'
$buildId = [Guid]::NewGuid().ToString('N')
$remoteArchive = "/tmp/workflow-$buildId.tar"

function Invoke-Docker {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Docker command failed.' }
}

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=120s @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Kubernetes command failed.' }
}

function Invoke-NodeCtr {
    Invoke-Docker exec $server /bin/ctr --namespace k8s.io @args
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

function Build-WorkflowBinary {
    param([string] $Destination)
    $settings = @{
        GOOS = 'linux'; GOARCH = 'amd64'; CGO_ENABLED = '0'; GOENV = 'off'; GOFLAGS = ''
        GOWORK = 'off'; GOTOOLCHAIN = 'local'; GOPROXY = 'off'; GOSUMDB = 'off'; GOTELEMETRY = 'off'
        GOCACHE = (Join-Path $runtime 'go-cache')
        GOMODCACHE = (Join-Path $runtime 'go-module-cache')
    }
    $original = @{}
    Push-Location -LiteralPath $root
    try {
        foreach ($name in $settings.Keys) {
            $original[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
            [Environment]::SetEnvironmentVariable($name, $settings[$name], 'Process')
        }
        & $go build -trimpath -buildvcs=false -ldflags '-s -w -buildid=' -o $Destination ./cmd/workflow
        if ($LASTEXITCODE -ne 0) { throw 'Workflow binary build failed.' }
    } finally {
        foreach ($name in $original.Keys) {
            [Environment]::SetEnvironmentVariable($name, $original[$name], 'Process')
        }
        Pop-Location
    }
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
foreach ($resource in @('deployment/workflow', 'service/workflow', 'networkpolicy/workflow-preview')) {
    $existing = Invoke-Kube -n $namespace get $resource --ignore-not-found -o json
    if ($existing -and ($existing | ConvertFrom-Json).metadata.labels.'projectpoutine.version' -ne 'v2') {
        throw "The existing $resource is not labeled as V2."
    }
}

$before = Get-OtherDockerMetadata
$stagingName = "_workflow-build-$buildId"
$resolvedRuntime = (Resolve-Path -LiteralPath $runtime).Path
$staging = Join-Path $resolvedRuntime $stagingName
$buildContext = Join-Path $staging 'context'
$binary = Join-Path $buildContext 'workflow'
$archive = Join-Path $staging 'workflow.tar'
$imageTag = "${repository}:local-$buildId"
$imageBuilt = $false
$archiveAttempted = $false
$importedTag = $false
try {
    New-Item -ItemType Directory -Path $buildContext | Out-Null
    Build-WorkflowBinary -Destination $binary
    @'
FROM scratch
LABEL projectpoutine.version="v2"
COPY --chmod=0555 workflow /workflow
USER 65532:65532
ENTRYPOINT ["/workflow"]
'@ | Set-Content -LiteralPath (Join-Path $buildContext 'Dockerfile') -Encoding ascii
    Invoke-Docker buildx build --builder desktop-linux --platform linux/amd64 --pull=false --network none `
        --provenance=false --sbom=false --load --tag $imageTag $buildContext
    $imageBuilt = $true
    $imageConfigId = Invoke-Docker image inspect --format '{{.Id}}' $imageTag
    Invoke-Docker save --output $archive $imageTag
    $archiveAttempted = $true
    Invoke-Docker cp $archive "${server}:$remoteArchive"
    Invoke-NodeCtr images import --platform linux/amd64 $remoteArchive
    $importedTag = $true

    $imported = @(Invoke-NodeCtr images ls | Where-Object { ($_ -split '\s+')[0] -eq $imageTag })
    if ($imported.Count -ne 1 -or ($imported[0] -split '\s+')[2] -notmatch '^sha256:[a-f0-9]{64}$') {
        throw 'The imported V2 workflow image digest could not be resolved.'
    }
    $manifestDigest = ($imported[0] -split '\s+')[2]
    $image = "$repository@$manifestDigest"
    if ($image -notin @(Invoke-NodeCtr images ls --quiet)) {
        Invoke-NodeCtr images tag $imageTag $image | Out-Null
    }
    $digestImage = @(Invoke-NodeCtr images ls | Where-Object { ($_ -split '\s+')[0] -eq $image })
    if ($digestImage.Count -ne 1 -or ($digestImage[0] -split '\s+')[2] -ne $manifestDigest) {
        throw 'The local image digest reference did not match the imported image.'
    }

    $template = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'workflow.yaml') -Encoding utf8 -Raw
    $placeholder = 'projectpoutine-v2/workflow:resolve-local-digest'
    if ([regex]::Matches($template, [regex]::Escape($placeholder)).Count -ne 1) {
        throw 'The workflow manifest must have one local image placeholder.'
    }
    $template.Replace($placeholder, $image) | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace apply -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not apply the V2 workflow deployment.' }
    Invoke-Kube -n $namespace rollout status deployment/workflow --timeout=100s
    $pods = Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=workflow' -o json | ConvertFrom-Json
    $current = @($pods.items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($current.Count -ne 1 -or $current[0].spec.containers[0].image -ne $image -or
        !$current[0].status.containerStatuses[0].ready -or
        ($current[0].status.containerStatuses[0].imageID -notlike "*@$manifestDigest" -and
        $current[0].status.containerStatuses[0].imageID -ne $imageConfigId)) {
        throw 'The running V2 workflow image or readiness did not match the rollout.'
    }
    Write-Output "Workflow preview deployed privately in $namespace with image $image."
} finally {
    try {
        if ($importedTag) { Invoke-NodeCtr images rm $imageTag | Out-Null }
    } finally {
        try {
            if ($archiveAttempted) { Invoke-Docker exec $server rm -f $remoteArchive }
        } finally {
            try {
                if ($imageBuilt) { Invoke-Docker image rm $imageTag | Out-Null }
            } finally {
                if (Test-Path -LiteralPath $staging) {
                    $resolvedStage = (Resolve-Path -LiteralPath $staging).Path
                    $stageItem = Get-Item -LiteralPath $resolvedStage
                    if ($resolvedStage -ne (Join-Path $resolvedRuntime $stagingName) -or
                        ($stageItem.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                        throw 'The workflow staging path could not be verified for cleanup.'
                    }
                    Remove-Item -LiteralPath $resolvedStage -Recurse -Force
                }
            }
        }
    }
    if ((Get-OtherDockerMetadata) -ne $before) {
        throw 'Non-V2 Docker inventory or the default kubeconfig changed during the workflow build.'
    }
}
Write-Output 'Non-V2 Docker inventory and default kubeconfig matched the baseline.'
