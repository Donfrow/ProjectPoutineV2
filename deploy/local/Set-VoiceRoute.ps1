[CmdletBinding(DefaultParameterSetName = 'Enable')]
param(
    [Parameter(Mandatory, ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $TenantId,
    [Parameter(Mandatory, ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $QueueId,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableMedia,
    [Parameter(Mandatory, ParameterSetName = 'Disable')]
    [switch] $Disable
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$config = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'

function Invoke-V2Kube {
    & $kubectl --kubeconfig $config --context $context --request-timeout=45s @args
    if ($LASTEXITCODE -ne 0) { throw 'The V2 Kubernetes command failed.' }
}

function Invoke-V2VoiceSql([string] $Sql) {
    $Sql | & $kubectl --kubeconfig $config --context $context -n $namespace --request-timeout=10s `
        exec -i postgres-0 -- psql -XqAt -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1
    if ($LASTEXITCODE -ne 0) { throw 'The V2 voice binding operation failed.' }
}

if (!(Test-Path -LiteralPath $config) -or (Invoke-V2Kube config current-context) -ne $context -or
    (Invoke-V2Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472' -or
    (Invoke-V2Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'The dedicated V2 Kubernetes endpoint could not be verified.'
}
foreach ($resource in @('deployment/voice-switch', 'service/voice-ingress', 'secret/voice-ingress-client')) {
    if ((Invoke-V2Kube -n $namespace get $resource -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
        throw "The $resource does not belong to V2."
    }
}
$postgres = Invoke-V2Kube -n $namespace get statefulset postgres -o json | ConvertFrom-Json
$postgresPod = Invoke-V2Kube -n $namespace get pod postgres-0 -o json | ConvertFrom-Json
$postgresOwner = @($postgresPod.metadata.ownerReferences | Where-Object {
    $_.controller -and $_.kind -eq 'StatefulSet' -and $_.uid -eq $postgres.metadata.uid
})
if ($postgres.metadata.namespace -ne $namespace -or $postgres.spec.serviceName -ne 'postgres' -or
    $postgres.spec.template.metadata.labels.'app.kubernetes.io/component' -ne 'foundation-data' -or
    $postgresPod.metadata.labels.'app.kubernetes.io/name' -ne 'postgres' -or $postgresOwner.Count -ne 1) {
    throw 'The PostgreSQL pod does not match the V2 foundation.'
}
$currentJson = Invoke-V2Kube -n $namespace get configmap voice-route-config --ignore-not-found -o json
$current = if ($currentJson) { $currentJson | ConvertFrom-Json } else { $null }
if ($current -and $current.metadata.labels.'projectpoutine.version' -ne 'v2') {
    throw 'The existing voice route configuration does not belong to V2.'
}
$ip = Invoke-V2Kube -n $namespace get service voice-ingress -o 'jsonpath={.spec.clusterIP}'
$address = $null
if (![Net.IPAddress]::TryParse($ip, [ref] $address) -or
    $address.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or [Net.IPAddress]::IsLoopback($address)) {
    throw 'The V2 voice receiver has no valid ClusterIP.'
}
$switchStatus = $null
for ($attempt = 0; $attempt -lt 3; $attempt++) {
    $switchStatus = & $kubectl --kubeconfig $config --context $context -n $namespace --request-timeout=10s `
        exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    if ($LASTEXITCODE -eq 0) { break }
    if ($attempt -lt 2) { Start-Sleep -Milliseconds 350 }
}
if ($LASTEXITCODE -ne 0) { throw 'The V2 switch channel count could not be read.' }
if (@($switchStatus | Where-Object { $_ -match '^\s*0 total\.\s*$' }).Count -ne 1) {
    throw 'Wait for the V2 test switch to become idle before changing its route.'
}

$generation = $null
if ($Disable) {
    Invoke-V2VoiceSql @'
BEGIN;
SELECT pg_advisory_xact_lock(7468827104);
SELECT pg_advisory_xact_lock(hashtextextended(tenant_id::text,963634)) FROM v2_voice.bindings WHERE enabled;
UPDATE v2_voice.bindings SET enabled=false, disabled_at=clock_timestamp() WHERE enabled;
COMMIT;
'@ | Out-Null
    $until = [DateTime]::UtcNow.AddSeconds(25)
    do {
        $draining = Invoke-V2VoiceSql 'SELECT count(*) FROM v2_voice.bindings WHERE NOT enabled AND NOT drained;'
        if ($draining -eq '0') { break }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $until)
    if ($draining -ne '0') { throw 'The V2 route is disabled and still draining. Retry after tenant platform recovery.' }
} else {
    $switch = Invoke-V2Kube -n $namespace get deployment/voice-switch -o json | ConvertFrom-Json
    $observer = @($switch.spec.template.spec.containers | Where-Object { $_.name -eq 'voice-observer' })
    $fixtureConfig = @($observer.env | Where-Object {
        $_.name -eq 'VOICE_BINDING_GENERATION' -and $_.valueFrom.configMapKeyRef.name -eq 'voice-route-config'
    })
    if ($fixtureConfig.Count -ne 1) { throw 'Install the V2 queue-admission switch and observer before enabling voice intake.' }
    if ($EnableMedia) {
        $platform = Invoke-V2Kube -n $namespace get deployment/platform-tenant -o json | ConvertFrom-Json
        if ($switch.spec.template.metadata.annotations.'projectpoutine.voice-media' -ne 'v2' -or
            $platform.metadata.labels.'projectpoutine.version' -ne 'v2' -or
            $platform.spec.template.metadata.annotations.'projectpoutine.voice-media' -ne 'v2' -or
            $platform.status.observedGeneration -ne $platform.metadata.generation -or
            $platform.status.updatedReplicas -ne $platform.spec.replicas -or
            $platform.status.availableReplicas -ne $platform.spec.replicas -or
            $platform.status.replicas -ne $platform.spec.replicas) {
            throw 'Wait for the V2 Agent media platform and switch to roll out.'
        }
    }
    foreach ($component in @('history-relay', 'history-projector')) {
        $history = Invoke-V2Kube -n $namespace get "deployment/$component" -o json | ConvertFrom-Json
        $supported = if ($EnableMedia) { @('v3') } else { @('v1', 'v2', 'v3') }
        if ($history.metadata.labels.'projectpoutine.version' -ne 'v2' -or
            $history.spec.template.metadata.annotations.'projectpoutine.voice-events' -notin $supported -or
            $history.status.observedGeneration -ne $history.metadata.generation -or
            $history.status.updatedReplicas -ne $history.spec.replicas -or
            $history.status.availableReplicas -ne $history.spec.replicas -or
            $history.status.replicas -ne $history.spec.replicas) {
            throw "Wait for the compatible V2 $component to roll out before enabling voice intake."
        }
    }
    $routeSql = @'
BEGIN;
SELECT pg_advisory_xact_lock(7468827104);
DO $route$
BEGIN
    IF EXISTS (SELECT FROM v2_voice.bindings WHERE NOT enabled AND NOT drained) THEN
        RAISE EXCEPTION 'The previous local voice route is still draining';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.bindings WHERE enabled
        AND (tenant_id <> 'V2_TENANT_ID'::uuid OR queue_id <> 'V2_QUEUE_ID'::uuid OR media_enabled <> V2_MEDIA_ENABLED)) THEN
        RAISE EXCEPTION 'Disable and drain the active voice route before rebinding';
    END IF;
    INSERT INTO v2_voice.bindings (generation,tenant_id,queue_id,enabled,media_enabled)
        SELECT gen_random_uuid(),'V2_TENANT_ID'::uuid,'V2_QUEUE_ID'::uuid,true,V2_MEDIA_ENABLED
        WHERE NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled);
END
$route$;
SELECT generation FROM v2_voice.bindings WHERE enabled;
COMMIT;
'@
    $mediaSql = if ($EnableMedia) { 'true' } else { 'false' }
    $generation = Invoke-V2VoiceSql ($routeSql.Replace('V2_TENANT_ID', $TenantId).Replace('V2_QUEUE_ID', $QueueId).Replace('V2_MEDIA_ENABLED', $mediaSql)) |
        Where-Object { $_ -match '^[0-9a-f-]{36}$' }
    if (@($generation).Count -ne 1) { throw 'The voice route generation could not be resolved.' }
}

$mediaConfig = if ($generation -and $EnableMedia) { 'true' } else { $null }
if ($current.data.generation -ne $generation -or $current.data.ingressAddress -ne $ip -or
    $current.data.mediaEnabled -ne $mediaConfig) {
    # Keep the private destination available so a disabled edge can drain older receipts.
    $data = @{ ingressAddress = $ip }
    if ($generation) { $data.generation = [string] $generation }
    if ($mediaConfig) { $data.mediaEnabled = $mediaConfig }
    @{
        apiVersion = 'v1'; kind = 'ConfigMap'; data = $data
        metadata = @{
            name = 'voice-route-config'; namespace = $namespace; labels = @{ 'projectpoutine.version' = 'v2' }
        }
    } | ConvertTo-Json -Compress -Depth 6 |
        & $kubectl --kubeconfig $config --context $context -n $namespace apply -f -
    if ($LASTEXITCODE -ne 0) { throw 'The V2 route config was not applied. Rerun the same operation to reconcile it.' }
}
Invoke-V2Kube -n $namespace rollout restart deployment/voice-switch
Invoke-V2Kube -n $namespace rollout status deployment/voice-switch --timeout=40s
if ($generation) { Write-Output "V2 local voice route enabled. Generation $generation." }
else { Write-Output 'V2 local voice route disabled and drained.' }
