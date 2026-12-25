[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$dockerBin = 'C:/Program Files/Docker/Docker/resources/bin'
$docker = Join-Path $dockerBin 'docker.exe'
$kubectl = Join-Path $dockerBin 'kubectl.exe'
$go = (Get-Command go.exe -CommandType Application).Source
$cluster = 'projectpoutine-v2-dev'
$context = "k3d-$cluster"
$server = "$context-server-0"
$namespace = 'projectpoutine-v2'
$repository = 'docker.io/projectpoutine-v2/events'
$buildId = [Guid]::NewGuid().ToString('N')
$remoteArchive = "/tmp/history-$buildId.tar"

function Invoke-Docker {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Docker command failed.' }
}

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=120s @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Kubernetes command failed.' }
}

function Invoke-NodeCtr {
    Invoke-Docker exec $server /bin/ctr --namespace k8s.io @args
}

function Get-OtherDockerMetadata {
    $containers = @(Invoke-Docker ps -aq --no-trunc)
    $inventory = [ordered]@{
        containers = @()
        networks = @(Invoke-Docker network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-Docker volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @("$cluster-storage", "$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($containers.Count -gt 0) {
        $inventory.containers = @(Invoke-Docker inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @containers |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) {
        $inventory.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash
    }
    return ($inventory | ConvertTo-Json -Compress -Depth 5)
}

function Build-HistoryBinary {
    param([string] $Destination)
    $settings = @{
        GOOS = 'linux'; GOARCH = 'amd64'; CGO_ENABLED = '0'; GOENV = 'off'; GOFLAGS = ''
        GOWORK = 'off'; GOTOOLCHAIN = 'local'; GOPROXY = 'off'; GOSUMDB = 'off'; GOTELEMETRY = 'off'
        GOCACHE = (Join-Path $runtime 'go-cache')
        GOMODCACHE = (Join-Path $runtime 'go-module-cache')
    }
    $original = @{}
    Push-Location -LiteralPath $root
    try {
        foreach ($name in $settings.Keys) {
            $original[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
            [Environment]::SetEnvironmentVariable($name, $settings[$name], 'Process')
        }
        & $go build -trimpath -buildvcs=false -ldflags '-s -w -buildid=' -o $Destination ./cmd/events
        if ($LASTEXITCODE -ne 0) { throw 'History binary build failed.' }
    } finally {
        foreach ($name in $original.Keys) {
            [Environment]::SetEnvironmentVariable($name, $original[$name], 'Process')
        }
        Pop-Location
    }
}

function New-HistoryValue {
    $bytes = New-Object byte[] 32
    $generator = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $generator.GetBytes($bytes) } finally { $generator.Dispose() }
    return [BitConverter]::ToString($bytes).Replace('-', '').ToLowerInvariant()
}

function Get-HistorySecret {
    param([string] $Name)
    $data = Invoke-Kube -n $namespace get secret $Name --ignore-not-found -o json
    if (!$data) { return $null }
    $secret = $data | ConvertFrom-Json
    if ($secret.metadata.labels.'projectpoutine.version' -ne 'v2') { throw "The existing Secret $Name is not V2-owned." }
    return $secret
}

function Set-HistorySecret {
    param([string] $Name, [hashtable] $Data)
    $encoded = @{}
    foreach ($key in $Data.Keys) {
        $encoded[$key] = [Convert]::ToBase64String([byte[]] $Data[$key])
    }
    $metadata = @{ name = $Name; namespace = $namespace; labels = @{ 'projectpoutine.version' = 'v2' } }
    @{ apiVersion = 'v1'; kind = 'Secret'; type = 'Opaque'; metadata = $metadata; data = $encoded } |
        ConvertTo-Json -Depth 8 -Compress | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace `
        apply --server-side --field-manager=projectpoutine-v2-history -f -
    if ($LASTEXITCODE -ne 0) { throw "Could not apply V2 Secret $Name." }
}

function Get-DatabasePassword {
    param($Secret, [string] $Key, [string] $Role)
    $dsn = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($Secret.data.$Key))
    $pattern = '^postgres://' + [regex]::Escape($Role) + ':([a-f0-9]{64})@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$'
    if ($dsn -cnotmatch $pattern) { throw "Unexpected local database configuration for $Role." }
    return $Matches[1]
}

function New-DatabaseDsn {
    param([string] $Role)
    $password = New-HistoryValue
    return [Text.Encoding]::UTF8.GetBytes("postgres://${Role}:$password@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable")
}

function Get-EventCredentials {
    param([string] $Mode)
    $name = "history-$Mode"
    $role = "v2_event_$Mode"
    $secret = Get-HistorySecret $name
    if (!$secret) {
        Set-HistorySecret $name @{
            dsn = (New-DatabaseDsn $role)
            'nats-password' = [Text.Encoding]::UTF8.GetBytes((New-HistoryValue))
        } | Out-Null
        $secret = Get-HistorySecret $name
    }
    $natsPassword = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($secret.data.'nats-password'))
    if ($natsPassword -cnotmatch '^[a-f0-9]{64}$') { throw 'History NATS credential is malformed.' }
    return @{ database = (Get-DatabasePassword $secret 'dsn' $role); nats = $natsPassword }
}

function Initialize-HistoryDatabase {
    param($Relay, $Projector)
    $roleSetup = @'
BEGIN;
DO $history_roles$
DECLARE role_name text;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['v2_event_relay', 'v2_event_projector'] LOOP
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = role_name) THEN
            EXECUTE format('CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS', role_name);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname = role_name AND
            (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls OR NOT rolcanlogin))
            OR EXISTS (SELECT FROM pg_auth_members AS grants JOIN pg_roles AS member ON grants.member = member.oid WHERE member.rolname = role_name)
        THEN RAISE EXCEPTION 'Unexpected privileges for a V2 history database role'; END IF;
    END LOOP;
END;
$history_roles$;
ALTER ROLE v2_event_relay PASSWORD 'RELAY_PASSWORD';
ALTER ROLE v2_event_projector PASSWORD 'PROJECTOR_PASSWORD';
GRANT CONNECT ON DATABASE poutine_v2 TO v2_event_relay, v2_event_projector;
SET LOCAL ROLE v2_schema_owner;
'@
    $roleSetup = $roleSetup.Replace('RELAY_PASSWORD', $Relay.database).Replace('PROJECTOR_PASSWORD', $Projector.database)
    $migration = Get-Content -LiteralPath (Join-Path $root 'internal/history/schema.sql') -Raw -Encoding utf8
    $reporting = Get-Content -LiteralPath (Join-Path $root 'internal/operations/history_grants.sql') -Raw -Encoding utf8
    "$roleSetup`n$migration`n$reporting`nCOMMIT;" | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace `
        exec -i postgres-0 '--' psql -Xq -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1
    if ($LASTEXITCODE -ne 0) { throw 'V2 history database role setup or migration failed.' }
}

function Get-BrokerIdentity {
    $pod = Invoke-Kube -n $namespace get pod jetstream-0 -o json | ConvertFrom-Json
    $claim = Invoke-Kube -n $namespace get pvc data-jetstream-0 -o json | ConvertFrom-Json
    if ($pod.metadata.ownerReferences[0].kind -ne 'StatefulSet' -or $pod.metadata.ownerReferences[0].name -ne 'jetstream' -or
        $pod.spec.containers[0].name -ne 'nats' -or $pod.spec.containers[0].args -notcontains '/config/nats.conf' -or
        @($pod.spec.volumes | Where-Object { $_.name -eq 'config' -and $_.secret.secretName -eq 'foundation-auth' }).Count -ne 1 -or
        $claim.status.phase -ne 'Bound' -or !$claim.spec.volumeName -or !$pod.status.containerStatuses[0].ready) {
        throw 'V2 JetStream workload, configuration mount, or backing claim could not be confirmed.'
    }
    return "$($pod.metadata.uid)|$($claim.metadata.uid)|$($claim.spec.volumeName)|$($pod.status.containerStatuses[0].restartCount)"
}

function Reload-HistoryBroker {
    param($Relay, $Projector)
    $identity = Get-BrokerIdentity
    $foundation = Invoke-Kube -n $namespace get secret foundation-auth -o json | ConvertFrom-Json
    $basePassword = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($foundation.data.'nats-password'))
    if ($basePassword -cnotmatch '^[a-f0-9]{64}$') { throw 'V2 foundation NATS configuration is unexpected.' }
    $original = "authorization { users = [{user: foundation, password: $basePassword}] }"
    $replacement = @'
authorization {
    users = [
        {user: foundation, password: "FOUNDATION_SECRET"},
        {user: history_relay, password: "RELAY_SECRET", permissions: {
            publish: {allow: ["tenant.*.routing.>"]},
            subscribe: {allow: ["_INBOX.V2_RELAY.>"]}
        }},
        {user: history_projector, password: "PROJECTOR_SECRET", permissions: {
            publish: {allow: ["$JS.API.CONSUMER.INFO.V2_ROUTING_HISTORY.V2_HISTORY", "$JS.API.CONSUMER.MSG.NEXT.V2_ROUTING_HISTORY.V2_HISTORY", "$JS.ACK.V2_ROUTING_HISTORY.V2_HISTORY.>"]},
            subscribe: {allow: ["_INBOX.V2_PROJECTOR.>"]}
        }}
    ]
}
'@
    $replacement = $replacement.Replace("`r`n", "`n").Replace('FOUNDATION_SECRET', $basePassword).
        Replace('RELAY_SECRET', $Relay.nats).Replace('PROJECTOR_SECRET', $Projector.nats)
    $current = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($foundation.data.'nats.conf'))
    if ([regex]::Matches($current, [regex]::Escape($original)).Count -eq 1) {
        $config = $current.Replace($original, $replacement)
        $temporary = "/tmp/v2-history-$buildId.conf"
        $validate = "umask 077; trap 'rm -f $temporary' EXIT; cat > $temporary; nats-server -t -c $temporary >/dev/null 2>&1"
        $config | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace exec -i jetstream-0 -c nats '--' sh -ec $validate
        if ($LASTEXITCODE -ne 0) { throw 'The proposed V2 NATS configuration failed validation.' }
        $foundation.data.'nats.conf' = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($config))
        $foundation | ConvertTo-Json -Depth 30 -Compress | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace replace -f -
        if ($LASTEXITCODE -ne 0) { throw 'Could not conditionally replace the V2 foundation configuration.' }
    } elseif ([regex]::Matches($current, [regex]::Escape($replacement)).Count -eq 1) {
        $config = $current
    } else {
        throw 'The existing V2 NATS authorization block does not match an expected revision.'
    }

    $sha = [Security.Cryptography.SHA256]::Create()
    try { $expected = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($config))).Replace('-', '') }
    finally { $sha.Dispose() }
    $mounted = ''
    for ($attempt = 0; $attempt -lt 45; $attempt++) {
        $mounted = (Invoke-Kube -n $namespace exec jetstream-0 -c nats '--' sha256sum /config/nats.conf) -split '\s+' | Select-Object -First 1
        if ($mounted -eq $expected) { break }
        Start-Sleep -Seconds 2
    }
    if ($mounted -ne $expected) { throw 'V2 NATS Secret projection did not reach the broker.' }
    Invoke-Kube -n $namespace exec jetstream-0 -c nats '--' sh -ec 'nats-server -t -c /config/nats.conf >/dev/null 2>&1 && nats-server --signal reload=1' | Out-Null
    Invoke-Kube -n $namespace wait --for=condition=Ready pod/jetstream-0 --timeout=30s | Out-Null
    if ((Get-BrokerIdentity) -ne $identity) { throw 'V2 JetStream process, pod, or storage changed during reload.' }
    Write-Output 'V2 JetStream reloaded its scoped authorization with the same pod and storage.'
}

