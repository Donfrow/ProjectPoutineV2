[CmdletBinding()]
param([Guid] $ExpectedPodUID = [Guid]::Empty)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$config = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig', $config, '--context', $context, '-n', $namespace)
$selector = 'app.kubernetes.io/name=voice-switch,projectpoutine.version=v2'

function Read-V2Kube {
    & $kubectl @scope --request-timeout=5s @args
    if ($LASTEXITCODE -ne 0) { throw 'Could not verify the V2 browser media endpoint.' }
}

function Read-VoiceRoute {
    $route = Read-V2Kube get configmap voice-route-config -o json | ConvertFrom-Json
    if ($route.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $route.data.browserEnabled -cne 'true' -or !$route.data.generation) {
        throw 'The V2 browser media route is disabled.'
    }
    return $route.data.generation
}

if (!(Test-Path -LiteralPath $config) -or (Read-V2Kube config current-context) -cne $context -or
    (Read-V2Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Read-V2Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'The dedicated V2 Kubernetes endpoint could not be verified.'
}
$generation = Read-VoiceRoute
$inventory = Read-V2Kube get pods -l $selector -o json | ConvertFrom-Json
$pods = @($inventory.items | Where-Object { !$_.metadata.deletionTimestamp })
if ($pods.Count -ne 1 -or $pods[0].metadata.name -cnotmatch '^voice-switch-[a-z0-9-]+$') {
    throw 'Exactly one dedicated V2 voice pod must be available.'
}
$name = $pods[0].metadata.name
$uid = [Guid] $pods[0].metadata.uid
if ($uid -eq [Guid]::Empty -or ($ExpectedPodUID -ne [Guid]::Empty -and $uid -ne $ExpectedPodUID)) {
    throw 'The V2 voice pod identity did not match.'
}

$shortFailures = 0
while ($true) {
    $pod = Read-V2Kube get pod $name --ignore-not-found -o json | ConvertFrom-Json
    $browser = @($pod.status.containerStatuses | Where-Object { $_.name -ceq 'voice-browser' -and $_.ready })
    if (!$pod -or $pod.metadata.deletionTimestamp -or [Guid]$pod.metadata.uid -ne $uid -or $browser.Count -ne 1) {
        throw 'The selected V2 voice pod is no longer ready.'
    }
    if ((Read-VoiceRoute) -cne $generation) { throw 'The V2 browser media route changed.' }

    $started = [Diagnostics.Stopwatch]::StartNew()
    & $kubectl @scope port-forward --address 127.0.0.1 "pod/$name" 28572:28572
    if ($LASTEXITCODE -eq 0) { break }

    # An ended WebRTC socket can terminate the Windows kubectl forward. Reopen
    # only the same pod and route so the next peer still has its local endpoint.
    $shortFailures = if ($started.Elapsed.TotalSeconds -lt 2) { $shortFailures + 1 } else { 0 }
    if ($shortFailures -ge 3) { throw 'The V2 browser media forward could not reopen.' }
    Write-Output 'Reopening the V2 browser media forward.'
    Start-Sleep -Milliseconds 100
}
