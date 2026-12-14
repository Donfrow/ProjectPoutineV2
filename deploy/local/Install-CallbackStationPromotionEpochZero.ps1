[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{64})\z')][string] $SourceSHA256,
    [switch] $Install
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$source = Join-Path $root 'internal/voice/callback_local_station_promotion_epoch_zero.sql'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$postgresUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n',$namespace,'--request-timeout=20s')

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'The exact local V2 promotion target could not be verified.' }
}

if ((Get-FileHash -LiteralPath $source).Hash.ToLowerInvariant() -cne $SourceSHA256 -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) {
    throw 'Expected the reviewed source and the pinned local V2 PostgreSQL target.'
}
$body = [IO.File]::ReadAllText($source).Replace([string][char]13,'')
foreach ($pin in @('__OPERATOR_SYSTEM_IDENTIFIER__','__OPERATOR_DATABASE_OID__')) {
    if ([regex]::Matches($body,$pin).Count -ne 1) { throw 'The reviewed promotion target markers changed.' }
}
$body = $body.Replace('__OPERATOR_SYSTEM_IDENTIFIER__','7714077369538420775').Replace('__OPERATOR_DATABASE_OID__','16384')
$finish = if ($Install) { 'COMMIT;' } else { 'ROLLBACK;' }
@('BEGIN;',"SET LOCAL lock_timeout='500ms';","SET LOCAL statement_timeout='5s';",$body,$finish) -join [char]10 |
    & $kubectl @scope exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -ne 0 -or (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) {
    throw 'The exact local Station promotion migration did not finish.'
}
if ($Install) {
    $readback = @'
SELECT encode(sha256(convert_to(pg_get_functiondef(
    'v2_voice.pilot_promote_callback_station_enrollment(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid)'::regprocedure),'UTF8')),'hex');
'@
    if ((Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $readback) -cne
        '13a468d61f4ccffac45ad60712d0c21e57c2e52ca8d06ab186802368f8a6d81d') {
        throw 'Installed epoch-zero promotion did not return the reviewed procedure hash.'
    }
    Write-Output 'Installed epoch-zero promotion for exact signed Station plans.'
} else {
    Write-Output 'Verified the local epoch-zero promotion transaction and rolled it back.'
}