function Apply-HistoryManifest {
    param([string] $Documents)
    $Documents | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace apply -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not apply the V2 history manifest.' }
}

if (!(Test-Path -LiteralPath $kubeconfig) -or
    (Invoke-Docker context inspect desktop-linux --format '{{.Endpoints.docker.Host}}') -ne 'npipe:////./pipe/dockerDesktopLinuxEngine' -or
    (Invoke-Docker info --format '{{.OSType}}') -ne 'linux' -or
    (Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472') {
    throw 'The dedicated V2 Docker and Kubernetes endpoints could not be verified.'
}
$node = (Invoke-Docker inspect $server | ConvertFrom-Json)[0]
$binding = $node.HostConfig.PortBindings.'6443/tcp'
if (!$node.State.Running -or $node.Config.Labels.'projectpoutine.version' -ne 'v2' -or
    $node.Config.Labels.'k3d.cluster' -ne $cluster -or $binding.Count -ne 1 -or
    $binding[0].HostIp -ne '127.0.0.1' -or $binding[0].HostPort -ne '26472' -or
    @($node.NetworkSettings.Networks.PSObject.Properties.Name).Count -ne 1 -or
    $node.NetworkSettings.Networks.PSObject.Properties.Name -ne $context -or
    (Invoke-Kube get node $server -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'The Docker node or Kubernetes namespace does not belong to V2.'
}
foreach ($resource in @('deployment/history-relay', 'deployment/history-projector', 'networkpolicy/history-broker-access',
    'networkpolicy/history-database-access', 'networkpolicy/history-private', 'networkpolicy/history-runtime-egress')) {
    $existing = Invoke-Kube -n $namespace get $resource --ignore-not-found -o json
    if ($existing -and ($existing | ConvertFrom-Json).metadata.labels.'projectpoutine.version' -ne 'v2') {
        throw "The existing $resource is not labeled as V2."
    }
}

$intakeReady = Invoke-Kube -n $namespace exec postgres-0 '--' psql -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c @'
SELECT CASE WHEN count(*)=2 THEN
    NOT has_column_privilege('v2_routing','v2_routing.outbox','id','INSERT')
    AND NOT has_column_privilege('v2_routing','v2_routing.intake_outbox','event_id','INSERT')
    AND NOT has_column_privilege('v2_routing','v2_routing.intake_outbox','history_sequence','INSERT,UPDATE')
    ELSE false END
FROM pg_attribute
 WHERE attrelid=to_regclass('v2_routing.intake_outbox') AND NOT attisdropped
   AND ((attname='history_required' AND atttypid='boolean'::regtype AND attnotnull)
        OR (attname='history_sequence' AND atttypid='bigint'::regtype AND NOT attnotnull));
'@
if ($intakeReady -ne 't') {
    throw 'Apply the compatible routing intake migration before upgrading History. See task-router.md.'
}
$before = Get-OtherDockerMetadata
$stagingName = "_history-build-$buildId"
$resolvedRuntime = (Resolve-Path -LiteralPath $runtime).Path
$staging = Join-Path $resolvedRuntime $stagingName
$buildContext = Join-Path $staging 'context'
$binary = Join-Path $buildContext 'history'
$archive = Join-Path $staging 'history.tar'
$imageTag = "${repository}:local-$buildId"
$imageBuilt = $false
$archiveAttempted = $false
$importedTag = $false
try {
    New-Item -ItemType Directory -Path $buildContext | Out-Null
    Build-HistoryBinary -Destination $binary
    @'
FROM scratch
LABEL projectpoutine.version="v2"
COPY --chmod=0555 history /history
USER 65532:65532
ENTRYPOINT ["/history"]
'@ | Set-Content -LiteralPath (Join-Path $buildContext 'Dockerfile') -Encoding ascii
    Invoke-Docker buildx build --builder desktop-linux --platform linux/amd64 --pull=false --network none `
        --provenance=false --sbom=false --load --tag $imageTag $buildContext
    $imageBuilt = $true
    $imageConfigId = Invoke-Docker image inspect --format '{{.Id}}' $imageTag
    Invoke-Docker save --output $archive $imageTag
    $archiveAttempted = $true
    Invoke-Docker cp $archive "${server}:$remoteArchive"
    Invoke-NodeCtr images import --platform linux/amd64 $remoteArchive
    $importedTag = $true

    $imported = @(Invoke-NodeCtr images ls | Where-Object { ($_ -split '\s+')[0] -eq $imageTag })
    if ($imported.Count -ne 1 -or ($imported[0] -split '\s+')[2] -notmatch '^sha256:[a-f0-9]{64}$') {
        throw 'The imported V2 history image digest could not be resolved.'
    }
    $manifestDigest = ($imported[0] -split '\s+')[2]
    $image = "$repository@$manifestDigest"
    if ($image -notin @(Invoke-NodeCtr images ls --quiet)) {
        Invoke-NodeCtr images tag $imageTag $image | Out-Null
    }
    $digestImage = @(Invoke-NodeCtr images ls | Where-Object { ($_ -split '\s+')[0] -eq $image })
    if ($digestImage.Count -ne 1 -or ($digestImage[0] -split '\s+')[2] -ne $manifestDigest) {
        throw 'The local image digest reference did not match the imported image.'
    }

    $template = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'history.yaml') -Raw -Encoding utf8
    $placeholder = 'projectpoutine-v2/events:resolve-local-digest'
    $job = "history-bootstrap-$($buildId.Substring(0, 12))"
    if ([regex]::Matches($template, [regex]::Escape($placeholder)).Count -ne 3 -or
        [regex]::Matches($template, 'history-bootstrap-resolve-local-run').Count -ne 1) {
        throw 'The history manifest did not have one bootstrap and two runtime definitions.'
    }
    $documents = $template.Replace($placeholder, $image).Replace('history-bootstrap-resolve-local-run', $job) -split '\r?\n---\r?\n'
    $relayCredentials = Get-EventCredentials 'relay'
    $projectorCredentials = Get-EventCredentials 'projector'
    Initialize-HistoryDatabase $relayCredentials $projectorCredentials
    Apply-HistoryManifest (($documents | Where-Object { $_ -match '(?m)^kind: NetworkPolicy\r?$' }) -join "`n---`n")
    Reload-HistoryBroker $relayCredentials $projectorCredentials
    try {
        Apply-HistoryManifest (($documents | Where-Object { $_ -match '(?m)^kind: Job\r?$' }) -join "`n---`n")
        Invoke-Kube -n $namespace wait --for=condition=Complete "job/$job" --timeout=75s
    } catch {
        Invoke-Kube -n $namespace logs "job/$job" --tail=24
        throw
    } finally {
        Invoke-Kube -n $namespace delete "job/$job" --ignore-not-found --wait=true --timeout=30s | Out-Null
    }
    # INT-5. An old projector would quarantine and acknowledge receipt events.
    foreach ($mode in @('projector', 'relay')) {
        $worker = @($documents | Where-Object {
            $_ -match '(?m)^kind: Deployment\r?$' -and $_ -match "(?m)^  name: history-$mode\r?$"
        })
        if ($worker.Count -ne 1 -or $worker[0] -notmatch '(?m)^  strategy: \{type: Recreate\}\r?$') {
            throw "Expected one Recreate deployment for history-$mode."
        }
        Apply-HistoryManifest $worker[0]
        Invoke-Kube -n $namespace rollout status "deployment/history-$mode" --timeout=100s
        $pods = Invoke-Kube -n $namespace get pods -l "app.kubernetes.io/name=history-$mode" -o json | ConvertFrom-Json
        $current = @($pods.items | Where-Object { !$_.metadata.deletionTimestamp })
        if (@($pods.items).Count -ne 1 -or $current.Count -ne 1 -or $current[0].spec.containers[0].image -ne $image -or
            !$current[0].status.containerStatuses[0].ready -or
            ($current[0].status.containerStatuses[0].imageID -notlike "*@$manifestDigest" -and
            $current[0].status.containerStatuses[0].imageID -ne $imageConfigId)) {
            throw "The running V2 history-$mode image or readiness did not match the rollout."
        }
    }
    Write-Output "V2 history relay and projector deployed privately with image $image."
} finally {
    try {
        if ($importedTag) { Invoke-NodeCtr images rm $imageTag | Out-Null }
    } finally {
        try {
            if ($archiveAttempted) { Invoke-Docker exec $server rm -f $remoteArchive }
        } finally {
            try {
                if ($imageBuilt) { Invoke-Docker image rm $imageTag | Out-Null }
            } finally {
                if (Test-Path -LiteralPath $staging) {
                    $resolvedStage = (Resolve-Path -LiteralPath $staging).Path
                    $stageItem = Get-Item -LiteralPath $resolvedStage
                    if ($resolvedStage -ne (Join-Path $resolvedRuntime $stagingName) -or
                        ($stageItem.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                        throw 'The history staging path could not be verified for cleanup.'
                    }
                    Remove-Item -LiteralPath $resolvedStage -Recurse -Force
                }
            }
        }
    }
    if ((Get-OtherDockerMetadata) -ne $before) {
        throw 'Non-V2 Docker inventory or the default kubeconfig changed during the history build.'
    }
}
Write-Output 'Non-V2 Docker inventory and default kubeconfig matched the baseline.'


