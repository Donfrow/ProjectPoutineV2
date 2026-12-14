[CmdletBinding()]
param([Parameter(Mandatory)][string] $PassingCatalogLog, [switch] $Readback)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$source = Join-Path $root 'internal/voice/callback_local_physical_owner.sql'
$sha = (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant()
$qualification = @(Get-Content -LiteralPath $PassingCatalogLog)
if (@($qualification | Where-Object { $_ -ceq "SQL module SHA256 $sha" }).Count -ne 1 -or
    @($qualification | Where-Object { $_ -ceq 'Isolated first apply, ACL/owner/readback, exact replay, and missing scope passed.' }).Count -ne 1) {
    throw 'The exact standalone owner catalog must pass an isolated installed-schema qualification.'
}
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=30s')

function Invoke-OwnerKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped local V2 Kubernetes command failed.' }
}

if ((Invoke-OwnerKube config current-context) -cne $context -or
    (Invoke-OwnerKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-OwnerKube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the installed local V2 context.'
}
$postgres = Invoke-OwnerKube get pod postgres-0 -o json | ConvertFrom-Json
if ($postgres.metadata.uid -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' -or $postgres.metadata.deletionTimestamp -or
    @($postgres.status.containerStatuses).Count -ne 1 -or !$postgres.status.containerStatuses[0].ready -or
    $postgres.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37') {
    throw 'Installed PostgreSQL identity changed.'
}

$target = @'
DO $target$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap'
        OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
        OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
        OR NOT EXISTS (SELECT FROM v2_voice.callback_sealed_station_activation_install
            WHERE version=1 AND wrapper_sha256='2249bafef46506ae21d4905d96941bbeab09fa03ddf217adc43d1ca08093da17'
            AND inputs_sha256='a081d194a239539b81b5fee3e36c3cee1825c99bf8113f027cc9fa99e6e4d753') THEN
        RAISE EXCEPTION 'physical owner migration requires the qualified installed PostgreSQL target';
    END IF;
END;
$target$;
'@
$verify = @'
DO $verify$
BEGIN
    IF 3 <> (SELECT count(*) FROM (VALUES
        ('v2_voice.installed_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,uuid,bigint,uuid,bytea)','v2_callback_physical_end_definer'),
        ('v2_voice.installed_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea)','v2_callback_physical_completion_definer'),
        ('v2_voice.installed_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)','v2_callback_physical_completion_definer')
      ) AS expected(signature,definer)
      JOIN pg_catalog.pg_proc p ON p.oid=pg_catalog.to_regprocedure(expected.signature)
      WHERE p.proowner=pg_catalog.to_regrole(expected.definer) AND p.prosecdef
        AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp','lock_timeout=250ms','app.current_tenant=']
        AND cardinality(p.proconfig)=3 AND pg_catalog.has_function_privilege('v2_routing',p.oid,'EXECUTE')
        AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) acl
          WHERE acl.grantee<>p.proowner AND (acl.grantee<>pg_catalog.to_regrole('v2_routing') OR acl.is_grantable))) THEN
        RAISE EXCEPTION 'physical owner catalog did not verify exact definer authority';
    END IF;
END;
$verify$;
'@

function Invoke-OwnerSQL([string] $SQL) {
    $SQL | & $kubectl @scope exec -i postgres-0 '--' /bin/sh -ec "tr -d '\015' | psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2"
    if ($LASTEXITCODE -ne 0) { throw 'The scoped physical owner catalog transaction failed.' }
}

if (!$Readback) {
    $module = [IO.File]::ReadAllText($source)
    Invoke-OwnerSQL (@('BEGIN;', $target, $module, $verify, 'COMMIT;') -join "`n")
}
Invoke-OwnerSQL (@('BEGIN READ ONLY;', $target, $verify, 'ROLLBACK;') -join "`n")
Write-Output "Installed physical owner catalog verified $sha."
