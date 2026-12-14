[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $RendererSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory,ParameterSetName='Apply')][switch] $Apply,
    [Parameter(Mandatory,ParameterSetName='Readback')][switch] $Readback
)

$ErrorActionPreference = 'Stop'
if (!$Apply -and !$Readback) { throw 'Specify the installed apply or readback explicitly.' }
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$renderer = Join-Path $PSScriptRoot 'Get-CallbackReceiverReadinessSQL.ps1'
if ((Get-FileHash -LiteralPath $renderer).Hash.ToLowerInvariant() -cne $RendererSHA256) {
    throw 'Readiness renderer differs from the reviewed bytes.'
}
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$podUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$image = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$kubectl = (Get-Command kubectl.exe).Source
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),
    '--context',$context,'-n',$namespace,'--request-timeout=30s')

function Invoke-ScopedKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped local Kubernetes command failed.' }
}

function Assert-ReadinessTarget {
    $pod = Invoke-ScopedKube get pod postgres-0 -o json | ConvertFrom-Json
    $statefulSet = Invoke-ScopedKube get statefulset postgres -o json | ConvertFrom-Json
    $owners = @($pod.metadata.ownerReferences | Where-Object controller -eq $true)
    if ($pod.metadata.uid -cne $podUID -or $pod.metadata.deletionTimestamp -or $owners.Count -ne 1 -or
        $owners[0].kind -cne 'StatefulSet' -or $owners[0].name -cne 'postgres' -or $owners[0].uid -cne $statefulSet.metadata.uid -or
        @($pod.status.containerStatuses).Count -ne 1 -or !$pod.status.containerStatuses[0].ready -or
        $pod.status.containerStatuses[0].imageID -cne $image) {
        throw 'Installed readiness PostgreSQL identity or lineage changed.'
    }
}

function Invoke-ReceiverSQL([string] $Statement) {
    $bytes = [Text.Encoding]::UTF8.GetBytes($Statement.TrimEnd([char[]]@([char]13,[char]10)))
    $hash = [Security.Cryptography.SHA256]::Create()
    try { $digest = ([BitConverter]::ToString($hash.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
    finally { $hash.Dispose() }
    $command = @'
set -eu
sql=$(printf '%s' '__SQL__' | base64 -d)
test "$(printf '%s' "$sql" | sha256sum | cut -d ' ' -f1)" = '__HASH__'
printf '%s' "$sql" | psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
'@
    $command.Replace('__SQL__',[Convert]::ToBase64String($bytes)).Replace('__HASH__',$digest).Replace("`r`n","`n") |
        & $kubectl @scope exec -i postgres-0 '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw 'Installed readiness transaction did not succeed.' }
}

if ((Invoke-ScopedKube config current-context) -cne $context -or
    (Invoke-ScopedKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-ScopedKube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 environment.'
}
$renderArgs = @{ WrapperSHA256=$WrapperSHA256; SystemIdentifier='7714077369538420775'; DatabaseOID=16384 }
$verification = & $renderer @renderArgs -Readback
$applied = $null
if ($Apply) {
    $transaction = & $renderer @renderArgs
    Assert-ReadinessTarget
    $applied = Invoke-ReceiverSQL $transaction
}
Assert-ReadinessTarget
$receipt = Invoke-ReceiverSQL $verification
if ($receipt -cnotmatch "^$WrapperSHA256\|[a-f0-9]{64}$" -or ($Apply -and $applied -cne $receipt)) {
    throw 'Installed readiness receipt does not match the reviewed wrapper.'
}
Write-Output "Verified sealed callback receiver readiness on PostgreSQL $podUID. Receipt $receipt."
