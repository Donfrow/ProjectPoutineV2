[CmdletBinding()]
param([switch] $Apply)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')

function Invoke-RouteKube {
    & kubectl.exe @scope @args
    if ($LASTEXITCODE) { throw 'The local V2 route operation failed.' }
}

if ((Invoke-RouteKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-RouteKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne '36740ce8-b923-4849-82e0-903180fd8c94') {
    throw 'The original local V2 target changed.'
}
$source = [IO.File]::ReadAllText((Join-Path $root 'internal/routing/callback.go'))
$gate = [regex]::Match($source,'(?s)const callbackOfferLive = `([^`]+)`').Groups[1].Value
if (!$gate) { throw 'The production matcher gate is unavailable.' }
$sql = @'
BEGIN READ ONLY;
SELECT count(*)=1 FROM v2_voice.callback_333_expired_pair_release a
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id)=(a.tenant_id,a.attempt_id,a.interaction_id)
JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id)=(a.tenant_id,a.attempt_id,a.runtime_id)
JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id)=(a.tenant_id,a.runtime_id)
JOIN v2_voice.bindings b ON (b.tenant_id,b.queue_id,b.generation)=(r.tenant_id,r.queue_id,r.binding)
WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.binding)=('1248ef6c-2b59-4a36-b496-772549d4ac45','17ab01da-f83e-43c3-a7ef-12771359dc48','0c4db951-7f25-4feb-a6c6-e3aa3ed3b4f9','29a3e4f4-f570-469b-a58c-9297babc6184')
  AND (r.state,i.state,i.revision)=('withdrawn','callback_waiting',5) AND i.assigned_agent_id IS NULL
  AND i.callback_source_id='51ea478d-0b86-47ce-b56b-e9e03b98475e' AND i.enqueued_at='2026-12-17T02:58:52.395982Z'
  AND (c.settled_at,c.station_leg,c.evidence_at,v.drained_at,v.retired_at,b.disabled_at)=(a.released_at,a.station_leg,a.station_raw_at,a.released_at,a.released_at,a.released_at)
  AND NOT (__MATCHER__) AND NOT b.enabled AND b.drained AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due) AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp());
ROLLBACK;
'@
$verified = $sql.Replace('__MATCHER__',$gate) | & kubectl.exe @scope exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -or $verified -cne 't') { throw 'The immutable recovered attempt or matcher denial proof changed.' }
$route = Invoke-RouteKube get cm voice-route-config -o json | ConvertFrom-Json
if ($route.metadata.labels.'projectpoutine.version' -cne 'v2' -or !$route.data.ingressAddress) { throw 'The local V2 route target changed.' }
if (@($route.data.PSObject.Properties).Count -eq 1) { Write-Output 'The exact recovered route is closed.'; return }
if ($route.data.generation -cne '29a3e4f4-f570-469b-a58c-9297babc6184' -or
    (($route.data.PSObject.Properties.Name | Sort-Object) -join '|') -cne 'browserEnabled|generation|ingressAddress|mediaEnabled') {
    throw 'The exact already-disabled route config changed.'
}
$patch = @(
    @{op='test';path='/metadata/uid';value=$route.metadata.uid},
    @{op='test';path='/metadata/resourceVersion';value=$route.metadata.resourceVersion},
    @{op='test';path='/data';value=$route.data},
    @{op='replace';path='/data';value=@{ingressAddress=$route.data.ingressAddress}}
)
$file = Join-Path $root ('.cache/close-recovered-route-' + [Guid]::NewGuid().ToString('N') + '.json')
try {
    [IO.File]::WriteAllText($file,(ConvertTo-Json -InputObject $patch -Depth 12 -Compress))
    $modes = @('--dry-run=server')
    if ($Apply) { $modes += '--dry-run=none' }
    foreach ($mode in $modes) {
        $changed = Invoke-RouteKube patch cm voice-route-config --type=json --patch-file $file $mode -o json | ConvertFrom-Json
        if ($changed.metadata.uid -cne $route.metadata.uid -or @($changed.data.PSObject.Properties).Count -ne 1 -or
            $changed.data.ingressAddress -cne $route.data.ingressAddress) { throw 'The exact disabled route CAS changed an unrelated field.' }
    }
} finally { if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file } }
if ($Apply) { Write-Output 'The recovered binding remains ineligible and its Kubernetes route is closed.' }
else { Write-Output 'The exact recovered route passed server-side closure preview.' }
