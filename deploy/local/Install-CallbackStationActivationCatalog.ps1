[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $PassingCatalogLog,
    [switch] $Readback
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$renderer = Join-Path $PSScriptRoot 'Get-CallbackStationActivationSQL.ps1'
$wrapper = Join-Path $root 'internal/voice/callback_local_station_activation_install.sql'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n',$namespace,'--request-timeout=35s')
$platform = 'docker.io/projectpoutine-v2/platform@sha256:8d2312a710a199f422dc12b01c3f4e680e5470a2fbc36809f93b70880ed3dca9'
$postgresPodUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped local V2 Kubernetes command failed.' }
}

function Assert-CatalogTarget {
    if ((Kube config current-context) -cne $context -or
        (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
        throw 'Expected the exact installed local V2 endpoint.'
    }
    $pod = (Kube get pod postgres-0 -o json) | ConvertFrom-Json
    if ($pod.metadata.uid -cne $postgresPodUID -or $pod.metadata.deletionTimestamp -or
        !$pod.status.containerStatuses[0].ready -or
        $pod.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37') {
        throw 'The installed PostgreSQL pod or image changed.'
    }
    foreach ($name in @('platform-system','platform-tenant')) {
        $deployment = (Kube get deployment $name -o json) | ConvertFrom-Json
        $containers = @($deployment.spec.template.spec.containers)
        if ($containers.Count -ne 1 -or $containers[0].image -cne $platform -or $containers[0].envFrom -or
            @($containers[0].env | Where-Object name -Match 'V2_CALLBACK|VOICE_CALLBACK|PHYSICAL_END').Count -or
            $deployment.spec.replicas -ne 1 -or $deployment.status.availableReplicas -ne 1 -or
            $deployment.status.observedGeneration -ne $deployment.metadata.generation) {
            throw "Expected the exact default-off $name deployment."
        }
    }
}

function Send-CatalogSQL([string] $SQL) {
    $bytes = [Text.Encoding]::UTF8.GetBytes($SQL.TrimEnd([char[]]@([char]13,[char]10)))
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $hash = ([BitConverter]::ToString($sha.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose() }
    $script = @'
set -eu
sql=$(printf '%s' '__SQL__' | base64 -d)
test "$(printf '%s' "$sql" | sha256sum | cut -d ' ' -f1)" = '__HASH__'
printf '%s' "$sql" | psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
'@
    $script.Replace('__SQL__',[Convert]::ToBase64String($bytes)).Replace('__HASH__',$hash) |
        & $kubectl @scope exec -i postgres-0 '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw 'The exact activation catalog transaction was not acknowledged.' }
}

$qualification = @(Get-Content -LiteralPath $PassingCatalogLog | Where-Object {
    $_ -cmatch '^Station activation catalog clone passed [a-f0-9]{64} [a-f0-9]{64} [a-f0-9]{64}$'
})
if ($qualification.Count -ne 1) { throw 'The exact successful independent catalog qualification is required.' }
$proof = $qualification[0] -split ' '
$rendererSHA,$wrapperSHA,$inputsSHA = $proof[-3..-1]
if ((Get-FileHash -LiteralPath $renderer).Hash.ToLowerInvariant() -cne $rendererSHA -or
    (Get-FileHash -LiteralPath $wrapper).Hash.ToLowerInvariant() -cne $wrapperSHA) {
    throw 'Activation catalog renderer or wrapper differs from the independent qualification.'
}
$parameters = @{WrapperSHA256=$wrapperSHA;SystemIdentifier='7714077369538420775';DatabaseOID=16384;InstalledDark=$true}
$receiptPattern = "^$wrapperSHA\|$inputsSHA\|[a-f0-9]{64}$"
$verification = & $renderer @parameters -Readback
Assert-CatalogTarget
$commit = $null
$failure = $null
if (!$Readback) {
    try { $commit = Send-CatalogSQL (& $renderer @parameters) }
    catch { $failure = $_ }
}
Assert-CatalogTarget
try { $actual = Send-CatalogSQL $verification }
catch {
    if ($failure) { throw "$($failure.Exception.Message) Readback also failed: $($_.Exception.Message)" }
    throw
}
if ($actual -cnotmatch $receiptPattern -or (!$Readback -and !$failure -and $commit -cne $actual)) {
    throw 'The installed activation catalog receipt differs from the exact qualified migration.'
}
Write-Output "Installed dormant Station activation catalog. PostgreSQL pod $postgresPodUID. Receipt $actual."
