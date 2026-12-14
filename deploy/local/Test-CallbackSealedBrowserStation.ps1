[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $IntentSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $LinkSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9-]{36}$')][string] $ExpectedPostgresUID,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{0,9}$')][string] $ExpectedDatabaseOID,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $ExpectedSystemIdentifier
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
. (Join-Path $PSScriptRoot 'CallbackSealedBrowserStationTransaction.ps1')
$stream = Get-SealedBrowserStationTransaction -Root $root -Database poutine_v2 -DatabaseOID $ExpectedDatabaseOID `
    -SystemIdentifier $ExpectedSystemIdentifier -WrapperSHA256 $WrapperSHA256 -IntentSHA256 $IntentSHA256 -LinkSHA256 $LinkSHA256
$readback = [regex]::Match($stream, '(?s)(DO \$verify\$\r?\n.*?\r?\n\$verify\$;)')
if (!$readback.Success) { throw 'The exact sealed Browser Station verification block is unavailable.' }

$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=15s')
function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped V2 sealed Browser Station check failed.' }
}
if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $ExpectedPostgresUID) {
    throw 'The exact installed V2 PostgreSQL target could not be verified.'
}
$identityQuery = @"
DO 'BEGIN IF current_database()<>''poutine_v2'' OR SESSION_USER<>''v2_bootstrap'' OR
    (SELECT system_identifier FROM pg_control_system())<>$ExpectedSystemIdentifier OR
    NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database() AND oid=$ExpectedDatabaseOID)
    THEN RAISE EXCEPTION ''installed PostgreSQL identity changed''; END IF; END';
"@
$probe = @'
SELECT format('receipt %s|%s|%s; bindings %s; calls %s; work %s; parked chats %s',wrapper_sha256,intent_sha256,link_sha256,
    (SELECT count(*) FROM v2_voice.bindings WHERE enabled OR local_callback_offers OR local_callback_reservations),
    (SELECT count(*) FROM v2_voice.calls WHERE state<>'closed'),
    (SELECT count(*) FROM v2_routing.interactions),
    (SELECT count(*) FROM v2_chat.threads WHERE interaction_id IS NULL AND left_at IS NULL))
FROM v2_voice.callback_sealed_browser_station_install WHERE version=1;
'@
($identityQuery + $readback.Value + "`n" + $probe) |
    ForEach-Object { "BEGIN READ ONLY; SET LOCAL lock_timeout='500ms'; SET LOCAL statement_timeout='5s';`n$_`nROLLBACK;" } |
    & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -ne 0) { throw 'Read-only sealed Browser Station catalog verification failed.' }
if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $ExpectedPostgresUID) { throw 'Installed PostgreSQL changed during verification.' }
