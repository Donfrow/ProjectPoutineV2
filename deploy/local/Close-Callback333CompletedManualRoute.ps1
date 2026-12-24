[CmdletBinding()]
param([switch] $Apply)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=20s')
$tenant = '3a02c610-cf7d-4d2e-b376-aef696e5f9fd'
$binding = '4d0c3643-2e38-4eb6-aa4d-c51140e3f5ed'
$queue = '1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4'
$ip = '10.43.44.85'
$pin = 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a'

function Invoke-CompletedRouteKube {
    $output = & kubectl @scope @args
    if ($LASTEXITCODE) { throw 'The exact 03 Voice route operation failed.' }
    return $output
}
function Invoke-CompletedRouteSQL([string] $Query) {
    if ((Invoke-CompletedRouteKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne '36740ce8-b923-4849-82e0-903180fd8c94') {
        throw 'The exact PostgreSQL Pod changed.'
    }
    $output = @($Query | & kubectl @scope exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
    if ($LASTEXITCODE) { throw 'The exact 03 binding database guard refused the operation.' }
    return $output
}

if ((Invoke-CompletedRouteKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472') {
    throw 'The dedicated loopback V2 API changed.'
}
$platform = Invoke-CompletedRouteKube get deployment platform-tenant -o json | ConvertFrom-Json
$pod = @((Invoke-CompletedRouteKube get pod -l app.kubernetes.io/name=platform-tenant -o json | ConvertFrom-Json).items)
$route = Invoke-CompletedRouteKube get configmap voice-route-config -o json | ConvertFrom-Json
$configured = [string]$route.data.generation
if ($configured -and $configured -cne $binding) { throw 'An unrelated route is configured.' }
Assert-CallbackStationThirdRouteConfig $route $ip $configured
if ($configured -and ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or
    $platform.spec.template.spec.containers[0].image -cne $pin -or (Get-CallbackStationTemplateSHA $platform.spec.template) -cne
        '6089e5e3c66c2944ad34f0739632da68b6ac28f1209611d2b51d44a94e71e374' -or
    $pod.Count -ne 1 -or $pod[0].metadata.uid -cne '360a1ad9-b1af-48d6-8e6e-2343a5454398' -or !$pod[0].status.containerStatuses[0].ready)) {
    throw 'The exact original 03 Platform profile with manual activation closed changed.'
}
$native = Invoke-CompletedRouteKube exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
if (@($native | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1) { throw 'The original switch must be idle.' }

$history = (Get-CallbackStationReplacementTransition '333dec1603').historyFiles + 'Read-Callback333CompletedManual.sql'
$predicates = @($history | ForEach-Object { '(' + [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)).Trim().TrimEnd(';') + ')' }) -join ' AND '
$matcher = [regex]::Match([IO.File]::ReadAllText((Join-Path $root 'internal/routing/callback.go')),'(?s)const callbackOfferLive = `([^`]+)`').Groups[1].Value
if (!$matcher) { throw 'The production callback eligibility predicate is unavailable.' }
$bindingGuard = @"
IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap'
    OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
    OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
    OR NOT ($predicates)
    OR EXISTS (SELECT FROM v2_voice.bindings WHERE (enabled OR NOT drained) AND generation<>'$binding')
    OR NOT EXISTS (SELECT FROM v2_voice.bindings WHERE (generation,tenant_id,queue_id)=('$binding','$tenant','$queue')
        AND media_enabled AND browser_enabled AND local_callback_offers AND local_callback_reservations
        AND ((enabled AND NOT drained AND disabled_at IS NULL) OR (NOT enabled AND drained AND disabled_at IS NOT NULL)))
    THEN RAISE EXCEPTION 'The completed 03 callback history or sole binding changed'; END IF;
"@
$block = '$completed_route$'
$disabled = @"
SELECT EXISTS (SELECT FROM v2_voice.bindings WHERE (generation,tenant_id,queue_id)=('$binding','$tenant','$queue') AND NOT enabled AND drained)
    AND NOT EXISTS (SELECT FROM v2_routing.interactions i WHERE (i.tenant_id,i.id)=('$tenant','a4a9bab4-0071-4132-b113-c525d1ddaa56') AND ($matcher));
"@
$before = Invoke-CompletedRouteSQL "BEGIN READ ONLY; DO $block BEGIN $bindingGuard END; $block; $disabled ROLLBACK;"
if ($before -cnotin @('t','f') -or (!$configured -and $before -cne 't')) { throw 'The route ConfigMap and binding database disagree.' }
if (!$configured) { Write-Output 'The completed 03 route is already disabled and drained.'; return }
$patch = New-CallbackStationThirdRouteCAS $route @{ingressAddress=$ip}
$file = Join-Path $root ('.cache/close-callback333-completed-route-' + [Guid]::NewGuid().ToString('N') + '.json')
try {
    [IO.File]::WriteAllText($file,(ConvertTo-Json -InputObject $patch -Depth 12 -Compress))
    Invoke-CompletedRouteKube patch configmap voice-route-config --type=json --patch-file $file --dry-run=server | Out-Null
    if (!$Apply) { Write-Output 'Verified completed 03 history and the exact route close server preview.'; return }
    $result = Invoke-CompletedRouteSQL @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL synchronous_commit=on;
SELECT pg_advisory_xact_lock(7468827104) AS route_lock \gset
SELECT pg_advisory_xact_lock(963634) AS bootstrap_lock \gset
SELECT pg_advisory_xact_lock(hashtextextended('$tenant',963634)) AS tenant_lock \gset
DO $block
BEGIN
    $bindingGuard
    UPDATE v2_voice.bindings SET enabled=false,drained=true,disabled_at=clock_timestamp()
    WHERE (generation,tenant_id,queue_id)=('$binding','$tenant','$queue') AND enabled AND NOT drained;
END;
$block;
$disabled
COMMIT;
"@
    if ($result -cne 't') { throw 'The exact completed 03 binding did not drain or deny the matcher.' }
    Invoke-CompletedRouteKube patch configmap voice-route-config --type=json --patch-file $file | Out-Null
    $closed = Invoke-CompletedRouteKube get configmap voice-route-config -o json | ConvertFrom-Json
    Assert-CallbackStationThirdRouteConfig $closed $ip ''
    Write-Output 'The completed 03 route is disabled and drained.'
} finally {
    if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
}
