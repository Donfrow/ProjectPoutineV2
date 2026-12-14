[CmdletBinding()]
param([Parameter(Mandatory)][string] $PassingProjectorLog)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$renderer = Join-Path $PSScriptRoot 'Get-CallbackDeliveryCompatibilitySQL.ps1'
$wrapper = '4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d'
$expected = "$wrapper|230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6|92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261"
$context = 'k3d-projectpoutine-v2-dev'
$uid = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$kubectl = (Get-Command kubectl.exe).Source
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n','projectpoutine-v2','--request-timeout=30s')

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped local V2 Kubernetes command failed.' }
}

function Assert-DeliveryTarget {
    $pod = Kube get pod postgres-0 -o json | ConvertFrom-Json
    if ($pod.metadata.uid -cne $uid -or $pod.metadata.deletionTimestamp -or
        @($pod.status.containerStatuses).Count -ne 1 -or !$pod.status.containerStatuses[0].ready -or
        $pod.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37') {
        throw 'Installed delivery PostgreSQL identity changed.'
    }
}

function Send-DeliverySQL([string] $Statement) {
    $bytes = [Text.Encoding]::UTF8.GetBytes($Statement.TrimEnd([char[]]@([char]13,[char]10)))
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $hash = ([BitConverter]::ToString($sha.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose() }
    $sender = @'
set -eu
sql=$(printf '%s' '__SQL__' | base64 -d)
test "$(printf '%s' "$sql" | sha256sum | cut -d ' ' -f1)" = '__HASH__'
printf '%s' "$sql" | psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
'@
    $sender.Replace('__SQL__',[Convert]::ToBase64String($bytes)).Replace('__HASH__',$hash).Replace("`r`n","`n") |
        & $kubectl @scope exec -i postgres-0 '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw 'Installed delivery transaction was not acknowledged.' }
}

$log = Get-Content -LiteralPath $PassingProjectorLog -Raw
if ($log -cnotmatch '(?m)^Installed-shaped projector clone prepared' -or
    $log -cnotmatch '(?m)^Installed-shaped local projector actors verified' -or
    $log -cnotmatch '(?m)^Installed source schema and receipt fingerprint [a-f0-9]{64} matched\.' -or
    !$log.Contains($wrapper)) {
    throw 'The exact protected projector qualification result is required before installed application.'
}
if ((Get-FileHash -LiteralPath $renderer).Hash.ToLowerInvariant() -cne 'e3678cf93e1da39cf4092f2216e46776b2b4760c573f637d8201bff5085f9666' -or
    (Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Unexpected delivery renderer or local V2 target.'
}
$params = @{WrapperSHA256=$wrapper;SystemIdentifier='7714077369538420775';DatabaseOID=16384}
$apply = & $renderer @params
$read = & $renderer @params -Readback
Assert-DeliveryTarget
if ((Send-DeliverySQL $apply) -cne $expected) { throw 'Installed delivery application receipt differs from the exact release.' }
Assert-DeliveryTarget
if ((Send-DeliverySQL $read) -cne $expected) { throw 'Installed delivery readback differs from the exact release.' }
Write-Output "Verified physical delivery compatibility on installed PostgreSQL $uid. Receipt $expected."
