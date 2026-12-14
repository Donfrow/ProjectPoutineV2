[CmdletBinding()]
param([Parameter(Mandatory)][string] $PassingCatalogLog, [switch] $Readback)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$source = Join-Path $root 'internal/voice/callback_local_station_operator_plan.sql'
$sha = (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant()
$proof = Get-Content -LiteralPath $PassingCatalogLog
if (@($proof | Where-Object { $_ -ceq "SQL module SHA256 $sha" }).Count -ne 1 -or
    @($proof | Where-Object { $_ -clike 'Qualified exact operator plan SQL on independent PostgreSQL with an active signed-in-session fixture,*' }).Count -ne 1) {
    throw 'The exact Station operator module requires its successful independent catalog test.'
}
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=20s')

function Invoke-OperatorCatalogKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact local V2 Kubernetes command failed.' }
}

if ((Invoke-OperatorCatalogKube config current-context) -cne $context -or
    (Invoke-OperatorCatalogKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-OperatorCatalogKube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 cluster.'
}

function Send-OperatorCatalogSQL([string] $SQL) {
    $pod = Invoke-OperatorCatalogKube get pod postgres-0 -o json | ConvertFrom-Json
    if ($pod.metadata.uid -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' -or $pod.metadata.deletionTimestamp -or
        @($pod.status.containerStatuses).Count -ne 1 -or !$pod.status.containerStatuses[0].ready -or
        $pod.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37') {
        throw 'Installed PostgreSQL pod identity changed.'
    }
    $reply = @($SQL | & $kubectl @scope exec -i postgres-0 '--' /bin/sh -ec "tr -d '\015' | psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2")
    if ($LASTEXITCODE -ne 0) { throw 'The scoped Station operator catalog transaction failed.' }
    return ($reply -join "`n").Trim()
}

if (!$Readback) {
    $rendered = & (Join-Path $PSScriptRoot 'Get-CallbackStationOperatorPlanSQL.ps1') `
        -SourceSHA256 $sha -SystemIdentifier '7714077369538420775' -DatabaseOID 16384
    Send-OperatorCatalogSQL $rendered | Out-Null
}
$verified = Send-OperatorCatalogSQL @'
BEGIN READ ONLY;
SELECT current_database()='poutine_v2' AND SESSION_USER='v2_bootstrap'
    AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
    AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
    AND (SELECT count(*)=2 FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
        WHERE n.nspname='v2_voice' AND p.proname IN ('stage_local_callback_station_operator_plan','arm_local_callback_station_operator_plan')
          AND pg_get_function_identity_arguments(p.oid)='p_plan jsonb' AND NOT p.prosecdef
          AND p.proowner='v2_schema_owner'::regrole
          AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp','lock_timeout=250ms','app.current_tenant=']
          AND cardinality(p.proconfig)=3
          AND pg_catalog.has_function_privilege('v2_bootstrap',p.oid,'EXECUTE')
          AND NOT EXISTS (SELECT FROM aclexplode(p.proacl) a
              WHERE a.grantee<>p.proowner AND (a.grantee<>'v2_bootstrap'::regrole OR a.is_grantable)))
    AND EXISTS (SELECT FROM pg_class c WHERE c.oid=to_regclass('v2_voice.callback_local_station_operator_plans')
        AND c.relowner='v2_schema_owner'::regrole AND c.relrowsecurity AND c.relforcerowsecurity);
ROLLBACK;
'@
if ($verified -cne 't') { throw 'The installed Station operator catalog did not verify.' }
Write-Output "Installed Station operator catalog verified $sha."
