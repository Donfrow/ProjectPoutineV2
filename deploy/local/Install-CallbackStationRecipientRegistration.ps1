[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $SourceSHA256,
    [switch] $Qualification,
    [switch] $Delivery,
    [switch] $Completion
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$namespace = 'projectpoutine-v2'
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=25s')
$postgresUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
if ($Delivery -and $Completion) { throw 'Select one Station registration migration.' }
$phase = if ($Delivery) { 'delivery' } elseif ($Completion) { 'completion' } else { 'recipient' }
$path = Join-Path $root "internal/voice/callback_local_station_${phase}_registration.sql"

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact local V2 Station registration Kubernetes command failed.' }
}

if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() -cne $SourceSHA256 -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) {
    throw 'Expected the reviewed migration and exact installed local V2 PostgreSQL identity.'
}
$source = [IO.File]::ReadAllText($path)
if ([regex]::Matches($source,'__OPERATOR_SYSTEM_IDENTIFIER__').Count -ne 2 -or
    [regex]::Matches($source,'__OPERATOR_DATABASE_OID__').Count -ne 2) {
    throw 'Installed Station recipient target markers changed.'
}
$source = $source.Replace('__OPERATOR_SYSTEM_IDENTIFIER__','7714077369538420775').Replace('__OPERATOR_DATABASE_OID__','16384')
$verification = @'
DO $verify$
DECLARE proc regprocedure := 'v2_voice.register_local_callback_station___PHASE__(jsonb,jsonb)'::regprocedure;
BEGIN
  IF NOT EXISTS (SELECT FROM pg_proc p WHERE p.oid=proc AND NOT p.prosecdef
          AND p.proowner='v2_schema_owner'::regrole
          AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp','lock_timeout=250ms','app.current_tenant=']
          AND NOT EXISTS (SELECT FROM aclexplode(p.proacl) a WHERE a.grantee=0))
      OR NOT has_function_privilege('v2_bootstrap',proc,'EXECUTE')
      OR has_function_privilege('v2_routing',proc,'EXECUTE') THEN
    RAISE EXCEPTION 'Installed Station registration permissions disagree';
  END IF;
  IF __DENY_PROBE__ THEN RAISE EXCEPTION 'Unstaged Station registration returned authority'; END IF;
END;
$verify$;
'@
$probe = if ($Completion) {
@'
v2_voice.register_local_callback_station_completion(
    jsonb_build_object('tenant',gen_random_uuid(),'generation',gen_random_uuid(),'sessionFingerprint',repeat('6',64)),
    jsonb_build_object('brokerRequest',gen_random_uuid(),'brokerLeaf',repeat('1',64),
        'brokerPublicKey',repeat('2',64),'endLeaf',repeat('3',64),'terminalReportLeaf',repeat('4',64),
        'terminalWrapLeaf',repeat('5',64))) IS NOT NULL
'@
} elseif ($Delivery) {
@'
v2_voice.register_local_callback_station_delivery(
    jsonb_build_object('tenant',gen_random_uuid(),'generation',gen_random_uuid(),'sessionFingerprint',repeat('8',64)),
    jsonb_build_object('bridgeRequest',gen_random_uuid(),'pickupNativeSource',gen_random_uuid(),
        'pickupStationSource',gen_random_uuid(),'pickupRecipientSource',gen_random_uuid(),'pickupProjectSource',gen_random_uuid(),
        'parkLeaf',repeat('1',64),'bridgeLeaf',repeat('2',64),'nativePublicKey',repeat('3',64),
        'pickupNativeLeaf',repeat('4',64),'pickupStationLeaf',repeat('5',64),'pickupRecipientLeaf',repeat('6',64),
        'pickupProjectLeaf',repeat('7',64))) IS NOT NULL
'@
} else {
@'
EXISTS (SELECT FROM v2_voice.register_local_callback_station_recipient(
    jsonb_build_object('tenant',gen_random_uuid(),'generation',gen_random_uuid(),'sessionFingerprint',repeat('6',64)),
    jsonb_build_object('challenge',gen_random_uuid(),'recipient',gen_random_uuid(),'request',gen_random_uuid(),
        'readinessNonce',gen_random_uuid(),'checkpointLeaf',repeat('1',64),'eligibilityLeaf',repeat('2',64),
        'custodyWitnessLeaf',repeat('3',64),'physicalTransferLeaf',repeat('4',64),'readinessDigest',repeat('5',64))))
'@
}
$verification = $verification.Replace('__PHASE__',$phase).Replace('__DENY_PROBE__',$probe)
$finish = if ($Qualification) { 'ROLLBACK;' } else { 'COMMIT;' }
$stream = @(
    'BEGIN ISOLATION LEVEL READ COMMITTED;',
    "SET LOCAL lock_timeout='500ms';",
    "SET LOCAL statement_timeout='8s';",
    $source,
    $verification,
    $finish
) -join [Environment]::NewLine
$stream | & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -ne 0) { throw "Station $phase registration migration or catalog verification failed." }
if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) {
    throw "Local PostgreSQL identity changed during Station $phase registration."
}
if ($Qualification) {
    Write-Output "PASS. Installed-schema Station $phase registration denied unstaged authority and rolled back."
} else {
    $postflight = $verification + [Environment]::NewLine + "SELECT 'ready';"
    $result = $postflight | & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    if ($LASTEXITCODE -ne 0 -or $result -cne 'ready') { throw "Station $phase registration readback failed." }
    Write-Output "PASS. Station $phase registration is installed with bootstrap-only authorization. Source $SourceSHA256."
}
